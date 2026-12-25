package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"testing"
)

// TestCapabilitySpecHasNoEmptyList checks that the spec of a Capability never
// has an empty list of projects, of lists or of forms, in the two places that make one. An apply
// leaves such a list on the object with no owner. Once the capability becomes
// Open or on by default, the API server refuses each later apply, and Argo CD
// shows Synced (#CapabilitySpecOf).
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestCapabilitySpecHasNoEmptyList(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run cue", toolsVar)
	}
	clusters, err := os.ReadFile("../clusters.cue")
	if err != nil {
		t.Fatal(err)
	}
	// The list of the capabilities that marina offers with an object of their own, off
	// by default. It differs for some of them, so it has conditions, and the lists of
	// the other capabilities have none.
	limited := regexp.MustCompile(`projects: \["capability-lab", if .*\]\n\s*contact: "the platform team"`)
	if n := len(limited.FindAllString(string(clusters), -1)); n != 1 {
		t.Fatalf("clusters.cue limits marina's capabilities in %d places, want 1", n)
	}
	files := map[string]string{
		"clusters.cue": limited.ReplaceAllString(string(clusters), "$0\nenabledByDefault: false"),
		"capability_spec_case.cue": `package holos

clusters: marina: providers: holosAPI: capabilities: "spec-case": {
	access:           "Limited"
	enabledByDefault: false
	lists: []
	forms: []
	instructions:     "---\nname: spec-case\ndescription: A test.\n---\n"
}
`,
	}
	for _, tc := range []struct{ expr, id, projects string }{
		{"Capabilities.offered", "caches", "[capability-lab tax-assistant]"},
		{"HolosAPI.capabilities", "spec-case", "<nil>"},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, files), "cue", "export", "-t", "clusterName=marina", "-e", tc.expr, "./components", "--out", "json")
			var specs map[string]map[string]any
			if err == nil {
				err = json.Unmarshal([]byte(out), &specs)
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			spec := specs[tc.id]
			if spec["access"] != "Limited" || spec["enabledByDefault"] != false {
				t.Errorf("the spec does not say its access and its default: %v", spec)
			}
			if got := fmt.Sprint(spec["projects"]); got != tc.projects {
				t.Errorf("projects is %s, want %s", got, tc.projects)
			}
			for _, field := range []string{"enabledProjects", "lists", "forms"} {
				if got, ok := spec[field]; ok {
					t.Errorf("%s is %v, want none", field, got)
				}
			}
		})
	}
}
