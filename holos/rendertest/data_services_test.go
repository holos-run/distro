package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
		want := cluster == "marina"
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
		{"another annotation on a service's record", "managedpostgreses", map[string]any{"example.com/kept": "y"}, "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments of"},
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
