package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The onyx-root-v2, onyx-data, onyx-app and onyx-live kinds
// (PersistenceLayer, components/persistence-layer.cue): their AppKinds in the
// machines-api component and their definitions in the app-definition
// component. An AppKind's name differs from its record's kind and its
// definition, which the live records are made from. The root kind's own
// tests are in persistence_layer_v2_test.go.
const (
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
	layerFixtureName = "onyx-layer-3f9a"
)

// The members' users (PersistenceLayer.members).
const (
	memberS3         = "onyx-member"
	memberOpenSearch = "onyx_member"
)

// TestPersistenceLayerRendered checks where the kinds render: on the demo
// clusters, which pin machines-api with setApps and run the managed data
// services, the four AppKinds and definitions; on every other cluster none of
// them.
func TestPersistenceLayerRendered(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		components := filepath.Join(dir, "components")
		want := demoClusters[cluster]
		var files []string
		for k, def := range map[string]string{layerV2Kind: layerV2Def, layerAppKind: layerAppDef, previewKind: previewDef, liveKind: liveDef} {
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
			for _, k := range []string{layerV2Record, layerAppRecord, previewRecord, liveRecord} {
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

// TestPersistenceLayerKinds checks marina's three member AppKinds: the
// definition and record each registers and the description fly kinds prints,
// who creates them, the set each takes part in, the caps, the registries, the
// credential and the layer apps' egress. TestPersistenceLayerV2Kind checks
// the root's.
func TestPersistenceLayerKinds(t *testing.T) {
	read := func(k string) map[string]any {
		kind := readYAMLMap(t, filepath.Join(repoRoot(t), marinaComponent("machines-api"), "appkind-"+k+".yaml"))
		return kind["spec"].(map[string]any)
	}
	app, preview, live := read(layerAppKind), read(previewKind), read(liveKind)

	for name, c := range map[string]struct {
		spec                     map[string]any
		record, def, description string
	}{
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

	for name, spec := range map[string]map[string]any{layerAppKind: app, liveKind: live} {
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

	// The layer's background runs with the layer's previews once the
	// pinned machines-api runs a set's workers (MachinesAPI.memberWorkers),
	// which is the release whose AppKind CRD has sets.runsWithMembers: the
	// AppKind names it exactly when the CRD rendered beside it takes it.
	wantApp := map[string]any{"joins": []any{layerV2Kind}, "serves": true}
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
	if !reflect.DeepEqual(preview["sets"], map[string]any{"joins": []any{layerV2Kind}}) {
		t.Errorf("%s: sets %v, want a member of %s that does not serve", previewKind, preview["sets"], layerV2Kind)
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
	if fmt.Sprint(app["egress"]) != "[holos.run]" {
		t.Errorf("%s: egress %v, want holos.run alone", layerAppKind, app["egress"])
	}
	if _, ok := preview["egress"]; ok {
		t.Errorf("%s: egress %v, want none", previewKind, preview["egress"])
	}
	if regs := fmt.Sprint(app["registries"]); regs != "[ghcr.io/holos-run docker.io/rustfs docker.io/opensearchproject]" {
		t.Errorf("%s: registries %s", layerAppKind, regs)
	}
	if regs := fmt.Sprint(preview["registries"]); regs != "[ghcr.io/holos-run docker.io/onyxdotapp]" {
		t.Errorf("%s: registries %s", previewKind, regs)
	}
}

// TestPersistenceLayerDefinition checks marina's three member definitions:
// each nests the Claim and the MachinesAPI and takes a required root; the
// layer apps' adds nothing; and a preview, and the live app, write their own
// WEB_DOMAIN. TestPersistenceLayerV2Definition checks the root's.
func TestPersistenceLayerDefinition(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	read := func(k string) map[string]any {
		return readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+k+".yaml"))
	}
	app, preview, live := read(layerAppDef), read(previewDef), read(liveDef)

	specOf := func(rgd map[string]any) map[string]any {
		return rgd["spec"].(map[string]any)["schema"].(map[string]any)["spec"].(map[string]any)
	}
	for name, rgd := range map[string]map[string]any{layerAppKind: app, previewKind: preview, liveKind: live} {
		if s := specOf(rgd); !strings.HasPrefix(fmt.Sprint(s["root"]), "string | required=true immutable=true") || s["schema"] != nil {
			t.Errorf("%s schema spec %v: want a required immutable root", name, s)
		}
		_, ids := onyxResources(t, rgd)
		if len(ids) < 2 || ids[0] != "claim" || ids[1] != "machinesAPI" {
			t.Errorf("%s: resources start %v, want claim and machinesAPI", name, ids)
		}
	}
	if _, ids := onyxResources(t, app); len(ids) != 2 {
		t.Errorf("%s: resources %v, want the Claim and the MachinesAPI alone", layerAppKind, ids)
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
// children refused in a preview's namespace, machines-api's grant with
// another Secret refused, and its binding to another account refused.
func TestPersistenceLayerGuardCEL(t *testing.T) {
	dir := filepath.Join(repoRoot(t), marinaComponent("app-definition"))
	const group = "machines.holos.run"
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-app-guard.yaml")))
	claimNS := func(name, kind string) map[string]any {
		return asChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name, "labels": map[string]any{rootKindLabel: kind}}}, "Claim", group, name)
	}
	layerObjs := map[string]map[string]any{}
	for def, record := range map[string]string{layerV2Def: layerV2Record, layerAppDef: layerAppRecord, previewDef: previewRecord, liveDef: liveRecord} {
		rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+def+".yaml"))
		objs, ids := rootObjects(t, rgd, fixtureName)
		if def == layerV2Def {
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
	refused("the layer's copy in a preview's namespace", asChild(layerObjs["secretManagedServices"], layerV2Record, group, fixtureName), "only where that Claim is of a root of the same kind")
	guard.namespaceObject = claimNS(fixtureName, layerV2Record)
	refused("the layer's copy written by a preview", asChild(layerObjs["secretManagedServices"], previewRecord, group, fixtureName), "renders no such child")
	role := asChild(layerObjs["roleMachinesAPISetSecrets"], layerV2Record, group, fixtureName)
	rule := role["rules"].([]any)[0].(map[string]any)
	rule["resourceNames"] = append(rule["resourceNames"].([]any), "layer-managed-services")
	refused("machines-api's Role with the copy of the services' Secrets", role, "its rules are not the ones")
	binding := asChild(layerObjs["roleBindingMachinesAPISetSecrets"], layerV2Record, group, fixtureName)
	binding["subjects"].([]any)[0].(map[string]any)["namespace"] = fixtureName
	refused("machines-api's RoleBinding to another account", binding, "its roleRef and subjects are not")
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
