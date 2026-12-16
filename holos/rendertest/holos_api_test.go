package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestHolosAPIRoles checks the Holos API's ClusterRoles, holos-api-viewer,
// -editor and -admin (HolosAPI.roles, components/holos-api.cue), on every
// cluster that renders holos-api: each grants verbs on the API's virtual
// subresources alone, <resource>/api in api.holos.run, which no object has,
// so binding one to a claim's viewer or editor group (components/project)
// gives the group nothing in Kubernetes, which TestClaimMachinesAPIRender
// takes as given. A cluster that renders no holos-api has nothing to check.
// The server's own ClusterRoles from holos-api's config/rbac, holos-api and
// holos-api-project-secrets, are bound to its ServiceAccount alone and are
// not checked here.
func TestHolosAPIRoles(t *testing.T) {
	roles := map[string]bool{"holos-api-viewer": true, "holos-api-editor": true, "holos-api-admin": true}
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "holos-api"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		found := map[string]bool{}
		for _, o := range readRenderedObjects(t, dir) {
			if o.Kind != "ClusterRole" || !roles[o.Metadata.Name] {
				continue
			}
			found[o.Metadata.Name] = true
			for _, r := range o.Rules {
				if len(r.APIGroups) != 1 || r.APIGroups[0] != "api.holos.run" {
					t.Errorf("%s: ClusterRole %s grants on API groups %v, want api.holos.run alone", cluster, o.Metadata.Name, r.APIGroups)
				}
				for _, res := range r.Resources {
					if !strings.HasSuffix(res, "/api") {
						t.Errorf("%s: ClusterRole %s grants on %s, which is no virtual subresource <resource>/api", cluster, o.Metadata.Name, res)
					}
				}
			}
		}
		for name := range roles {
			if !found[name] {
				t.Errorf("%s: holos-api renders no ClusterRole %s", cluster, name)
			}
		}
	}
}

// TestHolosAPIActorPlane checks holos-api's actor plane and credential
// provider (HolosAPI.actors, components/holos-api.cue) on every cluster
// whose server takes --actor-listen: the egress gateway names the server as
// the credential provider of its URIs, at its Service and with its serving
// name; each --credential the server takes is a copy rendered in its
// namespace; and each bucket endpoint's route is on the provider zone's
// listener alone, for one s3-<claim> host, to the plane's Service. A cluster
// whose server takes no --actor-listen renders none of it, and its gateway
// names no such provider.
func TestHolosAPIActorPlane(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	args := func(o map[string]any, container string) []string {
		var out []string
		for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
			if str(obj(c)["name"]) == container {
				for _, a := range list(obj(c)["args"]) {
					out = append(out, str(a))
				}
			}
		}
		return out
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(api); err != nil {
			continue
		}
		objects := decodeAll(t, api)
		var serverArgs []string
		kinds := map[string]map[string]map[string]any{}
		for _, o := range objects {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			if kinds[kind] == nil {
				kinds[kind] = map[string]map[string]any{}
			}
			kinds[kind][name] = o
			if kind == "Deployment" && name == "holos-api" {
				serverArgs = args(o, "holos-api")
			}
		}
		on := slices.Contains(serverArgs, "--actor-listen=:8081")

		var gatewayArgs []string
		for _, o := range decodeAll(t, filepath.Join(dir, "components", "substrate")) {
			if str(o["kind"]) == "Deployment" && str(obj(o["metadata"])["name"]) == "atenet-egress" {
				gatewayArgs = args(o, "ext-proc")
			}
		}
		named := slices.Contains(gatewayArgs, "--credential-provider-name=holos-api")
		if on != named {
			t.Errorf("%s: the server's actor plane is %v but the egress gateway names holos-api as a provider: %v", cluster, on, named)
		}
		if !on {
			for _, kind := range []string{"HTTPRoute", "ExternalSecret"} {
				for name := range kinds[kind] {
					if strings.HasPrefix(name, "s3-") || strings.HasPrefix(name, "credential-") {
						t.Errorf("%s: %s %s renders without the actor plane", cluster, kind, name)
					}
				}
			}
			continue
		}
		// The gateway pairs each provider's name, address and server name
		// by their order.
		var names, addrs, servers []string
		for _, a := range gatewayArgs {
			if v, ok := strings.CutPrefix(a, "--credential-provider-name="); ok {
				names = append(names, v)
			}
			if v, ok := strings.CutPrefix(a, "--credential-provider-address="); ok {
				addrs = append(addrs, v)
			}
			if v, ok := strings.CutPrefix(a, "--credential-provider-server-name="); ok {
				servers = append(servers, v)
			}
		}
		i := slices.Index(names, "holos-api")
		if len(addrs) != len(names) || len(servers) != len(names) || i < 0 ||
			addrs[i] != "holos-api-credentials.holos-api.svc:8443" || servers[i] != "holos-api-credentials.holos-api.svc" {
			t.Errorf("%s: the egress gateway's providers %v at %v as %v do not pair holos-api with its Service", cluster, names, addrs, servers)
		}
		if kinds["Service"]["holos-api-credentials"] == nil || kinds["Service"]["holos-api-actors"] == nil {
			t.Errorf("%s: no Service of the credential provider or of the actor plane", cluster)
		}
		// No policy depends on the shared egress gateway's mesh identity
		// (components/holos-api.cue, HolosAPI.actors).
		if kinds["AuthorizationPolicy"]["holos-api-actors"] != nil {
			t.Errorf("%s: an AuthorizationPolicy holos-api-actors renders", cluster)
		}
		for _, a := range serverArgs {
			v, ok := strings.CutPrefix(a, "--credential=")
			if !ok {
				continue
			}
			if !strings.Contains(v, ",projects=") {
				t.Errorf("%s: the credential %s names no projects", cluster, v)
			}
			for _, kv := range strings.Split(v, ",") {
				if secret, ok := strings.CutPrefix(kv, "secret="); ok && kinds["ExternalSecret"][secret] == nil {
					t.Errorf("%s: the credential %s has no copy %s", cluster, v, secret)
				}
			}
		}
		routes := 0
		for name, o := range kinds["HTTPRoute"] {
			if !strings.HasPrefix(name, "s3-") {
				continue
			}
			routes++
			spec := obj(o["spec"])
			hosts := list(spec["hostnames"])
			parents := list(spec["parentRefs"])
			rules := list(spec["rules"])
			if len(hosts) != 1 || !strings.HasPrefix(str(hosts[0]), name+".stacks.") {
				t.Errorf("%s: HTTPRoute %s names hosts %v, want %s.stacks.<domain> alone", cluster, name, hosts, name)
			}
			if len(parents) != 1 || str(obj(parents[0])["sectionName"]) != "stacks" {
				t.Errorf("%s: HTTPRoute %s attaches to %v, want the stacks listener alone", cluster, name, parents)
			}
			if len(rules) != 1 || str(obj(list(obj(rules[0])["backendRefs"])[0])["name"]) != "holos-api-actors" {
				t.Errorf("%s: HTTPRoute %s sends to %v, want holos-api-actors", cluster, name, rules)
			}
		}
		if routes == 0 {
			t.Errorf("%s: the actor plane is on but no bucket endpoint is routed", cluster)
		}
		t.Logf("%s: the actor plane, %d bucket endpoints", cluster, routes)
	}
}
