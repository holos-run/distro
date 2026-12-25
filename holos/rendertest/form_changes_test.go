package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	formWritesAccount = "delegated-form-writes"
	siteWritesAccount = "delegated-site-writes"
)

// deletesPins returns marina's pins with the broker release version, and with
// the Holos API's word that it takes the record of a delete.
func deletesPins(t *testing.T, version string) map[string]string {
	t.Helper()
	b, err := os.ReadFile("../pins/marina.cue")
	if err != nil {
		t.Fatal(err)
	}
	broker, forms := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`), regexp.MustCompile(`(?m)^(\s+)forms:\s+true$`)
	if !broker.Match(b) || !forms.Match(b) {
		t.Fatal("marina has no pin of the broker, or its Holos API takes no form")
	}
	s := broker.ReplaceAllString(string(b), `${1}"`+version+`"`)
	return map[string]string{"pins/marina.cue": forms.ReplaceAllString(s, "${1}forms: true\n${1}deletes: true")}
}

// formFixture is a root file the test adds to a copy of the module: it offers
// a capability of the platform team's own on marina, with a form that makes its
// kind, and one of a contract kind and one of the Holos API's, which the
// impersonator of forms must not get.
const formFixture = `package holos

clusters: marina: providers: holosAPI: capabilities: widgets: {
	instructions: """
		---
		name: widgets
		description: Widgets.
		---
		Use it.
		"""
	resources: [{group: "example.com", resource: "widgets"}]
	lists: [{group: "example.com", resource: "widgets", columns: [{label: "Name", path: "metadata.name"}]}]
	forms: [for K in [{g: "example.com", r: "widgets"}, {g: "console.holos.run", r: "holosagents"}, {g: "api.holos.run", r: "organizations"}] {
		name:     K.r
		title:    "Make one"
		group:    K.g
		resource: K.r
		action:   "Create"
		fields: [{label: "Name", input: "Text", path: "metadata.name"}]
	}]
}
`

// TestFormWriteGrants checks what the two impersonators of the console's forms
// may do (the Capability_Catalog planning project,
// a-form-writes-to-the-cluster-as-the-person) in a real kube-apiserver, as
// TestDelegatedWritesGrants does of the delegated writes': each account presents
// its own token and the impersonation its Backend sends. The person's own right
// comes from the group in their record, and the admission policy holds the
// person to the owners and editors that the project has now, and the write to
// the one object that the record names.
//
// The objects are marina's render of holos-authenticator, with a capability of
// the platform team's own added to it, whose kind the broker writes itself.
// Marina offers databases too, whose forms are in the private definitions of
// holos-run/capabilities (Capabilities.forms).
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does, and cue and
// holos on PATH.
func TestFormWriteGrants(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	if os.Getenv(envtestVar) != "1" && os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", envtestVar)
	}
	requireTools(t)
	files := deletesPins(t, "0.31.0")
	files["form-changes-test.cue"] = formFixture
	dir, out := module(t, files), t.TempDir()
	if o, err := run(dir, "holos", "render", "component", "./components/holos-authenticator", "-t", "clusterName=marina", "--write-to", out); err != nil {
		t.Fatalf("render: %v:\n%s", err, o)
	}
	docs := decodeAll(t, out)

	s := startAPIServer(t, assets)
	for _, name := range []string{authnNamespace, "acme", "other"} {
		ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if name == "acme" {
			setLabel(ns, "holos.run/project", name)
		}
		s.create(ns)
	}
	project := func(editors string) map[string]any {
		return map[string]any{
			"apiVersion": "v1", "kind": "ConfigMap",
			"metadata": map[string]any{"name": "project", "namespace": "acme"},
			"data":     map[string]any{"owners": "ann@example.com", "editors": editors, "viewers": "vic@example.com"},
		}
	}
	s.create(project("Ed@example.com\neve@example.com"))
	for _, c := range []struct{ group, kind, plural string }{
		{"example.com", "Widget", "widgets"}, {"api.holos.run", "StaticSite", "staticsites"},
		{"console.holos.run", "HolosAgent", "holosagents"}, {"api.holos.run", "Organization", "organizations"},
		{"capabilities.holos.run", "Database", "databases"}, {"capabilities.holos.run", "Workload", "workloads"},
	} {
		crd := kindCRD(c.kind, c.plural)
		meta(crd)["name"] = c.plural + "." + c.group
		spec := crd["spec"].(map[string]any)
		spec["group"], spec["scope"] = c.group, "Namespaced"
		s.create(crd)
		waitFor(t, c.plural+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+c.group+"/v1alpha1/"+c.plural, nil, nil, false)
			return code == 200
		})
	}
	for _, name := range []string{formWritesAccount, siteWritesAccount} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": name, "namespace": authnNamespace}})
		s.create(findKind(t, docs, "ClusterRole", name))
		s.create(findKind(t, docs, "ClusterRoleBinding", name))
	}
	for _, name := range []string{"delegated-form-writes", "delegated-form-writers"} {
		s.create(findKind(t, docs, "ValidatingAdmissionPolicy", name))
		s.create(findKind(t, docs, "ValidatingAdmissionPolicyBinding", name))
	}

	// The project's owners and editors may write every kind there, and in
	// other too, so that no refusal of the person's own RBAC passes for one of
	// the grants' or the policy's.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": map[string]any{"name": "test-writes"},
		"rules": []any{map[string]any{"apiGroups": []any{"example.com", "api.holos.run", "console.holos.run", "capabilities.holos.run"}, "resources": []any{"*"}, "verbs": []any{"*"}}},
	})
	for _, ns := range []string{"acme", "other"} {
		s.create(map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding", "metadata": map[string]any{"name": "test-writes", "namespace": ns},
			"roleRef": map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "test-writes"},
			"subjects": []any{
				map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "oidc:/projects/acme/roles/owner"},
				map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "oidc:/projects/acme/roles/editor"},
			},
		})
	}

	// contracts stands in for the impersonator of the delegated writes, whose
	// rights are TestDelegatedWritesGrants'.
	s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "contracts", "namespace": authnNamespace}})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding", "metadata": map[string]any{"name": "test-contracts"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": "contracts", "namespace": authnNamespace}},
	})
	contracts := token(t, s, "contracts")
	forms, sites := token(t, s, formWritesAccount), token(t, s, siteWritesAccount)
	// as is the impersonation of a record: the person, their role in acme, and
	// the object it names.
	as := func(person, role, project, resource, name string) *impersonation {
		return &impersonation{user: "oidc:" + person + "@example.com", groups: []string{"oidc:/projects/acme/roles/" + role}, extras: map[string]string{
			"delegated.holos.run/project": project, "delegated.holos.run/kind": resource,
			"delegated.holos.run/name": name, "delegated.holos.run/request-id": "0f8e7d6c",
			"delegated.holos.run/purpose": "form-write",
		}}
	}
	// to is a record of another purpose, or of one that says none.
	to := func(purpose string, i *impersonation) *impersonation {
		delete(i.extras, "delegated.holos.run/purpose")
		if purpose != "" {
			i.extras["delegated.holos.run/purpose"] = purpose
		}
		return i
	}
	const del = "object-delete"
	path := func(group, ns, plural string) string {
		return "/apis/" + group + "/v1alpha1/namespaces/" + ns + "/" + plural
	}
	object := func(group, kind, ns, name string) map[string]any {
		return map[string]any{"apiVersion": group + "/v1alpha1", "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}, "spec": map[string]any{}}
	}
	// expect makes one request and checks its status code, and that a refusal
	// has the words say.
	expect := func(name string, want int, say, tok, method, path string, body any, imp *impersonation) {
		t.Helper()
		contentType := ""
		if method == "PATCH" {
			contentType = "application/merge-patch+json"
		}
		code, msg := impersonate(t, s, tok, method, path, body, imp, contentType)
		if code != want || !strings.Contains(msg, say) {
			t.Errorf("%s: %d %s; want %d %q", name, code, msg, want, say)
		}
	}
	widgets := path("example.com", "acme", "widgets")
	widget := func(name string) map[string]any { return object("example.com", "Widget", "acme", name) }
	size := func(n int) map[string]any { return map[string]any{"spec": map[string]any{"size": n}} }
	waitFor(t, "the policy to hold", func() bool {
		code, msg := impersonate(t, s, forms, "POST", widgets+"?dryRun=All", widget("probe"), as("vic", "editor", "acme", "widgets", "probe"), "")
		return code == 403 && strings.Contains(msg, "not an owner or an editor")
	})

	// A kind that the broker writes itself.
	expect("an editor makes a widget", 201, "", forms, "POST", widgets, widget("one"), as("ed", "editor", "acme", "widgets", "one"))
	expect("an owner reads it", 200, "", forms, "GET", widgets+"/one", nil, as("ann", "owner", "acme", "widgets", "one"))
	expect("an owner changes it", 200, "", forms, "PATCH", widgets+"/one", size(3), as("ann", "owner", "acme", "widgets", "one"))
	expect("a viewer changes it", 403, "not an owner or an editor of project acme", forms, "PATCH", widgets+"/one", size(4), as("vic", "editor", "acme", "widgets", "one"))
	expect("the record names another object", 403, "the record is for widgets acme/two", forms, "PATCH", widgets+"/one", size(4), as("ann", "owner", "acme", "widgets", "two"))
	expect("the record names another kind", 403, "the record is for gadgets", forms, "POST", widgets, widget("two"), as("ann", "owner", "acme", "gadgets", "two"))
	expect("the record names another project", 403, "the record is for widgets other/one", forms, "PATCH", widgets+"/one", size(4), as("ann", "owner", "other", "widgets", "one"))
	expect("a namespace with no project", 403, "the namespace other is not a project", forms, "POST", path("example.com", "other", "widgets"), object("example.com", "Widget", "other", "one"), as("ann", "owner", "other", "widgets", "one"))
	expect("an editor with an owner's record", 403, "with the role of the record", forms, "PATCH", widgets+"/one", size(4), as("ed", "owner", "acme", "widgets", "one"))
	// Who presents no record makes the same kind anywhere.
	if code, msg := s.call("POST", path("example.com", "other", "widgets"), object("example.com", "Widget", "other", "plain"), nil, false); code != 201 {
		t.Errorf("a create that no record asked for, in a namespace with no project: %d %s", code, msg)
	}
	// The record of a delete deletes the one object that it names, and does
	// nothing else. The record of a form deletes nothing.
	expect("a form deletes nothing", 403, "a record of the purpose form-write may not delete widgets", forms, "DELETE", widgets+"/one", nil, as("ann", "owner", "acme", "widgets", "one"))
	expect("a delete changes nothing", 403, "a record of the purpose object-delete may not update widgets", forms, "PATCH", widgets+"/one", size(4), to(del, as("ann", "owner", "acme", "widgets", "one")))
	expect("a delete makes nothing", 403, "a record of the purpose object-delete may not create widgets", forms, "POST", widgets, widget("two"), to(del, as("ann", "owner", "acme", "widgets", "two")))
	expect("the delete names another object", 403, "the record is for widgets acme/two", forms, "DELETE", widgets+"/one", nil, to(del, as("ann", "owner", "acme", "widgets", "two")))
	expect("the delete names another kind", 403, "the record is for gadgets", forms, "DELETE", widgets+"/one", nil, to(del, as("ann", "owner", "acme", "gadgets", "one")))
	expect("a viewer deletes it", 403, "not an owner or an editor of project acme", forms, "DELETE", widgets+"/one", nil, to(del, as("vic", "editor", "acme", "widgets", "one")))
	expect("the delete of every one", 403, "", forms, "DELETE", widgets, nil, to(del, as("ann", "owner", "acme", "widgets", "one")))
	s.create(widget("gone"))
	uid, _ := meta(s.get(widget("gone")))["uid"].(string)
	precondition := func(uid string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "DeleteOptions", "preconditions": map[string]any{"uid": uid}}
	}
	gone := to(del, as("ed", "editor", "acme", "widgets", "gone"))
	expect("an object made again since", 409, "", forms, "DELETE", widgets+"/gone", precondition("0f8e7d6c-0000-4000-8000-000000000000"), gone)
	expect("an editor deletes the one they saw", 200, "", forms, "DELETE", widgets+"/gone", precondition(uid), gone)
	expect("it is gone", 404, "", forms, "GET", widgets+"/gone", nil, as("ed", "editor", "acme", "widgets", "gone"))
	expect("a namespace with no project, by a delete", 403, "the namespace other is not a project", forms, "DELETE", path("example.com", "other", "widgets")+"/plain", nil, to(del, as("ann", "owner", "other", "widgets", "plain")))
	expect("a contract kind", 403, "", forms, "POST", path("console.holos.run", "acme", "holosagents"), object("console.holos.run", "HolosAgent", "acme", "a"), as("ann", "owner", "acme", "holosagents", "a"))
	expect("a kind of the Holos API", 403, "", forms, "POST", path("api.holos.run", "acme", "organizations"), object("api.holos.run", "Organization", "acme", "a"), as("ann", "owner", "acme", "organizations", "a"))
	// What a project asks for with an object of its own (Capabilities.forms).
	database := object("capabilities.holos.run", "Database", "acme", "orders")
	expect("an editor makes a database", 201, "", forms, "POST", path("capabilities.holos.run", "acme", "databases"), database, as("ed", "editor", "acme", "databases", "orders"))
	expect("a viewer makes a database", 403, "not an owner or an editor of project acme", forms, "POST", path("capabilities.holos.run", "acme", "databases"), database, as("vic", "editor", "acme", "databases", "orders"))
	expect("a kind with no form", 403, "", forms, "POST", path("capabilities.holos.run", "acme", "workloads"), object("capabilities.holos.run", "Workload", "acme", "web"), as("ann", "owner", "acme", "workloads", "web"))
	// Such a kind can be deleted, since the console lists it (Capabilities.deletes).
	s.create(object("capabilities.holos.run", "Workload", "acme", "web"))
	expect("an editor deletes a workload", 200, "", forms, "DELETE", path("capabilities.holos.run", "acme", "workloads")+"/web", nil, to(del, as("ed", "editor", "acme", "workloads", "web")))
	// A record of the delegated writes has no purpose here, and the policies of
	// the forms leave its delete to the binding policy of the project's root.
	s.create(widget("contract"))
	expect("a delete by another Backend's record", 200, "", contracts, "DELETE", widgets+"/contract", nil, to("", as("ann", "owner", "acme", "widgets", "contract")))
	expect("the account itself", 403, "", forms, "POST", widgets, widget("two"), nil)

	// A static site, which the Holos API writes.
	siteAt := path("api.holos.run", "acme", "staticsites")
	s.create(object("api.holos.run", "StaticSite", "acme", "docs"))
	site := func() map[string]any {
		return s.get(object("api.holos.run", "StaticSite", "acme", "docs"))
	}
	bySite := func(person, role, name string) *impersonation {
		i := as(person, role, "acme", "staticsites", name)
		i.extras["api.holos.run/client"] = "form-write"
		return i
	}
	expect("an editor shares a site", 200, "", sites, "PUT", siteAt+"/docs", site(), bySite("ed", "editor", "docs"))
	expect("a viewer shares a site", 403, "not an owner or an editor of project acme", sites, "PUT", siteAt+"/docs", site(), bySite("vic", "editor", "docs"))
	expect("the record names another site", 403, "the record is for staticsites acme/other", sites, "PUT", siteAt+"/docs", site(), bySite("ed", "editor", "other"))
	s.create(object("api.holos.run", "StaticSite", "acme", "old"))
	expect("a form deletes no site", 403, "a record of the purpose form-write may not delete staticsites", sites, "DELETE", siteAt+"/old", nil, bySite("ed", "editor", "old"))
	expect("the forms' account deletes no site", 403, "", forms, "DELETE", siteAt+"/old", nil, to(del, as("ed", "editor", "acme", "staticsites", "old")))
	expect("an editor deletes a site", 200, "", sites, "DELETE", siteAt+"/old", nil, to(del, bySite("ed", "editor", "old")))
	expect("the sites' account makes a site", 403, "", sites, "POST", siteAt, object("api.holos.run", "StaticSite", "acme", "new"), bySite("ed", "editor", "new"))
	expect("the sites' account patches a site", 403, "", sites, "PATCH", siteAt+"/docs", size(1), bySite("ed", "editor", "docs"))
	expect("the sites' account makes a widget", 403, "", sites, "POST", widgets, widget("two"), as("ed", "editor", "acme", "widgets", "two"))
	expect("the forms' account shares a site", 403, "", forms, "PUT", siteAt+"/docs", site(), as("ed", "editor", "acme", "staticsites", "docs"))

	// A removed editor is cut off, though their record still has the group.
	held := s.get(project(""))
	held["data"].(map[string]any)["editors"] = "eve@example.com"
	if code, msg := s.call("PUT", "/api/v1/namespaces/acme/configmaps/project", held, nil, false); code != 200 {
		t.Fatalf("remove the editor: %d %s", code, msg)
	}
	waitFor(t, "the removed editor to be cut off", func() bool {
		code, msg := impersonate(t, s, sites, "PUT", siteAt+"/docs", site(), bySite("ed", "editor", "docs"), "")
		return code == 403 && strings.Contains(msg, "oidc:ed@example.com is not an owner or an editor")
	})
	expect("the removed editor changes a widget", 403, "not an owner or an editor", forms, "PATCH", widgets+"/one", size(5), as("ed", "editor", "acme", "widgets", "one"))
	expect("the editor who stays", 200, "", forms, "PATCH", widgets+"/one", size(5), as("eve", "editor", "acme", "widgets", "one"))

	// While a namespace is deleted its ConfigMap goes first, and a controller
	// that names no record still updates what is left.
	if code, msg := s.call("DELETE", "/api/v1/namespaces/acme/configmaps/project", nil, nil, false); code != 200 {
		t.Fatalf("delete the ConfigMap: %d %s", code, msg)
	}
	if code, msg := s.call("PUT", siteAt+"/docs", site(), nil, false); code != 200 {
		t.Errorf("an update that no record asked for, with no ConfigMap: %d %s", code, msg)
	}
}

// deletableOnMarina are the kinds whose objects a person can delete in the
// console on marina, and whether an owner alone can: each kind with a list there,
// but the tool servers, which nobody in a project can write yet.
const deletableOnMarina = `
	api.holos.run/staticsites false
	api.kagent.dev/agents false
	capabilities.holos.run/buckets false
	capabilities.holos.run/caches false
	capabilities.holos.run/databases false
	capabilities.holos.run/modelaccesses false
	capabilities.holos.run/previewrepositories true
	capabilities.holos.run/previews false
	capabilities.holos.run/searchindexes false
	capabilities.holos.run/temporalnamespaces true
	capabilities.holos.run/workloads false
	example.holos.run/maintenancewindows false
	postgresql.cnpg.io/clusters true
	postgresql.cnpg.io/databaseroles true
	temporal.io/workerdeployments true
	toolhive.stacklok.dev/mcpservers false`

// TestDeletesRender: the broker's file, the rights of the two impersonators and
// the rules of the policies name the same kinds, and an earlier broker gets none
// of them.
func TestDeletesRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		t.Skip("no cue on PATH")
	}
	for version, enabled := range map[string]bool{"0.30.0": false, "0.31.0": true} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			dir := module(t, deletesPins(t, version))
			export := func(component string) map[string]map[string]map[string]any {
				out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", "holos.spec.tasks.resources.resources", "./components/"+component, "--out", "json")
				if err != nil {
					t.Fatalf("%v:\n%s", err, out)
				}
				var objects map[string]map[string]map[string]any
				if err := json.Unmarshal([]byte(out), &objects); err != nil {
					t.Fatal(err)
				}
				return objects
			}
			var want, granted, held []string
			broker, authn := export("holos-broker"), export("holos-authenticator")

			pod, err := json.Marshal(broker["StatefulSet"]["holos-broker"])
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{`"HOLOS_BROKER_DELETES_FILE","value":"/etc/holos-broker/deletes/kinds.json"`, `"HOLOS_BROKER_ARGOCD_NAMESPACE","value":"argocd"`, `"mountPath":"/etc/holos-broker/deletes"`, `"configMap":{"name":"holos-broker-deletes"}`} {
				if strings.Contains(string(pod), s) != enabled {
					t.Errorf("the pod has %s: %t, want %t", s, !enabled, enabled)
				}
			}
			for _, name := range []string{formWritesAccount, siteWritesAccount} {
				for _, r := range authn["ClusterRole"][name]["rules"].([]any) {
					rule := r.(map[string]any)
					if contains(rule["verbs"], "impersonate-on:user-info:delete") {
						granted = append(granted, kindsOf(rule)...)
					}
				}
			}
			for _, r := range field(authn["ValidatingAdmissionPolicy"]["delegated-form-writes"], "spec", "matchConstraints", "resourceRules").([]any) {
				if rule := r.(map[string]any); contains(rule["operations"], "DELETE") {
					held = append(held, kindsOf(rule)...)
				}
			}
			slices.Sort(granted)
			slices.Sort(held)

			data, _ := field(broker["ConfigMap"]["holos-broker-deletes"], "data", "kinds.json").(string)
			if !enabled {
				if data != "" || broker["ClusterRole"]["holos-broker-applications"] != nil || granted != nil || held != nil {
					t.Errorf("rendered %q, the rights %q and the rules %q", data, granted, held)
				}
				return
			}
			var got struct {
				Kinds []struct {
					Group, Resource string
					OwnerOnly       bool
				}
			}
			if err := json.Unmarshal([]byte(data), &got); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			var lines []string
			for _, k := range got.Kinds {
				want = append(want, k.Group+"/"+k.Resource)
				lines = append(lines, fmt.Sprintf("%s/%s %t", k.Group, k.Resource, k.OwnerOnly))
			}
			if s := "\n\t" + strings.Join(lines, "\n\t"); s != deletableOnMarina {
				t.Errorf("the broker's file has:%s\nwant:%s", s, deletableOnMarina)
			}
			if !slices.Equal(granted, want) || !slices.Equal(held, want) {
				t.Errorf("the rights are of %q and the rules of %q, want %q", granted, held, want)
			}
			if got, want := fmt.Sprint(field(broker["ClusterRole"]["holos-broker-applications"], "rules")), "[map[apiGroups:[argoproj.io] resources:[applications] verbs:[get]]]"; got != want {
				t.Errorf("the broker's read of Applications is %s, want %s", got, want)
			}
		})
	}
}

// kindsOf returns the kinds of a rule, as group/resource.
func kindsOf(rule map[string]any) []string {
	var out []string
	for _, g := range rule["apiGroups"].([]any) {
		for _, r := range rule["resources"].([]any) {
			out = append(out, g.(string)+"/"+r.(string))
		}
	}
	return out
}
