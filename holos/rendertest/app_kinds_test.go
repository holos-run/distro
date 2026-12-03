package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAppKindsChecked evaluates AppKindsOK (components/app-kinds.cue) for
// every cluster the render has: each kind's checks pass there and no two
// kinds name one record kind. The machines-api and app-definition renders
// fold it in, so a failure fails them; this holds every other cluster to
// the same, tidepool among them.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestAppKindsChecked(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to evaluate the kinds' checks with cue on PATH", toolsVar)
	}
	requireTools(t)
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no rendered clusters: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		out, err := run("..", "cue", "eval", "-t", "clusterName="+cluster, "-e", "AppKindsOK", "./components")
		if err != nil || strings.TrimSpace(out) != "true" {
			t.Errorf("%s: AppKindsOK = %s %v", cluster, strings.TrimSpace(out), err)
		}
	}
}
