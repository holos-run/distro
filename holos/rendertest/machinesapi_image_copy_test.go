package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// wantCopyFrom is the registries machines-api copies a compose
// container's image from on every cluster (providers.machinesAPI.apps.imageCopy,
// clusters.cue), with the caps.
var (
	wantCopyFrom       = []string{"ghcr.io/holos-run", "docker.io/onyxdotapp"}
	wantCopyMaxMB      = 4096
	wantCopyTimeoutSec = 600
)

// copiesImages reports whether a cluster's pins name a machines-api
// release that copies images, 0.27.0 or later, with the registry front,
// whose robot the copy pushes with.
func copiesImages(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 27) && strings.Contains(pins, "registryFront: true")
}

// TestMachinesAPIImageCopy checks the image copy follows the pinned
// release, which an older release would refuse to start on, since its rules
// would hold fields it does not know: the rules carry copyFrom and the caps,
// and each opted-in claim's Role in its namespace get and create on the
// Repositories, only where the release copies; and the Role never grants
// update or delete on them.
func TestMachinesAPIImageCopy(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	for _, dir := range dirs {
		components := filepath.Dir(dir)
		cluster := filepath.Base(filepath.Dir(components))
		pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
		if err != nil {
			t.Fatal(err)
		}
		copies := copiesImages(t, string(pins))
		for _, o := range readRenderedObjects(t, dir) {
			if (o.Kind == "ValidatingAdmissionPolicy" || o.Kind == "ValidatingAdmissionPolicyBinding") && o.Metadata.Name == copyPolicy && !copies {
				t.Errorf("%s: machines-api before 0.27.0 has %s %s", cluster, o.Kind, copyPolicy)
			}
			if o.Kind != "ConfigMap" || o.Metadata.Name != "machines-api-rules" {
				continue
			}
			var rules struct {
				CopyFrom           []string `json:"copyFrom"`
				CopyMaxMB          *int     `json:"copyMaxMB"`
				CopyTimeoutSeconds *int     `json:"copyTimeoutSeconds"`
			}
			if err := json.Unmarshal([]byte(o.Data["rules.json"]), &rules); err != nil {
				t.Fatalf("%s: machines-api-rules: %v", cluster, err)
			}
			switch {
			case copies && (!slices.Equal(rules.CopyFrom, wantCopyFrom) || deref(rules.CopyMaxMB) != wantCopyMaxMB || deref(rules.CopyTimeoutSeconds) != wantCopyTimeoutSec):
				t.Errorf("%s: copy rules = %v, %d MB, %d s; want %v, %d MB, %d s", cluster, rules.CopyFrom,
					deref(rules.CopyMaxMB), deref(rules.CopyTimeoutSeconds), wantCopyFrom, wantCopyMaxMB, wantCopyTimeoutSec)
			case !copies && (rules.CopyFrom != nil || rules.CopyMaxMB != nil || rules.CopyTimeoutSeconds != nil):
				t.Errorf("%s: machines-api before 0.27.0 has copy rules", cluster)
			}
		}
		projects, err := filepath.Glob(filepath.Join(components, "project-*", "role-machines-api.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range projects {
			for _, o := range readRenderedObjects(t, filepath.Dir(file)) {
				if o.Kind != "Role" || o.Metadata.Name != "machines-api" {
					continue
				}
				var verbs []string
				for _, r := range o.Rules {
					if slices.Contains(r.APIGroups, "quay.holos.run") && slices.Contains(r.Resources, "repositories") {
						verbs = r.Verbs
					}
				}
				switch {
				case copies && !slices.Equal(verbs, []string{"get", "create"}):
					t.Errorf("%s: %s grants %v on Repositories, want get and create", cluster, file, verbs)
				case !copies && verbs != nil:
					t.Errorf("%s: %s grants %v on Repositories before 0.27.0", cluster, file, verbs)
				}
			}
		}
	}
}

// copyPolicy is the admission policy over the server's Repositories
// (MachinesAPI.imageCopy.policy).
const copyPolicy = "machines-api-copied-repositories"

// TestMachinesAPIImageCopyEnabled renders, with RENDERTEST_TOOLS=1, a copy of
// the module whose image copy gate opens at the release marina pins, so the
// enabled path is rendered before any cluster pins 0.27.0: cue vet passes;
// machines-api's rules carry the copy's fields, and the admission policy
// and its binding that hold the server's Repositories to a copy's shape are
// rendered; and an opted-in claim's Role grants get and create on
// Repositories. The committed render has none of them
// (TestMachinesAPIImageCopy).
func TestMachinesAPIImageCopyEnabled(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the image copy's enabled path, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	name := filepath.Join("components", "machines-api.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	gate := "released:       strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 27"
	if !strings.Contains(string(data), gate) {
		t.Fatalf("%s holds no image copy gate %q", name, gate)
	}
	pins, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	m := reMachinesAPIVersion.FindStringSubmatch(string(pins))
	if m == nil {
		t.Fatal("marina pins no machines-api version")
	}
	open := strings.Replace(string(data), gate, "released:       strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= "+m[3], 1)
	dir := module(t, map[string]string{name: open})
	// holos writes --write-to relative to the module.
	out := "rendered"
	for _, args := range [][]string{
		{"cue", "vet", "./..."},
		{"holos", "render", "component", "./components/machines-api", "-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", out},
		{"holos", "render", "component", "./components/project", "-t", "project=hello-app", "-t", "clusterName=marina", "-t", "holos_component_name=project-hello-app", "--write-to", out},
	} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:3], " "), err, got)
		}
	}
	components := filepath.Join(dir, out, "clusters", "marina", "components")
	var policy, binding, rules bool
	for _, o := range readRenderedObjects(t, filepath.Join(components, "machines-api")) {
		switch {
		case o.Kind == "ValidatingAdmissionPolicy" && o.Metadata.Name == copyPolicy:
			policy = true
		case o.Kind == "ValidatingAdmissionPolicyBinding" && o.Metadata.Name == copyPolicy:
			binding = true
		case o.Kind == "ConfigMap" && o.Metadata.Name == "machines-api-rules":
			var r struct {
				CopyFrom []string `json:"copyFrom"`
			}
			if err := json.Unmarshal([]byte(o.Data["rules.json"]), &r); err != nil {
				t.Fatal(err)
			}
			rules = slices.Equal(r.CopyFrom, wantCopyFrom)
		}
	}
	if !policy || !binding || !rules {
		t.Errorf("enabled render: policy %v, binding %v, copyFrom %v", policy, binding, rules)
	}
	checkCopyPolicy(t, decodeAll(t, filepath.Join(components, "machines-api")))
	var verbs []string
	for _, o := range readRenderedObjects(t, filepath.Join(components, "project-hello-app")) {
		if o.Kind != "Role" || o.Metadata.Name != "machines-api" {
			continue
		}
		for _, r := range o.Rules {
			if slices.Contains(r.APIGroups, "quay.holos.run") && slices.Contains(r.Resources, "repositories") {
				verbs = r.Verbs
			}
		}
	}
	if !slices.Equal(verbs, []string{"get", "create"}) {
		t.Errorf("enabled render: hello-app's Role grants %v on Repositories, want get and create", verbs)
	}
}

// checkCopyPolicy evaluates the rendered copy policy's CEL against the
// creates the server makes and those the grant must not reach.
func checkCopyPolicy(t *testing.T, objects []map[string]any) {
	t.Helper()
	var policy map[string]any
	for _, o := range objects {
		if o["kind"] == "ValidatingAdmissionPolicy" && meta(o)["name"] == copyPolicy {
			policy = o
		}
	}
	if policy == nil {
		t.Fatal("no copy policy rendered")
	}
	p := newPolicyEval(t, policy)
	const server = "system:serviceaccount:machines-api:machines-api"
	repo := func(edit func(spec, md map[string]any)) map[string]any {
		spec := map[string]any{
			"name": "onyx_web.server", "organizationRef": "hello-app", "visibility": "public",
			"deletionPolicy": "Delete", "credentialsSecretRef": map[string]any{"name": "seabank-controller-quay-creds"},
		}
		md := map[string]any{"name": "onyx-web-server", "namespace": "hello-app", "labels": map[string]any{"machines.holos.run/copied-image": "true"}}
		if edit != nil {
			edit(spec, md)
		}
		return map[string]any{"apiVersion": "quay.holos.run/v1alpha1", "kind": "Repository", "metadata": md, "spec": spec}
	}
	request := func(user, op string, o map[string]any) map[string]any {
		return map[string]any{"operation": op, "namespace": "hello-app", "name": meta(o)["name"],
			"userInfo": map[string]any{"username": user}}
	}
	if matched, failed := p.admit(t, request(server, "CREATE", repo(nil)), repo(nil), nil); !matched || len(failed) != 0 {
		t.Errorf("the server's copy repository: matched %v, refused %v", matched, failed)
	}
	if matched, _ := p.admit(t, request("system:serviceaccount:argocd:argocd-application-controller", "CREATE", repo(nil)), repo(nil), nil); matched {
		t.Error("the policy matches Argo CD")
	}
	for name, edit := range map[string]func(spec, md map[string]any){
		"adopt":    func(s, _ map[string]any) { s["adopt"] = true },
		"webhook":  func(s, _ map[string]any) { s["webhook"] = map[string]any{"url": "https://evil.example.test/"} },
		"caBundle": func(s, _ map[string]any) { s["caBundle"] = "LS0t" },
		"other credentials": func(s, _ map[string]any) {
			s["credentialsSecretRef"] = map[string]any{"name": "holos-controller-quay-creds"}
		},
		"a credentials key":  func(s, _ map[string]any) { s["credentialsSecretRef"].(map[string]any)["key"] = "admin" },
		"private":            func(s, _ map[string]any) { s["visibility"] = "private" },
		"another org":        func(s, _ map[string]any) { s["organizationRef"] = "other" },
		"unmarked":           func(_, m map[string]any) { delete(m, "labels") },
		"the app's own":      func(s, m map[string]any) { s["name"], m["name"] = "hello-app", "hello-app" },
		"a name not its own": func(_, m map[string]any) { m["name"] = "something-else" },
	} {
		o := repo(edit)
		if matched, failed := p.admit(t, request(server, "CREATE", o), o, nil); !matched || len(failed) == 0 {
			t.Errorf("%s: matched %v, admitted", name, matched)
		}
	}
	for _, op := range []string{"UPDATE", "DELETE"} {
		if _, failed := p.admit(t, request(server, op, repo(nil)), repo(nil), repo(nil)); len(failed) == 0 {
			t.Errorf("the server's %s of a Repository is admitted", op)
		}
	}
}
