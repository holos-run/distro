package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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

// appKindsRole is the ClusterRole machines-api gets for the kinds of app
// (MachinesAPI.appKinds), from the release that reads them, whatever the
// cluster's components, and appKindsRoleRules its rules: the AppKinds,
// their status alone, and the KRO definitions they name. App's records'
// grant is appsRole's; a cluster that registers another kind adds get,
// list, create and delete on its records (wantKindRules). From 0.44.0 the
// AppKinds are in machines-api's namespace, and their rules,
// appKindObjectRules, are in a Role there of the same name instead
// (TestMachinesAPIKindsNamespace).
const appKindsRole = "machines-api-app-kinds"

var appKindsRoleRules = map[string][]string{
	"kro.run/resourcegraphdefinitions": {"get"},
}

var appKindObjectRules = map[string][]string{
	"machines.holos.run/appkinds":        {"get", "list", "watch"},
	"machines.holos.run/appkinds/status": {"get", "update", "patch"},
}

// dataServiceKindObjectRules are the server's grant of the DataServiceKinds,
// from the release that reads them (MachinesAPI.dataServiceKinds), beside
// appKindObjectRules.
var dataServiceKindObjectRules = map[string][]string{
	"machines.holos.run/dataservicekinds":        {"get", "list", "watch"},
	"machines.holos.run/dataservicekinds/status": {"get", "update", "patch"},
}

// wantKindRules is appKindsRoleRules, with appKindObjectRules unless the
// AppKinds are namespaced, and with the records of the other kinds a
// cluster registers, by their plurals, which the release that writes them
// creates and deletes, and, from 0.37.0 (marks), patches with a root's
// ready mark (MachinesAPI.appKinds.marksReady).
func wantKindRules(namespaced, marks bool, plurals ...string) map[string][]string {
	want := map[string][]string{}
	for k, v := range appKindsRoleRules {
		want[k] = slices.Clone(v)
	}
	if !namespaced {
		for k, v := range appKindObjectRules {
			want[k] = slices.Clone(v)
		}
	}
	for _, p := range plurals {
		want["machines.holos.run/"+p] = []string{"get", "list", "create", "delete"}
		if marks {
			want["machines.holos.run/"+p] = append(want["machines.holos.run/"+p], "patch")
		}
	}
	return want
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

// wantPerMember is each cluster's cap of apps a member may have created
// (providers.machinesAPI.apps.perMember, clusters.cue): marina's is raised for the
// Preview_Environments run, and so is treasury's, which runs the same demos;
// the rest keep the default, 3.
var wantPerMember = map[string]int{"marina": 10, "treasury": 10}

// readsKinds reports whether a cluster's pins name a machines-api release
// that reads the kinds of app, 0.24.0 or later.
func readsKinds(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 24)
}

// appRecordsRender is what a render of machines-api holds of the App
// records: appsRole's rules, whether its binding names the server, and the
// app caps in the rules ConfigMap, absent when it has none.
type appRecordsRender struct {
	rules map[string][]string
	bound bool
	// kindRules and kindsBound are appKindsRole's.
	kindRules  map[string][]string
	kindsBound bool
	perUser    *int
	total      *int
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
		case o.Kind == "ClusterRole" && o.Metadata.Name == appKindsRole:
			got.kindRules = map[string][]string{}
			for _, r := range o.Rules {
				for _, g := range r.APIGroups {
					for _, res := range r.Resources {
						got.kindRules[g+"/"+res] = r.Verbs
					}
				}
			}
		case o.Kind == "ClusterRoleBinding" && o.Metadata.Name == appKindsRole:
			got.kindsBound = o.RoleRef.Name == appKindsRole && len(o.Subjects) == 1 &&
				o.Subjects[0].Kind == "ServiceAccount" && o.Subjects[0].Name == "machines-api" && o.Subjects[0].Namespace == "machines-api"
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
// cluster's release and components ask for: the caps, the cluster's
// perMember (wantPerMember, else 3) and 25, from 0.18.0, and the
// ClusterRole, bound to the server, from 0.18.0 on a cluster that names
// app-definition, with delete on Apps from 0.20.0; and appKindsRole from
// 0.24.0, on every cluster, without the AppKinds' own rules where they are
// namespaced.
func checkAppRecords(t *testing.T, cluster string, got appRecordsRender, release, destroys, kinds, namespaced, definition, marks bool, otherRecords ...string) {
	t.Helper()
	wantKinds := wantKindRules(namespaced, marks, otherRecords...)
	switch {
	case kinds && (!got.kindsBound || !reflect.DeepEqual(got.kindRules, wantKinds)):
		t.Errorf("%s: %s = %v, bound %v; want %v, bound to machines-api alone", cluster, appKindsRole, got.kindRules, got.kindsBound, wantKinds)
	case !kinds && (got.kindRules != nil || got.kindsBound):
		t.Errorf("%s: machines-api before 0.24.0 has %s", cluster, appKindsRole)
	}
	if !release {
		if got.rules != nil || got.bound || got.perUser != nil || got.total != nil {
			t.Errorf("%s: machines-api before 0.18.0 has App records: %+v", cluster, got)
		}
		return
	}
	perMember := 3
	if n, ok := wantPerMember[cluster]; ok {
		perMember = n
	}
	if got.perUser == nil || *got.perUser != perMember || got.total == nil || *got.total != 25 {
		t.Errorf("%s: app caps = %v, %v, want %d and 25", cluster, deref(got.perUser), deref(got.total), perMember)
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
		// The onyx-standalone kind, where the cluster registers it
		// (TestOnyxStandaloneRendered).
		var others []string
		if _, err := os.Stat(filepath.Join(dir, "appkind-"+onyxKind+".yaml")); err == nil {
			others = append(others, onyxPlural)
		}
		// The persistence layer's kinds, where the cluster registers them
		// (TestPersistenceLayerRendered).
		if _, err := os.Stat(filepath.Join(dir, "appkind-"+layerKind+".yaml")); err == nil {
			others = append(others, "persistencelayers", "layerapps", "onyxpreviews", "onyxlives")
		}
		if _, err := os.Stat(filepath.Join(dir, "appkind-"+layerV2Kind+".yaml")); err == nil {
			others = append(others, layerV2Plural)
		}
		if _, err := os.Stat(filepath.Join(dir, "appkind-"+onyxV2Kind+".yaml")); err == nil {
			others = append(others, onyxV2Plural)
		}
		checkAppRecords(t, cluster, readAppRecords(t, readRenderedObjects(t, dir)), release, destroysApps(t, string(pins)), readsKinds(t, string(pins)), definition && namespacesKinds(t, string(pins)), definition, pinnedAtLeast(t, string(pins), 37), others...)
	}
	if !seen["marina"] {
		t.Errorf("marina does not both pin machines-api 0.18.0 or later and name app-definition")
	}

	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render shipyard with marina's machines-api release pinned, with cue and holos on PATH", toolsVar)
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
	checkAppRecords(t, "shipyard", got, true, destroysApps(t, string(marina)), readsKinds(t, string(marina)), false, false, pinnedAtLeast(t, string(marina), 37))
}

// deref is *p, or -1 for nil.
func deref(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}
