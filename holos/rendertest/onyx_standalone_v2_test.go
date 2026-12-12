package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The onyx-standalone kind's second version, onyx-standalone-v2
// (OnyxStandalone.managed, components/onyx-standalone.cue): a root kind of
// its own, whose record kind and definition are new, so that the live apps
// of onyx-standalone keep their own database. A person gets its database
// with fly launch --db=mpg.
const (
	onyxV2Kind       = "onyx-standalone-v2"
	onyxV2RecordKind = "OnyxStandaloneV2"
	onyxV2Plural     = "onyxstandalonev2s"
	onyxV2Definition = "onyx-standalone-v2"
)

// onyxV2FlySecrets are the fly secrets the definition writes: those that are
// no database's. DATABASE_URL comes from fly launch --db=mpg, and
// DATABASE_CA_PEM from machines-api's attachment at the deploy.
var onyxV2FlySecrets = []string{"USER_AUTH_SECRET", "WEB_DOMAIN"}

// TestOnyxStandaloneV2Rendered checks that the second version renders on
// the demo clusters alone, which have the managed data services, beside the
// first, and that no other cluster's render names its record.
func TestOnyxStandaloneV2Rendered(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		components := filepath.Join(dir, "components")
		want := demoClusters[cluster]
		for _, f := range []string{
			filepath.Join("machines-api", "appkind-"+onyxV2Kind+".yaml"),
			filepath.Join("app-definition", "resourcegraphdefinition-"+onyxV2Definition+".yaml"),
			filepath.Join("machines-api", "appkind-"+onyxKind+".yaml"),
			filepath.Join("app-definition", "resourcegraphdefinition-"+onyxDefinition+".yaml"),
		} {
			_, err := os.Stat(filepath.Join(components, f))
			if got := err == nil; got != want {
				t.Errorf("%s: %s rendered: %v, want %v", cluster, f, got, want)
			}
		}
		if want {
			continue
		}
		err := filepath.WalkDir(components, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), onyxV2Plural) || strings.Contains(string(b), onyxV2RecordKind) {
				t.Errorf("%s: %s names the %s kind, which the cluster does not run", cluster, path, onyxV2Kind)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestOnyxStandaloneV2Kind checks marina's AppKind: its own definition and
// record kind, a description that tells a person to launch it with
// --db=mpg, and everything else as the first version's.
func TestOnyxStandaloneV2Kind(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("machines-api"))
	v2 := readYAMLMap(t, filepath.Join(dir, "appkind-"+onyxV2Kind+".yaml"))
	v1 := readYAMLMap(t, filepath.Join(dir, "appkind-"+onyxKind+".yaml"))
	spec := deepCopy(t, v2["spec"].(map[string]any))
	if spec["definition"] != onyxV2Definition {
		t.Errorf("definition %v, want %s", spec["definition"], onyxV2Definition)
	}
	want := map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": onyxV2RecordKind, "plural": onyxV2Plural}
	if !reflect.DeepEqual(spec["record"], want) {
		t.Errorf("record %v, want %v", spec["record"], want)
	}
	d := fmt.Sprint(spec["description"])
	for _, s := range []string{"fly launch --kind " + onyxV2Kind, "--db=mpg", "--ha=false", "one Machine"} {
		if !strings.Contains(d, s) {
			t.Errorf("description %q does not say %q", d, s)
		}
	}
	old := deepCopy(t, v1["spec"].(map[string]any))
	for _, k := range []string{"definition", "record", "description"} {
		delete(spec, k)
		delete(old, k)
	}
	if !reflect.DeepEqual(spec, old) {
		t.Errorf("the spec differs from %s's beyond its definition, record and description:\n--- %s\n%v\n--- %s\n%v", onyxKind, onyxV2Kind, spec, onyxKind, old)
	}
	if !reflect.DeepEqual(v2["metadata"].(map[string]any)["labels"], v1["metadata"].(map[string]any)["labels"]) {
		t.Errorf("labels differ from %s's", onyxKind)
	}
}

// TestOnyxStandaloneV2Definition checks marina's definition: it is the first
// version's but for the record kind and the database, so it makes no CNPG
// Cluster, its store reads USER_AUTH_SECRET's Secret alone, and the fly
// secrets it writes are no database's.
func TestOnyxStandaloneV2Definition(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxV2Definition+".yaml"))
	v1 := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxDefinition+".yaml"))
	byID, ids := onyxResources(t, rgd)
	v1ByID, v1IDs := onyxResources(t, v1)

	schema := rgd["spec"].(map[string]any)["schema"].(map[string]any)
	if schema["kind"] != onyxV2RecordKind || schema["plural"] != onyxV2Plural || schema["scope"] != "Cluster" {
		t.Errorf("schema kind %v, plural %v, scope %v", schema["kind"], schema["plural"], schema["scope"])
	}
	if want := slices.DeleteFunc(slices.Clone(v1IDs), func(id string) bool { return id == "database" }); !slices.Equal(ids, want) {
		t.Fatalf("resources %v, want the first version's but the database, %v", ids, want)
	}
	for _, id := range ids {
		if tpl := byID[id]["template"].(map[string]any); tpl["apiVersion"] == "postgresql.cnpg.io/v1" {
			t.Errorf("%s is a CloudNativePG %v", id, tpl["kind"])
		}
	}
	// Every resource but the store's Role and the fly secrets is the first
	// version's.
	for _, id := range ids {
		if id == "roleOnyxSecretsReader" || id == "externalSecretOnyxFlySecrets" {
			continue
		}
		if !reflect.DeepEqual(byID[id], v1ByID[id]) {
			t.Errorf("%s differs from the first version's", id)
		}
	}

	role := byID["roleOnyxSecretsReader"]["template"].(map[string]any)
	if got := fmt.Sprint(role["rules"]); got != "[map[apiGroups:[] resourceNames:[onyx-user-auth] resources:[secrets] verbs:[get]]]" {
		t.Errorf("the store's Role %s, want get on onyx-user-auth alone", got)
	}
	fly := byID["externalSecretOnyxFlySecrets"]["template"].(map[string]any)
	spec := fly["spec"].(map[string]any)
	target := spec["target"].(map[string]any)
	if target["name"] != appSecretName || target["creationPolicy"] != "Merge" {
		t.Errorf("target %v, want a merge into %s", target, appSecretName)
	}
	var keys []string
	for k := range target["template"].(map[string]any)["data"].(map[string]any) {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !slices.Equal(keys, onyxV2FlySecrets) {
		t.Errorf("fly secrets %v, want %v", keys, onyxV2FlySecrets)
	}
	var read []string
	for _, d := range spec["data"].([]any) {
		read = append(read, fmt.Sprint(d.(map[string]any)["remoteRef"].(map[string]any)["key"]))
	}
	if !slices.Equal(read, []string{"onyx-user-auth"}) {
		t.Errorf("the fly secrets read %v, want onyx-user-auth alone", read)
	}
	ann := fly["metadata"].(map[string]any)["annotations"].(map[string]any)
	if _, ok := ann["machines.holos.run/after-database"]; ok || ann["machines.holos.run/after-machinesAPI"] == nil {
		t.Errorf("the fly secrets' annotations %v, want after the MachinesAPI and no database", ann)
	}
}

// TestOnyxStandaloneV2Guards checks that the policies know the record kind,
// and that kro-app-guard's children of an OnyxStandaloneV2 are exactly the
// definition's resources.
func TestOnyxStandaloneV2Guards(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxV2Definition+".yaml"))
	_, ids := onyxResources(t, rgd)

	writers := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-writers.yaml"))
	if rules := resourceRules(t, writers["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"]); !rules["machines.holos.run/"+onyxV2Plural] {
		t.Errorf("app-writers does not match %s", onyxV2Plural)
	}
	record := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-record.yaml"))
	if rules := resourceRules(t, record["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"]); !rules["machines.holos.run/"+onyxV2Plural] {
		t.Errorf("app-record does not match %s", onyxV2Plural)
	}
	crd := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("kro"), "validatingadmissionpolicy-kro-crd-guard.yaml"))
	if !strings.Contains(mustJSON(t, crd), onyxV2Plural+".machines.holos.run") {
		t.Errorf("kro-crd-guard does not admit %s.machines.holos.run", onyxV2Plural)
	}
	kroApp := readYAMLMap(t, filepath.Join(dir, "clusterrole-kro:app.yaml"))
	if rules := resourceRules(t, kroApp["rules"]); !rules["machines.holos.run/"+onyxV2Plural] || !rules["machines.holos.run/"+onyxV2Plural+"/status"] {
		t.Errorf("kro:app does not grant KRO %s and its status", onyxV2Plural)
	}

	guard := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml"))
	var entries map[string][]guardEntry
	if err := json.Unmarshal([]byte(guardVariable(t, guard, "children")), &entries); err != nil {
		t.Fatal(err)
	}
	got := entries[onyxV2RecordKind]
	if len(got) != len(ids) {
		t.Fatalf("kro-app-guard has %d children of %s, the definition %d", len(got), onyxV2RecordKind, len(ids))
	}
	want := rootEntries(t, rgd, fixtureName)
	var have []string
	for _, e := range got {
		b, _ := json.Marshal(e)
		have = append(have, string(b))
	}
	sort.Strings(have)
	if !slices.Equal(want, have) {
		t.Errorf("kro-app-guard's children of %s are not the definition's:\n--- guard\n%s\n--- definition\n%s", onyxV2RecordKind, strings.Join(have, "\n"), strings.Join(want, "\n"))
	}
}

// TestOnyxStandaloneV2GuardCEL evaluates marina's kro-app-guard against the
// writes KRO makes for an OnyxStandaloneV2: each child the definition
// renders is admitted, created and deleted, in the namespace its own Claim
// made, and the first version's database, which this version does not
// make, is refused.
func TestOnyxStandaloneV2GuardCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxV2Definition+".yaml"))
	v1 := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxDefinition+".yaml"))
	const group = "machines.holos.run"
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml")))
	guard.namespaceObject = asChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": fixtureName, "labels": map[string]any{rootKindLabel: onyxV2RecordKind}}}, "Claim", group, fixtureName)
	objs, ids := rootObjects(t, rgd, fixtureName)
	for _, id := range ids {
		o := asChild(objs[id], onyxV2RecordKind, group, fixtureName)
		for _, op := range []string{"CREATE", "DELETE"} {
			obj, old := o, map[string]any(nil)
			if op == "DELETE" {
				obj, old = nil, o
			}
			matched, failed := guard.admit(t, kroRequest(op, o), obj, old)
			if !matched || len(failed) > 0 {
				t.Errorf("%s %s: matched %v, refused %v; want admitted", op, id, matched, failed)
			}
		}
	}
	v1Objs, _ := rootObjects(t, v1, fixtureName)
	db := asChild(v1Objs["database"], onyxV2RecordKind, group, fixtureName)
	matched, failed := guard.admit(t, kroRequest("CREATE", db), db, nil)
	if !matched || !strings.Contains(strings.Join(failed, "; "), "renders no such child") {
		t.Errorf("the first version's database written by an %s: matched %v, refused %v", onyxV2RecordKind, matched, failed)
	}
}
