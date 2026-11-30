package rendertest

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// crdOnlySuffix names the components that render only
// CustomResourceDefinitions, such as kagent-crds and toolhive-crds.
const crdOnlySuffix = "-crds"

// componentProblems returns what is wrong with the rendered components under
// root, deploy/clusters: every component directory but those named
// *-crds holds at least one object that is not a CustomResourceDefinition,
// and a machines-api directory holds the machines-api Deployment.
//
// An error in a component's CUE resources can make the render drop them
// without failing, leaving only the files the component vendors, such as
// machines-api's CRDs; Argo CD would then prune the rest from the cluster.
func componentProblems(t *testing.T, root string) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(root, "*", "components", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no components under %s", root)
	}
	var problems []string
	for _, dir := range dirs {
		objects := 0 // not CustomResourceDefinitions
		names := map[string]bool{}
		files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			dec := yaml.NewDecoder(bytes.NewReader(data))
			for {
				var o struct {
					Kind     string `yaml:"kind"`
					Metadata struct {
						Name string `yaml:"name"`
					} `yaml:"metadata"`
				}
				if err := dec.Decode(&o); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatalf("%s: %v", f, err)
				}
				if o.Kind != "" && o.Kind != "CustomResourceDefinition" {
					objects++
				}
				names[o.Kind+"/"+o.Metadata.Name] = true
			}
		}
		rel, _ := filepath.Rel(root, dir)
		name := filepath.Base(dir)
		if !strings.HasSuffix(name, crdOnlySuffix) && objects == 0 {
			problems = append(problems, rel+" renders no object but CustomResourceDefinitions")
		}
		if name == "machines-api" && !names["Deployment/machines-api"] {
			problems = append(problems, rel+" renders no machines-api Deployment")
		}
	}
	return problems
}

// TestEveryComponentRendersItsObjects checks the committed tree.
func TestEveryComponentRendersItsObjects(t *testing.T) {
	for _, p := range componentProblems(t, filepath.Join("..", "deploy", "clusters")) {
		t.Error(p)
	}
}

// TestComponentProblemsFindsADroppedRender checks the check: a machines-api
// directory left with only its CRDs, as a dropped resources generator leaves
// it, is reported, and a *-crds component is not.
func TestComponentProblemsFindsADroppedRender(t *testing.T) {
	root := t.TempDir()
	crd := "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata:\n  name: machines.machines.holos.run\n"
	for _, dir := range []string{"machines-api", "kagent-crds"} {
		path := filepath.Join(root, "marina", "components", dir)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "customresourcedefinition-x.yaml"), []byte(crd), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Join(componentProblems(t, root), "\n")
	for _, want := range []string{
		"marina/components/machines-api renders no object but CustomResourceDefinitions",
		"marina/components/machines-api renders no machines-api Deployment",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("problems %q lack %q", got, want)
		}
	}
	if strings.Contains(got, "kagent-crds") {
		t.Errorf("a *-crds component was reported: %q", got)
	}
}
