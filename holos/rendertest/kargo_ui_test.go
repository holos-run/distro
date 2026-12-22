package rendertest

import (
	"os"
	"path/filepath"
	"testing"
)

// TestKargoUI checks Kargo's web UI on every cluster that takes Kargo, from
// the committed render:
//
//   - the ServiceAccount of Kargo's admins, who may approve and promote,
//     names the platform's owners and nobody else, and no other of Kargo's
//     system roles names anyone, so a person outside the owners' group is
//     refused;
//   - there is no admin account and no management of Secrets, and sign-in is
//     the realm's;
//   - the API server's pod is in the mesh and admits the ingress gateway
//     alone, since the gateway reaches it with a person's token.
func TestKargoUI(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "kargo"))
	if err != nil {
		t.Fatal(err)
	}
	tested := 0
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		if _, err := os.Stat(filepath.Join(dir, "deployment-kargo-controller.yaml")); err != nil {
			continue
		}
		tested++
		t.Run(cluster, func(t *testing.T) {
			docs := promotionDocs(t, dir)
			one := func(name string) map[string]any {
				t.Helper()
				if len(docs[name]) != 1 {
					t.Fatalf("%s: %d documents, want 1", name, len(docs[name]))
				}
				return docs[name][0]
			}
			const claims = "rbac.kargo.akuity.io/claims"
			for role, want := range map[string]any{
				"admin":           `{"groups":["/platform/owners"]}`,
				"project-creator": nil,
				"user":            nil,
				"viewer":          nil,
			} {
				sa := one("serviceaccount-kargo-" + role + ".yaml")
				if got := pfield(sa, "metadata", "annotations", claims); got != want {
					t.Errorf("kargo-%s is given to %v, want %v", role, got, want)
				}
			}

			cm := one("configmap-kargo-api.yaml")
			for key, want := range map[string]any{
				"OIDC_ENABLED":              "true",
				"OIDC_CLIENT_ID":            "kargo",
				"ADMIN_ACCOUNT_ENABLED":     nil,
				"SECRET_MANAGEMENT_ENABLED": nil,
				"DEX_ENABLED":               nil,
			} {
				if got := pfield(cm, "data", key); got != want {
					t.Errorf("kargo-api's %s = %v, want %v", key, got, want)
				}
			}

			deploy := one("deployment-kargo-api.yaml")
			if got := pfield(deploy, "spec", "template", "metadata", "labels", "istio.io/dataplane-mode"); got != "ambient" {
				t.Errorf("the API server's pod is not in the mesh: istio.io/dataplane-mode = %v", got)
			}
			policy := one("authorizationpolicy-kargo-api.yaml")
			rules, _ := pfield(policy, "spec", "rules").([]any)
			if len(rules) != 1 || pfield(policy, "spec", "action") != "ALLOW" {
				t.Fatalf("AuthorizationPolicy kargo-api: want one ALLOW rule, got %v", rules)
			}
			from, _ := pfield(rules[0], "from").([]any)
			if len(from) != 1 {
				t.Fatalf("AuthorizationPolicy kargo-api: want one source, got %v", from)
			}
			principals, _ := pfield(from[0], "source", "principals").([]any)
			if len(principals) != 1 || principals[0] != "cluster.local/ns/istio-ingress/sa/ingress-gateway" {
				t.Errorf("AuthorizationPolicy kargo-api admits %v, want the ingress gateway alone", principals)
			}
		})
	}
	if tested == 0 {
		t.Error("no cluster takes Kargo: the test tests nothing")
	}
}
