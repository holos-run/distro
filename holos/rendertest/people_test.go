package rendertest

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// testPeopleFile is the file of people a test's module adds, and testPerson
// its content: the one member the test's claim names, whom a claim may name
// only as a person (claimMembers, collections.cue). Each module has only its
// own claim's member, since a person on no cluster fails cue vet
// (personClusters, collections.cue).
var testPeopleFile = filepath.Join("people", "rendertest.cue")

func testPerson(email string) string {
	return `package people

people: "` + email + `": {
	firstName: "Test"
	lastName:  "Member"
}
`
}

// peopleClaim is a claim on treasury, by peopleTest, whose owner signs in with
// a generated password, and whose editor and viewer sign in through an
// upstream identity provider. peopleSelected is a person treasury has by their
// own selector, who also signs in through the provider, so keycloak-realm
// renders their User. The provider's alias, upstream, need not exist: nothing
// here signs in through it, and the render is all that is checked.
const (
	peopleTest = "people-test"

	peopleData = `package people

people: "pw.owner@example.org": {
	firstName: "Password"
	lastName:  "Owner"
}
people: "idp.editor@example.org": {
	firstName: "Upstream"
	lastName:  "Editor"
	identityProvider: alias: "upstream"
}
people: "idp.viewer@example.org": {
	firstName: "Upstream"
	lastName:  "Viewer"
	identityProvider: {alias: "upstream", userId: "0001", userName: "viewer"}
}
people: "idp.selected@example.org": {
	firstName: "Upstream"
	lastName:  "Selected"
	clusterSelector: matchLabels: "holos.run/cluster-name": "treasury"
	identityProvider: alias: "upstream"
}
`

	peopleClaimData = `package projects

projects: "` + peopleTest + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "treasury"
	owners: "pw.owner@example.org": _
	editors: "idp.editor@example.org": _
	viewers: "idp.viewer@example.org": _
}
`
)

// TestPeople checks that every password a person signs in with is generated
// in the cluster and reached only by name (Projects.accounts,
// components/project.cue), on treasury, in a copy of the module:
//
//   - A claim's member with a password has a User in the claim's namespace
//     whose passwordSecretRef names seabank-user-<username> in keycloak, which
//     keycloak-realm generates with a Password and an ExternalSecret, and the
//     claim's ReferenceGrant in keycloak names that Secret, and every Secret it
//     names is one of its members', never keycloak-admin's or another's.
//   - A person with an identity provider, a claim's member or a person the
//     cluster has by their own selector, has a User with identityProviderLink
//     and no passwordSecretRef, no Password or ExternalSecret, and no entry in
//     the grant.
//   - Every User carries the person's firstName and lastName.
//   - The realm import lists no user but the controller client's service
//     account, and its only placeholder is that client's secret.
//
// It then checks that a claim naming an email that is not in the people
// collection, nor a site owner's, fails cue vet with a sentence naming the
// claim, the role and the email (claimMembers, collections.cue).
//
// It runs only with RENDERTEST_TOOLS=1, as TestSiteData does and for the same
// reason.
func TestPeople(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue, holos, helm and kubectl on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)

	t.Run("generated passwords and identity providers", func(t *testing.T) {
		dir := module(t, map[string]string{
			filepath.Join("people", peopleTest+".cue"):   peopleData,
			filepath.Join("projects", peopleTest+".cue"): peopleClaimData,
		})
		out := "rendered"
		for _, args := range [][]string{
			{"cue", "vet", "."},
			{"holos", "render", "component", "./components/project",
				"-t", "project=" + peopleTest, "-t", "clusterName=treasury", "--write-to", out},
			{"holos", "render", "component", "./components/keycloak-realm",
				"-t", "clusterName=treasury", "-t", "holos_component_name=keycloak-realm", "--write-to", out},
		} {
			if o, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args[:min(len(args), 4)], " "), err, o)
			}
		}

		objects := decodeAll(t, filepath.Join(dir, out))
		find := func(kind, namespace, name string) map[string]any {
			for _, o := range objects {
				md, _ := o["metadata"].(map[string]any)
				if o["kind"] == kind && md["namespace"] == namespace && md["name"] == name {
					return o
				}
			}
			return nil
		}
		spec := func(o map[string]any) map[string]any {
			s, _ := o["spec"].(map[string]any)
			return s
		}

		// The member with a password.
		owner := find("User", peopleTest, "pw-owner")
		if owner == nil {
			t.Fatalf("no User %s/pw-owner", peopleTest)
		}
		ref, _ := spec(owner)["passwordSecretRef"].(map[string]any)
		if ref["namespace"] != "keycloak" || ref["name"] != "seabank-user-pw-owner" {
			t.Errorf("User %s/pw-owner: passwordSecretRef %v, want keycloak/seabank-user-pw-owner", peopleTest, ref)
		}
		if _, ok := spec(owner)["identityProviderLink"]; ok {
			t.Errorf("User %s/pw-owner: has identityProviderLink", peopleTest)
		}
		for _, kind := range []string{"Password", "ExternalSecret"} {
			if find(kind, "keycloak", "seabank-user-pw-owner") == nil {
				t.Errorf("no %s keycloak/seabank-user-pw-owner", kind)
			}
		}

		// The people with an identity provider.
		for _, u := range []struct{ namespace, name, alias, userID string }{
			{peopleTest, "idp-editor", "upstream", ""},
			{peopleTest, "idp-viewer", "upstream", "0001"},
			{"keycloak", "idp-selected", "upstream", ""},
		} {
			user := find("User", u.namespace, u.name)
			if user == nil {
				t.Errorf("no User %s/%s", u.namespace, u.name)
				continue
			}
			link, _ := spec(user)["identityProviderLink"].(map[string]any)
			if link["alias"] != u.alias || (u.userID != "" && link["userId"] != u.userID) {
				t.Errorf("User %s/%s: identityProviderLink %v, want alias %s", u.namespace, u.name, link, u.alias)
			}
			if _, ok := spec(user)["passwordSecretRef"]; ok {
				t.Errorf("User %s/%s: has passwordSecretRef", u.namespace, u.name)
			}
			for _, kind := range []string{"Password", "ExternalSecret"} {
				if find(kind, "keycloak", "seabank-user-"+u.name) != nil {
					t.Errorf("%s keycloak/seabank-user-%s: rendered for a person with an identity provider", kind, u.name)
				}
			}
		}

		// Every User carries a name.
		for _, o := range objects {
			if o["kind"] != "User" {
				continue
			}
			md, _ := o["metadata"].(map[string]any)
			if spec(o)["firstName"] == nil || spec(o)["lastName"] == nil {
				t.Errorf("User %v/%v: no firstName or lastName", md["namespace"], md["name"])
			}
		}

		// The grant names each password Secret of the claim's Users, and no
		// other.
		grant := find("ReferenceGrant", "keycloak", "project-"+peopleTest)
		if grant == nil {
			t.Fatalf("no ReferenceGrant keycloak/project-%s", peopleTest)
		}
		var secrets []string
		to, _ := spec(grant)["to"].([]any)
		for _, e := range to {
			entry, _ := e.(map[string]any)
			if entry["kind"] != "Secret" {
				continue
			}
			name, _ := entry["name"].(string)
			if entry["group"] != "" || name == "" {
				t.Errorf("ReferenceGrant project-%s: Secret entry %v, want group \"\" and a name", peopleTest, entry)
			}
			secrets = append(secrets, name)
		}
		sort.Strings(secrets)
		if want := []string{"seabank-user-pw-owner"}; strings.Join(secrets, ",") != strings.Join(want, ",") {
			t.Errorf("ReferenceGrant project-%s: names Secrets %v, want %v", peopleTest, secrets, want)
		}

		// The import lists no person.
		imp := find("KeycloakRealmImport", "keycloak", "default")
		if imp == nil {
			t.Fatal("no KeycloakRealmImport keycloak/default")
		}
		placeholders, _ := spec(imp)["placeholders"].(map[string]any)
		if len(placeholders) != 1 || placeholders["SVC_CONTROLLER_CLIENT_SECRET"] == nil {
			t.Errorf("KeycloakRealmImport: placeholders %v, want SVC_CONTROLLER_CLIENT_SECRET alone", keys(placeholders))
		}
		realm, _ := spec(imp)["realm"].(map[string]any)
		users, _ := realm["users"].([]any)
		for _, u := range users {
			user, _ := u.(map[string]any)
			if user["serviceAccountClientId"] == nil {
				t.Errorf("KeycloakRealmImport: lists user %v", user["username"])
			}
		}
	})

	t.Run("a claim naming an unknown email", func(t *testing.T) {
		dir := module(t, map[string]string{
			filepath.Join("projects", peopleTest+".cue"): `package projects

projects: "` + peopleTest + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "treasury"
	owners: "stranger@example.org": _
}
`,
		})
		const message = `claim ` + peopleTest + ` names stranger@example.org as owner, who is not in the people collection (people/) nor an owner of site garage`
		out, err := run(dir, "cue", "vet", "-c", ".")
		switch {
		case err == nil:
			t.Errorf("cue vet: passed, want it to fail with %q", message)
		case !strings.Contains(out, message):
			t.Errorf("cue vet: failed without %q:\n%s", message, out)
		}
	})
}

// decodeAll decodes every document of every YAML file under tree.
func decodeAll(t *testing.T, tree string) []map[string]any {
	t.Helper()
	var objects []map[string]any
	err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o map[string]any
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return err
			}
			if o != nil {
				objects = append(objects, o)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) == 0 {
		t.Fatalf("%s: the render wrote no object", tree)
	}
	return objects
}

// keys are a map's keys, sorted.
func keys(m map[string]any) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}
