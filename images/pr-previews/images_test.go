package main

import (
	"context"
	"maps"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/registry"
)

func TestRegistryMissing(t *testing.T) {
	srv := httptest.NewServer(registry.New(registry.Logger(discardLogger())))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	app := Image{Container: "api", Repository: host + "/holos-run/onyx-app"}
	web := Image{Container: "web", Repository: host + "/holos-run/onyx-web"}

	const (
		both    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		indexes = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		appOnly = "cccccccccccccccccccccccccccccccccccccccc"
		none    = "dddddddddddddddddddddddddddddddddddddddd"
	)
	pushImage(t, app.Ref(both), false)
	pushImage(t, web.Ref(both), false)
	pushImage(t, app.Ref(indexes), true)
	pushImage(t, web.Ref(indexes), true)
	pushImage(t, app.Ref(appOnly), false)

	tests := []struct {
		name         string
		sha          string
		wantResolved []string
		wantMissing  []string
	}{
		{name: "both images", sha: both, wantResolved: []string{"api", "web"}},
		{name: "both indexes", sha: indexes, wantResolved: []string{"api", "web"}},
		{name: "web missing", sha: appOnly, wantResolved: []string{"api"}, wantMissing: []string{web.Ref(appOnly)}},
		{name: "none", sha: none, wantMissing: []string{app.Ref(none), web.Ref(none)}},
	}
	r := &Registry{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			refs, missing, err := r.Resolve(context.Background(), []Image{app, web}, tt.sha)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(missing, tt.wantMissing) {
				t.Errorf("missing = %q, want %q", missing, tt.wantMissing)
			}
			if got := slices.Sorted(maps.Keys(refs)); !slices.Equal(got, tt.wantResolved) {
				t.Errorf("resolved %q, want %q", got, tt.wantResolved)
			}
			for c, ref := range refs {
				img := app
				if c == "web" {
					img = web
				}
				prefix := img.Ref(tt.sha) + "@sha256:"
				if !strings.HasPrefix(ref, prefix) || len(ref) != len(prefix)+64 {
					t.Errorf("ref of %s = %q, want %s<digest>", c, ref, prefix)
				}
			}
		})
	}
}

func TestRegistryUnreachable(t *testing.T) {
	srv := httptest.NewServer(registry.New(registry.Logger(discardLogger())))
	host := strings.TrimPrefix(srv.URL, "http://")
	srv.Close()
	r := &Registry{}
	if _, _, err := r.Resolve(context.Background(), []Image{{Container: "api", Repository: host + "/x"}}, "abc"); err == nil {
		t.Error("an unreachable registry is not an error")
	}
}
