package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// renderJob is render-worker render, what a render Job's pod runs: it
// clones the distro into a new workspace, checks out the commit, and runs
// the commit's own cmd/render for the cluster, with Go's caches in the
// workspace too. It writes cmd/render's output to stdout and to the
// termination message, where the promote worker reads it; on a failure it
// writes only the last line of what failed there. Every program runs in a
// process group of its own, killed when the render ends, and the pod goes
// with the Job, so nothing of the commit's code outlives its render.
//
// The environment:
//
//	RENDER_WORKER_SOURCE     the distro's git URL
//	RENDER_WORKER_WORKSPACE  a new, empty directory, the pod's
//	RENDER_WORKER_REGISTRY   the directory of the registry Secrets, <cluster>-candidates-render/.dockerconfigjson
//	RENDER_WORKER_TERMINATION_LOG  the termination message's file, /dev/termination-log by default
func renderJob(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cluster := fs.String("cluster", "", "the cluster to render")
	commit := fs.String("commit", "", "the commit to render, a full hash, checked by the promote worker")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := Request{Cluster: *cluster, Commit: *commit}
	if err := req.validate(); err != nil || req.Commit == "" {
		return fmt.Errorf("render needs --cluster and --commit: %v", err)
	}
	termLog := os.Getenv("RENDER_WORKER_TERMINATION_LOG")
	if termLog == "" {
		termLog = "/dev/termination-log"
	}
	out, err := renderIn(ctx, req, os.Getenv("RENDER_WORKER_SOURCE"), os.Getenv("RENDER_WORKER_WORKSPACE"), os.Getenv("RENDER_WORKER_REGISTRY"), stderr)
	msg := out
	if err != nil {
		msg = []byte(summarize(err.Error()))
	}
	if werr := os.WriteFile(termLog, msg, 0o644); werr != nil {
		fmt.Fprintln(stderr, "render-worker: the termination message:", werr)
	}
	if err != nil {
		return err
	}
	_, err = stdout.Write(out)
	return err
}

func renderIn(ctx context.Context, req Request, source, ws, registry string, stderr io.Writer) ([]byte, error) {
	if source == "" || ws == "" || registry == "" {
		return nil, errors.New("RENDER_WORKER_SOURCE, RENDER_WORKER_WORKSPACE and RENDER_WORKER_REGISTRY must be set")
	}
	if entries, err := os.ReadDir(ws); err != nil || len(entries) != 0 {
		return nil, fmt.Errorf("the workspace %s is not a new, empty directory: %v", ws, err)
	}
	config := filepath.Join(registry, req.Cluster+"-candidates-render", ".dockerconfigjson")
	if _, err := os.Stat(config); err != nil {
		return nil, fmt.Errorf("this render holds no candidates+render token for cluster %s: %w", req.Cluster, err)
	}
	clone := filepath.Join(ws, "distro")
	env := []string{
		"HOME=" + filepath.Join(ws, "home"),
		"GOPATH=" + filepath.Join(ws, "go"),
		"GOCACHE=" + filepath.Join(ws, "go-build"),
		"GOFLAGS=-mod=readonly -modcacherw",
		"GOTOOLCHAIN=local",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
	}
	if err := os.MkdirAll(filepath.Join(ws, "home"), 0o700); err != nil {
		return nil, err
	}
	steps := [][]string{
		// The whole history: cmd/render's tag counts the commits.
		{"git", "clone", "--quiet", "--no-checkout", source, clone},
		{"git", "-C", clone, "-c", "advice.detachedHead=false", "checkout", "--quiet", "--detach", req.Commit},
	}
	for _, s := range steps {
		if _, err := group(ctx, ws, env, stderr, s[0], s[1:]...); err != nil {
			return nil, err
		}
	}
	head, err := group(ctx, clone, env, stderr, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	if got := strings.TrimSpace(string(head)); got != req.Commit {
		return nil, fmt.Errorf("checked out %s, not %s", got, req.Commit)
	}
	return group(ctx, clone, env, stderr, "go", "run", "./cmd/render", "--cluster", req.Cluster, "--registry-config", config)
}

// group runs a program in a process group of its own, with env in place of
// the worker's own, and kills the whole group when it ends, so nothing it
// started lives on. Its stderr goes to stderr; an error carries the last
// line of it.
func group(ctx context.Context, dir string, env []string, stderr io.Writer, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(baseEnv(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 10 * time.Second
	var stdout bytes.Buffer
	t := &tail{max: 8 << 10}
	cmd.Stdout = &stdout
	cmd.Stderr = io.MultiWriter(stderr, t)
	err := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err != nil {
		return stdout.Bytes(), &exitError{name: name, err: err, stderr: summarize(t.String())}
	}
	return stdout.Bytes(), nil
}

// baseEnv is the worker's environment but what the render sets itself.
func baseEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "HOME", "GOPATH", "GOCACHE", "GOFLAGS", "GOTOOLCHAIN", "GOMODCACHE":
			continue
		}
		env = append(env, kv)
	}
	return env
}
