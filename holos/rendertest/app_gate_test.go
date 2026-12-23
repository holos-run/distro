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
// appDefinitionsDir holds the App's definition and those it nests.
const (
	appDefinitionFile = "holos/deploy/clusters/marina/components/app-definition/resourcegraphdefinition-app.yaml"
	appDefinitionsDir = "holos/deploy/clusters/marina/components/app-definition"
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
// main, by its id, that a change removes or renames on purpose, or a whole
// definition on main, by its name, that a change removes with every child.
type removal struct {
	ID         string `yaml:"id"`
	Definition string `yaml:"definition"`
	Reason     string `yaml:"reason"`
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

// definitionChildren are the children of the App's definitions, the App's,
// those it nests and the other kinds of app's, by name, their objects by
// <definition>/<id>, each with the name of the definition it is a child in:
// a child that moves from one definition to another is removed from the
// instance of one, which KRO prunes it from, and added to the other's,
// which may not adopt it. The ids of the compositions' children are unique
// across the definitions (app.cue), but every root names its own two
// children claim and machinesAPI, so the key holds the definition.
func definitionChildren(defs map[string]map[string]any) map[string]string {
	out := map[string]string{}
	for name, rgd := range defs {
		spec, _ := rgd["spec"].(map[string]any)
		resources, _ := spec["resources"].([]any)
		for _, r := range resources {
			m, _ := r.(map[string]any)
			id, _ := m["id"].(string)
			template, _ := m["template"].(map[string]any)
			out[name+"/"+id] = name + ": " + childObject(template)
		}
	}
	return out
}

// childID is the id of a key of definitionChildren, which app_removals.yaml
// names a child by.
func childID(key string) string {
	_, id, _ := strings.Cut(key, "/")
	return id
}

// definitionsByName are the ResourceGraphDefinitions of objects by name.
func definitionsByName(objects []map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, o := range ofKind(objects, "ResourceGraphDefinition") {
		out[fmt.Sprint(meta(o)["name"])] = o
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

// definitionGate compares a change's definitions, next, with the ones in
// force, base, each the App's and those it nests by name, and returns what
// would break the Apps that exist:
//
//   - a child of base whose id is gone, or whose definition, group, kind,
//     namespace or name changed, unless removals lists its id and main's
//     list, baseRemovals, does not: KRO prunes its object from every App;
//   - an entry of removals that main's list does not have and that names no
//     such child: an entry counts for the change that adds it, and an entry
//     an earlier change left is ignored;
//   - a field of the spec that is gone, has another type or is newly
//     required, and a field of the status that is gone: KRO refuses the
//     generated CRD's update as a breaking change, with the App kind left
//     on the old schema while the new graph serves;
//   - another group, kind, version, scope or plural: another kind, and every
//     App is left to a definition that no longer exists.
//
// The schema of each definition is compared with the one of its name in
// base; a definition base does not have is new, with no instance to break,
// and one next does not have is removed with its children, which the
// removals list then names.
func definitionGate(base, next map[string]map[string]any, removals, baseRemovals []removal) []string {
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
	listedDefs := map[string]removal{}
	for _, r := range added {
		if (r.ID == "") == (r.Definition == "") || strings.TrimSpace(r.Reason) == "" {
			problems = append(problems, fmt.Sprintf("%s: an entry needs an id and a reason: %+v", appRemovalsFile, r))
			continue
		}
		if r.Definition != "" {
			listedDefs[r.Definition] = r
			continue
		}
		listed[r.ID] = r
	}
	// A definition the list names must be one the change removes whole.
	for name := range listedDefs {
		if base[name] == nil || next[name] != nil {
			problems = append(problems, fmt.Sprintf("%s names definition %s, which this change does not remove: list only a definition the change removes", appRemovalsFile, name))
		}
	}

	before, after := definitionChildren(base), definitionChildren(next)
	// A child of the compositions keeps its id when it moves to another
	// definition: find it by its id alone, as before roots had children of
	// one id.
	afterByID := map[string][]string{}
	for key := range after {
		afterByID[childID(key)] = append(afterByID[childID(key)], key)
	}
	used := map[string]bool{}
	var keys []string
	for key := range before {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		id := childID(key)
		object := before[key]
		// A child of a definition the change removes whole, as the list
		// names it, goes with it.
		if def, _, _ := strings.Cut(key, "/"); next[def] == nil {
			if _, ok := listedDefs[def]; ok {
				continue
			}
		}
		now, ok := after[key]
		if !ok && len(afterByID[id]) == 1 {
			now, ok = after[afterByID[id][0]]
		}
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

	var names []string
	for n := range base {
		if next[n] != nil {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		problems = append(problems, schemaGate(base[n], next[n])...)
	}
	return problems
}

// schemaGate compares a definition's schema in a change, next, with the one
// in force, base.
func schemaGate(base, next map[string]any) []string {
	var problems []string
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

// TestAppDefinitionGate compares the committed definitions of the App and of
// the Claim and MachinesAPI it nests with the ones in force on main (APP_DEFINITION_BASE, or origin/main) by definitionGate:
// no child leaves every App by accident, and the kind's schema changes only
// as KRO accepts. CI's App definition job fetches main and sets the variable.
func TestAppDefinitionGate(t *testing.T) {
	rev := baseRevision(t)
	baseDefinition(t, rev)
	removalsData, err := os.ReadFile(filepath.Join(repoRoot(t), appRemovalsFile))
	if err != nil {
		t.Fatal(err)
	}
	base := definitionsByName(treeAt(t, rev, appDefinitionsDir))
	next := definitionsByName(treeAt(t, "", appDefinitionsDir))
	removals := readRemovals(t, removalsData)
	var baseRemovals []removal
	if data, ok := gitShow(t, rev, appRemovalsFile); ok {
		baseRemovals = readRemovals(t, data)
	}
	for _, p := range definitionGate(base, next, removals, baseRemovals) {
		t.Error(p)
	}
	t.Logf("compared %d definitions with %s's %d: %d children before, %d after, %d listed removals", len(next), rev, len(base), len(definitionChildren(base)), len(definitionChildren(next)), len(removals))
}

// TestAppDefinitionGateCatches checks that definitionGate fails each kind of
// change it guards against, made to a copy of the committed definition, and
// passes a removal the list names.
func TestAppDefinitionGateCatches(t *testing.T) {
	committedDefs := definitionsByName(committed(t, "app-definition"))
	base := committedDefs["app"]
	claimDef := committedDefs["claim"]
	if base == nil || claimDef == nil {
		t.Fatal("the committed render has no definition app or claim")
	}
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
	// defs are the committed definitions with the App's as app and the
	// Claim's as claim.
	defs := func(app, claim map[string]any) map[string]map[string]any {
		out := map[string]map[string]any{}
		for n, o := range committedDefs {
			out[n] = o
		}
		out["app"], out["claim"] = app, claim
		return out
	}
	baseDefs := defs(base, claimDef)
	// A change to the Claim's children, or to the App's schema.
	claimChange := func(f func(o map[string]any)) func() map[string]map[string]any {
		return func() map[string]map[string]any {
			o := copyObject(claimDef)
			f(o)
			return defs(base, o)
		}
	}
	appChange := func(f func(o map[string]any)) func() map[string]map[string]any {
		return func() map[string]map[string]any {
			o := copyObject(base)
			f(o)
			return defs(o, claimDef)
		}
	}
	claimWithout := func(id string) func() map[string]map[string]any {
		return func() map[string]map[string]any { return defs(base, without(claimDef, id)) }
	}
	// withoutDef is the committed definitions but the one named.
	withoutDef := func(name string) func() map[string]map[string]any {
		return func() map[string]map[string]any {
			out := defs(base, claimDef)
			if out[name] == nil {
				t.Fatalf("the committed render has no definition %s", name)
			}
			delete(out, name)
			return out
		}
	}

	cases := []struct {
		name      string
		change    func() map[string]map[string]any
		removals  []removal
		inherited []removal // main's list
		want      string    // "" passes
	}{
		{"no change", claimChange(func(map[string]any) {}), nil, nil, ""},
		{"a removed child", claimWithout("configMapProject"), nil, nil, "child configMapProject (claim: ConfigMap ${namespaceApp.metadata.name}/project) is removed"},
		{"a removed child the list names", claimWithout("configMapProject"), []removal{{ID: "configMapProject", Reason: "test"}}, nil, ""},
		{"a removal listed with no reason", claimWithout("configMapProject"), []removal{{ID: "configMapProject"}}, nil, "an entry needs an id and a reason"},
		{"a renamed child", claimChange(func(o map[string]any) {
			meta(child(o, "configMapProject")["template"].(map[string]any))["name"] = "project-config"
		}), nil, nil, "child configMapProject is renamed: claim: ConfigMap ${namespaceApp.metadata.name}/project becomes claim: ConfigMap ${namespaceApp.metadata.name}/project-config"},
		{"a child moved to another namespace", claimChange(func(o map[string]any) {
			meta(child(o, "configMapProject")["template"].(map[string]any))["namespace"] = "machines-api"
		}), nil, nil, "child configMapProject is renamed"},
		{"a child moved to another definition", func() map[string]map[string]any {
			c := copyObject(claimDef)
			a := copyObject(base)
			a["spec"].(map[string]any)["resources"] = append(resources(a), child(c, "configMapProject"))
			return defs(a, without(c, "configMapProject"))
		}, nil, nil, "child configMapProject is renamed: claim: ConfigMap ${namespaceApp.metadata.name}/project becomes app: ConfigMap"},
		{"a child's id renamed", claimChange(func(o map[string]any) {
			child(o, "configMapProject")["id"] = "configMapTheProject"
		}), nil, nil, "child configMapProject (claim: ConfigMap ${namespaceApp.metadata.name}/project) is removed"},
		{"a listed removal the change does not make", appChange(func(o map[string]any) {
			schema(o)["categories"] = []any{"machines-api", "apps"}
		}), []removal{{ID: "configMapProject", Reason: "an earlier change"}}, nil, "which this change does not remove or rename"},
		{"an entry already on main's list", appChange(func(o map[string]any) {
			schema(o)["categories"] = []any{"machines-api", "apps"}
		}), []removal{{ID: "configMapProject", Reason: "an earlier change"}}, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, ""},
		{"a removal main's list already names, made again", claimWithout("configMapProject"), []removal{{ID: "configMapProject", Reason: "an earlier change"}}, []removal{{ID: "configMapProject", Reason: "an earlier change"}}, "child configMapProject (claim: ConfigMap ${namespaceApp.metadata.name}/project) is removed"},
		{"a removed spec field", appChange(func(o map[string]any) {
			delete(schema(o)["types"].(map[string]any)["Creator"].(map[string]any), "email")
		}), nil, nil, "schema field spec.creator.email (string) is removed"},
		{"a removed spec field of a nested definition", claimChange(func(o map[string]any) {
			delete(schema(o)["types"].(map[string]any)["Creator"].(map[string]any), "email")
		}), nil, nil, "schema field spec.creator.email (string) is removed"},
		{"a removed top-level spec field", appChange(func(o map[string]any) {
			delete(schema(o)["spec"].(map[string]any), "org")
		}), nil, nil, "schema field spec.org (string) is removed"},
		{"a retyped spec field", appChange(func(o map[string]any) {
			schema(o)["spec"].(map[string]any)["org"] = `integer | required=true immutable=true description="The organization."`
		}), nil, nil, "schema field spec.org changes type from string to integer"},
		{"a field retyped to a list", appChange(func(o map[string]any) {
			schema(o)["types"].(map[string]any)["Creator"].(map[string]any)["email"] = `[]string | required=true`
		}), nil, nil, "schema field spec.creator.email changes type from string to []string"},
		{"a new required field", appChange(func(o map[string]any) {
			schema(o)["spec"].(map[string]any)["region"] = `string | required=true`
		}), nil, nil, "schema field spec.region becomes required"},
		{"a new optional field", appChange(func(o map[string]any) {
			schema(o)["spec"].(map[string]any)["region"] = `string | default="marina"`
		}), nil, nil, ""},
		{"a removed status field", appChange(func(o map[string]any) {
			delete(schema(o)["status"].(map[string]any), "namespace")
		}), nil, nil, "status field status.namespace is removed"},
		{"a removed status field of the Claim", claimChange(func(o map[string]any) {
			delete(schema(o)["status"].(map[string]any), "namespace")
		}), nil, nil, "status field status.namespace is removed"},
		{"another kind", appChange(func(o map[string]any) {
			schema(o)["kind"] = "Application"
		}), nil, nil, "schema.kind changes from App to Application"},
		{"a removed definition", withoutDef("onyx-preview"), nil, nil, "child passwordOnyxWebDomain is renamed: onyx-preview: "},
		{"a removed definition the list names", withoutDef("onyx-preview"), []removal{{Definition: "onyx-preview", Reason: "test"}}, nil, ""},
		{"a listed definition the change does not remove", claimChange(func(map[string]any) {}), []removal{{Definition: "onyx-preview", Reason: "test"}}, nil, "names definition onyx-preview, which this change does not remove"},
		{"an entry with both an id and a definition", withoutDef("onyx-preview"), []removal{{ID: "configMapProject", Definition: "onyx-preview", Reason: "test"}}, nil, "an entry needs an id and a reason"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := definitionGate(baseDefs, c.change(), c.removals, c.inherited)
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
