package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestSiteOnlyNotCommitted checks that the committed render holds no file of
// a component that only a site or a fork has (siteOnly, registry.cue), holos-api:
// neither its directory nor its Application, on any cluster, so the public tree
// carries none of the package, which has a license of its own (docs/packages.md).
// The render of a cluster that the site owns is the site's, and a fork, which
// commits fork.cue, may hold the component itself.
func TestSiteOnlyNotCommitted(t *testing.T) {
	if fileExists(filepath.Join("..", "fork.cue")) {
		t.Skip("a fork adds the components it wants (docs/packages.md)")
	}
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
			t.Errorf("%s is in the committed render, but the distro does not have holos-api (docs/packages.md)", f)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "components", "holos-api")); err == nil && len(site.owns) == 0 {
		t.Error("holos/components/holos-api is in the module, but the distro does not have holos-api: a fork or a site adds it (docs/packages.md)")
	}
}
