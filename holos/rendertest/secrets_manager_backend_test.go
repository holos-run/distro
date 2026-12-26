package rendertest

import (
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestSecretsManagerBackend checks, on every cluster, the Backend
// holos-authenticator keeps for the Secrets Manager (PlatformAuthenticator.secretsManager,
// components/holos-authenticator.cue). Where the cluster's release names
// people and groups oidc:<email> and oidc:<group> (oidcNames), the
// authenticator renders it, and nowhere else:
//
//   - Backend secrets-manager on its own in-cluster host takes the console's
//     ID tokens: its client ID and groups claim are the console's
//     --client-id and --roles-claim, the user is oidc:<email>, verified,
//     the groups oidc:<group>, both lowercased, and it requires the prefixes
//     and does not delegate impersonation; a console that calls the
//     Backend requires a verified email too;
//   - it impersonates as its own ServiceAccount, whose one ClusterRole may
//     impersonate users and groups, any of them, and nothing else;
//   - the k8s Gateway has a listener for the host on a port of its own, the
//     host's Service is 443 to that port of the gateway's pods, and the
//     kubernetes HTTPRoute serves the host;
//   - a NetworkPolicy admits the console's pods, by namespace and pod
//     labels, to that port and no other pod, and every source to every
//     other TCP port of the gateway's pods;
//   - a DENY AuthorizationPolicy on the Gateway refuses the host, with or
//     without a port, on any other port, and any other host on that port.
func TestSecretsManagerBackend(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		t.Run(cluster, func(t *testing.T) {
			names := clusterOIDCNames(t, cluster)
			auth := readDocs(t, filepath.Join(cdir, "components", "seabank-authenticator"))
			backend := find(auth, "Backend", "secrets-manager")
			policy := find(auth, "AuthorizationPolicy", "secrets-manager")
			if !names.prefixed {
				if backend != nil || policy != nil {
					t.Errorf("renders the Secrets Manager's Backend %v or policy %v before the release that names people by email", backend != nil, policy != nil)
				}
				return
			}
			if backend == nil || policy == nil {
				t.Fatalf("renders the Secrets Manager's Backend %v and policy %v, want both", backend != nil, policy != nil)
			}

			console := readDocs(t, filepath.Join(cdir, "components", "secrets-manager"))
			deploy := find(console, "Deployment", "secrets-manager")
			if deploy == nil {
				t.Fatal("no Deployment secrets-manager")
			}
			args := map[string]string{}
			for _, c := range field(deploy, "spec", "template", "spec", "containers").([]any) {
				for _, a := range strs(field(c, "args")) {
					if k, v, ok := strings.Cut(a, "="); ok {
						args[k] = v
					}
				}
			}
			if args["--kubernetes-backend-url"] != "" && args["--require-email-verified"] != "true" {
				t.Error("the console takes an email that nobody verified, which the Backend refuses")
			}
			spec := field(backend, "spec").(map[string]any)
			host, _ := spec["host"].(string)
			if !strings.HasSuffix(host, ".svc") {
				t.Errorf("the Backend's host is %q, want an in-cluster Service name", host)
			}
			if _, ok := spec["impersonation"]; ok {
				t.Error("the Backend sets impersonation")
			}
			if spec["requirePrefix"] != true {
				t.Error("the Backend does not require the prefixes")
			}
			for k, want := range map[string]any{
				"clientID":             args["--client-id"],
				"groupsClaim":          args["--roles-claim"],
				"usernameClaim":        "email",
				"usernamePrefix":       "oidc:",
				"groupsPrefix":         "oidc:",
				"requireEmailVerified": true,
				"lowercaseUsername":    true,
				"lowercaseGroups":      true,
			} {
				if got := field(spec, "oidc", k); got != want || got == "" {
					t.Errorf("the Backend's oidc.%s is %v, want %v", k, got, want)
				}
			}
			if want := field(find(auth, "Backend", "kubernetes"), "spec", "oidc", "issuerURL"); field(spec, "oidc", "issuerURL") != want {
				t.Errorf("the Backend's issuer is %v, want kubectl's, %v", field(spec, "oidc", "issuerURL"), want)
			}

			sa, _ := field(spec, "serviceAccountRef", "name").(string)
			if sa == "" || find(auth, "ServiceAccount", sa) == nil {
				t.Fatalf("the Backend's ServiceAccount %q is not rendered", sa)
			}
			if sa == "seabank-authenticator-impersonator" {
				t.Errorf("the Backend shares kubectl's impersonator")
			}
			var roles []string
			for _, d := range auth {
				if d["kind"] != "ClusterRoleBinding" && d["kind"] != "RoleBinding" {
					continue
				}
				for _, s := range field(d, "subjects").([]any) {
					if field(s, "kind") == "ServiceAccount" && field(s, "name") == sa {
						roles = append(roles, field(d, "roleRef", "name").(string))
					}
				}
			}
			if len(roles) != 1 {
				t.Fatalf("%s is bound to %v, want one ClusterRole", sa, roles)
			}
			rules, _ := field(find(auth, "ClusterRole", roles[0]), "rules").([]any)
			if len(rules) != 1 {
				t.Fatalf("ClusterRole %s has %d rules, want 1", roles[0], len(rules))
			}
			r := rules[0]
			if !slices.Equal(strs(field(r, "apiGroups")), []string{""}) ||
				!slices.Equal(strs(field(r, "resources")), []string{"users", "groups"}) ||
				!slices.Equal(strs(field(r, "verbs")), []string{"impersonate"}) ||
				field(r, "resourceNames") != nil {
				t.Errorf("ClusterRole %s's rule is %v, want impersonate on users and groups, any of them", roles[0], r)
			}

			// The listener for the host, on a port of its own, and the
			// Service whose 443 is that port of the gateway's pods.
			gw := find(auth, "Gateway", "k8s")
			port := 0
			for _, l := range field(gw, "spec", "listeners").([]any) {
				if field(l, "hostname") == host {
					port, _ = field(l, "port").(int)
				}
			}
			if port == 0 || port == 443 {
				t.Fatalf("the k8s Gateway's listener for %s is on port %d, want one of its own", host, port)
			}
			if !slices.Contains(strs(field(find(auth, "HTTPRoute", "kubernetes"), "spec", "hostnames")), host) {
				t.Errorf("HTTPRoute kubernetes does not serve %s", host)
			}
			service, _, _ := strings.Cut(host, ".")
			svc := find(auth, "Service", service)
			gwPods := map[string]any{"gateway.networking.k8s.io/gateway-name": "k8s"}
			if svc == nil {
				t.Fatalf("no Service %s for the host", service)
			}
			if !reflect.DeepEqual(field(svc, "spec", "selector"), gwPods) {
				t.Errorf("Service %s selects %v, want the k8s Gateway's pods", service, field(svc, "spec", "selector"))
			}
			if ports := field(svc, "spec", "ports").([]any); len(ports) != 1 || field(ports[0], "port") != 443 || field(ports[0], "targetPort") != port {
				t.Errorf("Service %s's ports are %v, want 443 to %d", service, ports, port)
			}

			// The NetworkPolicy admits the console's pods, and only them,
			// to the listener's port, and every source to every other TCP
			// port, as with no policy.
			ns, _ := field(deploy, "metadata", "namespace").(string)
			podLabels := field(deploy, "spec", "template", "metadata", "labels")
			np := find(auth, "NetworkPolicy", "secrets-manager")
			if np == nil {
				t.Fatal("no NetworkPolicy secrets-manager")
			}
			if !reflect.DeepEqual(field(np, "spec", "podSelector", "matchLabels"), gwPods) || !slices.Equal(strs(field(np, "spec", "policyTypes")), []string{"Ingress"}) {
				t.Errorf("NetworkPolicy secrets-manager selects %v for %v, want the k8s Gateway's pods for Ingress", field(np, "spec", "podSelector"), field(np, "spec", "policyTypes"))
			}
			consoleFrom := []any{map[string]any{
				"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": ns}},
				"podSelector":       map[string]any{"matchLabels": podLabels},
			}}
			var open [][2]int
			consoleRules := 0
			for _, r := range field(np, "spec", "ingress").([]any) {
				ports, _ := field(r, "ports").([]any)
				if from := field(r, "from"); from != nil {
					consoleRules++
					if !reflect.DeepEqual(from, consoleFrom) || len(ports) != 1 || field(ports[0], "port") != port || field(ports[0], "endPort") != nil || field(ports[0], "protocol") != "TCP" {
						t.Errorf("NetworkPolicy secrets-manager admits %v to %v, want the console's pods %v to TCP %d alone", from, ports, consoleFrom, port)
					}
					continue
				}
				for _, p := range ports {
					lo, _ := field(p, "port").(int)
					hi, ok := field(p, "endPort").(int)
					if !ok {
						hi = lo
					}
					if field(p, "protocol") != "TCP" {
						t.Errorf("NetworkPolicy secrets-manager admits every source to %v, want TCP", p)
					}
					open = append(open, [2]int{lo, hi})
				}
			}
			if consoleRules != 1 {
				t.Errorf("NetworkPolicy secrets-manager has %d rules with sources, want 1, the console's", consoleRules)
			}
			slices.SortFunc(open, func(a, b [2]int) int { return a[0] - b[0] })
			// The restricted ports are the Secrets Manager's and, where
			// the cluster renders them, the Backends' of the delegated
			// writes, the console's forms and the Holos API.
			restricted := []int{port}
			for _, name := range []string{"delegated-writes", "delegated-first-write", "delegated-form-writes", "delegated-site-writes", "holos-api"} {
				if find(auth, "Backend", name) != nil {
					for _, s := range auth {
						if s["kind"] == "Service" && meta(s)["name"] == "k8s-"+name {
							for _, sp := range field(s, "spec", "ports").([]any) {
								if p, ok := field(sp, "targetPort").(int); ok {
									restricted = append(restricted, p)
								}
							}
						}
					}
				}
			}
			slices.Sort(restricted)
			var wantOpen [][2]int
			lo := 1
			for _, p := range restricted {
				if p > lo {
					wantOpen = append(wantOpen, [2]int{lo, p - 1})
				}
				lo = p + 1
			}
			wantOpen = append(wantOpen, [2]int{lo, 65535})
			if !slices.Equal(open, wantOpen) {
				t.Errorf("NetworkPolicy secrets-manager admits every source to TCP %v, want every port but %v, %v", open, restricted, wantOpen)
			}

			// The AuthorizationPolicy refuses the host, with or without a
			// port, on any port but the listener's, and any other host on
			// the listener's.
			if field(policy, "spec", "action") != "DENY" {
				t.Errorf("the policy's action is %v, want DENY", field(policy, "spec", "action"))
			}
			if got := field(policy, "spec", "targetRefs"); len(got.([]any)) != 1 || field(got.([]any)[0], "kind") != "Gateway" || field(got.([]any)[0], "name") != "k8s" {
				t.Errorf("the policy targets %v, want the k8s Gateway", got)
			}
			hosts := []any{host, host + ":*"}
			ports := []any{strconv.Itoa(port)}
			want := []any{
				map[string]any{"to": []any{map[string]any{"operation": map[string]any{"hosts": hosts, "notPorts": ports}}}},
				map[string]any{"to": []any{map[string]any{"operation": map[string]any{"notHosts": hosts, "ports": ports}}}},
			}
			if got := field(policy, "spec", "rules"); !reflect.DeepEqual(got, want) {
				t.Errorf("the policy's rules are %v, want %v", got, want)
			}
		})
	}
}
