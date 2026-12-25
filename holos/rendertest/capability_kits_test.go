package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// capabilityKits is what components/capability-kits.cue makes for marina from the
// kits of its components: the settings of capabilities-projects, its rights and
// its guard. The site's private component renders them, so no committed manifest
// has them.
type capabilityKits struct {
	Enabled  bool   `json:"enabled"`
	User     string `json:"user"`
	Settings struct {
		Kits map[string]struct {
			Except  []string `json:"except"`
			Objects []struct {
				Object   map[string]any `json:"object"`
				Hold     bool           `json:"hold"`
				Projects []string       `json:"projects"`
				Except   []string       `json:"except"`
			} `json:"objects"`
			Last []map[string]any `json:"last"`
			List map[string]any   `json:"list"`
		} `json:"kits"`
	} `json:"settings"`
	Resources map[string]map[string]map[string]any `json:"resources"`
}

func marinaKits(t *testing.T, files map[string]string) capabilityKits {
	t.Helper()
	cmd := exec.Command("cue", "export", "-t", "clusterName=marina", "-e", "Capabilities.projects", "./components/kagent", "--out", "json")
	cmd.Dir = module(t, files)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	var k capabilityKits
	if err := json.Unmarshal(out, &k); err != nil {
		t.Fatal(err)
	}
	if !k.Enabled {
		t.Fatal("marina does not run capabilities-projects")
	}
	return k
}

// TestAgentsKit checks what a project of marina gets when an owner turns agents
// on, and that the size of one project's workers is one line of the cluster.
func TestAgentsKit(t *testing.T) {
	needsCue(t)
	kit := marinaKits(t, map[string]string{"zz_size.cue": `package holos

clusters: marina: agents: workers: projects: "big-team": 3
`}).Settings.Kits["agents"]
	if len(kit.Objects) == 0 || kit.Objects[0].Object["kind"] != "RoleBinding" || !kit.Objects[0].Hold {
		t.Fatal("the first object is not the controller's RoleBinding, held until the last agent is gone")
	}
	if !slices.Contains(kit.Except, "tax-assistant") {
		t.Errorf("the kit is for every project but %v, and tax-assistant has its own from Git", kit.Except)
	}
	workers := func(project string) (count, pools int) {
		for _, o := range kit.Objects {
			if o.Object["kind"] != "WorkerPool" || meta(o.Object)["namespace"] != "ate-workers" ||
				slices.Contains(o.Except, project) || (len(o.Projects) > 0 && !slices.Contains(o.Projects, project)) {
				continue
			}
			n, _ := field(o.Object, "spec", "replicas").(float64)
			count, pools = int(n), pools+1
		}
		return count, pools
	}
	for project, want := range map[string]int{"a-team": 1, "big-team": 3} {
		if count, pools := workers(project); count != want || pools != 1 {
			t.Errorf("%s gets %d workers in %d pools, want %d in one", project, count, pools, want)
		}
	}
	// The harnesses are those of the platform's list, as a claim gets them.
	claims, _ := harnessRender(t, nil)
	for name, want := range claims["tax-assistant"] {
		var got map[string]any
		for _, o := range kit.Objects {
			if o.Object["kind"] == "Harness" && meta(o.Object)["name"] == name {
				got = o.Object
			}
		}
		b := strings.ReplaceAll(mustJSON(t, field(got, "spec")), "$(project)", "tax-assistant")
		if b != mustJSON(t, want["spec"]) {
			t.Errorf("a project gets the harness %s as\n%s\nand a claim as\n%s", name, b, mustJSON(t, want["spec"]))
		}
	}

	// So is the policy by which its agents send their metrics and traces, which a
	// new Agent names, so it is there before a harness is.
	order := map[string]int{}
	for i, o := range kit.Objects {
		kind := fmt.Sprint(o.Object["kind"])
		if _, ok := order[kind]; !ok {
			order[kind] = i
		}
		if kind != "EgressPolicy" {
			continue
		}
		claim := findObject(ofKind(committed(t, "kagent"), kind), kind, "telemetry")
		if got, want := strings.ReplaceAll(mustJSON(t, o.Object), "$(project)", "tax-assistant"), mustJSON(t, claim); got != want {
			t.Errorf("a project gets the egress policy\n%s\nand a claim\n%s", got, want)
		}
	}
	if order["EgressPolicy"] == 0 || order["EgressPolicy"] > order["Harness"] {
		t.Errorf("the kit does not have an egress policy before its harnesses: %v", order)
	}

	// kagent's list says of such a project what its policy says of a claim: the
	// owners and the editors change the agents, and the viewers only talk to them. A
	// project that is released has no groups.
	var policy struct {
		Namespaces map[string]map[string][]string `yaml:"namespaces"`
	}
	config := findKind(t, committed(t, "kagent"), "ConfigMap", "kagent-authorization")
	if err := yaml.Unmarshal([]byte(fmt.Sprint(field(config, "data", "authorization.yaml"))), &policy); err != nil {
		t.Fatal(err)
	}
	roles := func(project string) map[string][]string {
		group := func(role string) string { return "/projects/" + project + "/roles/" + role }
		return map[string][]string{"change": {group("owner"), group("editor")}, "use": {group("viewer")}}
	}
	if got, want := mustJSON(t, policy.Namespaces), mustJSON(t, map[string]any{"tax-assistant": roles("tax-assistant")}); got != want {
		t.Errorf("kagent's policy grants %s, want %s", got, want)
	}
	if got, want := mustJSON(t, kit.List["value"]), mustJSON(t, roles("$(project)")); got != want {
		t.Errorf("a project is on kagent's list with %s, want %s", got, want)
	}
	if got := mustJSON(t, kit.List["released"]); got != "[]" {
		t.Errorf("a released project stays on kagent's list with %s, want no groups", got)
	}

	// The controller can do in such a project what its chart's Role gives it in a
	// claim, and it writes no Secret there.
	kagent := committed(t, "kagent")
	mine := resourceVerbs(t, findKind(t, kagent, "ClusterRole", "kagent-controller-project"))
	chart := map[string]bool{}
	for _, o := range ofKind(kagent, "Role") {
		if meta(o)["name"] == "kagent-reconciliation-role" {
			chart = resourceVerbs(t, o)
		}
	}
	if len(chart) == 0 {
		t.Fatal("the chart has no kagent-reconciliation-role")
	}
	for right := range chart {
		if !mine[right] {
			t.Errorf("kagent-controller-project has no right to %s, which the chart's Role has", right)
		}
	}
	for right := range mine {
		group, rest, _ := strings.Cut(right, " ")
		if verb := strings.Fields(rest)[1]; !chart[right] && (group != "api.kagent.dev" || !slices.Contains([]string{"agents", "agenttemplates"}, strings.Fields(rest)[0])) {
			t.Errorf("kagent-controller-project may %s %s, which neither the chart's Role nor the capability needs", verb, right)
		}
	}
	for _, o := range ofKind(kagent, "ClusterRoleBinding") {
		if field(o, "roleRef", "name") == "kagent-controller-project" {
			t.Errorf("%v gives the controller the role on the whole cluster", meta(o)["name"])
		}
	}
}

// TestTemporalKit checks what a project of marina gets for its Temporal namespace, and
// that the program that makes the namespaces is let in at the test instance alone.
func TestTemporalKit(t *testing.T) {
	needsCue(t)
	kit := marinaKits(t, nil).Settings.Kits["temporal"]
	if len(kit.Objects) != 3 {
		t.Fatalf("the kit is not the RoleBindings of the two programs, and a grant: %v", kit.Objects)
	}
	for i, name := range []string{"capabilities-temporal", "capabilities-temporal-workers"} {
		o := kit.Objects[i]
		if o.Object["kind"] != "RoleBinding" || !o.Hold || field(o.Object, "roleRef", "name") != name+"-project" {
			t.Errorf("object %d of the kit is not the RoleBinding of %s, held: %v", i, name, o)
		}
	}
	grant := kit.Objects[2].Object
	// It lets the project's GroupAttributes name the realm, and nothing else.
	if got, want := mustJSON(t, grant["spec"]), `{"from":[{"group":"keycloak.holos.run","kind":"GroupAttribute","namespace":"$(project)"}],"to":[{"group":"keycloak.holos.run","kind":"Instance","name":"default"}]}`; grant["kind"] != "ReferenceGrant" || got != want {
		t.Errorf("the grant is a %v with\n%s\nwant\n%s", grant["kind"], got, want)
	}
	// The controller of the GroupAttributes needs the grant to clean up.
	var last []string
	for _, l := range kit.Last {
		last = append(last, fmt.Sprint(l["kind"]))
	}
	if !slices.Equal(last, []string{"TemporalNamespace", "GroupAttribute", "WorkerDeployment", "Connection"}) {
		t.Errorf("the kit stays until the last of %v is gone", last)
	}

	const program = "cluster.local/ns/capabilities-temporal/sa/capabilities-temporal"
	for component, want := range map[string]bool{"temporal": false, "temporal-test": true} {
		for _, o := range ofKind(committed(t, component), "AuthorizationPolicy") {
			name := fmt.Sprint(meta(o)["name"])
			if got := strings.Contains(mustJSON(t, o), program); got != (want && name == "temporal-test-internal-frontend") {
				t.Errorf("%s names %s: %v", name, program, got)
			}
		}
	}
}

// resourceVerbs are the rights of a role, as "<group> <resource> <verb>".
func resourceVerbs(t *testing.T, role map[string]any) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	rules, _ := role["rules"].([]any)
	for _, r := range rules {
		for _, g := range strs(field(r, "apiGroups")) {
			for _, res := range strs(field(r, "resources")) {
				for _, v := range strs(field(r, "verbs")) {
					out[g+" "+res+" "+v] = true
				}
			}
		}
	}
	return out
}

// TestCapabilitiesProjectsGuard loads the rights and the guard of
// capabilities-projects into a real API server, and writes as it, with those rights
// alone.
func TestCapabilitiesProjectsGuard(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path) and put cue on PATH", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver, or no cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	kits := marinaKits(t, nil)
	s := startAPIServer(t, assets)
	for _, name := range []string{"harnesses", "egresspolicies", "agents", "sandboxtemplates"} {
		s.create(findKind(t, committed(t, "kagent-crds"), "CustomResourceDefinition", name+".api.kagent.dev"))
	}
	pools := kindCRD("WorkerPool", "workerpools")
	meta(pools)["name"] = "workerpools.ate.dev"
	spec := pools["spec"].(map[string]any)
	spec["group"], spec["scope"] = "ate.dev", "Namespaced"
	spec["versions"].([]any)[0].(map[string]any)["name"] = "v1"
	s.create(pools)
	for _, path := range []string{"/apis/api.kagent.dev/v1alpha3/harnesses", "/apis/api.kagent.dev/v1alpha3/egresspolicies", "/apis/api.kagent.dev/v1alpha3/agents", "/apis/ate.dev/v1/workerpools"} {
		waitFor(t, path, func() bool {
			code, _ := s.call("GET", path, nil, nil, false)
			return code == 200
		})
	}
	namespace := func(name, project string) {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}
	namespace("team", "team")
	namespace("team-extra", "team")
	for _, n := range []string{"kagent", "ate-workers", "holos-api", "capabilities-projects"} {
		namespace(n, "")
	}
	kagent := committed(t, "kagent")
	s.create(findKind(t, kagent, "ClusterRole", "kagent-controller-project"))
	s.create(findKind(t, kagent, "Role", "capabilities-projects-list"))
	s.create(findKind(t, kagent, "RoleBinding", "capabilities-projects-list"))
	for _, kind := range []string{"ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
		for name, o := range kits.Resources[kind] {
			o["kind"] = kind
			o["apiVersion"] = map[bool]string{true: "admissionregistration.k8s.io/v1", false: "rbac.authorization.k8s.io/v1"}[strings.HasPrefix(kind, "Validating")]
			meta(o)["name"] = name
			s.create(o)
		}
	}
	program := identity{user: kits.User, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	const label, projectLabel = "capabilities.holos.run/kit", "capabilities.holos.run/kit-project"
	in := func(o map[string]any, project string) map[string]any {
		var out map[string]any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(mustJSON(t, o), "$(project)", project)), &out); err != nil {
			t.Fatal(err)
		}
		setLabel(out, label, "agents")
		setLabel(out, projectLabel, project)
		return out
	}
	objects := kits.Settings.Kits["agents"].Objects
	binding := objects[0].Object
	placeholder := findObject([]map[string]any{objects[1].Object}, "WorkerPool", "agents")
	workers := objects[2].Object
	edit := func(o map[string]any, f func(map[string]any)) map[string]any {
		o = copyObject(o)
		f(o)
		return o
	}
	check := func(name, method string, o map[string]any, refuse string) {
		t.Helper()
		var body any = o
		if method == "DELETE" {
			body = nil
		}
		path := objectPath(o, method != "POST")
		if method == "APPLY" {
			method, path = "PATCH", path+"?fieldManager=capabilities-projects&force=true"
		}
		code, msg := s.call(method, path, body, &program, false)
		switch {
		case refuse == "" && (code < 200 || code > 299):
			t.Errorf("%s: %d %s, want it admitted", name, code, msg)
		case refuse != "" && (code != 403 || !strings.Contains(msg, refuse)):
			t.Errorf("%s: %d %s, want it refused with %q", name, code, msg, refuse)
		}
	}
	const (
		alone  = "makes and changes the objects of the kits alone"
		where  = "works in the namespace of a project alone"
		others = "takes over no object that somebody else made"
		whom   = "to the controller that the kit names"
		rbac   = "is forbidden: User"
	)
	other := in(binding, "team")
	meta(other)["name"] = "other"
	waitFor(t, "the guard to hold", func() bool {
		code, msg := s.call("POST", objectPath(other, false), other, &program, true)
		return code == 403 && strings.Contains(msg, alone)
	})

	for i, o := range objects {
		check(fmt.Sprintf("it applies object %d of the kit", i), "APPLY", in(o.Object, "team"), "")
		check(fmt.Sprintf("it applies object %d again", i), "APPLY", in(o.Object, "team"), "")
	}
	check("a binding of another name", "POST", other, alone)
	check("a binding in a namespace that is no project", "APPLY", in(binding, "ate-workers"), where)
	check("a binding in a namespace of another project", "APPLY", in(binding, "team-extra"), where)
	check("a binding for another project's label", "APPLY", edit(in(binding, "team"), func(o map[string]any) { meta(o)["namespace"] = "kagent" }), alone)
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "next", "labels": map[string]any{"holos.run/project": "next"}}})
	check("another role", "APPLY", edit(in(binding, "next"), func(o map[string]any) { o["roleRef"].(map[string]any)["name"] = "cluster-admin" }), "attempting to grant RBAC permissions")
	check("another subject", "APPLY", edit(in(binding, "next"), func(o map[string]any) {
		o["subjects"].([]any)[0].(map[string]any)["namespace"] = "team"
	}), whom)
	check("one more subject", "APPLY", edit(in(binding, "team"), func(o map[string]any) {
		o["subjects"] = append(o["subjects"].([]any), map[string]any{"kind": "User", "name": "eve", "apiGroup": "rbac.authorization.k8s.io"})
	}), whom)
	check("it deletes a binding", "DELETE", in(binding, "team"), rbac)

	check("workers under another project's name", "APPLY", edit(in(workers, "team"), func(o map[string]any) { meta(o)["name"] = "microvm-next" }), alone)
	check("the platform's own pool", "APPLY", edit(in(workers, "team"), func(o map[string]any) { meta(o)["name"] = "microvm" }), alone)
	mine := in(placeholder, "next")
	delete(meta(mine), "labels")
	s.create(mine)
	check("a pool that a project made", "APPLY", in(placeholder, "next"), others)
	check("it deletes a pool that a project made", "DELETE", mine, alone)
	check("it deletes the workers", "DELETE", in(workers, "team"), "")

	list := map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"namespace": "kagent", "name": "kagent-namespaces", "labels": map[string]any{label: "agents"}},
		"data":     map[string]any{"namespaces.yaml": "{}"},
	}
	check("it writes the list", "APPLY", list, "")
	check("it writes the list again", "APPLY", list, "")
	check("it makes another ConfigMap there", "POST", edit(list, func(o map[string]any) { meta(o)["name"] = "kagent-authorization" }), alone)
	check("it makes a ConfigMap in a project", "POST", edit(list, func(o map[string]any) { meta(o)["namespace"] = "team" }), rbac)
	check("it makes a Secret", "POST", map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"namespace": "team", "name": "x"}}, rbac)
	if code, msg := s.call("GET", "/apis/api.kagent.dev/v1alpha3/namespaces/team/agents", nil, &program, false); code != 200 {
		t.Errorf("it lists the agents of a project: %d %s", code, msg)
	}
}
