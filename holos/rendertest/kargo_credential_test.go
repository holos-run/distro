package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	// kargoShared is the namespace of Kargo's chart whose credentials every
	// Kargo Project on the cluster reads (Kargo.sharedNamespace,
	// components/kargo.cue).
	kargoShared = "kargo-shared-resources"
	// kargoProject is the platform's own Kargo Project and its namespace
	// (Promotion.kargo.project, components/promotion.cue).
	kargoProject = "seabank-promotion"
)

// nameOnly are the kinds that may name Kargo's shared namespace: the chart's
// namespace, its roles and its settings, the policies that reserve the name,
// and the monitoring that watches it. None of them can put a Secret there.
var nameOnly = map[string]bool{
	"ConfigMap":                 true,
	"Namespace":                 true,
	"Prometheus":                true,
	"PrometheusRule":            true,
	"Role":                      true,
	"RoleBinding":               true,
	"ValidatingAdmissionPolicy": true,
}

// sharedCredentials returns each object in docs that puts a Secret in Kargo's
// shared namespace, or lets something put one there, as <kind>/<name>. It is
// every object that names the namespace but the kinds of nameOnly, so a kind
// nobody thought of is found too, and every ClusterExternalSecret, which may
// select a namespace without naming it.
func sharedCredentials(docs map[string][]map[string]any) []string {
	var names func(v any) bool
	names = func(v any) bool {
		switch v := v.(type) {
		case string:
			return strings.Contains(v, kargoShared)
		case []any:
			return slices.ContainsFunc(v, names)
		case map[string]any:
			for k, x := range v {
				if strings.Contains(k, kargoShared) || names(x) {
					return true
				}
			}
		}
		return false
	}
	var found []string
	for _, ds := range docs {
		for _, d := range ds {
			kind, _ := d["kind"].(string)
			if kind == "ClusterExternalSecret" || !nameOnly[kind] && names(d) {
				found = append(found, fmt.Sprintf("%s/%v", kind, pfield(d, "metadata", "name")))
			}
		}
	}
	slices.Sort(found)
	return found
}

// credentialMoves are the clusters whose Kargo credential has not left the
// shared namespace yet (#Cluster.promotion.kargoCredential, holos/clusters.cue).
// The change that moves a cluster removes it here.
var credentialMoves = map[string]string{
	"ate1":     "shared",
	"marina":   "shared",
	"shipyard": "shared",
	"treasury": "both",
}

// TestKargoCredentialIsTheProjects checks the committed render of every
// cluster: nothing puts a Secret in Kargo's shared namespace, which every
// Kargo Project reads, and on a cluster that promotes, the trusted
// Organization delivers its pull robot's credential to the platform's own
// Project's namespace, under a ReferenceGrant there that names that Secret
// alone and syncs no earlier than the namespace.
func TestKargoCredentialIsTheProjects(t *testing.T) {
	committed := filepath.Join("..", "deploy", "clusters")
	clusters, err := os.ReadDir(committed)
	if err != nil {
		t.Fatal(err)
	}
	promoting := 0
	for _, c := range clusters {
		name := c.Name()
		t.Run(name, func(t *testing.T) {
			docs := promotionDocs(t, filepath.Join(committed, name, "components"))
			move := credentialMoves[name]

			var want []string
			if move != "" {
				want = []string{"Organization/trusted", "ReferenceGrant/trusted-sync"}
			}
			if got := sharedCredentials(docs); !slices.Equal(got, want) {
				t.Errorf("%v put a Secret in %s, which every Kargo Project reads, want %v: deliver it to the namespace of the Project that needs it (docs/promotion-registry.md, What is there)", got, kargoShared, want)
			}

			if _, ok := docs["kargo/stage-"+name+".yaml"]; !ok {
				return
			}
			promoting++
			if move == "shared" {
				return
			}
			var delivered []string
			for _, o := range docs["quay/organization-trusted.yaml"] {
				robots, _ := pfield(o, "spec", "robots").([]any)
				for _, r := range robots {
					secrets, _ := pfield(r, "secrets").([]any)
					for _, s := range secrets {
						if pfield(s, "namespace") == kargoProject {
							delivered = append(delivered, fmt.Sprintf("%v %v %v %v", pfield(r, "name"), pfield(r, "role"), pfield(s, "format"), pfield(s, "name")))
						}
					}
				}
			}
			if !slices.Equal(delivered, []string{"sync read Kargo trusted-sync"}) {
				t.Errorf("the trusted Organization delivers %q to %s, want the pull robot's Kargo credential alone", delivered, kargoProject)
			}
			var grants []string
			for _, ds := range docs {
				for _, d := range ds {
					if pfield(d, "kind") != "ReferenceGrant" || pfield(d, "metadata", "namespace") != kargoProject {
						continue
					}
					grants = append(grants, fmt.Sprint(pfield(d, "metadata", "annotations", "argocd.argoproj.io/sync-wave"), pfield(d, "spec", "from"), pfield(d, "spec", "to")))
				}
			}
			if want := []string{"1[map[group:quay.holos.run kind:Organization namespace:quay]] [map[group: kind:Secret name:trusted-sync]]"}; !slices.Equal(grants, want) {
				t.Errorf("the grants in %s are %q, want %q", kargoProject, grants, want)
			}
		})
	}
	if promoting == 0 {
		t.Error("no cluster promotes")
	}
}

// TestSharedCredentialsFound checks that sharedCredentials finds each way to
// put a Secret in the shared namespace, and none in what only names it.
func TestSharedCredentialsFound(t *testing.T) {
	in := func(kind string) map[string]any {
		return map[string]any{"kind": kind, "metadata": map[string]any{"name": "x", "namespace": kargoShared}}
	}
	for _, kind := range []string{"Secret", "ExternalSecret", "ReferenceGrant", "SealedSecret"} {
		if got := sharedCredentials(map[string][]map[string]any{"f": {in(kind)}}); !slices.Equal(got, []string{kind + "/x"}) {
			t.Errorf("a %s there: found %v", kind, got)
		}
	}
	org := map[string]any{"kind": "Organization", "metadata": map[string]any{"name": "x", "namespace": "quay"},
		"spec": map[string]any{"robots": []any{map[string]any{"secrets": []any{map[string]any{"namespace": kargoShared, "name": "s"}}}}}}
	selected := map[string]any{"kind": "ClusterExternalSecret", "metadata": map[string]any{"name": "x"}}
	for _, d := range []map[string]any{org, selected} {
		if got := sharedCredentials(map[string][]map[string]any{"f": {d}}); len(got) != 1 {
			t.Errorf("%v: found %v", d, got)
		}
	}
	if got := sharedCredentials(map[string][]map[string]any{"f": {in("Role"), in("RoleBinding"), {"kind": "Secret", "metadata": map[string]any{"name": "x", "namespace": kargoProject}}}}); len(got) != 0 {
		t.Errorf("found %v, want nothing", got)
	}
}
