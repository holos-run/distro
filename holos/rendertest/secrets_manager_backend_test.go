package rendertest

import (
	"path/filepath"
	"slices"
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
//     and does not delegate impersonation;
//   - it impersonates as its own ServiceAccount, whose one ClusterRole may
//     impersonate users and groups, any of them, and nothing else;
//   - the k8s Gateway has a listener for the host and the kubernetes
//     HTTPRoute serves it;
//   - an AuthorizationPolicy on the Gateway denies the host to every source
//     but the console's ServiceAccount.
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

			gw := find(auth, "Gateway", "k8s")
			listens := false
			for _, l := range field(gw, "spec", "listeners").([]any) {
				listens = listens || field(l, "hostname") == host
			}
			if !listens {
				t.Errorf("the k8s Gateway has no listener for %s", host)
			}
			if !slices.Contains(strs(field(find(auth, "HTTPRoute", "kubernetes"), "spec", "hostnames")), host) {
				t.Errorf("HTTPRoute kubernetes does not serve %s", host)
			}

			ns, _ := field(deploy, "metadata", "namespace").(string)
			account, _ := field(deploy, "spec", "template", "spec", "serviceAccountName").(string)
			if field(policy, "spec", "action") != "DENY" {
				t.Errorf("the policy's action is %v, want DENY", field(policy, "spec", "action"))
			}
			if got := field(policy, "spec", "targetRefs"); len(got.([]any)) != 1 || field(got.([]any)[0], "kind") != "Gateway" || field(got.([]any)[0], "name") != "k8s" {
				t.Errorf("the policy targets %v, want the k8s Gateway", got)
			}
			prules := field(policy, "spec", "rules").([]any)
			if len(prules) != 1 {
				t.Fatalf("the policy has %d rules, want 1", len(prules))
			}
			from := field(prules[0], "from").([]any)
			to := field(prules[0], "to").([]any)
			principals := strs(field(from[0], "source", "notPrincipals"))
			if len(from) != 1 || len(principals) != 1 || !strings.HasSuffix(principals[0], "/ns/"+ns+"/sa/"+account) {
				t.Errorf("the policy spares %v, want the console's ServiceAccount %s/%s alone", principals, ns, account)
			}
			if hosts := strs(field(to[0], "operation", "hosts")); len(to) != 1 || !slices.Equal(hosts, []string{host, host + ":443"}) {
				t.Errorf("the policy denies %v, want %s with and without its port", hosts, host)
			}
		})
	}
}
