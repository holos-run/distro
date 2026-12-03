package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// claimSignin are the files of one claim's sign-in (MachinesAPIClaims,
// signin), which move from machines-api to project-<claim> at the pin gate
// MachinesAPI.claimObjects; guarded are those that carry the prune guard while
// machines-api renders them (PruneGuard): all but the cookie secret's two,
// which have Prune=false,Delete=false of their own.
func claimSignin(app string) (files []string, guarded map[string]bool) {
	guarded = map[string]bool{}
	for _, f := range []string{
		"httproute-signin-" + app + ".yaml",
		"client-machines-api-" + app + ".yaml",
		"serviceaccount-signin-" + app + ".yaml",
		"deployment-signin-" + app + ".yaml",
		"service-signin-" + app + ".yaml",
	} {
		files = append(files, f)
		guarded[f] = true
	}
	files = append(files, "externalsecret-signin-"+app+"-cookie.yaml", "password-signin-"+app+"-cookie.yaml")
	return files, guarded
}

// renderClaimObjects renders machines-api and project-hello-app for marina in
// a copy of the module at version, with every machines-api pin on, and
// returns the two output directories.
func renderClaimObjects(t *testing.T, version string) (ma, project string) {
	t.Helper()
	pins := marinaPinsWith(t, machinesPin{version: version, pools: true, secrets: true, front: true, roles: true}, "")
	dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): pins})
	vendorAs(t, dir, version)
	for _, args := range [][]string{
		{"holos", "render", "component", "./components/machines-api",
			"-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", "rendered"},
		{"holos", "render", "component", "./components/project",
			"-t", "project=hello-app", "-t", "clusterName=marina", "-t", "holos_component_name=project-hello-app", "--write-to", "rendered"},
	} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:4], " "), err, got)
		}
	}
	base := filepath.Join(dir, "rendered", "clusters", "marina", "components")
	return filepath.Join(base, "machines-api"), filepath.Join(base, "project-hello-app")
}

// TestMachinesAPIClaimObjects checks the pin gate MachinesAPI.claimObjects:
// before 0.12.0 machines-api renders each claim's sign-in, guarded against a
// prune, and the claim renders none of it; from 0.12.0 the claim renders its
// sign-in, the same objects without the guard, its own AuthorizationPolicy
// and RequestAuthentication on the waypoint and its robot Role, and labels
// its Namespace, while machines-api renders the namespace watch and keeps
// every shared object as it was.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestMachinesAPIClaimObjects(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	const app = "hello-app"
	beforeMA, beforeProject := renderClaimObjects(t, "0.11.1")
	afterMA, afterProject := renderClaimObjects(t, "0.12.0")
	files, guarded := claimSignin(app)
	const guard = "argocd.argoproj.io/sync-options"

	for _, f := range files {
		before := readYAMLMap(t, filepath.Join(beforeMA, f))
		got := fmt.Sprint(before["metadata"].(map[string]any)["annotations"])
		switch {
		case guarded[f] && !strings.Contains(got, guard+":Prune=false]"):
			t.Errorf("%s before the gate: annotations %s, want the prune guard", f, got)
		case !guarded[f] && !strings.Contains(got, "Prune=false,Delete=false"):
			t.Errorf("%s before the gate: annotations %s, want its own Prune=false,Delete=false", f, got)
		}
		if _, err := os.Stat(filepath.Join(beforeProject, f)); err == nil {
			t.Errorf("%s rendered in project-%s before the gate", f, app)
		}
		if _, err := os.Stat(filepath.Join(afterMA, f)); err == nil {
			t.Errorf("%s still rendered in machines-api after the gate", f)
		}
		after := readYAMLMap(t, filepath.Join(afterProject, f))
		if guarded[f] {
			md := before["metadata"].(map[string]any)
			delete(md["annotations"].(map[string]any), guard)
			if len(md["annotations"].(map[string]any)) == 0 {
				delete(md, "annotations")
			}
		}
		if !reflect.DeepEqual(before, after) {
			t.Errorf("%s moved with a change:\nbefore %v\nafter  %v", f, before, after)
		}
	}

	// The shared objects are the same on both sides of the gate.
	for _, f := range []string{
		"requestauthentication-machines-api-waypoint.yaml",
		"authorizationpolicy-machines-api-waypoint.yaml",
		"role-machines-api-robots.yaml",
		"rolebinding-machines-api-robots.yaml",
		"referencegrant-machines-api-clients.yaml",
	} {
		if b, a := readYAMLMap(t, filepath.Join(beforeMA, f)), readYAMLMap(t, filepath.Join(afterMA, f)); !reflect.DeepEqual(b, a) {
			t.Errorf("the shared %s changed at the gate:\nbefore %v\nafter  %v", f, b, a)
		}
	}
	env := func(dir string) string {
		for _, o := range readRenderedObjects(t, dir) {
			if o.Kind == "Deployment" && o.Metadata.Name == "machines-api" {
				for _, c := range o.Spec.Template.Spec.Containers {
					for _, e := range c.Env {
						if e.Name == "MACHINES_API_APPS" {
							return e.Value
						}
					}
				}
			}
		}
		return ""
	}
	if b, a := env(beforeMA), env(afterMA); b != a || !strings.Contains(a, app) {
		t.Errorf("MACHINES_API_APPS %q before the gate and %q after, want the same, with %s", b, a, app)
	}

	// The namespace watch, after the gate alone.
	for _, f := range []string{"clusterrole-machines-api-app-namespaces.yaml", "clusterrolebinding-machines-api-app-namespaces.yaml"} {
		if _, err := os.Stat(filepath.Join(beforeMA, f)); err == nil {
			t.Errorf("%s rendered before the gate", f)
		}
	}
	cr := readYAMLMap(t, filepath.Join(afterMA, "clusterrole-machines-api-app-namespaces.yaml"))
	wantRules := []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"namespaces"}, "verbs": []any{"list", "watch"}}}
	if !reflect.DeepEqual(cr["rules"], wantRules) {
		t.Errorf("the namespace watch's rules %v, want %v", cr["rules"], wantRules)
	}
	crb := readYAMLMap(t, filepath.Join(afterMA, "clusterrolebinding-machines-api-app-namespaces.yaml"))
	if s := fmt.Sprint(crb["subjects"]); !strings.Contains(s, "name:machines-api namespace:machines-api") {
		t.Errorf("the namespace watch is bound to %s", s)
	}

	// The label, after the gate alone.
	label := func(dir string) any {
		ns := readYAMLMap(t, filepath.Join(dir, "namespace-"+app+".yaml"))
		return ns["metadata"].(map[string]any)["labels"].(map[string]any)["machines.holos.run/app"]
	}
	if l := label(beforeProject); l != nil {
		t.Errorf("the Namespace is labelled %v before the gate", l)
	}
	if l := label(afterProject); l != "true" {
		t.Errorf("the Namespace's app label %v after the gate, want \"true\"", l)
	}

	// The claim's own policy: the shared policy's two rules for its host,
	// and its own audiences.
	for _, f := range []string{"authorizationpolicy-app-" + app + ".yaml", "requestauthentication-app-" + app + ".yaml", "role-machines-api-robots-" + app + ".yaml"} {
		if _, err := os.Stat(filepath.Join(beforeProject, f)); err == nil {
			t.Errorf("%s rendered before the gate", f)
		}
	}
	shared := readYAMLMap(t, filepath.Join(afterMA, "authorizationpolicy-machines-api-waypoint.yaml"))["spec"].(map[string]any)
	var mine []any
	for _, r := range shared["rules"].([]any) {
		if strings.Contains(fmt.Sprint(r), "hosts:["+app+".app.marina.bank.internal ") {
			mine = append(mine, r)
		}
	}
	ap := readYAMLMap(t, filepath.Join(afterProject, "authorizationpolicy-app-"+app+".yaml"))
	apSpec := ap["spec"].(map[string]any)
	if len(mine) != 2 || !reflect.DeepEqual(apSpec["rules"], mine) || apSpec["action"] != "ALLOW" ||
		!reflect.DeepEqual(apSpec["targetRefs"], shared["targetRefs"]) {
		t.Errorf("the claim's policy %v, want ALLOW on the waypoint with the shared policy's rules for its host %v", apSpec, mine)
	}
	if ns := ap["metadata"].(map[string]any)["namespace"]; ns != "machines-api" {
		t.Errorf("the claim's policy is in %v", ns)
	}
	ra := readYAMLMap(t, filepath.Join(afterProject, "requestauthentication-app-"+app+".yaml"))["spec"].(map[string]any)
	jwt := ra["jwtRules"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(jwt["audiences"], []any{"machines-api-" + app, "kubectl"}) || jwt["forwardOriginalToken"] != false ||
		!strings.HasSuffix(fmt.Sprint(jwt["issuer"]), "/realms/default") || !reflect.DeepEqual(ra["targetRefs"], shared["targetRefs"]) {
		t.Errorf("the claim's RequestAuthentication %v", ra)
	}
	role := readYAMLMap(t, filepath.Join(afterProject, "role-machines-api-robots-"+app+".yaml"))
	wantRole := []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "resourceNames": []any{"robot-" + app}, "verbs": []any{"get"}}}
	if !reflect.DeepEqual(role["rules"], wantRole) {
		t.Errorf("the claim's robot Role %v, want %v", role["rules"], wantRole)
	}
	rb := readYAMLMap(t, filepath.Join(afterProject, "rolebinding-machines-api-robots-"+app+".yaml"))
	if s := fmt.Sprint(rb["subjects"], rb["roleRef"]); !strings.Contains(s, "name:machines-api namespace:machines-api") || !strings.Contains(s, "name:machines-api-robots-"+app) {
		t.Errorf("the claim's robot RoleBinding %s", s)
	}

	// Nothing else of another app's lands in this claim's render.
	entries, err := os.ReadDir(afterProject)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if slices.ContainsFunc([]string{"hello-two"}, func(o string) bool { return strings.Contains(e.Name(), o) }) {
			t.Errorf("project-%s renders %s", app, e.Name())
		}
	}
}
