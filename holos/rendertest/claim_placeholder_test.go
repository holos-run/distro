package rendertest

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The placeholder claim (#ClaimPlaceholder, collections.cue): its name, its
// owner's username and email, and the domain no realm user has.
const (
	placeholderName     = "app-placeholder"
	placeholderUsername = "placeholder-creator"
	placeholderEmail    = "creator@placeholder.invalid"
	placeholderDomain   = "placeholder.invalid"
)

// nameWord matches s as a whole name: not inside a longer name, such as
// my-app-placeholder, though a dot, as in a hostname, or a sentence's full stop
// may follow it.
func nameWord(s string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^-a-z0-9])` + regexp.QuoteMeta(s) + `($|[^-a-z0-9])`)
}

// emailWord matches s as a whole email or domain: not inside a longer one,
// though a sentence's full stop may follow it. A domain matches its
// subdomains too, since a dot or an @ may come before it.
func emailWord(s string) *regexp.Regexp {
	return regexp.MustCompile(`(^|[^-a-z0-9_+])` + regexp.QuoteMeta(s) + `($|[^-a-z0-9.@]|\.($|[^a-z0-9]))`)
}

// placeholderWords match the strings only the placeholder's render may hold:
// its name and its owner's username as names, and its domain, with any
// subdomain, as a domain.
var placeholderWords = []*regexp.Regexp{nameWord(placeholderName), nameWord(placeholderUsername), emailWord(placeholderDomain)}

// TestPlaceholderWords checks the matchers: a claim whose name holds the
// placeholder's is not the placeholder, and a sentence's full stop or a
// hostname's dot after a word, or a subdomain before the domain, still
// matches.
func TestPlaceholderWords(t *testing.T) {
	for _, tc := range []struct {
		re   *regexp.Regexp
		text string
		want bool
	}{
		{nameWord(placeholderName), "name: my-app-placeholder", false},
		{nameWord(placeholderName), "name: app-placeholder-two", false},
		{nameWord(placeholderName), "name: app-placeholder", true},
		{nameWord(placeholderName), "host: web.app-placeholder.marina.bank.internal", true},
		{nameWord(placeholderName), "claim app-placeholder.", true},
		{emailWord("jeff@bank.internal"), "ask the owners: jeff@bank.internal.", true},
		{emailWord("jeff@bank.internal"), "ask the owners: jeff@bank.internal.com", false},
		{emailWord("jeff@bank.internal"), "ajeff@bank.internal", false},
		{emailWord(placeholderDomain), "someone@sub.placeholder.invalid", true},
		{emailWord(placeholderDomain), "creator@placeholder.invalid", true},
		{emailWord(placeholderDomain), "creator@notplaceholder.invalid", false},
	} {
		if got := tc.re.MatchString(tc.text); got != tc.want {
			t.Errorf("%s on %q: %v, want %v", tc.re, tc.text, got, tc.want)
		}
	}
}

// TestClaimPlaceholderNotDeployed checks that no cluster's deploy/ tree holds
// the placeholder claim, or anything of it: the registry has no entry for it,
// and only TestClaimPlaceholder renders it.
func TestClaimPlaceholderNotDeployed(t *testing.T) {
	err := filepath.WalkDir(filepath.Join("..", "deploy"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		// Every word the matchers find holds "placeholder"; most files do not.
		if !strings.Contains(path, "placeholder") && !strings.Contains(string(data), "placeholder") {
			return nil
		}
		for _, re := range placeholderWords {
			if m := re.FindString(path); m != "" {
				t.Errorf("%s: the path holds the placeholder's %q", path, m)
			}
			if m := re.FindString(string(data)); m != "" {
				t.Errorf("%s holds the placeholder's %q", path, m)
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
// must not: every claim's name as a whole name, every person's email as a
// whole email, and every person's username where a render puts a username,
// since a username such as admin is also a word of the render's own. The
// site's owners are left out: they are cluster data, the same for every claim
// on the cluster, such as the ask on a claim's quota, which names them.
func realData(t *testing.T, dir string) []*regexp.Regexp {
	t.Helper()
	out, err := run(dir, "cue", "export", ".", "--out", "json", "-e", `{
	let OWNERS = {for _, C in clusters for E, _ in C.site.owners {(E): true}}
	claims: [for N, _ in projects {N}]
	emails: [for E, _ in people if OWNERS[E] == _|_ {E}]
	usernames: [for E, P in people if OWNERS[E] == _|_ {P.username}]
}`)
	if err != nil {
		t.Fatalf("cue export: %v:\n%s", err, out)
	}
	var d struct{ Claims, Emails, Usernames []string }
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if len(d.Claims) == 0 || len(d.Emails) == 0 || len(d.Usernames) == 0 {
		t.Fatalf("no claims or people in %s", out)
	}
	var res []*regexp.Regexp
	for _, s := range d.Claims {
		res = append(res, nameWord(s))
	}
	for _, s := range d.Emails {
		res = append(res, emailWord(s))
	}
	for _, s := range d.Usernames {
		res = append(res, regexp.MustCompile(`(oidc:|seabank-user-|username: |user-)`+regexp.QuoteMeta(s)+`($|[^-a-z0-9])`))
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
//   - no real claim's name, and no person's email, is anywhere in it as a
//     whole word, nor their username where a render puts one (realData); the
//     site's owners are cluster data, and may be;
//   - with the placeholder's name, username and email replaced by hello-app's,
//     marina's committed render of project-hello-app holds every object the
//     placeholder renders, the same, but for the objects that list members,
//     since hello-app's owner is the site's owner and it has an editor and a
//     viewer: so the placeholder's strings are wherever a real claim's are;
//   - the same of the ConfigMap project in the claim's own directory, but for
//     its owners, editors and viewers, which are members. hello-app has no
//     manifests of its own, so the ConfigMap is all its directory holds.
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
		{"GroupGrant", "project-" + placeholderName, `"/projects/` + placeholderName + `/roles/editor"`},
		{"RoleBinding", placeholderName + "-editors", `"name":"/projects/` + placeholderName + `/roles/editor"`},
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
	// The cluster's source repository is cluster data too, the same for
	// every claim, and its URL may hold a claim's name as a word, as
	// https://github.com/holos-run/distro.git holds the claim holos-run's.
	out, err := run(dir, "cue", "export", ".", "-e", "clusters.marina.source.repoURL", "--out", "json")
	if err != nil {
		t.Fatalf("cue export the source repository: %v:\n%s", err, out)
	}
	var repoURL string
	if err := json.Unmarshal([]byte(out), &repoURL); err != nil || repoURL == "" {
		t.Fatalf("the source repository %q: %v", out, err)
	}
	for _, re := range realData(t, dir) {
		for f, data := range text {
			if m := re.FindString(strings.ReplaceAll(data, repoURL, "")); m != "" {
				t.Errorf("%s holds %q, a real claim's or person's", filepath.Base(f), m)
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
	if len(compared) != 47 {
		t.Errorf("compared %d objects with hello-app's, want 47: %v", len(compared), compared)
	}

	// The claim's own directory, but for its members.
	ownFiles, err := filepath.Glob(filepath.Join(own, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ownFiles) != 1 || filepath.Base(ownFiles[0]) != "configmap-project.yaml" {
		t.Fatalf("the placeholder's own directory holds %v, want the ConfigMap project alone", ownFiles)
	}
	var got, want map[string]any
	if err := yaml.Unmarshal([]byte(replacer.Replace(text[ownFiles[0]])), &got); err != nil {
		t.Fatal(err)
	}
	want = readYAMLMap(t, filepath.Join("..", "deploy", "clusters", "marina", "projects", real, "configmap-project.yaml"))
	for _, m := range []map[string]any{got, want} {
		for _, k := range []string{"owners", "editors", "viewers"} {
			delete(m["data"].(map[string]any), k)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the ConfigMap project, but for its members, differs from hello-app's:\n--- placeholder, as hello-app\n%v\n--- hello-app\n%v", got, want)
	}
}

// TestClaimPlaceholderReserved checks that no claim of the collection can be
// the placeholder: a claim named app-placeholder fails the render of its
// component (Projects.#Unreserved, components/project.cue), a claim that names
// a member in the placeholder's domain or under it fails cue vet with a
// sentence that says why (claimMembers, collections.cue), and one whose owner
// has the placeholder owner's username fails the render (Projects.#Person).
//
// It runs only with RENDERTEST_TOOLS=1.
func TestClaimPlaceholderReserved(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)

	t.Run("name", func(t *testing.T) {
		dir := module(t, map[string]string{
			filepath.Join("projects", "reserved-name-test.cue"): reservedClaim(placeholderName, "marina"),
			testPeopleFile: testPerson("reserved-owner@bank.internal"),
		})
		out, err := run(dir, "holos", "render", "component", "./components/project",
			"-t", "project="+placeholderName, "-t", "clusterName=marina", "--write-to", "rendered")
		message := fmt.Sprintf(`invalid value %q (out of bound !=%q)`, placeholderName, placeholderName)
		if err == nil || !strings.Contains(out, message) {
			t.Errorf("claim %s: err %v, want it refused with %q:\n%s", placeholderName, err, message, out)
		}
	})

	for _, email := range []string{"someone@" + placeholderDomain, "someone@sub." + placeholderDomain} {
		t.Run(email, func(t *testing.T) {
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
			message := "claim placeholder-member-test names " + email + " as owner, whose domain is the placeholder claim's, " + placeholderDomain + ", or under it"
			if err == nil || !strings.Contains(out, message) {
				t.Errorf("a member %s: err %v, want cue vet to fail with %q:\n%s", email, err, message, out)
			}
		})
	}

	t.Run("username", func(t *testing.T) {
		const email = placeholderUsername + "@bank.internal"
		dir := module(t, map[string]string{
			filepath.Join("projects", "reserved-name-test.cue"): `package projects

projects: "placeholder-username-test": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "` + email + `": _
}
`,
			testPeopleFile: testPerson(email),
		})
		out, err := run(dir, "holos", "render", "component", "./components/project",
			"-t", "project=placeholder-username-test", "-t", "clusterName=marina", "--write-to", "rendered")
		message := fmt.Sprintf(`invalid value %q (out of bound !=%q)`, placeholderUsername, placeholderUsername)
		if err == nil || !strings.Contains(out, message) {
			t.Errorf("an owner with the username %s: err %v, want it refused with %q:\n%s", placeholderUsername, err, message, out)
		}
	})
}

// TestClaimPlaceholderNeedsMachinesAPI checks that the placeholder, which opts
// in to the Machines API, refuses to render on a cluster that cannot run it,
// treasury, with claimMachinesAPI's sentence (#ClaimMachinesAPI,
// collections.cue).
//
// It runs only with RENDERTEST_TOOLS=1.
func TestClaimPlaceholderNeedsMachinesAPI(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	dir := module(t, nil)
	out, err := run(dir, "holos", "render", "component", "./components/project",
		"-t", "placeholder=true", "-t", "clusterName=treasury", "--write-to", "rendered")
	message := "claim " + placeholderName + " opts in to the Machines API, which needs ownerAccess admin and Substrate, the shim, machines-api and Quay on each of its clusters: cluster treasury does not take"
	if err == nil || !strings.Contains(out, message) {
		t.Errorf("the placeholder on treasury: err %v, want it refused with %q:\n%s", err, message, out)
	}
}
