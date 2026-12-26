package rendertest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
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

// clusterDomain is the domain of the names of cluster, a garage cluster or the
// example cluster.
func clusterDomain(cluster string) string {
	if cluster == exampleCluster {
		return exampleDomain
	}
	return cluster + ".bank.internal"
}

// withoutSetting is clusters.cue without the one text in the settings of
// cluster that matches re, for module.
func withoutSetting(t *testing.T, cluster, re string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	before, rest, found := strings.Cut(string(data), "\nclusters: "+cluster+": {\n")
	settings, after, ended := strings.Cut(rest, "\n}\n")
	if !found || !ended {
		t.Fatalf("clusters.cue has no settings of %s", cluster)
	}
	settings = "\nclusters: " + cluster + ": {\n" + settings + "\n}\n"
	return map[string]string{"clusters.cue": before + without(t, settings, re) + after}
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

// walkStrings returns v with f applied to every string in it, and fails on a
// map key that holds an expression.
func walkStrings(t *testing.T, v any, f func(string) string) any {
	t.Helper()
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if strings.Contains(k, "${") {
				t.Errorf("the key %q holds an expression, which KRO does not evaluate", k)
			}
			out[k] = walkStrings(t, e, f)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = walkStrings(t, e, f)
		}
		return out
	case string:
		return f(x)
	default:
		return v
	}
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

// resourceRules are the group/resource pairs of a policy's matchConstraints,
// or of a ClusterRole's rules.
func resourceRules(t *testing.T, rules any) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	list, _ := rules.([]any)
	for _, r := range list {
		m := r.(map[string]any)
		for _, g := range m["apiGroups"].([]any) {
			for _, res := range m["resources"].([]any) {
				out[fmt.Sprintf("%v/%v", g, res)] = true
			}
		}
	}
	return out
}

// guardVariable is the CEL expression of a policy's variable.
func guardVariable(t *testing.T, policy map[string]any, name string) string {
	t.Helper()
	for _, v := range policy["spec"].(map[string]any)["variables"].([]any) {
		m := v.(map[string]any)
		if m["name"] == name {
			return m["expression"].(string)
		}
	}
	t.Fatalf("policy %v has no variable %s", policy["metadata"].(map[string]any)["name"], name)
	return ""
}

// repoRoot is the root of the repository the tests run in.
func repoRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("git rev-parse --show-toplevel: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// policyEval evaluates a ValidatingAdmissionPolicy's CEL the way the API
// server does, close enough for its own expressions: its matchConditions, then
// its variables in order, then its validations, against one request. It uses
// the CEL libraries the API server's environment has that the policies use:
// optional types and the strings and lists extensions.
type policyEval struct {
	env    *cel.Env
	policy map[string]any
	// namespaceObject is the Namespace of the request, which the API server
	// reads for a namespaced object, or nil.
	namespaceObject map[string]any
}

func newPolicyEval(t *testing.T, policy map[string]any) *policyEval {
	t.Helper()
	env, err := cel.NewEnv(
		cel.Variable("request", cel.DynType),
		cel.Variable("object", cel.DynType),
		cel.Variable("oldObject", cel.DynType),
		cel.Variable("variables", cel.DynType),
		cel.Variable("namespaceObject", cel.DynType),
		cel.OptionalTypes(),
		ext.Strings(),
		ext.Lists(),
	)
	if err != nil {
		t.Fatal(err)
	}
	return &policyEval{env: env, policy: policy}
}

func (p *policyEval) eval(t *testing.T, expr string, vars map[string]any) any {
	t.Helper()
	ast, iss := p.env.Compile(expr)
	if iss.Err() != nil {
		t.Fatalf("compiling %q: %v", expr, iss.Err())
	}
	prg, err := p.env.Program(ast)
	if err != nil {
		t.Fatalf("program %q: %v", expr, err)
	}
	out, _, err := prg.Eval(vars)
	if err != nil {
		t.Fatalf("evaluating %q: %v", expr, err)
	}
	return out.Value()
}

// admit returns whether the policy matches the request, and the messages of
// the validations it fails, empty when it admits it.
func (p *policyEval) admit(t *testing.T, request, object, oldObject map[string]any) (bool, []string) {
	t.Helper()
	spec := p.policy["spec"].(map[string]any)
	variables := map[string]any{}
	vars := map[string]any{"request": request, "object": object, "oldObject": oldObject, "variables": variables, "namespaceObject": p.namespaceObject}
	if p.namespaceObject == nil {
		vars["namespaceObject"] = nil
	}
	if object == nil {
		vars["object"] = nil
	}
	if oldObject == nil {
		vars["oldObject"] = nil
	}
	conditions, _ := spec["matchConditions"].([]any)
	for _, c := range conditions {
		if p.eval(t, c.(map[string]any)["expression"].(string), vars) != true {
			return false, nil
		}
	}
	if vs, ok := spec["variables"].([]any); ok {
		for _, v := range vs {
			m := v.(map[string]any)
			variables[m["name"].(string)] = p.eval(t, m["expression"].(string), vars)
		}
	}
	var failed []string
	for _, v := range spec["validations"].([]any) {
		m := v.(map[string]any)
		if p.eval(t, m["expression"].(string), vars) != true {
			failed = append(failed, fmt.Sprint(p.eval(t, m["messageExpression"].(string), vars)))
		}
	}
	return true, failed
}

// kroRequest is a request by KRO's ServiceAccount to write o.
func kroRequest(op string, o map[string]any) map[string]any {
	md := o["metadata"].(map[string]any)
	group, _, found := strings.Cut(fmt.Sprint(o["apiVersion"]), "/")
	if !found {
		group = ""
	}
	r := map[string]any{
		"operation": op,
		"name":      md["name"],
		"resource":  map[string]any{"group": group, "resource": plural(fmt.Sprint(o["kind"]))},
		"userInfo":  map[string]any{"username": "system:serviceaccount:kro:kro"},
	}
	if ns, ok := md["namespace"]; ok {
		r["namespace"] = ns
	} else if o["kind"] == "Namespace" {
		r["namespace"] = md["name"]
	}
	return r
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

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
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

func deepCopy(t *testing.T, m map[string]any) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal([]byte(mustJSON(t, m)), &out); err != nil {
		t.Fatal(err)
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
