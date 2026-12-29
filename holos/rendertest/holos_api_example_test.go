package rendertest

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// packageRegistry is where the packages of the examples are, as render.sh says it.
const packageRegistry = "packages.holos.run=quay.io/holos-run"

// exampleOverlay is the files of examples/<name>/holos, which a fork copies over
// holos/, by their names there.
func exampleOverlay(t *testing.T, name string) map[string]string {
	t.Helper()
	files := map[string]string{}
	overlay := filepath.Join("..", "..", "examples", name, "holos")
	err := filepath.WalkDir(overlay, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		name, err := filepath.Rel(overlay, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		files[name] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// holosAPIExample is a copy of the module with the files of examples/holos-api and a change of the
// example cluster: it takes the Holos API, and has a plain registry in place of
// Quay, so none of the components that need Quay. extra is more CUE of the
// component, or empty.
func holosAPIExample(t *testing.T, extra string) string {
	t.Helper()
	files := exampleOverlay(t, "holos-api")
	if extra != "" {
		files[filepath.Join("components", "holos-api", "extra-test.cue")] = "package holos\n\n" + extra + "\n"
	}

	// edit puts new in place of the first old after the entry of the cluster.
	edit := func(name, entry string, change ...string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		before, after, found := strings.Cut(string(data), entry)
		if !found {
			t.Fatalf("%s has no %q", name, entry)
		}
		for i := 0; i < len(change); i += 2 {
			if !strings.Contains(after, change[i]) {
				t.Fatalf("%s has no %q after %q", name, change[i], entry)
			}
			after = strings.Replace(after, change[i], change[i+1], 1)
		}
		files[name] = before + entry + after
	}
	edit("clusters.cue", "\nclusters: "+exampleCluster+": {\n",
		"\tcomponents: [\n", "\tcomponents: [\n\t\t\"holos-api\",\n",
		"\t\t\"render-worker\",\n", "",
		"\t\t\"kargo\",\n", "",
		"\t\t\"clair\",\n", "",
		"\tregistry: quay: {}\n", "\tregistry: plain: host: \"registry.example.com\"\n",
	)
	edit(filepath.Join("pins", exampleCluster+".cue"), "\npins: "+exampleCluster+": {\n",
		"", "\tholosAPI: {enabled: true, impersonation: true}\n",
	)
	return module(t, files)
}

// TestHolosAPIExample checks that a fork with no site directory gets the Holos API
// with the files of examples/holos-api, on a cluster that runs no Quay: the image is
// the package's own, or a copy that the fork names, and a misspelled value stops the
// render (docs/packages.md).
//
// It gets the package from its registry. A site's own tests run in a tree that
// has its own cue.mod/, so they skip it.
func TestHolosAPIExample(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue, holos, helm and kubectl on PATH", toolsVar)
	}
	if site.cluster != "" {
		t.Skip("the site pins its own modules")
	}
	requireTools(t)
	if os.Getenv("CUE_REGISTRY") == "" {
		t.Setenv("CUE_REGISTRY", packageRegistry)
	}

	deployment := filepath.Join("deploy", "clusters", exampleCluster, "components", "holos-api", "deployment-holos-api.yaml")
	image := func(t *testing.T, dir string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, deployment))
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(`(?m)^ *(?:- )?image: (\S+)$`).FindSubmatch(data)
		if m == nil {
			t.Fatalf("no image in %s", data)
		}
		return string(m[1])
	}
	component := func(dir string) (string, error) {
		return run(dir, "holos", "render", "component", "./components/holos-api",
			"-t", "clusterName="+exampleCluster, "-t", "holos_component_name=holos-api", "--write-to", "deploy")
	}

	// As render.sh runs it, while no cluster takes the component yet.
	t.Run("vets", func(t *testing.T) {
		dir := module(t, exampleOverlay(t, "holos-api"))
		if out, err := run(dir, append(vetEverything(t), "./components/holos-api")...); err != nil {
			t.Fatalf("vet.sh: %v:\n%s", err, out)
		}
	})

	t.Run("renders with no Quay", func(t *testing.T) {
		dir := holosAPIExample(t, "")
		for _, args := range [][]string{
			{"cue", "vet", "-c", "."},
			{"holos", "render", "platform", "--selector", "cluster=" + exampleCluster},
		} {
			if out, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
			}
		}
		if got := image(t, dir); !strings.HasPrefix(got, "ghcr.io/holos-run/holos-api:v") || !strings.Contains(got, "@sha256:") {
			t.Errorf("the image is %s, want the package's own, by digest", got)
		}
		tree := filepath.Join(dir, "deploy", "clusters", exampleCluster)
		if _, err := os.Stat(filepath.Join(tree, "components", "argocd-apps", "application-holos-api.yaml")); err != nil {
			t.Errorf("no Application of holos-api: %v", err)
		}
		if fileExists(filepath.Join(tree, "components", "quay")) {
			t.Error("the cluster has Quay")
		}
		for _, o := range decodeAll(t, filepath.Join(tree, "components", "holos-api")) {
			if s := mustJSON(t, o); strings.Contains(s, "quay") || strings.Contains(s, "imagePullSecrets") {
				t.Errorf("%s needs Quay: %s", objectKey(o), s)
			}
		}
	})

	t.Run("takes a copy of the image", func(t *testing.T) {
		dir := holosAPIExample(t, `_api: config: image: repository: "registry.example.com/holos-api"`)
		if out, err := component(dir); err != nil {
			t.Fatalf("%v:\n%s", err, out)
		}
		if got := image(t, dir); !strings.HasPrefix(got, "registry.example.com/holos-api:v") || !strings.Contains(got, "@sha256:") {
			t.Errorf("the image is %s, want the copy, by the package's digest", got)
		}
	})

	t.Run("refuses a misspelled value", func(t *testing.T) {
		dir := holosAPIExample(t, `_api: config: image: repo: "registry.example.com/holos-api"`)
		out, err := component(dir)
		if err == nil || !strings.Contains(out, "repo: field not allowed") {
			t.Errorf("the render of a misspelled value: %v, want field not allowed:\n%s", err, out)
		}
	})
}
