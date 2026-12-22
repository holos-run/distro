package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const publicDomain = "shipyard.example.org"

// publicNamesRender renders the components public names change on shipyard, a cluster that sets none, with
// cluster.publicNames set to its domain and fields, and returns their objects.
func publicNamesRender(t *testing.T, fields string) []map[string]any {
	t.Helper()
	if os.Getenv(toolsVar) == "" {
		t.Skipf("set %s=1 to render with cue and holos", toolsVar)
	}
	requireTools(t)
	dir := module(t, map[string]string{"public-names-test.cue": `package holos

clusters: shipyard: publicNames: {domain: "` + publicDomain + `", zone: "example.org", ` + fields + `}
`})
	for _, c := range []string{"ingress-gateway", "keycloak", "keycloak-realm", "private-ca", "private-ca-bundle", "cilium-resources", "coredns", "istiod", "start"} {
		if out, err := run(dir, "holos", "render", "component", "./components/"+c,
			"-t", "clusterName=shipyard", "-t", "holos_component_name="+c, "--write-to", "rendered"); err != nil {
			t.Fatalf("%s: %v:\n%s", c, err, out)
		}
	}
	return decodeAll(t, filepath.Join(dir, "rendered"))
}

// keycloakHost is the host of the one URL Keycloak has on the cluster whose
// render is dir: under the cluster's private domain, or its public name once
// the cluster has moved to it (PublicNames.issuer).
func keycloakHost(t *testing.T, dir string) string {
	t.Helper()
	kc := findKind(t, decodeAll(t, filepath.Join(dir, "components", "keycloak")), "Keycloak", "keycloak")
	host, ok := strings.CutPrefix(fmt.Sprint(dig(kc, "spec", "hostname", "hostname")), "https://")
	if !ok || host == "" {
		t.Fatalf("%s: Keycloak has no https URL", dir)
	}
	return host
}

// TestPublicNames checks the three steps of a cluster's public names
// (PublicNames, components/public-names.cue): the domain alone adds names
// beside the private ones and moves nothing; issuer moves Keycloak's one URL;
// and only open makes a second Gateway, whose Keycloak route is the few paths
// a connector needs, each matched whole, at an address no other Service takes.
func TestPublicNames(t *testing.T) {
	private := "keycloak.shipyard.bank.internal"
	public := "keycloak." + publicDomain
	for _, tc := range []struct {
		name, fields, url string
		open              bool
	}{
		{"domain", "", "https://" + private, false},
		{"issuer", "issuer: true", "https://" + public, false},
		{"open", "issuer: true, open: true", "https://" + public, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			objs := publicNamesRender(t, tc.fields)
			if got := dig(findKind(t, objs, "Keycloak", "keycloak"), "spec", "hostname", "hostname"); got != tc.url {
				t.Errorf("Keycloak's URL is %v, want %s", got, tc.url)
			}
			if got := dig(findKind(t, objs, "Instance", "default"), "spec", "url"); got != tc.url {
				t.Errorf("the controller's Instance is at %v, want %s", got, tc.url)
			}
			hosts, _ := dig(findKind(t, objs, "HTTPRoute", "keycloak"), "spec", "hostnames").([]any)
			if !slices.Equal(hosts, []any{private, public}) {
				t.Errorf("Keycloak's route is for %v, want %s and %s", hosts, private, public)
			}
			cert := findKind(t, objs, "Certificate", "public-wildcard")
			if names, _ := dig(cert, "spec", "dnsNames").([]any); !slices.Equal(names, []any{"*." + publicDomain}) {
				t.Errorf("the public certificate names %v", names)
			}
			if kind := dig(cert, "spec", "issuerRef", "kind"); kind != "Issuer" {
				t.Errorf("the public certificate's issuer is a %v, want an Issuer of the namespace alone", kind)
			}
			for _, k := range []struct{ kind, name string }{
				{"CertificateRequestPolicy", "public-wildcard"},
				{"ClusterRole", "approver-policy:public-wildcard"},
				{"ClusterRoleBinding", "approver-policy:public-wildcard"},
			} {
				if wave := dig(findKind(t, objs, k.kind, k.name), "metadata", "annotations", "argocd.argoproj.io/sync-wave"); wave != "-1" {
					t.Errorf("%s %s is in wave %v, want -1, before the Certificate it approves", k.kind, k.name, wave)
				}
			}
			if corefile, _ := dig(findKind(t, objs, "ConfigMap", "coredns"), "data", "Corefile").(string); !strings.Contains(corefile, public) {
				t.Errorf("CoreDNS does not send %s to the site's resolvers", public)
			}
			if a := dig(findKind(t, objs, "ConfigMap", "realm-user-profile"), "metadata", "annotations", "holos.run/public-realm-script"); a == nil {
				t.Error("ConfigMap realm-user-profile has no digest of the realm's script, so a change to it does not run the Job")
			}
			var links bool
			for _, o := range objs {
				if dig(o, "metadata", "name") == "start" && o["kind"] == "ConfigMap" {
					data, _ := o["data"].(map[string]any)
					for _, v := range data {
						s, _ := v.(string)
						links = links || strings.Contains(s, tc.url+"/admin/master/console/")
					}
				}
			}
			if !links {
				t.Errorf("the start page does not link Keycloak at %s", tc.url)
			}
			if sources, _ := dig(findKind(t, objs, "Bundle", "private-ca"), "spec", "sources").([]any); len(sources) != 2 {
				t.Errorf("the trust bundle has %d sources, want the private root and the public ones", len(sources))
			}

			var gateway, route, pool map[string]any
			for _, o := range objs {
				name, _ := dig(o, "metadata", "name").(string)
				switch kind, _ := o["kind"].(string); {
				case kind == "Gateway" && name == "public":
					gateway = o
				case kind == "HTTPRoute" && name == "keycloak-public":
					route = o
				case kind == "CiliumLoadBalancerIPPool" && name == "shipyard-public":
					pool = o
				}
			}
			if !tc.open {
				if gateway != nil || route != nil || pool != nil {
					t.Errorf("a second Gateway %v, route %v or pool %v renders before open", gateway != nil, route != nil, pool != nil)
				}
				return
			}
			if gateway == nil || route == nil || pool == nil {
				t.Fatalf("open renders the Gateway %v, the route %v and the pool %v, want all", gateway != nil, route != nil, pool != nil)
			}
			addresses, _ := dig(gateway, "spec", "addresses").([]any)
			blocks, _ := dig(pool, "spec", "blocks").([]any)
			if len(addresses) != 1 || len(blocks) != 1 || dig(addresses[0], "value") != dig(blocks[0], "start") || dig(blocks[0], "start") != dig(blocks[0], "stop") {
				t.Errorf("the second Gateway's address %v is not its pool's one address %v", addresses, blocks)
			}
			general, _ := dig(findKind(t, objs, "CiliumLoadBalancerIPPool", "shipyard-general"), "spec", "blocks").([]any)
			for _, b := range general {
				if len(blocks) == 1 && dig(b, "start") == dig(blocks[0], "start") {
					t.Errorf("the general pool %v holds the second Gateway's address", general)
				}
			}
			var paths []string
			rules, _ := dig(route, "spec", "rules").([]any)
			for _, r := range rules {
				matches, _ := dig(r, "matches").([]any)
				if len(matches) == 0 {
					t.Error("a rule of the public route has no match, so it takes every path")
				}
				for _, m := range matches {
					if typ := dig(m, "path", "type"); typ != "Exact" {
						t.Errorf("the public route matches a path by %v, want Exact", typ)
					}
					p, _ := dig(m, "path", "value").(string)
					paths = append(paths, p)
				}
			}
			want := []string{
				"/.well-known/oauth-authorization-server/realms/default",
				"/realms/default/.well-known/openid-configuration",
				"/realms/default/protocol/openid-connect/token",
			}
			if !slices.Equal(paths, want) {
				t.Errorf("the public route serves %v, want %v", paths, want)
			}
			job, _ := dig(findKind(t, objs, "Job", "realm-user-profile"), "spec", "template", "spec", "containers").([]any)
			if len(job) != 1 {
				t.Fatalf("Job realm-user-profile has %d containers", len(job))
			}
			command, _ := dig(job[0], "command").([]any)
			script, _ := command[len(command)-1].(string)
			for _, s := range []string{`"bruteForceProtected":true`, `"directAccessGrantsEnabled":false`, `/scope-mappings/realm`} {
				if !strings.Contains(script, s) {
					t.Errorf("the realm's Job does not set %s", s)
				}
			}
		})
	}
}

// TestPublicUploadName checks the upload name: a listener of the second
// Gateway for the Holos API's namespace alone, the client's address from the
// PROXY protocol header, a request log that has the address and not the path,
// which holds an upload's secret, and the policy on addresses.
func TestPublicUploadName(t *testing.T) {
	const host = "upload." + publicDomain
	for _, tc := range []struct {
		name, upload string
		sources      []any
	}{
		{"any address", "{}", nil},
		{"known addresses", `{sources: ["192.0.2.0/24", "198.51.100.0/24"]}`, []any{"192.0.2.0/24", "198.51.100.0/24"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			objs := publicNamesRender(t, "issuer: true, open: true, proxyProtocol: true, upload: "+tc.upload)
			var found bool
			listeners, _ := dig(findKind(t, objs, "Gateway", "public"), "spec", "listeners").([]any)
			for _, l := range listeners {
				if dig(l, "name") != "upload" {
					continue
				}
				found = true
				if h := dig(l, "hostname"); h != host {
					t.Errorf("the upload listener is for %v, want %s", h, host)
				}
				exprs, _ := dig(l, "allowedRoutes", "namespaces", "selector", "matchExpressions").([]any)
				if len(exprs) != 1 || fmt.Sprint(dig(exprs[0], "values")) != "[holos-api]" {
					t.Errorf("the upload listener admits routes from %v", exprs)
				}
			}
			if !found {
				t.Error("the second Gateway has no upload listener")
			}
			deployment, _ := dig(findKind(t, objs, "ConfigMap", "public-gateway"), "data", "deployment").(string)
			if !strings.Contains(deployment, "proxyProtocol: {}") {
				t.Errorf("the second Gateway does not take the PROXY protocol header:\n%s", deployment)
			}
			if corefile, _ := dig(findKind(t, objs, "ConfigMap", "coredns"), "data", "Corefile").(string); !strings.Contains(corefile, host) {
				t.Errorf("CoreDNS does not send %s to the site's resolvers", host)
			}

			logging, _ := dig(findKind(t, objs, "Telemetry", "public"), "spec", "accessLogging").([]any)
			if len(logging) != 1 || !strings.Contains(fmt.Sprint(logging[0]), "public-gateway-log") {
				t.Errorf("the second Gateway logs with %v", logging)
			}
			mesh, _ := dig(findKind(t, objs, "ConfigMap", "istio"), "data", "mesh").(string)
			if !strings.Contains(mesh, "name: public-gateway-log") || !strings.Contains(mesh, "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%") {
				t.Errorf("the mesh has no request log with the client's address:\n%s", mesh)
			}
			if strings.Contains(strings.ToUpper(mesh), "PATH)") {
				t.Errorf("the request log has the path, which holds an upload's secret:\n%s", mesh)
			}

			var policy map[string]any
			for _, o := range objs {
				if o["kind"] == "AuthorizationPolicy" && dig(o, "metadata", "name") == "public-upload-sources" {
					policy = o
				}
			}
			if tc.sources == nil {
				if policy != nil {
					t.Errorf("a policy on addresses renders with no sources: %v", policy)
				}
				return
			}
			if policy == nil {
				t.Fatal("no policy on addresses renders")
			}
			rules, _ := dig(policy, "spec", "rules").([]any)
			if dig(policy, "spec", "action") != "DENY" || len(rules) != 1 {
				t.Fatalf("the policy is %v", dig(policy, "spec"))
			}
			from, _ := dig(rules[0], "from").([]any)
			to, _ := dig(rules[0], "to").([]any)
			if len(from) != 1 || len(to) != 1 {
				t.Fatalf("the policy's rule is %v", rules[0])
			}
			if got, _ := dig(from[0], "source", "notRemoteIpBlocks").([]any); !slices.Equal(got, tc.sources) {
				t.Errorf("the policy denies all but %v, want %v", got, tc.sources)
			}
			if got, _ := dig(to[0], "operation", "hosts").([]any); !slices.Equal(got, []any{host, host + ":*"}) {
				t.Errorf("the policy is for the hosts %v, want the upload name alone", got)
			}
		})
	}
}

// TestPublicUploadNameNeedsAddress checks that the upload name cannot open
// where the log and the policy would not see a client's own address.
func TestPublicUploadNameNeedsAddress(t *testing.T) {
	if os.Getenv(toolsVar) == "" {
		t.Skipf("set %s=1 to render with cue and holos", toolsVar)
	}
	requireTools(t)
	dir := module(t, map[string]string{"public-names-test.cue": `package holos

clusters: shipyard: publicNames: {domain: "` + publicDomain + `", zone: "example.org", issuer: true, open: true, upload: {}}
`})
	if out, err := run(dir, "cue", "vet", "."); err == nil || !strings.Contains(out, "_uploadNeedsProxyProtocol") {
		t.Errorf("cue vet accepts an open upload name without proxyProtocol: %v\n%s", err, out)
	}
}

// TestPublicNamesOpenNeedsIssuer checks that a cluster cannot open the second
// Gateway while its issuer is still the private name.
func TestPublicNamesOpenNeedsIssuer(t *testing.T) {
	if os.Getenv(toolsVar) == "" {
		t.Skipf("set %s=1 to render with cue and holos", toolsVar)
	}
	requireTools(t)
	dir := module(t, map[string]string{"public-names-test.cue": `package holos

clusters: shipyard: publicNames: {domain: "` + publicDomain + `", zone: "example.org", open: true}
`})
	if out, err := run(dir, "cue", "vet", "."); err == nil || !strings.Contains(out, "_openNeedsIssuer") {
		t.Errorf("cue vet accepts open without issuer: %v\n%s", err, out)
	}
}
