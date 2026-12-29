package rendertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// exampleCluster is the cluster that the tests of the foundation read. It takes
// the foundation but for the components in notOnExample, and nobody runs it
// (clusters.cue).
const (
	exampleCluster = "estuary"

	// exampleDomain is the domain of its names (sites.coast).
	exampleDomain = "estuary.example.internal"
)

// clusterDomain is the domain of the names of cluster, the example cluster or
// one of the site's.
func clusterDomain(cluster string) string {
	if cluster == exampleCluster {
		return exampleDomain
	}
	return cluster + "." + site.domain
}

// clusterOpening is how cluster's entry starts in the CUE of data, or "" when data has
// none. A name with a dash is quoted.
func clusterOpening(data, cluster string) string {
	for _, name := range []string{cluster, strconv.Quote(cluster)} {
		if s := "\nclusters: " + name + ": {\n"; strings.Contains(data, s) {
			return s
		}
	}
	return ""
}

// clusterFile is the file of the module that has cluster's entry, by its name in
// holos/: clusters.cue, or the site's own <cluster>.cue.
func clusterFile(t *testing.T, cluster string) string {
	t.Helper()
	for _, name := range []string{"clusters.cue", cluster + ".cue"} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err == nil && clusterOpening(string(data), cluster) != "" {
			return name
		}
	}
	t.Fatalf("neither clusters.cue nor %s.cue has an entry of %s", cluster, cluster)
	return ""
}

// withoutSetting is the file of cluster's entry without the one text in its
// settings that matches re, for module.
func withoutSetting(t *testing.T, cluster, re string) map[string]string {
	t.Helper()
	file := clusterFile(t, cluster)
	data, err := os.ReadFile(filepath.Join("..", file))
	if err != nil {
		t.Fatal(err)
	}
	opening := clusterOpening(string(data), cluster)
	before, rest, found := strings.Cut(string(data), opening)
	settings, after, ended := strings.Cut(rest, "\n}\n")
	if !found || !ended {
		t.Fatalf("%s has no settings of %s", file, cluster)
	}
	settings = opening + settings + "\n}\n"
	return map[string]string{file: before + without(t, settings, re) + after}
}

// withoutPin is the pins of cluster without its pin of key, for module.
func withoutPin(t *testing.T, cluster, key string) map[string]string {
	t.Helper()
	file := filepath.Join("pins", cluster+".cue")
	data, err := os.ReadFile(filepath.Join("..", file))
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{file: without(t, string(data), `(?s)\n\t`+key+`: \{\n.*?\n\t\}\n`)}
}

// without is s without the one text that matches re, which starts and ends with
// a line break.
func without(t *testing.T, s, re string) string {
	t.Helper()
	found := regexp.MustCompile(re).FindAllString(s, -1)
	if len(found) != 1 {
		t.Fatalf("%d matches of %q, want one", len(found), re)
	}
	return strings.Replace(s, found[0], "\n", 1)
}

func objectKey(o map[string]any) string {
	md, _ := o["metadata"].(map[string]any)
	return fmt.Sprintf("%v/%v", o["kind"], md["name"])
}

// findKind is the object of kind and name in objects.
func findKind(t *testing.T, objects []map[string]any, kind, name string) map[string]any {
	t.Helper()
	for _, o := range objects {
		if o["kind"] == kind && o["metadata"].(map[string]any)["name"] == name {
			return o
		}
	}
	t.Fatalf("no %s %s in the render", kind, name)
	return nil
}

// plural is a kind's resource, as the API server names it for the kinds an
// App's children are.
func plural(kind string) string {
	k := strings.ToLower(kind)
	switch {
	case strings.HasSuffix(k, "s"):
		return k + "es"
	case strings.HasSuffix(k, "ey"), strings.HasSuffix(k, "ay"):
		return k + "s"
	}
	if strings.HasSuffix(k, "y") {
		return strings.TrimSuffix(k, "y") + "ies"
	}
	return k + "s"
}

// asChild is a copy of o as KRO writes it for the instance app of the given
// instance kind and group, with the labels KRO sets.
func asChild(o map[string]any, kind, group, app string) map[string]any {
	var out map[string]any
	b, _ := json.Marshal(o)
	_ = json.Unmarshal(b, &out)
	md := out["metadata"].(map[string]any)
	labels, _ := md["labels"].(map[string]any)
	if labels == nil {
		labels = map[string]any{}
	}
	labels["applyset.kubernetes.io/part-of"] = "applyset-" + strings.ToLower(kind) + "-" + app + "-v1"
	labels["kro.run/instance-kind"] = kind
	labels["kro.run/instance-group"] = group
	labels["kro.run/instance-name"] = app
	md["labels"] = labels
	return out
}

func findObject(objects []map[string]any, kind, name string) map[string]any {
	for _, o := range objects {
		if o["kind"] == kind && meta(o)["name"] == name {
			return o
		}
	}
	return nil
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// strs is a YAML list of strings, or nil.
func strs(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// renderedObject is the fields of a rendered object the test reads.
type renderedObject struct {
	APIVersion string            `yaml:"apiVersion"`
	Kind       string            `yaml:"kind"`
	Type       string            `yaml:"type"`
	Data       map[string]string `yaml:"data"`
	Metadata   struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Labels      map[string]string `yaml:"labels"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	RoleRef struct {
		Kind string `yaml:"kind"`
		Name string `yaml:"name"`
	} `yaml:"roleRef"`
	Subjects []struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"subjects"`
	Rules []struct {
		APIGroups     []string `yaml:"apiGroups"`
		Resources     []string `yaml:"resources"`
		ResourceNames []string `yaml:"resourceNames"`
		Verbs         []string `yaml:"verbs"`
	} `yaml:"rules"`
	Spec struct {
		Name    string `yaml:"name"`
		Project string `yaml:"project"`
		Source  struct {
			Path string `yaml:"path"`
		} `yaml:"source"`
		Editors                    []string `yaml:"editors"`
		OrganizationRef            string   `yaml:"organizationRef"`
		Visibility                 string   `yaml:"visibility"`
		NamespaceResourceBlacklist []struct {
			Group string `yaml:"group"`
			Kind  string `yaml:"kind"`
		} `yaml:"namespaceResourceBlacklist"`
		NamespaceResourceWhitelist []struct {
			Group string `yaml:"group"`
			Kind  string `yaml:"kind"`
		} `yaml:"namespaceResourceWhitelist"`
		ClusterResourceWhitelist []struct {
			Group string `yaml:"group"`
			Kind  string `yaml:"kind"`
		} `yaml:"clusterResourceWhitelist"`
		Template struct {
			Spec struct {
				Containers []struct {
					Image string `yaml:"image"`
					Env   []struct {
						Name  string `yaml:"name"`
						Value string `yaml:"value"`
					} `yaml:"env"`
					Ports []struct {
						Name          string `yaml:"name"`
						ContainerPort int    `yaml:"containerPort"`
					} `yaml:"ports"`
				} `yaml:"containers"`
			} `yaml:"spec"`
		} `yaml:"template"`
		Ports []struct {
			Name       string `yaml:"name"`
			Port       int    `yaml:"port"`
			TargetPort string `yaml:"targetPort"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

// readRenderedObjects decodes every object in the YAML files of dir.
func readRenderedObjects(t *testing.T, dir string) []renderedObject {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var objects []renderedObject
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o renderedObject
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			objects = append(objects, o)
		}
	}
	return objects
}

// readYAMLMap decodes the one object in the YAML file at path.
func readYAMLMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := yaml.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return out
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pinFlag reports whether pins/<cluster>.cue sets field: true in the block of
// pin, such as holosAuthenticator's groupGrantsOnly.
func pinFlag(t *testing.T, cluster, pin, field string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)\n\t` + pin + `: \{\n.*?\n\t\}\n`).FindString(string(data))
	return regexp.MustCompile(`\n\t\t` + field + `: +true\n`).MatchString(block)
}

// readDocs decodes every object in the YAML files of dir as a map.
func readDocs(t *testing.T, dir string) []map[string]any {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var docs []map[string]any
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var d map[string]any
			if err := dec.Decode(&d); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			if d != nil {
				docs = append(docs, d)
			}
		}
	}
	return docs
}

// field is the value at path in d, or nil.
func field(d any, path ...string) any {
	for _, p := range path {
		m, ok := d.(map[string]any)
		if !ok {
			return nil
		}
		d = m[p]
	}
	return d
}

// find is the object of kind and name in docs, or nil.
func find(docs []map[string]any, kind, name string) map[string]any {
	for _, d := range docs {
		if d["kind"] == kind && field(d, "metadata", "name") == name {
			return d
		}
	}
	return nil
}

// committedOn are the objects of components in the committed render of cluster.
func committedOn(t *testing.T, cluster string, components ...string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range components {
		out = append(out, decodeAll(t, filepath.Join("..", "deploy", "clusters", cluster, "components", c))...)
	}
	return out
}
