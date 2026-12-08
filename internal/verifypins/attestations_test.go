package verifypins

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
