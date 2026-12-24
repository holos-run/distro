package rendertest

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestMaintenanceWindows runs the example capability maintenance-windows
// (docs/your-own-capability.md), as marina renders it, under a real KRO: its
// kind is served, which kro-crd-guard has to admit, each field that its list and
// its forms name is a field of the kind, and a project's editor makes, changes
// and deletes a window as the guide says while the capability is limited, off,
// enabled by an owner, withdrawn and deleted.
//
// The Capability's CRD is a stand-in with the fields the admission rule reads,
// since the real one is holos-api's and private. It needs what
// TestHolosBrokerUninstall does, and skips or fails as it does.
func TestMaintenanceWindows(t *testing.T) {
	kroObjs := committed(t, "kro")
	assets, bin := kroForTest(t, kroObjs)
	t.Parallel()
	objs := committed(t, "maintenance-windows")

	// The words, the list and the forms are the example's. Who may use it is this
	// test's and not marina's, so a cluster can open, limit or withdraw it.
	out, err := run(module(t, nil), "cue", "export", "-t", "clusterName=marina", "-e", `_MaintenanceWindows & {access: "Limited", projects: ["another"], enabledByDefault: false, contact: "the platform team"}`, "./components", "--out", "json")
	if err != nil {
		t.Fatalf("cue export: %v:\n%s", err, out)
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(out), &spec); err != nil {
		t.Fatal(err)
	}

	s := startAPIServer(t, assets)
	for _, ns := range []string{"kro", "holos-api", "acme"} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if ns == "acme" {
			setLabel(o, "holos.run/project", ns)
		}
		s.create(o)
	}
	bind := func(role string, subject map[string]any) {
		s.create(map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
			"metadata": map[string]any{"name": "test-" + strings.ReplaceAll(role, ":", "-")},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{subject},
		})
	}
	bind("cluster-admin", map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": asArgoCD.user})
	// The editor has what the capability's own role gives and nothing else.
	editor := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	bind("maintenance-windows-edit", map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": editor.user})

	capabilityCRD := kindCRD("Capability", "capabilities")
	meta(capabilityCRD)["name"] = "capabilities.api.holos.run"
	c := capabilityCRD["spec"].(map[string]any)
	c["group"], c["scope"] = "api.holos.run", "Namespaced"
	c["versions"].([]any)[0].(map[string]any)["schema"] = map[string]any{"openAPIV3Schema": map[string]any{
		"type": "object", "properties": map[string]any{"spec": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}},
	}}
	s.create(capabilityCRD)
	for _, o := range ofKind(kroObjs, "CustomResourceDefinition") {
		s.create(o)
	}
	var definition map[string]any
	for _, o := range append(append([]map[string]any{}, kroObjs...), objs...) {
		switch o["kind"] {
		case "CustomResourceDefinition", "Deployment", "Namespace":
			continue
		case "ResourceGraphDefinition":
			definition = o
			continue
		}
		s.apply(o, admin)
		// An API server alone does not aggregate.
		if l, _ := meta(o)["labels"].(map[string]any); o["kind"] == "ClusterRole" && l["rbac.kro.run/aggregate-to-controller"] == "true" {
			bind(fmt.Sprint(meta(o)["name"]), map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"})
		}
	}
	kro := startKRO(t, s, bin, kroArgs(t, kroObjs), "kro")
	read := func(o map[string]any) map[string]any {
		code, body := s.call("GET", objectPath(o, true), nil, nil, false)
		if code != 200 {
			return nil
		}
		var got map[string]any
		_ = json.Unmarshal([]byte(body), &got)
		return got
	}

	s.apply(definition, asArgoCD)
	crd := map[string]any{"apiVersion": "apiextensions.k8s.io/v1", "kind": "CustomResourceDefinition", "metadata": map[string]any{"name": "maintenancewindows.example.holos.run"}}
	waitUntil(t, 2*time.Minute, "the definition to be Active and its kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/example.holos.run/v1alpha1/maintenancewindows", nil, nil, false)
		return code == 200 && field(read(definition), "status", "state") == "Active"
	}, kro.tail)

	// Each path of the list and the forms is a field of the kind. The API server
	// takes a Capability with one that is not, and the console then shows
	// nothing there.
	schema := field(read(crd), "spec", "versions").([]any)[0].(map[string]any)["schema"].(map[string]any)["openAPIV3Schema"].(map[string]any)
	paths := 0
	for _, part := range []struct{ list, items string }{{"lists", "columns"}, {"forms", "fields"}} {
		for _, l := range spec[part.list].([]any) {
			l := l.(map[string]any)
			if l["group"] != "example.holos.run" || l["resource"] != "maintenancewindows" {
				t.Errorf("%s name %v.%v, not the kind", part.list, l["resource"], l["group"])
			}
			for _, item := range l[part.items].([]any) {
				p := fmt.Sprint(item.(map[string]any)["path"])
				paths++
				if strings.HasPrefix(p, "metadata.") {
					continue
				}
				at := schema
				for _, name := range strings.Split(p, ".") {
					props, _ := at["properties"].(map[string]any)
					if at, _ = props[name].(map[string]any); at == nil {
						t.Errorf("%s name the path %s, which is no field of the kind", part.list, p)
						break
					}
				}
			}
		}
	}
	if paths == 0 {
		t.Error("the capability has no list and no form")
	}

	capability := map[string]any{"apiVersion": "api.holos.run/v1alpha1", "kind": "Capability",
		"metadata": map[string]any{"name": "maintenance-windows", "namespace": "holos-api"}}
	// offer writes the capability, limited to another project, with changes.
	offer := func(changes map[string]any) {
		t.Helper()
		o := copyObject(capability)
		o["spec"] = copyObject(spec)
		for k, v := range changes {
			o["spec"].(map[string]any)[k] = v
		}
		s.apply(o, admin)
	}
	window := func(name string) map[string]any {
		return map[string]any{"apiVersion": "example.holos.run/v1alpha1", "kind": "MaintenanceWindow",
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"spec":     map[string]any{"day": "Sunday", "startHour": 2}}
	}
	create := func(o map[string]any, dryRun bool) (int, string) {
		return s.call("POST", objectPath(o, false), o, &editor, dryRun)
	}
	// settle waits until a create answers with want, empty when it is admitted.
	settle := func(want string) {
		t.Helper()
		var last string
		waitUntil(t, 30*time.Second, fmt.Sprintf("a create to answer %q", want), func() bool {
			code, msg := create(window("probe"), true)
			last = fmt.Sprintf("%d %s", code, msg)
			return (code == 201) == (want == "") && strings.Contains(msg, want)
		}, func() string { return last })
	}
	change := func(name string, hours int) (int, string) {
		o := s.get(window(name))
		o["spec"].(map[string]any)["hours"] = hours
		return s.call("PUT", objectPath(o, true), o, &editor, false)
	}
	configMap := func(name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "maintenance-window-" + name, "namespace": "acme"}}
	}
	// says waits until the window is ACTIVE and its ConfigMap says the hours.
	says := func(name, hours string) {
		t.Helper()
		waitUntil(t, time.Minute, "the ConfigMap of "+name+" to say "+hours+" hours", func() bool {
			w, m := read(window(name)), read(configMap(name))
			return w != nil && m != nil && field(w, "status", "state") == "ACTIVE" &&
				field(w, "status", "configMap") == "maintenance-window-"+name &&
				fmt.Sprint(m["data"]) == "map[day:Sunday hours:"+hours+" startHour:2]"
		}, kro.tail)
	}
	remove := func(name string) {
		t.Helper()
		if code, msg := s.call("DELETE", objectPath(window(name), true), nil, &editor, false); code != 200 {
			t.Fatalf("delete %s: %d %s", name, code, msg)
		}
		waitUntil(t, time.Minute, "the window "+name+" and its ConfigMap to go", func() bool {
			return read(window(name)) == nil && read(configMap(name)) == nil
		}, kro.tail)
	}

	// The rule refuses a create before the capability is offered, and says why
	// in each state.
	settle("no params found")
	offer(nil)
	settle("it is limited to other projects. Ask the platform team.")
	offer(map[string]any{"projects": []any{"acme"}})
	settle("it is not enabled for the project.")
	// An owner of the project enables it: the broker's annotation.
	ns := read(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "acme"}})
	meta(ns)["annotations"] = map[string]any{"holos.run/enabled-capabilities": "maintenance-windows"}
	s.apply(ns, admin)
	settle("")

	for _, name := range []string{"one", "two"} {
		if code, msg := create(window(name), false); code != 201 {
			t.Fatalf("make the window %s: %d %s", name, code, msg)
		}
		says(name, "1")
	}
	if code, msg := change("one", 3); code != 200 {
		t.Fatalf("change the window: %d %s", code, msg)
	}
	says("one", "3")
	bad := window("bad")
	bad["spec"].(map[string]any)["startHour"] = 24
	if code, msg := create(bad, true); code != 422 {
		t.Errorf("a window that starts at 24: %d %s, want 422", code, msg)
	}

	// Withdrawn: what is there runs and can go, and nothing changes.
	offer(map[string]any{"projects": []any{"acme"}, "access": "Withdrawn"})
	settle("the platform team is taking it away. Ask the platform team.")
	if code, msg := change("one", 4); code != 403 && code != 422 || !strings.Contains(msg, "taking it away") {
		t.Errorf("a change while the capability is withdrawn: %d %s, want it refused", code, msg)
	}
	says("one", "3")
	remove("one")

	// Without the object the last one goes too, and nothing hangs.
	if code, msg := s.call("DELETE", objectPath(capability, true), nil, nil, false); code != 200 {
		t.Fatalf("delete the capability: %d %s", code, msg)
	}
	settle("no params found")
	remove("two")
}
