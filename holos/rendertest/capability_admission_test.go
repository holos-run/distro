package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// widgetsRule is a component of a capability a platform team built, widgets,
// with the two kinds the test makes, and the rule of #CapabilityAdmission. The
// test adds it to a copy of the module, never to the tree.
const widgetsRule = `package holos

widgets: #Resources & (#CapabilityAdmission & {
	capability: "widgets"
	resources: [
		{group: "example.com", resource: "widgets"},
		{group: "example.com", resource: "settings"},
	]
	exempt: ["system:serviceaccount:widgets:widgets-controller"]
	makers: ["system:serviceaccount:gadgets:gadgets-controller"]
}).out
`

// capabilityRule evaluates the CUE file rule, in a component of its own, for
// the cluster, and returns the objects of its field widgets, or cue's error.
func capabilityRule(t *testing.T, rule, cluster string) ([]map[string]any, error) {
	t.Helper()
	dir := module(t, map[string]string{filepath.Join("components", "widgets", "widgets.cue"): rule})
	cmd := exec.Command("cue", "export", "-t", "clusterName="+cluster, "./components/widgets", "-e", "widgets", "--out", "json")
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, stderr.String())
	}
	var kinds map[string]map[string]map[string]any
	if err := json.Unmarshal(out, &kinds); err != nil {
		t.Fatal(err)
	}
	var objects []map[string]any
	for _, byName := range kinds {
		for _, o := range byName {
			objects = append(objects, o)
		}
	}
	return objects, nil
}

// TestCapabilityAdmission loads the rule #CapabilityAdmission makes
// (holos/components/capability-admission.cue) into a real API server and
// checks who may make, change and delete an object of a capability's kinds,
// for each cell of the table of the Capability_Catalog planning project,
// section 4: the capability open, limited, off by default, withdrawn, being
// deleted and deleted.
//
// The Capability's CRD is a stand-in with the fields the rule reads and the
// defaults of the real one, which is holos-api's and private. The kinds are the
// test's own, so it evaluates the definition with cue, which CI's Admission
// policies job has beside the API server. TestMaintenanceWindows has the rule as
// a component renders it.
func TestCapabilityAdmission(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path) and put cue on PATH", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver, or no cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	rule, err := capabilityRule(t, widgetsRule, "marina")
	if err != nil {
		t.Fatal(err)
	}
	if len(rule) != 3 {
		t.Fatalf("the rule has %d objects, want a policy and two bindings", len(rule))
	}
	s := startAPIServer(t, assets)

	crd := func(group, kind, plural string, schema, subresources map[string]any) map[string]any {
		o := kindCRD(kind, plural)
		meta(o)["name"] = plural + "." + group
		spec := o["spec"].(map[string]any)
		spec["group"], spec["scope"] = group, "Namespaced"
		v := spec["versions"].([]any)[0].(map[string]any)
		schema["status"] = map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}
		v["schema"] = map[string]any{"openAPIV3Schema": map[string]any{"type": "object", "properties": schema}}
		v["subresources"] = subresources
		return o
	}
	str := map[string]any{"type": "string"}
	strs := map[string]any{"type": "array", "items": str}
	s.create(crd("api.holos.run", "Capability", "capabilities", map[string]any{
		"spec": map[string]any{"type": "object", "default": map[string]any{}, "properties": map[string]any{
			"access":           map[string]any{"type": "string", "default": "Open"},
			"projects":         strs,
			"enabledByDefault": map[string]any{"type": "boolean", "default": true},
			"enabledProjects":  strs,
			"contact":          str,
		}},
	}, map[string]any{"status": map[string]any{}}))
	widgets := crd("example.com", "Widget", "widgets", map[string]any{
		"spec": map[string]any{"type": "object", "properties": map[string]any{
			"replicas": map[string]any{"type": "integer"}, "color": str,
		}},
	}, map[string]any{"status": map[string]any{}, "scale": map[string]any{"specReplicasPath": ".spec.replicas", "statusReplicasPath": ".status.replicas"}})
	// A second version with a default the stored one does not have, so every
	// write through it changes the spec.
	versions := widgets["spec"].(map[string]any)["versions"].([]any)
	v2 := copyObject(versions[0].(map[string]any))
	v2["name"], v2["storage"] = "v2", false
	spec := v2["schema"].(map[string]any)["openAPIV3Schema"].(map[string]any)["properties"].(map[string]any)["spec"].(map[string]any)
	spec["properties"].(map[string]any)["size"] = map[string]any{"type": "string", "default": "big"}
	widgets["spec"].(map[string]any)["versions"] = append(versions, v2)
	s.create(widgets)
	// A kind with no spec, whose fields are at the top, and no status
	// subresource, so its status is written with the rest.
	s.create(crd("example.com", "Setting", "settings", map[string]any{
		"data": map[string]any{"type": "object", "additionalProperties": str},
	}, map[string]any{}))
	for _, p := range []string{"/apis/api.holos.run/v1alpha1/capabilities", "/apis/example.com/v1alpha1/widgets", "/apis/example.com/v2/widgets", "/apis/example.com/v1alpha1/settings"} {
		waitFor(t, p+" to be served", func() bool {
			code, _ := s.call("GET", p, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	// acme and other are projects. borrowed carries acme's label, as the
	// Secrets Manager's namespace for acme does, and platform none. The owners
	// of chosen enabled the capability, and those of acme two others whose
	// names have its own in them.
	chose := map[string]string{"chosen": "gadgets,widgets", "acme": "my-widgets,widgets-two"}
	for ns, project := range map[string]string{"holos-api": "", "acme": "acme", "other": "other", "chosen": "chosen", "borrowed": "acme", "platform": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		if v := chose[ns]; v != "" {
			meta(o)["annotations"] = map[string]any{"holos.run/enabled-capabilities": v}
		}
		s.create(o)
	}

	widget := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "example.com/v1alpha1", "kind": "Widget",
			"metadata": map[string]any{"name": name, "namespace": ns},
			"spec":     map[string]any{"replicas": 1, "color": "red"}}
	}
	setting := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "example.com/v1alpha1", "kind": "Setting",
			"metadata": map[string]any{"name": name, "namespace": ns},
			"data":     map[string]any{"color": "red"}}
	}
	// What each namespace has from before the rule.
	for _, ns := range []string{"acme", "other", "chosen", "borrowed", "platform"} {
		s.create(widget(ns, "made"))
		s.create(setting(ns, "made"))
	}
	for _, o := range rule {
		s.create(o)
	}

	ann := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	controller := identity{user: "system:serviceaccount:widgets:widgets-controller", groups: []string{"system:serviceaccounts", "system:authenticated"}}
	maker := identity{user: "system:serviceaccount:gadgets:gadgets-controller", groups: []string{"system:serviceaccounts", "system:authenticated"}}
	argoCD := identity{user: asArgoCD.user, groups: []string{"system:serviceaccounts", "system:authenticated"}}

	// write sends o, a dry run, and returns the refusal, empty when it is
	// admitted.
	write := func(method, path string, o map[string]any, id identity) string {
		t.Helper()
		var body any
		if o != nil {
			body = o
		}
		code, msg := s.call(method, path, body, &id, true)
		if code >= 200 && code < 300 {
			return ""
		}
		if code != 403 && code != 422 {
			t.Fatalf("%s %s: %d %s", method, path, code, msg)
		}
		return msg
	}
	create := func(o map[string]any, id identity) string { return write("POST", objectPath(o, false), o, id) }
	// change is the object made with one change.
	change := func(o map[string]any, id identity, f func(map[string]any)) string {
		t.Helper()
		got := s.get(o)
		f(got)
		return write("PUT", objectPath(o, true), got, id)
	}
	paint := func(o map[string]any) { o["spec"].(map[string]any)["color"] = "blue" }
	scale := func(ns string, id identity) string {
		t.Helper()
		path := objectPath(widget(ns, "made"), true) + "/scale"
		code, body := s.call("GET", path, nil, nil, false)
		if code != 200 {
			t.Fatalf("get the scale: %d %s", code, body)
		}
		var o map[string]any
		if err := json.Unmarshal([]byte(body), &o); err != nil {
			t.Fatal(err)
		}
		o["spec"] = map[string]any{"replicas": 3}
		return write("PUT", path, o, id)
	}

	capability := map[string]any{"apiVersion": "api.holos.run/v1alpha1", "kind": "Capability",
		"metadata": map[string]any{"name": "widgets", "namespace": "holos-api"}}
	// offer writes the Capability with the spec.
	offer := func(spec map[string]any) {
		t.Helper()
		o := copyObject(capability)
		o["spec"] = spec
		method, path := "POST", objectPath(o, false)
		if code, body := s.call("GET", objectPath(o, true), nil, nil, false); code == 200 {
			var have map[string]any
			if err := json.Unmarshal([]byte(body), &have); err != nil {
				t.Fatal(err)
			}
			o["metadata"] = have["metadata"]
			method, path = "PUT", objectPath(o, true)
		}
		if code, msg := s.call(method, path, o, nil, false); code >= 300 {
			t.Fatalf("offer %v: %d %s", spec, code, msg)
		}
	}

	many := []any{}
	for i := range 999 {
		many = append(many, fmt.Sprintf("a-project-with-a-long-name-that-is-not-the-one-that-asks-%04d", i))
	}
	const (
		ask     = "Ask the widgets team."
		limited = "it is limited to other projects. " + ask
		off     = "it is not enabled for the project. An owner of the project enables it in the Holos console, or ask the widgets team."
		gone    = "the cluster does not offer it. Ask your platform team."
		missing = "no params found" // The API server's own words.
	)
	for _, c := range []struct {
		name string
		// prepare brings the Capability to the state.
		prepare func()
		// refused says why each project may not create, by project, and
		// frozen whether it may not change what it has either.
		refused map[string]string
		frozen  bool
	}{
		{name: "open", prepare: func() { offer(map[string]any{"contact": "the widgets team"}) }},
		{name: "limited", frozen: true,
			prepare: func() {
				offer(map[string]any{"contact": "the widgets team", "access": "Limited", "projects": []any{"acme"}})
			},
			refused: map[string]string{"other": limited, "chosen": limited}},
		{name: "limited to a thousand projects", frozen: true,
			prepare: func() {
				offer(map[string]any{"contact": "the widgets team", "access": "Limited", "projects": append(many[:999:999], "other")})
			},
			refused: map[string]string{"acme": limited, "chosen": limited}},
		{name: "limited to none", frozen: true,
			// A message holds no line break, and this contact has one.
			prepare: func() { offer(map[string]any{"contact": "the\nwidgets team", "access": "Limited"}) },
			refused: map[string]string{"acme": limited, "other": limited, "chosen": limited}},
		// The project of enabledProjects and the one whose owners enabled it
		// have it.
		{name: "off by default", frozen: true,
			prepare: func() {
				offer(map[string]any{"contact": "the widgets team", "enabledByDefault": false, "enabledProjects": []any{"other"}})
			},
			refused: map[string]string{"acme": off}},
		// Enabling a project never makes the capability available to it.
		{name: "limited and off by default", frozen: true,
			prepare: func() {
				offer(map[string]any{"contact": "the widgets team", "access": "Limited", "projects": []any{"other"}, "enabledByDefault": false, "enabledProjects": []any{"acme"}})
			},
			refused: map[string]string{"acme": limited, "other": off, "chosen": limited}},
		{name: "withdrawn", frozen: true,
			prepare: func() { offer(map[string]any{"access": "Withdrawn"}) },
			refused: map[string]string{
				"acme":  "the platform team is taking it away. Ask your platform team.",
				"other": "the platform team is taking it away. Ask your platform team.", "chosen": "the platform team is taking it away. Ask your platform team."}},
		{name: "being deleted",
			prepare: func() {
				offer(map[string]any{"contact": "the widgets team"})
				o := s.get(capability)
				meta(o)["finalizers"] = []any{"example.com/hold"}
				if code, msg := s.call("PUT", objectPath(capability, true), o, nil, false); code != 200 {
					t.Fatalf("hold the capability: %d %s", code, msg)
				}
				if code, msg := s.call("DELETE", objectPath(capability, true), nil, nil, false); code >= 300 {
					t.Fatalf("delete the capability: %d %s", code, msg)
				}
			},
			refused: map[string]string{"acme": gone, "other": gone, "chosen": gone}},
		{name: "deleted",
			prepare: func() {
				o := s.get(capability)
				delete(meta(o), "finalizers")
				if code, msg := s.call("PUT", objectPath(capability, true), o, nil, false); code != 200 {
					t.Fatalf("let the capability go: %d %s", code, msg)
				}
			},
			refused: map[string]string{"acme": missing, "other": missing, "chosen": missing}},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.prepare()
			// The API server reads the Capability from a watch.
			waitFor(t, "the rule to see the capability", func() bool {
				for _, p := range []string{"acme", "other", "chosen"} {
					if msg := create(widget(p, "new"), ann); (msg == "") != (c.refused[p] == "") || !strings.Contains(msg, c.refused[p]) {
						return false
					}
				}
				// And that the rule is there, which open refuses no project.
				return create(widget("borrowed", "new"), ann) != ""
			})
			check := func(what, got, want string) {
				t.Helper()
				switch {
				case want == "" && got != "":
					t.Errorf("%s: refused with %q; want admitted", what, got)
				case want != "" && got == "":
					t.Errorf("%s: admitted; want refused", what)
				case !strings.Contains(got, want):
					t.Errorf("%s: refused with %q; want %q", what, got, want)
				}
			}
			for _, p := range []string{"acme", "other", "chosen"} {
				no := c.refused[p]
				if no != "" && no != missing {
					no = "The project " + p + " cannot use the capability widgets on the cluster marina: " + no
				}
				frozen := ""
				if c.frozen {
					frozen = no
				}
				for who, id := range map[string]identity{"a person": ann, "Argo CD": argoCD} {
					check(p+": "+who+" creates a widget", create(widget(p, "new"), id), no)
					check(p+": "+who+" creates a kind with no spec", create(setting(p, "new"), id), no)
					check(p+": "+who+" changes the spec", change(widget(p, "made"), id, paint), frozen)
					check(p+": "+who+" removes a field of the spec", change(widget(p, "made"), id, func(o map[string]any) { delete(o["spec"].(map[string]any), "color") }), frozen)
					check(p+": "+who+" removes the spec", change(widget(p, "made"), id, func(o map[string]any) { delete(o, "spec") }), frozen)
					check(p+": "+who+" changes a kind with no spec", change(setting(p, "made"), id, func(o map[string]any) { o["data"] = map[string]any{"color": "blue"} }), frozen)
					check(p+": "+who+" scales", scale(p, id), frozen)
					check(p+": "+who+" changes the metadata", change(widget(p, "made"), id, func(o map[string]any) {
						setLabel(o, "a", "b")
						meta(o)["finalizers"] = []any{"example.com/hold"}
					}), "")
					check(p+": "+who+" deletes", write("DELETE", objectPath(widget(p, "made"), true), nil, id), "")
				}
				// The exemption is for a change of what is there alone.
				check(p+": the controller creates", create(widget(p, "new"), controller), no)
				// A maker's is for a create too, but not without the Capability.
				made := ""
				if no == missing {
					made = no
				}
				check(p+": the maker creates", create(widget(p, "new"), maker), made)
				check(p+": the maker changes the spec", change(widget(p, "made"), maker, paint), "")
				check(p+": the controller changes the spec", change(widget(p, "made"), controller, paint), "")
				check(p+": the controller scales", scale(p, controller), "")
				status := s.get(widget(p, "made"))
				status["status"] = map[string]any{"replicas": 1}
				check(p+": the status of a kind with no status subresource is written", change(setting(p, "made"), ann, func(o map[string]any) {
					o["status"] = map[string]any{"phase": "Ready"}
				}), "")
				check(p+": the status is written", write("PUT", objectPath(widget(p, "made"), true)+"/status", status, ann), "")
			}

			// borrowed is no project, whatever acme may do, and platform is
			// not the rule's.
			notProject := "The namespace borrowed cannot use the capability widgets on the cluster marina: it is not a project."
			frozen := notProject
			switch c.name {
			case "being deleted":
				frozen = ""
			case "deleted":
				notProject, frozen = missing, ""
			}
			check("borrowed: a create", create(widget("borrowed", "new"), ann), notProject)
			check("borrowed: a change", change(widget("borrowed", "made"), ann, paint), frozen)
			check("platform: a create", create(widget("platform", "new"), ann), "")
			check("platform: a change", change(widget("platform", "made"), ann, paint), "")
		})
	}

	// The end of a delete, for real: an object with a finalizer, made while
	// the capability is open, goes when its project is frozen, and when the
	// Capability is gone.
	for _, c := range []struct {
		name string
		take func()
		want string
	}{
		{"frozen", func() { offer(map[string]any{"access": "Withdrawn"}) }, "taking it away"},
		{"deleted", func() {
			if code, msg := s.call("DELETE", objectPath(capability, true), nil, nil, false); code >= 300 {
				t.Fatalf("delete the capability: %d %s", code, msg)
			}
		}, missing},
	} {
		t.Run("a finalizer when "+c.name, func(t *testing.T) {
			offer(map[string]any{})
			waitFor(t, "the capability to open", func() bool { return create(widget("acme", "new"), ann) == "" })
			o := widget("acme", "doomed-"+c.name)
			meta(o)["finalizers"] = []any{"example.com/hold"}
			s.create(o)
			c.take()
			waitFor(t, "the rule to refuse a create", func() bool { return strings.Contains(create(widget("acme", "new"), ann), c.want) })
			if code, msg := s.call("DELETE", objectPath(o, true), nil, &ann, false); code != 200 {
				t.Fatalf("delete: %d %s", code, msg)
			}
			// Through the version whose default changes the spec, as a
			// person, whom nothing exempts.
			o["apiVersion"] = "example.com/v2"
			held := s.get(o)
			if c.name == "frozen" {
				paint(held)
				if msg := write("PUT", objectPath(o, true), held, ann); !strings.Contains(msg, c.want) {
					t.Errorf("a change of the spec while it is being deleted: %q, want %q", msg, c.want)
				}
				// The default alone does so too, which shows that it is there.
				held = s.get(o)
				setLabel(held, "a", "b")
				if msg := write("PUT", objectPath(o, true), held, ann); !strings.Contains(msg, c.want) {
					t.Errorf("a label through the version with a default: %q, want %q", msg, c.want)
				}
				held = s.get(o)
			}
			delete(meta(held), "finalizers")
			if code, msg := s.call("PUT", objectPath(o, true), held, &ann, false); code != 200 {
				t.Fatalf("remove the finalizer: %d %s", code, msg)
			}
			if code, _ := s.call("GET", objectPath(o, true), nil, nil, false); code != 404 {
				t.Errorf("the object is still there: %d", code)
			}
		})
	}
}

// TestCapabilityAdmissionRefuses checks what #CapabilityAdmission does not
// take: a cluster with no holos-api, where the rule would refuse every write,
// a kind of holos-api's own or of Kubernetes, no kinds, and an exemption for
// a person.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestCapabilityAdmissionRefuses(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to evaluate the CUE", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	for _, c := range []struct{ name, cluster, old, new, want string }{
		{"as it is", "marina", "", "", ""},
		{"no holos-api", "tidepool", "", "", "the cluster tidepool does not run it"},
		{"a kind of holos-api", "marina", `group: "example.com", resource: "settings"`, `group: "api.holos.run", resource: "staticsites"`, "group"},
		{"a kind of Kubernetes", "marina", `group: "example.com", resource: "settings"`, `group: "rbac.authorization.k8s.io", resource: "roles"`, "group"},
		{"the core group", "marina", `group: "example.com", resource: "settings"`, `group: "", resource: "secrets"`, "group"},
		{"a person exempt", "marina", "system:serviceaccount:widgets:widgets-controller", "oidc:ann@example.com", `"oidc:ann@example.com" (out of bound`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rule := widgetsRule
			if c.old != "" {
				rule = strings.Replace(rule, c.old, c.new, 1)
			}
			_, err := capabilityRule(t, rule, c.cluster)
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
