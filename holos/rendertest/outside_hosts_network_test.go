package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// networkPolicies are the policies of OutsideHosts.network with lists in the place
// of marina's, by kind and name.
func networkPolicies(t *testing.T, lists string) map[string]map[string]map[string]any {
	t.Helper()
	out, err := withOutsideHosts(t, lists, "OutsideHosts.network.policies")
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]map[string]map[string]any
	if err := json.Unmarshal(out, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// expressions are the terms of a policy's selector, as key, operator and values.
func expressions(spec any) []string {
	var out []string
	list, _ := field(spec, "endpointSelector", "matchExpressions").([]any)
	for _, e := range list {
		s := fmt.Sprint(field(e, "key"), " ", field(e, "operator"))
		if v := field(e, "values"); v != nil {
			s += " " + strings.Join(strs(v), ",")
		}
		out = append(out, s)
	}
	return out
}

// TestOutsideHostsNetwork checks which pods each policy of Cilium holds, and what
// it leaves open.
func TestOutsideHostsNetwork(t *testing.T) {
	needsCue(t)
	const (
		project = "k8s:io.cilium.k8s.namespace.labels.holos.run/project Exists"
		ns      = "k8s:io.kubernetes.pod.namespace"
	)
	ordinary := []string{"ate.dev/worker-pool DoesNotExist", "holos.run/network-policies-only DoesNotExist", "workspaces.holos.run/workspace DoesNotExist"}
	closes := func(t *testing.T, what string, spec any) {
		t.Helper()
		if field(spec, "enableDefaultDeny") != nil {
			t.Errorf("%s: it does not turn on the default of refusing", what)
		}
		egress, _ := field(spec, "egress").([]any)
		if len(egress) != 2 || !slices.Equal(strs(field(egress[1], "toEntities")), []string{"cluster"}) {
			t.Fatalf("%s: egress is %v; want the DNS and the cluster", what, egress)
		}
		var names []string
		for _, d := range field(field(egress[0], "toPorts").([]any)[0], "rules", "dns").([]any) {
			names = append(names, fmt.Sprint(field(d, "matchPattern")))
		}
		if !slices.Contains(names, "**.cluster.local") || slices.ContainsFunc(names, func(n string) bool { return n == "*" || n == "**" }) {
			t.Errorf("%s: the names that a pod may look up are %v", what, names)
		}
	}
	watches := func(t *testing.T, what string, spec any) {
		t.Helper()
		if field(spec, "enableDefaultDeny", "egress") != false || field(spec, "enableDefaultDeny", "ingress") != false {
			t.Errorf("%s: it closes something", what)
		}
	}

	t.Run("some are watched", func(t *testing.T) {
		p := networkPolicies(t, `{allow: ["holos.run"], watched: ["acme", "shop"], watchedGateway: true}`)["CiliumClusterwideNetworkPolicy"]
		specs := field(p["outside-hosts-hold"], "specs").([]any)
		held := []string{project, ns + " NotIn acme,shop"}
		if got, want := expressions(specs[0]), slices.Concat(held, ordinary); !slices.Equal(got, want) {
			t.Errorf("the pods that are held are %v; want %v", got, want)
		}
		closes(t, "the hold", specs[0])
		// Every other pod of a project is in one of the rest, which opens nothing.
		var others []string
		for _, s := range specs[1:] {
			e := expressions(s)
			if !slices.Equal(e[:2], held) || len(e) != 3 {
				t.Errorf("the selector is %v", e)
			}
			others = append(others, strings.Replace(e[2], "Exists", "DoesNotExist", 1))
			if got := field(s, "egress").([]any); field(s, "enableDefaultDeny") != nil || len(got) != 1 || len(got[0].(map[string]any)) != 0 {
				t.Errorf("%v: egress is %v; want one empty rule", e, got)
			}
		}
		if !slices.Equal(others, ordinary) {
			t.Errorf("the pods that are left to their own policies are %v; want %v", others, ordinary)
		}
		watch := field(p["outside-hosts-watch"], "spec")
		if got, want := expressions(watch), slices.Concat([]string{project, ns + " In acme,shop"}, ordinary); !slices.Equal(got, want) {
			t.Errorf("the pods that are watched are %v; want %v", got, want)
		}
		watches(t, "the watch", watch)
		watches(t, "the gateway", field(p["outside-hosts-gateway"], "spec"))
	})
	t.Run("all are held", func(t *testing.T) {
		p := networkPolicies(t, `{allow: ["holos.run"]}`)["CiliumClusterwideNetworkPolicy"]
		if got := slices.Sorted(maps.Keys(p)); !slices.Equal(got, []string{"outside-hosts-gateway", "outside-hosts-hold"}) {
			t.Errorf("the policies are %v", got)
		}
		spec := field(p["outside-hosts-hold"], "specs").([]any)[0]
		if got, want := expressions(spec), slices.Concat([]string{project}, ordinary); !slices.Equal(got, want) {
			t.Errorf("the pods that are held are %v; want %v", got, want)
		}
		closes(t, "the gateway", field(p["outside-hosts-gateway"], "spec"))
	})
}

// TestOutsideHostsNetworkRender checks that the policies are on marina alone, whose
// pins name the program that opens the hosts. Closed without it, a project would
// reach none.
func TestOutsideHostsNetworkRender(t *testing.T) {
	components, err := filepath.Glob("../deploy/clusters/*/components/outside-hosts")
	if err != nil || len(components) == 0 {
		t.Fatalf("no cluster renders outside-hosts: %v", err)
	}
	for _, component := range components {
		dir := filepath.Dir(filepath.Dir(component))
		holds := len(ofKind(decodeAll(t, component), "CiliumClusterwideNetworkPolicy")) > 0
		relay := slices.ContainsFunc(ofKind(decodeAll(t, filepath.Join(dir, "components", "cilium")), "Deployment"), func(o map[string]any) bool {
			return meta(o)["name"] == "hubble-relay"
		})
		if want := filepath.Base(dir) == "marina"; holds != want || relay != want {
			t.Errorf("%s: it holds the pods: %v, and it runs Hubble Relay: %v; want %v", dir, holds, relay, want)
		}
	}
}

// TestOutsideHostsProgram gives capabilities-hosts its rights on an API server and
// writes as it.
func TestOutsideHostsProgram(t *testing.T) {
	needsCue(t)
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd and kube-apiserver are missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	out, err := withOutsideHosts(t, outsideHostsLists, "Capabilities.hosts")
	if err != nil {
		t.Fatal(err)
	}
	var hosts struct {
		Enabled   bool                                 `json:"enabled"`
		User      string                               `json:"user"`
		Settings  map[string]any                       `json:"settings"`
		Resources map[string]map[string]map[string]any `json:"resources"`
	}
	if err := json.Unmarshal(out, &hosts); err != nil {
		t.Fatal(err)
	}
	if !hosts.Enabled {
		t.Fatal("marina does not run capabilities-hosts")
	}
	deny := strs(hosts.Settings["deny"])
	for _, h := range []string{"api.anthropic.com", "*bad.example.com"} {
		if !slices.Contains(deny, h) {
			t.Errorf("the program does not deny %s", h)
		}
	}
	if got := strs(field(hosts.Settings, "projects", "acme", "stillUses")); !slices.Equal(got, []string{"api.anthropic.com"}) {
		t.Errorf("acme still uses %v", got)
	}

	for _, kind := range []string{"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
		hosts.Resources[kind] = networkPolicies(t, outsideHostsLists)[kind]
		if len(hosts.Resources[kind]) != 1 {
			t.Fatalf("%d objects of the kind %s; want one", len(hosts.Resources[kind]), kind)
		}
	}

	s := startAPIServer(t, assets)
	policies := kindCRD("CiliumNetworkPolicy", "ciliumnetworkpolicies")
	meta(policies)["name"] = "ciliumnetworkpolicies.cilium.io"
	crd := policies["spec"].(map[string]any)
	crd["group"], crd["scope"] = "cilium.io", "Namespaced"
	v := crd["versions"].([]any)[0].(map[string]any)
	v["schema"] = map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}}
	version := fmt.Sprint(v["name"])
	s.create(policies)
	waitFor(t, "the kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/cilium.io/"+version+"/ciliumnetworkpolicies", nil, nil, false)
		return code == 200
	})
	for name, project := range map[string]string{"acme": "acme", "ate-system": "", "platform": "", "capabilities-hosts": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}
	api := map[string]string{"ValidatingAdmissionPolicy": "admissionregistration.k8s.io/v1", "ValidatingAdmissionPolicyBinding": "admissionregistration.k8s.io/v1"}
	for kind, byName := range hosts.Resources {
		for name, o := range byName {
			o["kind"], o["apiVersion"] = kind, "rbac.authorization.k8s.io/v1"
			if v := api[kind]; v != "" {
				o["apiVersion"] = v
			}
			if o["metadata"] == nil {
				o["metadata"] = map[string]any{}
			}
			meta(o)["name"] = name
			s.create(o)
		}
	}

	program := &identity{user: hosts.User, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	opens := `{"specs":[{"endpointSelector":{},"enableDefaultDeny":{"egress":false,"ingress":false},"egress":[{"toFQDNs":[{"matchName":"holos.run"}]}]}]}`
	policy := func(ns, name, specs string) map[string]any {
		var o map[string]any
		if err := json.Unmarshal([]byte(specs), &o); err != nil {
			t.Fatal(err)
		}
		o["apiVersion"], o["kind"], o["metadata"] = "cilium.io/"+version, "CiliumNetworkPolicy", map[string]any{"namespace": ns, "name": name}
		return o
	}
	list := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"namespace": ns, "name": name}}
	}
	waitFor(t, "the guard", func() bool {
		o := policy("platform", "outside-hosts", opens)
		code, _ := s.call("POST", objectPath(o, false), o, program, true)
		return code == 403 || code == 422
	})
	for _, c := range []struct {
		what  string
		o     map[string]any
		words string
	}{
		{"a policy in a project", policy("acme", "outside-hosts", opens), ""},
		{"a policy beside the gateway", policy("ate-system", "outside-hosts", opens), ""},
		{"a list in a project", list("acme", "outside-hosts"), ""},
		{"a list beside the gateway", list("ate-system", "outside-hosts"), ""},
		{"a policy elsewhere", policy("platform", "outside-hosts", opens), "writes the objects named outside-hosts alone"},
		{"a policy with another name", policy("acme", "other", opens), "writes the objects named outside-hosts alone"},
		{"a list with another name", list("acme", "other"), "writes the objects named outside-hosts alone"},
		{"a policy that closes", policy("acme", "outside-hosts", `{"specs":[{"endpointSelector":{},"egress":[{}]}]}`), "opens ways out alone"},
		{"a policy that denies", policy("acme", "outside-hosts", strings.Replace(opens, `"egress":[`, `"egressDeny":[{}],"egress":[`, 1)), "opens ways out alone"},
		{"a policy that lets a caller in", policy("acme", "outside-hosts", strings.Replace(opens, `"egress":[`, `"ingress":[{}],"egress":[`, 1)), "opens ways out alone"},
		{"a policy with one rule beside", policy("acme", "outside-hosts", `{"spec":{"endpointSelector":{}},`+opens[1:]), "opens ways out alone"},
	} {
		code, body := s.call("POST", objectPath(c.o, false), c.o, program, true)
		if ok := code == 201; ok != (c.words == "") || !ok && !strings.Contains(body, c.words) {
			t.Errorf("%s: %d %s; want %q", c.what, code, body, c.words)
		}
	}
	// The rule is for the program alone.
	other := list("platform", "other")
	if code, body := s.call("POST", objectPath(other, false), other, nil, true); code != 201 {
		t.Errorf("somebody else: %d %s", code, body)
	}
	made := policy("acme", "outside-hosts", opens)
	if code, body := s.call("POST", objectPath(made, false), made, program, false); code != 201 {
		t.Fatalf("%d %s", code, body)
	}
	if code, body := s.call("DELETE", objectPath(made, true), nil, program, false); code != 200 {
		t.Errorf("a deletion: %d %s", code, body)
	}
}
