package rendertest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// editorAccess is the ClusterRole the editor group holds for each ownerAccess
// (#ProjectRoleAccess, collections.cue): never more than the owners'.
var editorAccess = map[string]string{"admin": "edit", "edit": "edit", "view": "view"}

// editorSample is a claim of the collection that names an editor, and the
// editor's username and email: tides on the example
// cluster names omar@example.internal (projects/tides.cue), whose username is
// omar.
const (
	editorSampleCluster  = exampleCluster
	editorSampleClaim    = "tides"
	editorSampleUsername = "omar"
	editorSampleEmail    = "omar@example.internal"
)

// TestClaimRoleBindings checks, in the committed tree, every claim on every
// cluster: the bound roles (#ProjectBoundRoles, collections.cue) are owner and
// editor, each bound in the claim's namespace and nowhere else, and their
// groups and members reach holos-authenticator. So does the viewer group, to
// view, on a cluster that pins holosAuthenticator.viewers, and
// reaches neither elsewhere (README.md, Editors and viewers).
//
//   - RoleBinding <claim>-owners binds the owner group, by its full path with
//     the leading slash as the authenticator forwards it (oidcNames), to the
//     claim's ownerAccess, admin unless its file says
//     otherwise, and RoleBinding <claim>-editors binds the editor group to
//     edit, or view where ownerAccess is view (editorAccess), each in the
//     claim's namespace with that one subject. The editor
//     group is bound whether or not the claim names an editor.
//   - Where the cluster's authenticator takes GroupGrants, the claim's
//     GroupGrant and the groups rule of its impersonator ClusterRole name
//     exactly its owner and editor groups, and its viewer group with the
//     pin; editorSample's impersonator role
//     names its editor's user.
//   - Without groupGrantsOnly, the shared Backend's anyOf and the shared
//     impersonator's groups name both groups of every claim; with it,
//     neither. The viewer group is in no shared list.
func TestClaimRoleBindings(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	ownerAccess := regexp.MustCompile(`(?m)^\townerAccess:\s+"([a-z]+)"`)
	sawEditorUser := false
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		t.Run(cluster, func(t *testing.T) {
			grantsOnly := pinFlag(t, cluster, "holosAuthenticator", "groupGrantsOnly")
			viewers := pinFlag(t, cluster, "holosAuthenticator", "viewers")
			names := clusterOIDCNames(t, cluster)
			auth := readDocs(t, filepath.Join(cdir, "components", "seabank-authenticator"))
			anyOf := strs(field(find(auth, "Backend", "kubernetes"), "spec", "groupMapping", "anyOf"))
			var shared []string
			if role := find(auth, "ClusterRole", "seabank-authenticator-impersonator"); role != nil {
				for _, r := range role["rules"].([]any) {
					if slices.Contains(strs(field(r, "resources")), "groups") {
						shared = strs(field(r, "resourceNames"))
					}
				}
			}

			claims, err := filepath.Glob(filepath.Join(cdir, "components", "project-*"))
			if err != nil {
				t.Fatal(err)
			}
			if len(claims) == 0 {
				t.Fatal("no claim on the cluster")
			}
			for _, c := range claims {
				claim := strings.TrimPrefix(filepath.Base(c), "project-")
				group := func(role string) string { return names.group("/projects/" + claim + "/roles/" + role) }
				access := "admin"
				if data, err := os.ReadFile(filepath.Join("..", "projects", claim+".cue")); err != nil {
					t.Fatal(err)
				} else if m := ownerAccess.FindSubmatch(data); m != nil {
					access = string(m[1])
				}

				objects := readRenderedObjects(t, c)
				bindings := []struct{ name, role, clusterRole string }{
					{claim + "-owners", "owner", access},
					{claim + "-editors", "editor", editorAccess[access]},
				}
				if viewers {
					bindings = append(bindings, struct{ name, role, clusterRole string }{claim + "-viewers", "viewer", projectViewerRole})
				} else if find(readDocs(t, c), "RoleBinding", claim+"-viewers") != nil {
					t.Errorf("%s: RoleBinding %s-viewers without the pin holosAuthenticator.viewers", claim, claim)
				}
				for _, want := range bindings {
					var rb *renderedObject
					for i := range objects {
						if objects[i].Kind == "RoleBinding" && objects[i].Metadata.Name == want.name {
							rb = &objects[i]
						}
					}
					switch {
					case rb == nil:
						t.Errorf("%s: no RoleBinding %s", claim, want.name)
					case rb.Metadata.Namespace != claim:
						t.Errorf("%s: RoleBinding %s is in %q, want the claim's namespace", claim, want.name, rb.Metadata.Namespace)
					case rb.RoleRef.Kind != "ClusterRole" || rb.RoleRef.Name != want.clusterRole:
						t.Errorf("%s: RoleBinding %s binds %s %s, want ClusterRole %s", claim, want.name, rb.RoleRef.Kind, rb.RoleRef.Name, want.clusterRole)
					case len(rb.Subjects) != 1 || rb.Subjects[0].Kind != "Group" || rb.Subjects[0].Name != group(want.role):
						t.Errorf("%s: RoleBinding %s binds %+v, want the one Group %s", claim, want.name, rb.Subjects, group(want.role))
					}
				}

				bound := []string{group("editor"), group("owner")}
				for _, g := range bound {
					if slices.Contains(anyOf, g) == grantsOnly || slices.Contains(shared, g) == grantsOnly {
						t.Errorf("%s: the Backend's anyOf names it %v and the shared impersonator %v; groupGrantsOnly is %v",
							g, slices.Contains(anyOf, g), slices.Contains(shared, g), grantsOnly)
					}
				}
				if slices.Contains(anyOf, group("viewer")) || slices.Contains(shared, group("viewer")) {
					t.Errorf("%s: the shared allowlist names %s, which only the claim's own objects may", claim, group("viewer"))
				}
				if viewers {
					bound = append(bound, group("viewer"))
				}

				docs := readDocs(t, c)
				grant := find(docs, "GroupGrant", "project-"+claim)
				role := find(docs, "ClusterRole", "seabank-authenticator-impersonator-project-"+claim)
				if (grant == nil) != (role == nil) {
					t.Errorf("%s: renders GroupGrant %v and impersonator ClusterRole %v, want both or neither", claim, grant != nil, role != nil)
					continue
				}
				if grant == nil {
					continue
				}
				if got := strs(field(grant, "spec", "groups")); !slices.Equal(got, bound) {
					t.Errorf("%s: GroupGrant project-%s grants %v, want %v", claim, claim, got, bound)
				}
				for _, r := range role["rules"].([]any) {
					rn := strs(field(r, "resourceNames"))
					switch res := strs(field(r, "resources")); {
					case slices.Contains(res, "groups") && !slices.Equal(rn, bound):
						t.Errorf("%s: the impersonator role's groups are %v, want %v", claim, rn, bound)
					case slices.Contains(res, "users") && cluster == editorSampleCluster && claim == editorSampleClaim:
						sawEditorUser = true
						if u := names.user(editorSampleUsername, editorSampleEmail); !slices.Contains(rn, u) {
							t.Errorf("%s: the impersonator role's users are %v, without its editor %s", claim, rn, u)
						}
					}
				}
			}
		})
	}
	if !sawEditorUser {
		t.Errorf("%s on %s renders no impersonator role, so its editor's user is unchecked", editorSampleClaim, editorSampleCluster)
	}
}

// shimGroups are the groups an AuthorizationPolicy's rules admit: the values
// of each rule's when condition on request.auth.claims[groups].
func shimGroups(ap map[string]any) []string {
	var groups []string
	rules, _ := field(ap, "spec", "rules").([]any)
	for _, r := range rules {
		whens, _ := field(r, "when").([]any)
		for _, w := range whens {
			if field(w, "key") == "request.auth.claims[groups]" {
				groups = append(groups, strs(field(w, "values"))...)
			}
		}
	}
	return groups
}

// TestClaimShimAdmitsEditors checks, in the committed tree, every claim on a
// cluster that serves claimed atespaces: the AuthorizationPolicy
// project-<claim> in substrate-shim admits the claim's owner and editor
// groups and /platform/owners, and not its viewer group. Editors are the
// atespace's owners in effect, as their edit runs pods as ate-client
// (AteGateway.#Claimed, components/substrate-shim.cue).
func TestClaimShimAdmitsEditors(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "project-*"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, c := range dirs {
		claim := strings.TrimPrefix(filepath.Base(c), "project-")
		cluster := filepath.Base(filepath.Dir(filepath.Dir(c)))
		ap := find(readDocs(t, c), "AuthorizationPolicy", "project-"+claim)
		if ap == nil || field(ap, "metadata", "namespace") != "substrate-shim" {
			continue
		}
		checked++
		got := shimGroups(ap)
		group := func(role string) string { return "/projects/" + claim + "/roles/" + role }
		for _, g := range []string{group("owner"), group("editor"), "/platform/owners"} {
			if !slices.Contains(got, g) {
				t.Errorf("%s/%s: the shim's policy admits %v, without %s", cluster, claim, got, g)
			}
		}
		if slices.Contains(got, group("viewer")) {
			t.Errorf("%s/%s: the shim's policy admits the viewer group", cluster, claim)
		}
	}
	if checked == 0 {
		t.Error("no claim's AuthorizationPolicy in substrate-shim was found")
	}
}

// editorFixturePeople are the test claim's members, in the people collection,
// so each is a person on the claim's cluster.
const editorFixturePeople = `package people

people: "eb-owner@example.internal": {firstName: "Test", lastName: "Owner"}
people: "eb-editor@example.internal": {firstName: "Test", lastName: "Editor"}
people: "eb-viewer@example.internal": {firstName: "Test", lastName: "Viewer"}
`

// editorFixtureClaim is a claim on tidepool, which keeps the shared allowlist
// (no holosAuthenticator.groupGrantsOnly), with an owner, an editor and a
// viewer, and ownerAccess as given, or the default where it is empty.
func editorFixtureClaim(ownerAccess string) string {
	field := ""
	if ownerAccess != "" {
		field = `ownerAccess: "` + ownerAccess + `"`
	}
	return `package projects

projects: "editor-binding-test": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
	owners: "eb-owner@example.internal": _
	editors: "eb-editor@example.internal": _
	viewers: "eb-viewer@example.internal": _
	` + field + `
}
`
}

// TestClaimEditorFixture renders, in a copy of the module, a claim on tidepool
// with an owner, an editor and a viewer: the claim's RoleBinding
// <claim>-editors binds the editor group to edit, or to view where the claim's
// ownerAccess is view, and the shared seabank-authenticator's impersonator
// ClusterRole and Backend, which tidepool keeps without groupGrantsOnly, name
// the editor's user (oidc:eb-editor, or oidc:eb-editor@example.internal from
// 0.25.0, oidcNames) and the editor group, and neither the
// viewer's user nor the viewer group.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestClaimEditorFixture(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	const claim, cluster = "editor-binding-test", "tidepool"
	if pinFlag(t, cluster, "holosAuthenticator", "groupGrantsOnly") {
		t.Fatalf("%s pins groupGrantsOnly, so it has no shared allowlist to check", cluster)
	}
	for _, tc := range []struct{ ownerAccess, owner, editor string }{
		{"", "admin", "edit"},
		{"edit", "edit", "edit"},
		{"view", "view", "view"},
	} {
		t.Run("ownerAccess="+tc.owner, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "editor-binding-test.cue"): editorFixtureClaim(tc.ownerAccess),
				testPeopleFile: editorFixturePeople,
			})
			for _, args := range [][]string{
				{"cue", "vet", "."},
				{"holos", "render", "component", "./components/project",
					"-t", "project=" + claim, "-t", "clusterName=" + cluster,
					"-t", "holos_component_name=project-" + claim, "--write-to", "rendered"},
				{"holos", "render", "component", "./components/holos-authenticator",
					"-t", "clusterName=" + cluster,
					"-t", "holos_component_name=seabank-authenticator", "--write-to", "rendered"},
			} {
				if got, err := run(dir, args...); err != nil {
					t.Fatalf("%s: %v:\n%s", strings.Join(args[:min(len(args), 4)], " "), err, got)
				}
			}
			base := filepath.Join(dir, "rendered", "clusters", cluster, "components")

			docs := readDocs(t, filepath.Join(base, "project-"+claim))
			for role, want := range map[string]string{"owners": tc.owner, "editors": tc.editor} {
				rb := find(docs, "RoleBinding", claim+"-"+role)
				if got := field(rb, "roleRef", "name"); got != want {
					t.Errorf("RoleBinding %s-%s binds %v, want %s", claim, role, got, want)
				}
			}

			authDir := filepath.Join(base, "seabank-authenticator")
			names := renderOIDCNames(t, authDir)
			auth := readDocs(t, authDir)
			var users, groups []string
			for _, r := range find(auth, "ClusterRole", "seabank-authenticator-impersonator")["rules"].([]any) {
				switch res := strs(field(r, "resources")); {
				case slices.Contains(res, "users"):
					users = strs(field(r, "resourceNames"))
				case slices.Contains(res, "groups"):
					groups = strs(field(r, "resourceNames"))
				}
			}
			anyOf := strs(field(find(auth, "Backend", "kubernetes"), "spec", "groupMapping", "anyOf"))
			for _, who := range []string{"eb-owner", "eb-editor"} {
				if u := names.user(who, who+"@example.internal"); !slices.Contains(users, u) {
					t.Errorf("the shared impersonator's users %v lack %s", users, u)
				}
			}
			if u := names.user("eb-viewer", "eb-viewer@example.internal"); slices.Contains(users, u) {
				t.Errorf("the shared impersonator's users %v name the viewer", users)
			}
			for _, role := range []string{"owner", "editor"} {
				g := names.group("/projects/" + claim + "/roles/" + role)
				if !slices.Contains(groups, g) || !slices.Contains(anyOf, g) {
					t.Errorf("%s: in the impersonator's groups %v, in the Backend's anyOf %v; want both", g, slices.Contains(groups, g), slices.Contains(anyOf, g))
				}
			}
			viewer := names.group("/projects/" + claim + "/roles/viewer")
			if slices.Contains(groups, viewer) || slices.Contains(anyOf, viewer) {
				t.Errorf("%s is on the shared allowlist", viewer)
			}
		})
	}
}
