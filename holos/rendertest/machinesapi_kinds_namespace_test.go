package rendertest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// kindsNSEnv is the variable machines-api reads the namespace of the AppKinds
// from, kindsNS, its own (MachinesAPI.appKinds.namespaced).
const (
	kindsNSEnv = "MACHINES_API_KINDS_NAMESPACE"
	kindsNS    = "machines-api"
)

// kindsNamespaceGate is the line of components/machines-api.cue that puts the
// AppKinds in machines-api's namespace at the release whose AppKind is
// namespaced.
const kindsNamespaceGate = "enabled && (strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 44)"

// namespacesKinds reports whether a cluster's pins name a machines-api
// release whose AppKind is namespaced, 0.44.0 or later.
func namespacesKinds(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 44)
}

// rulesOf are a Role's or ClusterRole's rules, as group/resource: verbs.
func rulesOf(o renderedObject) map[string][]string {
	out := map[string][]string{}
	for _, r := range o.Rules {
		for _, g := range r.APIGroups {
			for _, res := range r.Resources {
				out[g+"/"+res] = r.Verbs
			}
		}
	}
	return out
}

// checkKindsNamespace checks a rendered machines-api component dir. With
// namespaced, each AppKind names machines-api's namespace, the server is told
// it, and it alone may read the AppKinds and write their status there, by a
// Role; the ClusterRole does not reach them. Without it, each AppKind names no
// namespace, the server is told none, and there is no such Role.
func checkKindsNamespace(t *testing.T, cluster, dir string, namespaced bool) {
	t.Helper()
	wantNS, kinds := "", 0
	if namespaced {
		wantNS = kindsNS
	}
	var role, binding bool
	// From the release that reads the DataServiceKinds, whose CRD the
	// cluster then renders, the Role holds them beside the AppKinds.
	wantRules := appKindObjectRules
	if _, err := os.Stat(filepath.Join(dir, "customresourcedefinition-dataservicekinds.machines.holos.run.yaml")); err == nil {
		wantRules = map[string][]string{}
		for k, v := range appKindObjectRules {
			wantRules[k] = v
		}
		for k, v := range dataServiceKindObjectRules {
			wantRules[k] = v
		}
	}
	for _, o := range readRenderedObjects(t, dir) {
		switch {
		case o.Kind == "AppKind":
			kinds++
			if o.Metadata.Namespace != wantNS {
				t.Errorf("%s: AppKind %s is in namespace %q, want %q", cluster, o.Metadata.Name, o.Metadata.Namespace, wantNS)
			}
		case o.Kind == "Role" && o.Metadata.Name == appKindsRole:
			role = true
			if got := rulesOf(o); o.Metadata.Namespace != kindsNS || !reflect.DeepEqual(got, wantRules) {
				t.Errorf("%s: Role %s/%s = %v, want %v in %s", cluster, o.Metadata.Namespace, appKindsRole, got, wantRules, kindsNS)
			}
		case o.Kind == "RoleBinding" && o.Metadata.Name == appKindsRole:
			binding = o.Metadata.Namespace == kindsNS && o.RoleRef.Kind == "Role" && o.RoleRef.Name == appKindsRole && len(o.Subjects) == 1 &&
				o.Subjects[0].Kind == "ServiceAccount" && o.Subjects[0].Name == "machines-api" && o.Subjects[0].Namespace == "machines-api"
		case o.Kind == "ClusterRole" && namespaced:
			for key := range rulesOf(o) {
				if strings.HasPrefix(key, "machines.holos.run/appkinds") || strings.HasPrefix(key, "machines.holos.run/dataservicekinds") {
					t.Errorf("%s: ClusterRole %s reaches %s in every namespace", cluster, o.Metadata.Name, key)
				}
			}
		}
	}
	if kinds == 0 {
		t.Errorf("%s renders no AppKind", cluster)
	}
	if role != namespaced || binding != namespaced {
		t.Errorf("%s: Role %s rendered %v, bound to machines-api alone %v; want %v", cluster, appKindsRole, role, binding, namespaced)
	}
	var env []string
	for _, o := range decodeAll(t, dir) {
		if o["kind"] != "Deployment" || meta(o)["name"] != "machines-api" {
			continue
		}
		cs, _ := dig(o, "spec", "template", "spec", "containers").([]any)
		for _, c := range cs {
			vars, _ := dig(c, "env").([]any)
			for _, v := range vars {
				if dig(v, "name") == kindsNSEnv {
					env = append(env, fmt.Sprint(dig(v, "value")))
				}
			}
		}
	}
	if got := strings.Join(env, ","); got != wantNS {
		t.Errorf("%s: %s = %q, want %q", cluster, kindsNSEnv, got, wantNS)
	}
}

// TestMachinesAPIKindsNamespace checks that the AppKinds' namespace follows
// the pinned release, in the committed render: from 0.44.0 a cluster's
// AppKinds are in machines-api's namespace, and the AppKind CRD rendered
// beside them, the release's, has the scope they are written for, so that
// Argo CD never applies a kind its CRD refuses. With RENDERTEST_TOOLS=1 it
// also renders marina in a copy of the module whose gate opens at the release
// marina pins, so the namespaced side renders before a cluster pins 0.44.0.
func TestMachinesAPIKindsNamespace(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
		if err != nil {
			t.Fatal(err)
		}
		namespaced := namespacesKinds(t, string(pins))
		checkKindsNamespace(t, cluster, dir, namespaced)
		want := "Cluster"
		if namespaced {
			want = "Namespaced"
		}
		crd := findKind(t, decodeAll(t, dir), "CustomResourceDefinition", "appkinds.machines.holos.run")
		if got := dig(crd, "spec", "scope"); got != want {
			t.Errorf("%s: the AppKind CRD's scope is %v, and its AppKinds are written for %s", cluster, got, want)
		}
	}

	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the namespaced AppKinds on marina, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	name := filepath.Join("components", "machines-api.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), kindsNamespaceGate) != 1 {
		t.Fatalf("%s does not hold the gate %q once", name, kindsNamespaceGate)
	}
	for _, open := range []bool{true, false} {
		dir := module(t, map[string]string{name: strings.Replace(string(data), kindsNamespaceGate, fmt.Sprintf("enabled && %v", open), 1)})
		if out, err := run(dir, "holos", "render", "component", "./components/machines-api",
			"-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", "rendered"); err != nil {
			t.Fatalf("holos render component machines-api: %v:\n%s", err, out)
		}
		checkKindsNamespace(t, fmt.Sprintf("marina (namespaced %v)", open), filepath.Join(dir, "rendered", "clusters", "marina", "components", "machines-api"), open)
	}
}

// applyDryRun is the server-side apply of o as id in a dry run, with which
// Argo CD compares an object that exists (controller.diff.server.side). It
// returns the status code and the body.
func (s *apiServer) applyDryRun(o map[string]any, id identity) (int, string) {
	s.t.Helper()
	b, err := json.Marshal(o)
	if err != nil {
		s.t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPatch, s.url+objectPath(o, true)+"?dryRun=All&force=true&fieldManager=argocd-controller", bytes.NewReader(b))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/apply-patch+yaml")
	req.Header.Set("Impersonate-User", id.user)
	for _, g := range id.groups {
		req.Header.Add("Impersonate-Group", g)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// TestAppKindScopeReplaced moves a cluster's AppKinds from the cluster-scoped
// CRD to the namespaced one, and back, under the platform's committed
// app-kind-writers, as the runbook does (holos/README.md, The AppKinds'
// namespace), with the AppKinds and the CRD marina renders:
//
//   - the API server refuses the one scope over the other, in the
//     server-side dry run Argo CD compares with too;
//   - the policy lets the admin delete no AppKind, and still does not hold up
//     the delete of the CRD, whose objects the API server removes itself,
//     past admission;
//   - the policy holds a namespaced AppKind in every namespace as it held the
//     cluster-scoped one;
//   - saved AppKinds are put back as Argo CD's account, and by no other.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestAppKindScopeReplaced(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	asOwner, asPerson := marinaIdentities(t)
	component := committed(t, "machines-api")
	for _, ns := range []string{kindsNS, "tenant"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	// Everyone may do anything RBAC decides, so what refuses is admission.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	crdOf := func(scope string) map[string]any {
		c := copyObject(findKind(t, component, "CustomResourceDefinition", "appkinds.machines.holos.run"))
		c["spec"].(map[string]any)["scope"] = scope
		return c
	}
	kindsIn := func(ns string) []map[string]any {
		var out []map[string]any
		for _, o := range ofKind(component, "AppKind") {
			o = copyObject(o)
			delete(meta(o), "namespace")
			if ns != "" {
				meta(o)["namespace"] = ns
			}
			out = append(out, o)
		}
		return out
	}
	served := func() {
		t.Helper()
		waitFor(t, "the AppKind CRD to be served", func() bool {
			code, _ := s.call("GET", "/apis/machines.holos.run/v1alpha1/appkinds", nil, nil, false)
			return code == 200
		})
	}
	refused := func(what string, id identity, method string, o map[string]any, want string) {
		t.Helper()
		body, named := any(o), method != "POST"
		if method == "DELETE" {
			body = nil
		}
		if code, msg := s.call(method, objectPath(o, named), body, &id, true); code < 300 || !strings.Contains(msg, want) {
			t.Errorf("%s: %d %s; want refused with %q", what, code, msg, want)
		}
	}
	const onlyArgoCD = "Only Argo CD may write an AppKind"
	writeAll := func(objects []map[string]any) {
		t.Helper()
		for _, o := range objects {
			id := asArgoCD
			if code, msg := s.call("POST", objectPath(o, false), o, &id, false); code != 201 {
				t.Fatalf("Argo CD creates AppKind %v: %d %s", meta(o)["name"], code, msg)
			}
		}
	}

	policy := findKind(t, committed(t, "app-definition"), "ValidatingAdmissionPolicy", "app-kind-writers")
	s.create(policy)
	s.create(findKind(t, committed(t, "app-definition"), "ValidatingAdmissionPolicyBinding", "app-kind-writers"))

	// replace moves from one scope to the other, as the admin.
	replace := func(from, to, fromNS, toNS string) {
		t.Helper()
		old := kindsIn(fromNS)
		over := s.get(crdOf(from))
		over["spec"].(map[string]any)["scope"] = to
		if code, msg := s.call("PUT", objectPath(over, true), over, nil, true); code != 422 || !strings.Contains(msg, "spec.scope") {
			t.Errorf("%s over %s: %d %s; want refused for spec.scope", to, from, code, msg)
		}
		if code, msg := s.applyDryRun(crdOf(to), asArgoCD); code != 422 || !strings.Contains(msg, "spec.scope") {
			t.Errorf("Argo CD compares %s with %s: %d %s; want refused for spec.scope", to, from, code, msg)
		}
		refused("the admin deletes an AppKind", admin, "DELETE", old[0], onlyArgoCD)
		if code, msg := s.call("DELETE", objectPath(crdOf(from), true), nil, nil, false); code != 200 {
			t.Fatalf("the admin deletes the CRD: %d %s", code, msg)
		}
		waitFor(t, "the CRD to be gone with its AppKinds", func() bool {
			code, _ := s.call("GET", objectPath(crdOf(from), true), nil, nil, false)
			return code == 404
		})
		s.create(crdOf(to))
		served()
		waitFor(t, "the new scope to be served", func() bool {
			code, _ := s.call("GET", objectPath(kindsIn(toNS)[0], false), nil, nil, false)
			return code == 200
		})
		if code, body := s.call("GET", "/apis/machines.holos.run/v1alpha1/appkinds", nil, nil, false); code != 200 || strings.Contains(body, `"kind":"AppKind",`) {
			t.Errorf("the new CRD has AppKinds before any is written: %d %s", code, body)
		}
	}

	s.create(crdOf("Cluster"))
	served()
	waitFor(t, "app-kind-writers to hold", func() bool {
		o := kindsIn("")[0]
		code, msg := s.call("POST", objectPath(o, false), o, nil, true)
		return code == 403 && strings.Contains(msg, onlyArgoCD)
	})
	writeAll(kindsIn(""))

	replace("Cluster", "Namespaced", "", kindsNS)
	for _, ns := range []string{kindsNS, "tenant"} {
		o := kindsIn(ns)[0]
		// The policy engine learns the new CRD's scope on its own.
		waitFor(t, "app-kind-writers to hold in "+ns, func() bool {
			code, msg := s.call("POST", objectPath(o, false), o, nil, true)
			return code == 403 && strings.Contains(msg, onlyArgoCD)
		})
		for who, id := range map[string]identity{"the Machines service": asMachinesAPI, "a platform owner": asOwner, "a person": asPerson, "KRO": asKRO} {
			refused(who+" creates an AppKind in "+ns, id, "POST", o, onlyArgoCD)
		}
	}
	writeAll(kindsIn(kindsNS))
	kind := s.get(kindsIn(kindsNS)[0])
	refused("the admin changes a namespaced AppKind", admin, "PUT", kind, onlyArgoCD)
	refused("the admin deletes a namespaced AppKind", admin, "DELETE", kind, onlyArgoCD)
	kind["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True", "reason": "DefinitionActive", "message": "", "lastTransitionTime": "2026-12-10T00:00:00Z"}}}
	for who, id := range map[string]identity{"Argo CD": asArgoCD, "the admin": admin} {
		if code, msg := s.call("PUT", objectPath(kind, true)+"/status", kind, &id, true); code != 403 || !strings.Contains(msg, "Only the Machines service may write the status") {
			t.Errorf("%s writes a namespaced AppKind's status: %d %s", who, code, msg)
		}
	}
	svc := asMachinesAPI
	if code, msg := s.call("PUT", objectPath(kind, true)+"/status", kind, &svc, false); code != 200 {
		t.Errorf("the Machines service writes a namespaced AppKind's status: %d %s", code, msg)
	}

	// Back again, from the saved AppKinds: the admin is refused as itself,
	// and passes as Argo CD's account.
	replace("Namespaced", "Cluster", kindsNS, "")
	waitFor(t, "app-kind-writers to hold again", func() bool {
		o := kindsIn("")[0]
		code, msg := s.call("POST", objectPath(o, false), o, nil, true)
		return code == 403 && strings.Contains(msg, onlyArgoCD)
	})
	writeAll(kindsIn(""))
	for _, o := range kindsIn("") {
		s.get(o)
	}
}
