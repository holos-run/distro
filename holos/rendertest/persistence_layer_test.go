package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The onyx-root, onyx-data, onyx-app and onyx-live kinds (PersistenceLayer,
// components/persistence-layer.cue): their AppKinds in the machines-api
// component, their definitions in the app-definition component, and the
// approval of a layer's Valkey certificates in the private-ca component. An
// AppKind's name differs from its record's kind and its definition, which the
// live records are made from.
const (
	layerKind        = "onyx-root"
	layerRecordKind  = "PersistenceLayer"
	layerDef         = "persistence-layer"
	layerAppKind     = "onyx-data"
	layerAppRecord   = "LayerApp"
	layerAppDef      = "layer-app"
	previewKind      = "onyx-app"
	previewRecord    = "OnyxPreview"
	previewDef       = "onyx-preview"
	liveKind         = "onyx-live"
	liveRecord       = "OnyxLive"
	liveDef          = "onyx-live"
	setSecretName    = "machines-api-set-secrets"
	ownerSecretName  = "machines-api-set-owner-secrets"
	valkeyCAPolicy   = "persistence-layer-valkey-ca"
	valkeyTLSPolicy  = "persistence-layer-valkey-server"
	layerFixtureName = "onyx-layer-3f9a"
)

// layerSetSecrets are the keys of the set's secrets, which machines-api
// gives every member of a layer at boot: what the holos-run/onyx-foss fork's
// layer and preview composes read (deployment/fly/README.md).
var layerSetSecrets = []string{
	"OPENSEARCH_ADMIN_PASSWORD", "OPENSEARCH_ADMIN_USERNAME", "OPENSEARCH_HOST",
	"POSTGRES_CA_PEM", "POSTGRES_DB", "POSTGRES_HOST", "POSTGRES_PASSWORD", "POSTGRES_USER",
	"REDIS_CA_PEM", "REDIS_HOST", "REDIS_PASSWORD",
	"S3_AWS_ACCESS_KEY_ID", "S3_AWS_SECRET_ACCESS_KEY", "S3_ENDPOINT_URL",
	"USER_AUTH_SECRET",
}

// layerOwnerOnly are the keys of the owner set secrets beside
// layerSetSecrets: the members' users and passwords, from which the layer's
// background makes the members' RustFS and OpenSearch users
// (MachinesAPI.ownerSetSecrets).
var layerOwnerOnly = []string{
	"HOLOS_MEMBER_OPENSEARCH_PASSWORD", "HOLOS_MEMBER_OPENSEARCH_USERNAME",
	"HOLOS_MEMBER_POSTGRES_PASSWORD", "HOLOS_MEMBER_POSTGRES_USER",
	"HOLOS_MEMBER_S3_ACCESS_KEY_ID", "HOLOS_MEMBER_S3_SECRET_ACCESS_KEY",
}

// The members' users (PersistenceLayer.members).
const (
	memberPostgres   = "onyx_member"
	memberS3         = "onyx-member"
	memberOpenSearch = "onyx_member"
)

// TestPersistenceLayerRendered checks where the kinds render: on marina,
// which pins machines-api with setApps and the layer's Valkey, the four
// AppKinds, definitions and the two certificate policies; on every other
// cluster none of them.
func TestPersistenceLayerRendered(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		components := filepath.Join(dir, "components")
		want := demoClusters[cluster]
		files := []string{
			filepath.Join("private-ca", "certificaterequestpolicy-"+valkeyCAPolicy+".yaml"),
			filepath.Join("private-ca", "certificaterequestpolicy-"+valkeyTLSPolicy+".yaml"),
		}
		for k, def := range map[string]string{layerKind: layerDef, layerAppKind: layerAppDef, previewKind: previewDef, liveKind: liveDef} {
			files = append(files,
				filepath.Join("machines-api", "appkind-"+k+".yaml"),
				filepath.Join("app-definition", "resourcegraphdefinition-"+def+".yaml"))
		}
		for _, f := range files {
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
			for _, k := range []string{layerRecordKind, layerAppRecord, previewRecord, liveRecord} {
				if strings.Contains(string(b), k) {
					t.Errorf("%s: %s names %s, which the cluster does not run", cluster, path, k)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestPersistenceLayerKinds checks marina's four AppKinds: the definition
// and record each registers and the description fly kinds prints, who creates
// them, the set each takes part in, the caps, the schema parameter, the
// registries, the credential and the layer apps' egress.
func TestPersistenceLayerKinds(t *testing.T) {
	read := func(k string) map[string]any {
		kind := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("machines-api"), "appkind-"+k+".yaml"))
		return kind["spec"].(map[string]any)
	}
	layer, app, preview, live := read(layerKind), read(layerAppKind), read(previewKind), read(liveKind)

	for name, c := range map[string]struct {
		spec                     map[string]any
		record, def, description string
	}{
		layerKind:    {layer, layerRecordKind, layerDef, "Root container for a set of applications that share a schema version. Runs PostgreSQL and Valkey as pods, since Substrate does not support TCP well."},
		layerAppKind: {app, layerAppRecord, layerAppDef, "Stateful HTTP app or background worker that serves a root layer, which it joins."},
		previewKind:  {preview, previewRecord, previewDef, "Stateless HTTP app, joins a root layer. Substrate supports HTTP well."},
		liveKind:     {live, liveRecord, liveDef, "Stateless HTTP app at the head of a root layer's branch, joins a root layer. Made by the layer workflow."},
	} {
		if got := c.spec["record"].(map[string]any)["kind"]; got != c.record {
			t.Errorf("%s: record kind %v, want %s, the live records' kind", name, got, c.record)
		}
		if got := c.spec["definition"]; got != c.def {
			t.Errorf("%s: definition %v, want %s", name, got, c.def)
		}
		if got := c.spec["description"]; got != c.description {
			t.Errorf("%s: description %q, want %q", name, got, c.description)
		}
	}

	for name, spec := range map[string]map[string]any{layerKind: layer, layerAppKind: app, liveKind: live} {
		if fmt.Sprint(spec["creators"]) != "[previews-worker]" {
			t.Errorf("%s: creators %v, want previews-worker alone", name, spec["creators"])
		}
		records := spec["records"].(map[string]any)
		if records["countsTowardMember"] != false || records["max"] == nil {
			t.Errorf("%s: records %v, want a max and none toward a member", name, records)
		}
	}
	if _, ok := preview["creators"]; ok {
		t.Errorf("%s: creators %v, want people", previewKind, preview["creators"])
	}
	if r := preview["records"].(map[string]any); r["countsTowardMember"] != true {
		t.Errorf("%s: records %v, want counted toward the creator", previewKind, r)
	}
	// The live app is a preview the client makes: the same Machines, quota,
	// set, registries and credential, and two records, one for each of two
	// layers.
	if r := live["records"].(map[string]any); fmt.Sprint(r["max"]) != "2" {
		t.Errorf("%s: records %v, want a max of 2", liveKind, r)
	}
	for _, k := range []string{"machines", "quota", "sets", "registries", "credentials", "egress"} {
		if !reflect.DeepEqual(live[k], preview[k]) {
			t.Errorf("%s: %s %v, want %s's %v", liveKind, k, live[k], previewKind, preview[k])
		}
	}

	if !reflect.DeepEqual(layer["sets"], map[string]any{"root": true}) {
		t.Errorf("%s: sets %v, want a root", layerKind, layer["sets"])
	}
	// The layer's background runs with the layer's previews once the
	// pinned machines-api runs a set's workers (MachinesAPI.memberWorkers),
	// which is the release whose AppKind CRD has sets.runsWithMembers: the
	// AppKind names it exactly when the CRD rendered beside it takes it.
	wantApp := map[string]any{"joins": []any{layerKind, layerV2Kind}, "serves": true}
	crd, err := os.ReadFile(filepath.Join(repoRoot(t), marinaComponent("machines-api"), "customresourcedefinition-appkinds.machines.holos.run.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(crd), "runsWithMembers:") {
		wantApp["runsWithMembers"] = []any{"background"}
	}
	// The layer's own apps get the owner set secrets once the pinned
	// machines-api gives them by kind (MachinesAPI.ownerSetSecrets), whose
	// AppKind CRD takes sets.secrets; a preview never says so, and gets
	// the scoped ones.
	if sets, _ := app["sets"].(map[string]any); sets["secrets"] != nil {
		if !strings.Contains(string(crd), "machines-api-set-owner-secrets") {
			t.Errorf("%s: sets.secrets %v, which the rendered AppKind CRD does not take", layerAppKind, sets["secrets"])
		}
		wantApp["secrets"] = "owner"
	}
	if !reflect.DeepEqual(app["sets"], wantApp) {
		t.Errorf("%s: sets %v, want %v", layerAppKind, app["sets"], wantApp)
	}
	if !reflect.DeepEqual(preview["sets"], map[string]any{"joins": []any{layerKind, layerV2Kind}}) {
		t.Errorf("%s: sets %v, want a member of %s or %s that does not serve", previewKind, preview["sets"], layerKind, layerV2Kind)
	}

	params, _ := layer["parameters"].([]any)
	if len(params) != 1 {
		t.Fatalf("%s: parameters %v, want schema alone", layerKind, params)
	}
	p := params[0].(map[string]any)
	if p["name"] != "schema" || p["field"] != "spec.schema" || p["required"] != true || p["type"] != "string" {
		t.Errorf("%s: parameter %v, want a required string schema at spec.schema", layerKind, p)
	}

	// Every Machine fits a marina general worker, 3950m: no more than 3
	// CPUs. A preview is 8192 MB, the layer apps' largest 6144 MB.
	for name, c := range map[string]struct {
		spec       map[string]any
		cpus, memM int
	}{layerAppKind: {app, 3, 6144}, previewKind: {preview, 3, 8192}} {
		m := c.spec["machines"].(map[string]any)
		if m["cpus"] != c.cpus || m["memoryMB"] != c.memM {
			t.Errorf("%s: machines %v, want %d CPUs and %d MB", name, m, c.cpus, c.memM)
		}
	}

	wantCred := []any{map[string]any{"name": "anthropic", "host": "api.anthropic.com", "header": "x-api-key", "secret": "anthropic-api-key", "key": "ANTHROPIC_API_KEY"}}
	for name, spec := range map[string]map[string]any{layerAppKind: app, previewKind: preview} {
		if !reflect.DeepEqual(spec["credentials"], wantCred) {
			t.Errorf("%s: credentials %v, want the Anthropic key", name, spec["credentials"])
		}
	}
	if _, ok := layer["credentials"]; ok {
		t.Errorf("%s: credentials %v, want none: it runs no Machine", layerKind, layer["credentials"])
	}
	if fmt.Sprint(app["egress"]) != "[holos.run]" {
		t.Errorf("%s: egress %v, want holos.run alone", layerAppKind, app["egress"])
	}
	for name, spec := range map[string]map[string]any{layerKind: layer, previewKind: preview} {
		if _, ok := spec["egress"]; ok {
			t.Errorf("%s: egress %v, want none", name, spec["egress"])
		}
	}
	if regs := fmt.Sprint(app["registries"]); regs != "[ghcr.io/holos-run docker.io/rustfs docker.io/opensearchproject]" {
		t.Errorf("%s: registries %s", layerAppKind, regs)
	}
	if regs := fmt.Sprint(preview["registries"]); regs != "[ghcr.io/holos-run docker.io/onyxdotapp]" {
		t.Errorf("%s: registries %s", previewKind, regs)
	}
}

// TestPersistenceLayerDefinition checks marina's three definitions: each
// nests the Claim and the MachinesAPI; the layer's schema takes schema and
// no root, and the members' take a required root; the layer's database and
// Valkey are its data services; Valkey takes its password from a Secret,
// never an argument, and runs TLS alone; the set's secrets hold exactly the
// keys the fork reads, read through a store that reads exactly their
// Secrets; machines-api may get the set's secrets and nothing else; and a
// preview, and the live app, write their own WEB_DOMAIN.
func TestPersistenceLayerDefinition(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	read := func(k string) map[string]any {
		return readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+k+".yaml"))
	}
	layer, app, preview, live := read(layerDef), read(layerAppDef), read(previewDef), read(liveDef)

	specOf := func(rgd map[string]any) map[string]any {
		return rgd["spec"].(map[string]any)["schema"].(map[string]any)["spec"].(map[string]any)
	}
	if s := specOf(layer); s["root"] != nil || !strings.Contains(fmt.Sprint(s["schema"]), "required=true immutable=true") {
		t.Errorf("%s schema spec %v: want a required immutable schema and no root", layerKind, s)
	}
	for name, rgd := range map[string]map[string]any{layerAppKind: app, previewKind: preview, liveKind: live} {
		if s := specOf(rgd); !strings.HasPrefix(fmt.Sprint(s["root"]), "string | required=true immutable=true") || s["schema"] != nil {
			t.Errorf("%s schema spec %v: want a required immutable root", name, s)
		}
	}

	for name, rgd := range map[string]map[string]any{layerKind: layer, layerAppKind: app, previewKind: preview, liveKind: live} {
		_, ids := onyxResources(t, rgd)
		if len(ids) < 2 || ids[0] != "claim" || ids[1] != "machinesAPI" {
			t.Errorf("%s: resources start %v, want claim and machinesAPI", name, ids)
		}
	}
	if _, ids := onyxResources(t, app); len(ids) != 2 {
		t.Errorf("%s: resources %v, want the Claim and the MachinesAPI alone", layerAppKind, ids)
	}

	objs, _ := rootObjects(t, layer, layerFixtureName)

	// The data services.
	db := objs["database"]
	if got := fmt.Sprint(db["spec"].(map[string]any)["inheritedMetadata"]); !strings.Contains(got, passthrough) {
		t.Errorf("database inheritedMetadata %s: no %s", got, passthrough)
	}
	svc := objs["serviceValkey"]
	if svc["metadata"].(map[string]any)["labels"].(map[string]any)[passthrough] != "true" {
		t.Errorf("valkey Service not labelled %s", passthrough)
	}
	if p := svc["spec"].(map[string]any)["ports"].([]any)[0].(map[string]any); fmt.Sprint(p["port"]) != "6379" {
		t.Errorf("valkey Service port %v, want 6379", p["port"])
	}
	sts := objs["statefulSetValkey"]
	pod := sts["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	c := pod["containers"].([]any)[0].(map[string]any)
	cmd := fmt.Sprint(c["command"])
	// With the owner set secrets, the layer's members share Valkey's one
	// user, default, held to an ACL that refuses the commands that would
	// wipe, reconfigure or stop it.
	_, scoped := objs["externalSecretLayerSetOwnerSecrets"]
	auth := "requirepass $VALKEY_PASSWORD"
	if scoped {
		auth = "sanitize-dump-payload yes\nuser default on >$VALKEY_PASSWORD ~* &* +@all -@admin -flushall -flushdb -swapdb -keys -restore -restore-asking -migrate -script|flush -script|kill -function|flush -function|delete -function|kill -function|restore"
		if strings.Contains(cmd, "requirepass") {
			t.Errorf("valkey command %q: requirepass beside the default user's ACL", cmd)
		}
	}
	for _, want := range []string{"port 0", "tls-port 6379", "tls-cert-file /tls/tls.crt", auth, "exec valkey-server /tmp/valkey.conf"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("valkey command %q lacks %q", cmd, want)
		}
	}
	if !strings.Contains(fmt.Sprint(c["image"]), "@sha256:") {
		t.Errorf("valkey image %v is not pinned by digest", c["image"])
	}
	env := c["env"].([]any)[0].(map[string]any)
	if env["name"] != "VALKEY_PASSWORD" || env["valueFrom"] == nil {
		t.Errorf("valkey env %v: want VALKEY_PASSWORD from a Secret", env)
	}
	if sc := pod["securityContext"].(map[string]any); sc["runAsNonRoot"] != true {
		t.Errorf("valkey pod securityContext %v: want runAsNonRoot", sc)
	}
	tls := objs["certificateValkeyTLS"]["spec"].(map[string]any)
	if got := fmt.Sprint(tls["dnsNames"]); got != "[valkey."+layerFixtureName+".svc.cluster.local]" {
		t.Errorf("valkey certificate dnsNames %s", got)
	}
	if ref := tls["issuerRef"].(map[string]any); ref["kind"] != "Issuer" || ref["name"] != "valkey-ca" {
		t.Errorf("valkey certificate issuer %v, want the layer's CA Issuer", ref)
	}

	// The set's secrets: one ExternalSecret for each set secret, with the
	// owner set secrets the members' scoped one beside the owner's.
	setData := func(id, name string) (map[string]any, []map[string]any) {
		t.Helper()
		es := objs[id]["spec"].(map[string]any)
		target := es["target"].(map[string]any)
		if target["name"] != name || target["creationPolicy"] != "Owner" {
			t.Errorf("%s target %v, want %s, owned", id, target, name)
		}
		var refs []map[string]any
		for _, d := range es["data"].([]any) {
			refs = append(refs, d.(map[string]any))
		}
		return target["template"].(map[string]any)["data"].(map[string]any), refs
	}
	keysOf := func(m map[string]any) []string {
		var keys []string
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys
	}
	data, refs := setData("externalSecretLayerSetSecrets", setSecretName)
	if !reflect.DeepEqual(keysOf(data), layerSetSecrets) {
		t.Errorf("set secrets keys %v, want %v", keysOf(data), layerSetSecrets)
	}
	for k, want := range map[string]string{
		"S3_ENDPOINT_URL": "http://set-" + layerFixtureName + "-rustfs.machines-api.svc.cluster.local:8082",
		"OPENSEARCH_HOST": "set-" + layerFixtureName + "-opensearch.machines-api.svc.cluster.local",
		"POSTGRES_HOST":   "db-rw." + layerFixtureName + ".svc.cluster.local",
		"REDIS_HOST":      "valkey." + layerFixtureName + ".svc.cluster.local",
	} {
		if data[k] != want {
			t.Errorf("set secret %s = %v, want %s", k, data[k], want)
		}
	}
	allRefs := refs
	if scoped {
		// The members' set secrets name the members' users, and read none
		// of the owner's credentials: not the database owner's login, the
		// RustFS root key nor OpenSearch's admin password.
		for k, want := range map[string]string{
			"POSTGRES_USER":             memberPostgres,
			"S3_AWS_ACCESS_KEY_ID":      memberS3,
			"OPENSEARCH_ADMIN_USERNAME": memberOpenSearch,
		} {
			if data[k] != want {
				t.Errorf("the members' set secret %s = %v, want %s", k, data[k], want)
			}
		}
		for _, r := range refs {
			rr := r["remoteRef"].(map[string]any)
			switch key, prop := fmt.Sprint(rr["key"]), fmt.Sprint(rr["property"]); {
			case key == "db-app" && prop != "dbname",
				key == "layer-s3-access-key", key == "layer-s3-secret-key", key == "layer-opensearch-admin":
				t.Errorf("the members' set secrets read the owner's %s %s", key, prop)
			}
		}
		odata, orefs := setData("externalSecretLayerSetOwnerSecrets", ownerSecretName)
		want := append(slices.Clone(layerSetSecrets), layerOwnerOnly...)
		sort.Strings(want)
		if !reflect.DeepEqual(keysOf(odata), want) {
			t.Errorf("owner set secrets keys %v, want %v", keysOf(odata), want)
		}
		for k, want := range map[string]string{
			"OPENSEARCH_ADMIN_USERNAME":        "admin",
			"HOLOS_MEMBER_POSTGRES_USER":       memberPostgres,
			"HOLOS_MEMBER_S3_ACCESS_KEY_ID":    memberS3,
			"HOLOS_MEMBER_OPENSEARCH_USERNAME": memberOpenSearch,
		} {
			if odata[k] != want {
				t.Errorf("owner set secret %s = %v, want %s", k, odata[k], want)
			}
		}
		for _, k := range layerSetSecrets {
			if k != "POSTGRES_USER" && k != "POSTGRES_PASSWORD" && !strings.HasPrefix(k, "S3_AWS_") && !strings.HasPrefix(k, "OPENSEARCH_ADMIN_") && odata[k] != data[k] {
				t.Errorf("set secret %s differs: owner %v, members %v", k, odata[k], data[k])
			}
		}
		allRefs = append(allRefs, orefs...)

		// The members' PostgreSQL role, which CloudNativePG makes from a
		// basic-auth Secret that names it; it owns nothing.
		var member map[string]any
		for _, r := range db["spec"].(map[string]any)["managed"].(map[string]any)["roles"].([]any) {
			if r := r.(map[string]any); r["name"] == memberPostgres {
				member = r
			}
		}
		if member == nil || member["login"] != true || member["superuser"] != false || member["createdb"] != false || member["createrole"] != false ||
			fmt.Sprint(member["passwordSecret"]) != "map[name:layer-pg-member]" {
			t.Errorf("the members' managed role %v", member)
		}
		pg := objs["externalSecretPGMember"]["spec"].(map[string]any)["target"].(map[string]any)["template"].(map[string]any)
		if pg["type"] != "kubernetes.io/basic-auth" || fmt.Sprint(pg["data"]) != "map[username:"+memberPostgres+"]" {
			t.Errorf("the members' role Secret template %v", pg)
		}
	} else if _, ok := objs["externalSecretPGMember"]; ok {
		t.Errorf("the members' role Secret renders without the owner set secrets")
	}
	var sources []string
	for _, d := range allRefs {
		sources = append(sources, fmt.Sprint(d["remoteRef"].(map[string]any)["key"]))
	}
	slices.Sort(sources)
	sources = slices.Compact(sources)
	var granted []string
	for _, n := range objs["roleLayerSecretsReader"]["rules"].([]any)[0].(map[string]any)["resourceNames"].([]any) {
		granted = append(granted, fmt.Sprint(n))
	}
	slices.Sort(granted)
	// The store reads the set secrets' sources and, with the owner set
	// secrets, the members' role Secret, which CloudNativePG reads itself.
	if scoped {
		sources = append(sources, "layer-pg-member")
		slices.Sort(sources)
		sources = slices.Compact(sources)
	}
	if !reflect.DeepEqual(sources, granted) {
		t.Errorf("the store reads %v, the set secrets read %v", granted, sources)
	}

	// machines-api's grant.
	role := objs["roleMachinesAPISetSecrets"]
	grantedNames := setSecretName
	if scoped {
		grantedNames += " " + ownerSecretName
	}
	if got := fmt.Sprint(role["rules"]); got != "[map[apiGroups:[] resourceNames:["+grantedNames+"] resources:[secrets] verbs:[get]]]" {
		t.Errorf("machines-api's Role %s", got)
	}
	if got := fmt.Sprint(objs["roleBindingMachinesAPISetSecrets"]["subjects"]); got != "[map[kind:ServiceAccount name:machines-api namespace:machines-api]]" {
		t.Errorf("machines-api's RoleBinding subjects %s", got)
	}

	// A preview's WEB_DOMAIN, and the live app's, merged into its own
	// Secret.
	for name, rgd := range map[string]map[string]any{"pr-12": preview, "onyx-6fb7-live": live} {
		pobjs, _ := rootObjects(t, rgd, name)
		ptarget := pobjs["externalSecretOnyxWebDomain"]["spec"].(map[string]any)["target"].(map[string]any)
		if ptarget["name"] != appSecretName || ptarget["creationPolicy"] != "Merge" {
			t.Errorf("%s: WEB_DOMAIN target %v, want a merge into %s", name, ptarget, appSecretName)
		}
		if got := fmt.Sprint(ptarget["template"].(map[string]any)["data"]); got != "map[WEB_DOMAIN:https://"+name+".app.marina.bank.internal]" {
			t.Errorf("%s: WEB_DOMAIN template %s", name, got)
		}
	}
}

// TestPersistenceLayerGuardCEL evaluates marina's kro-app-guard against the
// writes KRO makes for each of the four kinds: each child admitted,
// created and deleted, in the namespace its own Claim made; the layer's
// children refused in a preview's namespace, the store's Role with another
// Secret refused, and machines-api's grant bound to another account
// refused.
func TestPersistenceLayerGuardCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	const group = "machines.holos.run"
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml")))
	claimNS := func(name, kind string) map[string]any {
		return asChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name, "labels": map[string]any{rootKindLabel: kind}}}, "Claim", group, name)
	}
	layerObjs := map[string]map[string]any{}
	for def, record := range map[string]string{layerDef: layerRecordKind, layerAppDef: layerAppRecord, previewDef: previewRecord, liveDef: liveRecord} {
		rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+def+".yaml"))
		objs, ids := rootObjects(t, rgd, fixtureName)
		if def == layerDef {
			layerObjs = objs
		}
		guard.namespaceObject = claimNS(fixtureName, record)
		for _, id := range ids {
			o := asChild(objs[id], record, group, fixtureName)
			for _, op := range []string{"CREATE", "DELETE"} {
				obj, old := o, map[string]any(nil)
				if op == "DELETE" {
					obj, old = nil, o
				}
				matched, failed := guard.admit(t, kroRequest(op, o), obj, old)
				if !matched || len(failed) > 0 {
					t.Errorf("%s %s %s: matched %v, refused %v; want admitted", def, op, id, matched, failed)
				}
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
	guard.namespaceObject = claimNS(fixtureName, previewRecord)
	refused("the layer's Valkey in a preview's namespace", asChild(layerObjs["statefulSetValkey"], layerRecordKind, group, fixtureName), "only where that Claim is of a root of the same kind")
	guard.namespaceObject = claimNS(fixtureName, layerRecordKind)
	refused("the layer's Valkey written by a preview", asChild(layerObjs["statefulSetValkey"], previewRecord, group, fixtureName), "renders no such child")
	role := asChild(layerObjs["roleMachinesAPISetSecrets"], layerRecordKind, group, fixtureName)
	rule := role["rules"].([]any)[0].(map[string]any)
	rule["resourceNames"] = append(rule["resourceNames"].([]any), "db-app")
	refused("machines-api's Role with the database's Secret", role, "its rules are not the ones")
	binding := asChild(layerObjs["roleBindingMachinesAPISetSecrets"], layerRecordKind, group, fixtureName)
	binding["subjects"].([]any)[0].(map[string]any)["namespace"] = fixtureName
	refused("machines-api's RoleBinding to another account", binding, "its roleRef and subjects are not")
}

// TestValkeyCertificatePolicies checks the two approvals of a layer's Valkey
// certificates: each only from its namespaced Issuer, only in a namespace
// of a persistence layer, the CA by its common name, and the server
// certificate for the valkey Service's full name in its own namespace alone;
// and cert-manager may use both.
func TestValkeyCertificatePolicies(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("private-ca"))
	read := func(n string) map[string]any {
		return readYAMLMap(t, filepath.Join(dir, "certificaterequestpolicy-"+n+".yaml"))["spec"].(map[string]any)
	}
	for name, c := range map[string]struct{ issuer, isCA string }{
		valkeyCAPolicy:  {"valkey-selfsigned", "true"},
		valkeyTLSPolicy: {"valkey-ca", "false"},
	} {
		spec := read(name)
		sel := spec["selector"].(map[string]any)
		ref := sel["issuerRef"].(map[string]any)
		if ref["kind"] != "Issuer" || ref["name"] != c.issuer || ref["group"] != "cert-manager.io" {
			t.Errorf("%s: issuerRef %v, want the namespaced Issuer %s", name, ref, c.issuer)
		}
		if got := fmt.Sprint(sel["namespace"]); got != "map[matchLabels:map["+rootKindLabel+":"+layerRecordKind+"]]" {
			t.Errorf("%s: namespace selector %s", name, got)
		}
		if got := fmt.Sprint(spec["allowed"].(map[string]any)["isCA"]); got != c.isCA {
			t.Errorf("%s: isCA %s, want %s", name, got, c.isCA)
		}
	}
	dns := read(valkeyTLSPolicy)["allowed"].(map[string]any)["dnsNames"].(map[string]any)
	if got := fmt.Sprint(dns["validations"]); !strings.Contains(got, "self == 'valkey.' + cr.namespace + '.svc.cluster.local'") {
		t.Errorf("server dnsNames validations %s", got)
	}
	role := readYAMLMap(t, filepath.Join(dir, "clusterrole-approver-policy:platform.yaml"))
	names := fmt.Sprint(role["rules"])
	for _, n := range []string{valkeyCAPolicy, valkeyTLSPolicy} {
		if !strings.Contains(names, n) {
			t.Errorf("cert-manager may not use %s: %s", n, names)
		}
	}
}

// TestSetsPolicyServingMembers evaluates marina's machines-api-sets, with
// setApps, against a serving member's Service and a member's policy that
// names its root's serving members: admitted for a member named under its
// root; refused for one that is not, for a Service whose set-app is not its
// name, and for a host of another root's.
func TestSetsPolicyServingMembers(t *testing.T) {
	policy := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("machines-api"), "validatingadmissionpolicy-"+setsPolicy+".yaml"))
	p := newPolicyEval(t, policy)
	const (
		server = "system:serviceaccount:machines-api:machines-api"
		egress = "cluster.local/ns/ate-system/sa/atenet-egress"
		root   = "onyx-layer"
		suffix = ".machines-api.svc.cluster.local"
	)
	owner := func(name string) []any {
		return []any{map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "LayerApp", "name": name, "uid": "u-1"}}
	}
	var apOf func(setRoot string, hosts ...string) map[string]any
	svc := func(name, setApp, setRoot string) map[string]any {
		labels := map[string]any{"istio.io/use-waypoint": "machines-api-waypoint", "machines.holos.run/set-root": setRoot}
		if setApp != "" {
			labels["machines.holos.run/set-app"] = setApp
		}
		return map[string]any{"apiVersion": "v1", "kind": "Service",
			"metadata": map[string]any{"name": "set-" + name, "namespace": "machines-api", "labels": labels, "ownerReferences": owner(name)},
			"spec": map[string]any{"type": "ClusterIP", "selector": map[string]any{"app.kubernetes.io/name": "machines-api"},
				"ports": []any{map[string]any{"name": "http", "port": 8082, "targetPort": "apps", "protocol": "TCP"}}}}
	}
	ap := func(hosts ...string) map[string]any { return apOf(root, hosts...) }
	apOf = func(setRoot string, hosts ...string) map[string]any {
		var hs []any
		for _, h := range hosts {
			hs = append(hs, h)
		}
		return map[string]any{"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy",
			"metadata": map[string]any{"name": "member-pr-12", "namespace": "machines-api",
				"labels":          map[string]any{"machines.holos.run/set-member": "pr-12", "machines.holos.run/set-root": setRoot},
				"ownerReferences": owner("pr-12")},
			"spec": map[string]any{
				"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "machines-api-waypoint"}},
				"action":     "ALLOW",
				"rules": []any{map[string]any{
					"from": []any{map[string]any{"source": map[string]any{"principals": []any{egress}}}},
					"to":   []any{map[string]any{"operation": map[string]any{"hosts": hs}}},
					"when": []any{map[string]any{"key": "request.headers[x-holos-actor]", "values": []any{"*"}}},
				}},
			}}
	}
	admit := func(resource string, o map[string]any) []string {
		md := o["metadata"].(map[string]any)
		req := map[string]any{"operation": "CREATE", "namespace": md["namespace"], "name": md["name"],
			"resource": map[string]any{"resource": resource}, "userInfo": map[string]any{"username": server}}
		matched, failed := p.admit(t, req, o, nil)
		if !matched {
			t.Errorf("%s %v: the policy does not match", resource, md["name"])
		}
		return failed
	}
	if f := admit("services", svc(root+"-rustfs", root+"-rustfs", root)); len(f) > 0 {
		t.Errorf("a serving member's Service refused: %v", f)
	}
	if f := admit("services", svc(root, "", root)); len(f) > 0 {
		t.Errorf("the root's Service refused: %v", f)
	}
	for name, o := range map[string]map[string]any{
		"a member not named under its root": svc("other-rustfs", "other-rustfs", root),
		"a set-app that is not its name":    svc(root+"-rustfs", root+"-opensearch", root),
		"a set-app of the root itself":      svc(root, root, root),
		"a bare dash suffix":                svc(root+"-", root+"-", root),
	} {
		if f := admit("services", o); len(f) == 0 {
			t.Errorf("Service with %s admitted", name)
		}
	}
	h := func(app string) string { return "set-" + app + suffix }
	if f := admit("authorizationpolicies", ap(h(root), h(root)+":8082", h(root+"-rustfs"), h(root+"-rustfs")+":8082", h(root+"-opensearch"))); len(f) > 0 {
		t.Errorf("a member's policy naming its root's serving members refused: %v", f)
	}
	for name, hosts := range map[string][]string{
		"another root's host":   {h("other-layer-rustfs")},
		"an app plane name":     {"onyx-layer-rustfs.app.marina.bank.internal"},
		"another port":          {h(root+"-rustfs") + ":8080"},
		"another namespace":     {"set-" + root + "-rustfs.default.svc.cluster.local"},
		"a name with a newline": {"set-" + root + "-rustfs\n" + suffix},
	} {
		if f := admit("authorizationpolicies", ap(hosts...)); len(f) == 0 {
			t.Errorf("a member's policy with %s admitted", name)
		}
	}
	// The root is compared as a prefix, never as a pattern: a root label
	// with a character a regular expression reads, such as a dot, admits no
	// host it would match as one.
	if f := admit("authorizationpolicies", apOf("onyx.layer", h("onyx-layer-rustfs"))); len(f) == 0 {
		t.Error("a policy whose root label holds a dot admitted a host the dot would match as a pattern")
	}
}
