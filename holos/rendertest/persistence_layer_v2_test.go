package rendertest

import (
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

// The layer's second version, onyx-root-v2 (PersistenceLayer.managed,
// components/persistence-layer.cue): a root kind of its own, whose record
// kind and definition are new, so that onyx-root's live layers keep their
// own database and Valkey.
const (
	layerV2Kind   = "onyx-root-v2"
	layerV2Record = "PersistenceLayerV2"
	layerV2Def    = "persistence-layer-v2"
	layerV2Plural = "persistencelayerv2s"
	layerV2Copy   = "layer-managed-services"
	layerV2MCopy  = "layer-managed-member"
	layerV2Member = "member"
)

// layerV2SetSecrets are the keys of the members' set secrets: the first
// version's keys of the layer's apps and Onyx's own, with each service's URL
// and CA in place of its split settings.
var layerV2SetSecrets = []string{
	"DATABASE_CA_PEM", "DATABASE_URL",
	"OPENSEARCH_ADMIN_PASSWORD", "OPENSEARCH_ADMIN_USERNAME", "OPENSEARCH_HOST",
	"REDIS_CA_PEM", "REDIS_URL",
	"S3_AWS_ACCESS_KEY_ID", "S3_AWS_SECRET_ACCESS_KEY", "S3_ENDPOINT_URL",
	"USER_AUTH_SECRET",
}

// layerV2OwnerOnly are the owner set secrets' keys beside them: the
// members' URL, as which the background runs its workers, and the RustFS and
// OpenSearch members' users and passwords, and no HOLOS_MEMBER_POSTGRES_*,
// since the service makes the members' Postgres user.
var layerV2OwnerOnly = []string{
	"HOLOS_MEMBER_DATABASE_URL",
	"HOLOS_MEMBER_OPENSEARCH_PASSWORD", "HOLOS_MEMBER_OPENSEARCH_USERNAME",
	"HOLOS_MEMBER_S3_ACCESS_KEY_ID", "HOLOS_MEMBER_S3_SECRET_ACCESS_KEY",
}

// TestPersistenceLayerV2Rendered checks that the second version renders on
// marina alone, the cluster with the managed data services, beside the first.
func TestPersistenceLayerV2Rendered(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		want := cluster == "marina"
		for _, f := range []string{
			filepath.Join("machines-api", "appkind-"+layerV2Kind+".yaml"),
			filepath.Join("app-definition", "resourcegraphdefinition-"+layerV2Def+".yaml"),
			filepath.Join("machines-api", "appkind-"+layerKind+".yaml"),
			filepath.Join("app-definition", "resourcegraphdefinition-"+layerDef+".yaml"),
		} {
			_, err := os.Stat(filepath.Join(dir, "components", f))
			if got := err == nil; got != want {
				t.Errorf("%s: %s rendered: %v, want %v", cluster, f, got, want)
			}
		}
	}
}

// TestPersistenceLayerV2Kind checks marina's onyx-root-v2 AppKind: its own
// record kind and definition, the creator client alone, a set's root, the
// schema and the names of the two services as required parameters, and a
// quota that admits one of its Machines, since it runs no pod.
func TestPersistenceLayerV2Kind(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("machines-api"))
	spec := readYAMLMap(t, filepath.Join(dir, "appkind-"+layerV2Kind+".yaml"))["spec"].(map[string]any)
	old := readYAMLMap(t, filepath.Join(dir, "appkind-"+layerKind+".yaml"))["spec"].(map[string]any)

	if r := spec["record"].(map[string]any); r["kind"] != layerV2Record || r["plural"] != layerV2Plural {
		t.Errorf("record %v, want %s, %s", r, layerV2Record, layerV2Plural)
	}
	if spec["definition"] != layerV2Def {
		t.Errorf("definition %v, want %s", spec["definition"], layerV2Def)
	}
	if fmt.Sprint(spec["creators"]) != "[previews-worker]" {
		t.Errorf("creators %v, want previews-worker alone", spec["creators"])
	}
	for _, k := range []string{"sets", "records", "machines"} {
		if !reflect.DeepEqual(spec[k], old[k]) {
			t.Errorf("%s %v, want onyx-root's %v", k, spec[k], old[k])
		}
	}
	if got := fmt.Sprint(spec["quota"]); got != "map[limitsMemory:256Mi requestsCPU:1 requestsMemory:256Mi]" {
		t.Errorf("quota %s, want the least that admits one Machine", got)
	}
	var got []string
	for _, p := range spec["parameters"].([]any) {
		p := p.(map[string]any)
		if p["required"] != true || p["type"] != "string" {
			t.Errorf("parameter %v: want a required string", p)
		}
		got = append(got, fmt.Sprint(p["name"], "=", p["field"]))
	}
	if want := []string{"schema=spec.schema", "postgres=spec.postgres", "valkey=spec.valkey"}; !slices.Equal(got, want) {
		t.Errorf("parameters %v, want %v", got, want)
	}
}

// TestPersistenceLayerV2Definition checks marina's persistence-layer-v2:
//
//   - its schema holds the parameters to their patterns;
//   - it makes no CloudNativePG Cluster, no StatefulSet, no Service, no
//     Issuer and no Certificate, while the first version still does;
//   - it reads the services' records by the parameters, and their Secrets
//     in the namespaces the records made, only for a service the layer's
//     creator made, and the members' user only while it has the role writer;
//   - it copies the services' URLs and CAs into one Secret of its own;
//   - the set secrets hold exactly the keys the fork reads, the members'
//     with the member's URL and scoped credentials, the owner's with
//     fly-user's URL and no Postgres member;
//   - the store reads exactly the Secrets the set secrets read, and
//     machines-api may get the two set secrets alone.
func TestPersistenceLayerV2Definition(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+layerV2Def+".yaml"))
	old := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+layerDef+".yaml"))

	// The schema's parameters and their patterns.
	spec := rgd["spec"].(map[string]any)["schema"].(map[string]any)["spec"].(map[string]any)
	pattern := regexp.MustCompile(`pattern="([^"]*)"`)
	for field, c := range map[string]struct{ ok, bad []string }{
		"schema":   {[]string{"6fb778103ec0"}, []string{"6FB778103EC0", "6fb7"}},
		"postgres": {[]string{"x17mlwkv49uunm0m", "onyx-6fb7"}, []string{"X17", "a_b", "-a", "a.b", strings.Repeat("a", 55)}},
		"valkey":   {[]string{"onyx-6fb7-valkey"}, []string{"onyx_6fb7", "onyx-"}},
	} {
		s := fmt.Sprint(spec[field])
		if !strings.HasPrefix(s, "string | required=true immutable=true") {
			t.Errorf("schema %s %q: want a required immutable string", field, s)
		}
		m := pattern.FindStringSubmatch(s)
		if m == nil {
			t.Errorf("schema %s %q: no pattern", field, s)
			continue
		}
		re := regexp.MustCompile(m[1])
		for _, v := range c.ok {
			if !re.MatchString(v) {
				t.Errorf("schema %s pattern %s refuses %q", field, m[1], v)
			}
		}
		for _, v := range c.bad {
			if re.MatchString(v) {
				t.Errorf("schema %s pattern %s admits %q", field, m[1], v)
			}
		}
	}

	// No data service of its own, while the first version keeps its own.
	byID, ids := onyxResources(t, rgd)
	if len(ids) < 2 || ids[0] != "claim" || ids[1] != "machinesAPI" {
		t.Errorf("resources start %v, want claim and machinesAPI", ids)
	}
	for _, id := range ids {
		tpl, ok := byID[id]["template"].(map[string]any)
		if !ok {
			continue
		}
		switch k := fmt.Sprint(tpl["kind"]); k {
		case "Cluster", "StatefulSet", "Service", "Issuer", "Certificate", "Database":
			t.Errorf("%s: a %s, want no data service, CA or certificate of the layer's own", id, k)
		}
	}
	oldByID, _ := onyxResources(t, old)
	for _, id := range []string{"database", "statefulSetValkey", "serviceValkey", "certificateValkeyCA", "certificateValkeyTLS"} {
		if oldByID[id] == nil {
			t.Errorf("%s: the first version no longer has %s, which KRO would prune from the live layers", layerDef, id)
		}
	}
	for id, r := range oldByID {
		if r["externalRef"] != nil {
			t.Errorf("%s: %s is an external reference", layerDef, id)
		}
	}

	// The references.
	type ref struct{ kind, name, namespace string }
	want := map[string]ref{
		"postgresService":   {"ManagedPostgres", "${schema.spec.postgres}", ""},
		"postgresOwner":     {"Secret", "postgres-credentials", "${postgresService.metadata.name}"},
		"postgresMember":    {"Secret", "postgres-user-" + layerV2Member, "${postgresService.metadata.name}"},
		"postgresCA":        {"Secret", "postgres-server-ca", "${postgresService.metadata.name}"},
		"valkeyService":     {"ManagedValkey", "${schema.spec.valkey}", ""},
		"valkeyCredentials": {"Secret", "valkey-credentials", "${valkeyService.metadata.name}"},
		"valkeyCA":          {"Secret", "valkey-server-ca", "${valkeyService.metadata.name}"},
	}
	got := map[string]ref{}
	for id, r := range byID {
		x, ok := r["externalRef"].(map[string]any)
		if !ok {
			continue
		}
		md := x["metadata"].(map[string]any)
		ns, _ := md["namespace"].(string)
		got[id] = ref{fmt.Sprint(x["kind"]), fmt.Sprint(md["name"]), ns}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("references %v, want %v", got, want)
	}

	// A Secret is read only for a service the layer's creator made, and
	// the members' user only with the role writer.
	creator := map[string]any{"issuer": "https://keycloak.shipyard.bank.internal/realms/default", "subject": "client-previews-worker"}
	include := func(id string, svc map[string]any) bool {
		t.Helper()
		var all = true
		for _, e := range byID[id]["includeWhen"].([]any) {
			out := evalKRO(t, strings.TrimSuffix(strings.TrimPrefix(fmt.Sprint(e), "${"), "}"), map[string]any{
				"schema":          map[string]any{"spec": map[string]any{"creator": creator}},
				"postgresService": svc,
				"valkeyService":   svc,
			})
			all = all && out == true
		}
		return all
	}
	service := func(subject string, users ...map[string]any) map[string]any {
		us := []any{}
		for _, u := range users {
			us = append(us, u)
		}
		return map[string]any{"spec": map[string]any{
			"creator":  map[string]any{"issuer": creator["issuer"], "subject": subject},
			"postgres": map[string]any{"users": us},
		}}
	}
	writer := map[string]any{"name": layerV2Member, "role": "writer"}
	reader := map[string]any{"name": layerV2Member, "role": "reader"}
	for id := range want {
		if strings.HasSuffix(id, "Service") {
			if byID[id]["includeWhen"] != nil {
				t.Errorf("%s: includeWhen, want the record read always", id)
			}
			continue
		}
		if !include(id, service("client-previews-worker", writer)) {
			t.Errorf("%s: not read for a service the layer's creator made", id)
		}
		if include(id, service("someone-else", writer)) {
			t.Errorf("%s: read for a service another creator made", id)
		}
	}
	if include("postgresMember", service("client-previews-worker", reader)) || include("postgresMember", service("client-previews-worker")) {
		t.Error("postgresMember: read for a user without the role writer")
	}

	// The services' records are ready on KRO's Ready condition.
	for _, id := range []string{"postgresService", "valkeyService"} {
		if got := fmt.Sprint(byID[id]["readyWhen"]); !strings.Contains(got, "c.type == 'Ready' && c.status == 'True'") {
			t.Errorf("%s: readyWhen %s, want the record's Ready condition", id, got)
		}
	}

	// The copies, from the references alone: the owner's, which every set
	// secret reads, and the members', which the members' alone read.
	objs, _ := rootObjects(t, rgd, layerFixtureName)
	for id, c := range map[string]struct{ name, data string }{
		"secretManagedServices": {layerV2Copy, "map[postgresCA:${dyn(base64.encode(postgresCA.data['ca.crt']))} postgresOwnerURL:${dyn(base64.encode(postgresOwner.data['uri']))} redisCA:${dyn(base64.encode(valkeyCA.data['ca.crt']))} redisURL:${dyn(base64.encode(valkeyCredentials.data['uri']))}]"},
		"secretManagedMember":   {layerV2MCopy, "map[postgresMemberURL:${dyn(base64.encode(postgresMember.data['uri']))}]"},
	} {
		o := objs[id]
		if meta(o)["name"] != c.name || o["kind"] != "Secret" {
			t.Errorf("%s: %v, want the Secret %s", id, meta(o), c.name)
		}
		if got := fmt.Sprint(o["data"]); got != c.data {
			t.Errorf("%s data %s, want %s", id, got, c.data)
		}
		// Each key evaluates to a string, the base64 of the reference's
		// bytes, which KRO's template takes; bytes it refuses.
		for k, e := range o["data"].(map[string]any) {
			expr := strings.TrimSuffix(strings.TrimPrefix(fmt.Sprint(e), "${"), "}")
			id := strings.SplitN(strings.TrimPrefix(expr, "dyn(base64.encode("), ".", 2)[0]
			out := evalKRO(t, expr, map[string]any{id: map[string]any{"data": map[string]any{"uri": []byte("rediss://u:p@h:1"), "ca.crt": []byte("PEM")}}})
			if s, ok := out.(string); !ok || (s != "cmVkaXNzOi8vdTpwQGg6MQ==" && s != "UEVN") {
				t.Errorf("%s %s = %#v, want the base64 of the reference's bytes", id, k, out)
			}
		}
	}

	// The set secrets.
	setData := func(id, name string) (map[string]any, []string) {
		t.Helper()
		es := objs[id]["spec"].(map[string]any)
		target := es["target"].(map[string]any)
		if target["name"] != name || target["creationPolicy"] != "Owner" {
			t.Errorf("%s target %v, want %s, owned", id, target, name)
		}
		var refs []string
		for _, d := range es["data"].([]any) {
			rr := d.(map[string]any)["remoteRef"].(map[string]any)
			refs = append(refs, fmt.Sprint(rr["key"], "/", rr["property"]))
		}
		a := meta(objs[id])["annotations"].(map[string]any)
		if a["machines.holos.run/after-secretManagedServices"] != layerV2Copy {
			t.Errorf("%s: does not wait for the owner's copy: %v", id, a)
		}
		// The owner set secrets never wait for the members' copy.
		if _, waits := a["machines.holos.run/after-secretManagedMember"]; waits != (name == setSecretName) {
			t.Errorf("%s: waits for the members' copy: %v, want %v", id, waits, name == setSecretName)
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
	if !reflect.DeepEqual(keysOf(data), layerV2SetSecrets) {
		t.Errorf("set secrets keys %v, want %v", keysOf(data), layerV2SetSecrets)
	}
	odata, orefs := setData("externalSecretLayerSetOwnerSecrets", ownerSecretName)
	wantOwner := append(slices.Clone(layerV2SetSecrets), layerV2OwnerOnly...)
	sort.Strings(wantOwner)
	if !reflect.DeepEqual(keysOf(odata), wantOwner) {
		t.Errorf("owner set secrets keys %v, want %v", keysOf(odata), wantOwner)
	}
	for k, w := range map[string]string{
		"DATABASE_URL":              "{{ .postgresMemberURL }}",
		"DATABASE_CA_PEM":           "{{ .postgresCA }}",
		"REDIS_URL":                 "{{ .redisURL }}",
		"REDIS_CA_PEM":              "{{ .redisCA }}",
		"S3_AWS_ACCESS_KEY_ID":      memberS3,
		"OPENSEARCH_ADMIN_USERNAME": memberOpenSearch,
		"S3_ENDPOINT_URL":           "http://set-" + layerFixtureName + "-rustfs.machines-api.svc.cluster.local:8082",
	} {
		if data[k] != w {
			t.Errorf("set secret %s = %v, want %s", k, data[k], w)
		}
	}
	for k, w := range map[string]string{
		"DATABASE_URL":                     "{{ .postgresOwnerURL }}",
		"HOLOS_MEMBER_DATABASE_URL":        "{{ .postgresMemberURL }}",
		"OPENSEARCH_ADMIN_USERNAME":        "admin",
		"HOLOS_MEMBER_S3_ACCESS_KEY_ID":    memberS3,
		"HOLOS_MEMBER_OPENSEARCH_USERNAME": memberOpenSearch,
	} {
		if odata[k] != w {
			t.Errorf("owner set secret %s = %v, want %s", k, odata[k], w)
		}
	}
	// The owner set secrets read the members' copy for the members' URL
	// alone, and the members' set secrets do not hold it twice.
	for _, r := range orefs {
		if strings.HasPrefix(r, layerV2MCopy+"/") && r != layerV2MCopy+"/postgresMemberURL" {
			t.Errorf("the owner set secrets read the members' copy: %s", r)
		}
	}
	if _, ok := data["HOLOS_MEMBER_DATABASE_URL"]; ok {
		t.Error("the members' set secrets hold HOLOS_MEMBER_DATABASE_URL")
	}
	// The members read none of the owner's credentials.
	for _, r := range refs {
		switch r {
		case layerV2Copy + "/postgresOwnerURL", "layer-s3-access-key/password", "layer-s3-secret-key/password", "layer-opensearch-admin/password":
			t.Errorf("the members' set secrets read the owner's %s", r)
		}
	}

	// The store reads what the set secrets read, and no more.
	var sources []string
	for _, r := range append(slices.Clone(refs), orefs...) {
		sources = append(sources, strings.SplitN(r, "/", 2)[0])
	}
	slices.Sort(sources)
	sources = slices.Compact(sources)
	var granted []string
	for _, n := range objs["roleLayerSecretsReader"]["rules"].([]any)[0].(map[string]any)["resourceNames"].([]any) {
		granted = append(granted, fmt.Sprint(n))
	}
	slices.Sort(granted)
	if !reflect.DeepEqual(sources, granted) {
		t.Errorf("the store reads %v, the set secrets read %v", granted, sources)
	}

	// machines-api's grant, as the first version's.
	if got := fmt.Sprint(objs["roleMachinesAPISetSecrets"]["rules"]); got != "[map[apiGroups:[] resourceNames:["+setSecretName+" "+ownerSecretName+"] resources:[secrets] verbs:[get]]]" {
		t.Errorf("machines-api's Role %s", got)
	}
}

// TestPersistenceLayerV2GuardCEL evaluates marina's kro-app-guard against
// the writes KRO makes for an onyx-root-v2 layer: each child admitted in the
// namespace its own Claim made, and refused in a namespace of the first
// version's.
func TestPersistenceLayerV2GuardCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	const group = "machines.holos.run"
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml")))
	claimNS := func(kind string) map[string]any {
		return asChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": fixtureName, "labels": map[string]any{rootKindLabel: kind}}}, "Claim", group, fixtureName)
	}
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+layerV2Def+".yaml"))
	objs, ids := rootObjects(t, rgd, fixtureName)
	guard.namespaceObject = claimNS(layerV2Record)
	for _, id := range ids {
		o := asChild(objs[id], layerV2Record, group, fixtureName)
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
	guard.namespaceObject = claimNS(layerRecordKind)
	o := asChild(objs["secretManagedServices"], layerV2Record, group, fixtureName)
	matched, failed := guard.admit(t, kroRequest("CREATE", o), o, nil)
	if !matched || !strings.Contains(strings.Join(failed, "; "), "only where that Claim is of a root of the same kind") {
		t.Errorf("the copy in a first version's namespace: matched %v, refused %v", matched, failed)
	}
}

// TestSetSecretWriters evaluates marina's machines-api-set-secret-writers:
// the External Secrets controller writes a root's set secrets in any
// namespace; KRO, machines-api, Argo CD and a root's editor may not; the
// garbage collector may change only finalizers and owner references, and
// delete one, as the namespace controller and the site's owners may; and
// any other Secret is not matched.
func TestSetSecretWriters(t *testing.T) {
	policy := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("app-definition"), "validatingadmissionpolicy-machines-api-set-secret-writers.yaml"))
	p := newPolicyEval(t, policy)
	const (
		eso = "system:serviceaccount:external-secrets:external-secrets"
		gc  = "system:serviceaccount:kube-system:generic-garbage-collector"
		nsc = "system:serviceaccount:kube-system:namespace-controller"
	)
	secret := func(name string, data map[string]any, finalizers ...any) map[string]any {
		md := map[string]any{"name": name, "namespace": layerFixtureName}
		if len(finalizers) > 0 {
			md["finalizers"] = finalizers
		}
		return map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": md, "type": "Opaque", "data": data}
	}
	write := func(op, user string, groups []any, obj, old map[string]any) (bool, []string) {
		t.Helper()
		o := obj
		if o == nil {
			o = old
		}
		md := o["metadata"].(map[string]any)
		req := map[string]any{"operation": op, "namespace": md["namespace"], "name": md["name"],
			"resource": map[string]any{"group": "", "resource": "secrets"},
			"userInfo": map[string]any{"username": user, "groups": groups}}
		return p.admit(t, req, obj, old)
	}
	a := map[string]any{"DATABASE_URL": "YQ=="}
	b := map[string]any{"DATABASE_URL": "Yg=="}
	for _, name := range []string{setSecretName, ownerSecretName} {
		for _, c := range []struct {
			what, op, user string
			groups         []any
			obj, old       map[string]any
			admit          bool
		}{
			{"the controller creates", "CREATE", eso, nil, secret(name, a), nil, true},
			{"the controller changes", "UPDATE", eso, nil, secret(name, b), secret(name, a), true},
			{"the controller deletes", "DELETE", eso, nil, nil, secret(name, a), true},
			{"the garbage collector changes finalizers", "UPDATE", gc, nil, secret(name, a, "foregroundDeletion"), secret(name, a), true},
			{"the garbage collector changes data", "UPDATE", gc, nil, secret(name, b), secret(name, a), false},
			{"the garbage collector deletes", "DELETE", gc, nil, nil, secret(name, a), true},
			{"the namespace controller deletes", "DELETE", nsc, nil, nil, secret(name, a), true},
			{"a site owner deletes", "DELETE", "oidc:jeff", []any{"/platform/owners"}, nil, secret(name, a), true},
			{"KRO creates", "CREATE", "system:serviceaccount:kro:kro", nil, secret(name, a), nil, false},
			{"machines-api changes", "UPDATE", "system:serviceaccount:machines-api:machines-api", nil, secret(name, b), secret(name, a), false},
			{"Argo CD creates", "CREATE", "system:serviceaccount:argocd:argocd-application-controller", nil, secret(name, a), nil, false},
			{"a root's editor creates", "CREATE", "oidc:someone", []any{"/projects/" + layerFixtureName + "/roles/editor"}, secret(name, a), nil, false},
			{"a root's editor deletes", "DELETE", "oidc:someone", []any{"/projects/" + layerFixtureName + "/roles/editor"}, nil, secret(name, a), false},
		} {
			matched, failed := write(c.op, c.user, c.groups, c.obj, c.old)
			if !matched {
				t.Errorf("%s %s: the policy does not match", c.what, name)
				continue
			}
			if got := len(failed) == 0; got != c.admit {
				t.Errorf("%s %s: admitted %v, want %v (%v)", c.what, name, got, c.admit, failed)
			}
		}
	}
	if matched, _ := write("CREATE", "oidc:someone", nil, secret("machines-api-secrets", a), nil); matched {
		t.Error("the policy matches another Secret")
	}
}
