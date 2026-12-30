package rendertest

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reservedClaim is a claim named name on a cluster, which the test adds to a
// copy of the collection, never to the tree.
func reservedClaim(name, cluster string) string {
	return `package projects

projects: "` + name + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + cluster + `"
	owners: "reserved-owner@example.internal": _
}
`
}

// TestClaimReservedNames checks that a claim may not take a name an app would
// answer on beside the platform's services (Projects.reserved,
// components/project.cue): every key of IngressGateway.hosts, such as secrets,
// k8s, the platform authenticator's host, and api, the
// label of the example cluster's named API endpoint, api.estuary.example.internal, fail the
// render of the claim's component with the name in the message, as does a
// name reserved before, keycloak, and the namespaces of Temporal,
// temporal-system, and of the platform broker, holos-system. A name nothing
// else has renders.
//
// The render is holos's, not cue vet's: Projects.#Unreserved is folded into
// the project component's name, so only a render of the claim's component
// reports it. It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass
// does, for the same reasons.
func TestClaimReservedNames(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	for _, tc := range []struct {
		name    string
		cluster string // exampleCluster when empty
		fails   bool
	}{
		{name: "secrets", fails: true},
		{name: "hello", fails: true},
		{name: "start", fails: true},
		{name: "holos-api", fails: true},
		{name: "k8s", fails: true},
		{name: "api", fails: true},
		// api is reserved on every cluster, not only where the issuer is a
		// name under the ingress domain.
		{name: "api", cluster: "tidepool", fails: true},
		{name: "keycloak", fails: true},
		{name: "temporal-system", fails: true},
		{name: "holos-system", fails: true},
		{name: "reserved-name-test"},
	} {
		cluster := cmp.Or(tc.cluster, exampleCluster)
		t.Run(tc.name+"@"+cluster, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "reserved-name-test.cue"): reservedClaim(tc.name, cluster),
				testPeopleFile: testPerson("reserved-owner@example.internal"),
			})
			args := []string{"holos", "render", "component", "./components/project",
				"-t", "project=" + tc.name, "-t", "clusterName=" + cluster,
				"--write-to", t.TempDir()}
			out, err := run(dir, args...)
			message := `invalid value "` + tc.name + `" (out of bound !="` + tc.name + `")`
			switch {
			case tc.fails && err == nil:
				t.Errorf("claim %s rendered, want it refused with %q", tc.name, message)
			case tc.fails && !strings.Contains(out, message):
				t.Errorf("claim %s failed without %q:\n%s", tc.name, message, out)
			case !tc.fails && err != nil:
				t.Errorf("claim %s: %v:\n%s", tc.name, err, out)
			}
		})
	}
}

// TestClaimNamedAfterPerson checks that a claim named after a person's
// username, the name a newcomer reaches for first, is refused with a sentence
// that says why (claimNames, collections.cue): cue vet at the root, which
// render.sh runs before the render, and holos's render of the
// claim's component, which folds the entry into the claim's name ahead of
// Projects.#Unreserved. The person is in people/ and owns the claim, on
// tidepool, as a newcomer following README.md would be; the same claim under
// another name renders.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimReservedNames does.
func TestClaimNamedAfterPerson(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	const message = `claim rosa is named after a person: rosa is the username of rosa@example.com on cluster tidepool, and no claim may take a person's username on any cluster, since wherever a cluster runs Quay a claim's name is its Quay organization, which shares one namespace with Quay's users; name the claim for what it holds, such as rosa-app (projects/)`
	for _, tc := range []struct {
		name  string
		fails bool
	}{
		{name: "rosa", fails: true},
		{name: "rosa-app"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "reserved-name-test.cue"): `package projects

projects: "` + tc.name + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
	owners: "rosa@example.com": _
}
`,
				testPeopleFile: testPerson("rosa@example.com"),
			})
			for _, args := range [][]string{
				{"cue", "vet", "./..."},
				{"holos", "render", "component", "./components/project",
					"-t", "project=" + tc.name, "-t", "clusterName=tidepool",
					"--write-to", t.TempDir()},
			} {
				out, err := run(dir, args...)
				command := strings.Join(args[:min(len(args), 4)], " ")
				switch {
				case tc.fails && err == nil:
					t.Errorf("%s: passed, want it to fail with %q", command, message)
				case tc.fails && !strings.Contains(out, message):
					t.Errorf("%s: failed without %q:\n%s", command, message, out)
				case !tc.fails && err != nil:
					t.Errorf("%s: %v:\n%s", command, err, out)
				}
			}
		})
	}
}
