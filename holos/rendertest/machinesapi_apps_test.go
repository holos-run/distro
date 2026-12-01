package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// appsRole is the ClusterRole machines-api gets for its App records
// (MachinesAPI.appRecords).
const appsRole = "machines-api-apps"

// appsRoleRules are the rules appsRole must have, as group/resource: verbs,
// for a release that does not destroy Apps; one that does,
// destroysApps, also has delete on Apps.
var appsRoleRules = map[string][]string{
	"machines.holos.run/apps":      {"create", "get", "list"},
	"quay.holos.run/organizations": {"get"},
}

// wantAppsRoleRules is appsRoleRules for a release that destroys Apps or
// does not.
func wantAppsRoleRules(destroys bool) map[string][]string {
	want := map[string][]string{}
	for k, v := range appsRoleRules {
		want[k] = slices.Clone(v)
	}
	if destroys {
		want["machines.holos.run/apps"] = append(want["machines.holos.run/apps"], "delete")
	}
	return want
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

// reMachinesAPIVersion is a cluster's machines-api pin in pins/<cluster>.cue.
var reMachinesAPIVersion = regexp.MustCompile(`(machinesAPI: \{\n\t\tversion: +)"([0-9]+)\.([0-9]+)\.[0-9]+"`)

// writesAppRecords reports whether a cluster's pins name a machines-api
// release that writes App records, 0.18.0 or later.
func writesAppRecords(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 18)
}

// destroysApps reports whether a cluster's pins name a machines-api
// release that serves fly apps destroy, 0.20.0 or later.
func destroysApps(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 20)
}

// pinnedAtLeast reports whether a cluster's pins name a machines-api
// release 0.<minor>.0 or later.
func pinnedAtLeast(t *testing.T, pins string, minor int) bool {
	t.Helper()
	m := reMachinesAPIVersion.FindStringSubmatch(pins)
	if m == nil {
		t.Fatal("the pins name no machinesAPI version")
	}
	gotMajor, _ := strconv.Atoi(m[2])
	gotMinor, _ := strconv.Atoi(m[3])
	return gotMajor > 0 || gotMinor >= minor
}

// checkAppRecords checks a render of machines-api against what the
// cluster's release and components ask for: the caps, 3 and 25, from
// 0.18.0, and the ClusterRole, bound to the server, from 0.18.0 on a
// cluster that names app-definition, with delete on Apps from 0.20.0.
func checkAppRecords(t *testing.T, cluster string, got appRecordsRender, release, destroys, definition bool) {
	t.Helper()
	if !release {
		if got.rules != nil || got.bound || got.perUser != nil || got.total != nil {
			t.Errorf("%s: machines-api before 0.18.0 has App records: %+v", cluster, got)
		}
		return
	}
	if got.perUser == nil || *got.perUser != 3 || got.total == nil || *got.total != 25 {
		t.Errorf("%s: app caps = %v, %v, want 3 and 25", cluster, got.perUser, got.total)
	}
	if !definition {
		if got.rules != nil || got.bound {
			t.Errorf("%s: a cluster without app-definition has %s: %+v", cluster, appsRole, got)
		}
		return
	}
	if !got.bound {
		t.Errorf("%s: %s is not bound to machines-api alone", cluster, appsRole)
	}
	want := wantAppsRoleRules(destroys)
	if len(got.rules) != len(want) {
		t.Errorf("%s: %s rules = %v, want %v", cluster, appsRole, got.rules, want)
	}
	for key, verbs := range want {
		if !slices.Equal(got.rules[key], verbs) {
			t.Errorf("%s: %s on %s = %v, want %v", cluster, appsRole, key, got.rules[key], verbs)
		}
	}
	for key := range got.rules {
		if strings.Contains(key, "secrets") {
			t.Errorf("%s: %s reaches %s", cluster, appsRole, key)
		}
	}
}

// TestMachinesAPIAppRecords checks the App records' grant and caps follow
// the pinned release, which an older release would refuse to start on: in
// the committed render, where marina, which names app-definition, pins
// 0.18.0 or later and shipyard an older release; and, with
// RENDERTEST_TOOLS=1, in a render of a copy of the module that pins
// marina's release on shipyard, which names no app-definition, so it gets the caps alone.
func TestMachinesAPIAppRecords(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = os.Stat(filepath.Join(filepath.Dir(dir), "app-definition"))
		release, definition := writesAppRecords(t, string(pins)), err == nil
		seen[cluster] = release && definition
		checkAppRecords(t, cluster, readAppRecords(t, readRenderedObjects(t, dir)), release, destroysApps(t, string(pins)), definition)
	}
	if !seen["marina"] {
		t.Errorf("marina does not both pin machines-api 0.18.0 or later and name app-definition")
	}

	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render shipyard with marina's machines-api release pinned, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	name := filepath.Join("pins", "shipyard.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	if writesAppRecords(t, string(data)) {
		t.Skip("shipyard already pins 0.18.0 or later, which the committed render checks")
	}
	// The release marina pins, whose CRDs are vendored, and which writes
	// App records.
	marina, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	m := reMachinesAPIVersion.FindSubmatch(marina)
	if m == nil {
		t.Fatal("marina pins no machines-api version")
	}
	version := string(m[0][len(m[1]):]) // the quoted version
	pinned := reMachinesAPIVersion.ReplaceAllString(string(data), `$1`+version)
	dir := module(t, map[string]string{name: pinned})
	if out, err := run(dir, "holos", "render", "component", "./components/machines-api",
		"-t", "clusterName=shipyard", "-t", "holos_component_name=machines-api", "--write-to", "rendered-shipyard"); err != nil {
		t.Fatalf("holos render component machines-api: %v:\n%s", err, out)
	}
	got := readAppRecords(t, readRenderedObjects(t, filepath.Join(dir, "rendered-shipyard", "clusters", "shipyard", "components", "machines-api")))
	checkAppRecords(t, "shipyard", got, true, destroysApps(t, string(marina)), false)
}
