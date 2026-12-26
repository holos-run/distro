package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The platform's services that a project lets in (ProjectCallers,
// components/project-callers.cue), as a policy names them, and the policy of a
// project's databases.
const (
	egressIdentity   = "cluster.local/ns/ate-system/sa/atenet-egress"
	operatorIdentity = "cluster.local/ns/cnpg-system/sa/cloudnative-pg"
	databaseCallers  = "platform-callers-databases"
	otherProjects    = "refuse-other-projects"
	metricsIdentity  = "cluster.local/ns/prometheus-projects/sa/prometheus-projects"

	alertsIdentity = "cluster.local/ns/prometheus-projects/sa/alertmanager-projects"

	// scrapes and alerts are what closes adds for the Prometheus of the projects and
	// for their Alertmanager.
	scrapes = " and " + metricsIdentity
	alerts  = " and " + alertsIdentity
)

// watchedProjects are the projects of the cluster that clusters.cue does not close
// yet (#Cluster.watchedProjects).
func watchedProjects(t *testing.T, cluster string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "\nclusters: "+cluster+": {\n")
	if !ok {
		t.Fatalf("clusters.cue has no cluster %s", cluster)
	}
	block, _, _ := strings.Cut(rest, "\n}")
	_, list, ok := strings.Cut(block, "\n\twatchedProjects: [")
	if !ok {
		return nil
	}
	list, _, _ = strings.Cut(list, "]")
	return strings.FieldsFunc(list, func(r rune) bool { return strings.ContainsRune("\", \n\t", r) })
}

// closes is the one namespace whose pods an ALLOW policy lets in at every pod of
// its own namespace, with scrapes and alerts when it lets those two in too,
// or what the policy says when it is not such a policy.
func closes(policy map[string]any) string {
	spec, _ := field(policy, "spec").(map[string]any)
	got := allowed(policy)
	if len(spec) != 2 || spec["action"] != "ALLOW" {
		return fmt.Sprint(spec)
	}
	if len(got) == 0 {
		return fmt.Sprint(spec)
	}
	name := strings.TrimSuffix(got[0], " on any port")
	switch strings.Join(got[1:], ", ") {
	case "":
		return name
	case metricsIdentity + " on any port":
		return name + scrapes
	case metricsIdentity + " on any port, " + alertsIdentity + " on any port":
		return name + scrapes + alerts
	}
	return fmt.Sprint(spec)
}

// TestProjectsAreClosed checks, on each cluster, that the namespace of every claim
// refuses every other namespace, unless the cluster still watches who calls the
// claim, and that a claim of either kind is in the mesh, where ztunnel enforces it.
func TestProjectsAreClosed(t *testing.T) {
	clusters := globbed(t, filepath.Join("..", "deploy", "clusters", "*"))
	closed := 0
	for _, dir := range clusters {
		cluster := filepath.Base(dir)
		watched := watchedProjects(t, cluster)
		others := ""
		if fileExists(filepath.Join(dir, "components", projectMetrics)) {
			others = scrapes
			// The Alertmanager calls a project where the cluster lists a Service of one.
			if openToAlerts(t, dir) {
				others += alerts
			}
		}
		for _, project := range globbed(t, filepath.Join(dir, "components", "project-*")) {
			objects := decodeAll(t, project)
			for _, ns := range ofKind(objects, "Namespace") {
				name := fmt.Sprint(field(ns, "metadata", "name"))
				if field(ns, "metadata", "labels", "istio.io/dataplane-mode") != "ambient" {
					t.Errorf("%s: claim %s is not in the mesh, so no policy holds for its pods", cluster, name)
				}
				policy := find(objects, "AuthorizationPolicy", otherProjects)
				if slices.Contains(watched, name) {
					if policy != nil {
						t.Errorf("%s: claim %s is watched (watchedProjects, clusters.cue) and closed", cluster, name)
					}
					continue
				}
				if policy == nil {
					t.Errorf("%s: claim %s has no AuthorizationPolicy %s, and the cluster does not watch it", cluster, name, otherProjects)
					continue
				}
				closed++
				if got := closes(policy); got != name+others || field(policy, "metadata", "namespace") != name {
					t.Errorf("%s: claim %s's %s lets in %s, want %s alone", cluster, name, otherProjects, got, name+others)
				}
			}
		}
	}
	if closed == 0 {
		t.Error("no closed claim in the committed render")
	}
}

// allowed are the callers that an ALLOW policy lets in, each as "<who> on <ports>".
// A source or an operation of any other shape is in the list as it is written.
func allowed(policy map[string]any) []string {
	var out []string
	rules, _ := field(policy, "spec", "rules").([]any)
	for _, r := range rules {
		who, ports := fmt.Sprint(field(r, "from")), "any port"
		if from, _ := field(r, "from").([]any); len(from) == 1 {
			if source, _ := field(from[0], "source").(map[string]any); len(source) == 1 {
				for _, k := range []string{"namespaces", "principals"} {
					if l, _ := source[k].([]any); len(l) == 1 {
						who = fmt.Sprint(l[0])
					}
				}
			}
		}
		if to := field(r, "to"); to != nil {
			ports = fmt.Sprint(to)
			if l, _ := to.([]any); len(l) == 1 {
				if op, _ := field(l[0], "operation").(map[string]any); len(op) == 1 && op["ports"] != nil {
					ports = strings.Trim(fmt.Sprint(op["ports"]), "[]")
				}
			}
		}
		out = append(out, who+" on "+ports)
	}
	return out
}

// TestProjectCallers checks, on each cluster, that the namespace of every claim lets
// the platform's services in at the claim's databases, by name and by port, and
// that each service has the identity that the rule names: CloudNativePG's
// operator runs in the mesh as that ServiceAccount, and Substrate's egress
// gateway is let in exactly where it is in the mesh. An identity that no pod has
// would leave a claim's database without its operator, which never calls it Ready.
func TestProjectCallers(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	claims := 0
	for _, dir := range clusters {
		cluster := filepath.Base(dir)
		operator := find(committedOn(t, cluster, "cloudnative-pg"), "Deployment", "cloudnative-pg")
		pod := field(operator, "spec", "template")
		if got := fmt.Sprintf("cluster.local/ns/%v/sa/%v", field(operator, "metadata", "namespace"), field(pod, "spec", "serviceAccountName")); got != operatorIdentity {
			t.Errorf("%s: CloudNativePG's operator is %s in the mesh, want %s", cluster, got, operatorIdentity)
		}
		if field(pod, "metadata", "labels", "istio.io/dataplane-mode") != "ambient" {
			t.Errorf("%s: CloudNativePG's operator is not in the mesh, so no rule can name it", cluster)
		}

		meshed := false
		if len(globbed(t, filepath.Join(dir, "components", "substrate"))) > 0 {
			egress := find(committedOn(t, cluster, "substrate"), "Deployment", "atenet-egress")
			meshed = field(egress, "spec", "template", "metadata", "labels", "istio.io/dataplane-mode") == "ambient"
		}

		for _, project := range globbed(t, filepath.Join(dir, "components", "project-*")) {
			objects := decodeAll(t, project)
			for _, ns := range ofKind(objects, "Namespace") {
				name := fmt.Sprint(field(ns, "metadata", "name"))
				claims++
				policy := find(objects, "AuthorizationPolicy", databaseCallers)
				if policy == nil {
					t.Errorf("%s: claim %s has no AuthorizationPolicy %s", cluster, name, databaseCallers)
					continue
				}
				if field(policy, "metadata", "namespace") != name || field(policy, "spec", "action") != "ALLOW" ||
					fmt.Sprint(field(policy, "spec", "selector")) != "map[matchLabels:map[cnpg.io/podRole:instance]]" {
					t.Errorf("%s: claim %s's %s is %v, want an ALLOW on its databases' pods", cluster, name, databaseCallers, policy)
				}
				want := []string{name + " on any port"}
				if meshed {
					want = append(want, egressIdentity+" on 5432")
				}
				want = append(want, operatorIdentity+" on 8000")
				if got := allowed(policy); !slices.Equal(got, want) {
					t.Errorf("%s: claim %s's databases let in %q, want %q", cluster, name, got, want)
				}
			}
		}
	}
	if claims == 0 {
		t.Error("no claim in the committed render")
	}
}

func globbed(t *testing.T, pattern string) []string {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

// openToAlerts is whether the Alertmanager of the projects may connect to the pods
// of a project on the cluster whose render is in dir.
func openToAlerts(t *testing.T, dir string) bool {
	t.Helper()
	policy := findObject(decodeAll(t, filepath.Join(dir, "components", projectMetrics)), "CiliumNetworkPolicy", "alertmanager-projects-receivers")
	egress, _ := field(policy, "spec", "egress").([]any)
	return slices.ContainsFunc(egress, func(e any) bool {
		return strings.Contains(fmt.Sprint(field(e, "toPorts")), "port:15008")
	})
}
