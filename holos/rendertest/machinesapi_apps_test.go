package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// appsRole is the ClusterRole machines-api gets for its App records
// (MachinesAPI.appRecords).
const appsRole = "machines-api-apps"

// appsRoleRules are the rules appsRole must have, as group/resource: verbs.
var appsRoleRules = map[string][]string{
	"machines.holos.run/apps":      {"create", "get", "list", "watch", "delete"},
	"quay.holos.run/organizations": {"get"},
}

// appRecordsRender is what a render of machines-api holds of the App
// records: appsRole's rules, whether its binding names the server, and the
// app caps in the rules ConfigMap, absent when it has none.
type appRecordsRender struct {
	rules   map[string][]string
	bound   bool
	perUser *int
	total   *int
}

func readAppRecords(t *testing.T, objects []renderedObject) appRecordsRender {
	t.Helper()
	var got appRecordsRender
	for _, o := range objects {
		switch {
		case o.Kind == "ClusterRole" && o.Metadata.Name == appsRole:
			got.rules = map[string][]string{}
			for _, r := range o.Rules {
				for _, g := range r.APIGroups {
					for _, res := range r.Resources {
						got.rules[g+"/"+res] = r.Verbs
					}
				}
			}
		case o.Kind == "ClusterRoleBinding" && o.Metadata.Name == appsRole:
			got.bound = o.RoleRef.Name == appsRole && len(o.Subjects) == 1 &&
				o.Subjects[0].Kind == "ServiceAccount" && o.Subjects[0].Name == "machines-api" && o.Subjects[0].Namespace == "machines-api"
		case o.Kind == "ConfigMap" && o.Metadata.Name == "machines-api-rules":
			var rules struct {
				MaxAppsPerMember *int `json:"maxAppsPerMember"`
				MaxApps          *int `json:"maxApps"`
			}
			if err := json.Unmarshal([]byte(o.Data["rules.json"]), &rules); err != nil {
				t.Fatalf("machines-api-rules: %v", err)
			}
			got.perUser, got.total = rules.MaxAppsPerMember, rules.MaxApps
		}
	}
	return got
}

// TestMachinesAPIAppRecords checks the App records' grant and caps follow
// the pinned release: in the committed render, where no cluster pins 0.18.0
// yet, no cluster has the ClusterRole or the caps, which an older release
// would refuse to start on; and, with RENDERTEST_TOOLS=1, in renders of a
// copy of the module that pins 0.18.0 on marina, which names
// app-definition, and on shipyard, which does not: both carry the caps, 3
// and 25, and marina alone the ClusterRole, bound to the server.
func TestMachinesAPIAppRecords(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		got := readAppRecords(t, readRenderedObjects(t, dir))
		if got.rules != nil || got.bound || got.perUser != nil || got.total != nil {
			t.Errorf("%s: before 0.18.0 machines-api has App records: %+v", cluster, got)
		}
	}

	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render with machines-api 0.18.0 pinned, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	reVersion := regexp.MustCompile(`(machinesAPI: \{\n\t\tversion: +)"[0-9.]+"`)
	files := map[string]string{}
	for _, cluster := range []string{"marina", "shipyard"} {
		name := filepath.Join("pins", cluster+".cue")
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		if !reVersion.Match(data) {
			t.Fatalf("%s pins no machinesAPI version", name)
		}
		files[name] = reVersion.ReplaceAllString(string(data), `$1"0.18.0"`)
	}
	// The release's CRDs are not vendored yet; 0.17.0's stand in.
	crds, err := os.ReadFile(filepath.Join("..", "components", "machines-api", "vendor", "0.17.0", "machines-api-crds-v0.17.0.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	files[filepath.Join("components", "machines-api", "vendor", "0.18.0", "machines-api-crds-v0.18.0.yaml")] = string(crds)
	dir := module(t, files)
	for cluster, wantRole := range map[string]bool{"marina": true, "shipyard": false} {
		t.Run(cluster, func(t *testing.T) {
			if out, err := run(dir, "holos", "render", "component", "./components/machines-api",
				"-t", "clusterName="+cluster, "-t", "holos_component_name=machines-api", "--write-to", "rendered-"+cluster); err != nil {
				t.Fatalf("holos render component machines-api: %v:\n%s", err, out)
			}
			got := readAppRecords(t, readRenderedObjects(t, filepath.Join(dir, "rendered-"+cluster, "clusters", cluster, "components", "machines-api")))
			if got.perUser == nil || *got.perUser != 3 || got.total == nil || *got.total != 25 {
				t.Errorf("app caps = %v, %v, want 3 and 25", got.perUser, got.total)
			}
			if !wantRole {
				if got.rules != nil || got.bound {
					t.Errorf("a cluster without app-definition has %s: %+v", appsRole, got)
				}
				return
			}
			if !got.bound {
				t.Errorf("%s is not bound to machines-api alone", appsRole)
			}
			if len(got.rules) != len(appsRoleRules) {
				t.Errorf("%s rules = %v, want %v", appsRole, got.rules, appsRoleRules)
			}
			for key, verbs := range appsRoleRules {
				if !slices.Equal(got.rules[key], verbs) {
					t.Errorf("%s on %s = %v, want %v", appsRole, key, got.rules[key], verbs)
				}
			}
			for key := range got.rules {
				if strings.Contains(key, "secrets") {
					t.Errorf("%s reaches %s", appsRole, key)
				}
			}
		})
	}
}
