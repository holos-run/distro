package rendertest

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The platform broker's account (HolosBroker, components/holos-broker.cue).
const (
	brokerNamespace = "holos-broker"
	brokerAccount   = "holos-broker"
	adoptLabel      = "console.holos.run/adopt"
)

// brokerGroups are the groups the API server puts the broker's account in:
// a binding to any of them is a right of the broker's.
var brokerGroups = []string{"system:serviceaccounts", "system:serviceaccounts:" + brokerNamespace, "system:authenticated"}

// brokerRightsGolden is every right the broker's account holds in marina's
// render, one line a rule, as brokerRights writes them: where, the API group
// and resource, the names the rule is held to, and the verbs. A right added
// to the broker, in any component, changes this list, and so shows in
// review (Platform_Broker_Agent, the-broker-distro-package). It is the
// overview's section 8: read its ClaimPolicy; read, patch and delete roots
// (create only where the cluster has no constrained impersonation, which
// marina has); read Namespaces, and patch them, which the policy
// holos-broker-namespace-label holds to one label key; read the marker of
// an adoption, the ConfigMap holos-project-adoption, by its name; the one Secret
// holos-agent-provisioning in each root's namespace, and a read of its
// ConfigMap holos-agent-status there; at a release, the delete of the
// project agent and of RoleBindings in each root's namespace, and of
// ClusterRoles, which the policy holos-broker-release-deletes holds to the
// owners' RoleBinding and the writes identity grant; and its own Secret,
// its status ConfigMap and the ConfigMap of its placements; and what the
// cluster offers its projects, in the Holos API's namespace, with the kinds
// that those capabilities list, by the aggregated role
// holos-broker-project-objects, and the list of the kinds that they offer, by
// the aggregated role holos-broker-usage; and the delete of
// Secrets in the ingress Gateway's namespace, which the policy
// holos-broker-sites-secrets holds to the ones of console projects'
// certificates; and, unless the
// cluster opts out of the emergency update, its own StatefulSet, whose image
// alone the policy holos-broker-emergency-update lets it change, and the
// events it records on it. The deny-all line is every authenticated account's, from private-ca:
// approver-policy's deny-all policy, which approves nothing. Kubernetes' own
// bindings to system:authenticated and system:serviceaccounts, such as
// discovery, are not in the render and not here.
var brokerRightsGolden = []string{
	"<each root's namespace>: configmaps [holos-agent-status] get",
	"<each root's namespace>: console.holos.run/holosagents [holos-agent] delete",
	"<each root's namespace>: rbac.authorization.k8s.io/rolebindings delete,list",
	"<each root's namespace>: secrets [holos-agent-provisioning] create,patch",
	"cluster: api.holos.run/staticsites get,list,watch",
	"cluster: api.holos.run/staticsites list",
	"cluster: api.kagent.dev/agents get,list,watch",
	"cluster: api.kagent.dev/agents list",
	"cluster: api.kagent.dev/agenttemplates list",
	"cluster: api.kagent.dev/harnesses list",
	"cluster: api.kagent.dev/remotemcpservers list",
	"cluster: argoproj.io/applications get",
	"cluster: configmaps [holos-project-adoption] get",
	"cluster: console.holos.run/projectroots delete,get,list,patch,watch",
	"cluster: example.holos.run/maintenancewindows get,list,watch",
	"cluster: example.holos.run/maintenancewindows list",
	"cluster: monitoring.coreos.com/alertmanagerconfigs list",
	"cluster: monitoring.coreos.com/podmonitors list",
	"cluster: monitoring.coreos.com/prometheusrules list",
	"cluster: monitoring.coreos.com/servicemonitors list",
	"cluster: namespaces get,patch",
	"cluster: perses.dev/persesdashboards list",
	"cluster: policy.cert-manager.io/certificaterequestpolicies [deny-all] use",
	"cluster: postgresql.cnpg.io/clusters get,list,watch",
	"cluster: postgresql.cnpg.io/clusters list",
	"cluster: postgresql.cnpg.io/databaseroles get,list,watch",
	"cluster: postgresql.cnpg.io/databaseroles list",
	"cluster: rbac.authorization.k8s.io/clusterroles delete",
	"cluster: resourcequotas [platform-quota-ask-site-owners] get,list,watch",
	"cluster: security.istio.io/authorizationpolicies list",
	"cluster: toolhive.stacklok.dev/mcpauthzconfigs list",
	"cluster: toolhive.stacklok.dev/mcpservers get,list,watch",
	"cluster: toolhive.stacklok.dev/mcpservers list",
	"holos-api: api.holos.run/capabilities get,list,watch",
	"holos-broker: apps/statefulsets [holos-broker] get,patch",
	"holos-broker: configmaps [holos-broker-status,holos-broker-placements] get,patch",
	"holos-broker: console.holos.run/claimpolicies get,list,watch",
	"holos-broker: events create",
	"holos-broker: secrets [holos-broker-provisioning] delete,get",
	"istio-ingress: secrets delete",
}

// TestHolosBrokerRBAC renders nothing itself: it reads marina's committed
// render, which CI's Render job holds to the CUE, and collects every right
// the broker's account holds there, from every component, the root's
// definition's child bindings included, and compares them with
// brokerRightsGolden.
func TestHolosBrokerRBAC(t *testing.T) {
	got := brokerRights(t, "marina")
	if !slices.Equal(got, brokerRightsGolden) {
		t.Errorf("the platform broker's rights on marina are\n\t%s\nwant\n\t%s\n(a change of the broker's rights changes brokerRightsGolden too)",
			strings.Join(got, "\n\t"), strings.Join(brokerRightsGolden, "\n\t"))
	}

	// The guide a platform engineer installs the broker by lists the same.
	guide, err := os.ReadFile("../../docs/platform-broker.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := "```\n" + strings.Join(brokerRightsGolden, "\n") + "\n```\n"; !strings.Contains(string(guide), want) {
		t.Errorf("docs/platform-broker.md, What the broker may do, does not list brokerRightsGolden; want\n%s", want)
	}

	// A cluster that does not name holos-broker binds nothing to it.
	for _, cluster := range []string{"treasury", "ate1"} {
		for _, line := range brokerRights(t, cluster) {
			if !strings.Contains(line, "certificaterequestpolicies [deny-all]") {
				t.Errorf("%s names no holos-broker, and grants the broker's account %s", cluster, line)
			}
		}
	}
}

// brokerRights are the broker's rights in cluster's committed render, sorted.
func brokerRights(t *testing.T, cluster string) []string {
	t.Helper()
	objs := decodeAll(t, "../deploy/clusters/"+cluster+"/components")

	// Bindings: the render's own, and the children of each
	// ResourceGraphDefinition, which KRO writes for each instance.
	bindings := ofKind(objs, "ClusterRoleBinding")
	bindings = append(bindings, ofKind(objs, "RoleBinding")...)
	for _, def := range ofKind(objs, "ResourceGraphDefinition") {
		resources, _ := field(def, "spec", "resources").([]any)
		for _, r := range resources {
			tmpl, _ := r.(map[string]any)["template"].(map[string]any)
			if k := tmpl["kind"]; k == "RoleBinding" || k == "ClusterRoleBinding" {
				bindings = append(bindings, tmpl)
			}
		}
	}

	var lines []string
	for _, b := range bindings {
		if !bindsBroker(b) {
			continue
		}
		where := "cluster"
		if b["kind"] == "RoleBinding" {
			where = fmt.Sprint(meta(b)["namespace"])
			if strings.Contains(where, "${") {
				where = "<each root's namespace>"
			}
		}
		ref := b["roleRef"].(map[string]any)
		role := roleIn(objs, fmt.Sprint(ref["kind"]), fmt.Sprint(ref["name"]), fmt.Sprint(meta(b)["namespace"]))
		if role == nil {
			lines = append(lines, fmt.Sprintf("%s: %s %s, not in the render", where, ref["kind"], ref["name"]))
			continue
		}
		rules, _ := role["rules"].([]any)
		if role["aggregationRule"] != nil {
			for _, r := range aggregated(t, objs, role) {
				more, _ := r["rules"].([]any)
				rules = append(rules, more...)
			}
		}
		for _, r := range rules {
			rule := r.(map[string]any)
			verbs := strs(rule["verbs"])
			sort.Strings(verbs)
			names := ""
			if n := strs(rule["resourceNames"]); len(n) > 0 {
				names = " [" + strings.Join(n, ",") + "]"
			}
			for _, g := range strs(rule["apiGroups"]) {
				for _, res := range strs(rule["resources"]) {
					if g != "" {
						res = g + "/" + res
					}
					lines = append(lines, fmt.Sprintf("%s: %s%s %s", where, res, names, strings.Join(verbs, ",")))
				}
			}
			for _, u := range strs(rule["nonResourceURLs"]) {
				lines = append(lines, fmt.Sprintf("%s: %s %s", where, u, strings.Join(verbs, ",")))
			}
		}
	}
	sort.Strings(lines)
	return slices.Compact(lines)
}

// aggregated are the ClusterRoles that role aggregates, by the labels its
// selectors name. It knows no other form of selector.
func aggregated(t *testing.T, objs []map[string]any, role map[string]any) []map[string]any {
	t.Helper()
	selectors, _ := field(role, "aggregationRule", "clusterRoleSelectors").([]any)
	if len(selectors) == 0 {
		t.Fatalf("ClusterRole %s aggregates by no selector", meta(role)["name"])
	}
	var out []map[string]any
	for _, sel := range selectors {
		want, _ := sel.(map[string]any)["matchLabels"].(map[string]any)
		if len(want) == 0 || len(sel.(map[string]any)) != 1 {
			t.Fatalf("ClusterRole %s aggregates by %v, not by labels alone", meta(role)["name"], sel)
		}
		for _, o := range ofKind(objs, "ClusterRole") {
			labels, _ := meta(o)["labels"].(map[string]any)
			match := true
			for k, v := range want {
				match = match && labels[k] == v
			}
			if match {
				out = append(out, o)
			}
		}
	}
	return out
}

// bindsBroker is whether binding b names the broker's account, by its
// ServiceAccount, its username or one of its groups.
func bindsBroker(b map[string]any) bool {
	subjects, _ := b["subjects"].([]any)
	for _, s := range subjects {
		sub := s.(map[string]any)
		switch sub["kind"] {
		case "ServiceAccount":
			if sub["name"] == brokerAccount && sub["namespace"] == brokerNamespace {
				return true
			}
		case "User":
			if sub["name"] == brokerUser {
				return true
			}
		case "Group":
			if slices.Contains(brokerGroups, fmt.Sprint(sub["name"])) {
				return true
			}
		}
	}
	return false
}

// roleIn is the role a binding's roleRef names: a ClusterRole by name, or a
// Role by name in the binding's namespace.
func roleIn(objs []map[string]any, kind, name, namespace string) map[string]any {
	for _, o := range objs {
		if o["kind"] != kind || meta(o)["name"] != name {
			continue
		}
		if kind == "Role" && meta(o)["namespace"] != namespace {
			continue
		}
		return o
	}
	return nil
}

// brokerObjectRoles are the ClusterRoles bound to the broker that aggregate
// others: for what the projects made (HolosBroker.projectObjects), and for how
// many objects they made (HolosBroker.usage). Each has the label it aggregates
// by, and the verbs that a role with the label gives.
var brokerObjectRoles = map[string]struct {
	label string
	verbs []string
}{
	"holos-broker-project-objects": {"console.holos.run/aggregate-to-holos-broker-project-objects", []string{"get", "list", "watch"}},
	"holos-broker-usage":           {"console.holos.run/aggregate-to-holos-broker-usage", []string{"list"}},
}

// TestHolosBrokerObjectRoles holds every ClusterRole with a label of
// brokerObjectRoles, in every cluster's render, to its verbs on kinds by name,
// of a group that a Capability can name: no wildcard, and no kind of Kubernetes, so no Secret
// and no Namespace. It also holds the bound role to render no rules, and the
// label to roles of the platform's own: a role of a ResourceGraphDefinition,
// which KRO writes for a project, has it nowhere.
func TestHolosBrokerObjectRoles(t *testing.T) {
	entries, err := os.ReadDir("../deploy/clusters")
	if err != nil {
		t.Fatal(err)
	}
	group := regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)+$`)
	found := map[string]int{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		objs := decodeAll(t, "../deploy/clusters/"+e.Name()+"/components")
		for bound, want := range brokerObjectRoles {
			for _, def := range ofKind(objs, "ResourceGraphDefinition") {
				if b, _ := json.Marshal(def); strings.Contains(string(b), want.label) {
					t.Errorf("%s: the definition %s writes the label %s", e.Name(), meta(def)["name"], want.label)
				}
			}
			for _, o := range ofKind(objs, "ClusterRole") {
				if meta(o)["name"] == bound {
					if _, ok := o["rules"]; ok || o["aggregationRule"] == nil {
						t.Errorf("%s: %s renders rules, or aggregates none", e.Name(), bound)
					}
				}
				labels, _ := meta(o)["labels"].(map[string]any)
				if _, ok := labels[want.label]; !ok {
					continue
				}
				rules, _ := o["rules"].([]any)
				for _, r := range rules {
					found[bound]++
					rule := r.(map[string]any)
					verbs := strs(rule["verbs"])
					sort.Strings(verbs)
					ok := slices.Equal(verbs, want.verbs) && len(rule) == 3 && len(strs(rule["apiGroups"])) > 0
					for _, g := range strs(rule["apiGroups"]) {
						ok = ok && group.MatchString(g) && g != "k8s.io" && !strings.HasSuffix(g, ".k8s.io")
					}
					for _, res := range strs(rule["resources"]) {
						ok = ok && res != "" && !strings.ContainsAny(res, "*/")
					}
					if !ok {
						t.Errorf("%s: ClusterRole %s gives the broker %v, want %v on a kind that a Capability can name", e.Name(), meta(o)["name"], rule, want.verbs)
					}
				}
			}
		}
	}
	for bound := range brokerObjectRoles {
		if found[bound] == 0 {
			t.Errorf("no cluster gives the role %s a kind of a capability", bound)
		}
	}
}

// TestHolosBrokerRights checks the broker's rights and the policy that
// holds its patch of a Namespace in a real kube-apiserver, as
// TestDelegatedWritesGrants does: marina's render of the holos-broker
// component's RBAC and policy, and a root acme's child binding of the
// seeding role, from the root's definition. The broker writes the one
// Secret holos-agent-provisioning in a root's namespace by server-side
// apply, and no other Secret anywhere; it marks a namespace made by hand
// with the one label key, set to the namespace's name, writes what the owners
// of a project claimed in Git enabled on its namespace, and changes nothing
// else of one; and it marks no namespace the platform keeps.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestHolosBrokerRights(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	namespace := func(name string, labels, annotations map[string]any) map[string]any {
		md := map[string]any{"name": name}
		if labels != nil {
			md["labels"] = labels
		}
		if annotations != nil {
			md["annotations"] = annotations
		}
		return map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": md}
	}
	s.create(namespace(brokerNamespace, nil, nil))
	s.create(namespace("holos-api", nil, nil))
	s.create(namespace("istio-ingress", nil, nil))
	s.create(namespace("acme", map[string]any{projectRootLabel: "acme"}, nil))
	s.create(namespace("by-hand", nil, nil))
	s.create(namespace("tracked", nil, map[string]any{"argocd.argoproj.io/tracking-id": "x:/Namespace:/tracked"}))
	s.create(namespace("kro-owned", map[string]any{"applyset.kubernetes.io/part-of": "applyset-x-v1"}, nil))
	s.create(namespace("keycloak", nil, nil))
	s.create(namespace("kube-x", nil, nil))
	s.create(namespace("privileged", map[string]any{"pod-security.kubernetes.io/enforce": "privileged"}, nil))
	s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": brokerAccount, "namespace": brokerNamespace}})

	for _, o := range committed(t, "holos-broker") {
		if o["aggregationRule"] != nil {
			var rules []any
			for _, r := range aggregated(t, committed(t, "holos-broker"), o) {
				more, _ := r["rules"].([]any)
				rules = append(rules, more...)
			}
			o["rules"] = rules
			delete(o, "aggregationRule")
		}
		switch o["kind"] {
		case "ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			s.create(o)
		}
	}
	var definition map[string]any
	for _, o := range committed(t, "console-project-root") {
		switch o["kind"] {
		case "ClusterRole", "ClusterRoleBinding":
			if strings.Contains(fmt.Sprint(meta(o)["name"]), "broker") {
				s.create(o)
			}
		case "ResourceGraphDefinition":
			definition = o
		}
	}
	if definition == nil {
		t.Fatal("marina renders no ResourceGraphDefinition project-root")
	}
	s.create(rootChild(t, definition, "seedBinding", "acme", "ann@example.com"))

	tok := tokenIn(t, s, brokerNamespace, brokerAccount)
	expect := func(name string, want int, method, path string, body any, contentType, msg string) {
		t.Helper()
		code, got := impersonate(t, s, tok, method, path, body, nil, contentType)
		if code != want || (msg != "" && !strings.Contains(got, msg)) {
			t.Errorf("%s: %d %s; want %d %s", name, code, got, want, msg)
		}
	}
	const merge = "application/merge-patch+json"
	const apply = "application/apply-patch+yaml"
	secret := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": name, "namespace": ns}, "stringData": map[string]any{"token": "x"}}
	}
	secrets := func(ns string) string { return "/api/v1/namespaces/" + ns + "/secrets" }

	// The policy holds before the requests below.
	waitFor(t, "holos-broker-namespace-label to hold", func() bool {
		code, _ := impersonate(t, s, tok, "PATCH", "/api/v1/namespaces/by-hand?dryRun=All", map[string]any{"metadata": map[string]any{"labels": map[string]any{"example.com/x": "y"}}}, nil, merge)
		return code == 403
	})

	// The seeding Secret, in a root's namespace alone.
	expect("the broker applies holos-agent-provisioning in a root's namespace", 201, "PATCH", secrets("acme")+"/holos-agent-provisioning?fieldManager=holos-broker", secret("acme", "holos-agent-provisioning"), apply, "")
	expect("the broker applies it again", 200, "PATCH", secrets("acme")+"/holos-agent-provisioning?fieldManager=holos-broker", secret("acme", "holos-agent-provisioning"), apply, "")
	expect("the broker reads it", 403, "GET", secrets("acme")+"/holos-agent-provisioning", nil, "", "")
	expect("the broker applies another Secret there", 403, "PATCH", secrets("acme")+"/other?fieldManager=holos-broker", secret("acme", "other"), apply, "")
	expect("the broker applies holos-agent-provisioning in a namespace with no root", 403, "PATCH", secrets("by-hand")+"/holos-agent-provisioning?fieldManager=holos-broker", secret("by-hand", "holos-agent-provisioning"), apply, "")
	expect("the broker lists Secrets", 403, "GET", "/api/v1/secrets", nil, "", "")

	// The agent's status ConfigMap, read in a root's namespace alone.
	cms := func(ns string) string { return "/api/v1/namespaces/" + ns + "/configmaps" }
	expect("the broker reads holos-agent-status in a root's namespace", 404, "GET", cms("acme")+"/holos-agent-status", nil, "", "")
	expect("the broker reads another ConfigMap there", 403, "GET", cms("acme")+"/other", nil, "", "")
	// The marker that proves a namespace made by hand may be adopted, by its
	// name in any namespace.
	expect("the broker reads the adoption marker of any namespace", 404, "GET", cms("by-hand")+"/holos-project-adoption", nil, "", "")
	expect("the broker lists the ConfigMaps of a namespace", 403, "GET", cms("by-hand"), nil, "", "")
	expect("the broker reads holos-agent-status in a namespace with no root", 403, "GET", cms("by-hand")+"/holos-agent-status", nil, "", "")

	// What the cluster offers, read in the Holos API's namespace alone. This
	// API server does not serve the kind, so what the broker may read is not
	// found.
	capabilities := func(ns string) string { return "/apis/api.holos.run/v1alpha1/namespaces/" + ns + "/capabilities" }
	expect("the broker lists the capabilities", 404, "GET", capabilities("holos-api"), nil, "", "")
	expect("the broker watches the capabilities", 404, "GET", capabilities("holos-api")+"?watch=true", nil, "", "")
	expect("the broker deletes a capability", 403, "DELETE", capabilities("holos-api")+"/x", nil, "", "")
	expect("the broker lists the capabilities of another namespace", 403, "GET", capabilities("by-hand"), nil, "", "")
	expect("the broker lists the capabilities of the cluster", 403, "GET", "/apis/api.holos.run/v1alpha1/capabilities", nil, "", "")
	expect("the broker reads a Secret of the Holos API", 403, "GET", secrets("holos-api")+"/x", nil, "", "")

	// What a project made with a capability that lists a kind, by the
	// aggregated role, whose rules the controller of this test's API server
	// does not write, so the test writes them. It reads the kind anywhere,
	// changes nothing of it, and reads no other kind of the Holos API.
	sites := func(ns string) string { return "/apis/api.holos.run/v1alpha1/namespaces/" + ns + "/staticsites" }
	expect("the broker lists the static sites", 404, "GET", "/apis/api.holos.run/v1alpha1/staticsites", nil, "", "")
	expect("the broker watches the static sites", 404, "GET", "/apis/api.holos.run/v1alpha1/staticsites?watch=true", nil, "", "")
	expect("the broker reads one", 404, "GET", sites("acme")+"/x", nil, "", "")
	expect("the broker deletes a static site", 403, "DELETE", sites("acme")+"/x", nil, "", "")
	expect("the broker patches a static site", 403, "PATCH", sites("acme")+"/x", map[string]any{"spec": map[string]any{}}, merge, "")
	expect("the broker reads the stacks", 403, "GET", "/apis/api.holos.run/v1alpha1/stacks", nil, "", "")

	// The mark, and nothing else of a Namespace.
	label := func(v any) map[string]any {
		return map[string]any{"metadata": map[string]any{"labels": map[string]any{adoptLabel: v}}}
	}
	ns := func(name string) string { return "/api/v1/namespaces/" + name }
	expect("the broker marks a namespace made by hand", 200, "PATCH", ns("by-hand"), label("by-hand"), merge, "")
	expect("the broker takes the mark away", 200, "PATCH", ns("by-hand"), label(nil), merge, "")
	expect("the broker marks it with another name", 422, "PATCH", ns("by-hand"), label("acme"), merge, "the namespace's own name")
	expect("the broker sets another label", 403, "PATCH", ns("by-hand"), map[string]any{"metadata": map[string]any{"labels": map[string]any{"example.com/x": "y"}}}, merge, "and nothing else")
	expect("the broker sets an annotation", 403, "PATCH", ns("by-hand"), map[string]any{"metadata": map[string]any{"annotations": map[string]any{"example.com/x": "y"}}}, merge, "and nothing else")
	expect("the broker marks a reserved name", 403, "PATCH", ns("keycloak"), label("keycloak"), merge, "the platform reserves its name")
	expect("the broker marks a reserved prefix", 403, "PATCH", ns("kube-x"), label("kube-x"), merge, "the platform reserves its name")
	expect("the broker marks a namespace Argo CD tracks", 403, "PATCH", ns("tracked"), label("tracked"), merge, "Argo CD tracks it")
	expect("the broker marks a namespace a KRO instance owns", 403, "PATCH", ns("kro-owned"), label("kro-owned"), merge, "a KRO instance owns it")
	expect("the broker marks a root's namespace", 403, "PATCH", ns("acme"), label("acme"), merge, "it is a project root's")
	expect("the broker marks a namespace with a Pod Security level", 403, "PATCH", ns("privileged"), label("privileged"), merge, "pod-security.kubernetes.io/")

	// Nobody else marks a namespace, not even the cluster's admin, whom
	// kro-child-guard would then let KRO take it over for.
	const onlyBroker = "Only the platform broker may set, change or take away the label"
	waitFor(t, "holos-broker-adopt-label to hold", func() bool {
		o := namespace("new", map[string]any{adoptLabel: "new"}, nil)
		code, msg := s.call("POST", "/api/v1/namespaces", o, nil, true)
		return code == 403 && strings.Contains(msg, onlyBroker)
	})
	admin := func(name string, want int, nsName string, labels map[string]any, msg string) {
		t.Helper()
		o := s.get(namespace(nsName, nil, nil))
		for k, v := range labels {
			if v == nil {
				delete(meta(o)["labels"].(map[string]any), k)
			} else {
				setLabel(o, k, fmt.Sprint(v))
			}
		}
		code, got := s.call("PUT", ns(nsName), o, nil, false)
		if code != want || !strings.Contains(got, msg) {
			t.Errorf("%s: %d %s; want %d %s", name, code, got, want, msg)
		}
	}
	admin("an admin marks a namespace", 403, "by-hand", map[string]any{adoptLabel: "by-hand"}, onlyBroker)
	admin("an admin labels a namespace not marked", 200, "by-hand", map[string]any{"example.com/x": "y"}, "")
	expect("the broker marks it", 200, "PATCH", ns("by-hand"), label("by-hand"), merge, "")
	admin("an admin labels a marked namespace", 200, "by-hand", map[string]any{"example.com/x": "z"}, "")
	admin("an admin takes the mark away", 403, "by-hand", map[string]any{adoptLabel: nil}, onlyBroker)

	// What the owners of a project enabled, on its namespace: the broker's to
	// say for a project claimed in Git, KRO's for a root's, and nobody
	// else's.
	const hostsKey, host = "holos.run/approved-hosts", "EgressPolicy/pay/api.example.com"
	const pathsKey, path = "holos.run/approved-paths", "Workload/web/hooks/github github hook/secret"
	const accessKey, access = "holos.run/approved-access", "Addresses/192.0.2.0/24,App/pay/invoices/web 1767323045 GET /api/orders"
	const enabledKey, revisionKey = "holos.run/enabled-capabilities", "console.holos.run/enabled-capabilities-revision"
	annotate := func(kv map[string]any) map[string]any {
		return map[string]any{"metadata": map[string]any{"annotations": kv}}
	}
	choice := func(v any) map[string]any { return annotate(map[string]any{enabledKey: v, revisionKey: "7"}) }
	const onlyBrokerChooses = "Only the platform broker, or KRO on the namespace of a project root"
	waitFor(t, "holos-broker-enabled-capabilities to hold", func() bool {
		o := namespace("new", nil, map[string]any{enabledKey: "database"})
		code, msg := s.call("POST", "/api/v1/namespaces", o, nil, true)
		return code == 403 && strings.Contains(msg, onlyBrokerChooses)
	})
	s.create(namespace("in-git", map[string]any{"holos.run/project": "in-git"}, map[string]any{"holos.run/display-name": "In Git"}))
	s.create(namespace("borrowed", map[string]any{"holos.run/project": "in-git"}, nil))
	expect("the broker writes the choices of a project claimed in Git", 200, "PATCH", ns("in-git"), choice("cache,database"), merge, "")
	expect("the broker takes the last one away", 200, "PATCH", ns("in-git"), choice(nil), merge, "")
	expect("the broker writes them again", 200, "PATCH", ns("in-git"), choice("database"), merge, "")
	expect("the broker writes the approved hosts, paths and callers too", 200, "PATCH", ns("in-git"), annotate(map[string]any{enabledKey: "database", revisionKey: "8", hostsKey: host, pathsKey: path, accessKey: access}), merge, "")
	expect("the broker writes them with another annotation", 403, "PATCH", ns("in-git"), annotate(map[string]any{enabledKey: "cache", "holos.run/display-name": "x"}), merge, "and nothing else")
	expect("the broker takes another annotation away", 403, "PATCH", ns("in-git"), annotate(map[string]any{"holos.run/display-name": nil}), merge, "and nothing else")
	const stopsKey, stopsRevisionKey, stop = "holos.run/stops", "console.holos.run/stops-revision", `[{"kind":"Agent","name":"a","authority":"owner","reason":"r","person":"user_1","time":"2026-12-25T18:00:00Z"}]`
	expect("the broker writes what is stopped", 200, "PATCH", ns("in-git"), annotate(map[string]any{stopsKey: stop, stopsRevisionKey: "9"}), merge, "")
	const sharesKey, share = "holos.run/model-shares", "Agent/helper/2.50,Workload/web/1.00"
	expect("the broker writes the model shares", 200, "PATCH", ns("in-git"), annotate(map[string]any{sharesKey: share, revisionKey: "10"}), merge, "")
	const notGit = "it is not the namespace of a project claimed in Git"
	expect("the broker writes the choices of a root's namespace", 403, "PATCH", ns("acme"), choice("database"), merge, notGit)
	expect("the broker writes the approved hosts of a root's namespace", 403, "PATCH", ns("acme"), annotate(map[string]any{hostsKey: host}), merge, notGit)
	expect("the broker writes the approved paths of a root's namespace", 403, "PATCH", ns("acme"), annotate(map[string]any{pathsKey: path}), merge, notGit)
	expect("the broker writes the approved callers of a root's namespace", 403, "PATCH", ns("acme"), annotate(map[string]any{accessKey: access}), merge, notGit)
	expect("the broker says what came of them", 403, "PATCH", ns("in-git"), annotate(map[string]any{"holos.run/access-state": "{}"}), merge, "and nothing else")
	expect("the broker writes the stops of a root's namespace", 403, "PATCH", ns("acme"), annotate(map[string]any{stopsKey: stop}), merge, notGit)
	expect("the broker writes the model shares of a root's namespace", 403, "PATCH", ns("acme"), annotate(map[string]any{sharesKey: share}), merge, notGit)
	expect("the broker writes the stops of a namespace made by hand", 403, "PATCH", ns("by-hand"), annotate(map[string]any{stopsKey: stop}), merge, notGit)
	expect("the broker writes them on a namespace with another's label", 403, "PATCH", ns("borrowed"), choice("database"), merge, notGit)
	expect("the broker writes them on a namespace made by hand", 403, "PATCH", ns("by-hand"), choice("database"), merge, notGit)
	as := func(name string, want int, id *identity, nsName string, change func(annotations map[string]any), msg string) {
		t.Helper()
		o := s.get(namespace(nsName, nil, nil))
		annotations, _ := meta(o)["annotations"].(map[string]any)
		if annotations == nil {
			annotations = map[string]any{}
			meta(o)["annotations"] = annotations
		}
		change(annotations)
		code, got := s.call("PUT", ns(nsName), o, id, true)
		if code != want || !strings.Contains(got, msg) {
			t.Errorf("%s: %d %s; want %d %s", name, code, got, want, msg)
		}
	}
	set := func(k, v string) func(map[string]any) { return func(a map[string]any) { a[k] = v } }
	as("an admin enables a capability for a project", 403, nil, "in-git", set(enabledKey, "cache,database"), onlyBrokerChooses)
	as("an admin turns one off", 403, nil, "in-git", func(a map[string]any) { delete(a, enabledKey) }, onlyBrokerChooses)
	as("an admin turns the counter back", 403, nil, "in-git", set(revisionKey, "1"), onlyBrokerChooses)
	as("an admin enables one for a root's project", 403, nil, "acme", set(enabledKey, "database"), onlyBrokerChooses)
	as("an admin approves a host for a project", 403, nil, "in-git", set(hostsKey, host+",EgressPolicy/pay/b.example.com"), onlyBrokerChooses)
	as("an admin takes an approval away", 403, nil, "in-git", func(a map[string]any) { delete(a, hostsKey) }, onlyBrokerChooses)
	as("an admin approves one for a root's project", 403, nil, "acme", set(hostsKey, host), onlyBrokerChooses)
	as("an admin approves a path for a project", 403, nil, "in-git", set(pathsKey, path+",Workload/web/jobs cluster-token"), onlyBrokerChooses)
	as("an admin takes a path away", 403, nil, "in-git", func(a map[string]any) { delete(a, pathsKey) }, onlyBrokerChooses)
	as("an admin approves a path for a root's project", 403, nil, "acme", set(pathsKey, path), onlyBrokerChooses)
	as("an admin lets a caller in", 403, nil, "in-git", set(accessKey, access+",App/pay/other/web 1767323045 *"), onlyBrokerChooses)
	as("an admin takes a caller away", 403, nil, "in-git", func(a map[string]any) { delete(a, accessKey) }, onlyBrokerChooses)
	as("an admin lets one in for a root's project", 403, nil, "acme", set(accessKey, access), onlyBrokerChooses)
	as("an admin stops an app of a project", 403, nil, "by-hand", set(stopsKey, stop), onlyBrokerChooses)
	as("an admin lifts a stop", 403, nil, "in-git", func(a map[string]any) { delete(a, stopsKey) }, onlyBrokerChooses)
	as("an admin turns the counter of the stops back", 403, nil, "in-git", set(stopsRevisionKey, "1"), onlyBrokerChooses)
	as("an admin gives an app a share", 403, nil, "by-hand", set(sharesKey, share), onlyBrokerChooses)
	as("an admin raises a share", 403, nil, "in-git", set(sharesKey, "Agent/helper/9.00"), onlyBrokerChooses)
	as("an admin takes the shares away", 403, nil, "in-git", func(a map[string]any) { delete(a, sharesKey) }, onlyBrokerChooses)
	as("an admin changes another annotation", 200, nil, "in-git", set("example.com/x", "y"), "")
	// KRO's account, with the rights it has on a Namespace.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "test-kro"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"}},
	})
	kro := asKRO
	as("KRO writes the choices on a root's namespace", 200, &kro, "acme", set(enabledKey, "database"), "")
	as("KRO writes the approved hosts on a root's namespace", 200, &kro, "acme", set(hostsKey, host), "")
	as("KRO writes the approved paths on a root's namespace", 200, &kro, "acme", set(pathsKey, path), "")
	as("KRO writes the approved callers on a root's namespace", 200, &kro, "acme", set(accessKey, access), "")
	as("KRO writes them on a project's claimed in Git, too", 403, &kro, "in-git", set(hostsKey, ""), onlyBrokerChooses)
	as("KRO writes them on a project's claimed in Git", 403, &kro, "in-git", set(enabledKey, "cache"), onlyBrokerChooses)
	as("KRO writes the stops on a root's namespace", 200, &kro, "acme", set(stopsKey, stop), "")
	as("KRO lifts one on a project's claimed in Git", 403, &kro, "in-git", set(stopsKey, ""), onlyBrokerChooses)
	as("KRO writes the model shares on a root's namespace", 200, &kro, "acme", set(sharesKey, share), "")
	as("KRO writes them on a project's claimed in Git, too", 403, &kro, "in-git", set(sharesKey, ""), onlyBrokerChooses)
	as("KRO writes the counter of the stops", 403, &kro, "acme", set(stopsRevisionKey, "1"), onlyBrokerChooses)
	as("KRO writes the counter", 403, &kro, "acme", set(revisionKey, "1"), onlyBrokerChooses)

	expect("the broker creates a Namespace", 403, "POST", "/api/v1/namespaces", namespace("new", nil, nil), "", "")
	expect("the broker deletes a Namespace", 403, "DELETE", ns("by-hand"), nil, "", "")
	expect("the broker reads kube-system", 200, "GET", ns("kube-system"), nil, "", "")
	// A released root's namespace, to report DELETED once it is gone. The
	// patch of a Namespace returned it already.
	expect("the broker reads another namespace", 200, "GET", ns("by-hand"), nil, "", "")

	// At a release, the RoleBindings that give people access in a root's
	// namespace, the
	// writes identity grant of a root, and the project agent, and nothing
	// else of those kinds.
	binding := func(nsName, name string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": map[string]any{"name": name, "namespace": nsName},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "view"},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "x"}},
		}
	}
	role := func(name string, labels map[string]any) map[string]any {
		md := map[string]any{"name": name}
		if labels != nil {
			md["labels"] = labels
		}
		return map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": md}
	}
	const identity = "console.holos.run/aggregate-to-delegated-writes-identity"
	s.create(binding("acme", "acme-owners"))
	s.create(binding("acme", "acme-editors"))
	s.create(binding("acme", "other-editors"))
	s.create(binding("acme", "acme-viewers"))
	s.create(binding("acme", "acme-guests"))
	for _, n := range []string{"owners", "editors", "viewers"} {
		s.create(binding("acme", "acme-"+n+"-holos-api"))
		s.create(binding("acme", "acme-"+n+"-telemetry"))
	}
	s.create(binding("acme", "acme-delegated-writes"))
	s.create(binding("by-hand", "by-hand-owners"))
	s.create(role("project-root-acme-writes-identity", map[string]any{identity: "true"}))
	s.create(role("project-root-other-writes-identity", nil))
	s.create(role("someone-elses", map[string]any{identity: "true"}))
	rbs := func(nsName string) string {
		return "/apis/rbac.authorization.k8s.io/v1/namespaces/" + nsName + "/rolebindings/"
	}
	crs := "/apis/rbac.authorization.k8s.io/v1/clusterroles/"
	waitFor(t, "holos-broker-release-deletes to hold", func() bool {
		code, _ := impersonate(t, s, tok, "DELETE", rbs("acme")+"acme-delegated-writes?dryRun=All", nil, nil, "")
		return code == 403
	})
	expect("the broker deletes another RoleBinding of a root's namespace", 403, "DELETE", rbs("acme")+"acme-delegated-writes", nil, "", "give people access")
	expect("the broker deletes the owners' RoleBinding of a namespace with no root", 403, "DELETE", rbs("by-hand")+"by-hand-owners", nil, "", "")
	expect("the broker deletes the owners' RoleBinding of a root's namespace", 200, "DELETE", rbs("acme")+"acme-owners", nil, "", "")
	expect("the broker deletes the editors' RoleBinding of a root's namespace", 200, "DELETE", rbs("acme")+"acme-editors", nil, "", "")
	for _, n := range []string{"owners", "editors", "viewers"} {
		expect("the broker deletes the Holos API's RoleBinding of the "+n+" of a root's namespace", 200, "DELETE", rbs("acme")+"acme-"+n+"-holos-api", nil, "", "")
		expect("the broker deletes the telemetry's RoleBinding of the "+n+" of a root's namespace", 200, "DELETE", rbs("acme")+"acme-"+n+"-telemetry", nil, "", "")
	}
	expect("the broker deletes the viewers' RoleBinding of a root's namespace", 200, "DELETE", rbs("acme")+"acme-viewers", nil, "", "")
	expect("the broker deletes a RoleBinding no root renders", 403, "DELETE", rbs("acme")+"acme-guests", nil, "", "give people access")
	expect("the broker deletes a RoleBinding named for another project's editors", 403, "DELETE", rbs("acme")+"other-editors", nil, "", "give people access")
	expect("the broker lists the RoleBindings of a root's namespace", 200, "GET", strings.TrimSuffix(rbs("acme"), "/"), nil, "", "")
	expect("the broker lists the RoleBindings of a namespace with no root", 403, "GET", strings.TrimSuffix(rbs("by-hand"), "/"), nil, "", "")

	// Once the namespace is labelled as released, the ones people made by
	// hand too, and none of the workloads' or the platform's.
	of := func(name, role string, subjects ...any) string {
		b := binding("acme", name)
		b["roleRef"].(map[string]any)["name"] = role
		b["subjects"] = subjects
		s.create(b)
		return rbs("acme") + name
	}
	subject := func(kind, namespace, name string) any {
		m := map[string]any{"kind": kind, "name": name}
		if kind == "ServiceAccount" {
			m["namespace"] = namespace
		} else {
			m["apiGroup"] = "rbac.authorization.k8s.io"
		}
		return m
	}
	person, web := subject("User", "", "oidc:joe@example.com"), subject("ServiceAccount", "acme", "web")
	byHand := []string{
		of("hand-person", "admin", person),
		of("hand-group", "view", subject("Group", "", "oidc:/projects/other/roles/owner")),
		of("hand-other-project", "edit", subject("ServiceAccount", "other", "ci")),
		of("hand-mixed", "view", web, person),
	}
	kept := []string{
		of("workload", "view", web),
		of("workloads", "view", subject("Group", "", "system:serviceaccounts:acme")),
		of("workload-as-user", "view", subject("User", "", "system:serviceaccount:acme:web")),
		of("contracts", "delegated-writes-contracts", subject("ServiceAccount", "seabank-authenticator", "delegated-writes")),
		rbs("acme") + "acme-holos-broker-seed",
	}
	for _, p := range append(slices.Clone(byHand), kept...) {
		expect("the broker deletes "+p+" before the release", 403, "DELETE", p, nil, "", "give people access")
	}
	admin("KRO labels the namespace as released", 200, "acme", map[string]any{releasedLabel: "true"}, "")
	waitFor(t, "holos-broker-release-deletes to see the label", func() bool {
		code, _ := impersonate(t, s, tok, "DELETE", byHand[0]+"?dryRun=All", nil, nil, "")
		return code == 200
	})
	for _, p := range kept {
		expect("the broker deletes "+p+" of a released project", 403, "DELETE", p, nil, "", "give people access")
	}
	for _, p := range byHand {
		expect("the broker deletes "+p+" of a released project", 200, "DELETE", p, nil, "", "")
	}

	expect("the broker deletes a ClusterRole that is no identity grant", 403, "DELETE", crs+"someone-elses", nil, "", "writes identity grant")
	expect("the broker deletes an identity grant's name without its label", 403, "DELETE", crs+"project-root-other-writes-identity", nil, "", "writes identity grant")
	expect("the broker deletes a root's writes identity grant", 200, "DELETE", crs+"project-root-acme-writes-identity", nil, "", "")

	// The Secret of a deleted project's certificate, and no other there.
	certificate := func(name, of string) string {
		o := secret("istio-ingress", name)
		if of != "" {
			meta(o)["annotations"] = map[string]any{"cert-manager.io/certificate-name": of}
		}
		s.create(o)
		return secrets("istio-ingress") + "/" + name
	}
	demo := certificate("sites-project-demo-tls", "sites-project-demo")
	const onlySites = "only the Secret of a deleted console project's certificate"
	refused := map[string]string{
		"the platform's wildcard":                     certificate("wildcard-tls", "wildcard"),
		"the sites' sign-in host":                     certificate("sites-signin-tls", "sites-signin"),
		"a claim's zone":                              certificate("ingress-project-hello-two-tls", "ingress-project-hello-two"),
		"the sites of a project claimed in git":       certificate("sites-project-hello-two-tls", "sites-project-hello-two"),
		"another Certificate, under a project's name": certificate("sites-project-other-tls", "wildcard"),
		"no Certificate, under a project's name":      certificate("sites-project-by-hand-tls", ""),
	}
	waitFor(t, "holos-broker-sites-secrets to hold", func() bool {
		code, _ := impersonate(t, s, tok, "DELETE", refused["the platform's wildcard"]+"?dryRun=All", nil, nil, "")
		return code == 403
	})
	for name, path := range refused {
		expect("the broker deletes the Secret of "+name, 403, "DELETE", path, nil, "", onlySites)
	}
	expect("the broker reads the Secret of a project's certificate", 403, "GET", demo, nil, "", "")
	expect("the broker lists the Secrets of the ingress Gateway", 403, "GET", secrets("istio-ingress"), nil, "", "")
	expect("the broker deletes every Secret of the ingress Gateway", 403, "DELETE", secrets("istio-ingress"), nil, "", "")
	expect("the broker deletes the Secret of a project's certificate", 200, "DELETE", demo, nil, "", "")
	expect("the broker deletes it again", 404, "DELETE", demo, nil, "", "")
	expect("the broker deletes its provisioning Secret", 404, "DELETE", secrets("holos-broker")+"/holos-broker-provisioning", nil, "", "")

	agents := func(nsName string) string {
		return "/apis/console.holos.run/v1alpha1/namespaces/" + nsName + "/holosagents/"
	}
	expect("the broker deletes the project agent of a root's namespace", 404, "DELETE", agents("acme")+"holos-agent", nil, "", "")
	expect("the broker deletes another HolosAgent there", 403, "DELETE", agents("acme")+"other", nil, "", "")

	// The emergency update: the image of the broker's own StatefulSet, and
	// nothing else of it or of any other workload.
	var sts map[string]any
	for _, o := range committed(t, "holos-broker") {
		if o["kind"] == "StatefulSet" {
			sts = o
		}
	}
	s.create(sts)
	const workloads = "/apis/apps/v1/namespaces/holos-broker/statefulsets"
	image := "ghcr.io/holos-run/holos-broker@sha256:" + strings.Repeat("0f", 32)
	container := func(fields map[string]any) map[string]any {
		c := map[string]any{"name": "broker"}
		for k, v := range fields {
			c[k] = v
		}
		return map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{c}}}}}
	}
	podSpec := func(fields map[string]any) map[string]any {
		return map[string]any{"spec": map[string]any{"template": map[string]any{"spec": fields}}}
	}
	const strategic = "application/strategic-merge-patch+json"
	const onlyImage = "only the image of its own StatefulSet"
	own := workloads + "/holos-broker"
	waitFor(t, "holos-broker-emergency-update to hold", func() bool {
		code, _ := impersonate(t, s, tok, "PATCH", own+"?dryRun=All", map[string]any{"spec": map[string]any{"replicas": 0}}, nil, merge)
		return code == 403
	})
	for name, body := range map[string]map[string]any{
		"its replicas":         {"spec": map[string]any{"replicas": 2}},
		"a label":              {"metadata": map[string]any{"labels": map[string]any{"x": "y"}}},
		"git's pin":            {"metadata": map[string]any{"annotations": map[string]any{"console.holos.run/broker-version": "v0.0.1"}}},
		"a pod annotation":     {"spec": map[string]any{"template": map[string]any{"metadata": map[string]any{"annotations": map[string]any{"x": "y"}}}}},
		"its command":          container(map[string]any{"image": image, "command": []any{"/bin/sh"}}),
		"its arguments":        container(map[string]any{"image": image, "args": []any{"x"}}),
		"its environment":      container(map[string]any{"env": []any{map[string]any{"name": "HOLOS_BROKER_RELEASE_KEY", "value": "x"}}}),
		"its mounts":           container(map[string]any{"volumeMounts": []any{map[string]any{"name": "tmp", "mountPath": "/x"}}}),
		"its security context": container(map[string]any{"securityContext": map[string]any{"readOnlyRootFilesystem": false}}),
		"its pull policy":      container(map[string]any{"imagePullPolicy": "Always"}),
		"its service account":  podSpec(map[string]any{"serviceAccountName": "default"}),
		"the host's network":   podSpec(map[string]any{"hostNetwork": true}),
		"a volume":             podSpec(map[string]any{"volumes": []any{map[string]any{"name": "x", "hostPath": map[string]any{"path": "/"}}}}),
		"a second container":   podSpec(map[string]any{"containers": []any{map[string]any{"name": "x", "image": image}}}),
		"an init container":    podSpec(map[string]any{"initContainers": []any{map[string]any{"name": "x", "image": image}}}),
	} {
		expect("the broker changes "+name, 403, "PATCH", own, body, strategic, onlyImage)
	}
	for _, bad := range []string{
		"ghcr.io/holos-run/holos-broker:latest",
		"ghcr.io/holos-run/holos-broker:0.1@sha256:" + strings.Repeat("0f", 32),
		"ghcr.io/holos-run/holos-broker-x@sha256:" + strings.Repeat("0f", 32),
		"ghcrxio/holos-run/holos-broker@sha256:" + strings.Repeat("0f", 32),
	} {
		expect("the broker sets the image "+bad, 403, "PATCH", own, container(map[string]any{"image": bad}), strategic, "by digest")
	}
	expect("the broker sets its image", 200, "PATCH", own+"?fieldManager=holos-broker-emergency-update", container(map[string]any{"image": image}), strategic, "")
	expect("the broker reads its StatefulSet", 200, "GET", own, nil, "", "")
	// As when git pins the update's own image: the broker lets go of the
	// field, and changes nothing.
	expect("the broker drops its managed fields", 200, "PATCH", own, map[string]any{"metadata": map[string]any{"managedFields": []any{map[string]any{}}}}, merge, "")
	expect("the broker reads another StatefulSet", 403, "GET", workloads+"/other", nil, "", "")
	expect("the broker deletes its StatefulSet", 403, "DELETE", own, nil, "", "")
	expect("the broker scales its StatefulSet", 403, "PATCH", own+"/scale", map[string]any{"spec": map[string]any{"replicas": 0}}, merge, "")
}

// TestHolosBrokerEmergencyUpdateRender checks both sides of the opt-out: a
// cluster that takes the emergency update renders the broker's right to its
// image, the policy that holds it and Argo CD's leave to keep it, and one
// that sets broker.emergencyUpdate false renders none of them, and still
// stamps what git pins.
//
// It needs only cue, as TestProviderInterface does.
func TestHolosBrokerEmergencyUpdateRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(toolsVar) == "1" {
			t.Fatalf("%s=1 but cue is not on PATH", toolsVar)
		}
		t.Skip("cue is not on PATH")
	}
	const name = "holos-broker-emergency-update"
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("emergencyUpdate=%t", on), func(t *testing.T) {
			t.Parallel()
			dir := module(t, map[string]string{"emergency_update_case.cue": fmt.Sprintf("package holos\n\nclusters: marina: broker: emergencyUpdate: %t\n", on)})
			export := func(expr, pkg string, into any) {
				t.Helper()
				out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", expr, pkg, "--out", "json")
				if err != nil {
					t.Fatalf("cue export %s: %v:\n%s", expr, err, out)
				}
				if err := json.Unmarshal([]byte(out), into); err != nil {
					t.Fatalf("%s: %v:\n%s", expr, err, out)
				}
			}
			var objects map[string]map[string]any
			export("holos.spec.tasks.resources.resources", "./components/holos-broker", &objects)
			for _, kind := range []string{"Role", "RoleBinding", "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
				if _, ok := objects[kind][name]; ok != on {
					t.Errorf("%s %s rendered: %t, want %t", kind, name, ok, on)
				}
			}
			for role, o := range objects["Role"] {
				if role != name && strings.Contains(fmt.Sprint(o), "statefulsets") {
					t.Errorf("Role %s names StatefulSets", role)
				}
			}
			if v, _ := field(objects["StatefulSet"]["holos-broker"], "metadata", "annotations", "console.holos.run/broker-version").(string); !strings.HasPrefix(v, "v") {
				t.Errorf("the StatefulSet's annotation of git's version is %q", v)
			}
			var ignore []map[string]any
			export("holos.spec.tasks.resources.resources.Application[\"holos-broker\"].spec.ignoreDifferences", "./components/argocd-apps", &ignore)
			if got := strings.Contains(fmt.Sprint(ignore), name); got != on || !strings.Contains(fmt.Sprint(ignore), "holos-broker-provisioning") {
				t.Errorf("the Application ignores %v", ignore)
			}
		})
	}
}

// TestHolosBrokerPublishRuleRender checks the platform's own rule of what the
// broker sends to the console: a cluster that sets broker.publishRule gives
// it to the broker as written, one that does not renders no such variable,
// and one whose broker does not read it yet, before 0.16.0, is refused.
//
// It needs only cue, as TestProviderInterface does.
func TestHolosBrokerPublishRuleRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(toolsVar) == "1" {
			t.Fatalf("%s=1 but cue is not on PATH", toolsVar)
		}
		t.Skip("cue is not on PATH")
	}
	const variable, rule = "HOLOS_BROKER_PUBLISH_RULE", `!("pending_members" in fields)`
	set := fmt.Sprintf("package holos\n\nclusters: marina: broker: publishRule: #\"%s\"#\n", rule)
	site := func(dir string) (map[string]string, string, error) {
		out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", "HolosBroker.site", "./components/holos-broker", "--out", "json")
		env := map[string]string{}
		if err == nil {
			err = json.Unmarshal([]byte(out), &env)
		}
		return env, out, err
	}
	t.Run("set", func(t *testing.T) {
		t.Parallel()
		env, out, err := site(module(t, map[string]string{"publish_rule_case.cue": set}))
		if err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		if env[variable] != rule {
			t.Errorf("%s is %q, want %q", variable, env[variable], rule)
		}
	})
	t.Run("not set", func(t *testing.T) {
		t.Parallel()
		env, out, err := site(module(t, nil))
		if err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		if v, ok := env[variable]; ok {
			t.Errorf("%s is %q, want it left out", variable, v)
		}
	})
	t.Run("a broker that does not read it", func(t *testing.T) {
		t.Parallel()
		pins, err := os.ReadFile("../pins/marina.cue")
		if err != nil {
			t.Fatal(err)
		}
		pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
		if !pin.Match(pins) {
			t.Fatal("pins/marina.cue has no pin of the broker")
		}
		_, out, err := site(module(t, map[string]string{
			"publish_rule_case.cue": set,
			"pins/marina.cue":       string(pin.ReplaceAll(pins, []byte(`${1}"0.15.0"`))),
		}))
		if message := "marina sets broker.publishRule but runs holos-broker 0.15.0"; err == nil || !strings.Contains(out, message) {
			t.Errorf("err %v, want it refused with %q:\n%s", err, message, out)
		}
	})
}

// TestHolosBrokerCapabilitiesRender: the broker reads what the cluster offers
// its projects, and names the cluster's connector, only where the cluster
// runs the Holos API and the broker reports it; and a connector the broker
// would refuse, and not start with, does not render.
func TestHolosBrokerCapabilitiesRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(toolsVar) == "1" {
			t.Fatalf("%s=1 but cue is not on PATH", toolsVar)
		}
		t.Skip("cue is not on PATH")
	}
	pins, err := os.ReadFile("../pins/marina.cue")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
	if !pin.Match(pins) {
		t.Fatal("pins/marina.cue has no pin of the broker")
	}
	const uri, reachable = "HOLOS_BROKER_CONNECTOR_URL", "HOLOS_BROKER_CONNECTOR_CLOUD_REACHABLE"
	type render struct {
		Enabled bool
		Env     map[string]string
	}
	for name, tc := range map[string]struct {
		cluster, broker, connector string
		want                       map[string]string
		refused                    bool
	}{
		"the Holos API's own address": {cluster: "marina", broker: "0.20.0", want: map[string]string{uri: "https://holos-api.marina.aavis.dev/mcp", reachable: "true"}},
		"another address": {cluster: "marina", broker: "0.20.0", connector: `url: "https://holos.example.com:8443/api/mcp"`,
			want: map[string]string{uri: "https://holos.example.com:8443/api/mcp", reachable: "true"}},
		"a broker that does not report it": {cluster: "marina", broker: "0.19.0"},
		"not https":                        {cluster: "marina", broker: "0.20.0", connector: `url: "http://holos.example.com/mcp"`, refused: true},
		"an IP address":                    {cluster: "marina", broker: "0.20.0", connector: `url: "https://192.0.2.1/mcp"`, refused: true},
		"a query":                          {cluster: "marina", broker: "0.20.0", connector: `url: "https://holos.example.com/mcp?a=b"`, refused: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"pins/marina.cue": string(pin.ReplaceAll(pins, []byte(`${1}"`+tc.broker+`"`)))}
			if tc.connector != "" {
				files["connector_case.cue"] = "package holos\n\nclusters: marina: broker: connector: " + tc.connector + "\n"
			}
			out, err := run(module(t, files), "cue", "export", "-t", "clusterName="+tc.cluster, "-e",
				`{enabled: HolosBroker.capabilities.enabled, env: HolosBroker.site}`, "./components/holos-broker", "--out", "json")
			if tc.refused {
				if err == nil || !strings.Contains(out, "connector.url") {
					t.Errorf("err %v, want connector.url refused:\n%s", err, out)
				}
				return
			}
			var got render
			if err == nil {
				err = json.Unmarshal([]byte(out), &got)
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			if got.Enabled != (tc.want != nil) || got.Env[uri] != tc.want[uri] || got.Env[reachable] != tc.want[reachable] {
				t.Errorf("got %+v, want %v", got, tc.want)
			}
		})
	}
}

// TestHolosBrokerHostListsRender: the broker gets the hosts that no owner can
// approve, in the patterns that the policy outside-hosts has, and a broker that
// takes no approvals gets nothing.
func TestHolosBrokerHostListsRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		t.Skip("no cue on PATH")
	}
	read := func(path string) string {
		b, err := os.ReadFile(filepath.Join("..", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	pins, clusters := read("pins/marina.cue"), read("clusters.cue")
	pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
	at := marinaHosts.FindStringSubmatchIndex(clusters)
	if !pin.MatchString(pins) || at == nil {
		t.Fatal("marina has no pin of the broker, or no outsideHosts")
	}
	clusters = clusters[:at[2]] + outsideHostsLists + clusters[at[3]:]
	for version, enabled := range map[string]bool{"0.28.0": false, "0.29.0": true} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			dir := module(t, map[string]string{"clusters.cue": clusters, "pins/marina.cue": pin.ReplaceAllString(pins, `${1}"`+version+`"`)})
			export := func(component, expr string, into any) {
				t.Helper()
				out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", expr, component, "--out", "json")
				if err == nil {
					err = json.Unmarshal([]byte(out), into)
				}
				if err != nil {
					t.Fatalf("%v:\n%s", err, out)
				}
			}
			var objects map[string]map[string]any
			export("./components/holos-broker", "holos.spec.tasks.resources.resources", &objects)
			pod := fmt.Sprint(objects["StatefulSet"]["holos-broker"])
			for _, s := range []string{"HOLOS_BROKER_HOST_LISTS_FILE", "configMap:map[name:holos-broker-host-lists]", "mountPath:/etc/holos-broker/host-lists"} {
				if strings.Contains(pod, s) != enabled {
					t.Errorf("the pod has %s: %t, want %t", s, !enabled, enabled)
				}
			}
			data, _ := field(objects["ConfigMap"]["holos-broker-host-lists"], "data", "hosts.json").(string)
			if !enabled {
				if data != "" {
					t.Errorf("rendered %s", data)
				}
				return
			}
			var got struct {
				Kinds                             []string
				InCluster, ModelProviders, Denied string
				Projects                          map[string]string
			}
			if err := json.Unmarshal([]byte(data), &got); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			if !slices.Contains(got.Kinds, "Pod") || !slices.Contains(got.Kinds, "EgressPolicy") || slices.Contains(got.Kinds, "ModelConfig") {
				t.Errorf("the kinds are %q", got.Kinds)
			}
			if got.Denied != `^([-*a-z0-9_.]*bad[.]example[.]com)$` || len(got.Projects) != 1 || got.Projects["acme"] != `^(no[.]example[.]com)$` {
				t.Errorf("denies %q and %q", got.Denied, got.Projects)
			}
			var policy string
			export("./components/outside-hosts", `json.Marshal(OutsideHosts.policies.ValidatingAdmissionPolicy["outside-hosts"].spec.variables)`, &policy)
			for _, p := range []string{got.InCluster, got.ModelProviders, got.Denied, got.Projects["acme"]} {
				if p == "" || !strings.Contains(policy, p) {
					t.Errorf("the policy does not have the pattern %q", p)
				}
			}
		})
	}
}

// TestHolosBrokerLimitsRender: the broker gets the default, the maximum and the
// room for a restore of each limit, and may read the one quota that holds them
// in each project. A broker that takes no raise gets nothing.
func TestHolosBrokerLimitsRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		t.Skip("no cue on PATH")
	}
	pins, err := os.ReadFile("../pins/marina.cue")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
	if !pin.Match(pins) {
		t.Fatal("marina has no pin of the broker")
	}
	for version, enabled := range map[string]bool{"0.29.0": false, "0.30.0": true} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			dir := module(t, map[string]string{"pins/marina.cue": pin.ReplaceAllString(string(pins), `${1}"`+version+`"`)})
			out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", "holos.spec.tasks.resources.resources", "./components/holos-broker", "--out", "json")
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			var objects map[string]map[string]any
			if err := json.Unmarshal([]byte(out), &objects); err != nil {
				t.Fatal(err)
			}
			pod := fmt.Sprint(objects["StatefulSet"]["holos-broker"])
			for _, s := range []string{"HOLOS_BROKER_LIMITS_FILE value:/etc/holos-broker/limits/limits.json", "configMap:map[name:holos-broker-limits]", "mountPath:/etc/holos-broker/limits "} {
				if strings.Contains(pod, s) != enabled {
					t.Errorf("the pod has %s: %t, want %t", s, !enabled, enabled)
				}
			}
			data, _ := field(objects["ConfigMap"]["holos-broker-limits"], "data", "limits.json").(string)
			role := objects["ClusterRole"]["holos-broker-project-quotas"]
			if !enabled {
				if data != "" || role != nil {
					t.Errorf("rendered %s and %v", data, role)
				}
				return
			}
			var got struct {
				Quota   string
				Figures map[string]map[string]string
			}
			if err := json.Unmarshal([]byte(data), &got); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			if got.Quota != claimQuotaName || !slices.Equal(slices.Sorted(maps.Keys(got.Figures)), figuresOn("marina")) {
				t.Errorf("the file names the quota %s and %q", got.Quota, slices.Sorted(maps.Keys(got.Figures)))
			}
			// The room on top is for a restore and for a waypoint.
			for f, want := range map[string]map[string]string{
				"requests.cpu":  {"default": "2", "maximum": "4", "restore": "700m"},
				"limits.memory": {"default": "8Gi", "maximum": "24Gi", "restore": "4Gi"},
				"count/bucketclaims.objectstorage.k8s.io": {"default": "5", "maximum": "20"},
			} {
				if !maps.Equal(got.Figures[f], want) {
					t.Errorf("%s is %v, want %v", f, got.Figures[f], want)
				}
			}
			if want := "[map[apiGroups:[] resourceNames:[" + claimQuotaName + "] resources:[resourcequotas] verbs:[get list watch]]]"; fmt.Sprint(field(role, "rules")) != want {
				t.Errorf("the role is %v, want %s", field(role, "rules"), want)
			}
		})
	}
}

// TestHolosBrokerModelBudgetsRender: the broker gets what each project may spend on
// models in a day, and the address of a project's dashboard. A broker from before it
// reported a budget gets nothing.
func TestHolosBrokerModelBudgetsRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		t.Skip("no cue on PATH")
	}
	pins, err := os.ReadFile("../pins/marina.cue")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
	if !pin.Match(pins) {
		t.Fatal("marina has no pin of the broker")
	}
	for version, enabled := range map[string]bool{"0.35.0": false, "0.36.0": true} {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			dir := module(t, map[string]string{"pins/marina.cue": pin.ReplaceAllString(string(pins), `${1}"`+version+`"`)})
			out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", "holos.spec.tasks.resources.resources", "./components/holos-broker", "--out", "json")
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			var objects map[string]map[string]any
			if err := json.Unmarshal([]byte(out), &objects); err != nil {
				t.Fatal(err)
			}
			pod := fmt.Sprint(objects["StatefulSet"]["holos-broker"])
			for _, s := range []string{"HOLOS_BROKER_MODEL_BUDGETS_FILE value:/etc/holos-broker/model-budgets/budgets.json", "configMap:map[name:holos-broker-model-budgets]", "mountPath:/etc/holos-broker/model-budgets "} {
				if strings.Contains(pod, s) != enabled {
					t.Errorf("the pod has %s: %t, want %t", s, !enabled, enabled)
				}
			}
			data, _ := field(objects["ConfigMap"]["holos-broker-model-budgets"], "data", "budgets.json").(string)
			if !enabled {
				if data != "" {
					t.Errorf("rendered %s", data)
				}
				return
			}
			var got struct {
				Projects  map[string]float64
				Dashboard string
			}
			if err := json.Unmarshal([]byte(data), &got); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			if len(got.Projects) == 0 {
				t.Error("the file has no project")
			}
			for p, dollars := range got.Projects {
				if dollars <= 0 {
					t.Errorf("the budget of %s is %v", p, dollars)
				}
			}
			if !strings.HasPrefix(got.Dashboard, "https://") || !strings.HasSuffix(got.Dashboard, "/projects/{project}/dashboards/project") {
				t.Errorf("the dashboard is %q", got.Dashboard)
			}
		})
	}
}

// TestHolosBrokerStopsRender: the broker gets the kinds that something on the
// cluster obeys a stop of, and the platform team's list of stops in Git, which is
// there also when it is empty. A stop in Git that nothing obeys fails the render,
// and a broker that takes no stops gets nothing.
func TestHolosBrokerStopsRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		t.Skip("no cue on PATH")
	}
	pins, err := os.ReadFile("../pins/marina.cue")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
	if !pin.Match(pins) {
		t.Fatal("marina has no pin of the broker")
	}
	// kagent obeys stops of agents by its own pin.
	kagent := regexp.MustCompile(`(?m)^\t\tstops: +true\n`)
	if len(kagent.FindAll(pins, -1)) != 1 {
		t.Fatal("marina does not pin a kagent that obeys stops")
	}
	// What the platform team stopped in Git is not part of the cases.
	clusters, err := os.ReadFile("../clusters.cue")
	if err != nil {
		t.Fatal(err)
	}
	stopped := regexp.MustCompile(`(?ms)^\tstops: projects: "?[a-z0-9-]+"?: \[(\{[^\n]*\n|\n.*?^\t\]\n)`)
	const (
		who    = `person: "ann", reason: "It costs \"too\" much.", time: "2026-12-25T18:00:00Z"`
		agent  = `clusters: marina: stops: projects: shop: [{kind: "Agent", name: "answers", ` + who + `}]` + "\n"
		all    = `clusters: marina: stops: projects: tax: [{kind: "Project", name: "tax", ` + who + `}]` + "\n"
		others = `clusters: marina: stops: projects: tax: [{kind: "Project", name: "shop", ` + who + `}]` + "\n"
		email  = `clusters: marina: stops: projects: tax: [{kind: "Agent", name: "a", person: "ann@example.com", reason: "x", time: "2026-12-25T18:00:00Z"}]` + "\n"
		obeys  = "for K in [\"Agent\", \"Workload\"] {Stops: kinds: (K): true}\n"
		none   = "clusters: marina: stops: projects: {}\n"
		answer = `{"projects":{"shop":[{"kind":"Agent","name":"answers","person":"ann","reason":"It costs \"too\" much.","time":"2026-12-25T18:00:00Z"}],"tax":[{"kind":"Project","name":"tax","person":"ann","reason":"It costs \"too\" much.","time":"2026-12-25T18:00:00Z"}]}}`
	)
	for _, tc := range []struct {
		name, broker, site, kinds, list, err string
		kagent                               bool
	}{
		{name: "an older broker", broker: "0.31.0", site: none, list: `{"projects":{}}`},
		{name: "no stop", broker: "0.32.0", site: none, list: `{"projects":{}}`},
		{name: "a broker that takes shares", broker: "0.33.0", site: none, list: `{"projects":{}}`},
		{name: "stops", broker: "0.32.0", site: obeys + agent + all, kinds: "Agent,Workload", list: answer},
		{name: "a kagent that obeys", broker: "0.32.0", site: agent + all, kinds: "Agent", list: answer, kagent: true},
		{name: "a stop that nothing obeys", broker: "0.32.0", site: agent, err: "nothing on it obeys that stop"},
		{name: "a stop of everything that nothing obeys", broker: "0.32.0", site: all, err: "nothing on it obeys that stop"},
		{name: "stops with an older broker", broker: "0.31.0", site: obeys + agent + all, list: answer},
		{name: "a day that does not exist", broker: "0.32.0", site: obeys + strings.Replace(agent, "12-25", "02-30", 1), err: "invalid time"},
		{name: "a stop of everything in another project", broker: "0.32.0", site: obeys + others, err: "conflicting values"},
		{name: "an email", broker: "0.32.0", site: obeys + email, err: "out of bound"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			marina := pin.ReplaceAllString(string(pins), `${1}"`+tc.broker+`"`)
			if !tc.kagent {
				marina = kagent.ReplaceAllString(marina, "")
			}
			dir := module(t, map[string]string{
				"clusters.cue":    stopped.ReplaceAllString(string(clusters), ""),
				"pins/marina.cue": marina,
				"stops_case.cue":  "package holos\n\n" + tc.site,
			})
			out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", "holos.spec.tasks", "./components/holos-broker", "--out", "json")
			if tc.err != "" {
				if err == nil || !strings.Contains(fmt.Sprint(err)+out, tc.err) {
					t.Fatalf("got %v, want %q:\n%s", err, tc.err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			var tasks struct {
				Resources struct {
					Resources map[string]map[string]any
				}
			}
			if err := json.Unmarshal([]byte(out), &tasks); err != nil {
				t.Fatal(err)
			}
			objects := tasks.Resources.Resources
			pod := fmt.Sprint(objects["StatefulSet"]["holos-broker"])
			enabled := tc.broker != "0.31.0"
			for _, s := range []string{"name:HOLOS_BROKER_STOPS_FILE value:/etc/holos-broker/stops/stops.json", "name:HOLOS_BROKER_STOP_KINDS value:" + tc.kinds + "]", "configMap:map[name:holos-stops]", "mountPath:/etc/holos-broker/stops "} {
				if strings.Contains(pod, s) != enabled {
					t.Errorf("the pod has %s: %t, want %t", s, !enabled, enabled)
				}
			}
			// The gateway knows the names of both kinds, by caller-lookup.
			if shares := strings.Contains(pod, "name:HOLOS_BROKER_MODEL_SHARE_KINDS value:Agent,Workload]"); shares != (tc.broker == "0.33.0") {
				t.Errorf("the pod has the kinds of the model shares: %t", shares)
			}
			for _, p := range []string{"holos-broker-namespace-label", "holos-broker-enabled-capabilities"} {
				// An older pin does not open the list, or the shares, to others.
				if !strings.Contains(fmt.Sprint(objects["ValidatingAdmissionPolicy"][p]), "holos.run/model-shares") {
					t.Errorf("the policy %s does not name the annotation of the shares", p)
				}
				if !strings.Contains(fmt.Sprint(objects["ValidatingAdmissionPolicy"][p]), "holos.run/stops") {
					t.Errorf("the policy %s does not name the annotation", p)
				}
			}
			// The controller that obeys reads both lists, and nobody else gets the right.
			for _, kind := range []string{"ClusterRoleBinding", "RoleBinding"} {
				if got := strings.Contains(fmt.Sprint(field(objects[kind]["holos-stops-reader"], "subjects")), "name:kagent-controller namespace:kagent"); got != tc.kagent {
					t.Errorf("a %s lets kagent read the stops: %t, want %t", kind, got, tc.kagent)
				}
			}
			data, _ := field(objects["ConfigMap"]["holos-stops"], "data", "stops.json").(string)
			var got, want any
			if err := errors.Join(json.Unmarshal([]byte(data), &got), json.Unmarshal([]byte(tc.list), &want)); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the list is %s, want %s", data, tc.list)
			}
		})
	}
}

// TestHolosBrokerGitProjectsRender: the broker gets the claims of its own
// cluster with their members, or only the word that the platform withholds
// them, and a broker that does not report them gets nothing.
func TestHolosBrokerGitProjectsRender(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(toolsVar) == "1" {
			t.Fatalf("%s=1 but cue is not on PATH", toolsVar)
		}
		t.Skip("cue is not on PATH")
	}
	pins, err := os.ReadFile("../pins/marina.cue")
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(holosBroker: \{\s+version: )"[^"]+"`)
	if !pin.Match(pins) {
		t.Fatal("pins/marina.cue has no pin of the broker")
	}
	const (
		variable = "HOLOS_BROKER_GIT_PROJECTS_FILE"
		name     = "holos-broker-git-projects"
		claims   = `package projects

projects: "render-case": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	displayName: "Render case"
	description: "Says \"so\"."
	owners: {"carol@bank.internal": _, "alice@bank.internal": _}
	viewers: "bob@bank.internal": _
}
projects: "render-elsewhere": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "alice@bank.internal": _
}
`
	)
	for _, tc := range []struct {
		name, broker, site string
		withheld, enabled  bool
	}{
		{name: "reported", broker: "0.22.0", enabled: true},
		{name: "withheld", broker: "0.22.0", site: "package holos\n\nclusters: marina: broker: reportGitProjects: false\n", withheld: true, enabled: true},
		{name: "a broker that does not report them", broker: "0.21.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{
				"pins/marina.cue":          string(pin.ReplaceAll(pins, []byte(`${1}"`+tc.broker+`"`))),
				"projects/render_case.cue": claims,
			}
			if tc.site != "" {
				files["git_projects_case.cue"] = tc.site
			}
			out, err := run(module(t, files), "cue", "export", "-t", "clusterName=marina", "-e", "holos.spec.tasks.resources.resources", "./components/holos-broker", "--out", "json")
			var objects map[string]map[string]any
			if err == nil {
				err = json.Unmarshal([]byte(out), &objects)
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			pod := fmt.Sprint(objects["StatefulSet"]["holos-broker"])
			if strings.Contains(pod, variable) != tc.enabled || strings.Contains(pod, "configMap:map[name:"+name+"]") != tc.enabled || strings.Contains(pod, "mountPath:/etc/holos-broker/git-projects") != tc.enabled {
				t.Errorf("the pod, want the file %t: %s", tc.enabled, pod)
			}
			data, _ := field(objects["ConfigMap"][name], "data", "projects.json").(string)
			if !tc.enabled {
				if _, ok := objects["ConfigMap"][name]; ok {
					t.Errorf("rendered %s", data)
				}
				return
			}
			var got struct {
				Withheld bool
				Projects []struct {
					ID, DisplayName, Description string
					Owners, Editors, Viewers     []string
				}
			}
			if err := json.Unmarshal([]byte(data), &got); err != nil {
				t.Fatalf("%v: %s", err, data)
			}
			if tc.withheld {
				if !got.Withheld || got.Projects != nil || strings.Contains(data, "@") {
					t.Errorf("got %s, want only that they are withheld", data)
				}
				return
			}
			found := false
			for _, p := range got.Projects {
				if p.ID == "render-elsewhere" {
					t.Error("reports a claim of another cluster")
				}
				if p.ID == "render-case" {
					found = true
					if want := `{render-case Render case Says "so". [alice@bank.internal carol@bank.internal] [] [bob@bank.internal]}`; fmt.Sprint(p) != want {
						t.Errorf("got %v, want %s", p, want)
					}
				}
			}
			if !found || got.Withheld {
				t.Errorf("got %s", data)
			}
		})
	}
}
