package rendertest

import (
	"fmt"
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
)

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
