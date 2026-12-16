package rendertest

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestHolosAPIRoles checks the Holos API's ClusterRoles, holos-api-viewer,
// -editor and -admin (HolosAPI.roles, components/holos-api.cue), on every
// cluster that renders holos-api: each grants verbs on the API's virtual
// subresources alone, <resource>/api in api.holos.run, which no object has,
// so binding one to a claim's viewer or editor group (components/project)
// gives the group nothing in Kubernetes, which TestClaimMachinesAPIRender
// takes as given. A cluster that renders no holos-api has nothing to check.
func TestHolosAPIRoles(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "holos-api"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		found := map[string]bool{}
		for _, o := range readRenderedObjects(t, dir) {
			if o.Kind != "ClusterRole" || !strings.HasPrefix(o.Metadata.Name, "holos-api-") {
				continue
			}
			found[o.Metadata.Name] = true
			for _, r := range o.Rules {
				if len(r.APIGroups) != 1 || r.APIGroups[0] != "api.holos.run" {
					t.Errorf("%s: ClusterRole %s grants on API groups %v, want api.holos.run alone", cluster, o.Metadata.Name, r.APIGroups)
				}
				for _, res := range r.Resources {
					if !strings.HasSuffix(res, "/api") {
						t.Errorf("%s: ClusterRole %s grants on %s, which is no virtual subresource <resource>/api", cluster, o.Metadata.Name, res)
					}
				}
			}
		}
		for _, name := range []string{"holos-api-viewer", "holos-api-editor", "holos-api-admin"} {
			if !found[name] {
				t.Errorf("%s: holos-api renders no ClusterRole %s", cluster, name)
			}
		}
	}
}
