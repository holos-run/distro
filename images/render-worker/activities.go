package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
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
		return stdout.Bytes(), &exitError{name: name, err: err, stderr: summarize(stderr.String())}
	}
	return stdout.Bytes(), nil
}

// exitError is a program that failed, with the last line it said: its
// error, not the files it read, which stay out of the history.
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

// Activities are the promote worker's steps. It keeps a full clone of the
// distro in Clone, fetched before every step, never shallow, which only git
// and the image's own promote read: no code of a commit runs here.
//
// Render checks a commit with promote check-source, then runs its render
// as a Kubernetes Job (job.go), where the commit's own cmd/render runs in a
// new pod with nothing but the candidates push tokens. Promote runs the
// promote binary built into the image against the clone's git objects; it
// holds the cosign key and the candidates read and trusted push tokens.
//
// For a target that renders with a site directory, it keeps a full clone of
// the site too, in SiteClones, fetched with the site's read-only deploy key,
// which promote reads git objects of: check-source checks the site commit,
// and promote checks it and the site's values in the render.
type Activities struct {
	// Source is the distro's repository, which main is read from.
	Source string
	// Clone is where the worker keeps its clone.
	Clone string
	// Registry is the directory each target cluster's registry Secret is
	// mounted under, as <cluster>-<organization>-<robot>/.dockerconfigjson,
	// the names docs/promotion-registry.md copies them as.
	Registry string
	// Registries is each target cluster's Quay host, which promote's
	// --registry names, so the candidate does not.
	Registries map[string]string
	// Key is the directory the cosign key Secret is mounted at: cosign.key
	// and cosign.password.
	Key string
	// PromoteBin is the promote binary.
	PromoteBin string
	// Sites is the repository of the site directory each target that
	// renders with one reads (RenderWorker.sites): the worker's, never the
	// candidate's. A target not in it renders the distro alone.
	Sites map[string]string
	// SiteClones is the directory the worker keeps a full clone of each
	// target's site in, as <cluster>, fetched before each step that reads
	// it.
	SiteClones string
	// SiteEnv is the environment git reads a site with: GIT_SSH_COMMAND,
	// with the site's read-only deploy key and GitHub's pinned host keys.
	// It reads the key each time, so a key made, or rotated, after the
	// worker started is taken, and a missing key fails only the steps that
	// read a site.
	SiteEnv func() ([]string, error)
	// GitHubToken is a file that holds a read-only GitHub token, which
	// promote's pins gate reads attestations with, for GitHub's higher rate
	// limit alone. It is read for each promotion, since the token lives an
	// hour. With no file, or an empty one, the gate reads without a token.
	GitHubToken string
	// Heartbeat is how often a long step heartbeats.
	Heartbeat time.Duration

	Run  runner
	Jobs jobs

	turn turn // one git checkout at a time
}

// turn is a lock whose wait ends with the context: a run that Temporal
// cancelled or timed out while it waited does not take its turn. Its zero
// value is free.
type turn struct {
	once sync.Once
	held chan struct{}
}

// take waits for the turn and returns the function that gives it up, or the
// context's error once the context is done.
func (t *turn) take(ctx context.Context) (func(), error) {
	t.once.Do(func() { t.held = make(chan struct{}, 1) })
	// select picks either when both are ready, so check the context first.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case t.held <- struct{}{}:
		return func() { <-t.held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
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

// registryHost is a target cluster's Quay host.
func (a *Activities) registryHost(cluster string) (string, error) {
	h, ok := a.Registries[cluster]
	if !ok || h == "" {
		return "", temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("this worker names no registry for cluster %s", cluster), ErrUnknownCluster, nil)
	}
	return h, nil
}

func (a *Activities) git(ctx context.Context, args ...string) ([]byte, error) {
	return a.Run.run(ctx, a.Clone, []string{"GIT_TERMINAL_PROMPT=0"}, nil, "git", args...)
}

// sync makes Clone a full clone of Source with origin/main fetched, and
// checks out main's head: promote runs in its holos/, though it reads
// every file from git objects.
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
	if _, err := a.git(ctx, "fetch", "--quiet", "--prune", "--no-tags", "origin", "+refs/heads/main:refs/remotes/origin/main"); err != nil {
		return err
	}
	_, err := a.git(ctx, "checkout", "--quiet", "--force", "--detach", "refs/remotes/origin/main")
	return err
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

// githubEnv is the environment promote gets the GitHub token in, empty when
// the worker has none now: the gate reads public attestations and checks
// their signatures, so a promotion does not need the token.
func (a *Activities) githubEnv() []string {
	if a.GitHubToken == "" {
		return nil
	}
	b, err := os.ReadFile(a.GitHubToken)
	t := strings.TrimSpace(string(b))
	switch {
	case err != nil:
		slog.Warn("no GitHub token; the pins gate reads without one", "error", err)
		return nil
	case t == "":
		slog.Warn("the GitHub token's file is empty; the pins gate reads without one", "file", a.GitHubToken)
		return nil
	}
	return []string{"GH_TOKEN=" + t}
}

// The wait for GitHub's rate limit: a little past its reset, never less than
// the retry policy's first interval, and never much more than the hour the
// limit lasts, whatever the answer said.
const (
	limitSlack   = 15 * time.Second
	minLimitWait = 30 * time.Second
	maxLimitWait = 65 * time.Minute
)

func limitWait(until, now time.Time) time.Duration {
	return min(max(until.Sub(now)+limitSlack, minLimitWait), maxLimitWait)
}

// ResolveMain is main's head on GitHub now.
func (a *Activities) ResolveMain(ctx context.Context) (string, error) {
	return a.lsRemote(ctx, a.Source, nil)
}

// lsRemote is the commit refs/heads/main names in the repository at url now.
func (a *Activities) lsRemote(ctx context.Context, url string, env []string) (string, error) {
	out, err := a.Run.run(ctx, "", append([]string{"GIT_TERMINAL_PROMPT=0"}, env...), nil, "git", "ls-remote", url, "refs/heads/main")
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(out))
	if len(f) != 2 || !commitRE.MatchString(f[0]) {
		return "", fmt.Errorf("git ls-remote %s refs/heads/main said %q", url, out)
	}
	return f[0], nil
}

// sitePinFile is the file at a site's root that names the one distro commit
// the site renders with: its full hash on a line of its own. promote reads it
// again, from the checked site commit, and refuses a pair of any other
// distro commit (cmd/promote/sitepin.go).
const sitePinFile = "distro.commit"

// ResolveHeads is what a request renders. For a target with no site, that is
// its distro commit, or main's head now with none, and a site commit is
// refused. For a target with a site, it is the site commit, or the site's
// main's head now with none, and the distro commit that site commit pins. A
// request that names a distro commit alone is refused where the site's head
// pins another; one that names both is checked by promote check-source.
func (a *Activities) ResolveHeads(ctx context.Context, req Request) (Heads, error) {
	h := Heads{Commit: req.Commit, Site: req.Site}
	if err := req.validate(); err != nil {
		return h, temporal.NewNonRetryableApplicationError(err.Error(), ErrBadCandidate, nil)
	}
	site, ok := a.Sites[req.Cluster]
	if req.Site != "" && !ok {
		return h, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("cluster %s renders with no site directory, so a site commit means nothing for it", req.Cluster), ErrBadCandidate, nil)
	}
	if h.Commit != "" && (h.Site != "" || !ok) {
		return h, nil
	}
	if !ok {
		var err error
		h.Commit, err = a.ResolveMain(ctx)
		return h, err
	}
	pair, err := a.pinnedPair(ctx, site, h.Site)
	if err != nil {
		return h, err
	}
	if h.Commit != "" && h.Commit != pair.Commit {
		return h, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("cluster %s renders the distro commit its site pins: %s at the site's head %s, not %s", req.Cluster, pair.Commit, pair.Site, h.Commit), ErrBadCandidate, nil)
	}
	return pair, nil
}

// pinnedPair is a site commit, or the head of the site's main now with none,
// and the distro commit it pins. It fetches that one commit into a new
// repository, so it neither waits for a turn at the worker's clones nor
// disturbs them. Nothing of the commit is trusted yet: Render checks both
// commits, and the pin again, before any code of either runs.
func (a *Activities) pinnedPair(ctx context.Context, site, rev string) (Heads, error) {
	env, err := a.SiteEnv()
	if err != nil {
		return Heads{}, err
	}
	dir, err := os.MkdirTemp("", "render-worker-pin-")
	if err != nil {
		return Heads{}, err
	}
	defer os.RemoveAll(dir)
	git := func(args ...string) (string, error) {
		out, err := a.Run.run(ctx, dir, append([]string{"GIT_TERMINAL_PROMPT=0"}, env...), nil, "git", args...)
		return string(out), err
	}
	want := rev
	if want == "" {
		want = "refs/heads/main"
	}
	if _, err := git("init", "--quiet", "--bare"); err != nil {
		return Heads{}, err
	}
	if _, err := git("fetch", "--quiet", "--no-tags", "--depth=1", site, want); err != nil {
		return Heads{}, fmt.Errorf("fetching %s of the site: %w", want, err)
	}
	head, err := git("rev-parse", "FETCH_HEAD^{commit}")
	if err != nil {
		return Heads{}, err
	}
	got := strings.TrimSpace(head)
	if !commitRE.MatchString(got) || rev != "" && got != rev {
		return Heads{}, fmt.Errorf("fetched %q of the site, not %s", got, want)
	}
	pin, err := git("show", got+":"+sitePinFile)
	if err != nil {
		return Heads{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("the site commit %s holds no %s, which names the distro commit it renders with", got, sitePinFile), ErrBadCandidate, nil)
	}
	commit, ok := strings.CutSuffix(pin, "\n")
	if !ok || !commitRE.MatchString(commit) {
		return Heads{}, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("%s of the site commit %s is not one full commit hash on a line of its own", sitePinFile, got), ErrBadCandidate, nil)
	}
	return Heads{Commit: commit, Site: got}, nil
}

// siteClone is the worker's clone of the cluster's site, made if missing,
// with the site's main fetched, or empty for a cluster with no site.
func (a *Activities) siteClone(ctx context.Context, cluster string) (string, error) {
	site, ok := a.Sites[cluster]
	if !ok {
		return "", nil
	}
	dir := filepath.Join(a.SiteClones, cluster)
	env, err := a.SiteEnv()
	if err != nil {
		return "", err
	}
	git := func(args ...string) error {
		_, err := a.Run.run(ctx, dir, append([]string{"GIT_TERMINAL_PROMPT=0"}, env...), nil, "git", args...)
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		if err := git("init", "--quiet"); err != nil {
			return "", err
		}
		if err := git("remote", "add", "origin", site); err != nil {
			return "", err
		}
	}
	if err := git("remote", "set-url", "origin", site); err != nil {
		return "", err
	}
	if err := git("fetch", "--quiet", "--prune", "--no-tags", "origin", "+refs/heads/main:refs/remotes/origin/main"); err != nil {
		return "", fmt.Errorf("fetching the site: %w", err)
	}
	return dir, nil
}

// siteFor checks that a request names a site commit exactly when its
// cluster renders with a site.
func (a *Activities) siteFor(cluster, siteCommit string) (string, error) {
	site, ok := a.Sites[cluster]
	switch {
	case ok && siteCommit == "":
		return "", temporal.NewNonRetryableApplicationError(fmt.Sprintf("cluster %s renders with the site %s, and the request names no site commit", cluster, site), ErrBadCandidate, nil)
	case !ok && siteCommit != "":
		return "", temporal.NewNonRetryableApplicationError(fmt.Sprintf("cluster %s renders with no site directory, and the request names a site commit", cluster), ErrBadCandidate, nil)
	}
	return site, nil
}

// Newest is the newest of commits on main's first-parent line: the one
// nearest main's head. A commit not on it is older than every one that is,
// so a request for it never replaces one for a commit on main; among
// commits none of which is on it, the last. Only a run that started before
// NewestHeads asks for it.
func (a *Activities) Newest(ctx context.Context, commits []string) (string, error) {
	if len(commits) == 0 {
		return "", temporal.NewNonRetryableApplicationError("no commits", ErrBadCandidate, nil)
	}
	// The wait for another cluster's gates heartbeats too.
	stop := a.heartbeat(ctx)
	defer stop()
	done, err := a.turn.take(ctx)
	if err != nil {
		return "", err
	}
	defer done()
	if err := a.sync(ctx); err != nil {
		return "", err
	}
	return a.newestIn(ctx, a.Clone, commits)
}

// newestIn is the newest of commits on the first-parent line of the main
// fetched in the clone at dir, or the last of them when none is on it.
func (a *Activities) newestIn(ctx context.Context, dir string, commits []string) (string, error) {
	out, err := a.Run.run(ctx, dir, []string{"GIT_TERMINAL_PROMPT=0"}, nil, "git", "rev-list", "--first-parent", "refs/remotes/origin/main")
	if err != nil {
		return "", err
	}
	pos := map[string]int{}
	for i, c := range strings.Fields(string(out)) {
		pos[c] = i
	}
	best, bestPos := commits[len(commits)-1], -1
	for _, c := range commits {
		if p, ok := pos[c]; ok && (bestPos < 0 || p < bestPos) {
			best, bestPos = c, p
		}
	}
	return best, nil
}

// NewestHeads is the newest of the pairs asked for a cluster, and among
// requests of one commit the last. A target with no site is ordered by the
// distro commits, as Newest orders them. A target with a site is ordered by
// the site commits, on the site's main's first-parent line, since a site
// commit pins its distro commit; a request that names a distro commit alone
// says only which pin it expects, so it counts only where no other request
// names a site commit.
func (a *Activities) NewestHeads(ctx context.Context, cluster string, asked []Heads) (Heads, error) {
	if len(asked) == 0 {
		return Heads{}, temporal.NewNonRetryableApplicationError("no commits", ErrBadCandidate, nil)
	}
	_, hasSite := a.Sites[cluster]
	key := func(h Heads) string {
		if hasSite {
			return h.Site
		}
		return h.Commit
	}
	var commits []string
	last := map[string]Heads{}
	for _, h := range asked {
		if key(h) == "" {
			continue
		}
		commits = append(commits, key(h))
		last[key(h)] = h
	}
	if len(commits) == 0 {
		return asked[len(asked)-1], nil
	}
	stop := a.heartbeat(ctx)
	defer stop()
	done, err := a.turn.take(ctx)
	if err != nil {
		return Heads{}, err
	}
	defer done()
	dir := a.Clone
	if hasSite {
		dir, err = a.siteClone(ctx, cluster)
	} else {
		err = a.sync(ctx)
	}
	if err != nil {
		return Heads{}, err
	}
	newest, err := a.newestIn(ctx, dir, commits)
	return last[newest], err
}

// checkSource runs promote check-source on the commit: main's head is the
// source's now and signed, and the commit is signed by a key main commits
// and on main's first-parent line; and, for a target with a site, the site
// commit is signed by such a key, on the site's main's first-parent line, and
// pins the distro commit. A refusal by main-head alone means main moved between the fetch
// and promote's ls-remote: it fetches again and checks once more, up to
// three times.
func (a *Activities) checkSource(ctx context.Context, req Request) error {
	commit := req.Commit
	done, err := a.turn.take(ctx)
	if err != nil {
		return err
	}
	defer done()
	for try := 1; ; try++ {
		if err := a.sync(ctx); err != nil {
			return err
		}
		args := []string{"check-source", "--source", a.Source, "--revision", commit, "--holos", "holos", "--main", "origin/main"}
		clone, err := a.siteClone(ctx, req.Cluster)
		if err != nil {
			return err
		}
		if clone != "" {
			args = append(args, "--site-source", a.Sites[req.Cluster], "--site", clone, "--site-main", "origin/main", "--site-revision", req.Site)
		}
		out, err := a.Run.run(ctx, a.Clone, nil, nil, a.PromoteBin, args...)
		var res struct {
			Passed bool   `json:"passed"`
			Gates  []Gate `json:"gates"`
		}
		if derr := json.Unmarshal(out, &res); derr != nil || len(res.Gates) == 0 {
			if err == nil {
				err = fmt.Errorf("promote check-source printed no result: %v", derr)
			}
			return err
		}
		if res.Passed && err == nil {
			return nil
		}
		var failed []string
		for _, g := range res.Gates {
			if !g.Passed {
				failed = append(failed, g.Gate+": "+summarize(g.Detail))
			}
		}
		if try < 3 && len(failed) == 1 && strings.HasPrefix(failed[0], "main-head:") {
			continue
		}
		what := commit
		if req.Site != "" {
			what += " with site " + req.Site
		}
		return temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("commit %s may not be rendered: %s", what, strings.Join(failed, "; ")), ErrSourceRefused, nil)
	}
}

// Unchanged reports whether the site commit changes nothing the cluster runs
// since its last promotion, by promote unchanged, which reads the last promoted
// from trusted's signed attestation. It checks the commits first, as Render
// does, so a head that may not be rendered is never passed over: that is an
// error here, and Render then refuses it by its gates.
func (a *Activities) Unchanged(ctx context.Context, req Request) (bool, error) {
	if err := req.validate(); err != nil || req.Commit == "" || req.Site == "" {
		return false, temporal.NewNonRetryableApplicationError(fmt.Sprintf("unchanged needs a cluster, a commit and a site commit: %v", err), ErrBadCandidate, nil)
	}
	host, err := a.registryHost(req.Cluster)
	if err != nil {
		return false, err
	}
	site, err := a.siteFor(req.Cluster, req.Site)
	if err != nil {
		return false, err
	}
	trusted, err := a.registryConfig(req.Cluster, "trusted", "promote")
	if err != nil {
		return false, err
	}
	stop := a.heartbeat(ctx)
	defer stop()
	if err := a.checkSource(ctx, req); err != nil {
		return false, err
	}
	done, err := a.turn.take(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	// check-source fetched both clones.
	out, err := a.Run.run(ctx, a.Clone, nil, nil, a.PromoteBin, "unchanged",
		"--cluster", req.Cluster, "--registry", host, "--trusted-registry-config", trusted,
		"--holos", "holos", "--main", "origin/main",
		"--site-source", site, "--site", filepath.Join(a.SiteClones, req.Cluster), "--site-main", "origin/main", "--site-revision", req.Site)
	if err != nil {
		return false, err
	}
	var res struct {
		Unchanged bool   `json:"unchanged"`
		Detail    string `json:"detail"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return false, fmt.Errorf("promote unchanged printed no result: %w", err)
	}
	slog.Info("unchanged", "cluster", req.Cluster, "site", req.Site, "unchanged", res.Unchanged, "detail", res.Detail)
	return res.Unchanged, nil
}

// Render checks the commit with promote check-source, before any of its
// code runs, then renders it for the cluster in a Job of its own, which
// pushes the two candidates and reports what it pushed. promote trusts
// none of the report: it checks every file against the committed render.
func (a *Activities) Render(ctx context.Context, req Request) (Candidate, error) {
	var cand Candidate
	if err := req.validate(); err != nil || req.Commit == "" {
		return cand, temporal.NewNonRetryableApplicationError(fmt.Sprintf("render needs a cluster and a commit: %v", err), ErrBadCandidate, nil)
	}
	if _, err := a.registryHost(req.Cluster); err != nil {
		return cand, err
	}
	site, err := a.siteFor(req.Cluster, req.Site)
	if err != nil {
		return cand, err
	}
	stop := a.heartbeat(ctx)
	defer stop()
	if err := a.checkSource(ctx, req); err != nil {
		return cand, err
	}
	out, err := a.Jobs.render(ctx, req, site, func() {
		if activity.IsActivity(ctx) {
			activity.RecordHeartbeat(ctx)
		}
	})
	if err != nil {
		return cand, err
	}
	if err := decodeStrict(out, &cand); err != nil {
		return cand, temporal.NewNonRetryableApplicationError("cmd/render's output: "+summarize(err.Error()), ErrBadCandidate, nil)
	}
	if cand.Cluster != req.Cluster || cand.Revision != req.Commit {
		return cand, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("cmd/render rendered %s at %s, not %s at %s", cand.Cluster, cand.Revision, req.Cluster, req.Commit), ErrBadCandidate, nil)
	}
	var got string
	if cand.Site != nil {
		got = cand.Site.Revision
	}
	if got != req.Site {
		return cand, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("cmd/render rendered %s with the site commit %q, not %q", cand.Cluster, got, req.Site), ErrBadCandidate, nil)
	}
	return cand, nil
}

// Promote runs the image's promote on the candidate, with the cluster's
// source and registry from the worker, not the candidate. A refusal is a
// result, not an error: its gates go into the history. A refusal by the
// main-head gate alone means main moved between the fetch and promote's
// ls-remote, so it fetches again and runs once more, up to three times. A
// failure after every gate passed, in the copy, is an error with promote's
// last line, which the activity's retries run again. A refusal that GitHub's
// rate limit alone caused says nothing about the candidate: it is an error
// too, whose next attempt runs once the limit is reset.
func (a *Activities) Promote(ctx context.Context, req PromoteRequest) (PromoteResult, error) {
	var res PromoteResult
	c := req.Candidate
	if c.Cluster == "" || !commitRE.MatchString(c.Revision) {
		return res, temporal.NewNonRetryableApplicationError("promote needs a candidate with a cluster and a revision", ErrBadCandidate, nil)
	}
	host, err := a.registryHost(c.Cluster)
	if err != nil {
		return res, err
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

	// The heartbeat starts before the wait for the turn: the gates of the
	// clusters ahead take longer than the heartbeat timeout.
	stop := a.heartbeat(ctx)
	defer stop()
	done, err := a.turn.take(ctx)
	if err != nil {
		return res, err
	}
	defer done()

	for try := 1; ; try++ {
		if err := a.sync(ctx); err != nil {
			return res, err
		}
		args := []string{
			"--candidate", "-",
			"--key", filepath.Join(a.Key, "cosign.key"),
			"--source", a.Source,
			"--registry", host,
			"--holos", "holos",
			"--main", "origin/main",
			"--candidates-registry-config", candidates,
			"--trusted-registry-config", trusted,
			"--invocation", req.Invocation,
		}
		// A target with a site: promote checks the site commit, and the
		// substitution of the site's values, against the worker's own
		// clone of the site, fetched now.
		clone, err := a.siteClone(ctx, c.Cluster)
		if err != nil {
			return res, err
		}
		if clone != "" {
			args = append(args, "--site-source", a.Sites[c.Cluster], "--site", clone, "--site-main", "origin/main")
		}
		env := append([]string{"COSIGN_PASSWORD=" + strings.TrimRight(string(password), "\n")}, a.githubEnv()...)
		out, err := a.Run.run(ctx, a.Clone, env, input,
			a.PromoteBin, args...)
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
		failed := res.Failed()
		if !res.Promoted && len(failed) == 0 {
			// Every gate passed and the copy did not finish: retried.
			if err == nil {
				err = errors.New("promote exited 0 but did not promote")
			}
			return res, temporal.NewApplicationError("promote passed every gate but did not finish: "+err.Error(), ErrCopyFailed)
		}
		if try < 3 && len(failed) == 1 && failed[0] == "main-head" {
			continue
		}
		if res.RetryAt != nil && len(failed) == 1 && failed[0] == "pins" {
			return res, temporal.NewApplicationErrorWithOptions(
				"the pins gate met GitHub's rate limit, which resets at "+res.RetryAt.UTC().Format(time.RFC3339), ErrRateLimited,
				temporal.ApplicationErrorOptions{NextRetryDelay: limitWait(*res.RetryAt, time.Now())})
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
