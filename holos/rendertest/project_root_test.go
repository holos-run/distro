package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The ProjectRoot kind (ProjectRoot, components/project-root.cue), the names
// its policies give, and the accounts they name (DelegatedWrites).
const (
	projectRootGroup  = "console.holos.run"
	projectRootKind   = "ProjectRoot"
	projectRootPlural = "projectroots"
	projectRootLabel  = "console.holos.run/project-root"
	claimersGroup     = "oidc:/platform/delegated/claimers"
	brokerUser        = "system:serviceaccount:holos-broker:holos-broker"
)

// TestProjectRootRender checks what the committed render gives the
// ProjectRoot kind on marina, the one cluster that names console-project-root: a
// cluster-scoped definition of its own with no Claim child and no readyWhen,
// whose children are the ones kro-child-guard admits; KRO's role on the kind
// and its status; the kind's CRD among the ones kro-crd-guard admits; KRO's
// children's role holding GroupMemberships; and the three policies with
// their bindings, the ConfigMap guard's selecting the namespaces of a root.
// shipyard and treasury, which do not name it, render none of it.
func TestProjectRootRender(t *testing.T) {
	objs := decodeAll(t, "../deploy/clusters/marina/components/console-project-root")

	rgd := findKind(t, objs, "ResourceGraphDefinition", "project-root")
	schema := field(rgd, "spec", "schema").(map[string]any)
	for k, want := range map[string]string{"group": projectRootGroup, "kind": projectRootKind, "plural": projectRootPlural, "scope": "Cluster"} {
		if schema[k] != want {
			t.Errorf("the definition's schema.%s is %v, want %s", k, schema[k], want)
		}
	}
	for _, f := range []string{"owners", "ownersRevision"} {
		if field(schema, "spec", f) == nil {
			t.Errorf("the definition's spec has no %s", f)
		}
	}
	want := map[string]string{
		"projectNamespace": "Namespace",
		"ownerGroup":       "Group",
		"ownerMembership":  "GroupMembership",
		"referenceGrant":   "ReferenceGrant",
		"ownerBinding":     "RoleBinding",
		"projectConfigMap": "ConfigMap",
		"writesIdentity":   "ClusterRole",
	}
	resources := field(rgd, "spec", "resources").([]any)
	if len(resources) != len(want) {
		t.Errorf("the definition has %d children, want %d", len(resources), len(want))
	}
	for _, r := range resources {
		m := r.(map[string]any)
		id := fmt.Sprint(m["id"])
		kind := fmt.Sprint(field(m, "template", "kind"))
		if want[id] != kind {
			t.Errorf("the definition's child %s is a %s, want %q", id, kind, want[id])
		}
		if _, ok := m["readyWhen"]; ok {
			t.Errorf("the definition's child %s has a readyWhen: no child gates the root's readiness", id)
		}
		if kind == "Claim" {
			t.Errorf("the definition has a Claim child; a ProjectRoot is a composition of its own")
		}
		switch id {
		case "projectNamespace":
			if got := field(m, "template", "metadata", "labels", projectRootLabel); got != "${schema.metadata.name}" {
				t.Errorf("the Namespace's %s label is %v, want the root's name", projectRootLabel, got)
			}
		case "projectConfigMap":
			if field(m, "template", "metadata", "name") != "project" || field(m, "template", "data", "owners") == nil {
				t.Errorf("the ConfigMap is %v with data %v, want project with an owners key", field(m, "template", "metadata", "name"), field(m, "template", "data"))
			}
		case "ownerMembership":
			if got := field(m, "template", "spec", "members"); got != "${schema.spec.owners.map(e, {'email': e})}" {
				t.Errorf("the GroupMembership's members are %v, want each owner by email", got)
			}
		}
	}

	for _, p := range []string{"project-root-writers", "project-root-names", "project-root-configmap-guard"} {
		findKind(t, objs, "ValidatingAdmissionPolicy", p)
		b := findKind(t, objs, "ValidatingAdmissionPolicyBinding", p)
		if got := fmt.Sprint(field(b, "spec", "validationActions")); got != "[Deny]" {
			t.Errorf("%s's binding acts %s, want [Deny]", p, got)
		}
	}
	sel := field(findKind(t, objs, "ValidatingAdmissionPolicyBinding", "project-root-configmap-guard"), "spec", "matchResources", "namespaceSelector", "matchExpressions")
	if !strings.Contains(fmt.Sprint(sel), projectRootLabel) {
		t.Errorf("project-root-configmap-guard's binding selects %v, want the namespaces labelled %s", sel, projectRootLabel)
	}

	kroObjs := decodeAll(t, "../deploy/clusters/marina/components/kro")
	role := findKind(t, kroObjs, "ClusterRole", "kro:project-root")
	if got := resourceRules(t, role["rules"]); !got[projectRootGroup+"/"+projectRootPlural] || !got[projectRootGroup+"/"+projectRootPlural+"/status"] || len(got) != 2 {
		t.Errorf("kro:project-root grants %v, want projectroots and projectroots/status alone", got)
	}
	crdGuard := findKind(t, kroObjs, "ValidatingAdmissionPolicy", "kro-crd-guard")
	if !strings.Contains(fmt.Sprint(field(crdGuard, "spec", "validations")), `"`+projectRootPlural+"."+projectRootGroup+`"`) {
		t.Errorf("kro-crd-guard does not admit the CRD %s.%s", projectRootPlural, projectRootGroup)
	}
	if !resourceRules(t, findKind(t, kroObjs, "ClusterRole", "kro:children")["rules"])["keycloak.holos.run/groupmemberships"] {
		t.Errorf("kro:children does not grant groupmemberships")
	}

	for _, cluster := range []string{"shipyard", "treasury"} {
		if _, err := os.Stat(filepath.Join("..", "deploy", "clusters", cluster, "components", "console-project-root")); err == nil {
			t.Errorf("%s renders console-project-root, which it does not name", cluster)
		}
		guard, err := os.ReadFile(filepath.Join("..", "deploy", "clusters", cluster, "components", "kro", "validatingadmissionpolicy-kro-child-guard.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(guard), projectRootKind) {
			t.Errorf("%s's kro-child-guard names %s, which the cluster does not take", cluster, projectRootKind)
		}
	}
}

// TestProjectRootPolicies runs marina's committed KRO policies, kro-app-guard
// and kro-app-kinds-guard, and the console-project-root component's policies in a
// real kube-apiserver, where everyone is cluster-admin, so admission alone
// refuses:
//
//   - project-root-writers: only a person in the claimers group creates a
//     root, as its first owner; only the broker changes its owners, with a
//     higher ownersRevision, and nothing else of it; KRO changes only its own
//     keys and the status; owners are lower-case emails, each once; only the
//     broker and the platform's owners delete one;
//   - project-root-names: a project's name, none of the platform's prefixes
//     and no reserved name;
//   - kro-child-guard: KRO writes exactly the children the definition
//     renders for a root, and no other child of a root's kinds or names; no
//     other instance writes a GroupMembership or labels a Namespace as a
//     root's;
//   - project-root-configmap-guard: only KRO writes the ConfigMap project in
//     a root's namespace, and an owner writes any other ConfigMap there;
//   - kro-crd-guard: KRO generates the kind's CRD.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestProjectRootPolicies(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	kroObjs := committed(t, "kro")
	for _, o := range ofKind(append(append([]map[string]any{}, kroObjs...), committed(t, "seabank-controller")...), "CustomResourceDefinition") {
		s.create(o)
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, ns := range []string{"kro", "keycloak", "plain"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	var policies []map[string]any
	for _, o := range kroObjs {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			policies = append(policies, o)
		}
	}
	for _, o := range committed(t, "app-definition") {
		switch meta(o)["name"] {
		case "kro-app-guard", "kro-app-kinds-guard":
			policies = append(policies, o)
		}
	}
	for _, o := range committed(t, "console-project-root") {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			policies = append(policies, o)
		}
	}
	for _, o := range policies {
		s.create(o)
	}

	crd := kindCRD(projectRootKind, projectRootPlural)
	meta(crd)["name"] = projectRootPlural + "." + projectRootGroup
	crd["spec"].(map[string]any)["group"] = projectRootGroup
	waitFor(t, "kro-crd-guard to hold", func() bool {
		other := copyObject(crd)
		meta(other)["name"] = "widgets." + projectRootGroup
		other["spec"].(map[string]any)["names"] = map[string]any{"kind": "Widget", "plural": "widgets", "singular": "widget", "listKind": "WidgetList"}
		code, msg := s.call("POST", objectPath(other, false), other, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-crd-guard'")
	})
	if code, msg := s.call("POST", objectPath(crd, false), crd, &asKRO, false); code != 201 {
		t.Fatalf("KRO creates the CRD %s: %d %s", meta(crd)["name"], code, msg)
	}
	waitFor(t, "the ProjectRoot kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/"+projectRootGroup+"/v1alpha1/"+projectRootPlural, nil, nil, false)
		return code == 200
	})

	ann := identity{user: "oidc:ann@example.com", groups: []string{claimersGroup, "system:authenticated"}}
	annOwner := identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/acme/roles/owner", "system:authenticated"}}
	bob := identity{user: "oidc:bob@example.com", groups: []string{"system:authenticated"}}
	broker := identity{user: brokerUser, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	siteOwner := identity{user: "oidc:jeff@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}

	// do makes one request, dry run unless real, and checks that it is
	// admitted, or refused with a message holding refuse.
	do := func(name, method string, o map[string]any, named bool, id identity, refuse string, real bool) {
		t.Helper()
		var body any
		if method != "DELETE" {
			body = o
		}
		path := objectPath(o, named)
		code, msg := s.call(method, path, body, &id, !real)
		switch {
		case refuse == "" && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", name, code, msg)
		case refuse != "" && code < 300:
			t.Errorf("%s: admitted; want refused", name)
		case refuse != "" && !slices.ContainsFunc(strings.Split(refuse, " | "), func(r string) bool { return strings.Contains(msg, r) }):
			t.Errorf("%s: refused with %d %q; want %q", name, code, msg, refuse)
		}
	}
	root := func(name string, owners ...string) map[string]any {
		list := []any{}
		for _, o := range owners {
			list = append(list, o)
		}
		return map[string]any{
			"apiVersion": projectRootGroup + "/v1alpha1", "kind": projectRootKind,
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"owners": list, "ownersRevision": 0},
		}
	}

	waitFor(t, "project-root-writers to hold", func() bool {
		o := root("acme", "bob@example.com")
		code, msg := s.call("POST", objectPath(o, false), o, &bob, true)
		return code == 403 && strings.Contains(msg, "'project-root-writers'")
	})

	// Creating a root.
	do("a person in the claimers group creates a root as its first owner", "POST", root("acme", "ann@example.com", "carl@example.com"), false, ann, "", true)
	do("a claimer creates a root whose first owner is another", "POST", root("other", "bob@example.com"), false, ann, "only as its first owner", false)
	do("a person outside the claimers group creates a root", "POST", root("other", "bob@example.com"), false, bob, "Only a person in the group "+claimersGroup, false)
	do("the broker creates a root", "POST", root("other", "bob@example.com"), false, broker, "Only a person in the group", false)
	do("a root with an owner who is not an email", "POST", root("other", "ann@example.com", "Carl"), false, ann, "is not an email address in lower case", false)
	do("a root with an owner twice", "POST", root("other", "ann@example.com", "carl@example.com", "carl@example.com"), false, ann, "is listed more than once", false)

	// Its name.
	do("a root of a name with a reserved prefix", "POST", root("kube-acme", "ann@example.com"), false, ann, "the platform keeps the prefixes", false)
	do("a root of a component's name", "POST", root("argocd", "ann@example.com"), false, ann, "is taken by the platform", false)
	do("a root of a ProjectClaim's name", "POST", root("hello-app", "ann@example.com"), false, ann, "is taken by the platform", false)
	do("a root of a name with two dashes", "POST", root("a--b", "ann@example.com"), false, ann, "is not a project name", false)
	do("a root of one character", "POST", root("a", "ann@example.com"), false, ann, "characters long", false)

	// Changing it.
	acme := func() map[string]any { return s.get(root("acme")) }
	withOwners := func(rev int, owners ...string) map[string]any {
		o := acme()
		list := []any{}
		for _, e := range owners {
			list = append(list, e)
		}
		o["spec"] = map[string]any{"owners": list, "ownersRevision": rev}
		return o
	}
	do("the broker changes the owners with a higher revision", "PUT", withOwners(1, "ann@example.com", "dee@example.com"), true, broker, "", true)
	do("the broker changes the owners at the same revision", "PUT", withOwners(1, "ann@example.com"), true, broker, "must go up with the change of owners", false)
	do("the broker lowers the revision", "PUT", withOwners(0, "ann@example.com", "dee@example.com"), true, broker, "may not go down", false)
	do("the broker adds an owner who is not an email", "PUT", withOwners(2, "ann@example.com", "Dee"), true, broker, "is not an email address", false)
	labelled := withOwners(2, "ann@example.com")
	setLabel(labelled, "example.com/x", "y")
	do("the broker changes a label with the owners", "PUT", labelled, true, broker, "not its metadata", false)
	do("an owner changes the owners", "PUT", withOwners(2, "ann@example.com", "bob@example.com"), true, ann, "Only the platform broker may change the owners", false)
	do("KRO changes the owners", "PUT", withOwners(2, "ann@example.com"), true, asKRO, "KRO may change only", false)
	kroStamp := acme()
	setLabel(kroStamp, "kro.run/owned", "true")
	meta(kroStamp)["finalizers"] = []any{"kro.run/finalizer"}
	do("KRO stamps its label and finalizer", "PUT", kroStamp, true, asKRO, "", false)
	status := acme()
	status["status"] = map[string]any{"state": "ACTIVE", "namespace": "acme"}
	statusPath := objectPath(status, true) + "/status"
	if code, msg := s.call("PUT", statusPath, status, &asKRO, true); code != 200 {
		t.Errorf("KRO writes a root's status: %d %s", code, msg)
	}
	if code, msg := s.call("PUT", statusPath, status, &annOwner, true); code != 403 || !strings.Contains(msg, "Only KRO may write the status") {
		t.Errorf("an owner writes a root's status: %d %s; want refused", code, msg)
	}

	// Deleting it.
	do("an owner deletes a root", "DELETE", root("acme"), true, annOwner, "Only the platform broker and the platform's owners may delete", false)
	do("the broker deletes a root", "DELETE", root("acme"), true, broker, "", false)
	do("a site owner deletes a root", "DELETE", root("acme"), true, siteOwner, "", false)

	// The children, as KRO writes them for the root acme, a cluster-scoped
	// instance.
	child := func(o map[string]any, kind, name string) map[string]any {
		o = copyObject(o)
		setLabel(o, "applyset.kubernetes.io/part-of", "applyset-"+name+"-v1")
		setLabel(o, "kro.run/instance-kind", kind)
		setLabel(o, "kro.run/instance-group", projectRootGroup)
		setLabel(o, "kro.run/instance-name", name)
		return o
	}
	ofRoot := func(o map[string]any) map[string]any { return child(o, projectRootKind, "acme") }
	namespace := func(name, label string) map[string]any {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if label != "" {
			setLabel(o, projectRootLabel, label)
		}
		return o
	}
	kc := func(kind, name string) map[string]any {
		o := map[string]any{
			"apiVersion": "keycloak.holos.run/v1alpha1", "kind": kind,
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"spec":     map[string]any{"instanceRef": map[string]any{"name": "default", "namespace": "keycloak"}},
		}
		if kind == "Group" {
			o["spec"].(map[string]any)["path"] = "projects/acme/roles/owner"
		} else {
			o["spec"].(map[string]any)["groupRef"] = map[string]any{"name": "acme-roles-owner"}
			o["spec"].(map[string]any)["members"] = []any{map[string]any{"email": "ann@example.com"}}
		}
		return o
	}
	configMap := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": ns}, "data": map[string]any{"owners": "ann@example.com"}}
	}
	roleBinding := func(name, role, group string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": group}},
		}
	}
	referenceGrant := func(name string) map[string]any {
		return map[string]any{
			"apiVersion": "security.holos.run/v1alpha1", "kind": "ReferenceGrant",
			"metadata": map[string]any{"name": name, "namespace": "keycloak"},
			"spec": map[string]any{
				"from": []any{map[string]any{"group": "keycloak.holos.run", "kind": "Group", "namespace": "acme"}},
				"to":   []any{map[string]any{"group": "keycloak.holos.run", "kind": "Instance", "name": "default"}},
			},
		}
	}
	clusterRole := func(name string, verbs ...any) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
			"metadata": map[string]any{"name": name},
			"rules": []any{map[string]any{
				"apiGroups": []any{"authentication.k8s.io"}, "resources": []any{"users"},
				"verbs": verbs, "resourceNames": []any{"oidc:ann@example.com"},
			}},
		}
	}
	const children = "the children of a ProjectRoot are the Namespace of its name"

	waitFor(t, "kro-child-guard to hold", func() bool {
		o := ofRoot(namespace("other", "other"))
		code, msg := s.call("POST", objectPath(o, false), o, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-child-guard'")
	})

	// The Namespace, made for real so that the namespaced children check
	// who made it.
	do("KRO writes a root's Namespace", "POST", ofRoot(namespace("acme", "acme")), false, asKRO, "", true)
	do("KRO writes a root's Namespace of another name", "POST", ofRoot(namespace("other", "other")), false, asKRO, children, false)
	do("KRO writes a root's Namespace labelled for another root", "POST", ofRoot(namespace("acme2", "other")), false, asKRO, children, false)
	do("KRO labels another instance's Namespace as a root's", "POST", child(namespace("agent", "agent"), "Widget", "agent"), false, asKRO, "only the Namespace a ProjectRoot makes may carry the label", false)

	for _, c := range []struct {
		name string
		o    map[string]any
	}{
		{"Group", kc("Group", "acme-roles-owner")},
		{"GroupMembership", kc("GroupMembership", "acme-roles-owner")},
		{"ConfigMap project", configMap("acme", "project")},
		{"RoleBinding of admin to the owner group", roleBinding("acme-owners", "admin", "oidc:/projects/acme/roles/owner")},
		{"ReferenceGrant", referenceGrant("project-root-acme")},
		{"identity ClusterRole", clusterRole("project-root-acme-writes-identity", "impersonate:user-info")},
	} {
		do("KRO writes a root's "+c.name, "POST", ofRoot(c.o), false, asKRO, "", false)
	}
	for _, c := range []struct {
		name, refuse string
		o            map[string]any
	}{
		{"Group of another name", children, kc("Group", "acme-roles-editor")},
		{"ConfigMap of another name", children, configMap("acme", "other")},
		{"RoleBinding to another group", children, roleBinding("acme-owners", "admin", "oidc:/projects/other/roles/owner")},
		{"RoleBinding of edit", children, roleBinding("acme-owners", "edit", "oidc:/projects/acme/roles/owner")},
		{"ReferenceGrant of another name", children, referenceGrant("project-acme")},
		{"identity ClusterRole of another verb", children, clusterRole("project-root-acme-writes-identity", "impersonate")},
		{"ClusterRole of another name", children, clusterRole("acme-admin", "impersonate:user-info")},
	} {
		do("KRO writes a root's "+c.name, "POST", ofRoot(c.o), false, asKRO, c.refuse, false)
	}
	// A GroupMembership of any other instance, in its own namespace.
	gm := child(kc("GroupMembership", "acme-roles-owner"), "HolosAgent", "acme")
	setLabel(gm, "kro.run/instance-namespace", "acme")
	do("KRO writes another instance's GroupMembership", "POST", gm, false, asKRO, "only the children of a ProjectRoot in console.holos.run | only the children of an App, a Claim or a MachinesAPI", false)

	// The ConfigMap project in a root's namespace is KRO's alone.
	do("an owner writes the ConfigMap project in a root's namespace", "POST", configMap("acme", "project"), false, annOwner, "Only KRO may create the ConfigMap acme/project", false)
	do("an owner writes another ConfigMap in a root's namespace", "POST", configMap("acme", "other"), false, annOwner, "", false)
	do("anyone writes the ConfigMap project in a namespace with no root", "POST", configMap("plain", "project"), false, bob, "", false)
}
