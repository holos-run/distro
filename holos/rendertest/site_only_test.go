package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSiteOnlyNotCommitted checks that the committed render holds no file of
// a site's own component (siteOnly, registry.cue), holos-api: neither its
// directory nor its Application, on any cluster, so the public tree carries
// none of it and the site's render adds both (cmd/promote, A site's own
// components). The render of a cluster that the site owns is the site's.
func TestSiteOnlyNotCommitted(t *testing.T) {
	for _, pattern := range []string{
		filepath.Join("..", "deploy", "clusters", "*", "components", "holos-api"),
		filepath.Join("..", "deploy", "clusters", "*", "components", "argocd-apps", "application-holos-api.yaml"),
	} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			if cluster, _, _ := strings.Cut(strings.TrimPrefix(f, filepath.Join("..", "deploy", "clusters")+"/"), "/"); slices.Contains(site.owns, cluster) {
				continue
			}
			t.Errorf("%s is in the committed render, but holos-api is the site's own component", f)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "components", "holos-api")); err == nil && len(site.owns) == 0 {
		t.Error("holos/components/holos-api is in the module, but holos-api is the site's own component, whose directory the site adds")
	}
}
