package verifypins

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// registry resolves a tag to its digest with the distribution API, as an
// anonymous client: a HEAD of the tag's manifest, which answers with the
// digest in Docker-Content-Digest. A 401 names a token endpoint in
// WWW-Authenticate, which hands out an anonymous pull token for a public
// repository, and the HEAD is tried once more with it.
type registry struct {
	client *http.Client
	scheme string // https, or http for a test server
}

func newRegistry() *registry {
	return &registry{client: &http.Client{Timeout: 30 * time.Second}, scheme: "https"}
}

// manifestAccept is every manifest type a release is published as, the index
// first: the pins hold the index digest where there is one.
var manifestAccept = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

func (r *registry) resolve(ctx context.Context, image, tag string) (string, error) {
	host, repo, ok := strings.Cut(image, "/")
	if !ok {
		return "", fmt.Errorf("image %q has no registry host", image)
	}
	u := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", r.scheme, host, repo, url.PathEscape(tag))

	resp, err := r.head(ctx, u, "")
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		token, err := r.token(ctx, resp.Header.Get("WWW-Authenticate"), repo)
		if err != nil {
			return "", err
		}
		if resp, err = r.head(ctx, u, token); err != nil {
			return "", err
		}
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("no tag %s", tag)
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("HEAD %s: %s", u, resp.Status)
	}
	d := resp.Header.Get("Docker-Content-Digest")
	if !digestRE.MatchString(d) {
		return "", fmt.Errorf("HEAD %s: Docker-Content-Digest is %q", u, d)
	}
	return d, nil
}

func (r *registry) head(ctx context.Context, u, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", manifestAccept)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	return resp, nil
}

// token gets an anonymous pull token from the realm a 401's challenge names.
func (r *registry) token(ctx context.Context, challenge, repo string) (string, error) {
	params, ok := parseBearer(challenge)
	if !ok || params["realm"] == "" {
		return "", fmt.Errorf("registry asked for credentials with %q, not a bearer token", challenge)
	}
	q := url.Values{}
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	scope := params["scope"]
	if scope == "" {
		scope = "repository:" + repo + ":pull"
	}
	q.Set("scope", scope)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, params["realm"]+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET %s: %s", req.URL, resp.Status)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return "", fmt.Errorf("GET %s: %w", req.URL, err)
	}
	if body.Token != "" {
		return body.Token, nil
	}
	if body.AccessToken != "" {
		return body.AccessToken, nil
	}
	return "", fmt.Errorf("GET %s: no token", req.URL)
}

// parseBearer reads a challenge such as
// Bearer realm="https://ghcr.io/token",service="ghcr.io",scope="repository:a/b:pull".
func parseBearer(h string) (map[string]string, bool) {
	scheme, rest, _ := strings.Cut(strings.TrimSpace(h), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return nil, false
	}
	params := map[string]string{}
	for rest = strings.TrimSpace(rest); rest != ""; {
		key, after, ok := strings.Cut(rest, "=")
		if !ok {
			return nil, false
		}
		key = strings.TrimSpace(key)
		var val string
		if strings.HasPrefix(after, `"`) {
			end := strings.Index(after[1:], `"`)
			if end < 0 {
				return nil, false
			}
			val, after = after[1:1+end], after[2+end:]
		} else {
			val, after, _ = strings.Cut(after, ",")
			after = "," + after
		}
		params[strings.ToLower(key)] = val
		rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(after), ","))
	}
	return params, true
}
