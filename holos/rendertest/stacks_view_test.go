package rendertest

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestStacksView checks, against a real API server, that a claim's owners
// and editors on marina read the Holos API's Stacks in the claim's namespace
// and change none, and that a claim's viewers read none. The rules come from
// holos-api-stacks-reader, which aggregates into admin, edit and view
// (StacksReader, components/console-project-root), and which the
// console-project-root component renders. A claim's viewers are bound to nothing in
// Kubernetes, so they read no Stack.
//
// The claims are hello-app, whose owners hold admin and editors edit, and
// previews-team, whose ownerAccess is view, so both its roles hold view.
// kube-apiserver alone does not aggregate (the controller manager does), so
// the test binds, in the claim's namespace, what each claim's role
// aggregates: Kubernetes' own system:aggregate-to-<role>, and each committed
// ClusterRole of the console-project-root component labelled to aggregate into it.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestStacksView(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	// A stand-in for holos-api's Stack CRD: the group, names and scope.
	stackCRD := kindCRD("Stack", "stacks")
	meta(stackCRD)["name"] = "stacks.api.holos.run"
	delete(meta(stackCRD), "labels")
	stackCRD["spec"].(map[string]any)["group"] = "api.holos.run"
	stackCRD["spec"].(map[string]any)["scope"] = "Namespaced"
	s.create(stackCRD)

	stack := func(ns string) map[string]any {
		return map[string]any{
			"apiVersion": "api.holos.run/v1alpha1", "kind": "Stack",
			"metadata": map[string]any{"name": "probe", "namespace": ns},
			"spec":     map[string]any{},
		}
	}
	claims := []string{"hello-app", "previews-team"}
	for _, ns := range append([]string{"other"}, claims...) {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	waitFor(t, "the Stack kind to be served", func() bool {
		code, _ := s.call("POST", objectPath(stack("other"), false), stack("other"), nil, false)
		return code == 201
	})
	for _, ns := range claims {
		s.create(stack(ns))
	}

	// aggregated are the committed ClusterRoles each default role
	// aggregates, by the label that names it.
	const stacksView = "holos-api-stacks-reader"
	aggregated := map[string][]string{}
	found := false
	for _, o := range ofKind(committed(t, "console-project-root"), "ClusterRole") {
		labels, _ := meta(o)["labels"].(map[string]any)
		created := false
		for _, to := range []string{"admin", "edit", "view"} {
			if labels["rbac.authorization.k8s.io/aggregate-to-"+to] != "true" {
				continue
			}
			aggregated[to] = append(aggregated[to], fmt.Sprint(meta(o)["name"]))
			if !created {
				s.create(o)
				created = true
			}
		}
		if meta(o)["name"] == stacksView {
			found = true
		}
	}
	if !found {
		t.Fatalf("the console-project-root component renders no ClusterRole %s", stacksView)
	}
	for _, to := range []string{"admin", "edit", "view"} {
		if !slices.Contains(aggregated[to], stacksView) {
			t.Errorf("%s does not aggregate into %s", stacksView, to)
		}
	}

	asGroup := func(group string) identity {
		return identity{user: "probe-person", groups: []string{group, "system:authenticated"}}
	}
	type member struct {
		claim, role, group, access string
	}
	var members []member
	for _, claim := range claims {
		objects := committed(t, "project-"+claim)
		for _, r := range []string{"owner", "editor"} {
			rb := copyObject(findKind(t, objects, "RoleBinding", claim+"-"+r+"s"))
			s.create(rb)
			subject := rb["subjects"].([]any)[0].(map[string]any)
			access := fmt.Sprint(rb["roleRef"].(map[string]any)["name"])
			members = append(members, member{claim, r, fmt.Sprint(subject["name"]), access})
		}
	}

	// Bind, in the claim's namespace, the ClusterRoles each member's role
	// holds through aggregation: Kubernetes' own system:aggregate-to-<role>,
	// and the console-project-root component's labelled ones. admin aggregates
	// edit, which aggregates view.
	chain := map[string][]string{"admin": {"admin", "edit", "view"}, "edit": {"edit", "view"}, "view": {"view"}}
	for _, m := range members {
		var names []string
		for _, to := range chain[m.access] {
			names = append(names, "system:aggregate-to-"+to)
			for _, name := range aggregated[to] {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		for _, name := range names {
			s.create(map[string]any{
				"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
				"metadata": map[string]any{"name": m.role + "s-" + strings.ReplaceAll(name, ":", "-"), "namespace": m.claim},
				"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": name},
				"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": m.group}},
			})
		}
	}

	stacks := func(ns string) string { return "/apis/api.holos.run/v1alpha1/namespaces/" + ns + "/stacks" }
	for _, m := range members {
		id := asGroup(m.group)
		who := fmt.Sprintf("the %ss of %s, with %s,", m.role, m.claim, m.access)
		for _, path := range []string{stacks(m.claim), stacks(m.claim) + "/probe", stacks(m.claim) + "?watch=true&timeoutSeconds=1"} {
			if code, msg := s.call("GET", path, nil, &id, false); code != 200 {
				t.Errorf("%s may not get %s: %d %s", who, path, code, msg)
			}
		}
		if code, msg := s.call("GET", stacks("other"), nil, &id, false); code != 403 {
			t.Errorf("%s may list Stacks in another namespace: %d %s", who, code, msg)
		}
		if code, msg := s.call("POST", stacks(m.claim), stack(m.claim), &id, true); code != 403 {
			t.Errorf("%s may create a Stack with kubectl: %d %s", who, code, msg)
		}
		for _, method := range []string{"PUT", "DELETE"} {
			body := any(nil)
			if method == "PUT" {
				body = s.get(stack(m.claim))
			}
			if code, msg := s.call(method, stacks(m.claim)+"/probe", body, &id, true); code != 403 {
				t.Errorf("%s may %s a Stack with kubectl: %d %s", who, method, code, msg)
			}
		}
	}

	// A claim's viewers are bound to nothing in Kubernetes.
	viewer := asGroup("oidc:/projects/hello-app/roles/viewer")
	if code, msg := s.call("GET", stacks("hello-app"), nil, &viewer, false); code != 403 {
		t.Errorf("a viewer of hello-app may list Stacks: %d %s", code, msg)
	}
}
