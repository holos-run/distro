package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
)

// providesExample is the map of the tree with a kind added to it that provides
// something under a condition. The test adds it to a copy of the module, never
// to the tree.
const providesExample = `package holos

widgets: #Resources & (#ProvidesPolicies & {
	kinds: {
		Provides.kinds
		"widgets.example.com": {
			component: "widgets"
			version:   "v1alpha1"
			labels: {
				widget: {}
				"widget-http": when: "object.?spec.?transport.orValue('') == 'http' || object.spec.transport == 'sse'"
			}
		}
	}
}).out
`

const providesDomain = "provides.holos.run/"

// providesLabels are the labels of the domain on o, by the name after the slash.
func providesLabels(o map[string]any) map[string]string {
	out := map[string]string{}
	labels, _ := meta(o)["labels"].(map[string]any)
	for k, v := range labels {
		if name, ok := strings.CutPrefix(k, providesDomain); ok {
			out[name] = fmt.Sprint(v)
		}
	}
	return out
}

// TestProvidesLabels loads the policies of #ProvidesPolicies
// (holos/components/provides.cue) into a real API server and writes objects of
// CloudNativePG's Cluster, of a kind with a condition, and of a kind that is not
// in the map, as a project, as KRO and as a controller makes them.
func TestProvidesLabels(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path) and put cue on PATH", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver, or no cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	policies, err := capabilityRule(t, providesExample, "marina")
	if err != nil {
		t.Fatal(err)
	}
	s := startAPIServer(t, assets)

	widgets := kindCRD("Widget", "widgets")
	spec := widgets["spec"].(map[string]any)
	spec["scope"] = "Namespaced"
	v2 := copyObject(spec["versions"].([]any)[0].(map[string]any))
	v2["name"], v2["storage"] = "v2", false
	spec["versions"] = append(spec["versions"].([]any), v2)
	s.create(widgets)
	s.create(findKind(t, committed(t, "cloudnative-pg"), "CustomResourceDefinition", "clusters.postgresql.cnpg.io"))
	for _, p := range []string{"example.com/v1alpha1/widgets", "example.com/v2/widgets", "postgresql.cnpg.io/v1/clusters"} {
		waitFor(t, p+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+p, nil, nil, false)
			return code == 200
		})
	}
	for ns, project := range map[string]string{"acme": "acme", "acme-data": "acme", "platform": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}

	// of is an object of the kind with the spec and the labels.
	of := func(apiVersion, kind, ns, name, spec string, labels ...string) map[string]any {
		t.Helper()
		o := map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}}
		var sp map[string]any
		if err := json.Unmarshal([]byte(spec), &sp); err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if kind == "ConfigMap" {
			o["data"] = sp
		} else {
			o["spec"] = sp
		}
		for _, l := range labels {
			k, v, _ := strings.Cut(l, "=")
			setLabel(o, k, v)
		}
		return o
	}
	const small = `{"instances":1,"storage":{"size":"1Gi"}}`
	cluster := func(ns, name string, labels ...string) map[string]any {
		return of("postgresql.cnpg.io/v1", "Cluster", ns, name, small, labels...)
	}
	widget := func(name, spec string, labels ...string) map[string]any {
		return of("example.com/v1alpha1", "Widget", "acme", name, spec, labels...)
	}
	note := func(name string, labels ...string) map[string]any {
		return of("v1", "ConfigMap", "acme", name, `{"a":"1"}`, labels...)
	}
	write := func(method string, o map[string]any) (map[string]any, string) {
		t.Helper()
		code, body := s.call(method, objectPath(o, method == "PUT"), o, nil, false)
		// 422 is the refusal of a rule whose expression fails.
		if code == 403 || code == 422 && strings.Contains(body, "ValidatingAdmissionPolicy") {
			return nil, body
		}
		if code != 200 && code != 201 {
			t.Fatalf("%s %s: %d %s", method, objectPath(o, true), code, body)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out, ""
	}
	want := func(t *testing.T, what string, o map[string]any, names ...string) {
		t.Helper()
		w := map[string]string{}
		for _, n := range names {
			w[n] = "true"
		}
		if got := providesLabels(o); !maps.Equal(got, w) {
			t.Errorf("%s: the labels are %v; want %v", what, got, w)
		}
	}
	created := func(t *testing.T, what string, o map[string]any, names ...string) map[string]any {
		t.Helper()
		out, refusal := write("POST", o)
		if refusal != "" {
			t.Fatalf("%s: refused with %q", what, refusal)
		}
		want(t, what, out, names...)
		return out
	}
	changed := func(t *testing.T, what string, o map[string]any, f func(map[string]any), names ...string) map[string]any {
		t.Helper()
		got := s.get(o)
		f(got)
		out, refusal := write("PUT", got)
		if refusal != "" {
			t.Fatalf("%s: refused with %q", what, refusal)
		}
		want(t, what, out, names...)
		return out
	}
	refused := func(t *testing.T, what, method string, o map[string]any, words string) {
		t.Helper()
		if _, refusal := write(method, o); refusal == "" || !strings.Contains(refusal, words) {
			t.Errorf("%s: the refusal is %q; want %q", what, refusal, words)
		}
	}
	nothing := func(map[string]any) {}

	// What is there from before the policies.
	before := cluster("acme", "before")
	s.create(before)
	old := note("old", providesDomain+"postgres=true")
	s.create(old)

	for _, o := range policies {
		s.create(o)
	}
	waitFor(t, "the labels", func() bool {
		code, body := s.call("POST", objectPath(cluster("acme", "try"), false), cluster("acme", "try"), nil, true)
		return code == 201 && strings.Contains(body, providesDomain)
	})
	waitFor(t, "a widget's labels", func() bool {
		code, body := s.call("POST", objectPath(widget("try", `{"transport":"stdio"}`), false), widget("try", `{"transport":"stdio"}`), nil, true)
		return code == 201 && strings.Contains(body, providesDomain)
	})
	waitFor(t, "the refusal on another kind", func() bool {
		o := note("try", providesDomain+"postgres=true")
		code, _ := s.call("POST", objectPath(o, false), o, nil, true)
		return code == 403
	})

	t.Run("a Postgres", func(t *testing.T) {
		o := created(t, "one with no labels", cluster("acme", "db"), "postgres")
		created(t, "one with a label of its own", cluster("acme", "db2", "app=shop"), "postgres")
		o = changed(t, "a write that changes nothing", o, nothing, "postgres")
		generation := meta(o)["generation"]
		o = changed(t, "the label taken off", o, func(o map[string]any) { delete(meta(o), "labels") }, "postgres")
		o = changed(t, "the label set to false", o, func(o map[string]any) { setLabel(o, providesDomain+"postgres", "false") }, "postgres")
		o = changed(t, "a label that is not true", o, func(o map[string]any) { setLabel(o, providesDomain+"vectors", "true") }, "postgres")
		if meta(o)["generation"] != generation {
			t.Errorf("the generation went from %v to %v", generation, meta(o)["generation"])
		}
		changed(t, "one from before the map", before, nothing, "postgres")
		code, body := s.call("GET", "/apis/postgresql.cnpg.io/v1/namespaces/acme/clusters?labelSelector="+providesDomain+"postgres", nil, nil, false)
		var found struct{ Items []any }
		if err := json.Unmarshal([]byte(body), &found); code != 200 || err != nil || len(found.Items) != 3 {
			t.Errorf("found by label: %d, %d objects; want 3", code, len(found.Items))
		}
	})
	t.Run("what the project did not make", func(t *testing.T) {
		owned := func(name string, controller bool) map[string]any {
			o := cluster("acme", name)
			meta(o)["ownerReferences"] = []any{map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "name": "old", "uid": meta(s.get(old))["uid"], "controller": controller}}
			return o
		}
		created(t, "by KRO", cluster("acme", "of-kro", "kro.run/owned=true"))
		created(t, "by KRO, with the label", cluster("acme", "of-kro2", "kro.run/owned=true", providesDomain+"postgres=true"))
		created(t, "by a controller", owned("of-controller", true))
		created(t, "with an owner that is no controller", owned("of-owner", false), "postgres")
		created(t, "in a namespace with the label of another project", cluster("acme-data", "db"))
		created(t, "in a namespace of the platform", cluster("platform", "db"))
	})
	t.Run("a condition", func(t *testing.T) {
		transport := func(v string) func(map[string]any) {
			return func(o map[string]any) { o["spec"] = map[string]any{"transport": v} }
		}
		o := created(t, "one that is not true", widget("a", `{"transport":"stdio"}`), "widget")
		o = changed(t, "one that becomes true", o, transport("http"), "widget", "widget-http")
		o = changed(t, "its second half", o, transport("sse"), "widget", "widget-http")
		changed(t, "one that ends", o, transport("stdio"), "widget")
		created(t, "one that is written by hand", widget("b", `{"transport":"stdio"}`, providesDomain+"widget-http=true"), "widget")
		o = widget("c", `{"transport":"http"}`)
		o["apiVersion"] = "example.com/v2"
		created(t, "through another version", o, "widget", "widget-http")
	})
	t.Run("a condition that fails", func(t *testing.T) {
		// The second half of the condition reads a field that is not there.
		o := widget("bare", `{}`)
		delete(o, "spec")
		meta(o)["finalizers"] = []any{"example.com/hold"}
		created(t, "a create", o)
		refused(t, "a label that is written then", "POST", widget("bare2", `{}`, providesDomain+"widget-http=true"), "")
		if code, msg := s.call("DELETE", objectPath(o, true), nil, nil, false); code != 200 {
			t.Fatalf("delete: %d %s", code, msg)
		}
		got := s.get(o)
		delete(meta(got), "finalizers")
		if _, refusal := write("PUT", got); refusal != "" {
			t.Errorf("the last finalizer: refused with %q", refusal)
		}
	})
	t.Run("another kind", func(t *testing.T) {
		created(t, "with no such label", note("plain", "app=shop"))
		refused(t, "with one", "POST", note("new", providesDomain+"postgres=true"), "this is not true of the ConfigMap new: "+providesDomain+"postgres. Take the label off.")
		pod := map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "pod", "namespace": "acme"},
			"spec": map[string]any{"automountServiceAccountToken": false, "containers": []any{map[string]any{"name": "a", "image": "a"}}}}
		s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "default", "namespace": "acme"}})
		s.create(pod)
		pod = s.get(pod)
		setLabel(pod, providesDomain+"postgres", "true")
		if code, msg := s.call("PUT", objectPath(pod, true)+"/status", pod, nil, false); code != 403 {
			t.Errorf("one that comes with a pod's status: %d %s; want it refused", code, msg)
		}
		plain := s.get(note("plain"))
		setLabel(plain, providesDomain+"cache", "true")
		refused(t, "one that is added", "PUT", plain, providesDomain+"cache")
		had := s.get(old)
		had["data"] = map[string]any{"a": "2"}
		if _, refusal := write("PUT", had); refusal != "" {
			t.Errorf("a change of one that had it: refused with %q", refusal)
		}
		had = s.get(old)
		setLabel(had, providesDomain+"postgres", "false")
		refused(t, "one that had it, with another value", "PUT", had, providesDomain+"postgres")
		had = s.get(old)
		delete(meta(had), "labels")
		if _, refusal := write("PUT", had); refusal != "" {
			t.Errorf("taking it off: refused with %q", refusal)
		}
	})
	t.Run("without the policy that labels", func(t *testing.T) {
		for _, o := range policies {
			if o["kind"] == "MutatingAdmissionPolicyBinding" {
				if code, msg := s.call("DELETE", objectPath(o, true), nil, nil, false); code != 200 {
					t.Fatalf("delete: %d %s", code, msg)
				}
			}
		}
		waitFor(t, "the labels to stop", func() bool {
			_, body := s.call("POST", objectPath(cluster("acme", "try"), false), cluster("acme", "try"), nil, true)
			return !strings.Contains(body, providesDomain)
		})
		created(t, "none", cluster("acme", "bare"))
		created(t, "a true one", cluster("acme", "true", providesDomain+"postgres=true"), "postgres")
		refused(t, "a false value", "POST", cluster("acme", "f", providesDomain+"postgres=false"), "not true of the Cluster f")
		refused(t, "another label", "POST", cluster("acme", "f", providesDomain+"cache=true"), providesDomain+"cache")
		refused(t, "on one of KRO's", "POST", cluster("acme", "f", "kro.run/owned=true", providesDomain+"postgres=true"), providesDomain+"postgres")
	})
}

// TestProvidesConnect reads how to connect to an object of each kind of the map
// (#ProvidesConnect), as the controller of the workloads does: with CEL that knows
// the object alone. The controller does not start with an expression that is wrong.
func TestProvidesConnect(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and cue is missing: put it on PATH", envtestVar)
		}
		t.Skipf("no cue: put it on PATH, or %s=1 to fail", envtestVar)
	}
	cmd := exec.Command("cue", "export", "-t", "clusterName=marina", "./components/provides-labels", "-e", "Provides.kinds")
	cmd.Dir = ".."
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	var kinds map[string]struct {
		Connect *struct {
			Kind, Ready, Host, Port, Secret, Suffix, TLS, Token string
			Values                                              map[string]struct{ Expr, Key, Secret string }
		}
	}
	if err := json.Unmarshal(out, &kinds); err != nil {
		t.Fatal(err)
	}
	env, err := cel.NewEnv(cel.Variable("object", cel.DynType), cel.OptionalTypes(), ext.Strings())
	if err != nil {
		t.Fatal(err)
	}
	compile := func(expr string) cel.Program {
		t.Helper()
		ast, iss := env.Compile(expr)
		if iss.Err() != nil {
			t.Fatalf("%s: %v", expr, iss.Err())
		}
		p, err := env.Program(ast)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	// The controller knows these by itself.
	taken := map[string]bool{"Workload": true, "Database": true, "Cache": true, "Bucket": true, "SearchIndex": true, "ModelAccess": true}
	for name, k := range kinds {
		c := k.Connect
		if c == nil {
			continue
		}
		if taken[c.Kind] {
			t.Errorf("%s: a workload names the kind %s alone, and there is another", name, c.Kind)
		}
		taken[c.Kind] = true
		exprs := []string{c.Ready, c.Host, c.Port, c.Secret, c.Token}
		for _, v := range c.Values {
			exprs = append(exprs, v.Expr, v.Secret)
		}
		for _, e := range exprs {
			if e != "" {
				compile(e)
			}
		}
	}

	c := kinds["clusters.postgresql.cnpg.io"].Connect
	if c == nil {
		t.Fatal("the map does not say how to connect to a Cluster")
	}
	read := func(spec map[string]any, status map[string]any) string {
		vars := map[string]any{"object": map[string]any{"metadata": map[string]any{"name": "db", "namespace": "acme"}, "spec": spec, "status": status}}
		var got []string
		for _, e := range []string{c.Ready, c.Host, c.Port, c.Secret, c.Values["database"].Expr, c.Values["ca.crt"].Secret} {
			v, _, err := compile(e).Eval(vars)
			if err != nil {
				t.Fatalf("%s: %v", e, err)
			}
			got = append(got, fmt.Sprint(v.Value()))
		}
		return strings.Join(got, " ")
	}
	condition := func(status string) map[string]any {
		return map[string]any{"conditions": []any{map[string]any{"type": "ContinuousArchiving", "status": "True"}, map[string]any{"type": "Ready", "status": status}}}
	}
	boot := func(how string, with map[string]any) map[string]any {
		return map[string]any{"bootstrap": map[string]any{how: with}}
	}
	own := map[string]any{"database": "shop", "owner": "shop", "secret": map[string]any{"name": "mine"}}
	for _, r := range []struct {
		what         string
		spec, status map[string]any
		want         string
	}{
		{"a plain one", map[string]any{}, condition("True"), "true db-rw.acme.svc.cluster.local 5432 db-app app db-ca"},
		{"one that starts", map[string]any{}, condition("False"), "false db-rw.acme.svc.cluster.local 5432 db-app app db-ca"},
		{"with a database of its own name", boot("initdb", map[string]any{"database": "shop", "owner": "shop"}), condition("True"), "true db-rw.acme.svc.cluster.local 5432 db-app shop db-ca"},
		{"with a Secret of the project's own", boot("initdb", own), condition("True"), "true db-rw.acme.svc.cluster.local 5432 mine shop db-ca"},
		{"from a backup", boot("recovery", own), condition("True"), "true db-rw.acme.svc.cluster.local 5432 mine shop db-ca"},
	} {
		if got := read(r.spec, r.status); got != r.want {
			t.Errorf("%s: %s; want %s", r.what, got, r.want)
		}
	}
	// The server of a TemporalNamespace has no TLS and takes the app's token.
	if k := kinds["temporalnamespaces.capabilities.holos.run"].Connect; k == nil || k.TLS != "none" || k.Suffix != ".svc.cluster.local" || k.Secret != "" {
		t.Errorf("how to connect to a TemporalNamespace: %+v", k)
	} else {
		status := map[string]any{"state": "Ready", "audience": "temporal-test", "connection": map[string]any{"host": "a.b.svc.cluster.local", "port": 7233}}
		for e, want := range map[string]string{k.Ready: "true", k.Host: "a.b.svc.cluster.local", k.Port: "7233", k.Token: "temporal-test"} {
			if v, _, err := compile(e).Eval(map[string]any{"object": map[string]any{"status": status}}); err != nil || fmt.Sprint(v.Value()) != want {
				t.Errorf("%s: %v, %v; want %s", e, v, err, want)
			}
		}
	}
	for key, want := range map[string]string{"username": "username", "password": "password", "ca.crt": "ca.crt"} {
		if v := c.Values[key]; v.Key != want || v.Expr != "" {
			t.Errorf("%s is %+v; want the key %s", key, v, want)
		}
	}
}

// TestProvidesDefinitions checks the committed render of each cluster that
// takes provides-labels: each kind that a policy labels has a definition there,
// which serves the version of the policy, and which has each label that the
// policy can give and no other. No other definition has one.
func TestProvidesDefinitions(t *testing.T) {
	components, err := filepath.Glob("../deploy/clusters/*/components/provides-labels")
	if err != nil || len(components) == 0 {
		t.Fatalf("no cluster renders provides-labels: %v", err)
	}
	for _, component := range components {
		dir := filepath.Dir(filepath.Dir(component))
		t.Run(filepath.Base(dir), func(t *testing.T) {
			crds := map[string]map[string]any{}
			files, _ := filepath.Glob(filepath.Join(dir, "components", "*", "customresourcedefinition-*.yaml"))
			for _, f := range files {
				o := readYAMLMap(t, f)
				crds[fmt.Sprint(meta(o)["name"])] = o
			}
			labelled := map[string]bool{}
			for _, p := range ofKind(decodeAll(t, component), "MutatingAdmissionPolicy") {
				name := strings.TrimPrefix(fmt.Sprint(meta(p)["name"]), "provides-labels-")
				labelled[name] = true
				crd := crds[name]
				if crd == nil && strings.HasSuffix(name, ".capabilities.holos.run") {
					// Its definition is in the site's private render (docs/sites.md).
					continue
				}
				if crd == nil && name == "cronjobs.batch" {
					// Kubernetes' own, which has no definition (TestScheduledJobsRules).
					continue
				}
				if crd == nil {
					t.Errorf("%s is in the map, and the cluster has no such kind", name)
					continue
				}
				rule := field(p, "spec", "matchConstraints", "resourceRules").([]any)[0]
				version := strs(field(rule, "apiVersions"))[0]
				if !slices.ContainsFunc(field(crd, "spec", "versions").([]any), func(v any) bool {
					return field(v, "name") == version && field(v, "served") == true
				}) {
					t.Errorf("%s does not serve %s, the version in the map", name, version)
				}
				want := guardVariable(t, p, "want")
				labels := providesLabels(crd)
				if len(labels) == 0 || strings.Count(want, providesDomain) != len(labels) {
					t.Errorf("the definition of %s has the labels %v, and its policy gives %s", name, labels, want)
				}
				for l := range labels {
					if !strings.Contains(want, "'"+providesDomain+l+"'") {
						t.Errorf("the definition of %s has the label %s, which its policy does not give", name, l)
					}
				}
			}
			if len(labelled) == 0 {
				t.Error("no kind is labelled")
			}
			for name, crd := range crds {
				if l := providesLabels(crd); len(l) > 0 && !labelled[name] {
					t.Errorf("the definition of %s has the labels %v and is not in the map", name, l)
				}
			}
		})
	}
}
