package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
)

// The managed data services (DataServices, components/data-services.cue):
// the DataServiceKinds in the machines-api component, their definitions in
// the app-definition component, and the approval of each service's
// certificates in the private-ca component.
var dataServiceKinds = map[string]struct {
	product, record, plural, definition, service string
	policies                                     []string
}{
	"postgres": {"postgres", "ManagedPostgres", "managedpostgreses", "managed-postgres", "postgres-rw", []string{"managed-postgres-ca", "managed-postgres-server"}},
	"valkey":   {"valkey", "ManagedValkey", "managedvalkeys", "managed-valkey", "valkey", []string{"managed-valkey-ca", "managed-valkey-server"}},
}

const (
	managedServiceLabel = "machines.holos.run/managed-service"
	dataServiceFixture  = "abcdef0123456789"
)

// TestDataServicesRendered checks where the kinds render: on marina, which
// pins machines-api 0.45.0, the two DataServiceKinds, their CRD, the
// server's grant of their records, their definitions and the four
// certificate policies; on every other cluster none of them.
func TestDataServicesRendered(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		components := filepath.Join(dir, "components")
		want := demoClusters[cluster]
		files := []string{
			filepath.Join("machines-api", "clusterrole-machines-api-data-services.yaml"),
			filepath.Join("app-definition", "validatingadmissionpolicy-data-service-record.yaml"),
		}
		for name, k := range dataServiceKinds {
			files = append(files,
				filepath.Join("machines-api", "dataservicekind-"+name+".yaml"),
				filepath.Join("app-definition", "resourcegraphdefinition-"+k.definition+".yaml"))
			for _, p := range k.policies {
				files = append(files, filepath.Join("private-ca", "certificaterequestpolicy-"+p+".yaml"))
			}
		}
		for _, f := range files {
			_, err := os.Stat(filepath.Join(components, f))
			if got := err == nil; got != want {
				t.Errorf("%s: %s rendered: %v, want %v", cluster, f, got, want)
			}
		}
	}
}

// TestDataServiceKinds checks marina's DataServiceKinds against the CRD's
// rules: in machines-api's namespace, each names its definition and record
// kind; a postgres kind's plans are keys of flyctl's MPGPlans and include
// basic; a valkey kind's default plan is the id fly redis create sends, and
// every plan's display name says Valkey on Holos; the creator client creates
// them; and the server may create, read and delete their records, and read
// the kinds.
func TestDataServiceKinds(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("machines-api"))
	for name, k := range dataServiceKinds {
		o := readYAMLMap(t, filepath.Join(dir, "dataservicekind-"+name+".yaml"))
		if ns := meta(o)["namespace"]; ns != "machines-api" {
			t.Errorf("%s: namespace %v, want machines-api", name, ns)
		}
		spec := o["spec"].(map[string]any)
		if spec["definition"] != k.definition || spec["product"] != k.product {
			t.Errorf("%s: definition %v and product %v", name, spec["definition"], spec["product"])
		}
		rec := spec["record"].(map[string]any)
		if rec["kind"] != k.record || rec["plural"] != k.plural || rec["apiVersion"] != "machines.holos.run/v1alpha1" {
			t.Errorf("%s: record %v", name, rec)
		}
		if got := fmt.Sprint(spec["creators"]); got != "[previews-worker]" {
			t.Errorf("%s: creators %s, want [previews-worker]", name, got)
		}
		var ids []string
		defaults := 0
		for _, p := range spec["plans"].([]any) {
			m := p.(map[string]any)
			ids = append(ids, fmt.Sprint(m["id"]))
			if m["default"] == true {
				defaults++
			}
			if k.product == "valkey" && !strings.Contains(fmt.Sprint(m["displayName"]), "Valkey on Holos") {
				t.Errorf("%s: plan %v's display name %v does not say Valkey on Holos", name, m["id"], m["displayName"])
			}
			if k.product == "valkey" && m["id"] == "ekQ85Yjkw155ohQ5ALYq0M" && m["default"] != true {
				t.Errorf("%s: plan ekQ85Yjkw155ohQ5ALYq0M is not the default", name)
			}
		}
		if defaults > 1 {
			t.Errorf("%s: %d default plans", name, defaults)
		}
		if k.product == "postgres" {
			if !slices.Contains(ids, "basic") {
				t.Errorf("%s: plans %v, want basic among them", name, ids)
			}
			for _, id := range ids {
				if !slices.Contains([]string{"dev-256", "basic", "starter", "launch", "scale", "Performance"}, id) {
					t.Errorf("%s: plan %s is no key of flyctl's MPGPlans", name, id)
				}
			}
		}
		if k.product == "valkey" && !slices.Contains(ids, "ekQ85Yjkw155ohQ5ALYq0M") {
			t.Errorf("%s: plans %v, want ekQ85Yjkw155ohQ5ALYq0M among them", name, ids)
		}
	}
	objects := readRenderedObjects(t, dir)
	find := func(kind, name string) renderedObject {
		t.Helper()
		for _, o := range objects {
			if o.Kind == kind && o.Metadata.Name == name {
				return o
			}
		}
		t.Fatalf("no %s %s", kind, name)
		return renderedObject{}
	}
	role := rulesOf(find("ClusterRole", "machines-api-data-services"))
	for _, k := range dataServiceKinds {
		if got := fmt.Sprint(role["machines.holos.run/"+k.plural]); got != "[create get list watch patch delete]" {
			t.Errorf("machines-api-data-services on %s: %s", k.plural, got)
		}
	}
	kinds := rulesOf(find("Role", "machines-api-app-kinds"))
	for key, verbs := range dataServiceKindObjectRules {
		if got := fmt.Sprint(kinds[key]); got != fmt.Sprint(verbs) {
			t.Errorf("machines-api-app-kinds on %s: %s, want %v", key, got, verbs)
		}
	}
}

// TestDataServiceDefinitions checks marina's definitions: the Namespace of the
// record's name, labelled with its product and ambient, never as an app's;
// the data-port DENY with a rule; machines-api's Role with get and list on
// Services and get on the DENY by name, bound to its ServiceAccount; a CA
// whose name constraints permit the data Service's full name alone; the
// credentials written once; and the data service itself.
func TestDataServiceDefinitions(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	for name, k := range dataServiceKinds {
		rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+k.definition+".yaml"))
		schema := rgd["spec"].(map[string]any)["schema"].(map[string]any)
		if schema["kind"] != k.record || schema["plural"] != k.plural || schema["scope"] != "Cluster" {
			t.Errorf("%s: schema %v %v %v", name, schema["kind"], schema["plural"], schema["scope"])
		}
		spec := schema["spec"].(map[string]any)
		for _, f := range []string{"creator", "org", "name", "product", "plan", "resources", "root", k.product} {
			if _, ok := spec[f]; !ok {
				t.Errorf("%s: the schema has no spec.%s", name, f)
			}
		}
		if got := dig(rgd, "metadata", "annotations", "argocd.argoproj.io/sync-wave"); got != "1" {
			t.Errorf("%s: sync wave %v, want 1, after the App's", name, got)
		}
		// The copy of the CA is never <cluster>-ca, CloudNativePG's own
		// client CA with its key.
		for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
			tpl := r.(map[string]any)["template"].(map[string]any)
			if tpl["kind"] == "ExternalSecret" && dig(tpl, "spec", "target", "name") == name+"-ca" {
				t.Errorf("%s: an ExternalSecret writes %s-ca", name, name)
			}
		}
		// The data waits for the data-port DENY.
		resources := rgd["spec"].(map[string]any)["resources"].([]any)
		for _, r := range resources {
			id := fmt.Sprint(r.(map[string]any)["id"])
			if id != "postgresCluster" && id != "valkeyStatefulSet" && id != "valkeyService" {
				continue
			}
			if got := dig(r, "template", "metadata", "annotations", "machines.holos.run/after-authorizationPolicyDataServices"); got != "${authorizationPolicyDataServices.metadata.name}" {
				t.Errorf("%s: %s does not wait for the data-port DENY: %v", name, id, got)
			}
		}
		objs, _ := rootObjects(t, rgd, dataServiceFixture)
		host := k.service + "." + dataServiceFixture + ".svc.cluster.local"

		ns := objs["namespaceService"]
		labels, _ := meta(ns)["labels"].(map[string]any)
		if ns["kind"] != "Namespace" || meta(ns)["name"] != dataServiceFixture || labels[managedServiceLabel] != k.product || labels["istio.io/dataplane-mode"] != "ambient" {
			t.Errorf("%s: Namespace %v", name, ns)
		}
		if _, ok := labels["machines.holos.run/app"]; ok {
			t.Errorf("%s: the Namespace carries machines.holos.run/app", name)
		}
		for id, o := range objs {
			if id != "namespaceService" && meta(o)["namespace"] != dataServiceFixture {
				t.Errorf("%s: %s is in %v, not the record's namespace", name, id, meta(o)["namespace"])
			}
		}

		ap := objs["authorizationPolicyDataServices"]
		if meta(ap)["name"] != "data-services" || dig(ap, "spec", "action") != "DENY" || len(dig(ap, "spec", "rules").([]any)) == 0 {
			t.Errorf("%s: the data-port DENY %v", name, ap)
		}
		role := objs["roleMachinesAPI"]
		if got := rulesString(role["rules"].([]any)); got != "|services|get,list||;security.istio.io|authorizationpolicies|get|data-services|;|secrets|get|"+name+"-credentials,"+name+"-server-ca|" {
			t.Errorf("%s: machines-api's Role %s", name, got)
		}
		// For postgres, the Role names the Secret of each user of the spec
		// too, by an expression KRO keeps in step with it.
		byID, _ := onyxResources(t, rgd)
		names := dig(byID["roleMachinesAPI"], "template", "rules").([]any)[2].(map[string]any)["resourceNames"]
		switch k.product {
		case "postgres":
			expr, ok := names.(string)
			if !ok || !strings.HasPrefix(expr, "${") {
				t.Fatalf("postgres: machines-api's Role names %v, want an expression", names)
			}
			expr = strings.TrimSuffix(strings.TrimPrefix(expr, "${"), "}")
			if got := fmt.Sprint(ruleNames(t, expr, dataServiceFixture, "alice", "bob")); got != "[postgres-credentials postgres-server-ca postgres-user-alice postgres-user-bob]" {
				t.Errorf("postgres: machines-api's Role for users alice and bob names %s", got)
			}
			if got := rulePrefix(t, expr); got != "postgres-user-" {
				t.Errorf("postgres: machines-api's Role names a user's Secret as %s<user>, want postgres-user-<user>", got)
			}
		default:
			if _, ok := names.([]any); !ok {
				t.Errorf("%s: machines-api's Role names %v, want a list", name, names)
			}
		}
		binding := objs["roleBindingMachinesAPI"]
		if got := childEntry(binding, dataServiceFixture); !strings.Contains(got, `"roleRef":"Role/machines-api-data-service","subjects":"ServiceAccount/machines-api/machines-api"`) {
			t.Errorf("%s: machines-api's RoleBinding %s", name, got)
		}

		ca := objs["certificateSigningCA"]
		if got := fmt.Sprint(dig(ca, "spec", "nameConstraints")); got != "map[critical:true excluded:map[ipRanges:[0.0.0.0/0 ::/0]] permitted:map[dnsDomains:["+host+"]]]" {
			t.Errorf("%s: the CA's name constraints %s", name, got)
		}
		if got := fmt.Sprint(dig(objs["certificateTLS"], "spec", "dnsNames")); got != "["+host+"]" {
			t.Errorf("%s: the server certificate's names %s, want [%s]", name, got, host)
		}
		cred := objs["externalSecretCredentials"]
		if dig(cred, "spec", "refreshPolicy") != "CreatedOnce" || dig(cred, "spec", "target", "name") != name+"-credentials" {
			t.Errorf("%s: credentials %v", name, cred["spec"])
		}
		data, _ := dig(cred, "spec", "target", "template", "data").(map[string]any)
		keys := []string{"host", "password", "port", "uri", "username"}
		if k.product == "postgres" {
			keys = append(keys, "database")
		}
		for _, key := range keys {
			if _, ok := data[key]; !ok {
				t.Errorf("%s: the credentials have no key %s", name, key)
			}
		}
		if data["host"] != host {
			t.Errorf("%s: the credentials' host %v, want %s", name, data["host"], host)
		}

		switch k.product {
		case "postgres":
			c := objs["postgresCluster"]
			if fmt.Sprint(dig(c, "spec", "enableSuperuserAccess")) != "false" || fmt.Sprint(dig(c, "spec", "instances")) != "1" {
				t.Errorf("postgres: the Cluster %v", c["spec"])
			}
			if dig(c, "spec", "bootstrap", "initdb", "database") != "fly-db" || dig(c, "spec", "bootstrap", "initdb", "owner") != "fly-user" {
				t.Errorf("postgres: initdb %v", dig(c, "spec", "bootstrap", "initdb"))
			}
			if dig(c, "spec", "inheritedMetadata", "labels", passthrough) != "true" {
				t.Errorf("postgres: the Cluster's Services are not labelled %s", passthrough)
			}
			if got := fmt.Sprint(dig(c, "spec", "managed", "services", "disabledDefaultServices")); got != "[r ro]" {
				t.Errorf("postgres: default Services disabled %s, want [r ro]", got)
			}
			if got := fmt.Sprint(dig(c, "spec", "imageName")); !strings.HasPrefix(got, "ghcr.io/cloudnative-pg/postgresql:") {
				t.Errorf("postgres: image %s", got)
			}
		case "valkey":
			s := objs["valkeyStatefulSet"]
			if dig(s, "spec", "persistentVolumeClaimRetentionPolicy", "whenDeleted") != "Delete" || fmt.Sprint(dig(s, "spec", "replicas")) != "1" {
				t.Errorf("valkey: the StatefulSet %v", s["spec"])
			}
			cmd := fmt.Sprint(dig(s, "spec", "template", "spec", "containers"))
			for _, want := range []string{"appendonly yes", "port 0", "tls-port 6379", "-@admin", "sanitize-dump-payload yes"} {
				if !strings.Contains(cmd, want) {
					t.Errorf("valkey: the command does not hold %q", want)
				}
			}
			if got := fmt.Sprint(dig(s, "spec", "template", "spec", "containers")); !strings.Contains(got, "docker.io/valkey/valkey:") {
				t.Errorf("valkey: image in %s", got)
			}
			// The pod rolls when cert-manager renews the certificate.
			if got := fmt.Sprint(dig(s, "spec", "template", "metadata", "annotations", "machines.holos.run/tls-revision")); !strings.Contains(got, "certificateTLS.?status.?revision") {
				t.Errorf("valkey: the pod template does not follow the certificate's revision: %s", got)
			}
			svc := objs["valkeyService"]
			if dig(svc, "metadata", "labels", passthrough) != "true" {
				t.Errorf("valkey: the Service is not labelled %s", passthrough)
			}
		}
	}
}

// TestDataServiceGuardCEL evaluates marina's kro-app-guard against the writes
// KRO makes for a record of each kind: each child is admitted, created and
// deleted, in the Namespace the record of its own kind and name made, and a
// collection's child by its prefix and a DNS label; a child in a Namespace a
// Claim made, one written by the other kind, a collection's child whose name
// is no DNS label, and machines-api's Role with another Secret are refused.
func TestDataServiceGuardCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	const group = "machines.holos.run"
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml")))
	madeBy := func(kind string) map[string]any {
		return asChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": dataServiceFixture}}, kind, group, dataServiceFixture)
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
	for name, k := range dataServiceKinds {
		rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+k.definition+".yaml"))
		objs, ids := rootObjects(t, rgd, dataServiceFixture)
		guard.namespaceObject = madeBy(k.record)
		for _, id := range ids {
			o := asChild(objs[id], k.record, group, dataServiceFixture)
			if strings.HasSuffix(fmt.Sprint(meta(o)["name"]), "*") {
				meta(o)["name"] = strings.TrimSuffix(fmt.Sprint(meta(o)["name"]), "*") + "alice"
			}
			for _, op := range []string{"CREATE", "DELETE"} {
				obj, old := o, map[string]any(nil)
				if op == "DELETE" {
					obj, old = nil, o
				}
				matched, failed := guard.admit(t, kroRequest(op, o), obj, old)
				if !matched || len(failed) > 0 {
					t.Errorf("%s %s %s: matched %v, refused %v; want admitted", name, op, id, matched, failed)
				}
			}
		}
		other := "ManagedValkey"
		if k.record == other {
			other = "ManagedPostgres"
		}
		ap := asChild(objs["authorizationPolicyDataServices"], k.record, group, dataServiceFixture)
		guard.namespaceObject = madeBy("Claim")
		refused(name+": the DENY in a Namespace a Claim made", ap, "a child of a managed service is only in the namespace the record of its own kind and name made")
		guard.namespaceObject = madeBy(other)
		refused(name+": the DENY in a Namespace of the other kind", ap, "a child of a managed service is only in the namespace the record of its own kind and name made")
		guard.namespaceObject = madeBy(k.record)
		role := asChild(objs["roleMachinesAPI"], k.record, group, dataServiceFixture)
		rule := role["rules"].([]any)[2].(map[string]any)
		rule["resourceNames"] = append(rule["resourceNames"].([]any), k.product+"-signing-ca")
		refused(name+": machines-api's Role with the CA's key", role, "its rules are not the ones")
	}
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-managed-postgres.yaml"))
	objs, _ := rootObjects(t, rgd, dataServiceFixture)
	guard.namespaceObject = madeBy("ManagedPostgres")
	// machines-api's Role names the Secret of each user of the spec: KRO
	// writes it with those names, and with no other.
	withNames := func(rule int, names ...string) map[string]any {
		role := asChild(objs["roleMachinesAPI"], "ManagedPostgres", group, dataServiceFixture)
		r := role["rules"].([]any)[rule].(map[string]any)
		r["resourceNames"] = append(r["resourceNames"].([]any), toAnyList(names)...)
		return role
	}
	for _, op := range []string{"CREATE", "UPDATE"} {
		role := withNames(2, "postgres-user-alice", "postgres-user-a-1")
		if matched, failed := guard.admit(t, kroRequest(op, role), role, role); !matched || len(failed) > 0 {
			t.Errorf("%s of machines-api's Role with two users' Secrets: matched %v, refused %v; want admitted", op, matched, failed)
		}
	}
	refused("machines-api's Role with a user's Secret whose name is no DNS label", withNames(2, "postgres-user-Alice_1"), "its rules are not the ones")
	refused("machines-api's Role with another Secret", withNames(2, "postgres-userx"), "its rules are not the ones")
	refused("machines-api's Role with the prefix alone", withNames(2, "postgres-user-"), "its rules are not the ones")
	refused("machines-api's Role with a user's name on the DENY's rule", withNames(1, "postgres-user-alice"), "its rules are not the ones")
	valkeyRole := asChild(objs["roleMachinesAPI"], "ManagedValkey", group, dataServiceFixture)
	vr := valkeyRole["rules"].([]any)[2].(map[string]any)
	vr["resourceNames"] = []any{"valkey-credentials", "valkey-server-ca", "postgres-user-alice"}
	guard.namespaceObject = madeBy("ManagedValkey")
	refused("a Valkey's Role with a user's Secret", valkeyRole, "its rules are not the ones")
	guard.namespaceObject = madeBy("ManagedPostgres")
	user := asChild(objs["userCredentials"], "ManagedPostgres", group, dataServiceFixture)
	meta(user)["name"] = "postgres-user-Alice_1"
	refused("a user's credentials whose name is no DNS label", user, "renders no such child")
	cluster := asChild(objs["postgresCluster"], "ManagedValkey", group, dataServiceFixture)
	guard.namespaceObject = madeBy("ManagedValkey")
	refused("the database written by a Valkey", cluster, "renders no such child")
}

// TestDataServiceRecordCEL evaluates marina's data-service-record against a
// record as machines-api writes it: admitted; refused with a plan its kind
// does not offer, resources not its plan's, another product, a reserved or
// repeated user, and another major version.
func TestDataServiceRecordCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	policy := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-data-service-record.yaml")))
	record := func() map[string]any {
		return map[string]any{
			"apiVersion": "machines.holos.run/v1alpha1",
			"kind":       "ManagedPostgres",
			"metadata":   map[string]any{"name": dataServiceFixture, "labels": map[string]any{"machines.holos.run/data-service-kind": "postgres"}},
			"spec": map[string]any{
				"product":   "postgres",
				"plan":      "basic",
				"resources": map[string]any{"cpu": "500m", "memoryMB": int64(1024), "diskGB": int64(10)},
				"postgres": map[string]any{
					"majorVersion": int64(18),
					"users":        []any{map[string]any{"name": "app", "role": "writer"}},
					"databases":    []any{map[string]any{"name": "app"}},
				},
			},
		}
	}
	request := map[string]any{
		"operation": "CREATE",
		"name":      dataServiceFixture,
		"kind":      map[string]any{"kind": "ManagedPostgres"},
		"resource":  map[string]any{"group": "machines.holos.run", "resource": "managedpostgreses"},
		"userInfo":  map[string]any{"username": "system:serviceaccount:machines-api:machines-api"},
	}
	if matched, failed := policy.admit(t, request, record(), nil); !matched || len(failed) > 0 {
		t.Errorf("the record as machines-api writes it: matched %v, refused %v", matched, failed)
	}
	for _, c := range []struct {
		name   string
		change func(spec map[string]any)
		want   string
	}{
		{"a plan the kind does not offer", func(s map[string]any) { s["plan"] = "scale" }, "does not offer"},
		{"resources not the plan's", func(s map[string]any) { s["resources"].(map[string]any)["cpu"] = "4" }, "are not those of its plan"},
		{"another product", func(s map[string]any) { s["product"] = "valkey" }, "is not of the product postgres"},
		{"a reserved user", func(s map[string]any) {
			s["postgres"].(map[string]any)["users"] = []any{map[string]any{"name": "fly-user", "role": "reader"}}
		}, "which the service keeps for its own"},
		{"a user named twice", func(s map[string]any) {
			s["postgres"].(map[string]any)["users"] = []any{map[string]any{"name": "a", "role": "reader"}, map[string]any{"name": "a", "role": "writer"}}
		}, "names a user twice"},
		{"the user none, which PostgreSQL keeps", func(s map[string]any) {
			s["postgres"].(map[string]any)["users"] = []any{map[string]any{"name": "none", "role": "reader"}}
		}, "names the user none, which the service keeps for its own"},
		{"a reserved database", func(s map[string]any) {
			s["postgres"].(map[string]any)["databases"] = []any{map[string]any{"name": "fly-db"}}
		}, "which the service keeps for its own"},
		{"another major version", func(s map[string]any) { s["postgres"].(map[string]any)["majorVersion"] = int64(17) }, "the platform runs PostgreSQL"},
	} {
		o := record()
		c.change(o["spec"].(map[string]any))
		matched, failed := policy.admit(t, request, o, nil)
		if !matched || !strings.Contains(strings.Join(failed, "; "), c.want) {
			t.Errorf("%s: matched %v, refused %v, want %q", c.name, matched, failed, c.want)
		}
	}
}

// TestDataServiceAttachmentsCEL checks that app-record-ready lets
// machines-api change a managed data service's attachments annotation and
// the ready mark, and nothing else of the record.
func TestDataServiceAttachmentsCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	policy := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-record-ready.yaml")))
	record := func(ann map[string]any) map[string]any {
		return map[string]any{
			"apiVersion": "machines.holos.run/v1alpha1",
			"kind":       "ManagedPostgres",
			"metadata":   map[string]any{"name": dataServiceFixture, "annotations": ann, "labels": map[string]any{"machines.holos.run/data-service-kind": "postgres"}},
			"spec":       map[string]any{"product": "postgres", "plan": "basic"},
		}
	}
	request := func(resource string) map[string]any {
		return map[string]any{
			"operation": "UPDATE",
			"name":      dataServiceFixture,
			"kind":      map[string]any{"kind": "ManagedPostgres"},
			"resource":  map[string]any{"group": "machines.holos.run", "resource": resource},
			"userInfo":  map[string]any{"username": "system:serviceaccount:machines-api:machines-api"},
		}
	}
	old := record(map[string]any{"example.com/kept": "x"})
	for _, c := range []struct {
		name     string
		resource string
		ann      map[string]any
		want     string
	}{
		{"attachments on a service's record", "managedpostgreses", map[string]any{"example.com/kept": "x", "machines.holos.run/attachments": `[{"app":"a","uid":"u"}]`}, ""},
		{"attachments on a Valkey's record", "managedvalkeys", map[string]any{"example.com/kept": "x", "machines.holos.run/attachments": `[]`}, ""},
		{"attachments on an app's record", "apps", map[string]any{"example.com/kept": "x", "machines.holos.run/attachments": `[]`}, "may change only the annotations machines.holos.run/ready-at of"},
		{"another annotation on a service's record", "managedpostgreses", map[string]any{"example.com/kept": "y"}, "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments and spec.postgres.users and spec.postgres.databases of"},
		{"another annotation on a Valkey's record", "managedvalkeys", map[string]any{"example.com/kept": "y"}, "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments of"},
	} {
		matched, failed := policy.admit(t, request(c.resource), record(c.ann), old)
		switch {
		case !matched:
			t.Errorf("%s: the policy did not match", c.name)
		case c.want == "" && len(failed) > 0:
			t.Errorf("%s: refused %v, want admitted", c.name, failed)
		case c.want != "" && !strings.Contains(strings.Join(failed, "; "), c.want):
			t.Errorf("%s: refused %v, want %q", c.name, failed, c.want)
		}
	}
}

// TestReadyMarkOnALayerWithAPostgresParameter checks that app-record-ready
// lets machines-api write the ready mark of an onyx-root-v2 layer, whose
// spec.postgres is its managed Postgres's id, a string, not the users and
// databases of a managed Postgres's spec.postgres.
func TestReadyMarkOnALayerWithAPostgresParameter(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	policy := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-record-ready.yaml")))
	record := func(ann map[string]any, pg string) map[string]any {
		return map[string]any{
			"apiVersion": "machines.holos.run/v1alpha1",
			"kind":       "PersistenceLayerV2",
			"metadata":   map[string]any{"name": "onyx-v2", "annotations": ann},
			"spec":       map[string]any{"schema": "6fb778103ec0", "postgres": pg, "valkey": "onyx-v2-valkey"},
		}
	}
	request := map[string]any{
		"operation": "UPDATE",
		"name":      "onyx-v2",
		"kind":      map[string]any{"kind": "PersistenceLayerV2"},
		"resource":  map[string]any{"group": "machines.holos.run", "resource": "persistencelayerv2s"},
		"userInfo":  map[string]any{"username": "system:serviceaccount:machines-api:machines-api"},
	}
	old := record(map[string]any{}, "j8xm9c7jbr26hmd2")
	if matched, failed := policy.admit(t, request, record(map[string]any{"machines.holos.run/ready-at": "2026-12-12T04:26:00Z"}, "j8xm9c7jbr26hmd2"), old); !matched || len(failed) > 0 {
		t.Errorf("the ready mark: matched %v, refused %v", matched, failed)
	}
	if _, failed := policy.admit(t, request, record(map[string]any{}, "aaaaaaaaaaaaaaaa"), old); len(failed) == 0 {
		t.Error("a changed spec.postgres was admitted")
	}
}

// evalKRO evaluates a KRO expression, without its ${ and }, with vars, in
// an environment close enough to KRO 0.10's for the definitions' own
// expressions: optional types, and the strings, lists, bindings,
// two-variable comprehension and encoders (base64) extensions. kro validate rgd type-checks them
// against the cluster's schemas; this checks what they give.
func evalKRO(t *testing.T, expr string, vars map[string]any) any {
	t.Helper()
	opts := []cel.EnvOption{cel.OptionalTypes(), ext.Strings(), ext.Lists(), ext.Bindings(), ext.TwoVarComprehensions(), ext.Encoders()}
	for name := range vars {
		opts = append(opts, cel.Variable(name, cel.DynType))
	}
	env, err := cel.NewEnv(opts...)
	if err != nil {
		t.Fatal(err)
	}
	ast, iss := env.Compile(expr)
	if iss.Err() != nil {
		t.Fatalf("compiling %q: %v", expr, iss.Err())
	}
	prg, err := env.Program(ast)
	if err != nil {
		t.Fatalf("program %q: %v", expr, err)
	}
	out, _, err := prg.Eval(vars)
	if err != nil {
		t.Fatalf("evaluating %q: %v", expr, err)
	}
	// A list, as []any, and anything else as CEL gives it.
	if v, err := out.ConvertToNative(reflect.TypeOf([]any{})); err == nil {
		return v
	}
	return out.Value()
}

// TestDataServicePostgresUsers checks marina's managed-postgres definition
// for the users machines-api 0.47.0 manages (README Users and databases):
//
//   - the schema's user has passwordGeneration, an integer from 0;
//   - each generation of a user's password is an ExternalSecret of its own,
//     postgres-user-<user>-<generation>, written once, into the Secret
//     postgres-user-<user>, which it does not own, annotated with the
//     generation and labelled cnpg.io/reload, so a raise of the generation
//     alone makes a new password;
//   - the status says, as machines-api reads it, the roles whose password
//     CloudNativePG has put in force, as <role>=<the Secret's
//     resourceVersion>, sorted and without a role that has no Secret, and
//     the Databases CloudNativePG has applied, sorted.
func TestDataServicePostgresUsers(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-managed-postgres.yaml"))
	schema := rgd["spec"].(map[string]any)["schema"].(map[string]any)
	if got := fmt.Sprint(dig(schema, "types", "User", "passwordGeneration")); !strings.HasPrefix(got, "integer | default=0 minimum=0 ") {
		t.Errorf("the user's passwordGeneration is %q, want an integer with default=0 minimum=0", got)
	}

	byID, _ := onyxResources(t, rgd)
	u := byID["userCredentials"]
	es := u["template"].(map[string]any)
	if got := fmt.Sprint(dig(u, "forEach")); got != "[map[user:${schema.spec.?postgres.?users.orValue([])}]]" {
		t.Errorf("userCredentials iterates %s", got)
	}
	nameExpr := strings.TrimSuffix(strings.TrimPrefix(fmt.Sprint(dig(es, "metadata", "name")), "postgres-user-${"), "}")
	genExpr := strings.TrimSuffix(strings.TrimPrefix(fmt.Sprint(dig(es, "spec", "target", "template", "metadata", "annotations", "machines.holos.run/password-generation")), "${"), "}")
	for _, c := range []struct {
		user      map[string]any
		name, gen string
	}{
		{map[string]any{"name": "alice", "role": "writer"}, "alice-0", "0"},
		{map[string]any{"name": "alice", "role": "writer", "passwordGeneration": int64(0)}, "alice-0", "0"},
		{map[string]any{"name": "alice", "role": "reader", "passwordGeneration": int64(3)}, "alice-3", "3"},
		{map[string]any{"name": "a-1", "role": "writer", "passwordGeneration": int64(0)}, "a-1-0", "0"},
	} {
		vars := map[string]any{"user": c.user}
		if got := fmt.Sprint(evalKRO(t, nameExpr, vars)); got != c.name {
			t.Errorf("the ExternalSecret of %v is postgres-user-%s, want postgres-user-%s", c.user, got, c.name)
		}
		if got := fmt.Sprint(evalKRO(t, genExpr, vars)); got != c.gen {
			t.Errorf("the Secret of %v is annotated with generation %s, want %s", c.user, got, c.gen)
		}
	}
	for path, want := range map[string]string{
		"spec.refreshPolicy":                                  "CreatedOnce",
		"spec.target.name":                                    "postgres-user-${user.name}",
		"spec.target.creationPolicy":                          "Orphan",
		"spec.target.deletionPolicy":                          "Retain",
		"spec.target.template.mergePolicy":                    "Replace",
		"spec.target.template.type":                           "kubernetes.io/basic-auth",
		"spec.target.template.metadata.labels.cnpg.io/reload": "true",
		"spec.dataFrom.0.sourceRef.generatorRef.kind":         "Password",
		"spec.target.template.data.username":                  "${user.name}",
		"spec.target.template.data.password":                  "{{ .password }}",
		"spec.target.template.metadata.annotations.machines.holos.run/password-generation": "${string(user.?passwordGeneration.orValue(0))}",
	} {
		if got := fmt.Sprint(digPath(es, path)); got != want {
			t.Errorf("userCredentials %s is %s, want %s", path, got, want)
		}
	}
	// Nothing refers to a user's ExternalSecret, so KRO's apply order
	// annotation on it stays 1 as the definition changes, and a later
	// change of the template rotates no password: it is written once.
	for id, r := range byID {
		if id != "userCredentials" && strings.Contains(fmt.Sprint(r), "userCredentials") {
			t.Errorf("%s refers to userCredentials", id)
		}
	}
	// fly-user's credentials stay written once into a Secret they own.
	cred := byID["externalSecretCredentials"]["template"].(map[string]any)
	if digPath(cred, "spec.refreshPolicy") != "CreatedOnce" || digPath(cred, "spec.target.creationPolicy") != "Owner" || digPath(cred, "spec.target.deletionPolicy") != "Delete" || digPath(cred, "spec.target.template.metadata") != nil {
		t.Errorf("fly-user's credentials %v", cred["spec"])
	}

	status := schema["status"].(map[string]any)["postgres"].(map[string]any)
	expr := func(k string) string {
		return strings.TrimSuffix(strings.TrimPrefix(fmt.Sprint(status[k]), "${"), "}")
	}
	cluster := map[string]any{"status": map[string]any{"managedRolesStatus": map[string]any{"passwordStatus": map[string]any{
		"writer":   map[string]any{"transactionID": int64(700)},
		"fly-user": map[string]any{"resourceVersion": "101", "transactionID": int64(701)},
		"bob":      map[string]any{"resourceVersion": "205", "transactionID": int64(703)},
		"alice":    map[string]any{"resourceVersion": "203", "transactionID": int64(702)},
	}}}}
	if got := fmt.Sprint(evalKRO(t, expr("rolePasswords"), map[string]any{"postgresCluster": cluster})); got != "[alice=203 bob=205 fly-user=101]" {
		t.Errorf("status.postgres.rolePasswords is %s", got)
	}
	if got := fmt.Sprint(evalKRO(t, expr("rolePasswords"), map[string]any{"postgresCluster": map[string]any{"metadata": map[string]any{"name": "postgres"}}})); got != "[]" {
		t.Errorf("status.postgres.rolePasswords before CloudNativePG reports is %s", got)
	}
	dbs := []any{
		map[string]any{"spec": map[string]any{"name": "zeta"}, "status": map[string]any{"applied": true}},
		map[string]any{"spec": map[string]any{"name": "app"}, "status": map[string]any{"applied": true}},
		map[string]any{"spec": map[string]any{"name": "pending"}, "status": map[string]any{"applied": false}},
		map[string]any{"spec": map[string]any{"name": "new"}},
	}
	if got := fmt.Sprint(evalKRO(t, expr("databases"), map[string]any{"postgresDatabases": dbs})); got != "[app zeta]" {
		t.Errorf("status.postgres.databases is %s", got)
	}
}

// digPath is dig along a dotted path, whose parts are map keys or list
// indexes; a key with dots in it (a label's) is the rest of the path once
// no shorter key is there.
func digPath(v any, path string) any {
	if path == "" {
		return v
	}
	switch x := v.(type) {
	case map[string]any:
		parts := strings.Split(path, ".")
		for i := 1; i <= len(parts); i++ {
			if next, ok := x[strings.Join(parts[:i], ".")]; ok {
				if out := digPath(next, strings.Join(parts[i:], ".")); out != nil || i == len(parts) {
					return out
				}
			}
		}
		return nil
	case []any:
		head, rest, _ := strings.Cut(path, ".")
		var i int
		if _, err := fmt.Sscan(head, &i); err != nil || i < 0 || i >= len(x) {
			return nil
		}
		return digPath(x[i], rest)
	}
	return nil
}

// TestDataServiceUsersCEL checks that app-record-ready lets machines-api
// change spec.postgres.users and spec.postgres.databases of a managed
// Postgres's record, as fly mpg users and fly mpg databases do, and no other
// key of its spec or of spec.postgres, and nothing of the spec of a Valkey's
// record or an app's.
func TestDataServiceUsersCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	policy := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-app-record-ready.yaml")))
	record := func(kind string, change func(spec map[string]any)) map[string]any {
		spec := map[string]any{"product": "postgres", "plan": "basic", "name": "shop-db"}
		if kind == "ManagedPostgres" {
			spec["postgres"] = map[string]any{
				"majorVersion": int64(18),
				"users":        []any{map[string]any{"name": "app", "role": "writer", "passwordGeneration": int64(0)}},
			}
		}
		if change != nil {
			change(spec)
		}
		return map[string]any{
			"apiVersion": "machines.holos.run/v1alpha1",
			"kind":       kind,
			"metadata":   map[string]any{"name": dataServiceFixture},
			"spec":       spec,
		}
	}
	request := func(kind, resource string) map[string]any {
		return map[string]any{
			"operation": "UPDATE",
			"name":      dataServiceFixture,
			"kind":      map[string]any{"kind": kind},
			"resource":  map[string]any{"group": "machines.holos.run", "resource": resource},
			"userInfo":  map[string]any{"username": "system:serviceaccount:machines-api:machines-api"},
		}
	}
	pg := func(s map[string]any) map[string]any { return s["postgres"].(map[string]any) }
	const pgRefusal = "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments and spec.postgres.users and spec.postgres.databases of ManagedPostgres"
	for _, c := range []struct {
		name, kind, resource string
		change               func(spec map[string]any)
		want                 string
	}{
		{"a user added", "ManagedPostgres", "managedpostgreses", func(s map[string]any) {
			pg(s)["users"] = append(pg(s)["users"].([]any), map[string]any{"name": "ro", "role": "reader"})
		}, ""},
		{"a user's role changed", "ManagedPostgres", "managedpostgreses", func(s map[string]any) {
			pg(s)["users"].([]any)[0].(map[string]any)["role"] = "schema_admin"
		}, ""},
		{"a password's generation raised", "ManagedPostgres", "managedpostgreses", func(s map[string]any) {
			pg(s)["users"].([]any)[0].(map[string]any)["passwordGeneration"] = int64(1)
		}, ""},
		{"the first database", "ManagedPostgres", "managedpostgreses", func(s map[string]any) {
			pg(s)["databases"] = []any{map[string]any{"name": "app"}}
		}, ""},
		{"the users removed", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { delete(pg(s), "users") }, ""},
		{"the first spec.postgres", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { delete(pg(s), "majorVersion") }, ""},
		{"the first spec.postgres with a major version", "ManagedPostgres", "managedpostgreses", nil, pgRefusal},
		{"the major version", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { pg(s)["majorVersion"] = int64(17) }, pgRefusal},
		{"the major version removed", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { delete(pg(s), "majorVersion") }, pgRefusal},
		{"another key of spec.postgres", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { pg(s)["extensions"] = []any{"pgvector"} }, pgRefusal},
		{"the plan", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { s["plan"] = "starter" }, pgRefusal},
		{"the name and a user", "ManagedPostgres", "managedpostgreses", func(s map[string]any) {
			s["name"] = "other"
			pg(s)["users"] = []any{}
		}, pgRefusal},
		{"spec.postgres removed", "ManagedPostgres", "managedpostgreses", func(s map[string]any) { delete(s, "postgres") }, pgRefusal},
		{"users on a Valkey's record", "ManagedValkey", "managedvalkeys", func(s map[string]any) {
			s["postgres"] = map[string]any{"users": []any{map[string]any{"name": "app", "role": "writer"}}}
		}, "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments of ManagedValkey"},
		{"users on an app's record", "App", "apps", func(s map[string]any) {
			s["postgres"] = map[string]any{"users": []any{map[string]any{"name": "app", "role": "writer"}}}
		}, "may change only the annotations machines.holos.run/ready-at of App"},
	} {
		old := record(c.kind, nil)
		if strings.HasPrefix(c.name, "the first spec.postgres") {
			old = record(c.kind, func(s map[string]any) { delete(s, "postgres") })
		}
		matched, failed := policy.admit(t, request(c.kind, c.resource), record(c.kind, c.change), old)
		switch {
		case !matched:
			t.Errorf("%s: the policy did not match", c.name)
		case c.want == "" && len(failed) > 0:
			t.Errorf("%s: refused %v, want admitted", c.name, failed)
		case c.want != "" && !strings.Contains(strings.Join(failed, "; "), c.want):
			t.Errorf("%s: refused %v, want %q", c.name, failed, c.want)
		}
	}
}
