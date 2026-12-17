package rendertest

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestConsoleAgentVendorChecksums checks that each vendored
// console-agent-rgd.yaml in components/console-agent/vendor/<version>/ has
// the sha256 that console-agent.cue lists for it, the one vendor.sh printed
// when it downloaded the release's asset, and that console-agent.cue lists
// no version that is not vendored. So a hand edit of the vendored
// definition, which the component installs unmodified, fails here.
func TestConsoleAgentVendorChecksums(t *testing.T) {
	component := filepath.Join("..", "components", "console-agent")
	data, err := os.ReadFile(filepath.Join(component, "console-agent.cue"))
	if err != nil {
		t.Fatal(err)
	}
	entry := regexp.MustCompile(`^//\t([0-9]+\.[0-9]+\.[0-9]+)/console-agent-rgd\.yaml sha256:([0-9a-f]{64})$`)
	listed := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		if m := entry.FindStringSubmatch(line); m != nil {
			listed[m[1]] = m[2]
		}
	}

	dirs, err := filepath.Glob(filepath.Join(component, "vendor", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no vendored release")
	}
	for _, dir := range dirs {
		v := filepath.Base(dir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() != "console-agent-rgd.yaml" {
				t.Errorf("vendor/%s/%s: vendor.sh vendors console-agent-rgd.yaml alone", v, e.Name())
			}
		}
		want, ok := listed[v]
		if !ok {
			t.Errorf("vendor/%s: console-agent.cue lists no sha256 for it", v)
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "console-agent-rgd.yaml"))
		if err != nil {
			t.Error(err)
			continue
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("vendor/%s/console-agent-rgd.yaml: sha256:%s, console-agent.cue lists sha256:%s", v, got, want)
		}
	}
	for v := range listed {
		if _, err := os.Stat(filepath.Join(component, "vendor", v)); err != nil {
			t.Errorf("console-agent.cue lists a sha256 for %s, which is not vendored", v)
		}
	}
}
