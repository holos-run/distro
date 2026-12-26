package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// syncWaves is the sync wave of each component's Application in the rendered
// components of a cluster, deploy/clusters/<cluster>/components, by name.
func syncWaves(t *testing.T, components string) map[string]int {
	t.Helper()
	waves := map[string]int{}
	for _, o := range readRenderedObjects(t, filepath.Join(components, "argocd-apps")) {
		if o.Kind != "Application" {
			continue
		}
		w, err := strconv.Atoi(o.Metadata.Annotations["argocd.argoproj.io/sync-wave"])
		if err != nil {
			t.Fatalf("%s: Application %s: sync wave: %v", components, o.Metadata.Name, err)
		}
		waves[o.Metadata.Name] = w
	}
	if len(waves) == 0 {
		t.Fatalf("%s: no Application", components)
	}
	return waves
}

// maker is what a component makes that another may need first: a namespace, or
// a kind, by its CustomResourceDefinition.
type maker struct{ namespace, group, kind string }

func (m maker) String() string {
	if m.namespace != "" {
		return "namespace " + m.namespace
	}
	return "kind " + m.kind + "." + m.group
}

// syncOrderProblems returns each object of a component in objects, the
// rendered objects by component, that is of a kind, or in a namespace, that
// another component makes at the same sync wave or a later one.
func syncOrderProblems(waves map[string]int, objects map[string][]map[string]any) []string {
	str := func(o any, keys ...string) string {
		s, _ := dig(o, keys...).(string)
		return s
	}
	makers := map[maker]string{}
	for _, c := range slices.Sorted(maps.Keys(objects)) {
		for _, o := range objects[c] {
			switch str(o, "kind") {
			case "Namespace":
				makers[maker{namespace: str(o, "metadata", "name")}] = c
			case "CustomResourceDefinition":
				makers[maker{group: str(o, "spec", "group"), kind: str(o, "spec", "names", "kind")}] = c
			}
		}
	}
	problems := map[string]bool{}
	for c, os := range objects {
		for _, o := range os {
			group, _, ok := strings.Cut(str(o, "apiVersion"), "/")
			if !ok {
				group = ""
			}
			for _, need := range []maker{
				{namespace: str(o, "metadata", "namespace")},
				{group: group, kind: str(o, "kind")},
			} {
				by, ok := makers[need]
				if ok && by != c && waves[by] >= waves[c] {
					problems[fmt.Sprintf("%s, at wave %d, needs the %s, which %s makes at wave %d", c, waves[c], need, by, waves[by])] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(problems))
}

// syncChains are orders the manifests do not show, which registry.cue's
// comments state: each component comes at a later wave than the one before it
// in its chain, on every cluster that takes both.
var syncChains = [][]string{
	// The network, DNS, then Argo CD, which syncs the rest.
	{"cilium", "coredns", "argocd", "cert-manager"},
	// The private CA, up to the mesh, which mounts its bundle.
	{"cert-manager", "approver-policy", "private-ca", "trust-manager", "private-ca-bundle", "istiod", "istio-cni", "ztunnel", "ingress-gateway"},
	{"private-ca", "cloudnative-pg", "keycloak"},
	{"private-ca", "external-secrets", "ceph-csi-rbd"},
	{"management-namespaces", "ceph-csi-rbd"},
	// Storage before every component that claims a volume.
	{"ceph-csi-rbd", "rustfs", "keycloak", "seabank-controller", "keycloak-realm", "seabank-authenticator", "headlamp"},
	{"local-path", "rustfs"},
	{"ceph-csi-rbd", "data-store", "temporal-test"},
	{"external-secrets", "data-store"},
	{"ingress-gateway", "hello"},
	{"ingress-gateway", "start"},
	{"keycloak-realm", "secrets-manager"},
	{"keycloak-realm", "toolhive"},
	{"toolhive-crds", "toolhive-operator", "toolhive"},
	{"rustfs", "substrate", "substrate-shim", "kagent"},
	{"external-secrets", "substrate", "agentgateway"},
	// The registry, the check before the sync, then the promotions.
	{"keycloak-realm", "quay", "kyverno", "kargo"},
	{"quay", "holos-broker"},
	// The scanner after its database's operator and the registry it scans.
	{"cloudnative-pg", "quay", "clair"},
	// KRO and the definitions, before the claims.
	{"kro", "console-project-root", "holos-broker"},
	{"kro", "holos-agent"},
	{"keycloak-realm", "temporal", "temporal-worker-controller"},
	{"temporal", "render-worker"},
	{"cloudnative-pg", "keycloak-realm", "temporal-test"},
	{"cloudnative-pg", "keycloak-realm", "temporal-production"},
	{"temporal-worker-controller-crds", "temporal-worker-controller"},
	{"kagent-crds", "kagent"},
	// The monitoring's kinds before the components that render a monitor, and
	// the stack after its certificate's issuer and its volumes' class.
	{"prometheus-operator-crds", "cloudnative-pg"},
	{"prometheus-operator-crds", "external-secrets"},
	{"private-ca", "kube-prometheus-stack"},
	{"ceph-csi-rbd", "kube-prometheus-stack"},
	{"prometheus-operator-crds", "victoria-logs"},
	{"private-ca", "victoria-logs"},
	{"ceph-csi-rbd", "victoria-logs"},
	{"private-ca-bundle", "opentelemetry-collector"},
	// The door after the program that writes the keys it checks tokens with.
	{"opentelemetry-collector", "telemetry-reader", "opentelemetry-gateway"},
	// The Prometheus of the projects after its operator and its certificate's issuer.
	{"kube-prometheus-stack", "prometheus-projects"},
	{"private-ca", "prometheus-projects"},
	// The dashboards after the operator that runs them, their client's Instance, and
	// the namespace of the platform's own.
	{"perses-operator", "perses"},
	{"keycloak-realm", "perses"},
	{"kube-prometheus-stack", "perses"},
	// The key of the alerts' receiver is made in the Secrets Manager.
	{"secrets-manager", "kube-prometheus-stack"},
}

// beforeClaims and afterClaims are the components on each side of every
// claim's.
var (
	beforeClaims = []string{"quay", "seabank-authenticator", "substrate-shim", "holos-agent", "console-project-root", "holos-broker", "temporal-worker-controller", "kyverno", "kargo", "prometheus-projects"}
	afterClaims  = []string{"coder", "kagent"}
)

// chainProblems returns each pair of neighbours in chains, of those waves has,
// whose second is not at a later wave than its first.
func chainProblems(waves map[string]int, chains [][]string) []string {
	var problems []string
	for _, chain := range chains {
		last := ""
		for _, c := range chain {
			if _, ok := waves[c]; !ok {
				continue
			}
			if last != "" && waves[c] <= waves[last] {
				problems = append(problems, fmt.Sprintf("%s, at wave %d, must come after %s, at wave %d", c, waves[c], last, waves[last]))
			}
			last = c
		}
	}
	return problems
}

// TestSyncLevels checks the sync waves of the committed render of every
// cluster, which come from the registry's levels (registryLevels,
// registry.cue):
//
//   - a component comes after each one whose namespace or kind it renders an
//     object of, after those the chains name, and on its side of the claims;
//   - the root Application is alone at the last wave.
func TestSyncLevels(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no cluster in the committed tree")
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(dir))
		t.Run(cluster, func(t *testing.T) {
			waves := syncWaves(t, dir)
			objects := map[string][]map[string]any{}
			chains := slices.Clone(syncChains)
			for c := range waves {
				objects[c] = decodeAll(t, filepath.Join(dir, c))
				if strings.HasPrefix(c, "project-") {
					for _, b := range beforeClaims {
						chains = append(chains, []string{b, c})
					}
					for _, a := range afterClaims {
						chains = append(chains, []string{c, a})
					}
				}
			}
			problems := syncOrderProblems(waves, objects)
			for _, p := range problems {
				if !isSite(cluster) || !slices.Contains(site.syncOrder, p) {
					t.Error(p)
				}
			}
			if isSite(cluster) {
				for _, p := range site.syncOrder {
					if !slices.Contains(problems, p) {
						t.Errorf("no exception (site.syncOrder) is needed any more: %s", p)
					}
				}
			}
			for _, p := range chainProblems(waves, chains) {
				t.Error(p)
			}

			at := componentsAt(waves)
			last := slices.Max(slices.Collect(maps.Keys(at)))
			if !slices.Equal(at[last], []string{"argocd-apps"}) {
				t.Errorf("the last wave, %d, holds %v, want argocd-apps alone", last, at[last])
			}
		})
	}
}

// componentsAt is the components at each sync wave of waves.
func componentsAt(waves map[string]int) map[int][]string {
	at := map[int][]string{}
	for c, w := range waves {
		at[w] = append(at[w], c)
	}
	return at
}

// TestSyncLevelHoles checks that no wave of the committed render of a cluster
// is unused, but for a siteOnly entry's the cluster takes, which has its wave
// to itself: promote reads such a hole as the place of the site's component
// (cmd/promote, A site's own components). It runs cue, to know those entries.
func TestSyncLevelHoles(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue on PATH", toolsVar)
	}
	out, err := run("..", "cue", "export", ".", "--out", "json", "-e",
		`{for N, R in clusterRegistry {(N): [for C in R if C.siteOnly {clusterWaves[N].waves[C.name]}]}}`)
	if err != nil {
		t.Fatalf("cue export: %v:\n%s", err, out)
	}
	var siteOnly map[string][]int
	if err := json.Unmarshal([]byte(out), &siteOnly); err != nil {
		t.Fatalf("cue export: %v:\n%s", err, out)
	}
	if len(siteOnly) == 0 {
		t.Fatal("cue export: no cluster")
	}
	for cluster, holes := range siteOnly {
		at := componentsAt(syncWaves(t, filepath.Join("..", "deploy", "clusters", cluster, "components")))
		for w := range slices.Max(slices.Collect(maps.Keys(at))) {
			// A site's own render of its cluster has the component there.
			if hole := slices.Contains(holes, w) && !slices.Contains(site.owns, cluster); hole == (len(at[w]) > 0) {
				t.Errorf("%s: wave %d holds %v, and a siteOnly entry's place there is %v", cluster, w, at[w], hole)
			}
		}
	}
}

// TestSyncOrderProblems checks that each of TestSyncLevels' checks reports
// what it is for.
func TestSyncOrderProblems(t *testing.T) {
	objects := map[string][]map[string]any{
		"maker": {
			{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "ns"}},
			{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "spec": map[string]any{
				"group": "example.com", "names": map[string]any{"kind": "Widget"},
			}},
		},
		"in-namespace": {{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"namespace": "ns"}}},
		"of-kind":      {{"apiVersion": "example.com/v1", "kind": "Widget", "metadata": map[string]any{}}},
	}
	for name, tc := range map[string]struct {
		waves map[string]int
		want  int
	}{
		"after":  {map[string]int{"maker": 0, "in-namespace": 1, "of-kind": 1}, 0},
		"beside": {map[string]int{"maker": 1, "in-namespace": 1, "of-kind": 1}, 2},
		"before": {map[string]int{"maker": 2, "in-namespace": 1, "of-kind": 3}, 1},
	} {
		if got := syncOrderProblems(tc.waves, objects); len(got) != tc.want {
			t.Errorf("%s: %d problems, want %d: %v", name, len(got), tc.want, got)
		}
	}
	chain := [][]string{{"a", "absent", "b"}}
	if got := chainProblems(map[string]int{"a": 0, "b": 1}, chain); len(got) != 0 {
		t.Errorf("a chain in order: %v", got)
	}
	if got := chainProblems(map[string]int{"a": 1, "b": 1}, chain); len(got) != 1 {
		t.Errorf("a chain at one wave: %v, want one problem", got)
	}
}
