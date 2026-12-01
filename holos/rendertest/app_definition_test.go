package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The fixture claim TestAppDefinition renders beside the App's definition: a
// CUE claim on marina that opts in to the Machines API, whose one owner is a
// person the platform knows, as an App's creator is.
const (
	fixtureName  = "app-fixture"
	fixtureOwner = "jeff@bank.internal"
	fixtureFile  = "app-fixture.cue"
)

const fixtureClaim = `package projects

projects: "` + fixtureName + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "` + fixtureOwner + `": _
	machinesAPI: true
}
`

// appDifferences is AppDifferences (components/project/app.cue), the
// intended differences between an App's children and a CUE claim's objects.
// %s stands for the name.
type appDifferences struct {
	Omitted []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"omitted"`
	AnnotationPrefixes []struct {
		Prefix string `json:"prefix"`
	} `json:"annotationPrefixes"`
	Fields []struct {
		Kind string   `json:"kind"`
		Path []string `json:"path"`
		From any      `json:"from"`
		To   any      `json:"to"`
	} `json:"fields"`
	Removed []struct {
		Kind string   `json:"kind"`
		Path []string `json:"path"`
		From any      `json:"from"`
	} `json:"removed"`
	Added []struct {
		Kind  string   `json:"kind"`
		Path  []string `json:"path"`
		Value any      `json:"value"`
	} `json:"added"`
	KRO struct {
		ReadyWhen struct {
			Kinds []struct {
				Group string `json:"group"`
				Kind  string `json:"kind"`
			} `json:"kinds"`
		} `json:"readyWhen"`
		Order struct {
			AnnotationPrefix string `json:"annotationPrefix"`
			Namespace        struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"namespace"`
			Refs []struct {
				From struct {
					Group string `json:"group"`
					Kind  string `json:"kind"`
					Name  string `json:"name"`
				} `json:"from"`
				To struct {
					Kind string `json:"kind"`
					Name string `json:"name"`
				} `json:"to"`
			} `json:"refs"`
		} `json:"order"`
	} `json:"kro"`
}

// expressionRE matches a KRO expression, and allowedExpressionRE the only
// ones an App's children may hold: the schema's name and creator, and another
// child's name.
var (
	expressionRE        = regexp.MustCompile(`\$\{([^}]*)\}`)
	allowedExpressionRE = regexp.MustCompile(`^(schema\.metadata\.name|schema\.spec\.creator\.(username|email)|([a-z][a-zA-Z0-9]*)\.(metadata|spec)\.name)$`)
)

// child is one of the App's resources: its id, its template and its
// readyWhen, and, once evaluated, the object and the ids it refers to.
type child struct {
	id        string
	template  map[string]any
	readyWhen []any
	object    map[string]any
	refs      map[string]bool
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

// TestAppDefinition renders the App's ResourceGraphDefinition on marina and a
// fixture CUE claim of the same shape, evaluates the definition's
// expressions for an App of the fixture's name and owner, and checks, object
// by object, that the App's children are the claim's objects but for the
// differences AppDifferences lists, and nothing else:
//
//   - the claim's objects AppDifferences omits are not children, and every
//     other is;
//   - the annotations it leaves out are not on the children, and the fields
//     it sets otherwise are set so, and were the claim's as it says;
//   - no child holds a ${ but the schema's expressions and references to
//     another child's name;
//   - every child refers to the Namespace child, and each of the order's
//     references is there, by a field or by an order annotation, which names
//     the child it refers to and is then left out of the comparison;
//   - the children with a readyWhen are exactly the kinds it lists.
//
// That proves the text, not that KRO evaluates it: TestAppDefinitionUpgrade
// applies the definition to a real KRO that holds an App of main's.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestAppDefinition(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	dir := module(t, map[string]string{filepath.Join("projects", fixtureFile): fixtureClaim})

	// The definition, as the registry's entry app-definition renders it.
	component := renderAppDefinition(t, dir)
	rgd := findKind(t, component, "ResourceGraphDefinition", "app")

	// The fixture claim.
	args := []string{"holos", "render", "component", "./components/project",
		"-t", "project=" + fixtureName, "-t", "clusterName=marina",
		"-t", "holos_component_name=project-" + fixtureName, "--write-to", "rendered"}
	if out, err := run(dir, args...); err != nil {
		t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
	}
	base := filepath.Join(dir, "rendered", "clusters", "marina")
	fixture := map[string]map[string]any{}
	for _, tree := range []string{filepath.Join(base, "components", "project-"+fixtureName), filepath.Join(base, "projects", fixtureName)} {
		for _, o := range decodeAll(t, tree) {
			fixture[objectKey(o)] = o
		}
	}

	// The differences and the owner's username.
	out, err := run(dir, "cue", "export", "./components/project", "-t", "clusterName=marina", "-e", "AppDifferences", "--out", "json")
	if err != nil {
		t.Fatalf("cue export AppDifferences: %v:\n%s", err, out)
	}
	var diff appDifferences
	if err := json.Unmarshal([]byte(out), &diff); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	out, err = run(dir, "cue", "export", "./components/project", "-t", "clusterName=marina", "-e", `Projects.usernames["`+fixtureOwner+`"]`, "--out", "json")
	if err != nil {
		t.Fatalf("cue export the owner's username: %v:\n%s", err, out)
	}
	var username string
	if err := json.Unmarshal([]byte(out), &username); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	name := func(pattern string) string { return strings.ReplaceAll(pattern, "%s", fixtureName) }
	schema := map[string]string{
		"schema.metadata.name":         fixtureName,
		"schema.spec.creator.username": username,
		"schema.spec.creator.email":    fixtureOwner,
	}

	children, ids, byKey := evalChildren(t, rgd, schema)

	// The order: every child refers to the Namespace, and each of the refs.
	idOf := func(kind, pattern string) string {
		c := byKey[kind+"/"+name(pattern)]
		if c == nil {
			t.Fatalf("AppDifferences names %s %s, which is no child", kind, name(pattern))
		}
		return c.id
	}
	nsID := idOf(diff.KRO.Order.Namespace.Kind, diff.KRO.Order.Namespace.Name)
	for _, id := range ids {
		if id != nsID && !children[id].refs[nsID] {
			t.Errorf("%s does not refer to the Namespace child %s", id, nsID)
		}
	}
	if len(children[nsID].refs) > 0 {
		t.Errorf("the Namespace child %s refers to %v; it must come first", nsID, children[nsID].refs)
	}
	for _, ref := range diff.KRO.Order.Refs {
		to := idOf(ref.To.Kind, ref.To.Name)
		var from []string
		for _, id := range ids {
			c := children[id]
			switch {
			case ref.From.Group != "":
				if strings.HasPrefix(fmt.Sprint(c.object["apiVersion"]), ref.From.Group+"/") {
					from = append(from, id)
				}
			case objectKey(c.object) == ref.From.Kind+"/"+name(ref.From.Name):
				from = append(from, id)
			}
		}
		if len(from) == 0 {
			t.Errorf("no child is the from of the order's reference to %s", to)
		}
		for _, id := range from {
			if !children[id].refs[to] {
				t.Errorf("%s does not refer to %s, which the order says it must", id, to)
			}
		}
	}

	// readyWhen on exactly the kinds listed.
	ready := map[string]bool{}
	for _, k := range diff.KRO.ReadyWhen.Kinds {
		ready[k.Group+"/"+k.Kind] = true
	}
	for _, id := range ids {
		c := children[id]
		group, _, found := strings.Cut(fmt.Sprint(c.object["apiVersion"]), "/")
		if !found {
			group = ""
		}
		want := ready[group+"/"+fmt.Sprint(c.object["kind"])]
		if got := len(c.readyWhen) > 0; got != want {
			t.Errorf("%s: readyWhen %v, want one: %v", id, c.readyWhen, want)
		}
	}

	// No child that makes a Secret passes KRO's labels or annotations to it:
	// External Secrets copies an ExternalSecret's own onto its Secret unless
	// the target has a template, and then the template's alone, so every
	// ExternalSecret has a template whose metadata holds no key of KRO's.
	kroKey := regexp.MustCompile(`^(kro\.run/|internal\.kro\.run/|applyset\.kubernetes\.io/)`)
	for _, id := range ids {
		o := children[id].object
		if o["kind"] != "ExternalSecret" {
			continue
		}
		spec, _ := o["spec"].(map[string]any)
		target, _ := spec["target"].(map[string]any)
		tmpl, ok := target["template"].(map[string]any)
		if !ok {
			t.Errorf("%s has no spec.target.template, so External Secrets copies KRO's labels onto its Secret", id)
			continue
		}
		md, _ := tmpl["metadata"].(map[string]any)
		for _, f := range []string{"labels", "annotations"} {
			kv, _ := md[f].(map[string]any)
			for k := range kv {
				if kroKey.MatchString(k) {
					t.Errorf("%s's template puts %s %s on its Secret", id, f, k)
				}
			}
		}
	}

	// The order annotations name the child they refer to, and leave the
	// comparison.
	for _, id := range ids {
		md, _ := children[id].object["metadata"].(map[string]any)
		annotations, _ := md["annotations"].(map[string]any)
		for k, v := range annotations {
			target, ok := strings.CutPrefix(k, diff.KRO.Order.AnnotationPrefix)
			if !ok {
				continue
			}
			to := children[target]
			if to == nil || v != to.object["metadata"].(map[string]any)["name"] {
				t.Errorf("%s: the order annotation %s: %v does not name the child %s", id, k, v, target)
			}
			delete(annotations, k)
		}
		if annotations != nil && len(annotations) == 0 {
			delete(md, "annotations")
		}
	}

	// The fixture as the App would have it, by AppDifferences.
	omitted := 0
	for key, o := range fixture {
		kind := fmt.Sprint(o["kind"])
		for _, x := range diff.Omitted {
			if x.Kind == kind && (x.Name == "" || key == kind+"/"+name(x.Name)) {
				delete(fixture, key)
				omitted++
				break
			}
		}
	}
	for _, x := range diff.Omitted {
		if x.Name != "" && byKey[x.Kind+"/"+name(x.Name)] != nil {
			t.Errorf("AppDifferences omits %s %s, but the App has it", x.Kind, name(x.Name))
		}
	}
	for _, o := range fixture {
		md, _ := o["metadata"].(map[string]any)
		annotations, _ := md["annotations"].(map[string]any)
		for k := range annotations {
			for _, p := range diff.AnnotationPrefixes {
				if strings.HasPrefix(k, p.Prefix) {
					delete(annotations, k)
				}
			}
		}
		if annotations != nil && len(annotations) == 0 {
			delete(md, "annotations")
		}
		for _, f := range diff.Fields {
			if f.Kind != o["kind"] {
				continue
			}
			m := o
			for _, p := range f.Path[:len(f.Path)-1] {
				m, _ = m[p].(map[string]any)
			}
			last := f.Path[len(f.Path)-1]
			if m == nil || !reflect.DeepEqual(m[last], f.From) {
				t.Errorf("%s: %s is %v in the claim, where AppDifferences says %v", objectKey(o), strings.Join(f.Path, "."), m[last], f.From)
				continue
			}
			m[last] = f.To
		}
		for _, r := range diff.Removed {
			if r.Kind != o["kind"] {
				continue
			}
			m := o
			for _, p := range r.Path[:len(r.Path)-1] {
				m, _ = m[p].(map[string]any)
			}
			last := r.Path[len(r.Path)-1]
			if m == nil || !reflect.DeepEqual(m[last], r.From) {
				t.Errorf("%s: %s is %v in the claim, where AppDifferences says %v", objectKey(o), strings.Join(r.Path, "."), m[last], r.From)
				continue
			}
			delete(m, last)
		}
		for _, a := range diff.Added {
			if a.Kind != o["kind"] {
				continue
			}
			m := o
			for _, p := range a.Path[:len(a.Path)-1] {
				m, _ = m[p].(map[string]any)
			}
			last := a.Path[len(a.Path)-1]
			if m == nil || m[last] != nil {
				t.Errorf("%s: AppDifferences adds %s, which the claim already has or cannot hold", objectKey(o), strings.Join(a.Path, "."))
				continue
			}
			m[last] = a.Value
		}
	}

	// Object by object.
	var keysApp, keysClaim []string
	for k := range byKey {
		keysApp = append(keysApp, k)
	}
	for k := range fixture {
		keysClaim = append(keysClaim, k)
	}
	sort.Strings(keysApp)
	sort.Strings(keysClaim)
	if !reflect.DeepEqual(keysApp, keysClaim) {
		t.Errorf("the App's children are not the claim's objects but for those AppDifferences omits:\n--- App\n%v\n--- claim\n%v", keysApp, keysClaim)
	}
	compared := 0
	for _, k := range keysApp {
		want, ok := fixture[k]
		if !ok {
			continue
		}
		got := byKey[k].object
		if !reflect.DeepEqual(got, want) {
			g, _ := json.MarshalIndent(got, "", "  ")
			w, _ := json.MarshalIndent(want, "", "  ")
			t.Errorf("%s (%s) differs from the claim's:\n--- App\n%s\n--- claim\n%s", k, byKey[k].id, g, w)
		}
		compared++
	}
	if compared == 0 || omitted == 0 {
		t.Errorf("compared %d objects and omitted %d: the render is not what the test expects", compared, omitted)
	}
	t.Logf("compared %d children with the claim's objects; %d of the claim's are omitted by AppDifferences", compared, omitted)
}

// renderAppDefinition renders the app-definition component on marina in dir
// and returns its objects.
func renderAppDefinition(t *testing.T, dir string) []map[string]any {
	t.Helper()
	args := []string{"holos", "render", "component", "./components/project",
		"-t", "app=definition", "-t", "clusterName=marina",
		"-t", "holos_component_name=app-definition", "--write-to", "rendered"}
	if out, err := run(dir, args...); err != nil {
		t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
	}
	return decodeAll(t, filepath.Join(dir, "rendered", "clusters", "marina", "components", "app-definition"))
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

// evalChildren evaluates the definition's children for an App whose schema
// expressions have the values in schema: the schema's expressions first, then
// the references to another child's name. It returns the children by id, the
// ids in order and the children by kind and name.
func evalChildren(t *testing.T, rgd map[string]any, schema map[string]string) (map[string]*child, []string, map[string]*child) {
	t.Helper()
	spec, _ := rgd["spec"].(map[string]any)
	resources, _ := spec["resources"].([]any)
	children := map[string]*child{}
	var ids []string
	for _, r := range resources {
		m := r.(map[string]any)
		c := &child{id: m["id"].(string), refs: map[string]bool{}}
		c.template, _ = m["template"].(map[string]any)
		c.readyWhen, _ = m["readyWhen"].([]any)
		if children[c.id] != nil {
			t.Errorf("two children have the id %s", c.id)
		}
		children[c.id] = c
		ids = append(ids, c.id)
		c.object = walkStrings(t, c.template, func(s string) string {
			return expressionRE.ReplaceAllStringFunc(s, func(e string) string {
				x := expressionRE.FindStringSubmatch(e)[1]
				m := allowedExpressionRE.FindStringSubmatch(x)
				if m == nil {
					t.Errorf("%s holds %s, which is not an expression an App's child may hold", c.id, e)
					return e
				}
				if v, ok := schema[x]; ok {
					return v
				}
				c.refs[m[3]] = true
				return e
			})
		}).(map[string]any)
	}
	byKey := map[string]*child{}
	for _, id := range ids {
		c := children[id]
		c.object = walkStrings(t, c.object, func(s string) string {
			return expressionRE.ReplaceAllStringFunc(s, func(e string) string {
				m := allowedExpressionRE.FindStringSubmatch(expressionRE.FindStringSubmatch(e)[1])
				to := children[m[3]]
				if to == nil {
					t.Errorf("%s refers to %s, which is no child", c.id, m[3])
					return e
				}
				field, _ := to.object[m[4]].(map[string]any)
				v, ok := field["name"].(string)
				if !ok || strings.Contains(v, "${") {
					t.Errorf("%s refers to %s.%s.name, which is not a name the schema alone gives", c.id, m[3], m[4])
				}
				return v
			})
		}).(map[string]any)
		key := objectKey(c.object)
		if byKey[key] != nil {
			t.Errorf("%s and %s are both %s", byKey[key].id, c.id, key)
		}
		byKey[key] = c
	}

	return children, ids, byKey
}

// plural is a kind's resource, as the API server names it for the kinds an
// App's children are.
func plural(kind string) string {
	k := strings.ToLower(kind)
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

func sortedKeys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// guardEntry is one entry of the guard's children variable.
type guardEntry struct {
	Group     string `json:"group"`
	Resource  string `json:"resource"`
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	RoleRef   string `json:"roleRef"`
	Subjects  string `json:"subjects"`
	Rules     string `json:"rules"`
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

// childEntry is a child as the guard's children variable holds it, with %s
// for the App's name.
func childEntry(o map[string]any, app string) string {
	md := o["metadata"].(map[string]any)
	group, _, found := strings.Cut(fmt.Sprint(o["apiVersion"]), "/")
	if !found {
		group = ""
	}
	ns, _ := md["namespace"].(string)
	e := guardEntry{Group: group, Resource: plural(fmt.Sprint(o["kind"])), Namespace: ns, Name: fmt.Sprint(md["name"])}
	if rr, ok := o["roleRef"].(map[string]any); ok {
		e.RoleRef = fmt.Sprintf("%v/%v", rr["kind"], rr["name"])
	}
	if subs, ok := o["subjects"].([]any); ok {
		var parts []string
		for _, s := range subs {
			m := s.(map[string]any)
			sns, _ := m["namespace"].(string)
			parts = append(parts, fmt.Sprintf("%v/%s/%v", m["kind"], sns, m["name"]))
		}
		e.Subjects = strings.Join(parts, ",")
	}
	if rules, ok := o["rules"].([]any); ok {
		e.Rules = rulesString(rules)
	}
	b, _ := json.Marshal(e)
	return strings.ReplaceAll(string(b), app, "%s")
}

// rulesString is RBAC rules as kro-app-guard compares them (#AppRules,
// components/project/app.cue): each rule's apiGroups, resources, verbs,
// resourceNames and nonResourceURLs, each list joined by commas, the five by
// |, the rules by ;, with oidc:<username> as oidc:%u.
func rulesString(rules []any) string {
	var out []string
	for _, r := range rules {
		m := r.(map[string]any)
		var fields []string
		for _, f := range []string{"apiGroups", "resources", "verbs", "resourceNames", "nonResourceURLs"} {
			var vs []string
			l, _ := m[f].([]any)
			for _, v := range l {
				s := fmt.Sprint(v)
				if f == "resourceNames" && strings.HasPrefix(s, "oidc:") && usernameRE.MatchString(strings.TrimPrefix(s, "oidc:")) {
					s = "oidc:%u"
				}
				vs = append(vs, s)
			}
			fields = append(fields, strings.Join(vs, ","))
		}
		out = append(out, strings.Join(fields, "|"))
	}
	return strings.Join(out, ";")
}

// usernameRE is a creator's username (#AppUsernamePattern).
var usernameRE = regexp.MustCompile(`^[a-z0-9]+([-.][a-z0-9]+)*$`)

// TestAppDefinitionRBACAndGuards renders the app-definition and kro
// components on marina and checks that what KRO may write for an App is
// exactly what the definition renders:
//
//   - kro-app-guard's children variable is the definition's children, with
//     their namespaces, names, roleRefs, subjects and rules;
//   - kro:app:children grants on exactly the children's kinds, and
//     kro-app-guard matches exactly those;
//   - kro-child-guard's kinds and kro-app-kinds-guard's add up to them, with
//     none in both, so every kind KRO may write is under one guard;
//   - the App's Atespace never adopts, and leaves adopt out rather than
//     setting it false, since holos-controller's typed Update drops a false
//     adopt and app-atespaces would see the spec change.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestAppDefinitionRBACAndGuards(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	dir := module(t, nil)
	component := renderAppDefinition(t, dir)
	rgd := findKind(t, component, "ResourceGraphDefinition", "app")
	_, ids, byKey := evalChildren(t, rgd, map[string]string{
		"schema.metadata.name":         fixtureName,
		"schema.spec.creator.username": "creator",
		"schema.spec.creator.email":    "creator@example.com",
	})

	// The guard's children are the definition's.
	guard := findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-guard")
	var entries []guardEntry
	if err := json.Unmarshal([]byte(guardVariable(t, guard, "children")), &entries); err != nil {
		t.Fatalf("the guard's children: %v", err)
	}
	var fromGuard, fromRGD []string
	for _, e := range entries {
		b, _ := json.Marshal(e)
		fromGuard = append(fromGuard, string(b))
	}
	kinds := map[string]bool{}
	for _, c := range byKey {
		fromRGD = append(fromRGD, childEntry(c.object, fixtureName))
		group, _, found := strings.Cut(fmt.Sprint(c.object["apiVersion"]), "/")
		if !found {
			group = ""
		}
		kinds[group+"/"+plural(fmt.Sprint(c.object["kind"]))] = true
	}
	sort.Strings(fromGuard)
	sort.Strings(fromRGD)
	if !reflect.DeepEqual(fromGuard, fromRGD) {
		t.Errorf("kro-app-guard's children are not the definition's:\n--- guard\n%s\n--- definition\n%s", strings.Join(fromGuard, "\n"), strings.Join(fromRGD, "\n"))
	}
	if len(ids) != len(entries) {
		t.Errorf("%d children, %d guard entries", len(ids), len(entries))
	}

	// The kinds.
	children := resourceRules(t, findKind(t, component, "ClusterRole", "kro:app:children")["rules"])
	if !reflect.DeepEqual(sortedKeys(children), sortedKeys(kinds)) {
		t.Errorf("kro:app:children grants on %v, want the children's kinds %v", sortedKeys(children), sortedKeys(kinds))
	}
	appGuard := resourceRules(t, guard["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"])
	if !reflect.DeepEqual(sortedKeys(appGuard), sortedKeys(children)) {
		t.Errorf("kro-app-guard matches %v, want %v", sortedKeys(appGuard), sortedKeys(children))
	}
	kindsGuard := resourceRules(t, findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-kinds-guard")["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"])
	args := []string{"holos", "render", "component", "./components/kro", "-t", "clusterName=marina",
		"-t", "holos_component_name=kro", "--write-to", "rendered"}
	if out, err := run(dir, args...); err != nil {
		t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
	}
	kro := decodeAll(t, filepath.Join(dir, "rendered", "clusters", "marina", "components", "kro"))
	childGuard := resourceRules(t, findKind(t, kro, "ValidatingAdmissionPolicy", "kro-child-guard")["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"])
	union := map[string]bool{}
	for k := range kindsGuard {
		union[k] = true
		if childGuard[k] {
			t.Errorf("%s is under both kro-app-kinds-guard and kro-child-guard", k)
		}
	}
	for k := range childGuard {
		union[k] = true
	}
	if !reflect.DeepEqual(sortedKeys(union), sortedKeys(children)) {
		t.Errorf("kro-child-guard's and kro-app-kinds-guard's kinds are %v, want kro:app:children's %v", sortedKeys(union), sortedKeys(children))
	}

	// The App's Atespace adopts nothing.
	for _, c := range byKey {
		if c.object["kind"] == "Atespace" {
			if spec, _ := c.object["spec"].(map[string]any); spec["adopt"] == true {
				t.Errorf("the App's Atespace sets spec.adopt")
			} else if _, ok := spec["adopt"]; ok {
				t.Errorf("the App's Atespace writes spec.adopt: %v; leave it out, since a typed Update drops a false adopt", spec["adopt"])
			}
		}
	}
}
