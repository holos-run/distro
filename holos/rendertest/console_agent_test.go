package rendertest

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// The ConsoleAgent's names, as components/console-agent.cue has them.
const (
	consoleAgentGroup = "console.holos.run"
	consoleAgentKind  = "ConsoleAgent"
	consoleAgentName  = "holos-console-agent"
	consoleAgentKey   = "holos-console-agent-key"
)

// TestConsoleAgentClaims checks marina's render of the ConsoleAgent kind
// (components/console-agent): every claim's AppProject allows the kind and
// none allows Secret, Role or RoleBinding, which KRO writes for it; the
// definition expands into the agent's five objects, none naming a namespace
// or reading the instance; and KRO may bind the agent's Role by name alone.
func TestConsoleAgentClaims(t *testing.T) {
	objects := committed(t, "console-agent")
	rgd := findKind(t, objects, "ResourceGraphDefinition", "console-agent")
	spec := rgd["spec"].(map[string]any)
	schema := spec["schema"].(map[string]any)
	if schema["group"] != consoleAgentGroup || schema["kind"] != consoleAgentKind || schema["scope"] != "Namespaced" {
		t.Errorf("the definition is of %v %v, %v; want %s %s, Namespaced", schema["group"], schema["kind"], schema["scope"], consoleAgentGroup, consoleAgentKind)
	}
	if _, ok := schema["spec"]; ok {
		t.Errorf("the definition gives ConsoleAgent a spec")
	}
	got := map[string]string{}
	for _, r := range spec["resources"].([]any) {
		tmpl := r.(map[string]any)["template"].(map[string]any)
		md := tmpl["metadata"].(map[string]any)
		got[fmt.Sprint(tmpl["kind"])] = fmt.Sprint(md["name"])
		if _, ok := md["namespace"]; ok {
			t.Errorf("the template of %v names a namespace", tmpl["kind"])
		}
		if b := fmt.Sprint(tmpl); strings.Contains(b, "${") {
			t.Errorf("the template of %v reads the instance", tmpl["kind"])
		}
	}
	want := map[string]string{"ServiceAccount": consoleAgentName, "Role": consoleAgentName, "RoleBinding": consoleAgentName, "Secret": consoleAgentKey, "Deployment": consoleAgentName}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the definition expands into %v, want %v", got, want)
	}

	bind := findKind(t, objects, "ClusterRole", "kro:console-agent:bind")
	rules := bind["rules"].([]any)
	if len(rules) != 1 || fmt.Sprint(rules[0].(map[string]any)["resourceNames"]) != "["+consoleAgentName+"]" {
		t.Errorf("KRO's bind on Roles is not by the agent's Role's name alone: %v", rules)
	}

	for _, claim := range []string{"choria", "hello-app", "hello-two", "practice-manager", "previews-team", "tax-assistant"} {
		ap := findKind(t, committed(t, "project-"+claim), "AppProject", claim)
		kinds := map[string]bool{}
		for _, w := range ap["spec"].(map[string]any)["namespaceResourceWhitelist"].([]any) {
			m := w.(map[string]any)
			kinds[fmt.Sprintf("%v/%v", m["group"], m["kind"])] = true
		}
		if !kinds[consoleAgentGroup+"/"+consoleAgentKind] {
			t.Errorf("claim %s's AppProject does not allow %s", claim, consoleAgentKind)
		}
		for _, k := range []string{"/Secret", "rbac.authorization.k8s.io/Role", "rbac.authorization.k8s.io/RoleBinding"} {
			if kinds[k] {
				t.Errorf("claim %s's AppProject allows %s", claim, k)
			}
		}
	}
}

// TestConsoleAgentGuard checks marina's write guard of a ConsoleAgent's
// children against a real API server: KRO may write each child the
// definition renders, in the instance's own namespace, and nothing else,
// of any kind (kro-console-agent-guard); no other instance's child may be a Deployment
// or a ServiceAccount (kro-console-agent-kinds-guard, and kro-app-kinds-guard
// leaves the agent's to it); and the agent may write its key Secret's data,
// which no guard matches.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestConsoleAgentGuard(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, ns := range []string{"acme", "other"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}

	agent := committed(t, "console-agent")
	policies := append([]map[string]any{}, agent...)
	for _, o := range committed(t, "kro", "app-definition") {
		if n := fmt.Sprint(meta(o)["name"]); n == "kro-child-guard" || n == "kro-app-kinds-guard" {
			policies = append(policies, o)
		}
	}
	for _, kind := range []string{"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
		for _, o := range ofKind(policies, kind) {
			s.create(o)
		}
	}

	// The children as KRO writes them for the ConsoleAgent
	// holos-console-agent in acme: the definition's templates, in the
	// instance's namespace, with the labels KRO stamps.
	child := func(kind, ns, instanceKind string) map[string]any {
		t.Helper()
		rgd := findKind(t, agent, "ResourceGraphDefinition", "console-agent")
		for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
			tmpl := r.(map[string]any)["template"].(map[string]any)
			if tmpl["kind"] != kind {
				continue
			}
			o := copyObject(tmpl)
			meta(o)["namespace"] = ns
			setLabel(o, "applyset.kubernetes.io/part-of", "applyset-acme-v1")
			setLabel(o, "kro.run/instance-kind", instanceKind)
			setLabel(o, "kro.run/instance-group", consoleAgentGroup)
			setLabel(o, "kro.run/instance-name", consoleAgentName)
			setLabel(o, "kro.run/instance-namespace", "acme")
			return o
		}
		t.Fatalf("the definition renders no %s", kind)
		return nil
	}
	write := func(o map[string]any, id identity, dryRun bool) (int, string) {
		return s.call("POST", objectPath(o, false), o, &id, dryRun)
	}
	refused := func(what, policy string, o map[string]any) {
		t.Helper()
		waitFor(t, what, func() bool {
			code, msg := write(o, asKRO, true)
			return (code == 403 || code == 422) && strings.Contains(msg, policy)
		})
	}

	// A child of a name the definition does not render.
	probe := child("Secret", "acme", consoleAgentKind)
	meta(probe)["name"] = "probe"
	refused("a child of another name", "'kro-console-agent-guard'", probe)

	// A kind that is none of the children's, with a ConsoleAgent's labels:
	// the guard matches every resource, so its match refuses it.
	cm := child("Secret", "acme", consoleAgentKind)
	cm["kind"] = "ConfigMap"
	delete(cm, "type")
	meta(cm)["name"] = consoleAgentName
	refused("a ConfigMap with a ConsoleAgent's labels", "'kro-console-agent-guard'", cm)

	for _, kind := range []string{"ServiceAccount", "Role", "RoleBinding", "Secret", "Deployment"} {
		if code, msg := write(child(kind, "acme", consoleAgentKind), asKRO, false); code != 201 {
			t.Errorf("KRO may not create the agent's %s: %d %s", kind, code, msg)
		}
	}

	// In a namespace other than the instance's.
	refused("a child in another namespace", "'kro-console-agent-guard'", child("ServiceAccount", "other", consoleAgentKind))

	// A Role that grants more than the definition's.
	role := child("Role", "other", consoleAgentKind)
	setLabel(role, "kro.run/instance-namespace", "other")
	role["rules"] = append(role["rules"].([]any), map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "verbs": []any{"list"}})
	refused("a Role with more rules", "'kro-console-agent-guard'", role)

	// A RoleBinding of another role.
	binding := child("RoleBinding", "other", consoleAgentKind)
	setLabel(binding, "kro.run/instance-namespace", "other")
	binding["roleRef"] = map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"}
	refused("a RoleBinding of admin", "'kro-console-agent-guard'", binding)

	// An object of a child's name another writer made, such as kubectl
	// apply -n of the release: KRO may not adopt it.
	plain := child("ServiceAccount", "other", consoleAgentKind)
	delete(meta(plain), "labels")
	s.create(plain)
	adopt := child("ServiceAccount", "other", consoleAgentKind)
	setLabel(adopt, "kro.run/instance-namespace", "other")
	meta(adopt)["resourceVersion"] = fmt.Sprint(meta(s.get(plain))["resourceVersion"])
	waitFor(t, "an adoption to be refused", func() bool {
		code, msg := s.call("PUT", objectPath(adopt, true), adopt, &asKRO, true)
		return code == 403 && strings.Contains(msg, "may not adopt")
	})

	// Another instance's Deployment.
	// Both kinds guards refuse it; the API server names one.
	refused("another instance's Deployment", "-kinds-guard'", child("Deployment", "acme", "Probe"))

	// The agent writes its key's data with update, as its own
	// ServiceAccount: no guard matches it.
	key := s.get(child("Secret", "acme", consoleAgentKind))
	key["data"] = map[string]any{"key": "UEVN"}
	asAgent := identity{user: "system:serviceaccount:acme:" + consoleAgentName, groups: []string{"system:serviceaccounts"}}
	if code, msg := s.call("PUT", objectPath(key, true), key, &asAgent, false); code != 200 {
		t.Errorf("the agent may not write its key: %d %s", code, msg)
	}
}
