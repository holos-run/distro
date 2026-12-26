package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// notOnExample are the components of the foundation (foundation/foundation.cue)
// that the example cluster does not take, since each serves projects that are
// made in the console, which it does not have.
var notOnExample = []string{
	"telemetry-reader",
	"opentelemetry-gateway",
	"prometheus-projects",
	"perses",
	"console-project-root",
}

// TestExampleClusterTakesTheFoundation checks that the example cluster renders
// each component of the foundation but notOnExample, so that a test of the
// foundation that reads its render does not pass for a component that is gone.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestExampleClusterTakesTheFoundation(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue on PATH", toolsVar)
	}
	requireTools(t)
	out, err := run("..", "cue", "export", "./foundation", "--out", "json", "-e", "part")
	if err != nil {
		t.Fatalf("cue export ./foundation: %v:\n%s", err, out)
	}
	var parts map[string]struct {
		Components []string `json:"components"`
	}
	if err := json.Unmarshal([]byte(out), &parts); err != nil {
		t.Fatal(err)
	}
	// The brand names these two (Brand, brand.cue).
	branded := map[string]string{
		"holos-controller":    "seabank-controller",
		"holos-authenticator": "seabank-authenticator",
	}
	listed := map[string]bool{}
	for part, p := range parts {
		for _, c := range p.Components {
			listed[c] = true
			name := c
			if b, ok := branded[c]; ok {
				name = b
			}
			rendered := fileExists(filepath.Join("..", "deploy", "clusters", exampleCluster, "components", name))
			switch except := slices.Contains(notOnExample, c); {
			case !rendered && !except:
				t.Errorf("%s does not render %s, of the part %s: name it in clusters.cue", exampleCluster, c, part)
			case rendered && except:
				t.Errorf("%s renders %s: take it out of notOnExample", exampleCluster, c)
			}
		}
	}
	for _, c := range notOnExample {
		if !listed[c] {
			t.Errorf("%s is no component of the foundation: take it out of notOnExample", c)
		}
	}
}
