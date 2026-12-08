package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

// runner runs a program in dir with extra environment and stdin, and
// returns its stdout. An error carries the tail of its stderr.
type runner interface {
	run(ctx context.Context, dir string, env []string, stdin []byte, name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) run(ctx context.Context, dir string, env []string, stdin []byte, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout bytes.Buffer
	stderr := &tail{max: 8 << 10}
	cmd.Stdout = &stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, stderr)
	err := cmd.Run()
	if err != nil {
		return stdout.Bytes(), &exitError{name: name, err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	return stdout.Bytes(), nil
}

// exitError is a program that failed, with the end of what it said.
type exitError struct {
	name   string
	err    error
	stderr string
}

func (e *exitError) Error() string {
	if e.stderr == "" {
		return fmt.Sprintf("%s: %v", e.name, e.err)
	}
	return fmt.Sprintf("%s: %v: %s", e.name, e.err, e.stderr)
}

// tail keeps the last max bytes written to it.
type tail struct {
	max int
	b   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.b) }

// Activities are the worker's steps. Each worker keeps its own full clone
// of the distro in Clone, fetched before every step, never shallow.
//
// The render worker runs ResolveMain's sibling, Render, which runs
// cmd/render from the commit's own checkout, so a render is a function of
// the commit alone; it holds the candidates push token of each target
// cluster. The promote worker runs Promote, which runs the promote binary
// built into the image, not the commit's, against the clone's git objects;
// it holds the cosign key and the candidates read and trusted push tokens.
type Activities struct {
	// Source is the distro's repository, which main is read from.
	Source string
	// Clone is where the worker keeps its clone.
	Clone string
	// Registry is the directory each target cluster's registry Secret is
	// mounted under, as <cluster>-<organization>-<robot>/.dockerconfigjson,
	// the names docs/promotion-registry.md copies them as.
	Registry string
	// Key is the directory the cosign key Secret is mounted at: cosign.key
	// and cosign.password.
	Key string
	// Promote is the promote binary.
	PromoteBin string
	// Heartbeat is how often a long step heartbeats.
	Heartbeat time.Duration

	Run runner

	mu sync.Mutex // one git checkout at a time
}

// registryConfig is the Docker config of a cluster's robot, or an error
// that no retry changes when the worker holds none for the cluster.
func (a *Activities) registryConfig(cluster, org, robot string) (string, error) {
	p := filepath.Join(a.Registry, fmt.Sprintf("%s-%s-%s", cluster, org, robot), ".dockerconfigjson")
	if _, err := os.Stat(p); err != nil {
		return "", temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("this worker holds no %s+%s token for cluster %s: %v", org, robot, cluster, err), ErrUnknownCluster, nil)
	}
	return p, nil
}

func (a *Activities) git(ctx context.Context, args ...string) ([]byte, error) {
	return a.Run.run(ctx, a.Clone, []string{"GIT_TERMINAL_PROMPT=0"}, nil, "git", args...)
}

// sync makes Clone a full clone of Source with origin/main fetched.
func (a *Activities) sync(ctx context.Context) error {
	if _, err := os.Stat(filepath.Join(a.Clone, ".git")); err != nil {
		if err := os.MkdirAll(a.Clone, 0o755); err != nil {
			return err
		}
		if _, err := a.git(ctx, "init", "--quiet"); err != nil {
			return err
		}
		if _, err := a.git(ctx, "remote", "add", "origin", a.Source); err != nil {
			return err
		}
	}
	if _, err := a.git(ctx, "remote", "set-url", "origin", a.Source); err != nil {
		return err
	}
	_, err := a.git(ctx, "fetch", "--quiet", "--prune", "--no-tags", "origin", "+refs/heads/main:refs/remotes/origin/main")
	return err
}

// onMain refuses a commit that is not on main's first-parent line, the
// commits that were once main's head, before any of its code runs.
func (a *Activities) onMain(ctx context.Context, commit string) error {
	out, err := a.git(ctx, "rev-list", "--first-parent", "refs/remotes/origin/main")
	if err != nil {
		return err
	}
	if slices.Contains(strings.Fields(string(out)), commit) {
		return nil
	}
	return temporal.NewNonRetryableApplicationError(
		fmt.Sprintf("commit %s is not on main's first-parent line", commit), ErrNotOnMain, nil)
}

// heartbeat heartbeats until the returned function is called.
func (a *Activities) heartbeat(ctx context.Context) func() {
	if !activity.IsActivity(ctx) {
		return func() {}
	}
	every := a.Heartbeat
	if every == 0 {
		every = 20 * time.Second
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				activity.RecordHeartbeat(ctx)
			}
		}
	}()
	return func() { close(done) }
}

// ResolveMain is main's head on GitHub now.
func (a *Activities) ResolveMain(ctx context.Context) (string, error) {
	out, err := a.Run.run(ctx, "", []string{"GIT_TERMINAL_PROMPT=0"}, nil, "git", "ls-remote", a.Source, "refs/heads/main")
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 || !commitRE.MatchString(f[0]) {
		return "", fmt.Errorf("git ls-remote %s refs/heads/main said %q", a.Source, out)
	}
	return f[0], nil
}

// Render checks out the commit, which must be on main, and runs its own
// cmd/render for the cluster, which pushes the two candidates and prints
// what it pushed.
func (a *Activities) Render(ctx context.Context, req Request) (Candidate, error) {
	var cand Candidate
	if err := req.validate(); err != nil || req.Commit == "" {
		return cand, temporal.NewNonRetryableApplicationError(fmt.Sprintf("render needs a cluster and a commit: %v", err), ErrBadCandidate, nil)
	}
	config, err := a.registryConfig(req.Cluster, "candidates", "render")
	if err != nil {
		return cand, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	stop := a.heartbeat(ctx)
	defer stop()

	if err := a.sync(ctx); err != nil {
		return cand, err
	}
	if err := a.onMain(ctx, req.Commit); err != nil {
		return cand, err
	}
	// A clean checkout of the commit: cmd/render refuses anything else.
	if _, err := a.git(ctx, "checkout", "--quiet", "--force", "--detach", req.Commit); err != nil {
		return cand, err
	}
	if _, err := a.git(ctx, "clean", "-ffdxq"); err != nil {
		return cand, err
	}
	out, err := a.Run.run(ctx, a.Clone, []string{"GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly"}, nil,
		"go", "run", "./cmd/render", "--cluster", req.Cluster, "--registry-config", config)
	if err != nil {
		return cand, err
	}
	if err := decodeStrict(out, &cand); err != nil {
		return cand, temporal.NewNonRetryableApplicationError("cmd/render's output: "+err.Error(), ErrBadCandidate, nil)
	}
	if cand.Cluster != req.Cluster || cand.Revision != req.Commit {
		return cand, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("cmd/render rendered %s at %s, not %s at %s", cand.Cluster, cand.Revision, req.Cluster, req.Commit), ErrBadCandidate, nil)
	}
	return cand, nil
}

// Promote runs the image's promote on the candidate. A refusal is a
// result, not an error: its gates go into the history. A refusal by the
// main-head gate alone means main moved between the fetch and promote's
// ls-remote, so it fetches again and runs once more, up to three times.
func (a *Activities) Promote(ctx context.Context, req PromoteRequest) (PromoteResult, error) {
	var res PromoteResult
	c := req.Candidate
	if c.Cluster == "" || !commitRE.MatchString(c.Revision) {
		return res, temporal.NewNonRetryableApplicationError("promote needs a candidate with a cluster and a revision", ErrBadCandidate, nil)
	}
	candidates, err := a.registryConfig(c.Cluster, "candidates", "promote")
	if err != nil {
		return res, err
	}
	trusted, err := a.registryConfig(c.Cluster, "trusted", "promote")
	if err != nil {
		return res, err
	}
	password, err := os.ReadFile(filepath.Join(a.Key, "cosign.password"))
	if err != nil {
		return res, err
	}
	input, err := json.Marshal(c)
	if err != nil {
		return res, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	stop := a.heartbeat(ctx)
	defer stop()

	for try := 1; ; try++ {
		if err := a.sync(ctx); err != nil {
			return res, err
		}
		// promote reads every file from git objects, not the working
		// tree, but runs in --holos, so the tree must have it: main's.
		if _, err := a.git(ctx, "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/main"); err != nil {
			return res, err
		}
		out, err := a.Run.run(ctx, a.Clone, []string{"COSIGN_PASSWORD=" + strings.TrimRight(string(password), "\n")}, input,
			a.PromoteBin,
			"--candidate", "-",
			"--key", filepath.Join(a.Key, "cosign.key"),
			"--holos", "holos",
			"--main", "origin/main",
			"--candidates-registry-config", candidates,
			"--trusted-registry-config", trusted,
			"--invocation", req.Invocation,
		)
		// promote prints its JSON whether it promoted or refused, and exits
		// 1 on a refusal. Output it cannot have written means it failed
		// before deciding, which a retry may change.
		res = PromoteResult{}
		if derr := json.Unmarshal(out, &res); derr != nil || len(res.Gates) == 0 {
			if err == nil {
				err = fmt.Errorf("promote printed no result: %v", derr)
			}
			return res, err
		}
		if err == nil && !res.Promoted {
			return res, errors.New("promote exited 0 but did not promote")
		}
		if failed := res.Failed(); try < 3 && len(failed) == 1 && failed[0] == "main-head" {
			continue
		}
		return res, nil
	}
}

// decodeStrict decodes one JSON value with no field v does not name.
func decodeStrict(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return errors.New("more than one JSON value")
	}
	return nil
}
