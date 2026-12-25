package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// workloadsPrincipal is capabilities-controller, which makes the workloads
// (Capabilities.controller, components/capabilities.cue), as Substrate knows it.
const workloadsPrincipal = "user:system:serviceaccount:capabilities:capabilities-controller"

// TestHolosAPIWorkloads checks what the platform renders for the workloads of a
// project (Capabilities, components/capabilities.cue), on each cluster whose
// router admits capabilities-controller:
//
//   - some claim's Atespace names it as an editor, and in each such claim the
//     rule on Substrate's shim leaves workload-* and capability-*, the store of
//     the project's buckets, out, and it is bound to its
//     ClusterRole for a project's Secrets; in no other claim is it bound;
//   - each such claim, and no other, has a part of the zone of the workloads'
//     URLs, *.<claim>.workloads.<domain>: a listener that admits the routes of
//     the namespace capabilities alone, and a route to the controller's gate;
//   - in a site's render, which has the component, the shim's Gateway denies
//     both, whoever asks, the controller has the map of how to connect to the
//     kinds of others and may get those kinds, a policy refuses the
//     fields of a pod template that a workload cannot honour, the Deployment runs one replica and never two,
//     the logs' APIService names a Service of the controller's namespace, the
//     controller opens the way to the telemetry gateway where the cluster has
//     one and nowhere else, and the gate has a Keycloak client of its own, whose one redirect URI is on
//     the zone's sign-in host;
//   - the static sites' gate has another client and never names an actor
//     of these. Each gate decides alone when its actors sleep, so an actor of
//     both would be suspended while it is used.
//
// Without the first and the DENY, a person whose token the claim's rule admits
// could reach a workload past its sign-in, with any X-Auth-Request-Email.
//
// The garage site's workflow runs the tests of its own components by the prefix
// TestHolosAPI, so this one has it.
func TestHolosAPIWorkloads(t *testing.T) {
	root := filepath.Join("..", "deploy", "clusters")
	site := os.Getenv(siteRenderVar)
	if site != "" {
		root = filepath.Join(site, "clusters")
	}
	routers, err := filepath.Glob(filepath.Join(root, "*", "components", "substrate", "deployment-atenet-router.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	on := 0
	for _, router := range routers {
		if !slices.Contains(allowedIDs(t, router), "spiffe://cluster.local/ns/capabilities/sa/capabilities-controller") {
			continue
		}
		on++
		dir := filepath.Dir(filepath.Dir(router))
		cluster := filepath.Base(filepath.Dir(dir))
		claims, err := filepath.Glob(filepath.Join(dir, "project-*"))
		if err != nil {
			t.Fatal(err)
		}
		edited := 0
		for _, c := range claims {
			name := strings.TrimPrefix(filepath.Base(c), "project-")
			edits, bound, guarded, listens, routed := false, false, false, false, false
			zone := "[*." + name + ".workloads." + cluster + "."
			for _, o := range decodeAll(t, c) {
				switch o["kind"] {
				case "ListenerSet":
					if field(o, "metadata", "name") == "workloads-project-"+name {
						l := fmt.Sprint(field(o, "spec", "listeners"))
						listens = strings.Contains(l, "values:[capabilities]") && strings.Contains(l, "hostname:"+zone[1:])
					}
				case "HTTPRoute":
					hosts := fmt.Sprint(field(o, "spec", "hostnames"))
					if strings.Contains(hosts, ".workloads.") {
						routed = strings.HasPrefix(hosts, zone) && field(o, "metadata", "namespace") == "capabilities" &&
							fmt.Sprint(field(o, "spec", "rules")) == "[map[backendRefs:[map[name:capabilities-gate port:80]]]]"
					} else if field(o, "metadata", "namespace") == "capabilities" {
						t.Errorf("%s: project-%s sends %s to the workloads' gate", cluster, name, hosts)
					}
				case "Atespace":
					edits = strings.Contains(fmt.Sprint(field(o, "spec", "editors")), workloadsPrincipal)
				case "RoleBinding":
					if field(o, "roleRef", "name") == "capabilities-controller-project" {
						bound = field(o, "metadata", "namespace") == name
					}
				case "AuthorizationPolicy":
					if field(o, "metadata", "name") == "project-"+name && field(o, "metadata", "namespace") == "substrate-shim" {
						guarded = strings.Contains(fmt.Sprint(field(o, "spec", "rules")), "workload-* capability-*")
					}
				}
			}
			if edits {
				edited++
			}
			if edits != bound || edits != guarded || edits != listens || edits != routed {
				t.Errorf("%s: in project-%s capabilities-controller edits the atespace %v, is bound to its role %v, has its actors left out on the shim %v, and its gate has a listener %v and a route %v, want all or none", cluster, name, edits, bound, guarded, listens, routed)
			}
		}
		if edited == 0 {
			t.Errorf("%s: the router admits capabilities-controller, but it edits no claim's atespace", cluster)
		}
		if site == "" {
			continue
		}
		denied, one, logs, client, opens := false, false, false, false, false
		names, denies := false, false
		// What the controller reads the map of the kinds of others with
		// (#ProvidesConnect): the file, the kinds in it, and those it may get.
		reads, inMap, gets := false, "", ""
		_, err = os.Stat(filepath.Join(dir, telemetryGateway))
		gateway := err == nil
		for _, o := range decodeAll(t, filepath.Join(dir, "capabilities")) {
			// The programs that connect repositories, that set up projects, that make Temporal namespaces, that open hosts, that hold the callers and that back up servers are others, beside the gate. So is all in the namespace of the one that signs images.
			if name := fmt.Sprint(field(o, "metadata", "name")); strings.HasPrefix(name, "capabilities-repositories") || strings.HasPrefix(name, "capabilities-projects") || strings.HasPrefix(name, "capabilities-temporal") || strings.HasPrefix(name, "capabilities-hosts") || strings.HasPrefix(name, "capabilities-access") || strings.HasPrefix(name, "capabilities-backups") || field(o, "metadata", "namespace") == "seabank-image-signer" {
				continue
			}
			switch o["kind"] {
			case "AuthorizationPolicy":
				denied = field(o, "metadata", "namespace") == "substrate-shim" && field(o, "spec", "action") == "DENY" &&
					fmt.Sprint(field(o, "spec", "rules")) == "[map[to:[map[operation:map[hosts:[workload-* capability-*]]]]]]"
			case "Deployment":
				one = fmt.Sprint(field(o, "spec", "replicas")) == "1" && field(o, "spec", "strategy", "type") == "Recreate"
				reads = strings.Contains(fmt.Sprint(field(o, "spec", "template", "spec", "containers")), "--provides-file=/etc/capabilities/provides/provides.json")
				opens = strings.Contains(fmt.Sprint(field(o, "spec", "template", "spec", "containers")), "--telemetry-gateway=opentelemetry-gateway.opentelemetry-collector.svc.cluster.local")
			case "Client":
				uris := fmt.Sprint(field(o, "spec", "redirectUris"))
				client = field(o, "spec", "clientId") == "capabilities-gate" && field(o, "spec", "ownAudience") == true &&
					strings.HasPrefix(uris, "[https://signin.workloads."+cluster+".") && strings.HasSuffix(uris, "/oauth2/callback]") && !strings.Contains(uris, " ")
			case "ConfigMap":
				if s, ok := field(o, "data", "provides.json").(string); ok {
					var kinds map[string]any
					if err := json.Unmarshal([]byte(s), &kinds); err != nil {
						t.Errorf("%s: the map of kinds: %v", cluster, err)
					}
					inMap = strings.Join(slices.Sorted(maps.Keys(kinds)), " ")
				}
			case "ClusterRole":
				if field(o, "metadata", "name") == "capabilities-controller-provides" {
					var names []string
					for _, r := range field(o, "rules").([]any) {
						if v := fmt.Sprint(field(r, "verbs")); v != "[get]" {
							t.Errorf("%s: the controller may %s a kind of others, want get alone", cluster, v)
						}
						names = append(names, strs(field(r, "resources"))[0]+"."+strs(field(r, "apiGroups"))[0])
					}
					slices.Sort(names)
					gets = strings.Join(names, " ")
				}
			case "ValidatingAdmissionPolicy":
				// A platform replaces the variables of a limit. These it must not.
				if field(o, "metadata", "name") == "capabilities-fields-workloads" {
					names = strings.Contains(fmt.Sprint(field(o, "spec", "variables")), "'spec.template.spec.containers['")
				}
			case "ValidatingAdmissionPolicyBinding":
				if field(o, "spec", "policyName") == "capabilities-fields-workloads" {
					denies = fmt.Sprint(field(o, "spec", "validationActions")) == "[Deny]"
				}
			case "APIService":
				logs = field(o, "spec", "service", "namespace") == "capabilities"
			}
		}
		if !denied || !one || !logs || !client {
			t.Errorf("%s: capabilities renders the DENY of the controller's actors on the shim %v, one replica at a time %v, the logs' APIService %v and the gate's client %v, want all", cluster, denied, one, logs, client)
		}
		if !reads || !strings.Contains(inMap, "clusters.postgresql.cnpg.io") || gets != inMap {
			t.Errorf("%s: the controller reads the map of kinds %v, with %q, and may get %q, want the same kinds, and CloudNativePG's Cluster among them", cluster, reads, inMap, gets)
		}
		if !names || !denies {
			t.Errorf("%s: a policy names the fields of a template that a workload cannot honour %v, and is bound to refuse them %v, want both", cluster, names, denies)
		}
		if opens != gateway {
			t.Errorf("%s: the controller opens the way to the telemetry gateway %v, and the cluster has one %v", cluster, opens, gateway)
		}
		for _, o := range decodeAll(t, filepath.Join(dir, "holos-api")) {
			switch s := fmt.Sprint(o["spec"]); {
			case o["kind"] == "Client" && (field(o, "spec", "clientId") == "capabilities-gate" || strings.Contains(s, ".workloads.")),
				o["kind"] == "AuthorizationPolicy" && (strings.Contains(s, "workload-") || strings.Contains(s, "capability-")):
				t.Errorf("%s: the %s %v of holos-api takes a part of the workloads' gate", cluster, o["kind"], field(o, "metadata", "name"))
			}
		}
	}
	if on == 0 {
		t.Error("no cluster's router admits capabilities-controller, want marina's")
	}
}
