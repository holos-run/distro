package rendertest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The App's definition, as marina's render has it, and the list of children a
// change removes on purpose, both relative to the repository's root.
const (
	appDefinitionFile = "holos/deploy/clusters/marina/components/app-definition/resourcegraphdefinition-app.yaml"
	appRemovalsFile   = "holos/components/project/app_removals.yaml"
)

// baseVar names the git revision whose definition is the one in force, which
// a change is compared with: main, as CI fetches it. Set, a revision that
// cannot be read is a failure; unset, the tests try origin/main and skip
// without it, as in the Go job's shallow checkout.
const baseVar = "APP_DEFINITION_BASE"

// repoRoot is the root of the repository the tests run in.
func repoRoot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Fatalf("git rev-parse --show-toplevel: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// baseRevision is the revision of the definition in force, and whether it
// was named by baseVar. It skips when baseVar is unset and origin/main
// cannot be read.
func baseRevision(t *testing.T) string {
	t.Helper()
	rev := os.Getenv(baseVar)
	named := rev != ""
	if !named {
		rev = "origin/main"
	}
	if err := exec.Command("git", "-C", repoRoot(t), "rev-parse", "--verify", "--quiet", rev+"^{commit}").Run(); err != nil {
		if named {
			t.Fatalf("%s=%s, which git cannot read: fetch it (git fetch origin main)", baseVar, rev)
		}
		t.Skipf("no %s to compare with: set %s to a revision, as CI does", rev, baseVar)
	}
	return rev
}

// gitShow is a file as it is at rev, and false if rev has no such file.
func gitShow(t *testing.T, rev, file string) ([]byte, bool) {
	t.Helper()
	cmd := exec.Command("git", "-C", repoRoot(t), "show", rev+":"+file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if strings.Contains(stderr.String(), "does not exist") || strings.Contains(stderr.String(), "exists on disk, but not in") {
			return nil, false
		}
		t.Fatalf("git show %s:%s: %v: %s", rev, file, err, stderr.String())
	}
	return out, true
}

// decodeBytes decodes every document of a YAML stream.
func decodeBytes(t *testing.T, name string, data []byte) []map[string]any {
	t.Helper()
	var objects []map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var o map[string]any
		if err := dec.Decode(&o); errors.Is(err, io.EOF) {
			return objects
		} else if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if o != nil {
			objects = append(objects, o)
		}
	}
}

// removal is an entry of app_removals.yaml: a child of the definition on
// main, by its id, that a change removes or renames on purpose.
type removal struct {
	ID     string `yaml:"id"`
	Reason string `yaml:"reason"`
}

func readRemovals(t *testing.T, data []byte) []removal {
	t.Helper()
	var f struct {
		Removals []removal `yaml:"removals"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		t.Fatalf("%s: %v", appRemovalsFile, err)
	}
	return f.Removals
}

// childObject is what a child of the definition writes, by its template:
// group, kind, namespace and name, with the schema's expressions as written.
// KRO prunes a child whose object leaves the definition.
func childObject(template map[string]any) string {
	apiVersion := fmt.Sprint(template["apiVersion"])
	group := ""
	if i := strings.LastIndex(apiVersion, "/"); i >= 0 {
		group = apiVersion[:i]
	}
	md, _ := template["metadata"].(map[string]any)
	ns, _ := md["namespace"].(string)
	name := fmt.Sprint(md["name"])
	kind := fmt.Sprint(template["kind"])
	if group != "" {
		kind += "." + group
	}
	if ns != "" {
		return kind + " " + ns + "/" + name
	}
	return kind + " " + name
}

// definitionChildren are a definition's children, their objects by id.
func definitionChildren(rgd map[string]any) map[string]string {
	out := map[string]string{}
	spec, _ := rgd["spec"].(map[string]any)
	resources, _ := spec["resources"].([]any)
	for _, r := range resources {
		m, _ := r.(map[string]any)
		id, _ := m["id"].(string)
		template, _ := m["template"].(map[string]any)
		out[id] = childObject(template)
	}
	return out
}

// schemaField is a field of the kind's schema, as KRO's simple schema
// declares it: its type, with a custom type's fields expanded under it, and
// whether it is required.
type schemaField struct {
	typ      string
	required bool
}

// simpleSchemaFields flattens a definition's spec.schema into its fields by
// path: spec's by their simple schema type ("string", "object" for a nested
// map or a custom type, "[]" and "map[string]" prefixes kept), and status's
// by name alone, since KRO infers their types from the expressions.
func simpleSchemaFields(rgd map[string]any) (map[string]schemaField, map[string]string) {
	spec, _ := rgd["spec"].(map[string]any)
	schema, _ := spec["schema"].(map[string]any)
	types, _ := schema["types"].(map[string]any)
	fields := map[string]schemaField{}
	var walk func(prefix string, m map[string]any, depth int)
	var typeOf func(path, decl string, depth int) string
	typeOf = func(path, decl string, depth int) string {
		switch {
		case strings.HasPrefix(decl, "[]"):
			return "[]" + typeOf(path+"[]", strings.TrimPrefix(decl, "[]"), depth)
		case strings.HasPrefix(decl, "map[string]"):
			return "map[string]" + typeOf(path+"{}", strings.TrimPrefix(decl, "map[string]"), depth)
		}
		if t, ok := types[decl].(map[string]any); ok && depth < 16 {
			walk(path, t, depth+1)
			return "object"
		}
		return decl
	}
	walk = func(prefix string, m map[string]any, depth int) {
		for k, v := range m {
			path := prefix + "." + k
			switch x := v.(type) {
			case map[string]any:
				fields[path] = schemaField{typ: "object"}
				walk(path, x, depth)
			case string:
				decl, markers, _ := strings.Cut(x, "|")
				f := schemaField{required: strings.Contains(markers, "required=true")}
				f.typ = typeOf(path, strings.TrimSpace(decl), depth)
				fields[path] = f
			default:
				fields[path] = schemaField{typ: fmt.Sprintf("%T", v)}
			}
		}
	}
	if s, ok := schema["spec"].(map[string]any); ok {
		walk("spec", s, 0)
	}
	status := map[string]string{}
	var walkStatus func(prefix string, m map[string]any)
	walkStatus = func(prefix string, m map[string]any) {
		for k, v := range m {
			path := prefix + "." + k
			status[path] = ""
			if x, ok := v.(map[string]any); ok {
				walkStatus(path, x)
			}
		}
	}
	if s, ok := schema["status"].(map[string]any); ok {
		walkStatus("status", s)
	}
	return fields, status
}

// definitionGate compares a change's definition, next, with the one in
// force, base, and returns what would break the Apps that exist:
//
//   - a child of base whose id is gone, or whose group, kind, namespace or
//     name changed, unless removals lists its id and main's list,
//     baseRemovals, does not: KRO prunes its object from every App;
//   - an entry of removals that main's list does not have and that names no
//     such child: an entry counts for the change that adds it, and an entry
//     an earlier change left is ignored;
//   - a field of the spec that is gone, has another type or is newly
//     required, and a field of the status that is gone: KRO refuses the
//     generated CRD's update as a breaking change, with the App kind left
//     on the old schema while the new graph serves;
//   - another group, kind, version, scope or plural: another kind, and every
//     App is left to a definition that no longer exists.
func definitionGate(base, next map[string]any, removals, baseRemovals []removal) []string {
	var problems []string
	inherited := map[removal]bool{}
	for _, r := range baseRemovals {
		inherited[r] = true
	}
	var added []removal
	for _, r := range removals {
		if !inherited[r] {
			added = append(added, r)
		}
	}
	listed := map[string]removal{}
	for _, r := range added {
		if r.ID == "" || strings.TrimSpace(r.Reason) == "" {
			problems = append(problems, fmt.Sprintf("%s: an entry needs an id and a reason: %+v", appRemovalsFile, r))
			continue
		}
		listed[r.ID] = r
	}

	before, after := definitionChildren(base), definitionChildren(next)
	used := map[string]bool{}
	var ids []string
	for id := range before {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		object := before[id]
		now, ok := after[id]
		var change string
		switch {
		case !ok:
			change = fmt.Sprintf("child %s (%s) is removed", id, object)
		case now != object:
			change = fmt.Sprintf("child %s is renamed: %s becomes %s", id, object, now)
		default:
			continue
		}
		if _, ok := listed[id]; ok {
			used[id] = true
			continue
		}
		problems = append(problems, change+": KRO deletes it from every App; if that is intended, list its id with the reason in "+appRemovalsFile)
	}
	for _, r := range added {
		if r.ID != "" && !used[r.ID] {
			problems = append(problems, fmt.Sprintf("%s adds %s, which this change does not remove or rename: list only the children the change removes", appRemovalsFile, r.ID))
		}
	}

	baseSchema, _ := base["spec"].(map[string]any)["schema"].(map[string]any)
	nextSchema, _ := next["spec"].(map[string]any)["schema"].(map[string]any)
	for _, k := range []string{"group", "kind", "apiVersion", "scope", "plural"} {
		if fmt.Sprint(baseSchema[k]) != fmt.Sprint(nextSchema[k]) {
			problems = append(problems, fmt.Sprintf("schema.%s changes from %v to %v: that is another kind, and every App of the old one is left without its definition", k, baseSchema[k], nextSchema[k]))
		}
	}

	bf, bs := simpleSchemaFields(base)
	nf, ns := simpleSchemaFields(next)
	var paths []string
	for p := range bf {
		paths = append(paths, p)
	}
	for p := range nf {
		if _, ok := bf[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	const breaking = ": KRO refuses a breaking change to the App kind's schema; add a field in its place, or a new version"
	for _, p := range paths {
		b, inBase := bf[p]
		n, inNext := nf[p]
		switch {
		case inBase && !inNext:
			problems = append(problems, fmt.Sprintf("schema field %s (%s) is removed%s", p, b.typ, breaking))
		case inBase && b.typ != n.typ:
			problems = append(problems, fmt.Sprintf("schema field %s changes type from %s to %s%s", p, b.typ, n.typ, breaking))
		case n.required && !b.required:
			problems = append(problems, fmt.Sprintf("schema field %s becomes required, which an existing App does not have%s", p, breaking))
		}
	}
	var statusPaths []string
	for p := range bs {
		if _, ok := ns[p]; !ok {
			statusPaths = append(statusPaths, p)
		}
	}
	sort.Strings(statusPaths)
	for _, p := range statusPaths {
		problems = append(problems, fmt.Sprintf("status field %s is removed%s", p, breaking))
	}
	return problems
}

// baseDefinition is the App definition at rev. A revision from before the
// definition has nothing to compare with or upgrade from: both
// TestAppDefinitionGate and TestAppDefinitionUpgrade skip, saying so, even
// with APP_UPGRADE_ENVTEST=1, since no App can exist there.
func baseDefinition(t *testing.T, rev string) []byte {
	t.Helper()
	data, ok := gitShow(t, rev, appDefinitionFile)
	if !ok {
		t.Skipf("%s predates the App definition: it has no %s, so no App of it can exist to compare with or upgrade", rev, appDefinitionFile)
	}
	return data
}

// TestAppDefinitionGate compares the committed App definition with the one
// in force on main (APP_DEFINITION_BASE, or origin/main) by definitionGate:
// no child leaves every App by accident, and the kind's schema changes only
// as KRO accepts. CI's Render job fetches main and sets the variable.
func TestAppDefinitionGate(t *testing.T) {
	rev := baseRevision(t)
	baseData := baseDefinition(t, rev)
	root := repoRoot(t)
	nextData, err := os.ReadFile(filepath.Join(root, appDefinitionFile))
	if err != nil {
		t.Fatal(err)
	}
	removalsData, err := os.ReadFile(filepath.Join(root, appRemovalsFile))
	if err != nil {
		t.Fatal(err)
	}
	base := findKind(t, decodeBytes(t, rev+":"+appDefinitionFile, baseData), "ResourceGraphDefinition", "app")
	next := findKind(t, decodeBytes(t, appDefinitionFile, nextData), "ResourceGraphDefinition", "app")
	removals := readRemovals(t, removalsData)
	var baseRemovals []removal
	if data, ok := gitShow(t, rev, appRemovalsFile); ok {
		baseRemovals = readRemovals(t, data)
	}
	for _, p := range definitionGate(base, next, removals, baseRemovals) {
		t.Error(p)
	}
	t.Logf("compared the definition with %s's: %d children before, %d after, %d listed removals", rev, len(definitionChildren(base)), len(definitionChildren(next)), len(removals))
}

// TestAppDefinitionGateCatches checks that definitionGate fails each kind of
// change it guards against, made to a copy of the committed definition, and
// passes a removal the list names.
func TestAppDefinitionGateCatches(t *testing.T) {
	base := findKind(t, committed(t, "app-definition"), "ResourceGraphDefinition", "app")
	resources := func(o map[string]any) []any { return o["spec"].(map[string]any)["resources"].([]any) }
	child := func(o map[string]any, id string) map[string]any {
		for _, r := range resources(o) {
			if r.(map[string]any)["id"] == id {
				return r.(map[string]any)
			}
		}
		t.Fatalf("no child %s", id)
		return nil
	}
	without := func(o map[string]any, id string) map[string]any {
		o = copyObject(o)
		var keep []any
		for _, r := range resources(o) {
			if r.(map[string]any)["id"] != id {
				keep = append(keep, r)
			}
		}
		o["spec"].(map[string]any)["resources"] = keep
		return o
	}
	schema := func(o map[string]any) map[string]any { return o["spec"].(map[string]any)["schema"].(map[string]any) }

	cases := []struct {
		name      string
		change    func() map[string]any
		removals  []removal
		inherited []removal // main's list
		want      string    // "" passes
	}{
		{"no change", func() map[string]any { return copyObject(base) }, nil, nil, ""},
		{"a removed child", func() map[string]any { return without(base, "configMapProject") }, nil, nil, "child configMapProject (ConfigMap ${namespaceApp.metadata.name}/project) is removed"},
		{"a removed child the list names", func() map[string]any { return without(base, "configMapProject") }, []removal{{ID: "configMapProject", Reason: "test"}}, nil, ""},
		{"a removal listed with no reason", func() map[string]any { return without(base, "configMapProject") }, []removal{{ID: "configMapProject"}}, nil, "an entry needs an id and a reason"},
		{"a renamed child", func() map[string]any {
			o := copyObject(base)
			meta(child(o, "configMapProject")["template"].(map[string]any))["name"] = "project-config"
			return o
		}, nil, nil, "child configMapProject is renamed: ConfigMap ${namespaceApp.metadata.name}/project becomes ConfigMap ${namespaceApp.metadata.name}/project-config"},
		{"a child moved to another namespace", func() map[string]any {
			o := copyObject(base)
			meta(child(o, "configMapProject")["template"].(map[string]any))["namespace"] = "machines-api"
			return o
		}, nil, nil, "child configMapProject is renamed"},
		{"a child's id renamed", func() map[string]any {
			o := copyObject(base)
			child(o, "configMapProject")["id"] = "configMapTheProject"
			return o
		}, nil, nil, "child configMapProject (ConfigMap ${namespaceApp.metadata.name}/project) is removed"},
		{"a listed removal the change does not make", func() map[string]any {
			o := copyObject(base)
			schema(o)["categories"] = []any{"machines-api", "apps"}
			return o
		}, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, nil, "which this change does not remove or rename"},
		{"an entry already on main's list", func() map[string]any {
			o := copyObject(base)
			schema(o)["categories"] = []any{"machines-api", "apps"}
			return o
		}, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, ""},
		{"a removal main's list already names, made again", func() map[string]any { return without(base, "configMapProject") }, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, "child configMapProject (ConfigMap ${namespaceApp.metadata.name}/project) is removed"},
		{"a removed spec field", func() map[string]any {
			o := copyObject(base)
			delete(schema(o)["types"].(map[string]any)["Creator"].(map[string]any), "email")
			return o
		}, nil, nil, "schema field spec.creator.email (string) is removed"},
		{"a removed top-level spec field", func() map[string]any {
			o := copyObject(base)
			delete(schema(o)["spec"].(map[string]any), "org")
			return o
		}, nil, nil, "schema field spec.org (string) is removed"},
		{"a retyped spec field", func() map[string]any {
			o := copyObject(base)
			schema(o)["spec"].(map[string]any)["org"] = `integer | required=true immutable=true description="The organization."`
			return o
		}, nil, nil, "schema field spec.org changes type from string to integer"},
		{"a field retyped to a list", func() map[string]any {
			o := copyObject(base)
			schema(o)["types"].(map[string]any)["Creator"].(map[string]any)["email"] = `[]string | required=true`
			return o
		}, nil, nil, "schema field spec.creator.email changes type from string to []string"},
		{"a new required field", func() map[string]any {
			o := copyObject(base)
			schema(o)["spec"].(map[string]any)["region"] = `string | required=true`
			return o
		}, nil, nil, "schema field spec.region becomes required"},
		{"a new optional field", func() map[string]any {
			o := copyObject(base)
			schema(o)["spec"].(map[string]any)["region"] = `string | default="marina"`
			return o
		}, nil, nil, ""},
		{"a removed status field", func() map[string]any {
			o := copyObject(base)
			delete(schema(o)["status"].(map[string]any), "namespace")
			return o
		}, nil, nil, "status field status.namespace is removed"},
		{"another kind", func() map[string]any {
			o := copyObject(base)
			schema(o)["kind"] = "Application"
			return o
		}, nil, nil, "schema.kind changes from App to Application"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := definitionGate(base, c.change(), c.removals, c.inherited)
			switch {
			case c.want == "" && len(problems) > 0:
				t.Errorf("failed, want it to pass:\n%s", strings.Join(problems, "\n"))
			case c.want != "" && len(problems) == 0:
				t.Errorf("passed, want it to fail with %q", c.want)
			case c.want != "" && !strings.Contains(strings.Join(problems, "\n"), c.want):
				t.Errorf("failed without %q:\n%s", c.want, strings.Join(problems, "\n"))
			}
		})
	}
}
