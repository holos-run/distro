package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// kindRulesExample is a component that hands over kinds that other projects
// wrote, with the rules of #KindRules. The rules of CloudNativePG's Cluster and
// of the Prometheus Operator's kinds are here to show that there is room for
// them: what a project may really write is for the capability that hands each
// over to say. The test adds it to a copy of the module, never to the tree.
const kindRulesExample = `package holos

widgets: #Resources & (#CapabilityAdmission & {
	capability: "widgets"
	contact:    "the widgets team"
	resources: [
		{group: "example.com", resource: "widgets"},
		{group: "postgresql.cnpg.io", resource: "clusters"},
		{group: "monitoring.coreos.com", resource: "servicemonitors"},
		{group: "monitoring.coreos.com", resource: "podmonitors"},
		{group: "monitoring.coreos.com", resource: "alertmanagerconfigs"},
	]
	rules: {
		"widgets.example.com": {
			version: "v1alpha1"
			allowed: ["spec.color", "spec.parts[].name", "spec.parts[].inner.deep[].x", "spec.free"]
			refused: ["spec.free.host"]
			required: ["spec.parts[].follow"]
			values: {
				"spec.parts[].follow": [false]
				"spec.hosts[]": ["a.example.com", "b.example.com"]
			}
			most: {"spec.size": "20Gi", "spec.replicas": 3, "spec.settings.depth": 5}
			keys: "spec.settings": ["color", "more."]
			scale: "spec.replicas"
			annotations: "example.com": ["example.com/ok"]
			labels: "example.com": []
			checks: [{expression: "dyn(object).spec.?color.orValue('') != 'blood'", message: "spec.color may not be 'blood', the \"red\" one"}]
			exempt: ["system:serviceaccount:kro:kro"]
		}
		"clusters.postgresql.cnpg.io": {
			version: "v1"
			allowed: [
				"spec.bootstrap.initdb.database", "spec.bootstrap.initdb.owner", "spec.instances",
				"spec.managed.roles[].name", "spec.managed.roles[].login", "spec.managed.roles[].passwordSecret",
				"spec.postgresql.parameters", "spec.resources", "spec.storage.size",
			]
			refused: ["spec.postgresql.parameters.archive_command"]
			required: ["spec.storage.size"]
			values: {
				"spec.imageName": ["registry.example.com/postgresql:18"]
				"spec.enableSuperuserAccess": [false]
				// What the definition fills in.
				"spec.enablePDB": [true]
				"spec.failoverDelay": [0]
				"spec.logLevel": ["info"]
				"spec.managed.roles[].connectionLimit": [-1]
				"spec.managed.roles[].ensure": ["present"]
				"spec.managed.roles[].inherit": [true]
				"spec.maxSyncReplicas": [0]
				"spec.minSyncReplicas": [0]
				"spec.postgresGID": [26]
				"spec.postgresUID": [26]
				"spec.primaryUpdateMethod": ["restart"]
				"spec.primaryUpdateStrategy": ["unsupervised"]
				"spec.replicationSlots.highAvailability.enabled": [true]
				"spec.replicationSlots.highAvailability.slotPrefix": ["_cnpg_"]
				"spec.replicationSlots.updateInterval": [30]
				"spec.smartShutdownTimeout": [180]
				"spec.startDelay": [3600]
				"spec.stopDelay": [1800]
				"spec.storage.resizeInUseVolumes": [true]
				"spec.switchoverDelay": [3600]
			}
			most: {"spec.storage.size": "20Gi", "spec.instances": 3}
			scale: "spec.instances"
			annotations: "cnpg.io": ["cnpg.io/hibernation"]
			labels: "cnpg.io": []
		}
		"servicemonitors.monitoring.coreos.com": {
			version: "v1"
			refused: ["spec.endpoints[].relabelings", "spec.endpoints[].proxyUrl"]
			required: ["spec.endpoints[].followRedirects"]
			values: "spec.endpoints[].followRedirects": [false]
		}
		"podmonitors.monitoring.coreos.com": {
			version: "v1"
			refused: ["spec.podMetricsEndpoints[].relabelings", "spec.podMetricsEndpoints[].proxyUrl"]
			required: ["spec.podMetricsEndpoints[].followRedirects"]
			values: "spec.podMetricsEndpoints[].followRedirects": [false]
		}
		"alertmanagerconfigs.monitoring.coreos.com": {
			version: "v1alpha1"
			allowed: ["spec.route", "spec.receivers[].name", "spec.receivers[].webhookConfigs[].url", "spec.receivers[].webhookConfigs[].sendResolved"]
			required: ["spec.receivers[].webhookConfigs[].url"]
			checks: [{
				expression: "dyn(object).spec.?receivers.orValue([]).all(r, r.?webhookConfigs.orValue([]).all(w, isURL(w.?url.orValue('')) && url(w.url).getScheme() == 'https' && url(w.url).getHost() in ['hooks.example.com']))"
				message:    "spec.receivers[].webhookConfigs[].url may only be an https address of: hooks.example.com"
			}]
		}
	}
}).out
`

// kindRulesObjects are the objects that kindRulesExample makes on marina.
func kindRulesObjects(t *testing.T) []map[string]any {
	t.Helper()
	objects, err := capabilityRule(t, kindRulesExample, "marina")
	if err != nil {
		t.Fatal(err)
	}
	return objects
}

// TestKindRules loads the policies that #KindRules makes
// (holos/components/kind-rules.cue) into a real API server and writes objects
// that they admit and refuse, as a project's person, as Argo CD and as an exempt
// controller: of a kind made for the test, for each rule, and of CloudNativePG's
// and the Prometheus Operator's own definitions, from marina's render.
func TestKindRules(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path) and put cue on PATH", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver, or no cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	objects := kindRulesObjects(t)
	s := startAPIServer(t, assets)

	str := map[string]any{"type": "string"}
	object := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	list := func(of map[string]any) map[string]any { return map[string]any{"type": "array", "items": of} }
	open := map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}
	widgets := kindCRD("Widget", "widgets")
	spec := widgets["spec"].(map[string]any)
	spec["scope"] = "Namespaced"
	v1 := spec["versions"].([]any)[0].(map[string]any)
	v1["schema"] = map[string]any{"openAPIV3Schema": object(map[string]any{
		"status": open,
		"extra":  str,
		"spec": object(map[string]any{
			"color": str, "secret": str, "hosts": list(str), "free": open, "settings": map[string]any{"type": "object", "additionalProperties": str},
			"size":     map[string]any{"x-kubernetes-int-or-string": true},
			"replicas": map[string]any{"type": "integer"},
			"parts": list(object(map[string]any{
				"name": str, "secret": str, "follow": map[string]any{"type": "boolean"},
				"inner": object(map[string]any{"deep": list(object(map[string]any{"x": str, "y": str}))}),
			})),
		}),
	})}
	v1["subresources"] = map[string]any{"status": map[string]any{}, "scale": map[string]any{"specReplicasPath": ".spec.replicas", "statusReplicasPath": ".status.replicas"}}
	v2 := copyObject(v1)
	v2["name"], v2["storage"] = "v2", false
	spec["versions"] = append(spec["versions"].([]any), v2)
	s.create(widgets)
	const deploy = "../deploy/clusters/marina/components/"
	for _, dir := range []string{"cloudnative-pg", "prometheus-operator-crds"} {
		for _, o := range decodeAll(t, deploy+dir) {
			if o["kind"] == "CustomResourceDefinition" {
				switch meta(o)["name"] {
				case "clusters.postgresql.cnpg.io", "servicemonitors.monitoring.coreos.com", "podmonitors.monitoring.coreos.com", "alertmanagerconfigs.monitoring.coreos.com":
					s.create(o)
				}
			}
		}
	}
	for _, p := range []string{"example.com/v1alpha1/widgets", "example.com/v2/widgets", "postgresql.cnpg.io/v1/clusters", "monitoring.coreos.com/v1/servicemonitors", "monitoring.coreos.com/v1/podmonitors", "monitoring.coreos.com/v1alpha1/alertmanagerconfigs"} {
		waitFor(t, p+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+p, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for ns, project := range map[string]string{"acme": "acme", "platform": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}

	ann := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	argoCD := identity{user: asArgoCD.user, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	kro := identity{user: asKRO.user, groups: []string{"system:serviceaccounts", "system:authenticated"}}

	decode := func(js string) map[string]any {
		t.Helper()
		var o map[string]any
		if err := json.Unmarshal([]byte(js), &o); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
		return o
	}
	// of is an object of the kind in the project acme, with the spec.
	of := func(apiVersion, kind, name, spec string) map[string]any {
		t.Helper()
		return map[string]any{"apiVersion": apiVersion, "kind": kind,
			"metadata": map[string]any{"name": name, "namespace": "acme"}, "spec": decode(spec)}
	}
	widget := func(name, spec string) map[string]any { return of("example.com/v1alpha1", "Widget", name, spec) }
	// send returns the refusal, empty when the write is admitted.
	send := func(method, path string, o map[string]any, id identity, dryRun bool) string {
		t.Helper()
		code, msg := s.call(method, path, o, &id, dryRun)
		if code >= 200 && code < 300 {
			return ""
		}
		if code != 403 {
			t.Fatalf("%s %s: %d %s", method, path, code, msg)
		}
		return msg
	}
	create := func(o map[string]any, id identity) string { return send("POST", objectPath(o, false), o, id, true) }
	check := func(t *testing.T, what, got, want string) {
		t.Helper()
		switch {
		case want == "" && got != "":
			t.Errorf("%s: refused with %q; want admitted", what, got)
		case want != "" && got == "":
			t.Errorf("%s: admitted; want refused with %q", what, want)
		case !strings.Contains(got, want):
			t.Errorf("%s: refused with %q; want %q", what, got, want)
		}
	}

	// What is there from before the rules, which they would refuse.
	const bad = `{"color":"red","secret":"s","replicas":2}`
	before := widget("before", bad)
	setAnnotation(before, "example.com/patch", "old")
	s.create(before)
	held := widget("held", bad)
	meta(held)["finalizers"] = []any{"example.com/a", "example.com/b"}
	s.create(held)
	s.create(widget("good", `{"color":"red","replicas":2}`))

	policies := 0
	for _, o := range objects {
		// The kinds' own policies alone, whose names have the group in them, so
		// this test needs no Capability.
		if !strings.Contains(fmt.Sprint(meta(o)["name"]), ".") {
			continue
		}
		if o["kind"] == "ValidatingAdmissionPolicy" {
			policies++
		}
		s.create(o)
	}
	if policies != 5 {
		t.Fatalf("the example makes %d policies for its kinds; want 5", policies)
	}
	const start = "The project acme cannot use the capability widgets on the cluster marina in this way: "
	for _, o := range []map[string]any{
		widget("new", `{"secret":"s"}`),
		of("postgresql.cnpg.io/v1", "Cluster", "new", `{"instances":9,"storage":{"size":"1Gi"}}`),
		of("monitoring.coreos.com/v1", "ServiceMonitor", "new", `{"selector":{},"endpoints":[{}]}`),
		of("monitoring.coreos.com/v1", "PodMonitor", "new", `{"selector":{},"podMetricsEndpoints":[{}]}`),
		of("monitoring.coreos.com/v1alpha1", "AlertmanagerConfig", "new", `{"receivers":[{"name":"a","emailConfigs":[{"to":"a@example.com"}]}]}`),
	} {
		waitFor(t, "the rules of "+fmt.Sprint(o["kind"]), func() bool { return create(o, ann) != "" })
	}

	const own = "example.com/v1alpha1 Widget"
	cluster := func(more string) string { return `{"instances":1,"storage":{"size":"1Gi"}` + more + `}` }
	many := func(n int, element string) string {
		return `[` + strings.TrimSuffix(strings.Repeat(element+",", n), ",") + `]`
	}
	for _, c := range []struct{ name, kind, spec, want string }{
		{"every field that is allowed", own, `{"color":"red","size":"20Gi","replicas":3,"hosts":["a.example.com"],"free":{"any":{"thing":1}},"parts":[{"name":"a","follow":false,"inner":{"deep":[{"x":"1"}]}}]}`, ""},
		{"no spec field", own, `{}`, ""},
		{"a field that is not listed", own, `{"color":"red","secret":"s"}`, start + "a project may not set spec.secret. Ask the widgets team."},
		{"one in a list", own, `{"parts":[{"follow":false},{"follow":false,"secret":"s"}]}`, "a project may not set spec.parts[].secret."},
		{"one in a list in a list", own, `{"parts":[{"follow":false,"inner":{"deep":[{"x":"1"},{"y":"2"}]}}]}`, "a project may not set spec.parts[].inner.deep[].y."},
		{"a refused field in an allowed one", own, `{"free":{"host":null,"ok":1}}`, "a project may not set spec.free.host."},
		{"the keys of a map", own, `{"settings":{"color":"red","more.a":"1","depth":"5"}}`, ""},
		{"a key that is not listed", own, `{"settings":{"color":"red","colors":"1","more":"1"}}`, "a project may not set spec.settings."},
		{"a value of a key over the most", own, `{"settings":{"depth":"6"}}`, "spec.settings.depth may be at most 5."},
		{"a required field missing in one element", own, `{"parts":[{"follow":false},{"name":"a"}]}`, start + "spec.parts[].follow is required."},
		{"a value that is not listed", own, `{"parts":[{"follow":true}]}`, "spec.parts[].follow may only be false."},
		{"a value in a list of values", own, `{"hosts":["a.example.com","c.example.com"]}`, "spec.hosts[] may only be one of: a.example.com, b.example.com."},
		{"over the most", own, `{"size":"21Gi"}`, "spec.size may be at most 20Gi."},
		{"over the most in another unit", own, `{"size":"30000000000"}`, "spec.size may be at most 20Gi."},
		{"no quantity", own, `{"size":"big"}`, "spec.size may be at most 20Gi."},
		{"a number over the most", own, `{"replicas":4}`, "spec.replicas may be at most 3."},
		{"a check", own, `{"color":"blood"}`, `spec.color may not be 'blood', the "red" one.`},
		{"every problem at once", own, `{"secret":"s","replicas":4,"parts":[{"secret":"s"}]}`, "a project may not set spec.secret, spec.parts[].secret; spec.parts[].follow is required; spec.replicas may be at most 3. Ask the widgets team."},
		{"a fault in each of many elements", own, `{"parts":` + many(500, `{"follow":false,"secret":"s"}`) + `}`, "a project may not set spec.parts[].secret. Ask"},

		{"a Cluster", "postgresql.cnpg.io/v1 Cluster", cluster(`,"imageName":"registry.example.com/postgresql:18","enableSuperuserAccess":false,"postgresql":{"parameters":{"max_connections":"200"}},"managed":{"roles":[{"name":"app","login":true}]}`), ""},
		{"an image of its own", "postgresql.cnpg.io/v1 Cluster", cluster(`,"imageName":"evil"`), "spec.imageName may only be registry.example.com/postgresql:18."},
		{"a superuser", "postgresql.cnpg.io/v1 Cluster", cluster(`,"enableSuperuserAccess":true`), "spec.enableSuperuserAccess may only be false."},
		{"SQL as the superuser", "postgresql.cnpg.io/v1 Cluster", cluster(`,"bootstrap":{"initdb":{"postInitSQL":["select 1"]}}`), "a project may not set spec.bootstrap.initdb.postInitSQL."},
		{"a role with more rights", "postgresql.cnpg.io/v1 Cluster", cluster(`,"managed":{"roles":[{"name":"app","inRoles":["pg_execute_server_program"]}]}`), "spec.managed.roles[].inRoles"},
		{"a service outside", "postgresql.cnpg.io/v1 Cluster", cluster(`,"managed":{"services":{"additional":[]}}`), "a project may not set spec.managed.services."},
		{"a parameter", "postgresql.cnpg.io/v1 Cluster", cluster(`,"postgresql":{"parameters":{"archive_command":"sh"}}`), "a project may not set spec.postgresql.parameters.archive_command."},
		{"its pods", "postgresql.cnpg.io/v1 Cluster", cluster(`,"env":[],"serviceAccountTemplate":{"metadata":{}}`), "spec.serviceAccountTemplate"},

		{"a ServiceMonitor", "monitoring.coreos.com/v1 ServiceMonitor", `{"selector":{},"endpoints":[{"port":"web","followRedirects":false,"metricRelabelings":[]}]}`, ""},
		{"a hundred endpoints", "monitoring.coreos.com/v1 ServiceMonitor", `{"selector":{},"endpoints":` + many(100, `{"port":"web","followRedirects":false}`) + `}`, ""},
		{"relabelings in one", "monitoring.coreos.com/v1 ServiceMonitor", `{"selector":{},"endpoints":[{"followRedirects":false},{"followRedirects":false,"relabelings":[{"targetLabel":"a"}]}]}`, "a project may not set spec.endpoints[].relabelings."},
		{"a proxy", "monitoring.coreos.com/v1 ServiceMonitor", `{"selector":{},"endpoints":[{"followRedirects":false,"proxyUrl":"http://a"}]}`, "spec.endpoints[].proxyUrl"},
		{"redirects by default", "monitoring.coreos.com/v1 ServiceMonitor", `{"selector":{},"endpoints":[{"port":"web"}]}`, "spec.endpoints[].followRedirects is required"},
		{"redirects", "monitoring.coreos.com/v1 PodMonitor", `{"selector":{},"podMetricsEndpoints":[{"followRedirects":true}]}`, "spec.podMetricsEndpoints[].followRedirects may only be false"},
		{"a receiver", "monitoring.coreos.com/v1alpha1 AlertmanagerConfig", `{"route":{"receiver":"a"},"receivers":[{"name":"a","webhookConfigs":[{"url":"https://hooks.example.com/x"}]}]}`, ""},
		{"a receiver of another kind", "monitoring.coreos.com/v1alpha1 AlertmanagerConfig", `{"receivers":[{"name":"a","emailConfigs":[{"to":"a@example.com"}]}]}`, "a project may not set spec.receivers[].emailConfigs."},
		{"a receiver at another host", "monitoring.coreos.com/v1alpha1 AlertmanagerConfig", `{"receivers":[{"name":"a","webhookConfigs":[{"url":"https://hooks.example.com.evil.example/x"}]}]}`, "may only be an https address of: hooks.example.com."},
	} {
		t.Run(c.name, func(t *testing.T) {
			apiVersion, kind, _ := strings.Cut(c.kind, " ")
			o := of(apiVersion, kind, "new", c.spec)
			check(t, "a person creates", create(o, ann), c.want)
			check(t, "Argo CD creates", create(o, argoCD), c.want)
			if c.kind == own {
				check(t, "an exempt controller creates", create(o, kro), "")
				change := s.get(widget("good", `{}`))
				change["spec"] = o["spec"]
				check(t, "a person changes", send("PUT", objectPath(change, true), change, ann, true), c.want)
				o = copyObject(o)
				meta(o)["namespace"] = "platform"
				check(t, "in a namespace of the platform", create(o, ann), "")
			}
		})
	}

	put := func(o map[string]any, id identity, f func(map[string]any)) string {
		t.Helper()
		got := s.get(o)
		f(got)
		return send("PUT", objectPath(o, true), got, id, true)
	}
	t.Run("the top of the object", func(t *testing.T) {
		o := widget("new", `{}`)
		o["extra"] = "a"
		check(t, "a field beside the spec", create(o, ann), "a project may not set extra.")
	})
	t.Run("another version", func(t *testing.T) {
		o := widget("new", `{"color":"red"}`)
		o["apiVersion"] = "example.com/v2"
		check(t, "a create", create(o, ann), "it is written as example.com/v2, and a project writes it as example.com/v1alpha1.")
		o = widget("before", `{}`)
		o["apiVersion"] = "example.com/v2"
		check(t, "a label", put(o, ann, func(o map[string]any) { setLabel(o, "a", "b") }), "")
		check(t, "a change", put(o, ann, func(o map[string]any) { o["spec"].(map[string]any)["color"] = "blue" }), "it is written as")
	})
	t.Run("annotations and labels", func(t *testing.T) {
		o := widget("new", `{}`)
		setAnnotation(o, "example.com/ok", "1")
		setAnnotation(o, "other.example/x", "1")
		setAnnotation(o, "notexample.com/x", "1")
		setLabel(o, "app", "a")
		check(t, "those that a project may set", create(o, ann), "")
		setAnnotation(o, "example.com/patch", "1")
		setAnnotation(o, "alpha.example.com/x", "1")
		setLabel(o, "example.com/l", "1")
		got := create(o, ann)
		for _, w := range []string{"the annotation example.com/patch", "the annotation alpha.example.com/x", "the label example.com/l"} {
			check(t, "those of the kind's domain", got, w)
		}
		o = widget("new", `{}`)
		for i := range 60 {
			setAnnotation(o, fmt.Sprintf("example.com/a-long-name-of-an-annotation-%d", i), "1")
		}
		check(t, "very many", create(o, ann), " .... Ask the widgets team.")
		good := widget("good", `{}`)
		check(t, "one added alone", put(good, ann, func(o map[string]any) { setAnnotation(o, "example.com/patch", "1") }), start+"a project may not set the annotation example.com/patch. Ask")
		check(t, "one that is there stays", put(before, ann, func(o map[string]any) { setLabel(o, "a", "b") }), "")
		check(t, "one that is there changes", put(before, ann, func(o map[string]any) { setAnnotation(o, "example.com/patch", "new") }), "the annotation example.com/patch")
	})
	t.Run("what was there before", func(t *testing.T) {
		check(t, "a finalizer", put(before, ann, func(o map[string]any) { meta(o)["finalizers"] = []any{"example.com/hold"} }), "")
		check(t, "a change of the spec", put(before, ann, func(o map[string]any) { o["spec"].(map[string]any)["color"] = "blue" }), "spec.secret")
		check(t, "a change that makes it good", put(before, ann, func(o map[string]any) { delete(o["spec"].(map[string]any), "secret") }), "")
		status := s.get(before)
		status["status"] = map[string]any{"replicas": 1}
		check(t, "the status", send("PUT", objectPath(before, true)+"/status", status, ann, true), "")
	})
	t.Run("the scale", func(t *testing.T) {
		path := objectPath(widget("good", `{}`), true) + "/scale"
		_, body := s.call("GET", path, nil, nil, false)
		scale := decode(body)
		scale["spec"] = map[string]any{"replicas": 3}
		check(t, "to the most", send("PUT", path, scale, ann, true), "")
		scale["spec"] = map[string]any{"replicas": 4}
		check(t, "over it", send("PUT", path, scale, ann, true), start+"spec.replicas may be at most 3.")
		check(t, "over it, by an exempt controller", send("PUT", path, scale, kro, true), "")
	})
	t.Run("the end of a delete", func(t *testing.T) {
		if code, msg := s.call("DELETE", objectPath(held, true), nil, &ann, false); code != 200 {
			t.Fatalf("delete: %d %s", code, msg)
		}
		paint := func(finalizers ...any) func(map[string]any) {
			return func(o map[string]any) {
				o["spec"].(map[string]any)["color"] = "blue"
				meta(o)["finalizers"] = finalizers
			}
		}
		check(t, "a change with a finalizer left", put(held, ann, paint("example.com/a")), "spec.secret")
		got := s.get(held)
		paint()(got)
		check(t, "the last finalizer", send("PUT", objectPath(held, true), got, ann, false), "")
		if code, _ := s.call("GET", objectPath(held, true), nil, nil, false); code != 404 {
			t.Errorf("the object is still there: %d", code)
		}
	})
}

// kindFields is what the annotation capabilities.holos.run/fields of a kind's
// policy says: the fields that its rules name.
type kindFields struct {
	Group, Resource, Version string
	// Closed is whether every field but those of Listed is refused.
	Closed          bool
	Listed, Refused []string
	Values          map[string][]any
}

// wrongFields says what is wrong with the fields of k for the definition: one
// that it does not have, and, beside a list of the allowed fields, one that it
// fills in with a value that the rules then refuse, which would refuse every
// object. A field under one that takes any field is never missing.
func wrongFields(crd map[string]any, k kindFields) []string {
	spec := crd["spec"].(map[string]any)
	for _, v := range spec["versions"].([]any) {
		v := v.(map[string]any)
		if v["name"] != k.Version || v["served"] != true {
			continue
		}
		root := v["schema"].(map[string]any)["openAPIV3Schema"].(map[string]any)
		var wrong []string
		for _, f := range slices.Concat(k.Listed, k.Refused) {
			if err := findField(root, f); err != nil {
				wrong = append(wrong, f+": "+err.Error())
			}
		}
		if k.Closed {
			wrong = append(wrong, refusedDefaults(root, nil, "", k)...)
		}
		return wrong
	}
	return []string{"the version " + k.Version + " is not served"}
}

// refusedDefaults are the defaults in the schema at the path that k refuses.
// given is the default of the object at the path itself.
func refusedDefaults(at map[string]any, given any, path string, k kindFields) []string {
	var refused []string
	props, _ := at["properties"].(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(props)) {
		field, _ := props[name].(map[string]any)
		f := strings.TrimPrefix(path+"."+name, ".")
		value, filled := field["default"]
		if object, ok := given.(map[string]any); ok && object[name] != nil {
			value, filled = object[name], true
		}
		within := slices.ContainsFunc(k.Listed, func(l string) bool {
			return strings.HasPrefix(l, f+".") || strings.HasPrefix(l, f+"[].")
		})
		switch {
		case path == "" && slices.Contains([]string{"apiVersion", "kind", "metadata", "status"}, name):
		case slices.Contains(k.Listed, f):
			allowed, held := k.Values[f]
			if name == "name" && props["key"] != nil && asJSON(value) == `""` {
				// The key of a Secret, whose name upstream writes as empty when it
				// is not set. The rules refuse one without a name, as they should.
				filled = false
			}
			if filled && held && !slices.ContainsFunc(allowed, func(v any) bool { return sameJSON(v, value) }) {
				refused = append(refused, fmt.Sprintf("%s: the kind fills in %s, which values does not have", f, asJSON(value)))
			}
		case within:
			if items, ok := field["items"].(map[string]any); ok {
				field, f = items, f+"[]"
			}
			refused = append(refused, refusedDefaults(field, value, f, k)...)
		case filled:
			refused = append(refused, fmt.Sprintf("%s: the kind fills in %s, and the rules do not list the field: add it to values", f, asJSON(value)))
		}
	}
	return refused
}

func asJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func sameJSON(a, b any) bool { return asJSON(a) == asJSON(b) }

func findField(at map[string]any, path string) error {
	segments := strings.Split(path, ".")
	for i, s := range segments {
		name, isList := strings.CutSuffix(s, "[]")
		props, _ := at["properties"].(map[string]any)
		next, ok := props[name].(map[string]any)
		if !ok {
			if more, isMap := at["additionalProperties"].(map[string]any); isMap {
				next = more
			} else if at["x-kubernetes-preserve-unknown-fields"] == true {
				return nil
			} else {
				return fmt.Errorf("no field %s", name)
			}
		}
		if isList {
			items, ok := next["items"].(map[string]any)
			if !ok {
				return fmt.Errorf("%s is not a list", name)
			}
			next = items
		} else if _, ok := next["items"]; ok && i < len(segments)-1 {
			return fmt.Errorf("%s is a list, so its path needs %s[]", name, name)
		}
		at = next
	}
	return nil
}

// checkKindFields checks each policy that says which fields its rules name
// against the definition of its kind, and returns how many it checked.
func checkKindFields(policies, crds []map[string]any) (int, []string) {
	n := 0
	var problems []string
	for _, p := range policies {
		annotations, _ := meta(p)["annotations"].(map[string]any)
		text, _ := annotations["capabilities.holos.run/fields"].(string)
		if p["kind"] != "ValidatingAdmissionPolicy" || text == "" {
			continue
		}
		n++
		var k kindFields
		if err := json.Unmarshal([]byte(text), &k); err != nil {
			problems = append(problems, fmt.Sprintf("%v: %v", meta(p)["name"], err))
			continue
		}
		if k.Group == "batch" {
			// Kubernetes' own, which has no definition: TestScheduledJobsRules
			// checks its fields against the API server's schema.
			continue
		}
		i := slices.IndexFunc(crds, func(o map[string]any) bool {
			return o["kind"] == "CustomResourceDefinition" && meta(o)["name"] == k.Resource+"."+k.Group
		})
		if i < 0 {
			problems = append(problems, fmt.Sprintf("%v: the cluster has no definition of %s.%s", meta(p)["name"], k.Resource, k.Group))
			continue
		}
		for _, m := range wrongFields(crds[i], k) {
			problems = append(problems, fmt.Sprintf("%v: %s", meta(p)["name"], m))
		}
	}
	return n, problems
}

// TestKindRulesFields checks that each field that the rules of a kind name is in
// the kind's definition, on every cluster of the render, since a refused field
// with a typing error in its name refuses nothing, and an upgrade can move one.
func TestKindRulesFields(t *testing.T) {
	clusters, err := os.ReadDir("../deploy/clusters")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		objects := decodeAll(t, "../deploy/clusters/"+c.Name())
		if _, problems := checkKindFields(objects, objects); len(problems) > 0 {
			t.Errorf("%s:\n%s", c.Name(), strings.Join(problems, "\n"))
		}
	}

	// That the check finds each fault.
	crd := map[string]any{"kind": "CustomResourceDefinition", "metadata": map[string]any{"name": "widgets.example.com"},
		"spec": map[string]any{"versions": []any{map[string]any{"name": "v1", "served": true, "schema": map[string]any{"openAPIV3Schema": map[string]any{"properties": map[string]any{
			"spec": map[string]any{"properties": map[string]any{
				"parts": map[string]any{"items": map[string]any{"properties": map[string]any{"name": map[string]any{}}}},
				"free":  map[string]any{"x-kubernetes-preserve-unknown-fields": true},
				"map":   map[string]any{"additionalProperties": map[string]any{"type": "string"}},
			}},
		}}}}}}}
	for field, want := range map[string]string{
		"spec.parts[].name": "", "spec.parts": "", "spec.free.a.b": "", "spec.map.a": "",
		"spec.part":           "no field part",
		"spec.parts.name":     "parts is a list",
		"spec.map[]":          "map is not a list",
		"spec.parts[].nam":    "no field nam",
		"spec.parts[].name.x": "no field x",
	} {
		b, _ := json.Marshal(kindFields{Group: "example.com", Resource: "widgets", Version: "v1", Refused: []string{field}})
		p := map[string]any{"kind": "ValidatingAdmissionPolicy", "metadata": map[string]any{"name": "p"}}
		setAnnotation(p, "capabilities.holos.run/fields", string(b))
		n, problems := checkKindFields([]map[string]any{p}, []map[string]any{crd})
		if got := strings.Join(problems, "\n"); n != 1 || (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %d checked, %q; want %q", field, n, got, want)
		}
		if _, problems := checkKindFields([]map[string]any{p}, nil); len(problems) != 1 {
			t.Errorf("no definition: %v; want one problem", problems)
		}
	}
	filled := map[string]any{"served": true, "name": "v1", "schema": map[string]any{"openAPIV3Schema": map[string]any{"properties": map[string]any{
		"spec": map[string]any{"properties": map[string]any{
			"a":     map[string]any{"default": 26},
			"parts": map[string]any{"items": map[string]any{"properties": map[string]any{"b": map[string]any{"default": true}, "c": map[string]any{}}}},
			"other": map[string]any{"properties": map[string]any{"d": map[string]any{"default": true}}},
			"whole": map[string]any{"default": map[string]any{"e": 1}, "properties": map[string]any{"e": map[string]any{}, "f": map[string]any{}}},
		}},
	}}}}
	crd["spec"].(map[string]any)["versions"] = []any{filled}
	for _, c := range []struct {
		k    kindFields
		want []string
	}{
		{kindFields{Closed: true, Listed: []string{"spec.a", "spec.parts[].b", "spec.whole.e"}, Values: map[string][]any{"spec.a": {26}, "spec.whole.e": {1}}}, nil},
		{kindFields{Closed: true, Listed: []string{"spec"}}, nil},
		{kindFields{Closed: false, Listed: []string{"spec.parts[].c"}}, nil},
		{kindFields{Closed: true, Listed: []string{"spec.a", "spec.parts[].c", "spec.whole.f"}, Values: map[string][]any{"spec.a": {27}}}, []string{
			"spec.a: the kind fills in 26, which values does not have",
			"spec.parts[].b: the kind fills in true, and the rules do not list the field: add it to values",
			"spec.whole.e: the kind fills in 1, and the rules do not list the field: add it to values",
		}},
	} {
		c.k.Version = "v1"
		if got := wrongFields(crd, c.k); !slices.Equal(got, c.want) {
			t.Errorf("%+v: %q; want %q", c.k, got, c.want)
		}
	}
}

// TestKindRulesRender checks the rest of what a kind with rules adds: the
// project roles, the names, and that its fields are in upstream's definitions,
// and what #KindRules does not take.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestKindRulesRender(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to evaluate the CUE", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	objects := kindRulesObjects(t)
	names := map[string]bool{}
	for _, o := range objects {
		names[fmt.Sprintf("%v %v", o["kind"], meta(o)["name"])] = true
		if o["kind"] != "ClusterRole" {
			continue
		}
		labels, _ := meta(o)["labels"].(map[string]any)
		var resources []string
		for _, r := range o["rules"].([]any) {
			for _, n := range r.(map[string]any)["resources"].([]any) {
				resources = append(resources, n.(string))
			}
		}
		edits := meta(o)["name"] == "capability-widgets-edit"
		if got := labels["rbac.authorization.k8s.io/aggregate-to-view"] == "true"; got == edits {
			t.Errorf("%v goes to view: %v", meta(o)["name"], got)
		}
		if !slices.Contains(resources, "clusters") || slices.Contains(resources, "clusters/scale") != edits || slices.Contains(resources, "servicemonitors/scale") {
			t.Errorf("%v has the resources %v", meta(o)["name"], resources)
		}
	}
	for _, want := range []string{
		"ClusterRole capability-widgets-edit", "ClusterRole capability-widgets-view",
		"ValidatingAdmissionPolicy capability-widgets", "ValidatingAdmissionPolicy capability-widgets-clusters.postgresql.cnpg.io",
	} {
		if !names[want] {
			t.Errorf("no %s; have %v", want, slices.Sorted(maps.Keys(names)))
		}
	}
	marina := decodeAll(t, "../deploy/clusters/marina/components")
	policies := slices.DeleteFunc(objects, func(o map[string]any) bool { return strings.HasSuffix(fmt.Sprint(meta(o)["name"]), ".example.com") })
	if n, problems := checkKindFields(policies, marina); n != 4 || len(problems) > 0 {
		t.Errorf("%d policies checked, want 4: %v", n, problems)
	}

	const rules = `package holos

widgets: #Resources & (#CapabilityAdmission & {
	capability: "widgets"
	resources: [{group: "example.com", resource: "widgets"}]
	rules: "widgets.example.com": {version: "v1", allowed: ["spec.a"]}
}).out
`
	for _, c := range []struct{ name, new, want string }{
		{"as it is", `allowed: ["spec.a"]`, ""},
		{"a kind that is not one of the resources", `allowed: ["spec.a"]}, rules: "gadgets.example.com": {version: "v1"`, "none of its resources"},
		{"no field listed", `allowed: []`, ""},
		{"the metadata", `allowed: ["metadata.name"]`, "allowed"},
		{"the status", `refused: ["status"]`, "refused"},
		{"a quote in a field", `refused: ["spec.a'b"]`, "refused"},
		{"a value that is no list", `values: "spec.a": "b"`, "values"},
		{"a limit that is no quantity", `most: "spec.a": "a lot"`, "most"},
		{"a person exempt", `exempt: ["oidc:ann@example.com"]`, "exempt"},
		{"a rule that does not exist", `forbidden: ["spec.a"]`, "forbidden"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := capabilityRule(t, strings.Replace(rules, `allowed: ["spec.a"]`, c.new, 1), "marina")
			switch {
			case c.want == "" && err != nil:
				t.Error(err)
			case c.want != "" && err == nil:
				t.Error("evaluates; want a refusal")
			case c.want != "" && !strings.Contains(err.Error(), c.want):
				t.Errorf("refused with %v; want %q", err, c.want)
			}
		})
	}
}
