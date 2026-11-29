package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reservedClaim is a claim named name on marina, which the test adds to a
// copy of the collection, never to the tree.
func reservedClaim(name string) string {
	return `package projects

projects: "` + name + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "reserved-owner@bank.internal": _
}
`
}

// TestClaimReservedNames checks that a claim may not take a name an app would
// answer on beside the platform's services (Projects.reserved,
// components/project.cue): every key of IngressGateway.hosts, such as secrets
// and machines-api, k8s, the platform authenticator's host, and api, the
// label of marina's named API endpoint, api.marina.bank.internal, fail the
// render of the claim's component with the name in the message, as does a
// name reserved before, keycloak. A name nothing else has renders.
//
// The render is holos's, not cue vet's: Projects.#Unreserved is folded into
// the project component's name, so only a render of the claim's component
// reports it. It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass
// does, for the same reasons.
func TestClaimReservedNames(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		name  string
		fails bool
	}{
		{name: "secrets", fails: true},
		{name: "hello", fails: true},
		{name: "machines-api", fails: true},
		{name: "k8s", fails: true},
		{name: "api", fails: true},
		{name: "keycloak", fails: true},
		{name: "reserved-name-test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				filepath.Join("projects", "reserved-name-test.cue"): reservedClaim(tc.name),
				testPeopleFile: testPerson("reserved-owner@bank.internal"),
			})
			args := []string{"holos", "render", "component", "./components/project",
				"-t", "project=" + tc.name, "-t", "clusterName=marina",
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
