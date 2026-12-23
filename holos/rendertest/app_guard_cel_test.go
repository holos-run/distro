package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
)

// policyEval evaluates a ValidatingAdmissionPolicy's CEL the way the API
// server does, close enough for its own expressions: its matchConditions, then
// its variables in order, then its validations, against one request. It uses
// the CEL libraries the API server's environment has that the policies use:
// optional types and the strings and lists extensions.
type policyEval struct {
	env    *cel.Env
	policy map[string]any
	// namespaceObject is the Namespace of the request, which the API server
	// reads for a namespaced object, or nil.
	namespaceObject map[string]any
}

func newPolicyEval(t *testing.T, policy map[string]any) *policyEval {
	t.Helper()
	env, err := cel.NewEnv(
		cel.Variable("request", cel.DynType),
		cel.Variable("object", cel.DynType),
		cel.Variable("oldObject", cel.DynType),
		cel.Variable("variables", cel.DynType),
		cel.Variable("namespaceObject", cel.DynType),
		cel.OptionalTypes(),
		ext.Strings(),
		ext.Lists(),
	)
	if err != nil {
		t.Fatal(err)
	}
	return &policyEval{env: env, policy: policy}
}

func (p *policyEval) eval(t *testing.T, expr string, vars map[string]any) any {
	t.Helper()
	ast, iss := p.env.Compile(expr)
	if iss.Err() != nil {
		t.Fatalf("compiling %q: %v", expr, iss.Err())
	}
	prg, err := p.env.Program(ast)
	if err != nil {
		t.Fatalf("program %q: %v", expr, err)
	}
	out, _, err := prg.Eval(vars)
	if err != nil {
		t.Fatalf("evaluating %q: %v", expr, err)
	}
	return out.Value()
}

// admit returns whether the policy matches the request, and the messages of
// the validations it fails, empty when it admits it.
func (p *policyEval) admit(t *testing.T, request, object, oldObject map[string]any) (bool, []string) {
	t.Helper()
	spec := p.policy["spec"].(map[string]any)
	variables := map[string]any{}
	vars := map[string]any{"request": request, "object": object, "oldObject": oldObject, "variables": variables, "namespaceObject": p.namespaceObject}
	if p.namespaceObject == nil {
		vars["namespaceObject"] = nil
	}
	if object == nil {
		vars["object"] = nil
	}
	if oldObject == nil {
		vars["oldObject"] = nil
	}
	conditions, _ := spec["matchConditions"].([]any)
	for _, c := range conditions {
		if p.eval(t, c.(map[string]any)["expression"].(string), vars) != true {
			return false, nil
		}
	}
	if vs, ok := spec["variables"].([]any); ok {
		for _, v := range vs {
			m := v.(map[string]any)
			variables[m["name"].(string)] = p.eval(t, m["expression"].(string), vars)
		}
	}
	var failed []string
	for _, v := range spec["validations"].([]any) {
		m := v.(map[string]any)
		if p.eval(t, m["expression"].(string), vars) != true {
			failed = append(failed, fmt.Sprint(p.eval(t, m["messageExpression"].(string), vars)))
		}
	}
	return true, failed
}

// kroRequest is a request by KRO's ServiceAccount to write o.
func kroRequest(op string, o map[string]any) map[string]any {
	md := o["metadata"].(map[string]any)
	group, _, found := strings.Cut(fmt.Sprint(o["apiVersion"]), "/")
	if !found {
		group = ""
	}
	r := map[string]any{
		"operation": op,
		"name":      md["name"],
		"resource":  map[string]any{"group": group, "resource": plural(fmt.Sprint(o["kind"]))},
		"userInfo":  map[string]any{"username": "system:serviceaccount:kro:kro"},
	}
	if ns, ok := md["namespace"]; ok {
		r["namespace"] = ns
	} else if o["kind"] == "Namespace" {
		r["namespace"] = md["name"]
	}
	return r
}

// asChild is a copy of o as KRO writes it for the instance app of the given
// instance kind and group, with the labels KRO sets.
func asChild(o map[string]any, kind, group, app string) map[string]any {
	var out map[string]any
	b, _ := json.Marshal(o)
	_ = json.Unmarshal(b, &out)
	md := out["metadata"].(map[string]any)
	labels, _ := md["labels"].(map[string]any)
	if labels == nil {
		labels = map[string]any{}
	}
	labels["applyset.kubernetes.io/part-of"] = "applyset-" + strings.ToLower(kind) + "-" + app + "-v1"
	labels["kro.run/instance-kind"] = kind
	labels["kro.run/instance-group"] = group
	labels["kro.run/instance-name"] = app
	md["labels"] = labels
	return out
}

// TestAppGuardCEL evaluates the write guards of an App and the compositions
// it nests against requests KRO could make: every child of the App, its
// Claim and its MachinesAPI as the definitions render them is admitted by
// kro-app-guard, in the namespace the App's Claim made, and a child of
// another name, of another composition, a binding to other subjects or
// role, an adoption, a Pod Security label on the Namespace, a child in a
// namespace another Claim made or no Claim made, and a Deployment of
// another instance are refused. kro-child-guard admits a child of a kind in
// the compositions' group in the namespace its own Claim made, and no other.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestAppGuardCEL(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	dir := module(t, nil)
	component := renderAppDefinition(t, dir)
	_, _, byKey := evalApp(t, component, map[string]string{
		"schema.metadata.name":         fixtureName,
		"schema.spec.creator.username": "creator",
		"schema.spec.creator.email":    "creator@example.com",
	})
	const group = "machines.holos.run"
	guard := newPolicyEval(t, findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-guard"))
	kinds := newPolicyEval(t, findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-kinds-guard"))
	of := func(key string) *child {
		c := byKey[key]
		if c == nil {
			t.Fatalf("no child %s", key)
		}
		return c
	}
	child := func(key string) map[string]any {
		c := of(key)
		return asChild(c.object, c.kind, group, fixtureName)
	}
	// The App's Namespace, as its Claim made it, is the namespace of every
	// request in it.
	claimNS := child("Namespace/" + fixtureName)
	guard.namespaceObject = claimNS
	if of("Namespace/"+fixtureName).kind != "Claim" {
		t.Fatalf("the App's Namespace is the %s's, want the Claim's", of("Namespace/"+fixtureName).kind)
	}

	// Every child, created and deleted.
	for key, c := range byKey {
		o := asChild(c.object, c.kind, group, fixtureName)
		for _, op := range []string{"CREATE", "DELETE"} {
			obj, old := o, map[string]any(nil)
			if op == "DELETE" {
				obj, old = nil, o
			}
			matched, failed := guard.admit(t, kroRequest(op, o), obj, old)
			if !matched || len(failed) > 0 {
				t.Errorf("%s %s (%s's): matched %v, refused %v; want admitted", op, key, c.kind, matched, failed)
			}
			if matched, _ := kinds.admit(t, kroRequest(op, o), obj, old); matched {
				t.Errorf("%s %s: kro-app-kinds-guard matched a composition's child", op, key)
			}
		}
	}

	refused := func(name string, p *policyEval, op string, obj, old map[string]any, want string) {
		t.Helper()
		o := obj
		if o == nil {
			o = old
		}
		matched, failed := p.admit(t, kroRequest(op, o), obj, old)
		if !matched {
			t.Errorf("%s: the policy does not match", name)
			return
		}
		if !strings.Contains(strings.Join(failed, "; "), want) {
			t.Errorf("%s: refused with %v, want %q", name, failed, want)
		}
	}

	cm := child("ConfigMap/project")
	cm["metadata"].(map[string]any)["name"] = "other"
	refused("a ConfigMap the definition does not render", guard, "CREATE", cm, nil, "renders no such child")

	other := child("ConfigMap/project")
	other["metadata"].(map[string]any)["namespace"] = "machines-api"
	refused("a ConfigMap in another namespace", guard, "CREATE", other, nil, "renders no such child")

	// A child the Claim renders, written by the MachinesAPI, and the
	// reverse: each definition holds its own children.
	swapped := asChild(of("ConfigMap/project").object, "MachinesAPI", group, fixtureName)
	refused("the Claim's ConfigMap written by the MachinesAPI", guard, "CREATE", swapped, nil, "the definition of MachinesAPI renders no such child")
	swapped = asChild(of("Deployment/signin-"+fixtureName).object, "Claim", group, fixtureName)
	refused("the MachinesAPI's Deployment written by the Claim", guard, "CREATE", swapped, nil, "the definition of Claim renders no such child")
	swapped = asChild(of("Deployment/signin-"+fixtureName).object, "App", group, fixtureName)
	refused("the MachinesAPI's Deployment written by the App", guard, "CREATE", swapped, nil, "the definition of App renders no such child")

	// The App's own children: a Claim and a MachinesAPI of its name.
	nested := child("Claim/" + fixtureName)
	if of("Claim/"+fixtureName).kind != "App" {
		t.Errorf("the Claim %s is the %s's child, want the App's", fixtureName, of("Claim/"+fixtureName).kind)
	}
	nested["metadata"].(map[string]any)["name"] = "someone-else"
	refused("a Claim of another name", guard, "CREATE", nested, nil, "the definition of App renders no such child")

	rb := child("RoleBinding/" + fixtureName + "-owners")
	rb["subjects"] = []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}}
	refused("a binding to other subjects", guard, "CREATE", rb, nil, "roleRef and subjects")

	rb = child("RoleBinding/" + fixtureName + "-owners")
	rb["roleRef"].(map[string]any)["name"] = "cluster-admin"
	refused("a binding to another role", guard, "CREATE", rb, nil, "roleRef and subjects")

	adopted := child("ConfigMap/project")
	unowned := child("ConfigMap/project")
	delete(unowned["metadata"].(map[string]any)["labels"].(map[string]any), "applyset.kubernetes.io/part-of")
	refused("an adoption", guard, "UPDATE", adopted, unowned, "may not adopt")

	ns := child("Namespace/" + fixtureName)
	ns["metadata"].(map[string]any)["labels"].(map[string]any)["pod-security.kubernetes.io/enforce"] = "privileged"
	refused("a Pod Security label", guard, "CREATE", ns, nil, "pod-security.kubernetes.io/*")

	role := child("Role/machines-api-robots-" + fixtureName)
	role["rules"] = append(role["rules"].([]any), map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "verbs": []any{"list"}})
	refused("a Role with a rule the definition does not render", guard, "CREATE", role, nil, "its rules are not")

	role = child("Role/machines-api-robots-" + fixtureName)
	role["rules"].([]any)[0].(map[string]any)["resourceNames"] = []any{"robot-other"}
	refused("a Role naming another App's robot", guard, "CREATE", role, nil, "its rules are not")

	imp := child("ClusterRole/seabank-authenticator-impersonator-project-" + fixtureName)
	imp["rules"].([]any)[0].(map[string]any)["resourceNames"] = []any{"system:admin"}
	refused("an impersonator role naming another user", guard, "CREATE", imp, nil, "its rules are not")

	imp = child("ClusterRole/seabank-authenticator-impersonator-project-" + fixtureName)
	imp["rules"].([]any)[0].(map[string]any)["resourceNames"] = []any{clusterOIDCNames(t, "marina").user("someone-else", "someone-else@example.com")}
	if matched, failed := guard.admit(t, kroRequest("CREATE", imp), imp, nil); !matched || len(failed) > 0 {
		t.Errorf("an impersonator role for another creator's username: matched %v, refused %v; want admitted, as the guard cannot see the App", matched, failed)
	}

	inKube := child("ConfigMap/project")
	inKube["metadata"].(map[string]any)["namespace"] = "kube-system"
	refused("a ConfigMap in kube-system", guard, "CREATE", inKube, nil, "is in the namespace the Claim of its own record made, the own child of a root only where that Claim is of a root of the same kind, or in one of")

	// The namespace of the MachinesAPI's children is its spec's, admitted
	// only for who made it: the Claim of the App's name.
	secret := child("Secret/machines-api-secrets")
	for _, c := range []struct {
		name string
		ns   map[string]any
	}{
		{"a namespace another App's Claim made", asChild(of("Namespace/"+fixtureName).object, "Claim", group, "someone-else")},
		{"a namespace a Claim of another group made", asChild(of("Namespace/"+fixtureName).object, "Claim", "example.com", fixtureName)},
		{"a namespace the App made, not its Claim", asChild(of("Namespace/"+fixtureName).object, "App", group, fixtureName)},
		{"a namespace no instance of KRO made", of("Namespace/" + fixtureName).object},
	} {
		guard.namespaceObject = c.ns
		refused("the MachinesAPI's Secret in "+c.name, guard, "CREATE", secret, nil, "is in the namespace the Claim of its own record made")
	}
	unlabelled := asChild(of("Namespace/"+fixtureName).object, "Claim", group, fixtureName)
	delete(unlabelled["metadata"].(map[string]any)["labels"].(map[string]any), "applyset.kubernetes.io/part-of")
	guard.namespaceObject = unlabelled
	refused("the MachinesAPI's Secret in a namespace with a Claim's labels but no applyset", guard, "CREATE", secret, nil, "is in the namespace the Claim of its own record made")
	guard.namespaceObject = claimNS

	// An App's children from before the split, which no definition renders
	// now: KRO deletes them, with the App or as a prune, from a Namespace the
	// App made, and may not create them.
	oldNS := asChild(of("Namespace/"+fixtureName).object, "App", group, fixtureName)
	oldCM := asChild(of("ConfigMap/project").object, "App", group, fixtureName)
	oldOrg := asChild(of("Organization/"+fixtureName).object, "App", group, fixtureName)
	guard.namespaceObject = oldNS
	for _, o := range []map[string]any{oldNS, oldCM, oldOrg} {
		if matched, failed := guard.admit(t, kroRequest("DELETE", o), nil, o); !matched || len(failed) > 0 {
			t.Errorf("KRO deletes %s, an App's child from before the split: matched %v, refused %v; want admitted", objectKey(o), matched, failed)
		}
		refused("KRO creates "+objectKey(o)+", an App's child from before the split", guard, "CREATE", o, nil, "the definition of App renders no such child")
	}
	unowned = copyObject(oldCM)
	delete(unowned["metadata"].(map[string]any)["labels"].(map[string]any), "applyset.kubernetes.io/part-of")
	refused("KRO deletes a ConfigMap no instance owns", guard, "DELETE", nil, unowned, "so no instance owns it")
	guard.namespaceObject = claimNS

	deploy := asChild(of("Deployment/signin-"+fixtureName).object, "Probe", "kro-probe.holos.run", "p")
	if matched, _ := guard.admit(t, kroRequest("CREATE", deploy), deploy, nil); matched {
		t.Error("kro-app-guard matched a child of another kind of instance")
	}
	refused("a Deployment of another instance", kinds, "CREATE", deploy, nil, "only the children of an App, a Claim or a MachinesAPI")

	// kro-child-guard: a child of a kind of the compositions' group that is
	// none of the three, such as a kind's own database, in the namespace
	// the Claim of its own name made, and in no other (Preview_Environments,
	// interview Q24).
	args := []string{"holos", "render", "component", "./components/kro", "-t", "clusterName=marina",
		"-t", "holos_component_name=kro", "--write-to", "rendered"}
	if out, err := run(dir, args...); err != nil {
		t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
	}
	childGuard := newPolicyEval(t, findKind(t, decodeAll(t, filepath.Join(dir, "rendered", "clusters", "marina", "components", "kro")), "ValidatingAdmissionPolicy", "kro-child-guard"))
	// namespaced is o as the child of a namespaced instance in ns.
	namespaced := func(o map[string]any, ns string) map[string]any {
		o["metadata"].(map[string]any)["labels"].(map[string]any)["kro.run/instance-namespace"] = ns
		return o
	}
	db := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "db", "namespace": fixtureName}}
	layer := asChild(db, "FutureKind", group, fixtureName)
	childGuard.namespaceObject = claimNS
	if matched, failed := childGuard.admit(t, kroRequest("CREATE", layer), layer, nil); !matched || len(failed) > 0 {
		t.Errorf("a kind's ConfigMap in the namespace its Claim made: matched %v, refused %v; want admitted", matched, failed)
	}
	for _, c := range []struct {
		name string
		obj  map[string]any
		ns   map[string]any
	}{
		{"another root's Claim's namespace", layer, asChild(of("Namespace/"+fixtureName).object, "Claim", group, "someone-else")},
		{"a namespace no instance of KRO made", layer, of("Namespace/" + fixtureName).object},
		{"its Claim's namespace, as a kind of another group", asChild(db, "FutureKind", "example.com", fixtureName), claimNS},
		{"its Claim's namespace, as a namespaced instance of its name", namespaced(asChild(db, "FutureKind", group, fixtureName), "elsewhere"), claimNS},
	} {
		childGuard.namespaceObject = c.ns
		refused("a kind's ConfigMap in "+c.name, childGuard, "CREATE", c.obj, nil, "is not the namespace of the instance, nor one the Claim of its composition made")
	}
}
