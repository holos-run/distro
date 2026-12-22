package rendertest

import (
	"path/filepath"
	"slices"
	"testing"
)

// TestHolosAPIRegistration checks that marina, which runs the Holos API, sends
// an MCP client's registration to it on both Gateways (HolosAPI.registration,
// components/holos-api.cue): a POST to Keycloak's registration path, matched
// whole. The routes are the Holos API's component's, not Keycloak's, whose
// health would otherwise wait for a Service that syncs after it.
func TestHolosAPIRegistration(t *testing.T) {
	const registration = "/realms/default/clients-registrations/openid-connect"
	objs := decodeAll(t, filepath.Join(holosAPITrees(t), "marina", "components", "holos-api"))
	for _, name := range []string{"holos-api-registration", "holos-api-registration-public"} {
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
		if len(rules) != 1 || dig(findKind(t, objs, "HTTPRoute", name), "metadata", "namespace") != "keycloak" {
			t.Errorf("%s has %d rules, want one, in Keycloak's namespace", name, len(rules))
		}
		if !slices.Equal(to, []string{"holos-api/holos-api"}) {
			t.Errorf("%s sends registration to %v, want the Holos API alone", name, to)
		}
	}
}
