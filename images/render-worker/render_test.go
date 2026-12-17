package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A commit's cmd/render, for the test: it starts a process that would
// outlive it, writes its pid, and prints its output.
const fakeRender = `package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
)

func main() {
	c := exec.Command("sleep", "300")
	c.Start()
	os.WriteFile(os.Getenv("PIDFILE"), []byte(strconv.Itoa(c.Process.Pid)), 0o644)
	fmt.Printf("{\"cluster\":%q,\"home\":%q}\n", os.Args[2], os.Getenv("GOPATH"))
}
`

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRenderIn(t *testing.T) {
	for _, tool := range []string{"git", "go", "sleep"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "cmd", "render"), 0o755)
	os.WriteFile(filepath.Join(src, "go.mod"), []byte("module example.com/distro\n\ngo 1.24\n"), 0o644)
	os.WriteFile(filepath.Join(src, "cmd", "render", "main.go"), []byte(fakeRender), 0o644)
	gitIn(t, src, "init", "-q", "-b", "main")
	gitIn(t, src, "add", "-A")
	gitIn(t, src, "commit", "-q", "-m", "c1")
	commit := gitIn(t, src, "rev-parse", "HEAD")

	reg := t.TempDir()
	os.MkdirAll(filepath.Join(reg, "marina-candidates-render"), 0o755)
	os.WriteFile(filepath.Join(reg, "marina-candidates-render", ".dockerconfigjson"), []byte("{}"), 0o600)
	ws := t.TempDir()
	pidfile := filepath.Join(t.TempDir(), "pid")
	t.Setenv("PIDFILE", pidfile)

	var stderr bytes.Buffer
	out, err := renderIn(context.Background(), Request{Cluster: "marina", Commit: commit}, src, ws, reg, "", &stderr)
	if err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	if !strings.Contains(string(out), `"cluster":"marina"`) || !strings.Contains(string(out), filepath.Join(ws, "go")) {
		t.Errorf("output %s: not the render's, or Go's caches are not in the workspace", out)
	}
	// The process the render left behind is gone with its group.
	data, _ := os.ReadFile(pidfile)
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		// A killed child of an exited parent may linger as a zombie of
		// the test's own process until reaped; check its state.
		if st, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat")); strings.Contains(string(st), ") Z ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("pid %d outlived the render", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// A workspace that is not new is refused, and so is a cluster with no
	// token.
	if _, err := renderIn(context.Background(), Request{Cluster: "marina", Commit: commit}, src, ws, reg, "", &stderr); err == nil {
		t.Error("a used workspace accepted")
	}
	if _, err := renderIn(context.Background(), Request{Cluster: "other", Commit: commit}, src, t.TempDir(), reg, "", &stderr); err == nil {
		t.Error("a cluster with no token accepted")
	}
}
