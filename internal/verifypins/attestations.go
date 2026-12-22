package verifypins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/snappy"
)

// attestationSource is the sigstore bundles of the attestations a
// repository holds for a digest, as JSON lines, the form gh attestation
// verify --bundle reads.
type attestationSource interface {
	bundles(ctx context.Context, repo, digest string) ([]byte, error)
}

// errNoAttestations is GitHub's answer for a digest the repository holds no
// attestation of.
var errNoAttestations = errors.New("no attestations found")

// github reads attestations from GitHub's REST API,
// GET /repos/{owner}/{repo}/attestations/{subject_digest}, which answers
// without a token for a public repository. Both repositories verify-pins
// checks are public, so a worker needs no GitHub credential: gh verifies
// the bundles offline, against the public-good Sigstore root it fetches
// with TUF. A token in GH_TOKEN, where there is one, as in CI, is sent to
// raise the API's rate limit from 60 calls an hour, and nothing more: one
// GitHub refuses, such as an expired one, is dropped, and the call made again
// without it.
type github struct {
	client *http.Client
	api    string // https://api.github.com, or a test server
	token  string
}

func newGitHub(getenv func(string) string) *github {
	return &github{
		client: &http.Client{Timeout: 30 * time.Second},
		api:    "https://api.github.com",
		token:  getenv("GH_TOKEN"),
	}
}

// rateLimitError is GitHub's answer to a call over its rate limit: until is
// when it takes calls again.
type rateLimitError struct {
	where, status, hint string
	until               time.Time
}

func (e *rateLimitError) Error() string {
	return fmt.Sprintf("GET %s: %s: GitHub's rate limit is spent until %s%s", e.where, e.status, e.until.UTC().Format(time.RFC3339), e.hint)
}

// limitedUntil is when GitHub takes calls again, by the headers of a 403 or a
// 429 that a rate limit gave: X-RateLimit-Reset where none of the hour's
// calls remain, or Retry-After, which its secondary limits send. It is false
// for a refusal that is no limit's.
func limitedUntil(resp *http.Response, now time.Time) (time.Time, bool) {
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return time.Time{}, false
	}
	if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s >= 0 {
		return now.Add(time.Duration(s) * time.Second), true
	}
	if resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if s, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			return time.Unix(s, 0), true
		}
		return now.Add(time.Hour), true
	}
	return time.Time{}, false
}

// maxBundle bounds one bundle, and maxPage one page of the list: a
// sigstore bundle is a few kilobytes.
const (
	maxBundle = 4 << 20
	maxPage   = 32 << 20
)

func (g *github) bundles(ctx context.Context, repo, digest string) ([]byte, error) {
	next := fmt.Sprintf("%s/repos/%s/attestations/%s?per_page=100", g.api, repo, url.PathEscape(digest))
	var out bytes.Buffer
	for page := 0; next != ""; page++ {
		if page == 10 {
			return nil, fmt.Errorf("GET %s: more than 10 pages of attestations", next)
		}
		body, link, err := g.get(ctx, next, true)
		if err != nil {
			return nil, err
		}
		var list struct {
			Attestations []struct {
				Bundle    json.RawMessage `json:"bundle"`
				BundleURL string          `json:"bundle_url"`
			} `json:"attestations"`
		}
		if err := json.Unmarshal(body, &list); err != nil {
			return nil, fmt.Errorf("GET %s: %w", next, err)
		}
		for _, a := range list.Attestations {
			b := a.Bundle
			if len(b) == 0 || string(b) == "null" {
				// GitHub may leave a large bundle out of the list and
				// name it by bundle_url, snappy-compressed, as gh reads it.
				if a.BundleURL == "" {
					return nil, fmt.Errorf("GET %s: an attestation with neither bundle nor bundle_url", next)
				}
				if b, err = g.bundleAt(ctx, a.BundleURL); err != nil {
					return nil, err
				}
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, b); err != nil {
				return nil, fmt.Errorf("GET %s: a bundle that is not JSON: %w", next, err)
			}
			out.Write(compact.Bytes())
			out.WriteByte('\n')
		}
		next = nextLink(link)
	}
	if out.Len() == 0 {
		return nil, errNoAttestations
	}
	return out.Bytes(), nil
}

// bundleAt fetches a bundle from its bundle_url, a pre-signed storage URL
// that takes no GitHub token.
func (g *github) bundleAt(ctx context.Context, u string) ([]byte, error) {
	body, _, err := g.get(ctx, u, false)
	if err != nil {
		return nil, err
	}
	n, err := snappy.DecodedLen(body)
	if err != nil || n > maxBundle {
		return nil, fmt.Errorf("bundle_url: not a snappy block of at most %d bytes", maxBundle)
	}
	b, err := snappy.Decode(nil, body)
	if err != nil {
		return nil, fmt.Errorf("bundle_url: %w", err)
	}
	return b, nil
}

func (g *github) get(ctx context.Context, u string, api bool) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, "", err
	}
	// The bundle URL is not GitHub's API, so it gets no token: its host
	// is a storage account that must never see one.
	if api {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
		if g.token != "" {
			req.Header.Set("Authorization", "Bearer "+g.token)
		}
	}
	resp, err := g.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPage))
	if err != nil {
		return nil, "", err
	}
	where := u
	if !api {
		where = "bundle_url" // pre-signed: keep its signature out of messages
	}
	until, limited := limitedUntil(resp, time.Now())
	switch {
	case resp.StatusCode == http.StatusNotFound && api:
		return nil, "", errNoAttestations
	case resp.StatusCode == http.StatusUnauthorized && api && g.token != "":
		fmt.Fprintln(os.Stderr, "verify-pins: GitHub refused the token in GH_TOKEN; reading the attestations without one")
		g.token = ""
		return g.get(ctx, u, api)
	case limited && api:
		hint := ""
		if g.token == "" {
			hint = "; set GH_TOKEN to a read-only token to raise the limit"
		}
		return nil, "", &rateLimitError{where: where, status: resp.Status, hint: hint, until: until}
	case resp.StatusCode != http.StatusOK:
		return nil, "", fmt.Errorf("GET %s: %s", where, resp.Status)
	}
	return body, resp.Header.Get("Link"), nil
}

// nextLink is the rel="next" URL of a Link header, or empty.
func nextLink(h string) string {
	for _, part := range strings.Split(h, ",") {
		target, params, ok := strings.Cut(part, ";")
		if !ok || !strings.Contains(params, `rel="next"`) {
			continue
		}
		target = strings.TrimSpace(target)
		return strings.TrimSuffix(strings.TrimPrefix(target, "<"), ">")
	}
	return ""
}

// writeBundles writes the bundles to a file in a new directory, for gh's
// --bundle, and returns the file and a function that removes the directory.
func writeBundles(b []byte) (string, func(), error) {
	dir, err := os.MkdirTemp("", "verify-pins-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	path := dir + "/bundles.jsonl"
	if err := os.WriteFile(path, b, 0o600); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}
