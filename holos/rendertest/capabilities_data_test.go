package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// dataGroup is the API group of the objects that capabilities-controller writes
// beside each Database and Cache (Capabilities.data,
// components/capabilities.cue).
const dataGroup = "data.capabilities.holos.run"

// dataServers are the kinds of dataGroup, each with its definition and the port
// of its server.
var dataServers = map[string]struct{ definition, port string }{
	"PostgresDatabase": {"capabilities-postgres-database", "5432"},
	"ValkeyCache":      {"capabilities-valkey-cache", "6379"},
}

// TestHolosAPICapabilitiesData checks what the platform renders for the
// databases and the caches of a project, on each cluster whose kro-child-guard
// leaves their children to a guard of their own:
//
//   - Substrate's egress gateway is in the mesh, since the rule on each server
//     knows it by its identity there. Out of the mesh, no workload could reach
//     one;
//   - in a site's render, which has the component, the two policies that KRO's
//     guards leave the children to are there and bound to Deny, and holos-api's
//     kinds guard leaves them out too;
//   - each definition denies its server's port to all but its own namespace and
//     the egress gateway, and no definition writes a Secret or a namespace;
//   - the caches' definition lets those two in by name too, for a project that
//     refuses everybody else. The databases' leaves that to the policy of each
//     project's namespace (TestProjectCallers);
//   - a certificate request is held to the namespaces of the projects that the
//     databases or the caches are offered to, and none is empty, which would be
//     every namespace.
//
// The garage site's workflow runs the tests of its own components by the prefix
// TestHolosAPI, so this one has it.
func TestHolosAPICapabilitiesData(t *testing.T) {
	root := filepath.Join("..", "deploy", "clusters")
	site := os.Getenv(siteRenderVar)
	if site != "" {
		root = filepath.Join(site, "clusters")
	}
	guards, err := filepath.Glob(filepath.Join(root, "*", "components", "kro", "validatingadmissionpolicy-kro-child-guard.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	on := 0
	for _, guard := range guards {
		raw, err := os.ReadFile(guard)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), dataGroup) {
			continue
		}
		on++
		dir := filepath.Dir(filepath.Dir(guard))
		cluster := filepath.Base(filepath.Dir(dir))

		meshed := false
		for _, o := range decodeAll(t, filepath.Join(dir, "substrate")) {
			if o["kind"] == "Deployment" && field(o, "metadata", "name") == "atenet-egress" {
				meshed = field(o, "spec", "template", "metadata", "labels", "istio.io/dataplane-mode") == "ambient"
			}
		}
		if !meshed {
			t.Errorf("%s: the egress gateway is not in the mesh, so no workload reaches a database or a cache", cluster)
		}
		if site == "" {
			continue
		}

		policies, denied, held := map[string]bool{}, map[string]bool{}, 0
		definitions := map[string]map[string]any{}
		for _, o := range decodeAll(t, filepath.Join(dir, "capabilities")) {
			name := fmt.Sprint(field(o, "metadata", "name"))
			switch o["kind"] {
			case "ValidatingAdmissionPolicy":
				policies[name] = field(o, "spec", "failurePolicy") == "Fail"
			case "ValidatingAdmissionPolicyBinding":
				denied[fmt.Sprint(field(o, "spec", "policyName"))] = fmt.Sprint(field(o, "spec", "validationActions")) == "[Deny]"
			case "CertificateRequestPolicy":
				held++
				if in, _ := field(o, "spec", "selector", "namespace", "matchNames").([]any); len(in) == 0 || strings.Contains(fmt.Sprint(in), "*") {
					t.Errorf("%s: the CertificateRequestPolicy %s holds for the namespaces %v, want the projects by name", cluster, name, in)
				}
			case "ResourceGraphDefinition":
				if field(o, "spec", "schema", "group") == dataGroup {
					definitions[fmt.Sprint(field(o, "spec", "schema", "kind"))] = o
				}
			}
		}
		for _, p := range []string{"kro-capabilities-guard", "kro-capabilities-kinds-guard"} {
			if !policies[p] || !denied[p] {
				t.Errorf("%s: KRO's guards leave the servers of the databases and the caches to %s, which is there and fails closed %v and is bound to Deny %v, want both", cluster, p, policies[p], denied[p])
			}
		}
		if len(definitions) == 0 || held == 0 {
			t.Errorf("%s: capabilities renders %d definitions of %s and %d rules for their certificates, want some of each", cluster, len(definitions), dataGroup, held)
		}
		for kind, o := range definitions {
			want, ok := dataServers[kind]
			if !ok || field(o, "metadata", "name") != want.definition {
				t.Errorf("%s: %v defines %s, want one of %v", cluster, field(o, "metadata", "name"), kind, dataServers)
				continue
			}
			closed, callers := false, []string(nil)
			resources, _ := field(o, "spec", "resources").([]any)
			for _, r := range resources {
				tpl, _ := field(r.(map[string]any), "template").(map[string]any)
				switch tpl["kind"] {
				case "Secret", "Namespace", "ClusterRole", "ClusterRoleBinding":
					t.Errorf("%s: %s writes a %s", cluster, want.definition, tpl["kind"])
				case "AuthorizationPolicy":
					if field(tpl, "spec", "action") == "ALLOW" {
						callers = append(callers, allowed(tpl)...)
						continue
					}
					closed = field(tpl, "spec", "action") == "DENY" &&
						fmt.Sprint(field(tpl, "spec", "rules")) == "[map[from:[map[source:map[notNamespaces:[${schema.metadata.namespace}] notPrincipals:[cluster.local/ns/ate-system/sa/atenet-egress]]]] to:[map[operation:map[ports:["+want.port+"]]]]]]"
				}
			}
			if !closed {
				t.Errorf("%s: %s does not deny port %s to all but its own namespace and the egress gateway", cluster, want.definition, want.port)
			}
			var let []string
			if kind == "ValkeyCache" {
				let = []string{"${schema.metadata.namespace} on any port", egressIdentity + " on " + want.port}
			}
			if !slices.Equal(callers, let) {
				t.Errorf("%s: %s lets in %q, want %q", cluster, want.definition, callers, let)
			}
		}

		raw, err = os.ReadFile(filepath.Join(dir, "holos-api", "validatingadmissionpolicy-kro-holos-api-kinds-guard.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), dataGroup) {
			t.Errorf("%s: kro-holos-api-kinds-guard does not leave out the children of %s, so it refuses them", cluster, dataGroup)
		}
	}
	if on == 0 {
		t.Error("no cluster's kro-child-guard names " + dataGroup + ", want marina's")
	}
}
