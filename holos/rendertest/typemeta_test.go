package rendertest

import (
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestObjectsAreTyped checks that each object of the committed render says what
// it is: its apiVersion, its kind and its name. A kind whose CUE schema sets no
// apiVersion renders without one (cue.mod/usr/k8s.io/api), and Argo CD then
// cannot compare the Application that holds the object, or sync any of it.
func TestObjectsAreTyped(t *testing.T) {
	root := filepath.Join("..", "deploy", "clusters")
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
			return err
		}
		files++
		for _, o := range decodeAll(t, path) {
			name := tstr(meta(o)["name"])
			if tstr(o["apiVersion"]) == "" || tstr(o["kind"]) == "" || name == "" {
				t.Errorf("%s: apiVersion %q, kind %q, name %q", path, o["apiVersion"], o["kind"], name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatalf("%s has no manifest", root)
	}
}
