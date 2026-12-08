package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.temporal.io/sdk/temporal"
)

// fakeRun answers git and the two commands from a script, and records
// every call.
type fakeRun struct {
	calls   []string
	main    string   // origin/main's first-parent line, newest first
	promote [][]byte // promote's answers, in turn
	render  []byte
}

func (f *fakeRun) run(_ context.Context, dir string, env []string, stdin []byte, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case name == "git" && args[0] == "rev-list":
		return []byte(f.main), nil
	case name == "git":
		return nil, nil
	case name == "go":
		return f.render, nil
	default: // promote
		out := f.promote[0]
		f.promote = f.promote[1:]
		var r PromoteResult
		_ = json.Unmarshal(out, &r)
		if !r.Promoted {
			return out, errors.New("promote: exit status 1")
		}
		return out, nil
	}
}

func newActivities(t *testing.T, f *fakeRun) *Activities {
	dir := t.TempDir()
	for _, s := range []string{"marina-candidates-render", "marina-candidates-promote", "marina-trusted-promote"} {
		os.MkdirAll(filepath.Join(dir, "registry", s), 0o755)
		os.WriteFile(filepath.Join(dir, "registry", s, ".dockerconfigjson"), []byte("{}"), 0o600)
	}
	os.MkdirAll(filepath.Join(dir, "key"), 0o755)
	os.WriteFile(filepath.Join(dir, "key", "cosign.password"), []byte("pw\n"), 0o600)
	os.MkdirAll(filepath.Join(dir, "clone", ".git"), 0o755)
	return &Activities{Source: "https://example.invalid/distro", Clone: filepath.Join(dir, "clone"),
		Registry: filepath.Join(dir, "registry"), Key: filepath.Join(dir, "key"), PromoteBin: "promote", Run: f}
}

func TestRenderRefusesOffMain(t *testing.T) {
	f := &fakeRun{main: commitB + "\n" + commitC + "\n"}
	a := newActivities(t, f)
	_, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA})
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrNotOnMain {
		t.Fatalf("got %v", err)
	}
	for _, c := range f.calls {
		if strings.HasPrefix(c, "go ") || strings.Contains(c, "checkout") {
			t.Errorf("ran %q for a commit off main", c)
		}
	}
}

func TestRenderUnknownCluster(t *testing.T) {
	a := newActivities(t, &fakeRun{})
	_, err := a.Render(context.Background(), Request{Cluster: "shipyard", Commit: commitA})
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrUnknownCluster {
		t.Fatalf("got %v", err)
	}
}

func TestRenderStrict(t *testing.T) {
	good, _ := json.Marshal(candidate(commitA))
	f := &fakeRun{main: commitA + "\n", render: good}
	a := newActivities(t, f)
	c, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA})
	if err != nil || c.Revision != commitA {
		t.Fatalf("got %+v, %v", c, err)
	}
	// A field cmd/render has and the worker does not would be dropped on
	// the way to promote: refused.
	f.render = []byte(strings.Replace(string(good), `"cluster"`, `"extra":1,"cluster"`, 1))
	if _, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA}); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestPromoteRefusalIsResult(t *testing.T) {
	refused := passed(candidate(commitA))
	refused.Promoted = false
	refused.Gates[3] = Gate{Gate: "on-main", Passed: false, Detail: "not on main"}
	out, _ := json.Marshal(refused)
	f := &fakeRun{promote: [][]byte{out}}
	a := newActivities(t, f)
	r, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA), Invocation: "promote-marina/run"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.Failed(), ",") != "on-main" {
		t.Errorf("failed %v", r.Failed())
	}
}

func TestPromoteMainMoved(t *testing.T) {
	moved := passed(candidate(commitA))
	moved.Promoted = false
	moved.Gates[0] = Gate{Gate: "main-head", Passed: false, Detail: "stale"}
	m, _ := json.Marshal(moved)
	ok, _ := json.Marshal(passed(candidate(commitA)))
	f := &fakeRun{promote: [][]byte{m, ok}}
	a := newActivities(t, f)
	r, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA), Invocation: "x"})
	if err != nil || !r.Promoted {
		t.Fatalf("got %+v, %v", r, err)
	}
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "promote ") {
			n++
			if !strings.Contains(c, "--invocation x") || !strings.Contains(c, "--main origin/main") {
				t.Errorf("promote %q", c)
			}
		}
	}
	if n != 2 {
		t.Errorf("promote ran %d times, want 2", n)
	}
}

func TestPromoteNoResultIsError(t *testing.T) {
	f := &fakeRun{promote: [][]byte{[]byte("not json")}}
	a := newActivities(t, f)
	if _, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA)}); err == nil {
		t.Fatal("no error")
	}
}
