package rendertest

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestClientRegistration checks that marina, which runs the Holos API, sends
// an MCP client's registration to it on both Gateways (HolosAPI.registration,
// components/holos-api.cue): a POST to Keycloak's registration path, matched
// whole, and that no other rule of the second Gateway's route has the path,
// so Keycloak's own registration stays closed to the internet.
func TestClientRegistration(t *testing.T) {
	const registration = "/realms/default/clients-registrations/openid-connect"
	objs := decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", "keycloak"))
	for _, name := range []string{"keycloak", "keycloak-public"} {
		rules, _ := dig(findKind(t, objs, "HTTPRoute", name), "spec", "rules").([]any)
		var to []string
		for _, r := range rules {
			matches, _ := dig(r, "matches").([]any)
			for _, m := range matches {
				if dig(m, "path", "value") != registration {
					continue
				}
				if dig(m, "path", "type") != "Exact" || dig(m, "method") != "POST" {
					t.Errorf("%s matches registration with %v, want an exact path and POST", name, m)
				}
				backends, _ := dig(r, "backendRefs").([]any)
				for _, b := range backends {
					ns, _ := dig(b, "namespace").(string)
					n, _ := dig(b, "name").(string)
					to = append(to, ns+"/"+n)
				}
				filters, _ := dig(r, "filters").([]any)
				if len(filters) != 1 || dig(filters[0], "urlRewrite", "path", "replaceFullPath") != "/oauth/register" {
					t.Errorf("%s rewrites registration with %v", name, filters)
				}
			}
		}
		if !slices.Equal(to, []string{"holos-api/holos-api"}) {
			t.Errorf("%s sends registration to %v, want the Holos API alone", name, to)
		}
	}
}
