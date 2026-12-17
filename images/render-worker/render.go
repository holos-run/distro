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
// With --site-commit, the render is of a target with a site directory: the
// render Job's init container, render-worker clone-site, has cloned the
// site at that commit into RENDER_WORKER_SITE_DIR/site, and cmd/render
// renders with --site-dir there. The render's container never holds the
// site's deploy key; only the init container mounts it.
//
// The environment:
//
//	RENDER_WORKER_SOURCE     the distro's git URL
//	RENDER_WORKER_WORKSPACE  a new, empty directory, the pod's
//	RENDER_WORKER_REGISTRY   the directory of the registry Secrets, <cluster>-candidates-render/.dockerconfigjson
//	RENDER_WORKER_SITE_DIR   the directory the init container cloned the site in, for a render with a site
//	RENDER_WORKER_TERMINATION_LOG  the termination message's file, /dev/termination-log by default
func renderJob(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cluster := fs.String("cluster", "", "the cluster to render")
	commit := fs.String("commit", "", "the commit to render, a full hash, checked by the promote worker")
	siteCommit := fs.String("site-commit", "", "the site commit to render with, a full hash, checked by the promote worker; the init container cloned it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := Request{Cluster: *cluster, Commit: *commit, Site: *siteCommit}
	if err := req.validate(); err != nil || req.Commit == "" {
		return fmt.Errorf("render needs --cluster and --commit: %v", err)
	}
	var siteDir string
	if req.Site != "" {
		if siteDir = os.Getenv("RENDER_WORKER_SITE_DIR"); siteDir == "" {
			return errors.New("a render with --site-commit needs RENDER_WORKER_SITE_DIR")
		}
		siteDir = filepath.Join(siteDir, "site")
	}
	out, err := renderIn(ctx, req, os.Getenv("RENDER_WORKER_SOURCE"), os.Getenv("RENDER_WORKER_WORKSPACE"), os.Getenv("RENDER_WORKER_REGISTRY"), siteDir, stderr)
	return finish(out, err, stdout, stderr)
}

// finish writes a step's output, or the last line of its error, to the
// termination message, and its output to stdout.
func finish(out []byte, err error, stdout, stderr io.Writer) error {
	termLog := os.Getenv("RENDER_WORKER_TERMINATION_LOG")
	if termLog == "" {
		termLog = "/dev/termination-log"
	}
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

// cloneSite is render-worker clone-site, a render Job's init container: it
// clones the site's repository, whole, since cmd/render's tag counts its
// commits, into RENDER_WORKER_SITE_DIR/site, and checks out the site commit
// the promote worker checked. It alone mounts the site's read-only deploy
// key, which it copies for ssh to a file in $TMPDIR, a volume in memory
// that only it mounts, never the render's, and removes when it is done; and
// GitHub's host keys, pinned in the render worker's component.
//
// The environment:
//
//	TMPDIR                      the init container's own directory, where the key's copy goes
//	RENDER_WORKER_SITE_DIR      an empty directory the render's container mounts too
//	RENDER_WORKER_SITE_KEY      the deploy key's private key, a file
//	RENDER_WORKER_KNOWN_HOSTS   GitHub's host keys, a known_hosts file
func cloneSite(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("clone-site", flag.ContinueOnError)
	fs.SetOutput(stderr)
	site := fs.String("site", "", "the site's repository, an ssh:// URL")
	commit := fs.String("commit", "", "the site commit, a full hash")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *site == "" || !commitRE.MatchString(*commit) {
		return errors.New("clone-site needs --site and --commit, a full hash")
	}
	dir, key, hosts := os.Getenv("RENDER_WORKER_SITE_DIR"), os.Getenv("RENDER_WORKER_SITE_KEY"), os.Getenv("RENDER_WORKER_KNOWN_HOSTS")
	err := cloneSiteIn(ctx, *site, *commit, dir, key, hosts, stderr)
	var out []byte
	if err == nil {
		out = []byte("cloned the site at " + *commit + "\n")
	}
	return finish(out, err, stdout, stderr)
}

func cloneSiteIn(ctx context.Context, site, commit, dir, key, hosts string, stderr io.Writer) error {
	if dir == "" || key == "" || hosts == "" {
		return errors.New("RENDER_WORKER_SITE_DIR, RENDER_WORKER_SITE_KEY and RENDER_WORKER_KNOWN_HOSTS must be set")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		return fmt.Errorf("the site directory %s is not a new, empty directory: %v", dir, err)
	}
	ssh, err := os.MkdirTemp("", "render-worker-ssh-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(ssh)
	env, err := sshEnv(ssh, key, hosts)
	if err != nil {
		return err
	}
	clone := filepath.Join(dir, "site")
	for _, s := range [][]string{
		{"git", "clone", "--quiet", "--no-checkout", site, clone},
		{"git", "-C", clone, "-c", "advice.detachedHead=false", "checkout", "--quiet", "--detach", commit},
	} {
		if _, err := group(ctx, dir, env, stderr, s[0], s[1:]...); err != nil {
			return err
		}
	}
	head, err := group(ctx, clone, env, stderr, "git", "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(string(head)); got != commit {
		return fmt.Errorf("checked out the site at %s, not %s", got, commit)
	}
	return nil
}

// sshEnv is the environment git reads a site over ssh with: HOME in dir, the
// deploy key copied to dir as ssh requires a key file of its user's, mode
// 0600, and ssh told to use that key alone, check the host's key against
// hosts alone, and read no configuration.
func sshEnv(dir, key, hosts string) ([]string, error) {
	data, err := os.ReadFile(key)
	if err != nil {
		return nil, fmt.Errorf("the site's deploy key: %w", err)
	}
	if _, err := os.Stat(hosts); err != nil {
		return nil, fmt.Errorf("the known hosts: %w", err)
	}
	keyFile := filepath.Join(dir, "id")
	if err := os.WriteFile(keyFile, data, 0o600); err != nil {
		return nil, err
	}
	return []string{
		"HOME=" + dir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_SSH_COMMAND=" + sshCommand(keyFile, hosts),
	}, nil
}

// sshCommand is GIT_SSH_COMMAND for a deploy key and a known_hosts file.
func sshCommand(key, hosts string) string {
	return "ssh -F /dev/null -i " + key + " -o IdentitiesOnly=yes -o BatchMode=yes" +
		" -o StrictHostKeyChecking=yes -o UserKnownHostsFile=" + hosts + " -o GlobalKnownHostsFile=/dev/null"
}

func renderIn(ctx context.Context, req Request, source, ws, registry, siteDir string, stderr io.Writer) ([]byte, error) {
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
	args := []string{"run", "./cmd/render", "--cluster", req.Cluster, "--registry-config", config}
	if req.Site != "" {
		// The site, as the init container cloned it: the site commit the
		// promote worker checked, which cmd/render reports and promote
		// checks again.
		site, err := group(ctx, siteDir, env, stderr, "git", "rev-parse", "HEAD")
		if err != nil {
			return nil, fmt.Errorf("the site's clone: %w", err)
		}
		if got := strings.TrimSpace(string(site)); got != req.Site {
			return nil, fmt.Errorf("the site's clone is at %s, not %s", got, req.Site)
		}
		args = append(args, "--site-dir", siteDir)
	}
	return group(ctx, clone, env, stderr, "go", args...)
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
