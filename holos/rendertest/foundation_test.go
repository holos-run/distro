package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The tests here hold the example cluster's render to the rules of the
// foundation that no other test reads.

// exampleComponent is the objects of a component of the example cluster.
func exampleComponent(t *testing.T, name string) []map[string]any {
	t.Helper()
	return decodeAll(t, filepath.Join("..", "deploy", "clusters", exampleCluster, "components", name))
}

// TestPrivateCA checks the root of the example cluster and the policies of what
// it signs (components/private-ca):
//
//   - the root vouches for the cluster's own names alone, and for no address;
//   - only the root's policy lets a request ask for a CA, and only
//     cert-manager's service account may use it or any other of the platform's;
//   - deny-all applies to every request, from anyone, and allows none;
//   - every other policy is for one namespace and one issuer, and its wildcard
//     names are compared exactly, since approver-policy reads a * as a pattern.
func TestPrivateCA(t *testing.T) {
	objects := exampleComponent(t, "private-ca")

	root := findKind(t, objects, "Certificate", "private-ca-root")
	constraints := tdig(root, "spec", "nameConstraints")
	if tdig(constraints, "critical") != true {
		t.Error("the root's name constraints are not critical, so a client may pass over them")
	}
	if got, want := strs(tdig(constraints, "permitted", "dnsDomains")), []string{exampleDomain, "svc", "svc.cluster.local"}; !slices.Equal(got, want) {
		t.Errorf("the root may vouch for the names of %v, want %v", got, want)
	}
	if got, want := strs(tdig(constraints, "excluded", "ipRanges")), []string{"0.0.0.0/0", "::/0"}; !slices.Equal(got, want) {
		t.Errorf("the root vouches for no address of %v, want of %v", got, want)
	}

	// Without it a request that no other policy is for is never denied, and waits.
	findKind(t, objects, "CertificateRequestPolicy", "deny-all")
	var platform []string
	for _, o := range objects {
		if o["kind"] != "CertificateRequestPolicy" {
			continue
		}
		name := tstr(meta(o)["name"])
		allowed, selector := tdig(o, "spec", "allowed"), tdig(o, "spec", "selector")
		if name == "deny-all" {
			names := tdig(allowed, "dnsNames")
			if m, _ := allowed.(map[string]any); len(m) != 1 || tdig(names, "required") != true || len(strs(tdig(names, "values"))) != 0 {
				t.Errorf("deny-all allows %v, want a DNS name required and none allowed", allowed)
			}
			s, _ := selector.(map[string]any)
			if issuer, ok := s["issuerRef"].(map[string]any); !ok || len(issuer) != 0 || len(s) != 1 {
				t.Errorf("deny-all applies to %v, want to every issuer in every namespace", selector)
			}
			continue
		}
		platform = append(platform, name)
		if isCA := tdig(allowed, "isCA"); isCA != (name == "private-ca-root") {
			t.Errorf("%s: isCA = %v", name, isCA)
		}
		if tstr(tdig(selector, "issuerRef", "name")) == "" || len(strs(tdig(selector, "namespace", "matchNames"))) != 1 {
			t.Errorf("%s applies to %v, want one issuer and one namespace", name, selector)
		}
		if name == "private-ca-root" {
			continue
		}
		names := tdig(allowed, "dnsNames")
		values := strs(tdig(names, "values"))
		if tdig(names, "required") != true || len(values) == 0 {
			t.Errorf("%s allows a request with no DNS name", name)
		}
		if slices.ContainsFunc(values, func(v string) bool { return strings.Contains(v, "*") }) {
			rules, _ := tdig(names, "validations").([]any)
			exact, err := json.Marshal(values)
			if err != nil {
				t.Fatal(err)
			}
			if len(rules) != 1 || tstr(tdig(rules[0], "rule")) != "self in "+string(exact) {
				t.Errorf("%s allows the pattern in %v, with the rules %v, want one that compares the name exactly", name, values, rules)
			}
		}
	}

	uses := func(role string) []string {
		var names []string
		rules, _ := findKind(t, objects, "ClusterRole", role)["rules"].([]any)
		for _, r := range rules {
			names = append(names, strs(tdig(r, "resourceNames"))...)
			if len(strs(tdig(r, "resourceNames"))) == 0 {
				names = append(names, "every policy")
			}
		}
		slices.Sort(names)
		return names
	}
	subjects := func(role string) string {
		s, _ := findKind(t, objects, "ClusterRoleBinding", role)["subjects"].([]any)
		var out []string
		for _, x := range s {
			out = append(out, strings.Trim(fmt.Sprintf("%v/%v/%v", tdig(x, "kind"), tdig(x, "namespace"), tdig(x, "name")), "/"))
		}
		return strings.Join(out, ", ")
	}
	slices.Sort(platform)
	if got := uses("approver-policy:platform"); !slices.Equal(got, platform) {
		t.Errorf("approver-policy:platform uses %v, want %v", got, platform)
	}
	if got, want := subjects("approver-policy:platform"), "ServiceAccount/cert-manager/cert-manager"; got != want {
		t.Errorf("the platform's policies are for %s, want %s", got, want)
	}
	if got := uses("approver-policy:deny-all"); !slices.Equal(got, []string{"deny-all"}) {
		t.Errorf("approver-policy:deny-all uses %v", got)
	}
	if got, want := subjects("approver-policy:deny-all"), "Group/<nil>/system:authenticated"; got != want {
		t.Errorf("deny-all is for %s, want %s", got, want)
	}
}

// openRules are the rules of the example cluster that admit a caller they do not
// name, each with the reason. The key is the component, kind and name of the
// policy, and the ports of the rule, so another rule of the policy is not among
// them.
var openRules = map[string]string{
	"argocd/NetworkPolicy/argocd-application-controller: metrics":                                                       "metrics",
	"argocd/NetworkPolicy/argocd-notifications-controller: metrics":                                                     "metrics",
	"argocd/NetworkPolicy/argocd-repo-server: metrics":                                                                  "metrics",
	"argocd/NetworkPolicy/argocd-server: every port":                                                                    "Argo CD signs its callers in",
	"keycloak/NetworkPolicy/keycloak-allow-hbone: 15008":                                                                "the mesh's port, where ztunnel authenticates each peer",
	"kube-prometheus-stack/NetworkPolicy/allow-webhook: 10250":                                                          "the API server calls the webhook, and is no pod",
	"seabank-authenticator/NetworkPolicy/secrets-manager: 1-8442 8444-65535":                                            "every port but the one that the policy closes",
	"substrate/NetworkPolicy/ate-idp-server: https":                                                                     "the public keys of the identities",
	"substrate/NetworkPolicy/ate-system-observability: metrics prometheus envoy-metrics health healthz stats readiness": "metrics and probes",
	"substrate/NetworkPolicy/atenet-egress: https":                                                                      "the workers of a pool, which a project may run",
	"substrate/NetworkPolicy/atenet-router: https connect-tls":                                                          "the router admits a client by its certificate (TestRouterAdmitsProxyClient)",
	"temporal/AuthorizationPolicy/temporal-frontend: 7233 7243":                                                         "Temporal asks each caller for a token",
}

// rulePorts are the ports of a rule of a NetworkPolicy or an AuthorizationPolicy.
func rulePorts(rule any) string {
	var out []string
	ports, _ := tdig(rule, "ports").([]any)
	for _, p := range ports {
		s := fmt.Sprint(tdig(p, "port"))
		if end := tdig(p, "endPort"); end != nil {
			s += fmt.Sprintf("-%v", end)
		}
		out = append(out, s)
	}
	to, _ := tdig(rule, "to").([]any)
	for _, x := range to {
		out = append(out, strs(tdig(x, "operation", "ports"))...)
	}
	if len(out) == 0 {
		return "every port"
	}
	return strings.Join(out, " ")
}

// TestPoliciesNameTheirCallers checks that each rule of the foundation that lets
// a caller in names that caller. An ALLOW rule of an AuthorizationPolicy names a
// principal, or a person of the realm with a condition on the claims. An ingress
// rule of a NetworkPolicy names pods or a namespace. A rule that names none
// admits every pod of the cluster, the projects' pods among them. openRules are
// the ones that do so on purpose. A project's own policies have tests of their
// own.
func TestPoliciesNameTheirCallers(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", exampleCluster, "components", "*"))
	if err != nil {
		t.Fatal(err)
	}
	checked, open := 0, map[string]bool{}
	for _, dir := range dirs {
		component := filepath.Base(dir)
		if strings.HasPrefix(component, "project-") {
			continue
		}
		for _, o := range decodeAll(t, dir) {
			var rules []any
			var named func(rule, source any) bool
			switch o["kind"] {
			case "AuthorizationPolicy":
				if a := tstr(tdig(o, "spec", "action")); a != "" && a != "ALLOW" {
					continue
				}
				rules, _ = tdig(o, "spec", "rules").([]any)
				named = func(rule, source any) bool {
					if len(strs(tdig(source, "source", "requestPrincipals"))) > 0 {
						when, _ := tdig(rule, "when").([]any)
						return slices.ContainsFunc(when, func(w any) bool {
							return strings.HasPrefix(tstr(tdig(w, "key")), "request.auth.claims[") && len(strs(tdig(w, "values"))) > 0
						})
					}
					p := strs(tdig(source, "source", "principals"))
					return len(p) > 0 && !slices.ContainsFunc(p, func(s string) bool { return strings.Contains(s, "*") })
				}
			case "NetworkPolicy":
				rules, _ = tdig(o, "spec", "ingress").([]any)
				named = func(_, source any) bool {
					// With no namespaceSelector, the pods are the policy's own
					// namespace's. An empty one is every namespace, where a
					// project gives its pods the labels that it likes.
					if namespaces, ok := tdig(source, "namespaceSelector").(map[string]any); ok {
						return len(namespaces) > 0
					}
					_, ok := tdig(source, "podSelector").(map[string]any)
					return ok
				}
			default:
				continue
			}
			for _, r := range rules {
				checked++
				from, _ := tdig(r, "from").([]any)
				if len(from) > 0 && !slices.ContainsFunc(from, func(s any) bool { return !named(r, s) }) {
					continue
				}
				key := component + "/" + objectKey(o) + ": " + rulePorts(r)
				open[key] = true
				if openRules[key] == "" {
					t.Errorf("%s admits a caller that it does not name: %v", key, r)
				}
			}
		}
	}
	if checked == 0 {
		t.Fatalf("%s renders no policy", exampleCluster)
	}
	for _, key := range slices.Sorted(maps.Keys(openRules)) {
		if !open[key] {
			t.Errorf("%s names its callers: take it out of openRules", key)
		}
	}
}

// TestToolHivePermits checks that every permit of the example cluster's MCP
// server is for a group, the platform's owners, and not for whoever has a token
// of the realm.
func TestToolHivePermits(t *testing.T) {
	policies := strs(tdig(findKind(t, exampleComponent(t, "toolhive"), "MCPAuthzConfig", "everything"), "spec", "config", "policies"))
	permits := 0
	for _, p := range policies {
		if strings.HasPrefix(p, "permit(") {
			permits++
			if !strings.HasPrefix(p, `permit(principal in THVGroup::"/platform/owners", `) {
				t.Errorf("a permit is not for the platform's owners: %s", p)
			}
		}
	}
	if permits == 0 {
		t.Errorf("no permit in %v", policies)
	}
}

// TestKubectlBackend checks the Backend of kubectl (components/holos-authenticator)
// on the example cluster: that it takes a verified email alone, lets in the
// groups that its impersonator may be and no other, and that the impersonator may
// be no user and no group by a rule without names.
func TestKubectlBackend(t *testing.T) {
	objects := exampleComponent(t, "seabank-authenticator")
	backend := findKind(t, objects, "Backend", "kubernetes")
	if tdig(backend, "spec", "requirePrefix") != true {
		t.Error("the Backend does not require the prefixes, so a person may take the name of a system user")
	}
	if tdig(backend, "spec", "oidc", "requireEmailVerified") != true {
		t.Error("the Backend takes an email that nobody verified")
	}
	may := map[string][]string{}
	rules, _ := findKind(t, objects, "ClusterRole", tstr(tdig(backend, "spec", "serviceAccountRef", "name")))["rules"].([]any)
	for _, r := range rules {
		names := strs(tdig(r, "resourceNames"))
		if len(names) == 0 {
			t.Errorf("the impersonator may be any of %v", tdig(r, "resources"))
		}
		for _, res := range strs(tdig(r, "resources")) {
			may[res] = append(may[res], names...)
		}
	}
	groups := strs(tdig(backend, "spec", "groupMapping", "anyOf"))
	if len(groups) == 0 {
		t.Error("the Backend lets in every person of the realm")
	}
	if !slices.Equal(groups, may["groups"]) {
		t.Errorf("the Backend lets in %v, and its impersonator may be %v", groups, may["groups"])
	}
	if want := []string{"groups", "users"}; !slices.Equal(slices.Sorted(maps.Keys(may)), want) {
		t.Errorf("the impersonator may be %v, want %v", slices.Sorted(maps.Keys(may)), want)
	}
}

// TestRealmClients checks the clients that the example cluster's realm starts
// with (components/keycloak-realm): none takes a password or gives a token in a
// URL, a client with a secret has no sign-in in a browser, and a client with none
// proves its sign-in with PKCE. kubectl is the exception, since kubelogin sends
// the proof, and Keycloak would ask the device flow for one too.
func TestRealmClients(t *testing.T) {
	realm := findKind(t, exampleComponent(t, "keycloak-realm"), "KeycloakRealmImport", "default")
	clients, _ := tdig(realm, "spec", "realm", "clients").([]any)
	if len(clients) == 0 {
		t.Fatal("the realm has no client")
	}
	for _, c := range clients {
		id := tstr(tdig(c, "clientId"))
		for _, k := range []string{"directAccessGrantsEnabled", "implicitFlowEnabled"} {
			if tdig(c, k) != false {
				t.Errorf("client %s: %s = %v", id, k, tdig(c, k))
			}
		}
		switch pkce := tstr(tdig(c, "attributes", "pkce.code.challenge.method")); {
		case tdig(c, "publicClient") == false:
			if tdig(c, "standardFlowEnabled") != false {
				t.Errorf("client %s has a secret and signs people in", id)
			}
		case pkce != "S256" && id != "kubectl":
			t.Errorf("client %s has no secret and asks for no PKCE", id)
		}
	}
}

// TestSecretStoresReadNamedSecrets checks that each store of the example cluster
// by which the platform copies a Secret from another namespace
// (#ScopedSecretStore, components/secret-store.cue) reads as an account of its
// own, which may get the Secrets it names and do nothing else with Secrets.
func TestSecretStoresReadNamedSecrets(t *testing.T) {
	type key struct{ namespace, name string }
	at := func(o any) key {
		return key{tstr(tdig(o, "metadata", "namespace")), tstr(tdig(o, "metadata", "name"))}
	}
	readers, roles := map[key]string{}, map[key][]any{}
	bound := map[key][]key{}
	for _, o := range decodeAll(t, filepath.Join("..", "deploy", "clusters", exampleCluster, "components")) {
		switch o["kind"] {
		case "SecretStore":
			account := tstr(tdig(o, "spec", "provider", "kubernetes", "auth", "serviceAccount", "name"))
			readers[key{at(o).namespace, account}] = objectKey(o)
		case "Role":
			roles[at(o)], _ = o["rules"].([]any)
		case "ClusterRole":
			roles[key{"", at(o).name}], _ = o["rules"].([]any)
		case "RoleBinding", "ClusterRoleBinding":
			role := key{at(o).namespace, tstr(tdig(o, "roleRef", "name"))}
			if tdig(o, "roleRef", "kind") == "ClusterRole" {
				role.namespace = ""
			}
			subjects, _ := o["subjects"].([]any)
			for _, s := range subjects {
				if tdig(s, "kind") == "ServiceAccount" {
					account := key{tstr(tdig(s, "namespace")), tstr(tdig(s, "name"))}
					bound[account] = append(bound[account], role)
				}
			}
		}
	}
	if len(readers) == 0 {
		t.Fatalf("%s renders no SecretStore", exampleCluster)
	}
	for account, store := range readers {
		if len(bound[account]) == 0 {
			t.Errorf("%s in %s reads as %q, which no role is bound to", store, account.namespace, account.name)
		}
		for _, role := range bound[account] {
			if len(roles[role]) == 0 {
				t.Errorf("%s in %s: no rules of the role %v", store, account.namespace, role)
			}
			for _, r := range roles[role] {
				if !slices.Equal(strs(tdig(r, "resources")), []string{"secrets"}) || !slices.Equal(strs(tdig(r, "verbs")), []string{"get"}) || len(strs(tdig(r, "resourceNames"))) == 0 {
					t.Errorf("%s in %s reads by %v, want get of named Secrets alone", store, account.namespace, r)
				}
			}
		}
	}
}

// TestGatewayAddress checks the load balancers' address pools of the example
// cluster (components/cilium-resources): the first address is for the ingress
// Gateway's Service alone, and the others are for the Services of every namespace
// but the gateway's. Else another Service could take the address that the
// cluster's names resolve to.
func TestGatewayAddress(t *testing.T) {
	objects := exampleComponent(t, "cilium-resources")
	gateway := findKind(t, objects, "CiliumLoadBalancerIPPool", exampleCluster)
	const label = "io.kubernetes.service.namespace"
	want := map[string]any{"gateway.networking.k8s.io/gateway-name": "ingress", label: "istio-ingress"}
	if got := tdig(gateway, "spec", "serviceSelector"); !reflect.DeepEqual(got, map[string]any{"matchLabels": want}) {
		t.Errorf("the gateway's address is for %v, want %v", got, want)
	}
	general := findKind(t, objects, "CiliumLoadBalancerIPPool", exampleCluster+"-general")
	if got, want := tdig(general, "spec", "serviceSelector"), (map[string]any{"matchExpressions": []any{
		map[string]any{"key": label, "operator": "NotIn", "values": []any{"istio-ingress"}},
	}}); !reflect.DeepEqual(got, want) {
		t.Errorf("the other addresses are for %v, want %v", got, want)
	}
	address := func(o map[string]any, end string) string {
		blocks, _ := tdig(o, "spec", "blocks").([]any)
		if len(blocks) != 1 {
			t.Fatalf("%s has %d blocks, want one", objectKey(o), len(blocks))
		}
		return tstr(tdig(blocks[0], end))
	}
	first, err := netip.ParseAddr(address(gateway, "start"))
	if err != nil {
		t.Fatal(err)
	}
	if address(gateway, "stop") != first.String() || address(general, "start") != first.Next().String() {
		t.Errorf("the gateway's address is %s to %s, and the others start at %s", first, address(gateway, "stop"), address(general, "start"))
	}
}

// syncOptions is the annotation that Argo CD reads an object's own sync options
// from, and keep its value on an object that Argo CD neither prunes nor deletes.
const (
	syncOptions = "argocd.argoproj.io/sync-options"
	keep        = "Prune=false,Delete=false"
)

// TestKeptObjects checks, in the committed render of every cluster, that Argo CD
// neither prunes nor deletes an object that takes others with it when it goes: a
// project's namespace, with everything the project has, and a
// ResourceGraphDefinition, without which KRO serves no finalizer of its
// instances.
func TestKeptObjects(t *testing.T) {
	found := map[string]int{}
	clusters := filepath.Join("..", "deploy", "clusters", "*", "components")
	for _, c := range []struct{ pattern, kind string }{
		{filepath.Join(clusters, "project-*"), "Namespace"},
		{filepath.Join(clusters, "*"), "ResourceGraphDefinition"},
	} {
		dirs, err := filepath.Glob(c.pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range dirs {
			// A package names its files in its own way, so this reads every file.
			files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range files {
				for _, object := range ofKind(decodeAll(t, file), c.kind) {
					found[c.kind]++
					if got := field(object, "metadata", "annotations", syncOptions); got != keep {
						t.Errorf("%s: the %s has the sync options %v, want %s", file, c.kind, got, keep)
					}
				}
			}
		}
	}
	for _, kind := range []string{"Namespace", "ResourceGraphDefinition"} {
		if found[kind] == 0 {
			t.Errorf("no committed render has a %s to check", kind)
		}
	}
}
