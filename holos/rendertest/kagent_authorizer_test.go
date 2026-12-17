package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestKagentSecondClaim checks the rule that a cluster runs kagent agents for a
// second claim only where its kagent pin carries the fork's authorizer
// (_secondClaim and Kagent.authorization, components/kagent.cue): a second
// claim with a Planboard binding on cartography, whose pin does not, fails the
// kagent component's render with the cluster and both claims in the message,
// and the same claim on marina, whose pin does, renders, with both claims in
// the authorizer's policy, each granted to its own owner and editor groups.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestKagentSecondClaim(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		cluster string
		fails   string
		policy  []string
	}{
		{
			cluster: "cartography",
			fails:   "cluster cartography runs kagent agents for 2 claims (sandbox-class-test, splunk), which needs kagent's authorizer",
		},
		{
			cluster: "marina",
			policy: []string{
				"choria:\n        - /projects/choria/roles/owner\n        - /projects/choria/roles/editor\n",
				"sandbox-class-test:\n        - /projects/sandbox-class-test/roles/owner\n        - /projects/sandbox-class-test/roles/editor\n",
				"adminGroups:\n      - /platform/owners\n",
			},
		},
	} {
		t.Run(tc.cluster, func(t *testing.T) {
			runtime := ""
			if tc.cluster == "marina" {
				// marina refuses a gVisor claim's agent pool (product-planboard).
				runtime = `runtime: sandboxClass: "microvm"`
			}
			dir := module(t, map[string]string{
				filepath.Join("projects", claimFile):   claim(tc.cluster, runtime),
				filepath.Join("bindings", bindingFile): binding,
				testPeopleFile:                         testPerson("sandbox-owner@bank.internal"),
			})
			log, err := run(dir, "holos", "render", "component", "./components/kagent",
				"-t", "clusterName="+tc.cluster, "-t", "holos_component_name=kagent", "--write-to", "rendered")
			if tc.fails != "" {
				if err == nil {
					t.Fatalf("render passed, want it to fail with %q", tc.fails)
				}
				if !strings.Contains(log, tc.fails) {
					t.Fatalf("render failed without %q:\n%s", tc.fails, log)
				}
				return
			}
			if err != nil {
				t.Fatalf("render: %v:\n%s", err, log)
			}
			data, err := os.ReadFile(filepath.Join(dir, "rendered", "clusters", tc.cluster, "components", "kagent", "configmap-kagent-authorization.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			policy := string(data)
			if policy == "" {
				t.Fatalf("no ConfigMap kagent-authorization in the render")
			}
			for _, want := range tc.policy {
				if !strings.Contains(policy, want) {
					t.Errorf("kagent-authorization lacks %q:\n%s", want, policy)
				}
			}
		})
	}
}
