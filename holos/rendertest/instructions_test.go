package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestInstructionsHeader checks that the header of each capability's
// instructions is YAML with the name and the description that the Holos API
// reads, and that the name is the directory's. The Holos API reports a
// capability with another header as not ready, and nothing in the render says
// so: a description with ": " in it is not YAML, unless it is quoted.
func TestInstructionsHeader(t *testing.T) {
	files, err := filepath.Glob("../*/SKILL.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no instructions found: %v", err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rest, ok := strings.CutPrefix(string(b), "---\n")
		header, _, closed := strings.Cut(rest, "\n---\n")
		if !ok || !closed {
			t.Errorf("%s has no header between two lines of ---", f)
			continue
		}
		var h struct{ Name, Description string }
		if err := yaml.Unmarshal([]byte(header), &h); err != nil {
			t.Errorf("the header of %s is not YAML: %v", f, err)
			continue
		}
		if dir := filepath.Base(filepath.Dir(f)); h.Name != dir || h.Description == "" {
			t.Errorf("the header of %s has the name %q and the description %q, want the name %s and a description", f, h.Name, h.Description, dir)
		}
	}
}
