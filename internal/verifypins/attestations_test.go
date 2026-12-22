package verifypins

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/snappy"
)

// TestGitHubBundles reads a list with an inline bundle, a bundle named by
// bundle_url, and a second page, sends the token to the API alone, and
// maps a 404 to no attestations.
func TestGitHubBundles(t *testing.T) {
	var srv *httptest.Server
	var bundleAuth []string
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/holos-run/controller/attestations/"+ctrl0231, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("API Authorization %q", got)
		}
		if r.URL.Query().Get("page") == "2" {
			fmt.Fprint(w, `{"attestations":[{"bundle":{"n": 3}}]}`)
			return
		}
		w.Header().Set("Link", fmt.Sprintf(`<%s/repos/holos-run/controller/attestations/%s?per_page=100&page=2>; rel="next"`, srv.URL, ctrl0231))
		fmt.Fprintf(w, `{"attestations":[{"bundle":{"n": 1}},{"bundle":null,"bundle_url":"%s/blob?sig=secret"}]}`, srv.URL)
	})
	mux.HandleFunc("/blob", func(w http.ResponseWriter, r *http.Request) {
		bundleAuth = append(bundleAuth, r.Header.Get("Authorization"))
		w.Write(snappy.Encode(nil, []byte(`{"n": 2}`)))
	})
	mux.HandleFunc("/repos/holos-run/controller/attestations/"+unknown, http.NotFound)
	mux.HandleFunc("/repos/holos-run/controller/attestations/"+ctrl0230, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1700000000")
		w.WriteHeader(http.StatusForbidden)
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	g := newGitHub(func(k string) string {
		if k == "GH_TOKEN" {
			return "tok"
		}
		return ""
	})
	g.api = srv.URL
	got, err := g.bundles(context.Background(), "holos-run/controller", ctrl0231)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\"n\":1}\n{\"n\":2}\n{\"n\":3}\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(bundleAuth) != 1 || bundleAuth[0] != "" {
		t.Errorf("bundle_url got Authorization %q, want none", bundleAuth)
	}

	if _, err := g.bundles(context.Background(), "holos-run/controller", unknown); !errors.Is(err, errNoAttestations) {
		t.Errorf("404: got %v", err)
	}

	g.token = ""
	_, err = g.bundles(context.Background(), "holos-run/controller", ctrl0230)
	if err == nil || !strings.Contains(err.Error(), "rate limit") || !strings.Contains(err.Error(), "GH_TOKEN") {
		t.Errorf("rate limit: got %v", err)
	}
}

// TestGitHubAnonymous sends no Authorization header without GH_TOKEN.
func TestGitHubAnonymous(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			t.Errorf("anonymous call sent Authorization")
		}
		fmt.Fprint(w, `{"attestations":[]}`)
	}))
	defer srv.Close()
	g := newGitHub(func(string) string { return "" })
	g.api = srv.URL
	if _, err := g.bundles(context.Background(), "holos-run/controller", ctrl0231); !errors.Is(err, errNoAttestations) {
		t.Errorf("empty list: got %v", err)
	}
}

func TestNextLink(t *testing.T) {
	h := `<https://api.github.com/x?page=2>; rel="next", <https://api.github.com/x?page=5>; rel="last"`
	if got := nextLink(h); got != "https://api.github.com/x?page=2" {
		t.Errorf("got %q", got)
	}
	if got := nextLink(`<https://api.github.com/x?page=1>; rel="prev"`); got != "" {
		t.Errorf("got %q", got)
	}
}

// TestGitHubRefusedToken: a token GitHub refuses, such as an expired one, is
// dropped, and the call made without it.
func TestGitHubRefusedToken(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"attestations":[{"bundle":{"n": 1}}]}`)
	}))
	defer srv.Close()
	g := newGitHub(func(string) string { return "old" })
	g.api = srv.URL
	for range 2 {
		if b, err := g.bundles(context.Background(), "holos-run/controller", ctrl0231); err != nil || string(b) != "{\"n\":1}\n" {
			t.Errorf("got %q, %v", b, err)
		}
	}
	if want := []string{"Bearer old", "", ""}; !slices.Equal(auth, want) {
		t.Errorf("Authorization %q, want %q", auth, want)
	}
}

func TestLimitedUntil(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for _, tc := range []struct {
		name   string
		status int
		header map[string]string
		want   time.Time
		ok     bool
	}{
		{"primary", 403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1700001800"}, now.Add(30 * time.Minute), true},
		{"primary, no reset", 429, map[string]string{"X-RateLimit-Remaining": "0"}, now.Add(time.Hour), true},
		{"secondary", 429, map[string]string{"Retry-After": "60", "X-RateLimit-Remaining": "12"}, now.Add(time.Minute), true},
		{"forbidden", 403, map[string]string{"X-RateLimit-Remaining": "12"}, time.Time{}, false},
		{"the last call allowed", 200, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "1700001800"}, time.Time{}, false},
	} {
		resp := &http.Response{StatusCode: tc.status, Header: http.Header{}}
		for k, v := range tc.header {
			resp.Header.Set(k, v)
		}
		if got, ok := limitedUntil(resp, now); ok != tc.ok || !got.Equal(tc.want) {
			t.Errorf("%s: got %v, %v; want %v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}
