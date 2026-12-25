package rendertest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// TestWaypointRefusals checks that marina's waypoints log what a policy refused, once
// each, and that the address which a caller writes counts from the ingress Gateway
// alone. The filters are the settings of capabilities-access, which writes them into
// the Telemetry of each waypoint.
func TestWaypointRefusals(t *testing.T) {
	needsCue(t)
	out, err := projectAccess(t, "{}", "Capabilities.access.settings.waypoint.accessLogging")
	if err != nil {
		t.Fatal(err)
	}
	var logging []struct {
		Providers []struct{ Name string }
		Filter    struct{ Expression string }
	}
	if err := json.Unmarshal(out, &logging); err != nil {
		t.Fatal(err)
	}
	gateway := map[string]any{"io.istio.peer_principal": []byte("spiffe://cluster.local/ns/istio-ingress/sa/ingress-gateway")}
	for _, tc := range []struct {
		what, details string
		state         map[string]any
		want          string
	}{
		{"a refusal of the Gateway's call", "rbac_access_denied_matched_policy[none]", gateway, "request-log"},
		{"a refusal of a pod's call", "rbac_access_denied_matched_policy[none]", map[string]any{"io.istio.peer_principal": []byte("spiffe://cluster.local/ns/shop/sa/web")}, "request-log-direct"},
		{"a refusal of a call without an identity", "rbac_access_denied_matched_policy[none]", map[string]any{}, "request-log-direct"},
		{"an answer to the Gateway", "via_upstream", gateway, ""},
		{"an answer to a pod", "via_upstream", map[string]any{}, ""},
	} {
		var by []string
		for _, l := range logging {
			vars := map[string]any{"request": map[string]any{}, "response": map[string]any{"code_details": tc.details}, "filter_state": tc.state}
			if evalCEL(t, l.Filter.Expression, vars) == true {
				by = append(by, l.Providers[0].Name)
			}
		}
		if got := strings.Join(by, " and "); got != tc.want {
			t.Errorf("%s is logged by %q, want %q", tc.what, got, tc.want)
		}
	}
}

// TestProjectWaypointGuard checks, against a real API server, the policy
// capabilities-access-waypoints of marina's committed render: with rights on every
// Gateway, Telemetry, Service and Namespace, the program writes the waypoint of a
// project and what goes with it, and nothing else.
func TestProjectWaypointGuard(t *testing.T) {
	const guard = "capabilities-access-waypoints"
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd and kube-apiserver are missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	s.create(findKind(t, committed(t, "gateway-api"), "CustomResourceDefinition", "gateways.gateway.networking.k8s.io"))
	s.create(findKind(t, committed(t, "istio-base"), "CustomResourceDefinition", "telemetries.telemetry.istio.io"))
	waitFor(t, "the kinds to be served", func() bool {
		a, _ := s.call("GET", "/apis/gateway.networking.k8s.io/v1/gateways", nil, nil, false)
		b, _ := s.call("GET", "/apis/telemetry.istio.io/v1/telemetries", nil, nil, false)
		return a == 200 && b == 200
	})
	program := &identity{user: "system:serviceaccount:capabilities-access:capabilities-access", groups: []string{"system:masters"}}

	object := func(apiVersion, kind, ns, name string, spec map[string]any) map[string]any {
		o := map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"namespace": ns, "name": name}}
		if spec != nil {
			o["spec"] = spec
		}
		return o
	}
	for name, project := range map[string]string{"shop": "shop", "shop-data": "shop", "platform": ""} {
		ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(ns, "holos.run/project", project)
		}
		s.create(ns)
		svc := object("v1", "Service", name, "web", map[string]any{"ports": []any{map[string]any{"port": 80}}, "selector": map[string]any{"app": "web"}})
		setLabel(svc, "app", "web")
		s.create(svc)
	}
	for _, o := range committed(t, "ingress-gateway") {
		if meta(o)["name"] == guard {
			s.create(o)
		}
	}

	managed := func(o map[string]any) map[string]any {
		setLabel(o, "app.kubernetes.io/managed-by", "capabilities-access-waypoint")
		return o
	}
	gateway := func(ns, name string, change func(spec map[string]any)) map[string]any {
		spec := map[string]any{"gatewayClassName": "istio-waypoint", "listeners": []any{map[string]any{
			"name": "mesh", "port": 15008, "protocol": "HBONE", "allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "Same"}},
		}}}
		if change != nil {
			change(spec)
		}
		return managed(object("gateway.networking.k8s.io/v1", "Gateway", ns, name, spec))
	}
	log := func(name, target string) map[string]any {
		return managed(object("telemetry.istio.io/v1", "Telemetry", "shop", name, map[string]any{
			"targetRefs":    []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": target}},
			"accessLogging": []any{map[string]any{"providers": []any{map[string]any{"name": "request-log"}}}},
		}))
	}
	const (
		project = "makes a waypoint in a project alone"
		named   = "writes the Gateway waypoint and the Telemetry platform-waypoint"
		one     = "with the one listener of the mesh"
		logs    = "sets the log of a waypoint alone"
		labels  = "changes the labels of a Service that send it through a waypoint"
	)
	waitFor(t, "the guard", func() bool {
		o := gateway("platform", "waypoint", nil)
		_, body := s.call("POST", objectPath(o, false), o, program, true)
		return strings.Contains(body, project)
	})
	check := func(what string, code int, body, words string) {
		t.Helper()
		if ok := code == 200 || code == 201; ok != (words == "") || !ok && !strings.Contains(body, words) {
			t.Errorf("%s: %d %s; want %q", what, code, body, words)
		}
	}

	bare := gateway("shop", "waypoint", nil)
	delete(meta(bare), "labels")
	noted := gateway("shop", "waypoint", nil)
	meta(noted)["annotations"] = map[string]any{"networking.istio.io/service-type": "LoadBalancer"}
	for _, c := range []struct {
		what  string
		o     map[string]any
		words string
	}{
		{"a waypoint", gateway("shop", "waypoint", nil), ""},
		{"its log", log("platform-waypoint", "waypoint"), ""},
		{"a waypoint in a namespace of a project that has not its name", gateway("shop-data", "waypoint", nil), project},
		{"a Gateway with another name", gateway("shop", "public", nil), named},
		{"a waypoint without the label", bare, named},
		{"a waypoint with an annotation", noted, one},
		{"a Gateway of another class", gateway("shop", "waypoint", func(sp map[string]any) { sp["gatewayClassName"] = "istio" }), one},
		{"a waypoint with an address", gateway("shop", "waypoint", func(sp map[string]any) {
			sp["addresses"] = []any{map[string]any{"type": "IPAddress", "value": "192.0.2.1"}}
		}), one},
		{"a waypoint with an open port", gateway("shop", "waypoint", func(sp map[string]any) {
			sp["listeners"] = []any{map[string]any{"name": "web", "port": 80, "protocol": "HTTP"}}
		}), one},
		{"a waypoint for every namespace", gateway("shop", "waypoint", func(sp map[string]any) {
			sp["listeners"].([]any)[0].(map[string]any)["allowedRoutes"] = map[string]any{"namespaces": map[string]any{"from": "All"}}
		}), one},
		{"a log with another name", log("mine", "waypoint"), named},
		{"the log of another Gateway", log("platform-waypoint", "public"), logs},
		{"a Service", object("v1", "Service", "shop", "new", map[string]any{"ports": []any{map[string]any{"port": 80}}}), labels},
	} {
		code, body := s.call("POST", objectPath(c.o, false), c.o, program, true)
		check(c.what, code, body, c.words)
	}

	// A person's own Gateway is not the program's to delete.
	mine := object("gateway.networking.k8s.io/v1", "Gateway", "shop", "waypoint", gateway("shop", "waypoint", nil)["spec"].(map[string]any))
	s.create(mine)
	code, body := s.call("DELETE", objectPath(mine, true), nil, program, true)
	check("a deletion of a person's Gateway", code, body, named)

	service := object("v1", "Service", "shop", "web", nil)
	namespace := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "shop"}}
	note := func(k string) func(o map[string]any) {
		return func(o map[string]any) { meta(o)["annotations"] = map[string]any{k: "x"} }
	}
	label := func(k string) func(o map[string]any) { return func(o map[string]any) { setLabel(o, k, "x") } }
	for _, c := range []struct {
		what   string
		o      map[string]any
		change func(o map[string]any)
		words  string
	}{
		{"a Service through the waypoint", service, func(o map[string]any) {
			setLabel(o, "istio.io/use-waypoint", "waypoint")
			setLabel(o, "istio.io/ingress-use-waypoint", "true")
		}, ""},
		{"another label of a Service", service, label("app"), labels},
		{"an annotation of a Service", service, note("x"), labels},
		{"the selector of a Service", service, func(o map[string]any) {
			o["spec"].(map[string]any)["selector"] = map[string]any{"app": "other"}
		}, labels},
		{"a Service of the platform", object("v1", "Service", "platform", "web", nil), label("istio.io/use-waypoint"), project},
		{"the state on a project", namespace, note("holos.run/waypoint"), ""},
		{"what came of the approvals on a project", namespace, note("holos.run/access-state"), ""},
		{"an approval of its own on a project", namespace, note("holos.run/approved-access"), "and nothing else"},
		{"another annotation of a project", namespace, note("holos.run/state"), labels},
		{"a label of a project", namespace, label("istio.io/dataplane-mode"), labels},
	} {
		o := s.get(c.o)
		c.change(o)
		code, body := s.call("PUT", objectPath(c.o, true), o, program, true)
		check(c.what, code, body, c.words)
	}
}
