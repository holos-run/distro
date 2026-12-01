package rendertest

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The placeholder claim (#ClaimPlaceholder, collections.cue): its name, its
// owner's username and email, and the domain no realm user has.
const (
	placeholderName     = "app-placeholder"
	placeholderUsername = "placeholder-creator"
	placeholderEmail    = "creator@placeholder.invalid"
	placeholderDomain   = "placeholder.invalid"
)

// placeholderStrings are the strings only the placeholder's render may hold.
var placeholderStrings = []string{placeholderName, placeholderUsername, placeholderDomain}

// TestClaimPlaceholderNotDeployed checks that no cluster's deploy/ tree holds
// the placeholder claim, or anything of it: the registry has no entry for it,
// and only TestClaimPlaceholder renders it.
func TestClaimPlaceholderNotDeployed(t *testing.T) {
	err := filepath.WalkDir(filepath.Join("..", "deploy"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		for _, s := range placeholderStrings {
			if strings.Contains(path, s) {
				t.Errorf("%s: the path holds the placeholder's %q", path, s)
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, s := range placeholderStrings {
			if strings.Contains(string(data), s) {
				t.Errorf("%s holds the placeholder's %q", path, s)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// renderPlaceholder renders the project component with -t placeholder=true on
// cluster in a copy of the module, and returns the platform's directory and
// the claim's own directory.
func renderPlaceholder(t *testing.T, dir, cluster string) (platform, own string) {
	t.Helper()
	args := []string{"holos", "render", "component", "./components/project",
		"-t", "placeholder=true", "-t", "clusterName=" + cluster,
		"-t", "holos_component_name=project-" + placeholderName, "--write-to", "rendered"}
	if out, err := run(dir, args...); err != nil {
		t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
	}
	base := filepath.Join(dir, "rendered", "clusters", cluster)
	return filepath.Join(base, "components", "project-"+placeholderName), filepath.Join(base, "projects", placeholderName)
}

// realData are what a real claim's render could hold and the placeholder's
// must not: every claim's name and every person's and site owner's email, as
// whole words, and every person's and site owner's username where a render
// puts a username, since a username such as admin is also a word of the
// render's own.
func realData(t *testing.T, dir string) []*regexp.Regexp {
	t.Helper()
	out, err := run(dir, "cue", "export", ".", "--out", "json", "-e", `{
	claims: [for N, _ in projects {N}]
	emails: [for E, _ in people {E}]
	usernames: [for _, P in people {P.username}]
	owners: [for _, C in clusters for E, _ in C.site.owners {E}]
	ownerNames: [for _, C in clusters for _, O in C.site.owners {O.username}]
}`)
	if err != nil {
		t.Fatalf("cue export: %v:\n%s", err, out)
	}
	var d struct{ Claims, Emails, Usernames, Owners, OwnerNames []string }
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if len(d.Claims) == 0 || len(d.Emails) == 0 || len(d.Owners) == 0 || len(d.OwnerNames) == 0 {
		t.Fatalf("no claims, people or owners in %s", out)
	}
	var res []*regexp.Regexp
	for _, l := range [][]string{d.Claims, d.Emails, d.Owners} {
		for _, s := range l {
			res = append(res, regexp.MustCompile(`(^|[^-.@a-z0-9])`+regexp.QuoteMeta(s)+`($|[^-.@a-z0-9])`))
		}
	}
	for _, l := range [][]string{d.Usernames, d.OwnerNames} {
		for _, s := range l {
			res = append(res, regexp.MustCompile(`(oidc:|seabank-user-|username: |user-)`+regexp.QuoteMeta(s)+`($|[^-.@a-z0-9])`))
		}
	}
	return res
}

// TestClaimPlaceholder renders the placeholder claim's objects on marina, where
// a claim opts in to the Machines API, and checks:
//
//   - every object holds the placeholder's name, and
//     the owner's username and email are where an owner's are: the owner
//     group's membership, the impersonator's ClusterRole, the claim's User and
//     its password Secret in the claim's ReferenceGrant, and the ConfigMap;
//   - no real claim's name, and no person's or site owner's email, is
//     anywhere in it as a whole word, nor their username where a render puts
//     one (realData);
//   - with the placeholder's name, username and email replaced by hello-app's,
//     marina's committed render of project-hello-app holds every object the
//     placeholder renders, the same, but for the objects that list members,
//     since hello-app's owner is the site's owner and it has an editor and a
//     viewer: so the placeholder's strings are wherever a real claim's are.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestClaimPlaceholder(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	dir := module(t, nil)
	platform, own := renderPlaceholder(t, dir, "marina")

	objects := decodeAll(t, platform)
	ownObjects := decodeAll(t, own)
	for _, o := range append(append([]map[string]any{}, objects...), ownObjects...) {
		md, _ := o["metadata"].(map[string]any)
		b, _ := json.Marshal(o)
		if !strings.Contains(string(b), placeholderName) {
			t.Errorf("%s %v: no %s in it", o["kind"], md["name"], placeholderName)
		}
	}

	// The owner, where an owner is.
	find := func(objs []map[string]any, kind, name string) string {
		for _, o := range objs {
			if o["kind"] == kind && o["metadata"].(map[string]any)["name"] == name {
				b, _ := json.Marshal(o)
				return string(b)
			}
		}
		t.Errorf("no %s %s in the placeholder's render", kind, name)
		return ""
	}
	for _, w := range []struct{ kind, name, want string }{
		{"GroupMembership", placeholderName + "-roles-owner", `"email":"` + placeholderEmail + `"`},
		{"ClusterRole", "seabank-authenticator-impersonator-project-" + placeholderName, `"oidc:` + placeholderUsername + `"`},
		{"User", placeholderUsername, `"email":"` + placeholderEmail + `"`},
		{"ReferenceGrant", "project-" + placeholderName, `"name":"seabank-user-` + placeholderUsername + `"`},
		{"GroupGrant", "project-" + placeholderName, `"/projects/` + placeholderName + `/roles/owner"`},
	} {
		if got := find(objects, w.kind, w.name); !strings.Contains(got, w.want) {
			t.Errorf("%s %s: %s, want %s in it", w.kind, w.name, got, w.want)
		}
	}
	if got := find(ownObjects, "ConfigMap", "project"); !strings.Contains(got, `"owners":"`+placeholderEmail+`"`) {
		t.Errorf("ConfigMap project: %s, want the owner %s", got, placeholderEmail)
	}

	// Nothing of a real claim's.
	text := map[string]string{}
	for _, d := range []string{platform, own} {
		files, err := filepath.Glob(filepath.Join(d, "*.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			text[f] = string(data)
		}
	}
	for _, re := range realData(t, dir) {
		for f, data := range text {
			if m := re.FindString(data); m != "" {
				t.Errorf("%s holds %q, a real claim's, person's or site owner's", filepath.Base(f), m)
			}
		}
	}

	// The placeholder's strings are where hello-app's are.
	const real, realOwner, realOwnerEmail = "hello-app", "jeff", "jeff@bank.internal"
	members := map[string]bool{
		"groupmembership-" + real + "-roles-owner.yaml":                            true,
		"clusterrole-seabank-authenticator-impersonator-project-" + real + ".yaml": true,
		"referencegrant-project-" + real + ".yaml":                                 true,
		"user-" + realOwner + ".yaml":                                              true,
	}
	committed := filepath.Join("..", "deploy", "clusters", "marina", "components", "project-"+real)
	replacer := strings.NewReplacer(placeholderName, real, placeholderEmail, realOwnerEmail, placeholderUsername, realOwner)
	files, err := filepath.Glob(filepath.Join(platform, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var compared []string
	for _, f := range files {
		name := replacer.Replace(filepath.Base(f))
		if members[name] {
			continue
		}
		want, err := os.ReadFile(filepath.Join(committed, name))
		if err != nil {
			t.Errorf("%s: hello-app has no %s: %v", filepath.Base(f), name, err)
			continue
		}
		got := replacer.Replace(text[f])
		if got != string(want) {
			t.Errorf("%s differs from hello-app's %s:\n--- placeholder, as hello-app\n%s\n--- hello-app\n%s", filepath.Base(f), name, got, want)
		}
		compared = append(compared, name)
	}
	sort.Strings(compared)
	if len(compared) < 40 {
		t.Errorf("compared only %d objects with hello-app's: %v", len(compared), compared)
	}
}

// TestClaimPlaceholderReserved checks that no claim of the collection can be
// the placeholder: a claim named app-placeholder fails the render of its
// component (Projects.#Unreserved, components/project.cue), and a claim that
// names a member in the placeholder's domain fails cue vet with a sentence
// that says why (claimMembers, collections.cue).
//
// It runs only with RENDERTEST_TOOLS=1.
func TestClaimPlaceholderReserved(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)

	t.Run("name", func(t *testing.T) {
		dir := module(t, map[string]string{
			filepath.Join("projects", "reserved-name-test.cue"): reservedClaim(placeholderName),
			testPeopleFile: testPerson("reserved-owner@bank.internal"),
		})
		out, err := run(dir, "holos", "render", "component", "./components/project",
			"-t", "project="+placeholderName, "-t", "clusterName=marina", "--write-to", "rendered")
		message := fmt.Sprintf(`invalid value %q (out of bound !=%q)`, placeholderName, placeholderName)
		if err == nil || !strings.Contains(out, message) {
			t.Errorf("claim %s: err %v, want it refused with %q:\n%s", placeholderName, err, message, out)
		}
	})

	t.Run("member", func(t *testing.T) {
		const email = "someone@" + placeholderDomain
		dir := module(t, map[string]string{
			filepath.Join("projects", "reserved-name-test.cue"): `package projects

projects: "placeholder-member-test": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "` + email + `": _
}
`,
			testPeopleFile: testPerson(email),
		})
		out, err := run(dir, "cue", "vet", "./...")
		message := "claim placeholder-member-test names " + email + " as owner, whose domain " + placeholderDomain + " is the placeholder claim's"
		if err == nil || !strings.Contains(out, message) {
			t.Errorf("a member in %s: err %v, want cue vet to fail with %q:\n%s", placeholderDomain, err, message, out)
		}
	})
}
