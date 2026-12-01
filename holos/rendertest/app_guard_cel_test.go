package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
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
}

func newPolicyEval(t *testing.T, policy map[string]any) *policyEval {
	t.Helper()
	env, err := cel.NewEnv(
		cel.Variable("request", cel.DynType),
		cel.Variable("object", cel.DynType),
		cel.Variable("oldObject", cel.DynType),
		cel.Variable("variables", cel.DynType),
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
	vars := map[string]any{"request": request, "object": object, "oldObject": oldObject, "variables": variables}
	if object == nil {
		vars["object"] = nil
	}
	if oldObject == nil {
		vars["oldObject"] = nil
	}
	for _, c := range spec["matchConditions"].([]any) {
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

// asChild is a copy of o as KRO writes it for the App app of the given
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
	labels["applyset.kubernetes.io/part-of"] = "applyset-test-v1"
	labels["kro.run/instance-kind"] = kind
	labels["kro.run/instance-group"] = group
	labels["kro.run/instance-name"] = app
	md["labels"] = labels
	return out
}

// TestAppGuardCEL evaluates the App's write guards against requests KRO
// could make: every child of an App as the definition renders it is admitted
// by kro-app-guard, and a child of another name, a binding to other
// subjects or role, an adoption, a Pod Security label on the Namespace and
// a Deployment of another instance are refused.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestAppGuardCEL(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	dir := module(t, nil)
	component := renderAppDefinition(t, dir)
	_, _, byKey := evalChildren(t, findKind(t, component, "ResourceGraphDefinition", "app"), map[string]string{
		"schema.metadata.name":         fixtureName,
		"schema.spec.creator.username": "creator",
		"schema.spec.creator.email":    "creator@example.com",
	})
	guard := newPolicyEval(t, findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-guard"))
	kinds := newPolicyEval(t, findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-kinds-guard"))
	child := func(key string) map[string]any {
		c := byKey[key]
		if c == nil {
			t.Fatalf("no child %s", key)
		}
		return asChild(c.object, "App", "machines.holos.run", fixtureName)
	}

	// Every child, created and deleted.
	for key, c := range byKey {
		o := asChild(c.object, "App", "machines.holos.run", fixtureName)
		for _, op := range []string{"CREATE", "DELETE"} {
			obj, old := o, map[string]any(nil)
			if op == "DELETE" {
				obj, old = nil, o
			}
			matched, failed := guard.admit(t, kroRequest(op, o), obj, old)
			if !matched || len(failed) > 0 {
				t.Errorf("%s %s: matched %v, refused %v; want admitted", op, key, matched, failed)
			}
			if matched, _ := kinds.admit(t, kroRequest(op, o), obj, old); matched {
				t.Errorf("%s %s: kro-app-kinds-guard matched an App's child", op, key)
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
	imp["rules"].([]any)[0].(map[string]any)["resourceNames"] = []any{"oidc:someone-else"}
	if matched, failed := guard.admit(t, kroRequest("CREATE", imp), imp, nil); !matched || len(failed) > 0 {
		t.Errorf("an impersonator role for another creator's username: matched %v, refused %v; want admitted, as the guard cannot see the App", matched, failed)
	}

	inKube := child("ConfigMap/project")
	inKube["metadata"].(map[string]any)["namespace"] = "kube-system"
	refused("a ConfigMap in kube-system", guard, "CREATE", inKube, nil, "is in the App's own namespace or in one of")

	deploy := asChild(byKey["Deployment/signin-"+fixtureName].object, "Probe", "kro-probe.holos.run", "p")
	if matched, _ := guard.admit(t, kroRequest("CREATE", deploy), deploy, nil); matched {
		t.Error("kro-app-guard matched a child of another kind of instance")
	}
	refused("a Deployment of another instance", kinds, "CREATE", deploy, nil, "only the children of an App")
}
