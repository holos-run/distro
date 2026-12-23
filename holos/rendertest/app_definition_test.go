package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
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

// The plain fixture is the same claim but that it does not opt in to the
// Machines API: what it renders is the Claim composition's, and the rest of
// what the fixture renders the MachinesAPI's (AppCompositions, app.cue).
const (
	plainName = "app-plain"
	plainFile = "app-plain.cue"
)

const plainClaim = `package projects

projects: "` + plainName + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "` + fixtureOwner + `": _
}
`

// appCompositions is AppCompositions (components/project/app.cue): the
// objects the MachinesAPI composition renders, and of them those a claim
// renders whether it opts in or not. %s stands for the name.
type appCompositions struct {
	MachinesAPI []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"machinesAPI"`
	Moved []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"moved"`
}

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
	StaticSites struct {
		Omitted []struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
		} `json:"omitted"`
		Editor   string   `json:"editor"`
		NotHosts []string `json:"notHosts"`
	} `json:"staticSites"`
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
// ones the children of the Claim and the MachinesAPI may hold: the schema's
// name and creator, the MachinesAPI's namespace, the Claim's quota figures,
// and another child's name.
var (
	expressionRE        = regexp.MustCompile(`\$\{([^}]*)\}`)
	allowedExpressionRE = regexp.MustCompile(`^(schema\.metadata\.name|schema\.spec\.creator\.(username|email)|schema\.spec\.namespace|schema\.spec\.(?:quotaRequestsCPU|quotaRequestsMemory|quotaLimitsMemory)|schema\.metadata\.labels\['kro\.run/instance-kind'\]|([a-z][a-zA-Z0-9]*)\.(metadata|spec)\.name)$`)
)

// rootKindExpr is the expression of the Claim's Namespace's root-kind label:
// the instance kind label KRO stamps on the Claim, its root's kind.
const rootKindExpr = "schema.metadata.labels['kro.run/instance-kind']"

// quotaFields are the fields of a Claim's spec that set its ResourceQuota,
// the kind's quota.
var quotaFields = []string{"quotaRequestsCPU", "quotaRequestsMemory", "quotaLimitsMemory"}

// appClaimQuota is the quota the App's definition gives its Claim, the app
// kind's (AppKinds, components/app-kinds.cue), by field of the Claim's spec,
// and empty when it gives none, as before kinds.
func appClaimQuota(t *testing.T, appRGD map[string]any) map[string]any {
	t.Helper()
	spec, _ := appRGD["spec"].(map[string]any)
	resources, _ := spec["resources"].([]any)
	q := map[string]any{}
	for _, r := range resources {
		rm, _ := r.(map[string]any)
		if rm["id"] != "claim" {
			continue
		}
		tmpl, _ := rm["template"].(map[string]any)
		ts, _ := tmpl["spec"].(map[string]any)
		for _, f := range quotaFields {
			if v, ok := ts[f]; ok {
				q[f] = v
			}
		}
	}
	return q
}

// child is one of the resources of the App's definitions: its id, its
// template and its readyWhen, and, once evaluated, the object and the ids it
// refers to. kind is the kind of the instance that writes it, App, Claim or
// MachinesAPI, and definition the definition it is a child in.
type child struct {
	id         string
	template   map[string]any
	readyWhen  []any
	object     map[string]any
	refs       map[string]bool
	kind       string
	definition string
}

// compositions are the definitions an App nests (KRO.app, components/kro.cue):
// the id of the App's child that is an instance of each, the definition's
// name and its kind. An App's own children are one of each, of its name.
var compositions = []struct{ id, definition, kind string }{
	{"claim", "claim", "Claim"},
	{"machinesAPI", "machinesapi", "MachinesAPI"},
}

// hasKind is whether objects hold one of kind and name.
func hasKind(objects []map[string]any, kind, name string) bool {
	for _, o := range objects {
		if md, _ := o["metadata"].(map[string]any); o["kind"] == kind && md["name"] == name {
			return true
		}
	}
	return false
}

// evalApp evaluates the App's definition and the two it nests, among defs,
// for an App whose schema's expressions have the values in schema, and
// returns every child, the App's own and theirs, as evalChildren does. It
// checks the App's own children: a Claim and a MachinesAPI of the App's name
// and creator, the MachinesAPI's namespace read from the Claim's status, and
// the Claim's status the name of its Namespace child, which the App's status
// passes on. The MachinesAPI's children are evaluated with that namespace.
//
// defs from before the split, with no Claim definition, are evaluated as the
// App's alone, each child written by the App.
func evalApp(t *testing.T, defs []map[string]any, schema map[string]string) (map[string]*child, []string, map[string]*child) {
	t.Helper()
	appRGD := findKind(t, defs, "ResourceGraphDefinition", "app")
	if !hasKind(defs, "ResourceGraphDefinition", "claim") {
		children, ids, byKey := evalChildren(t, appRGD, schema)
		for _, c := range children {
			c.kind, c.definition = "App", "app"
		}
		return children, ids, byKey
	}
	name := schema["schema.metadata.name"]
	creator := map[string]any{"username": "${schema.spec.creator.username}", "email": "${schema.spec.creator.email}"}

	// The Claim's children, evaluated with the quota the App gives it, and
	// the namespace its status names.
	quota := appClaimQuota(t, appRGD)
	claimValues := map[string]string{}
	for k, v := range schema {
		claimValues[k] = v
	}
	for _, f := range quotaFields {
		if v, ok := quota[f].(string); ok {
			claimValues["schema.spec."+f] = v
		}
	}
	claimRGD := findKind(t, defs, "ResourceGraphDefinition", "claim")
	// A figure the App leaves out is the Claim's default. The Claim's
	// instance kind label, which KRO stamps, is its root's kind, App.
	claimValues[rootKindExpr] = "App"
	claimSpec, _ := claimRGD["spec"].(map[string]any)["schema"].(map[string]any)["spec"].(map[string]any)
	for _, f := range quotaFields {
		if _, ok := claimValues["schema.spec."+f]; ok {
			continue
		}
		if m := regexp.MustCompile(`default="([^"]*)"`).FindStringSubmatch(fmt.Sprint(claimSpec[f])); m != nil {
			claimValues["schema.spec."+f] = m[1]
		}
	}
	children, ids, _ := evalChildren(t, claimRGD, claimValues)
	for _, c := range children {
		c.kind, c.definition = "Claim", "claim"
	}
	claimSchema, _ := claimRGD["spec"].(map[string]any)["schema"].(map[string]any)
	claimStatus, _ := claimSchema["status"].(map[string]any)
	nsExpr := fmt.Sprint(claimStatus["namespace"])
	m := regexp.MustCompile(`^\$\{([a-z][a-zA-Z0-9]*)\.metadata\.name\}$`).FindStringSubmatch(nsExpr)
	if m == nil || children[m[1]] == nil || children[m[1]].object["kind"] != "Namespace" {
		t.Fatalf("the Claim's status.namespace is %s, not the name of its Namespace child", nsExpr)
	}
	namespace := fmt.Sprint(children[m[1]].object["metadata"].(map[string]any)["name"])

	// The MachinesAPI's children, in that namespace.
	mapiSchema := map[string]string{"schema.spec.namespace": namespace}
	for k, v := range schema {
		mapiSchema[k] = v
	}
	mapi, mapiIDs, _ := evalChildren(t, findKind(t, defs, "ResourceGraphDefinition", "machinesapi"), mapiSchema)
	for _, id := range mapiIDs {
		if children[id] != nil {
			t.Errorf("the Claim and the MachinesAPI both have a child %s", id)
		}
		mapi[id].kind, mapi[id].definition = "MachinesAPI", "machinesapi"
		children[id] = mapi[id]
	}
	ids = append(ids, mapiIDs...)

	// The App's own children.
	spec, _ := appRGD["spec"].(map[string]any)
	appSchema, _ := spec["schema"].(map[string]any)
	if st, _ := appSchema["status"].(map[string]any); fmt.Sprint(st["namespace"]) != "${claim.status.namespace}" {
		t.Errorf("the App's status.namespace is %v, want the Claim's, ${claim.status.namespace}", st["namespace"])
	}
	resources, _ := spec["resources"].([]any)
	if len(resources) != len(compositions) {
		t.Errorf("the App has %d children, want one of each composition, %d", len(resources), len(compositions))
	}
	for i, r := range resources {
		rm := r.(map[string]any)
		if i >= len(compositions) {
			break
		}
		comp := compositions[i]
		c := &child{id: fmt.Sprint(rm["id"]), refs: map[string]bool{}, kind: "App", definition: "app"}
		c.template, _ = rm["template"].(map[string]any)
		c.readyWhen, _ = rm["readyWhen"].([]any)
		if c.id != comp.id || c.template["kind"] != comp.kind || c.template["apiVersion"] != "machines.holos.run/v1alpha1" {
			t.Errorf("the App's child %d is %s, a %v %v; want %s, a %s", i, c.id, c.template["apiVersion"], c.template["kind"], comp.id, comp.kind)
		}
		wantSpec := map[string]any{"creator": creator}
		if comp.kind == "Claim" && len(quota) > 0 {
			for _, f := range quotaFields {
				if v, ok := quota[f].(string); !ok || v == "" || strings.Contains(v, "${") {
					t.Errorf("the App gives its Claim %s %v, want a figure fixed at render", f, quota[f])
				}
				wantSpec[f] = quota[f]
			}
		}
		if comp.kind == "MachinesAPI" {
			wantSpec["namespace"] = "${claim.status.namespace}"
			c.refs["claim"] = true
		}
		if want := map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": comp.kind, "metadata": map[string]any{"name": "${schema.metadata.name}"}, "spec": wantSpec}; !reflect.DeepEqual(c.template, want) {
			t.Errorf("the App's child %s is %v, want %v", c.id, c.template, want)
		}
		if len(c.readyWhen) == 0 {
			t.Errorf("the App's child %s has no readyWhen: the App would be ACTIVE before it is", c.id)
		}
		o := map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": comp.kind, "metadata": map[string]any{"name": name}, "spec": map[string]any{
			"creator": map[string]any{"username": schema["schema.spec.creator.username"], "email": schema["schema.spec.creator.email"]},
		}}
		if comp.kind == "Claim" {
			for f, v := range quota {
				o["spec"].(map[string]any)[f] = v
			}
		}
		if comp.kind == "MachinesAPI" {
			o["spec"].(map[string]any)["namespace"] = namespace
		}
		c.object = o
		if children[c.id] != nil {
			t.Errorf("the App's child %s has the id of a child of a composition", c.id)
		}
		children[c.id] = c
		ids = append(ids, c.id)
	}

	byKey := map[string]*child{}
	for _, id := range ids {
		c := children[id]
		key := objectKey(c.object)
		if byKey[key] != nil {
			t.Errorf("%s and %s are both %s", byKey[key].id, c.id, key)
		}
		byKey[key] = c
	}
	return children, ids, byKey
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

// TestAppDefinition renders the ResourceGraphDefinitions of the App and of
// the Claim and the MachinesAPI it nests on marina, and a fixture CUE claim
// of the same shape, evaluates the definitions' expressions for an App of the
// fixture's name and owner (evalApp), and checks, object by object, that the
// children of the App's Claim and MachinesAPI are the claim's objects but
// for the differences AppDifferences lists, and nothing else:
//
//   - the claim's objects AppDifferences omits are not children, and every
//     other is;
//   - the annotations it leaves out are not on the children, and the fields
//     it sets otherwise are set so, and were the claim's as it says;
//   - no child holds a ${ but the schema's expressions and references to
//     another child's name;
//   - every child of the Claim refers to its Namespace child, and each of
//     the order's references is there, by a field or by an order
//     annotation, which names the child it refers to and is then left out
//     of the comparison; a reference from a MachinesAPI's child to a Claim's
//     is the App's, whose MachinesAPI reads the Claim's status;
//   - the children with a readyWhen are exactly the kinds it lists;
//   - the MachinesAPI's children are the objects AppCompositions lists,
//     which are what the claim renders only for its opt-in to the Machines
//     API, as a plain fixture claim that does not opt in shows, and those it
//     moves, and the Claim's are the rest.
//
// That proves the text, not that KRO evaluates it: TestAppDefinitionUpgrade
// applies the definition to a real KRO that holds an App of main's.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestAppDefinition(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	dir := module(t, map[string]string{
		filepath.Join("projects", fixtureFile): fixtureClaim,
		filepath.Join("projects", plainFile):   plainClaim,
	})

	// The definitions, as the registry's entry app-definition renders them.
	component := renderAppDefinition(t, dir)

	// The fixture claims.
	renderClaim := func(claim string) map[string]map[string]any {
		t.Helper()
		args := []string{"holos", "render", "component", "./components/project",
			"-t", "project=" + claim, "-t", "clusterName=marina",
			"-t", "holos_component_name=project-" + claim, "--write-to", "rendered"}
		if out, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
		}
		base := filepath.Join(dir, "rendered", "clusters", "marina")
		out := map[string]map[string]any{}
		for _, tree := range []string{filepath.Join(base, "components", "project-"+claim), filepath.Join(base, "projects", claim)} {
			for _, o := range decodeAll(t, tree) {
				out[objectKey(o)] = o
			}
		}
		return out
	}
	fixture := renderClaim(fixtureName)
	plainKeys := map[string]bool{}
	for k := range renderClaim(plainName) {
		plainKeys[strings.ReplaceAll(k, plainName, fixtureName)] = true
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
	out, err = run(dir, "cue", "export", "./components/project", "-t", "clusterName=marina", "-e", "AppCompositions", "--out", "json")
	if err != nil {
		t.Fatalf("cue export AppCompositions: %v:\n%s", err, out)
	}
	var comps appCompositions
	if err := json.Unmarshal([]byte(out), &comps); err != nil {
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

	all, allIDs, _ := evalApp(t, component, schema)
	// The children of the App's Claim and MachinesAPI, which are compared
	// with the claim's objects; the App's own are evalApp's to check.
	children, byKey := map[string]*child{}, map[string]*child{}
	var ids []string
	for _, id := range allIDs {
		if c := all[id]; c.kind != "App" {
			children[id] = c
			ids = append(ids, id)
			byKey[objectKey(c.object)] = c
		}
	}

	// The order: every child of the Claim refers to its Namespace, and each
	// of the refs is there, or is from a MachinesAPI's child to a Claim's,
	// which the App orders: its MachinesAPI refers to its Claim.
	idOf := func(kind, pattern string) string {
		c := byKey[kind+"/"+name(pattern)]
		if c == nil {
			t.Fatalf("AppDifferences names %s %s, which is no child", kind, name(pattern))
		}
		return c.id
	}
	nsID := idOf(diff.KRO.Order.Namespace.Kind, diff.KRO.Order.Namespace.Name)
	if children[nsID].kind != "Claim" {
		t.Errorf("the Namespace child %s is the %s's, want the Claim's", nsID, children[nsID].kind)
	}
	for _, id := range ids {
		switch c := children[id]; {
		case id == nsID:
		case c.kind == "Claim" && !c.refs[nsID]:
			t.Errorf("%s does not refer to the Namespace child %s", id, nsID)
		case c.kind == "MachinesAPI" && c.refs[nsID]:
			t.Errorf("%s, a child of the MachinesAPI, refers to the Claim's Namespace child %s; it reads the namespace from its spec", id, nsID)
		}
	}
	if len(children[nsID].refs) > 0 {
		t.Errorf("the Namespace child %s refers to %v; it must come first", nsID, children[nsID].refs)
	}
	if !all["machinesAPI"].refs["claim"] {
		t.Errorf("the App's MachinesAPI does not refer to its Claim")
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
			switch c := children[id]; {
			case c.kind == children[to].kind && !c.refs[to]:
				t.Errorf("%s does not refer to %s, which the order says it must", id, to)
			case c.kind != children[to].kind && !(c.kind == "MachinesAPI" && children[to].kind == "Claim"):
				t.Errorf("%s, the %s's, must come after %s, the %s's, which no composition orders", id, c.kind, to, children[to].kind)
			}
		}
	}

	// The compositions: the MachinesAPI's children are what AppCompositions
	// lists, which are the objects the claim renders only for the opt-in and
	// the ones it moves.
	listed, moved := map[string]bool{}, map[string]bool{}
	for _, x := range comps.MachinesAPI {
		listed[x.Kind+"/"+name(x.Name)] = true
	}
	for _, x := range comps.Moved {
		moved[x.Kind+"/"+name(x.Name)] = true
		if !plainKeys[x.Kind+"/"+name(x.Name)] {
			t.Errorf("AppCompositions moves %s %s, which a claim that does not opt in does not render", x.Kind, name(x.Name))
		}
	}
	for key, c := range byKey {
		wantMAPI := !plainKeys[key] || moved[key]
		if listed[key] != wantMAPI {
			t.Errorf("AppCompositions lists %s for the MachinesAPI: %v; the claim renders it only for the opt-in or it is moved: %v", key, listed[key], wantMAPI)
		}
		if want := map[bool]string{true: "MachinesAPI", false: "Claim"}[wantMAPI]; c.kind != want {
			t.Errorf("%s (%s) is the %s's child, want the %s's", key, c.id, c.kind, want)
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
	// The claim's part of the static sites, which an App never has: its
	// objects, holos-api among its atespace's editors, and the names its
	// rule on the shim leaves out.
	for _, x := range diff.StaticSites.Omitted {
		key := x.Kind + "/" + name(x.Name)
		if fixture[key] == nil {
			t.Errorf("AppDifferences omits %s for static sites, which the claim does not render", key)
		}
		delete(fixture, key)
		omitted++
		if byKey[key] != nil {
			t.Errorf("AppDifferences omits %s for static sites, but the App has it", key)
		}
	}
	if editor := diff.StaticSites.Editor; editor != "" {
		spec, _ := fixture["Atespace/"+name("%s")]["spec"].(map[string]any)
		editors, _ := spec["editors"].([]any)
		i := slices.Index(editors, any(editor))
		if i < 0 {
			t.Errorf("the claim's Atespace has the editors %v, where AppDifferences says %s is one", editors, editor)
		} else {
			spec["editors"] = slices.Delete(editors, i, i+1)
		}
		spec, _ = fixture["AuthorizationPolicy/"+name("project-%s")]["spec"].(map[string]any)
		left := 0
		rules, _ := spec["rules"].([]any)
		for _, r := range rules {
			to, _ := r.(map[string]any)["to"].([]any)
			for _, x := range to {
				op, _ := x.(map[string]any)["operation"].(map[string]any)
				if fmt.Sprint(op["notHosts"]) == fmt.Sprint(diff.StaticSites.NotHosts) {
					delete(op, "notHosts")
					left++
				}
			}
		}
		if left == 0 {
			t.Errorf("the claim's rule on the shim is %v, where AppDifferences says it leaves out %v", rules, diff.StaticSites.NotHosts)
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
			// An added value may be the Claim's instance kind label,
			// which for an App's Claim is App.
			m[last] = walkStrings(t, a.Value, func(s string) string {
				return strings.ReplaceAll(s, "${"+rootKindExpr+"}", "App")
			})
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
	switch {
	case strings.HasSuffix(k, "s"):
		return k + "es"
	case strings.HasSuffix(k, "ey"):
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
	// NamePrefix is the prefix of the names a Role's rule on secrets may
	// have beside its rules', each the prefix and a DNS label
	// (#DataServiceChild).
	NamePrefix string `json:"namePrefix,omitempty"`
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
// |, the rules by ;, with the creator's user, oidc:<username> or, from
// holos-authenticator 0.25.0, oidc:<email> (#AppCreator), as oidc:%u.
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
				if f == "resourceNames" && strings.HasPrefix(s, "oidc:") && creatorRE(strings.TrimPrefix(s, "oidc:")) {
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

// usernameRE is a creator's username (#AppUsernamePattern), and emailRE
// their email (#AppEmailPattern).
var (
	usernameRE = regexp.MustCompile(`^[a-z0-9]+([-.][a-z0-9]+)*$`)
	emailRE    = regexp.MustCompile(`^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+[.][^@[:space:]A-Z]+$`)
)

// creatorRE reports whether s is a creator's username or email.
func creatorRE(s string) bool { return usernameRE.MatchString(s) || emailRE.MatchString(s) }

// TestAppDefinitionRBACAndGuards renders the app-definition and kro
// components on marina and checks that what KRO may write for an App is
// exactly what the definitions render:
//
//   - kro-app-guard's children variable is each definition's children, by
//     the kind of the instance that writes them, App, Claim and
//     MachinesAPI, with their namespaces, names, roleRefs, subjects and
//     rules;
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
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	dir := module(t, nil)
	component := renderAppDefinition(t, dir)
	_, ids, byKey := evalApp(t, component, map[string]string{
		"schema.metadata.name":         fixtureName,
		"schema.spec.creator.username": "creator",
		"schema.spec.creator.email":    "creator@example.com",
	})

	// The guard's children are the definitions', by the kind that writes
	// them.
	guard := findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-guard")
	var entries map[string][]guardEntry
	if err := json.Unmarshal([]byte(guardVariable(t, guard, "children")), &entries); err != nil {
		t.Fatalf("the guard's children: %v", err)
	}
	fromGuard, fromRGD := map[string][]string{}, map[string][]string{}
	n := 0
	for kind, es := range entries {
		for _, e := range es {
			b, _ := json.Marshal(e)
			fromGuard[kind] = append(fromGuard[kind], string(b))
			n++
		}
		sort.Strings(fromGuard[kind])
	}
	kinds := map[string]bool{}
	for _, c := range byKey {
		fromRGD[c.kind] = append(fromRGD[c.kind], childEntry(c.object, fixtureName))
		group, _, found := strings.Cut(fmt.Sprint(c.object["apiVersion"]), "/")
		if !found {
			group = ""
		}
		kinds[group+"/"+plural(fmt.Sprint(c.object["kind"]))] = true
	}
	// The other roots (KRO.app.others), each a definition of its own whose
	// children are a Claim and a MachinesAPI and resources of its own.
	rootKinds := []string{"App"}
	others := 0
	for _, rgd := range ofKind(component, "ResourceGraphDefinition") {
		name := fmt.Sprint(meta(rgd)["name"])
		if name == "app" || name == "claim" || name == "machinesapi" {
			continue
		}
		kind := fmt.Sprint(rgd["spec"].(map[string]any)["schema"].(map[string]any)["kind"])
		rootKinds = append(rootKinds, kind)
		fromRGD[kind] = rootEntries(t, rgd, fixtureName)
		others += len(fromRGD[kind])
		for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
			// An external reference is read, never written.
			tpl, ok := r.(map[string]any)["template"].(map[string]any)
			if !ok {
				continue
			}
			group, _, found := strings.Cut(fmt.Sprint(tpl["apiVersion"]), "/")
			if !found {
				group = ""
			}
			kinds[group+"/"+plural(fmt.Sprint(tpl["kind"]))] = true
		}
	}
	for kind := range fromRGD {
		sort.Strings(fromRGD[kind])
	}
	if !reflect.DeepEqual(fromGuard, fromRGD) {
		for _, kind := range append(rootKinds, "Claim", "MachinesAPI") {
			if !reflect.DeepEqual(fromGuard[kind], fromRGD[kind]) {
				t.Errorf("kro-app-guard's children of %s are not the definition's:\n--- guard\n%s\n--- definition\n%s", kind, strings.Join(fromGuard[kind], "\n"), strings.Join(fromRGD[kind], "\n"))
			}
		}
		if want := len(rootKinds) + 2; len(fromGuard) != want || len(fromRGD) != want {
			t.Errorf("kro-app-guard has children of %d kinds and the definitions of %d, want %d: %v, Claim and MachinesAPI", len(fromGuard), len(fromRGD), want, rootKinds)
		}
	}
	if len(ids)+others != n {
		t.Errorf("%d children, %d guard entries", len(ids)+others, n)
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
	// The two guards match disjoint kinds, but for the kinds of
	// KRO.ownedChildren the App's compositions write
	// (KRO.app.guard.machinesAPI.holds): the HolosAgent's ServiceAccount and
	// StatefulSet, and a ProjectRoot's GroupMembership and what its static
	// sites need (ProjectRoot.sites). kro-app-kinds-guard
	// leaves a HolosAgent's and a ProjectRoot's children of them to
	// kro-child-guard (not-an-owned-child), and kro-child-guard leaves the
	// compositions' to kro-app-guard (not-an-app-child), so each write is
	// still under one of them.
	shared := map[string]bool{"/serviceaccounts": true, "apps/statefulsets": true, "keycloak.holos.run/groupmemberships": true,
		"substrate.holos.run/atespaces": true, "cert-manager.io/certificates": true,
		"gateway.networking.k8s.io/listenersets": true, "gateway.networking.k8s.io/httproutes": true}
	ownedSplit := false
	for _, c := range field(findKind(t, component, "ValidatingAdmissionPolicy", "kro-app-kinds-guard"), "spec", "matchConditions").([]any) {
		if c.(map[string]any)["name"] == "not-an-owned-child" {
			ownedSplit = true
		}
	}
	union := map[string]bool{}
	for k := range kindsGuard {
		union[k] = true
		if childGuard[k] && !(shared[k] && ownedSplit) {
			t.Errorf("%s is under both kro-app-kinds-guard and kro-child-guard", k)
		}
	}
	for k := range childGuard {
		union[k] = true
	}
	// The children of the platform's own definitions beside the App's, the
	// Coder workspace's pod, volume and NetworkPolicy on marina
	// (KRO.ownedChildren, components/kro.cue), are under kro-child-guard
	// too, whatever instance labels they carry, and are no App's.
	want := map[string]bool{}
	for k := range children {
		want[k] = true
	}
	for _, k := range coderWorkspaceChildKinds(t) {
		if k == "/secrets" {
			continue
		}
		if !childGuard[k] {
			t.Errorf("kro-child-guard does not match %s, a Coder workspace's child", k)
		}
		if kindsGuard[k] || children[k] {
			t.Errorf("%s, a Coder workspace's child, is an App's child too", k)
		}
		want[k] = true
	}
	// A ProjectRoot's AppProject is no App's child either.
	const appProjects = "argoproj.io/appprojects"
	if !childGuard[appProjects] {
		t.Errorf("kro-child-guard does not match %s, a ProjectRoot's child", appProjects)
	}
	if kindsGuard[appProjects] || children[appProjects] {
		t.Errorf("%s, a ProjectRoot's child, is an App's child too", appProjects)
	}
	want[appProjects] = true
	if !reflect.DeepEqual(sortedKeys(union), sortedKeys(want)) {
		t.Errorf("kro-child-guard's and kro-app-kinds-guard's kinds are %v, want kro:app:children's, the Coder workspace's and the ProjectRoot's AppProject %v", sortedKeys(union), sortedKeys(want))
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
