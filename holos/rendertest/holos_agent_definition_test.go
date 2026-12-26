package rendertest

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// holosAgentComponent is the holos-agent component's directory.
var holosAgentComponent = filepath.Join("..", "components", "holos-agent")

// holosAgentVersion matches a release of holos-run/agent without its v, a
// prerelease too.
const holosAgentVersion = `[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?`

// holosAgentPin matches a cluster's pin of it, pins.holosAgent.
var holosAgentPin = regexp.MustCompile(`holosAgent: version: "(` + holosAgentVersion + `)"`)

// holosAgentClusters are the clusters that name the holos-agent component:
// every garage cluster of clusters.cue that runs KRO.
var holosAgentClusters = []string{"marina", "shipyard"}

// TestHolosAgentVendorChecksums checks that each vendored holos-agent-rgd.yaml
// in components/holos-agent/vendor/<version>/ has the sha256 that
// holos-agent.cue's _holosAgentChecksums lists for it, the one vendor.sh
// printed when it downloaded the release's asset, and that it lists no
// version that is not vendored. So a hand edit of the vendored definition,
// which the component renders unmodified, fails here as well as in the
// render.
func TestHolosAgentVendorChecksums(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(holosAgentComponent, "holos-agent.cue"))
	if err != nil {
		t.Fatal(err)
	}
	entry := regexp.MustCompile(`^\t"(` + holosAgentVersion + `)": "sha256:([0-9a-f]{64})"$`)
	listed := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if m := entry.FindStringSubmatch(line); m != nil {
			listed[m[1]] = m[2]
		}
	}

	dirs, err := filepath.Glob(filepath.Join(holosAgentComponent, "vendor", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no vendored release")
	}
	for _, dir := range dirs {
		v := filepath.Base(dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() != "holos-agent-rgd.yaml" {
				t.Errorf("vendor/%s/%s: vendor.sh vendors holos-agent-rgd.yaml alone", v, e.Name())
			}
		}
		want, ok := listed[v]
		if !ok {
			t.Errorf("vendor/%s: holos-agent.cue lists no sha256 for it", v)
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "holos-agent-rgd.yaml"))
		if err != nil {
			t.Error(err)
			continue
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("vendor/%s/holos-agent-rgd.yaml: sha256:%s, holos-agent.cue lists sha256:%s", v, got, want)
		}
	}
	for v := range listed {
		if _, err := os.Stat(filepath.Join(holosAgentComponent, "vendor", v)); err != nil {
			t.Errorf("holos-agent.cue lists a sha256 for %s, which is not vendored", v)
		}
	}
}

// TestHolosAgentDefinitionRender checks the committed render of the
// holos-agent component: it renders on the clusters that run KRO and on no
// other, and on each it is the vendored definition of the release the
// cluster pins, with the annotation that keeps Argo CD from pruning it, one
// ResourceGraphDefinition holos-agent of the namespaced kind HolosAgent.
func TestHolosAgentDefinitionRender(t *testing.T) {
	rendered, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "holos-agent"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range rendered {
		got = append(got, filepath.Base(filepath.Dir(filepath.Dir(d))))
	}
	slices.Sort(got)
	if !slices.Equal(got, holosAgentClusters) {
		t.Errorf("holos-agent renders on %v, want %v, the clusters that run KRO", got, holosAgentClusters)
	}

	for _, cluster := range holosAgentClusters {
		t.Run(cluster, func(t *testing.T) {
			pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
			if err != nil {
				t.Fatal(err)
			}
			m := holosAgentPin.FindSubmatch(pins)
			if m == nil {
				t.Fatalf("pins/%s.cue sets no holosAgent version", cluster)
			}
			vendored, err := os.ReadFile(filepath.Join(holosAgentComponent, "vendor", string(m[1]), "holos-agent-rgd.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			if err := yaml.Unmarshal(vendored, &want); err != nil {
				t.Fatal(err)
			}
			want["metadata"].(map[string]any)["annotations"] = map[string]any{syncOptions: keep}

			dir := filepath.Join("..", "deploy", "clusters", cluster, "components", "holos-agent")
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 1 || files[0].Name() != "resourcegraphdefinition-holos-agent.yaml" {
				t.Fatalf("holos-agent renders %d files, want resourcegraphdefinition-holos-agent.yaml alone", len(files))
			}
			rgd := findKind(t, decodeAll(t, dir), "ResourceGraphDefinition", "holos-agent")
			if !reflect.DeepEqual(rgd, want) {
				t.Errorf("the rendered definition is not the vendored one of %s with the annotation %s: %s", m[1], syncOptions, keep)
			}

			schema := field(rgd, "spec", "schema").(map[string]any)
			if schema["group"] != holosAgentGroup || schema["kind"] != holosAgentKind || schema["scope"] != "Namespaced" {
				t.Errorf("the definition is of %v %v, %v; want %s %s, Namespaced", schema["group"], schema["kind"], schema["scope"], holosAgentGroup, holosAgentKind)
			}
		})
	}
}

// TestHolosAgentDefinitionCheck checks that the holos-agent component refuses
// to render a vendored definition the kro component's guard of a
// HolosAgent's children is not written for (Problems,
// components/holos-agent): it changes the vendored file in a copy of the
// module, one change at a time, renders marina's holos-agent, and expects the
// render to fail with the sentence each change gives.
//
// It runs only with RENDERTEST_TOOLS=1, as TestKROProviderGuard does.
func TestHolosAgentDefinitionCheck(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()

	pins, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	m := holosAgentPin.FindSubmatch(pins)
	if m == nil {
		t.Fatal("pins/marina.cue sets no holosAgent version")
	}
	file := filepath.Join("components", "holos-agent", "vendor", string(m[1]), "holos-agent-rgd.yaml")
	vendored, err := os.ReadFile(filepath.Join("..", file))
	if err != nil {
		t.Fatal(err)
	}
	render := func(dir string) (string, error) {
		return run(dir, "holos", "render", "component", "./components/holos-agent",
			"-t", "clusterName=marina", "-t", "holos_component_name=holos-agent", "--write-to", "rendered")
	}

	t.Run("vendored", func(t *testing.T) {
		dir := module(t, map[string]string{file: string(vendored)})
		if out, err := render(dir); err != nil {
			t.Fatalf("holos render component holos-agent: %v:\n%s", err, out)
		}
	})

	vendoredText := string(vendored)
	replace := func(old, new string) func(string) (string, bool) {
		return func(s string) (string, bool) {
			return strings.Replace(s, old, new, 1), strings.Contains(s, old)
		}
	}
	// cut removes the text from the line from to the line to, not including it.
	cut := func(from, to string) func(string) (string, bool) {
		return func(s string) (string, bool) {
			i, j := strings.Index(s, from), strings.Index(s, to)
			if i < 0 || j < i {
				return s, false
			}
			return s[:i] + s[j:], true
		}
	}
	_, doc, _ := strings.Cut(vendoredText, "\n---\n")
	for _, c := range []struct {
		name string
		edit func(string) (string, bool)
		want []string
	}{
		{"sha256", replace("# The Holos agent", "# A Holos agent"), []string{"vendor.sh vendored"}},
		{"second document", func(s string) (string, bool) {
			return s + "---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: extra\n", true
		}, []string{"has 2 documents, not one"}},
		{"shadowed definition", func(s string) (string, bool) {
			t, ok := replace("---\napiVersion: kro.run/v1alpha1\n", "---\n")(s)
			return t + "---\n" + strings.Replace(doc, "\n  name: holos-agent\n", "\n  name: shadow\n", 1), ok
		}, []string{"has 2 documents, not one", "is no apiVersion ResourceGraphDefinition holos-agent"}},
		{"name", replace("\n  name: holos-agent\n  labels:", "\n  name: other-agent\n  labels:"), []string{"is kro.run/v1alpha1 ResourceGraphDefinition other-agent, not kro.run/v1alpha1 ResourceGraphDefinition holos-agent"}},
		{"group", replace("group: console.holos.run", "group: example.com"), []string{"has schema.group example.com, not console.holos.run"}},
		{"kind", replace("kind: HolosAgent\n    group:", "kind: Agent\n    group:"), []string{"has schema.kind Agent, not HolosAgent"}},
		{"version", replace("apiVersion: v1alpha1\n    kind: HolosAgent", "apiVersion: v1beta1\n    kind: HolosAgent"), []string{"has schema.apiVersion v1beta1, not v1alpha1"}},
		{"plural", replace("plural: holosagents", "plural: agents"), []string{"has schema.plural agents, not holosagents"}},
		{"scope", replace("scope: Namespaced", "scope: Cluster"), []string{"has schema.scope Cluster, not Namespaced"}},
		{"child id", replace("id: networkPolicy", "id: policy"), []string{"has a child policy, which the guard does not admit", "has no child networkPolicy"}},
		{"missing child", cut("    - id: networkPolicy\n", "    - id: statefulSet\n"), []string{"has 4 resources, not 5", "has no child networkPolicy"}},
		{"resource field", replace("    - id: serviceAccount\n", "    - id: serviceAccount\n      readyWhen:\n        - ${true}\n"), []string{"gives serviceAccount the field readyWhen"}},
		{"child name", replace("name: holos-agent-status", "name: agent-status"), []string{"renders statusConfigMap as ConfigMap agent-status, not ConfigMap holos-agent-status"}},
		{"namespace", replace("\n        metadata:\n          name: holos-agent\n", "\n        metadata:\n          name: holos-agent\n          namespace: kube-system\n"), []string{"names a namespace for serviceAccount"}},
		{"role", replace("name: admin", "name: cluster-admin"), []string{"binds ClusterRole cluster-admin, not the ClusterRole admin"}},
		{"subject", replace("- kind: ServiceAccount\n            name: holos-agent\n", "- kind: ServiceAccount\n            name: default\n"), []string{"binds ServiceAccount default in ${schema.metadata.namespace}, not the ServiceAccount holos-agent"}},
		{"subject namespace", replace("namespace: ${schema.metadata.namespace}", "namespace: kube-system"), []string{"binds ServiceAccount holos-agent in kube-system, not the ServiceAccount holos-agent in ${schema.metadata.namespace}"}},
		{"subject count", replace("            namespace: ${schema.metadata.namespace}\n", "            namespace: ${schema.metadata.namespace}\n          - kind: Group\n            name: system:authenticated\n"), []string{"binds 2 subjects, not the ServiceAccount holos-agent alone"}},
		{"pod expression", replace("            spec:\n              serviceAccountName: holos-agent\n", "            spec: ${schema.spec.pod}\n            unused:\n              serviceAccountName: holos-agent\n"), []string{"has no pod spec at statefulSet spec.template.spec that is not an expression"}},
		{"image", replace("image: ghcr.io/holos-run/agent@sha256:", "image: ghcr.io/holos-run/agent:latest #"), []string{"runs ghcr.io/holos-run/agent:latest in containers, not ghcr.io/holos-run/agent pinned by digest"}},
		{"init container", replace("              containers:\n", "              initContainers:\n                - name: init\n                  image: busybox\n              containers:\n"), []string{"runs busybox in initContainers, not ghcr.io/holos-run/agent pinned by digest"}},
		{"ephemeral container", replace("              containers:\n", "              ephemeralContainers:\n                - name: debug\n                  image: busybox\n              containers:\n"), []string{"has ephemeral containers"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tampered, ok := c.edit(vendoredText)
			if !ok {
				t.Fatalf("the vendored definition has nothing for the change %s to change", c.name)
			}
			dir := module(t, map[string]string{file: tampered})
			out, err := render(dir)
			if err == nil {
				t.Fatalf("holos-agent rendered a definition with the change %s", c.name)
			}
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("the render failed without %q:\n%s", want, tail(out, 2000))
				}
			}
		})
	}
}
