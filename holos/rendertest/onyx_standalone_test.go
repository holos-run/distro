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
	"strconv"
	"strings"
	"testing"
)

// The onyx-standalone kind (OnyxStandalone, components/onyx-standalone.cue):
// its AppKind in the machines-api component and its definition in the
// app-definition component.
const (
	onyxKind       = "onyx-standalone"
	onyxRecordKind = "OnyxStandalone"
	onyxPlural     = "onyxstandalones"
	onyxDefinition = "onyx-standalone"
	passthrough    = "machines.holos.run/tls-passthrough"
	appSecretName  = "machines-api-secrets"
	rootKindLabel  = "machines.holos.run/root-kind"
)

// onyxFlySecrets are the fly secrets the onyx-foss fork's
// compose.standalone.yaml needs (deployment/fly/README.md), which the kind's
// definition writes into the app's one Secret.
var onyxFlySecrets = []string{
	"POSTGRES_CA_PEM", "POSTGRES_DB", "POSTGRES_HOST", "POSTGRES_PASSWORD",
	"POSTGRES_USER", "USER_AUTH_SECRET", "WEB_DOMAIN",
}

// TestOnyxStandaloneRendered checks where the kind renders: on marina, which
// holds the Anthropic key and pins the kind's PostgreSQL, its AppKind and its
// definition; on every other cluster, neither, and no grant, guard entry or
// CRD of its record.
func TestOnyxStandaloneRendered(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		components := filepath.Join(dir, "components")
		_, errKind := os.Stat(filepath.Join(components, "machines-api", "appkind-"+onyxKind+".yaml"))
		_, errRGD := os.Stat(filepath.Join(components, "app-definition", "resourcegraphdefinition-"+onyxDefinition+".yaml"))
		want := demoClusters[cluster]
		if got := errKind == nil; got != want {
			t.Errorf("%s: AppKind %s rendered: %v, want %v", cluster, onyxKind, got, want)
		}
		if got := errRGD == nil; got != want {
			t.Errorf("%s: ResourceGraphDefinition %s rendered: %v, want %v", cluster, onyxDefinition, got, want)
		}
		if want {
			continue
		}
		// No other file of the cluster names the record's plural or kind.
		err := filepath.WalkDir(components, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.Contains(string(b), onyxPlural) || strings.Contains(string(b), onyxRecordKind) {
				t.Errorf("%s: %s names the %s kind, which the cluster does not run", cluster, path, onyxKind)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestOnyxStandaloneKind checks marina's AppKind: the definition and record,
// the caps, the registries the fork's compose copies from, and the
// Anthropic credential, the first a kind lists.
func TestOnyxStandaloneKind(t *testing.T) {
	kind := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("machines-api"), "appkind-"+onyxKind+".yaml"))
	spec, _ := kind["spec"].(map[string]any)
	if spec["definition"] != onyxDefinition {
		t.Errorf("definition %v, want %s", spec["definition"], onyxDefinition)
	}
	want := map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": onyxRecordKind, "plural": onyxPlural}
	if !reflect.DeepEqual(spec["record"], want) {
		t.Errorf("record %v, want %v", spec["record"], want)
	}
	machines, _ := spec["machines"].(map[string]any)
	cpus, _ := machines["cpus"].(int)
	mem, _ := machines["memoryMB"].(int)
	// The api, mcp, web and nginx containers share one Machine of 6 GB, and
	// marina's gVisor workers have 3950m allocatable, so no more than 3
	// CPUs.
	if cpus != 3 || mem != 6144 {
		t.Errorf("machines %v, want 3 CPUs and 6144 MB", machines)
	}
	quota, _ := spec["quota"].(map[string]any)
	if q := fmt.Sprint(quota["requestsCPU"]); q != strconv.Itoa(cpus) {
		t.Errorf("quota requestsCPU %s, want the Machine's %d", q, cpus)
	}
	records, _ := spec["records"].(map[string]any)
	// One on marina: one 3-CPU actor fits on its general workers today.
	if records["countsTowardMember"] != true || records["max"] != 1 {
		t.Errorf("records %v, want one on the cluster, counted toward the member", records)
	}
	if d := fmt.Sprint(spec["description"]); !strings.Contains(d, "one Machine") || !strings.Contains(d, "--ha=false") {
		t.Errorf("description %q does not say it runs one Machine, deployed with --ha=false", d)
	}
	if regs := fmt.Sprint(spec["registries"]); regs != "[ghcr.io/holos-run docker.io/onyxdotapp]" {
		t.Errorf("registries %s", regs)
	}
	creds, _ := spec["credentials"].([]any)
	wantCred := map[string]any{"name": "anthropic", "host": "api.anthropic.com", "header": "x-api-key", "secret": "anthropic-api-key", "key": "ANTHROPIC_API_KEY"}
	if len(creds) != 1 || !reflect.DeepEqual(creds[0], wantCred) {
		t.Errorf("credentials %v, want [%v]", creds, wantCred)
	}
}

// onyxResources are the definition's resources by id, and their ids in
// order.
func onyxResources(t *testing.T, rgd map[string]any) (map[string]map[string]any, []string) {
	t.Helper()
	byID := map[string]map[string]any{}
	var ids []string
	for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
		m := r.(map[string]any)
		id := fmt.Sprint(m["id"])
		if byID[id] != nil {
			t.Errorf("two resources have the id %s", id)
		}
		byID[id] = m
		ids = append(ids, id)
	}
	return byID, ids
}

// TestOnyxStandaloneDefinition checks marina's definition of the kind: it
// nests a Claim and a MachinesAPI exactly as the App's does, but for the
// Claim's quota, which is the kind's; its schema is App's; its database is
// one CNPG instance whose -rw Service alone is a data service; and the fly
// secrets the fork's compose needs are written into the app's one Secret,
// read through a store that may read the Secrets they come from and no
// other.
func TestOnyxStandaloneDefinition(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxDefinition+".yaml"))
	app := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-app.yaml"))
	kind := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("machines-api"), "appkind-"+onyxKind+".yaml"))
	byID, ids := onyxResources(t, rgd)
	appByID, appIDs := onyxResources(t, app)

	// The two compositions first, as the App's, but for the Claim's quota.
	if len(ids) < 2 || ids[0] != "claim" || ids[1] != "machinesAPI" || !slices.Equal(appIDs, []string{"claim", "machinesAPI"}) {
		t.Fatalf("resources %v, want claim and machinesAPI first, as the App's %v", ids, appIDs)
	}
	for _, id := range []string{"claim", "machinesAPI"} {
		got, want := deepCopy(t, byID[id]), deepCopy(t, appByID[id])
		if id == "claim" {
			spec := got["template"].(map[string]any)["spec"].(map[string]any)
			quota := kind["spec"].(map[string]any)["quota"].(map[string]any)
			if fmt.Sprint(spec["quotaRequestsCPU"]) != fmt.Sprint(quota["requestsCPU"]) {
				t.Errorf("the Claim's quotaRequestsCPU %v, want the kind's %v", spec["quotaRequestsCPU"], quota["requestsCPU"])
			}
			for _, f := range quotaFields {
				delete(spec, f)
				delete(want["template"].(map[string]any)["spec"].(map[string]any), f)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s differs from the App's:\n--- %s\n%v\n--- app\n%v", id, onyxDefinition, got, want)
		}
	}

	// The schema is App's, but for its kind, its plural and the words
	// that name it.
	schema := deepCopy(t, rgd["spec"].(map[string]any)["schema"].(map[string]any))
	appSchema := deepCopy(t, app["spec"].(map[string]any)["schema"].(map[string]any))
	if schema["kind"] != onyxRecordKind || schema["plural"] != onyxPlural || schema["scope"] != "Cluster" {
		t.Errorf("schema kind %v, plural %v, scope %v", schema["kind"], schema["plural"], schema["scope"])
	}
	for _, s := range []map[string]any{schema, appSchema} {
		delete(s, "kind")
		delete(s, "plural")
	}
	norm := regexp.MustCompile(`description=\\"[^\\]*\\"`)
	sj, _ := json.Marshal(schema)
	aj, _ := json.Marshal(appSchema)
	if a, b := norm.ReplaceAllString(string(sj), ""), norm.ReplaceAllString(string(aj), ""); a != b {
		t.Errorf("the schema is not App's:\n--- %s\n%s\n--- app\n%s", onyxDefinition, a, b)
	}

	// Every resource of its own is in the namespace the Claim made, with a
	// name of no expression.
	for _, id := range ids[2:] {
		md := byID[id]["template"].(map[string]any)["metadata"].(map[string]any)
		if md["namespace"] != "${claim.status.namespace}" {
			t.Errorf("%s is in %v, want the Claim's namespace", id, md["namespace"])
		}
		if strings.Contains(fmt.Sprint(md["name"]), "${") {
			t.Errorf("%s's name %v holds an expression", id, md["name"])
		}
	}

	// The database.
	var db map[string]any
	for _, id := range ids {
		if tpl := byID[id]["template"].(map[string]any); tpl["kind"] == "Cluster" && tpl["apiVersion"] == "postgresql.cnpg.io/v1" {
			if db != nil {
				t.Errorf("more than one CNPG Cluster")
			}
			db = tpl
			if len(byID[id]["readyWhen"].([]any)) == 0 {
				t.Errorf("the Cluster has no readyWhen")
			}
		}
	}
	if db == nil {
		t.Fatalf("no CNPG Cluster among %v", ids)
	}
	dbName := fmt.Sprint(db["metadata"].(map[string]any)["name"])
	dbSpec := db["spec"].(map[string]any)
	if dbSpec["instances"] != 1 {
		t.Errorf("instances %v, want 1", dbSpec["instances"])
	}
	m := regexp.MustCompile(`^ghcr\.io/cloudnative-pg/postgresql:([0-9]+)\.`).FindStringSubmatch(fmt.Sprint(dbSpec["imageName"]))
	if m == nil {
		t.Errorf("imageName %v is not a pinned CNPG PostgreSQL", dbSpec["imageName"])
	} else if major, _ := strconv.Atoi(m[1]); major < 17 {
		t.Errorf("PostgreSQL %d: direct TLS needs 17 or later", major)
	}
	labels, _ := dbSpec["inheritedMetadata"].(map[string]any)["labels"].(map[string]any)
	if labels[passthrough] != "true" {
		t.Errorf("inheritedMetadata.labels %v, want %s: \"true\" on the Services CNPG makes", labels, passthrough)
	}
	disabled := fmt.Sprint(dbSpec["managed"].(map[string]any)["services"].(map[string]any)["disabledDefaultServices"])
	if disabled != "[r ro]" {
		t.Errorf("disabledDefaultServices %s, want [r ro]: -rw is the one data service", disabled)
	}

	// The fly secrets.
	var fly, store, role map[string]any
	for _, id := range ids {
		tpl := byID[id]["template"].(map[string]any)
		switch tpl["kind"] {
		case "ExternalSecret":
			if target := tpl["spec"].(map[string]any)["target"].(map[string]any); target["name"] == appSecretName {
				fly = tpl
			}
		case "SecretStore":
			store = tpl
		case "Role":
			role = tpl
		}
	}
	if fly == nil || store == nil || role == nil {
		t.Fatalf("want an ExternalSecret of %s, a SecretStore and a Role", appSecretName)
	}
	spec := fly["spec"].(map[string]any)
	target := spec["target"].(map[string]any)
	if target["creationPolicy"] != "Merge" {
		t.Errorf("creationPolicy %v, want Merge: the Secret is the MachinesAPI's, and holds the person's fly secrets too", target["creationPolicy"])
	}
	// The template adds no metadata of its own, so none of KRO's labels
	// reach the MachinesAPI's Secret. External Secrets adds its own managed
	// label and data-hash annotation, which this cannot see.
	tmpl := target["template"].(map[string]any)
	if tmpl["metadata"] != nil {
		t.Errorf("the template has metadata %v; it must add none of its own to the MachinesAPI's Secret", tmpl["metadata"])
	}
	data := tmpl["data"].(map[string]any)
	var keys []string
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if !slices.Equal(keys, onyxFlySecrets) {
		t.Errorf("fly secrets %v, want %v", keys, onyxFlySecrets)
	}
	if want := dbName + "-rw.${claim.status.namespace}.svc.cluster.local"; data["POSTGRES_HOST"] != want {
		t.Errorf("POSTGRES_HOST %v, want %s, the name the server certificate holds", data["POSTGRES_HOST"], want)
	}
	if web := fmt.Sprint(data["WEB_DOMAIN"]); !regexp.MustCompile(`^https://\$\{schema\.metadata\.name\}\.app\.marina\.bank\.internal$`).MatchString(web) {
		t.Errorf("WEB_DOMAIN %s", web)
	}
	if ref := spec["secretStoreRef"].(map[string]any); ref["kind"] != "SecretStore" || ref["name"] != "${secretStoreOnyxSecrets.metadata.name}" {
		t.Errorf("secretStoreRef %v", ref)
	}
	var read []string
	for _, d := range spec["data"].([]any) {
		read = append(read, fmt.Sprint(d.(map[string]any)["remoteRef"].(map[string]any)["key"]))
	}
	slices.Sort(read)
	read = slices.Compact(read)
	rules := role["rules"].([]any)
	var names []string
	for _, n := range rules[0].(map[string]any)["resourceNames"].([]any) {
		names = append(names, fmt.Sprint(n))
	}
	slices.Sort(names)
	if len(rules) != 1 || !slices.Equal(names, read) || fmt.Sprint(rules[0].(map[string]any)["verbs"]) != "[get]" {
		t.Errorf("the store's Role %v, want get on exactly %v", rules, read)
	}
	if !slices.Contains(read, dbName+"-app") || !slices.Contains(read, dbName+"-ca") {
		t.Errorf("the fly secrets read %v, want CNPG's %s-app and %s-ca", read, dbName, dbName)
	}
	kube := store["spec"].(map[string]any)["provider"].(map[string]any)["kubernetes"].(map[string]any)
	if kube["remoteNamespace"] != "${claim.status.namespace}" {
		t.Errorf("the store reads %v, want the app's own namespace", kube["remoteNamespace"])
	}
	// The ExternalSecret comes after the MachinesAPI, which makes the
	// Secret it merges into.
	if !strings.Contains(mustJSON(t, fly), "${machinesAPI.metadata.name}") {
		t.Errorf("the fly secrets' ExternalSecret does not refer to the MachinesAPI, so KRO may make it before the Secret")
	}
}

// TestOnyxStandaloneGuards checks that the admission policies and the
// guard know the kind: app-writers and app-record hold its records as
// App's, kro-crd-guard admits its CRD, KRO may write its records and
// status, and kro-app-guard's children of an OnyxStandalone are exactly
// the definition's resources.
func TestOnyxStandaloneGuards(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxDefinition+".yaml"))
	_, ids := onyxResources(t, rgd)

	writers := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-writers.yaml"))
	if !strings.Contains(guardVariable(t, writers, "rooted"), `["App","`+onyxRecordKind+`"`) {
		t.Errorf("app-writers' rooted does not take an %s as a root", onyxRecordKind)
	}
	if rules := resourceRules(t, writers["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"]); !rules["machines.holos.run/"+onyxPlural] {
		t.Errorf("app-writers does not match %s", onyxPlural)
	}
	record := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-record.yaml"))
	if rules := resourceRules(t, record["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"]); !rules["machines.holos.run/"+onyxPlural] || !rules["machines.holos.run/apps"] {
		t.Errorf("app-record matches %v, want apps and %s", sortedKeys(rules), onyxPlural)
	}
	crd := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("kro"), "validatingadmissionpolicy-kro-crd-guard.yaml"))
	if !strings.Contains(mustJSON(t, crd), onyxPlural+".machines.holos.run") {
		t.Errorf("kro-crd-guard does not admit %s.machines.holos.run", onyxPlural)
	}
	kroApp := readYAMLMap(t, filepath.Join(dir, "clusterrole-kro:app.yaml"))
	if rules := resourceRules(t, kroApp["rules"]); !rules["machines.holos.run/"+onyxPlural] || !rules["machines.holos.run/"+onyxPlural+"/status"] {
		t.Errorf("kro:app does not grant KRO %s and its status", onyxPlural)
	}

	guard := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml"))
	var entries map[string][]guardEntry
	if err := json.Unmarshal([]byte(guardVariable(t, guard, "children")), &entries); err != nil {
		t.Fatal(err)
	}
	got := entries[onyxRecordKind]
	if len(got) != len(ids) {
		t.Fatalf("kro-app-guard has %d children of %s, the definition %d", len(got), onyxRecordKind, len(ids))
	}
	want := rootEntries(t, rgd, fixtureName)
	var have []string
	for _, e := range got {
		b, _ := json.Marshal(e)
		have = append(have, string(b))
	}
	sort.Strings(want)
	sort.Strings(have)
	if !slices.Equal(want, have) {
		t.Errorf("kro-app-guard's children of %s are not the definition's:\n--- guard\n%s\n--- definition\n%s", onyxRecordKind, strings.Join(have, "\n"), strings.Join(want, "\n"))
	}
}

// rootObjects are a root definition's children by id, each evaluated for a
// root named app: the root's name and the namespace its Claim made are app,
// and a reference to another child's name is that child's name, which holds
// no expression. It also returns the ids in order.
func rootObjects(t *testing.T, rgd map[string]any, app string) (map[string]map[string]any, []string) {
	t.Helper()
	byID, all := onyxResources(t, rgd)
	// An external reference is read, never written: the guard sees none.
	var ids []string
	for _, id := range all {
		if _, ok := byID[id]["template"]; ok {
			ids = append(ids, id)
		}
	}
	names := map[string]string{}
	for _, id := range ids {
		// A managed data service's Namespace is named for the record.
		names[id] = strings.ReplaceAll(fmt.Sprint(byID[id]["template"].(map[string]any)["metadata"].(map[string]any)["name"]), "${schema.metadata.name}", app)
	}
	expr := regexp.MustCompile(`\$\{([a-zA-Z0-9]+)\.(metadata\.name|status\.namespace)\}`)
	out := map[string]map[string]any{}
	for _, id := range ids {
		out[id] = walkStrings(t, deepCopy(t, byID[id]["template"].(map[string]any)), func(s string) string {
			s = strings.ReplaceAll(s, "${schema.metadata.name}", app)
			return expr.ReplaceAllStringFunc(s, func(e string) string {
				m := expr.FindStringSubmatch(e)
				switch {
				case m[1] == "claim" && m[2] == "status.namespace":
					return app
				case m[2] == "metadata.name" && (m[1] == "claim" || m[1] == "machinesAPI"):
					return app
				case m[2] == "metadata.name" && names[m[1]] != "":
					return names[m[1]]
				}
				t.Errorf("%s holds %s, which the guard cannot match", id, e)
				return e
			})
		}).(map[string]any)
		// A child of a collection (forEach) is named by a prefix and the
		// item's name, which the guard holds as the prefix and *.
		if _, ok := byID[id]["forEach"]; ok {
			md := out[id]["metadata"].(map[string]any)
			md["name"] = collectionName.ReplaceAllString(fmt.Sprint(md["name"]), "*")
		}
		// A rule whose resourceNames are an expression names them for a
		// record with no users of its spec.
		rules, _ := out[id]["rules"].([]any)
		for _, r := range rules {
			m := r.(map[string]any)
			if e, ok := m["resourceNames"].(string); ok {
				m["resourceNames"] = toAnyList(ruleNames(t, strings.TrimSuffix(strings.TrimPrefix(e, "${"), "}"), app))
			}
		}
	}
	return out, ids
}

// ruleNames evaluates expr, a rule's resourceNames as a KRO expression, for
// a record named app whose spec.postgres.users are users.
func ruleNames(t *testing.T, expr, app string, users ...string) []string {
	t.Helper()
	us := []any{}
	for _, u := range users {
		us = append(us, map[string]any{"name": u, "role": "writer"})
	}
	out := evalKRO(t, expr, map[string]any{"schema": map[string]any{
		"metadata": map[string]any{"name": app},
		"spec":     map[string]any{"postgres": map[string]any{"users": us}},
	}})
	var names []string
	for _, n := range out.([]any) {
		names = append(names, fmt.Sprint(n))
	}
	return names
}

// rulePrefix is the prefix of the names a rule's resourceNames expression
// gives beside its fixed ones: the name of a user's, less the user.
func rulePrefix(t *testing.T, expr string) string {
	t.Helper()
	fixed := ruleNames(t, expr, "x")
	more := ruleNames(t, expr, "x", "zz9")
	if len(more) != len(fixed)+1 || !strings.HasSuffix(more[len(more)-1], "zz9") {
		t.Fatalf("%s names %v for one user and %v for none", expr, more, fixed)
	}
	return strings.TrimSuffix(more[len(more)-1], "zz9")
}

func toAnyList(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// collectionName is the expression at the end of a collection child's name.
var collectionName = regexp.MustCompile(`\$\{[^}]*\}$`)

// rootEntries are a root definition's children as kro-app-guard's children
// variable holds them (childEntry), evaluated for a root named app.
func rootEntries(t *testing.T, rgd map[string]any, app string) []string {
	t.Helper()
	objs, ids := rootObjects(t, rgd, app)
	byID, _ := onyxResources(t, rgd)
	var out []string
	for _, id := range ids {
		e := childEntry(objs[id], app)
		// A Role whose rule names a Secret of each user by an expression
		// carries the prefix of those names, which the guard admits.
		tpl := byID[id]["template"].(map[string]any)
		rules, _ := tpl["rules"].([]any)
		for _, r := range rules {
			if x, ok := r.(map[string]any)["resourceNames"].(string); ok {
				var g guardEntry
				if err := json.Unmarshal([]byte(e), &g); err != nil {
					t.Fatal(err)
				}
				g.NamePrefix = rulePrefix(t, strings.TrimSuffix(strings.TrimPrefix(x, "${"), "}"))
				b, _ := json.Marshal(g)
				e = string(b)
			}
		}
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// TestOnyxStandaloneGuardCEL evaluates marina's kro-app-guard and
// app-writers against the writes KRO makes for an OnyxStandalone: each of
// its children as the definition renders them is admitted, created and
// deleted, in the namespace its own Claim made; the database of another
// name, the same database written by an App, a database in a namespace
// another root's Claim made, the store's Role with another Secret, and its
// RoleBinding to another ServiceAccount are refused. app-writers lets KRO
// create the Claim an OnyxStandalone nests.
func TestOnyxStandaloneGuardCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+onyxDefinition+".yaml"))
	const group = "machines.holos.run"
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml")))
	objs, ids := rootObjects(t, rgd, fixtureName)
	claimNS := func(name string) map[string]any {
		return asChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name, "labels": map[string]any{rootKindLabel: onyxRecordKind}}}, "Claim", group, name)
	}
	guard.namespaceObject = claimNS(fixtureName)
	for _, id := range ids {
		o := asChild(objs[id], onyxRecordKind, group, fixtureName)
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
	refused := func(name string, o map[string]any, want string) {
		t.Helper()
		matched, failed := guard.admit(t, kroRequest("CREATE", o), o, nil)
		if !matched {
			t.Errorf("%s: kro-app-guard does not match", name)
			return
		}
		if !strings.Contains(strings.Join(failed, "; "), want) {
			t.Errorf("%s: refused with %v, want %q", name, failed, want)
		}
	}
	db := asChild(objs["database"], onyxRecordKind, group, fixtureName)
	db["metadata"].(map[string]any)["name"] = "other"
	refused("a database of another name", db, "renders no such child")
	refused("the database written by an App", asChild(objs["database"], "App", group, fixtureName), "the definition of App renders no such child")
	elsewhere := asChild(objs["database"], onyxRecordKind, group, fixtureName)
	elsewhere["metadata"].(map[string]any)["namespace"] = "other-app"
	guard.namespaceObject = claimNS("other-app")
	refused("the database in another root's namespace", elsewhere, "renders no such child")
	guard.namespaceObject = claimNS(fixtureName)
	role := asChild(objs["roleOnyxSecretsReader"], onyxRecordKind, group, fixtureName)
	rule := role["rules"].([]any)[0].(map[string]any)
	rule["resourceNames"] = append(rule["resourceNames"].([]any), appSecretName)
	refused("the store's Role with the app's own Secret", role, "its rules are not the ones")
	binding := asChild(objs["roleBindingOnyxSecretsReader"], onyxRecordKind, group, fixtureName)
	binding["subjects"].([]any)[0].(map[string]any)["name"] = "default"
	refused("the store's RoleBinding to another ServiceAccount", binding, "its roleRef and subjects are not")

	// An App and an OnyxStandalone of one name: the namespace an App's
	// Claim made, labelled for App, takes none of an OnyxStandalone's
	// children, and one with no root-kind label neither.
	for _, rk := range []string{"App", ""} {
		ns := claimNS(fixtureName)
		labels := ns["metadata"].(map[string]any)["labels"].(map[string]any)
		delete(labels, rootKindLabel)
		if rk != "" {
			labels[rootKindLabel] = rk
		}
		guard.namespaceObject = ns
		refused("the database in the namespace of an App's Claim, root-kind "+rk, asChild(objs["database"], onyxRecordKind, group, fixtureName), "only where that Claim is of a root of the same kind")
	}
	guard.namespaceObject = claimNS(fixtureName)

	// app-writers: KRO creates the Claim an OnyxStandalone of the same name
	// nests.
	wp := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-writers.yaml"))
	if _, ok := wp["spec"].(map[string]any)["matchConditions"]; !ok {
		wp["spec"].(map[string]any)["matchConditions"] = []any{}
	}
	writers := newPolicyEval(t, wp)
	claim := asChild(objs["claim"], onyxRecordKind, group, fixtureName)
	req := kroRequest("CREATE", claim)
	req["kind"] = map[string]any{"group": group, "version": "v1alpha1", "kind": "Claim"}
	if matched, failed := writers.admit(t, req, claim, nil); !matched || len(failed) > 0 {
		t.Errorf("app-writers on KRO's create of an OnyxStandalone's Claim: matched %v, refused %v", matched, failed)
	}

	// The Claim's Namespace names its root's kind from the instance kind
	// label KRO stamps on the Claim, which no definition can set.
	claimRGD := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-claim.yaml"))
	if !strings.Contains(mustJSON(t, claimRGD), `"`+rootKindLabel+`":"${`+rootKindExpr+`}"`) {
		t.Errorf("the Claim's Namespace has no %s label from %s", rootKindLabel, rootKindExpr)
	}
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
