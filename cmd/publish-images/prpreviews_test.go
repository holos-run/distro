package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPRPreviewsVersion(t *testing.T) {
	for _, v := range []string{"0.2.0", "1.20.3"} {
		if err := checkPRPreviewsVersion(v); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	for _, v := range []string{"", "v0.2.0", "0.2", "0.2.0-rc.1"} {
		if err := checkPRPreviewsVersion(v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	b, err := os.ReadFile(filepath.Join("..", "..", "images", "pr-previews", "VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkPRPreviewsVersion(strings.TrimSpace(string(b))); err != nil {
		t.Errorf("the committed VERSION: %v", err)
	}
}

// TestPreparePRPreviews checks the source against a repository of its own:
// the requested version must be VERSION's, and the module committed.
func TestPreparePRPreviews(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	// Outside Actions there is no ref to check; in CI's own run there is.
	t.Setenv("GITHUB_ACTIONS", "")
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	dir := filepath.Join(root, prPreviewsDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "VERSION"), []byte("0.2.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")

	ctx := context.Background()
	x := &executor{stderr: &bytes.Buffer{}}
	b, err := preparePRPreviews(ctx, x, &options{prPreviewsRoot: root, prPreviewsVersion: "0.2.0"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Version != "0.2.0" || len(b.SHA) != 40 || b.Repository != root {
		t.Errorf("build = %+v", b)
	}
	if _, err := preparePRPreviews(ctx, x, &options{prPreviewsRoot: root, prPreviewsVersion: "0.3.0"}); err == nil || !strings.Contains(err.Error(), "VERSION") {
		t.Errorf("another version: error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := preparePRPreviews(ctx, x, &options{prPreviewsRoot: root, prPreviewsVersion: "0.2.0"}); err == nil || !strings.Contains(err.Error(), "not committed") {
		t.Errorf("a change not committed: error = %v", err)
	}
}
