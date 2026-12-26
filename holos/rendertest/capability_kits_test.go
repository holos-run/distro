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
				Each     *struct {
					APIVersion string   `json:"apiVersion"`
					Kind       string   `json:"kind"`
					Field      []string `json:"field"`
					Value      string   `json:"value"`
				} `json:"each"`
				TrustBundle *struct {
					Name string `json:"name"`
					Key  string `json:"key"`
				} `json:"trustBundle"`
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

// TestToolServersKit checks that a project of marina gets ToolHive's operator, and that
// the operator is never left with no list of namespaces, which it would take for the
// whole cluster.
func TestToolServersKit(t *testing.T) {
	needsCue(t)
	kit := marinaKits(t, nil).Settings.Kits["tool-servers"]
	var made []string
	for _, o := range kit.Objects {
		line := fmt.Sprintf("%v %v/%v", o.Object["kind"], meta(o.Object)["namespace"], meta(o.Object)["name"])
		if o.Hold {
			line += " held"
		}
		if o.Each != nil {
			line += fmt.Sprintf(" for each %s whose %s is %s", o.Each.Kind, strings.Join(o.Each.Field, "."), o.Each.Value)
		}
		if o.TrustBundle != nil {
			line += fmt.Sprintf(" with %s of %s", o.TrustBundle.Key, o.TrustBundle.Name)
		}
		made = append(made, line)
	}
	// The policies come before the first thing that a server needs to sign in anyone.
	if want := []string{
		"RoleBinding $(project)/toolhive-operator held",
		"AuthorizationPolicy $(project)/platform-callers-tool-servers",
		"AuthorizationPolicy $(project)/platform-tool-servers-closed",
		"ConfigMap $(project)/tool-servers-agents-ca with ca.crt of servicedns.podcert.ate.dev:identity:primary-bundle",
		"MCPOIDCConfig $(project)/agents",
		"MCPOIDCConfig $(project)/people",
		"Client toolhive-system/tool-servers-$(project)",
		"ReferenceGrant $(project)/tool-servers",
		"HTTPRoute toolhive/$(project).$(name) for each MCPServer whose spec.oidcConfigRef.name is people",
	}; !slices.Equal(made, want) {
		t.Fatalf("the kit has\n%s\nwant\n%s", strings.Join(made, "\n"), strings.Join(want, "\n"))
	}
	const operator, namespace = "toolhive-operator", "toolhive-system"
	rendered := committed(t, operator)
	role := findKind(t, rendered, "ClusterRole", fmt.Sprint(field(kit.Objects[0].Object, "roleRef", "name")))
	for _, o := range ofKind(rendered, "ClusterRoleBinding") {
		if field(o, "roleRef", "name") == meta(role)["name"] {
			t.Errorf("%v gives the operator the role on the whole cluster", meta(o)["name"])
		}
	}
	if got, want := mustJSON(t, kit.List["names"]), `{"always":["toolhive"]}`; got != want {
		t.Errorf("the list always has %s, want %s", got, want)
	}
	if kit.List["namespace"] != namespace || kit.List["restart"] != operator {
		t.Errorf("the program writes the list %v, and not the operator's", kit.List)
	}

	deployment := findKind(t, rendered, "Deployment", operator)
	container := field(deployment, "spec", "template", "spec", "containers").([]any)[0].(map[string]any)
	for _, e := range container["env"].([]any) {
		if e.(map[string]any)["name"] == "WATCH_NAMESPACE" {
			t.Error("the operator's env has WATCH_NAMESPACE, which wins over the list")
		}
	}
	// The last one wins, and the first is not optional.
	want := `[{"configMapRef":{"name":"toolhive-namespaces-default"}},{"configMapRef":{"name":"toolhive-namespaces","optional":true}}]`
	if got := mustJSON(t, container["envFrom"]); got != want {
		t.Errorf("the operator reads %s, want %s", got, want)
	}
	if kit.List["name"] != "toolhive-namespaces" || kit.List["key"] != "WATCH_NAMESPACE" {
		t.Errorf("the program writes %v of %v, which the operator does not read", kit.List["key"], kit.List["name"])
	}
	first := findKind(t, rendered, "ConfigMap", "toolhive-namespaces-default")
	if got := field(first, "data", "WATCH_NAMESPACE"); got != "toolhive" {
		t.Errorf("a new cluster's operator works in %q, want toolhive", got)
	}

	// Every kind that the operator has a finalizer on holds the binding. The program
	// does nothing for a project when the cluster does not serve one of them.
	crds := map[string]bool{}
	for _, o := range ofKind(committed(t, "toolhive-crds"), "CustomResourceDefinition") {
		for _, v := range field(o, "spec", "versions").([]any) {
			if field(v, "served") == true {
				crds[fmt.Sprintf("%v/%v %v", field(o, "spec", "group"), field(v, "name"), field(o, "spec", "names", "kind"))] = true
			}
		}
	}
	for _, l := range kit.Last {
		if name := fmt.Sprintf("%v %v", l["apiVersion"], l["kind"]); !crds[name] {
			t.Errorf("the kit waits for the last of %s, which the cluster does not serve", name)
		}
	}
	if len(kit.Last) == 0 || kit.Last[0]["kind"] != "MCPServer" {
		t.Errorf("the kit does not wait for the last MCPServer: %v", kit.Last)
	}
}

// TestToolServerProxyAccounts loads the rule on the accounts of the tool servers'
// proxies into a real API server.
func TestToolServerProxyAccounts(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	rendered := committed(t, "toolhive-operator")
	s.create(findKind(t, rendered, "ValidatingAdmissionPolicy", "toolhive-proxy-accounts"))
	s.create(findKind(t, rendered, "ValidatingAdmissionPolicyBinding", "toolhive-proxy-accounts"))
	for name, project := range map[string]string{"team": "team", "toolhive": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}
	const account, refused = "acme-proxy-runner", "is for the proxy of a tool server"
	pod := func(account string) map[string]any {
		return map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"app": "web"}},
			"spec": map[string]any{
				"serviceAccountName": account, "restartPolicy": "Always",
				"containers": []any{map[string]any{"name": "app", "image": "x"}},
			},
		}
	}
	workload := func(kind, namespace, name, account string) map[string]any {
		o := map[string]any{"kind": kind, "metadata": map[string]any{"name": name, "namespace": namespace}}
		selector := map[string]any{"matchLabels": map[string]any{"app": "web"}}
		job := pod(account)
		job["spec"].(map[string]any)["restartPolicy"] = "Never"
		switch kind {
		case "Pod":
			o["apiVersion"], o["spec"] = "v1", pod(account)["spec"]
		case "ReplicationController":
			o["apiVersion"], o["spec"] = "v1", map[string]any{"selector": map[string]any{"app": "web"}, "template": pod(account)}
		case "Job":
			o["apiVersion"], o["spec"] = "batch/v1", map[string]any{"template": job}
		case "CronJob":
			o["apiVersion"], o["spec"] = "batch/v1", map[string]any{"schedule": "0 0 * * *", "jobTemplate": map[string]any{"spec": map[string]any{"template": job}}}
		default:
			o["apiVersion"], o["spec"] = "apps/v1", map[string]any{"selector": selector, "template": pod(account)}
		}
		return o
	}
	try := func(user, method string, o map[string]any) (int, string) {
		return s.call(method, objectPath(o, method != "POST"), o, &identity{user: user, groups: []string{"system:masters", "system:authenticated"}}, method == "POST")
	}
	check := func(name, user, method string, o map[string]any, admit bool) {
		t.Helper()
		code, msg := try(user, method, o)
		switch {
		case admit && (code < 200 || code > 299):
			t.Errorf("%s: %d %s, want it admitted", name, code, msg)
		case !admit && !strings.Contains(msg, refused):
			t.Errorf("%s: %d %s, want it refused with %q", name, code, msg, refused)
		}
	}
	const (
		owner    = "oidc:owner@example.org"
		operator = "system:serviceaccount:toolhive-system:toolhive-operator"
		kube     = "system:serviceaccount:kube-system:"
	)
	waitFor(t, "the rule to hold", func() bool {
		_, msg := try(owner, "POST", workload("Deployment", "team", "web", account))
		return strings.Contains(msg, refused)
	})
	for _, kind := range []string{"Pod", "ReplicationController", "DaemonSet", "Deployment", "ReplicaSet", "StatefulSet", "CronJob", "Job"} {
		check(kind+" as the proxy", owner, "POST", workload(kind, "team", "web", account), false)
		check(kind+" as another account", owner, "POST", workload(kind, "team", "web", "web"), true)
		check(kind+" with no account", owner, "POST", workload(kind, "team", "web", ""), true)
		check(kind+" outside of a project", owner, "POST", workload(kind, "toolhive", "web", account), true)
	}
	check("the operator makes the proxy", operator, "POST", workload("Deployment", "team", "acme", account), true)
	check("the pods of the proxy", kube+"deployment-controller", "POST", workload("ReplicaSet", "team", "acme", account), true)
	check("a job of Kubernetes' own controller", kube+"job-controller", "POST", workload("Job", "team", "acme", account), false)

	proxy := workload("Deployment", "team", "acme", account)
	if code, msg := s.call("POST", objectPath(proxy, false), proxy, &identity{user: operator, groups: []string{"system:masters", "system:authenticated"}}, false); code != 201 {
		t.Fatalf("the operator makes the proxy: %d %s", code, msg)
	}
	live := s.get(proxy)
	setLabel(live, "team", "a")
	check("the owner changes the proxy's labels", owner, "PUT", live, true)
	live = s.get(proxy)
	field(live, "spec", "template", "spec", "containers").([]any)[0].(map[string]any)["image"] = "mine"
	check("the owner changes the proxy's image", owner, "PUT", live, false)
	check("the operator changes the proxy's image", operator, "PUT", live, true)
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
	check("it makes a ConfigMap in a project", "POST", edit(list, func(o map[string]any) { meta(o)["namespace"] = "team" }), alone)
	check("it makes a Secret", "POST", map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"namespace": "team", "name": "x"}}, rbac)
	// ToolHive's operator reads its list at its start alone, so the program may start
	// it again, and may change nothing else of it.
	toolhive := committed(t, "toolhive-operator")
	namespace("toolhive-system", "")
	s.create(findKind(t, toolhive, "Role", "capabilities-projects-list"))
	s.create(findKind(t, toolhive, "RoleBinding", "capabilities-projects-list"))
	deployment := findKind(t, toolhive, "Deployment", "toolhive-operator")
	s.create(deployment)
	theirs := copyObject(deployment)
	meta(theirs)["name"] = "other"
	s.create(theirs)
	patch := func(name, deployment, body, refuse string) {
		t.Helper()
		var o map[string]any
		if err := json.Unmarshal([]byte(body), &o); err != nil {
			t.Fatal(err)
		}
		o["apiVersion"], o["kind"], o["metadata"] = "apps/v1", "Deployment", map[string]any{"name": deployment, "namespace": "toolhive-system"}
		check(name, "APPLY", o, refuse)
	}
	const restart = `{"spec":{"template":{"metadata":{"annotations":{"capabilities.holos.run/list":"%s"}}}}}`
	for _, sum := range []string{"a", "b"} {
		patch("it starts the operator again", "toolhive-operator", fmt.Sprintf(restart, sum), "")
	}
	if got := field(s.get(deployment), "spec", "template", "metadata", "annotations", "capabilities.holos.run/list"); got != "b" {
		t.Errorf("the operator's pods have the annotation %v, want b", got)
	}
	patch("it starts another Deployment again", "other", fmt.Sprintf(restart, "a"), rbac)
	patch("another annotation", "toolhive-operator", `{"spec":{"template":{"metadata":{"annotations":{"x":"y"}}}}}`, alone)
	patch("a label of the pods", "toolhive-operator", `{"spec":{"template":{"metadata":{"labels":{"x":"y"}}}}}`, alone)
	patch("the replicas", "toolhive-operator", `{"spec":{"replicas":0}}`, alone)
	patch("the operator's image", "toolhive-operator", `{"spec":{"template":{"spec":{"containers":[{"name":"manager","image":"mine"}]}}}}`, alone)
	names := edit(list, func(o map[string]any) {
		meta(o)["namespace"], meta(o)["name"] = "toolhive-system", "toolhive-namespaces"
		setLabel(o, label, "tool-servers")
		o["data"] = map[string]any{"WATCH_NAMESPACE": "toolhive,team"}
	})
	check("it writes the operator's list", "APPLY", names, "")
	check("it writes the list that Git has", "APPLY", edit(names, func(o map[string]any) { meta(o)["name"] = "toolhive-namespaces-default" }), rbac)

	// The objects of tool servers that are no plain ones: a ConfigMap with certificates,
	// and a route for each server, by the name that its label has.
	const nameLabel = "capabilities.holos.run/kit-name"
	routes := kindCRD("HTTPRoute", "httproutes")
	meta(routes)["name"] = "httproutes.gateway.networking.k8s.io"
	setAnnotation(routes, "api-approved.kubernetes.io", "https://github.com/kubernetes-sigs/gateway-api/pull/1")
	spec = routes["spec"].(map[string]any)
	spec["group"], spec["scope"] = "gateway.networking.k8s.io", "Namespaced"
	spec["versions"].([]any)[0].(map[string]any)["name"] = "v1"
	s.create(routes)
	waitFor(t, "routes", func() bool {
		code, _ := s.call("GET", "/apis/gateway.networking.k8s.io/v1/httproutes", nil, nil, false)
		return code == 200
	})
	namespace("toolhive", "")
	var root, route map[string]any
	for _, o := range kits.Settings.Kits["tool-servers"].Objects {
		switch {
		case o.TrustBundle != nil:
			root = edit(in(o.Object, "team"), func(c map[string]any) { setLabel(c, label, "tool-servers") })
		case o.Each != nil:
			route = o.Object
		}
	}
	check("it writes the certificates", "APPLY", root, "")
	check("it writes the certificates again", "APPLY", root, "")
	check("it writes another ConfigMap of a project", "APPLY", edit(root, func(o map[string]any) { meta(o)["name"] = "kube-root-ca.crt" }), rbac)
	check("it makes another ConfigMap in a project", "POST", edit(root, func(o map[string]any) { meta(o)["name"] = "mine" }), alone)
	of := func(name string) map[string]any {
		o := in(route, "team")
		meta(o)["name"] = "team." + name
		setLabel(o, label, "tool-servers")
		setLabel(o, nameLabel, name)
		return o
	}
	check("it makes the route of a server", "APPLY", of("orders"), "")
	check("it makes the route of a server under another's name", "APPLY", edit(of("orders"), func(o map[string]any) { meta(o)["name"] = "team.other" }), alone)
	check("it makes a route of another project", "APPLY", edit(of("orders"), func(o map[string]any) { meta(o)["name"] = "next.orders" }), alone)
	check("it makes a route in a project", "APPLY", edit(of("orders"), func(o map[string]any) { meta(o)["namespace"] = "team" }), alone)
	check("it deletes the route", "DELETE", of("orders"), "")

	if code, msg := s.call("GET", "/apis/api.kagent.dev/v1alpha3/namespaces/team/agents", nil, &program, false); code != 200 {
		t.Errorf("it lists the agents of a project: %d %s", code, msg)
	}
}
