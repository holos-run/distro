package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// dataServicesPolicy is the DENY each opted-in claim's namespace gets for
// its data ports (MachinesAPI.dataServices.policy), and egressPrincipal the
// mesh identity of Substrate's egress gateway, which it lets through.
const (
	dataServicesPolicy = "data-services"
	egressPrincipal    = "cluster.local/ns/ate-system/sa/atenet-egress"
	dataServicesEnv    = "MACHINES_API_DATA_SERVICES"
	dataPortsEnv       = "MACHINES_API_DATA_SERVICE_PORTS"
)

// dataPorts are the data ports, machines-api's list and the DENY's alike
// (MachinesAPI.dataServices.ports).
var dataPorts = []any{"5432", "6379", "6432"}

// writesDataServiceRules reports whether a cluster's pins name a
// machines-api release that writes the data services' tls_passthrough
// rules, 0.28.0 or later, with secrets on, which put the egress gateway in
// the mesh.
func writesDataServiceRules(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 28) && strings.Contains(pins, "secrets:       true")
}

// TestMachinesAPIDataServices checks the data services follow the pinned
// release: the server gets MACHINES_API_DATA_SERVICES, each opted-in
// claim's Role get and list of Services, and its namespace and every App
// record's the data ports' DENY, only where the release writes the rules,
// 0.28.0, with the egress gateway in the mesh.
func TestMachinesAPIDataServices(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	for _, dir := range dirs {
		components := filepath.Dir(dir)
		cluster := filepath.Base(filepath.Dir(components))
		pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
		if err != nil {
			t.Fatal(err)
		}
		writes := writesDataServiceRules(t, string(pins))
		checkDataServicesRender(t, cluster, components, writes)
	}
}

// checkDataServicesRender checks a cluster's rendered components for the
// data services, on or off.
func checkDataServicesRender(t *testing.T, cluster, components string, on bool) {
	t.Helper()
	env, ports := false, ""
	for _, o := range readRenderedObjects(t, filepath.Join(components, "machines-api")) {
		if o.Kind != "Deployment" || o.Metadata.Name != "machines-api" {
			continue
		}
		for _, c := range o.Spec.Template.Spec.Containers {
			for _, e := range c.Env {
				switch e.Name {
				case dataServicesEnv:
					env = e.Value == "true"
				case dataPortsEnv:
					ports = e.Value
				}
			}
		}
	}
	if env != on {
		t.Errorf("%s: machines-api %s = %v, want %v", cluster, dataServicesEnv, env, on)
	}
	if want := map[bool]string{true: "5432,6379,6432"}[on]; ports != want {
		t.Errorf("%s: machines-api %s = %q, want %q", cluster, dataPortsEnv, ports, want)
	}
	roles, err := filepath.Glob(filepath.Join(components, "project-*", "role-machines-api.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range roles {
		project := filepath.Dir(file)
		var verbs, sliceVerbs []string
		for _, o := range readRenderedObjects(t, project) {
			if o.Kind != "Role" || o.Metadata.Name != "machines-api" {
				continue
			}
			for _, r := range o.Rules {
				if len(r.ResourceNames) != 0 && (slices.Contains(r.Resources, "services") || slices.Contains(r.Resources, "endpointslices")) {
					t.Errorf("%s: %s names %v %v", cluster, file, r.Resources, r.ResourceNames)
				}
				switch {
				case slices.Equal(r.APIGroups, []string{""}) && slices.Equal(r.Resources, []string{"services"}):
					verbs = r.Verbs
				case slices.Equal(r.APIGroups, []string{"discovery.k8s.io"}) && slices.Equal(r.Resources, []string{"endpointslices"}):
					sliceVerbs = r.Verbs
				}
			}
		}
		switch {
		case on && (!slices.Equal(verbs, []string{"get", "list"}) || !slices.Equal(sliceVerbs, []string{"list"})):
			t.Errorf("%s: %s grants %v on Services and %v on EndpointSlices, want get and list, and list", cluster, file, verbs, sliceVerbs)
		case !on && (verbs != nil || sliceVerbs != nil):
			t.Errorf("%s: %s grants %v on Services and %v on EndpointSlices before 0.28.0", cluster, file, verbs, sliceVerbs)
		}
		ns := strings.TrimPrefix(filepath.Base(project), "project-")
		policy := findObject(decodeAll(t, project), "AuthorizationPolicy", dataServicesPolicy)
		switch {
		case on && policy == nil:
			t.Errorf("%s: %s has no AuthorizationPolicy %s", cluster, project, dataServicesPolicy)
		case on:
			checkDataServicesPolicy(t, cluster+" "+ns, policy, ns)
		case policy != nil:
			t.Errorf("%s: %s has AuthorizationPolicy %s before 0.28.0", cluster, project, dataServicesPolicy)
		}
	}
	// The App records' namespaces get the same policy from the Claim
	// definition, its namespace the record's own.
	if rgd := filepath.Join(components, "app-definition", "resourcegraphdefinition-machinesapi.yaml"); fileExists(rgd) {
		data, err := os.ReadFile(rgd)
		if err != nil {
			t.Fatal(err)
		}
		has := strings.Contains(string(data), "name: "+dataServicesPolicy+"\n")
		if has != on {
			t.Errorf("%s: the MachinesAPI definition has %s = %v, want %v", cluster, dataServicesPolicy, has, on)
		}
		checkKROGuardChildren(t, cluster, filepath.Join(components, "app-definition"), on)
	}
}

// checkKROGuardChildren checks the children list of kro-app-guard, which
// admits only what the App definitions expand to: the MachinesAPI's
// data-services AuthorizationPolicy in the record's namespace, and the
// machines-api Role's Services and EndpointSlices rules, with it on, and
// none of them with it off.
func checkKROGuardChildren(t *testing.T, cluster, dir string, on bool) {
	t.Helper()
	guard := findObject(decodeAll(t, dir), "ValidatingAdmissionPolicy", "kro-app-guard")
	if guard == nil {
		t.Fatalf("%s: no kro-app-guard in %s", cluster, dir)
	}
	spec, _ := guard["spec"].(map[string]any)
	vars, _ := spec["variables"].([]any)
	var children map[string][]map[string]any
	for _, v := range vars {
		m, _ := v.(map[string]any)
		if m["name"] != "children" {
			continue
		}
		expr, _ := m["expression"].(string)
		if err := json.Unmarshal([]byte(expr), &children); err != nil {
			t.Fatalf("%s: kro-app-guard children: %v", cluster, err)
		}
	}
	if children == nil {
		t.Fatalf("%s: kro-app-guard has no children variable", cluster)
	}
	policy, rules := false, ""
	for _, c := range children["MachinesAPI"] {
		if c["resource"] == "authorizationpolicies" && c["name"] == dataServicesPolicy && c["namespace"] == "%s" {
			policy = true
		}
	}
	for _, c := range children["MachinesAPI"] {
		if c["resource"] == "roles" && c["name"] == "machines-api" && c["namespace"] == "%s" {
			rules, _ = c["rules"].(string)
		}
	}
	grants := strings.Contains(rules, "|services|get,list||") && strings.Contains(rules, "discovery.k8s.io|endpointslices|list||")
	if policy != on || grants != on {
		t.Errorf("%s: kro-app-guard children: %s %v, Role's Services and EndpointSlices rules %v (%q); want %v", cluster, dataServicesPolicy, policy, grants, rules, on)
	}
	if !on && (strings.Contains(rules, "|services|") || strings.Contains(rules, "endpointslices")) {
		t.Errorf("%s: kro-app-guard admits the Role's Services or EndpointSlices before 0.28.0: %q", cluster, rules)
	}
}

// checkDataServicesPolicy checks the data ports' DENY: on the data ports,
// of every caller that is neither the egress gateway nor
// of namespace ns, with no selector, so it holds for every workload of the
// namespace.
func checkDataServicesPolicy(t *testing.T, where string, policy map[string]any, ns string) {
	t.Helper()
	if md := meta(policy); md["namespace"] != ns {
		t.Errorf("%s: %s is in namespace %v, want %s", where, dataServicesPolicy, md["namespace"], ns)
	}
	want := map[string]any{
		"action": "DENY",
		"rules": []any{map[string]any{
			"from": []any{map[string]any{"source": map[string]any{
				"notPrincipals": []any{egressPrincipal},
				"notNamespaces": []any{ns},
			}}},
			"to": []any{map[string]any{"operation": map[string]any{"ports": dataPorts}}},
		}},
	}
	if !reflect.DeepEqual(policy["spec"], want) {
		t.Errorf("%s: %s spec = %v, want %v", where, dataServicesPolicy, policy["spec"], want)
	}
}

func findObject(objects []map[string]any, kind, name string) map[string]any {
	for _, o := range objects {
		if o["kind"] == kind && meta(o)["name"] == name {
			return o
		}
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestMachinesAPIDataServicesEnabled renders, with RENDERTEST_TOOLS=1, a
// copy of the module whose data services gate opens at the release marina
// pins, so the enabled path is rendered before any cluster pins 0.28.0: cue
// vet passes; the server gets MACHINES_API_DATA_SERVICES; an opted-in
// claim's Role grants get and list of Services and its namespace has the
// data ports' DENY; and the MachinesAPI definition gives every App record's
// namespace the same DENY. The committed render has none of them
// (TestMachinesAPIDataServices).
func TestMachinesAPIDataServicesEnabled(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the data services' enabled path, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	name := filepath.Join("components", "machines-api.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	gate := "released:        strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 28"
	if !strings.Contains(string(data), gate) {
		t.Fatalf("%s holds no data services gate %q", name, gate)
	}
	pins, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(pins), "secrets:       true") {
		t.Fatal("marina has secrets off; the data services need the egress gateway in the mesh")
	}
	m := reMachinesAPIVersion.FindStringSubmatch(string(pins))
	if m == nil {
		t.Fatal("marina pins no machines-api version")
	}
	open := strings.Replace(string(data), gate, "released:        strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= "+m[3], 1)
	dir := module(t, map[string]string{name: open})
	out := "rendered"
	for _, args := range [][]string{
		{"cue", "vet", "./..."},
		{"holos", "render", "component", "./components/machines-api", "-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", out},
		{"holos", "render", "component", "./components/project", "-t", "project=hello-app", "-t", "clusterName=marina", "-t", "holos_component_name=project-hello-app", "--write-to", out},
		{"holos", "render", "component", "./components/project", "-t", "app=definition", "-t", "clusterName=marina", "-t", "holos_component_name=app-definition", "--write-to", out},
	} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:3], " "), err, got)
		}
	}
	components := filepath.Join(dir, out, "clusters", "marina", "components")
	if rgd := filepath.Join(components, "app-definition", "resourcegraphdefinition-machinesapi.yaml"); !fileExists(rgd) {
		t.Fatalf("the enabled render has no %s", rgd)
	}
	checkDataServicesRender(t, "marina (enabled)", components, true)
}
