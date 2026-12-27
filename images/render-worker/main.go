// Command render-worker is the render worker on shipyard (the
// Attested_Promotion planning project): a Temporal worker that renders a
// cluster at a commit on main with cmd/render and promotes the result with
// cmd/promote, one cluster at a time, and the client that asks it to.
//
//	render-worker worker promote    poll the promote queue: run the workflow, check each
//	                                commit, start its render Job, and run the image's promote
//	render-worker render --cluster <c> --commit <sha> [--site-commit <sha>]
//	                                a render Job's pod: clone, check out and run the commit's
//	                                cmd/render in a new workspace, with the site's clone
//	render-worker clone-site --site <url> --commit <sha>
//	                                a render Job's init container, for a target with a site:
//	                                clone the site with its read-only deploy key
//	render-worker start --cluster <c> [--commit <sha>] [--site-commit <sha>] [--wait]
//	render-worker hook              serve GitHub's push webhooks of the distro and the
//	                                site: check each one's signature and ask each
//	                                cluster's workflow for the heads
//
// start signals the cluster's workflow, promote-<cluster>, starting it if it
// is not running. A request while it runs coalesces: the workflow renders
// the newest commit requested once the current one is done. Without
// --commit, it renders main's head as GitHub has it when it gets there. For a
// target with a site, it renders the site's main's head, or --site-commit,
// with the distro commit that site commit pins, which --commit must name if it
// is given.
// With --wait it prints the workflow's result as JSON and exits 1 if the
// last commit was refused or failed. docs/render-worker.md is the runbook.
//
// The environment:
//
//	TEMPORAL_ADDRESS      the frontend, host:port
//	TEMPORAL_NAMESPACE    the Temporal namespace
//	TEMPORAL_TOKEN_FILE   the access token, read again for every call
//	TEMPORAL_CA_FILE      the root the frontend's certificate chains to
//	RENDER_WORKER_SOURCE  the distro's git URL, https://github.com/holos-run/distro
//	RENDER_WORKER_CLONE   the worker's clone, kept between steps
//	RENDER_WORKER_REGISTRY the directory of the registry Secrets, <cluster>-<org>-<robot>/.dockerconfigjson
//	RENDER_WORKER_REGISTRIES each target cluster's Quay host, <cluster>=<host>, comma-separated
//	RENDER_WORKER_KEY     the directory of the cosign key, cosign.key and cosign.password
//	RENDER_WORKER_PROMOTE the promote binary, promote on PATH by default
//	RENDER_WORKER_JOB_TEMPLATE the render Job's template, a batch/v1 Job as JSON
//	RENDER_WORKER_POLL_INTERVAL how often each target's poll schedule polls main, 5m by default
//	RENDER_WORKER_SITES   each target that renders with a site directory and the site's
//	                      repository, <cluster>=<ssh URL>, comma-separated; none by default
//	RENDER_WORKER_SITE_CLONES the directory of the worker's clones of the sites
//	RENDER_WORKER_SITE_KEY the sites' read-only deploy key, a file, read when the worker starts
//	RENDER_WORKER_GITHUB_TOKEN a file with a read-only GitHub token, which the pins
//	                      gate reads attestations with, read for each promotion; optional
//	RENDER_WORKER_KNOWN_HOSTS GitHub's host keys, a known_hosts file
//
// The worker also keeps a Temporal schedule per target, poll-main-<cluster>,
// which polls main as the push webhook's fallback (poll.go). render's own
// environment is in render.go, and hook's in hook.go.
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	tlog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(context.Background(), os.Args[1:], logger); err != nil {
		fmt.Fprintln(os.Stderr, "render-worker:", err)
		os.Exit(1)
	}
}

const usage = `usage: render-worker worker promote
       render-worker render --cluster <cluster> --commit <sha> [--site-commit <sha>]
       render-worker clone-site --site <url> --commit <sha>
       render-worker start --cluster <cluster> [--commit <sha>] [--site-commit <sha>] [--wait]
       render-worker hook`

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "worker":
		if len(args) != 2 || args[1] != "promote" {
			return errors.New(usage)
		}
		return runWorker(logger)
	case "render":
		return renderJob(ctx, args[1:], os.Stdout, os.Stderr)
	case "start":
		return start(ctx, args[1:], logger)
	case "hook":
		return runHook(ctx, args[1:], logger)
	case "clone-site":
		return cloneSite(ctx, args[1:], os.Stdout, os.Stderr)
	}
	return errors.New(usage)
}

func dial(logger *slog.Logger) (client.Client, error) {
	address, namespace := os.Getenv("TEMPORAL_ADDRESS"), os.Getenv("TEMPORAL_NAMESPACE")
	tokenFile, caFile := os.Getenv("TEMPORAL_TOKEN_FILE"), os.Getenv("TEMPORAL_CA_FILE")
	for k, v := range map[string]string{"TEMPORAL_ADDRESS": address, "TEMPORAL_NAMESPACE": namespace, "TEMPORAL_TOKEN_FILE": tokenFile, "TEMPORAL_CA_FILE": caFile} {
		if v == "" {
			return nil, fmt.Errorf("%s is not set", k)
		}
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no certificate", caFile)
	}
	readToken := func(context.Context) (string, error) {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return "", err
		}
		t := strings.TrimSpace(string(b))
		if t == "" {
			return "", fmt.Errorf("%s is empty", tokenFile)
		}
		return t, nil
	}
	if _, err := readToken(context.Background()); err != nil {
		return nil, fmt.Errorf("the token: %w", err)
	}
	return client.Dial(client.Options{
		HostPort:          address,
		Namespace:         namespace,
		Logger:            tlog.NewStructuredLogger(logger),
		Credentials:       client.NewAPIKeyDynamicCredentials(readToken),
		ConnectionOptions: client.ConnectionOptions{TLS: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}},
	})
}

// parseSites reads <cluster>=<url>,..., each url a repository git reads
// over ssh.
func parseSites(v string) (map[string]string, error) {
	m := map[string]string{}
	for _, kv := range strings.Split(v, ",") {
		if kv = strings.TrimSpace(kv); kv == "" {
			continue
		}
		c, u, ok := strings.Cut(kv, "=")
		if !ok || !clusterRE.MatchString(c) || !strings.HasPrefix(u, "ssh://") || strings.ContainsAny(u, " ") {
			return nil, fmt.Errorf("RENDER_WORKER_SITES: %q is not <cluster>=ssh://<host>/<repository>", kv)
		}
		if _, dup := m[c]; dup {
			return nil, fmt.Errorf("RENDER_WORKER_SITES: %s twice", c)
		}
		m[c] = u
	}
	return m, nil
}

// parseRegistries reads <cluster>=<host>,...
func parseRegistries(v string) (map[string]string, error) {
	m := map[string]string{}
	for _, kv := range strings.Split(v, ",") {
		if kv = strings.TrimSpace(kv); kv == "" {
			continue
		}
		c, h, ok := strings.Cut(kv, "=")
		if !ok || !clusterRE.MatchString(c) || h == "" || strings.ContainsAny(h, "/ ") {
			return nil, fmt.Errorf("RENDER_WORKER_REGISTRIES: %q is not <cluster>=<host>", kv)
		}
		m[c] = h
	}
	return m, nil
}

// workerActivities reads the promote worker's configuration from getenv. It
// reads no key: the sites' deploy key is read for each step that reads a
// site, so a worker whose key Secret is not made yet starts and serves every
// target, and only a site target's steps fail, naming the key.
func workerActivities(getenv func(string) string) (*Activities, func(), error) {
	regs, err := parseRegistries(getenv("RENDER_WORKER_REGISTRIES"))
	if err != nil {
		return nil, nil, err
	}
	a := &Activities{
		Source:     getenv("RENDER_WORKER_SOURCE"),
		Clone:      getenv("RENDER_WORKER_CLONE"),
		Registry:   getenv("RENDER_WORKER_REGISTRY"),
		Registries: regs,
		Key:        getenv("RENDER_WORKER_KEY"),
		PromoteBin: cmp.Or(getenv("RENDER_WORKER_PROMOTE"), "promote"),
		// Optional: without it the pins gate reads without a token.
		GitHubToken: getenv("RENDER_WORKER_GITHUB_TOKEN"),
		Run:         execRunner{},
	}
	if a.Source == "" || a.Clone == "" || a.Registry == "" || a.Key == "" || len(regs) == 0 {
		return nil, nil, errors.New("RENDER_WORKER_SOURCE, RENDER_WORKER_CLONE, RENDER_WORKER_REGISTRY, RENDER_WORKER_REGISTRIES and RENDER_WORKER_KEY must be set")
	}
	if a.Sites, err = parseSites(getenv("RENDER_WORKER_SITES")); err != nil {
		return nil, nil, err
	}
	for c := range a.Sites {
		if _, ok := regs[c]; !ok {
			return nil, nil, fmt.Errorf("RENDER_WORKER_SITES names %s, which is not a target in RENDER_WORKER_REGISTRIES", c)
		}
	}
	cleanup := func() {}
	if len(a.Sites) > 0 {
		a.SiteClones = getenv("RENDER_WORKER_SITE_CLONES")
		key, hosts := getenv("RENDER_WORKER_SITE_KEY"), getenv("RENDER_WORKER_KNOWN_HOSTS")
		if a.SiteClones == "" || key == "" || hosts == "" {
			return nil, nil, errors.New("RENDER_WORKER_SITES needs RENDER_WORKER_SITE_CLONES, RENDER_WORKER_SITE_KEY and RENDER_WORKER_KNOWN_HOSTS")
		}
		dir, err := os.MkdirTemp("", "render-worker-ssh-")
		if err != nil {
			return nil, nil, err
		}
		cleanup = func() { os.RemoveAll(dir) }
		a.SiteEnv = func() ([]string, error) {
			env, err := sshEnv(dir, key, hosts)
			if err != nil {
				return nil, fmt.Errorf("the site's read credential is missing or unreadable; make the Secret docs/render-worker.md, Making the site's credentials, names: %w", err)
			}
			return env, nil
		}
	}
	return a, cleanup, nil
}

func runWorker(logger *slog.Logger) error {
	a, cleanup, err := workerActivities(os.Getenv)
	if err != nil {
		return err
	}
	defer cleanup()
	regs := a.Registries
	jobs, err := newKubeJobs(os.Getenv("RENDER_WORKER_JOB_TEMPLATE"))
	if err != nil {
		return fmt.Errorf("the render jobs: %w", err)
	}
	a.Jobs = jobs
	every := PollInterval
	if v := os.Getenv("RENDER_WORKER_POLL_INTERVAL"); v != "" {
		if every, err = time.ParseDuration(v); err != nil || every < time.Minute {
			return fmt.Errorf("RENDER_WORKER_POLL_INTERVAL: %q is not a duration of a minute or more", v)
		}
	}
	c, err := dial(logger)
	if err != nil {
		return err
	}
	defer c.Close()

	// A few steps at once: a render waits on its Job outside the clone's
	// lock, so another cluster's promote need not wait for it.
	w := worker.New(c, PromoteQueue, worker.Options{MaxConcurrentActivityExecutionSize: 4})
	w.RegisterWorkflowWithOptions(PromoteCluster, workflowOptions())
	w.RegisterActivityWithOptions(a.ResolveMain, activity.RegisterOptions{Name: ResolveMainActivity})
	w.RegisterActivityWithOptions(a.ResolveHeads, activity.RegisterOptions{Name: ResolveHeadsActivity})
	w.RegisterActivityWithOptions(a.Newest, activity.RegisterOptions{Name: NewestActivity})
	w.RegisterActivityWithOptions(a.NewestHeads, activity.RegisterOptions{Name: NewestHeadsActivity})
	w.RegisterActivityWithOptions(a.Unchanged, activity.RegisterOptions{Name: UnchangedActivity})
	w.RegisterActivityWithOptions(a.Render, activity.RegisterOptions{Name: RenderActivity})
	w.RegisterActivityWithOptions(a.Promote, activity.RegisterOptions{Name: PromoteActivity})
	p := &Poller{Client: sdkClient{c}}
	w.RegisterWorkflowWithOptions(PollMain, pollWorkflowOptions())
	w.RegisterActivityWithOptions(p.LastRendered, activity.RegisterOptions{Name: LastRenderedActivity})
	w.RegisterActivityWithOptions(p.SignalPromote, activity.RegisterOptions{Name: SignalPromoteActivity})
	// The poll schedules: a failure to make one is logged, not fatal, so
	// the worker still runs what a push or a start by hand asks for.
	targets := slices.Sorted(maps.Keys(regs))
	sctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	if err := ensureSchedules(sctx, c, targets, every, logger); err != nil {
		logger.Error("the poll schedules", "error", err)
	}
	cancel()
	logger.Info("polling", "taskQueue", PromoteQueue, "namespace", os.Getenv("TEMPORAL_NAMESPACE"))
	return w.Run(worker.InterruptCh())
}

// startOptions are the cluster's workflow's: its id from the cluster, on the
// promote queue, a new run allowed once the last closed, whatever its end.
func startOptions(cluster string) client.StartWorkflowOptions {
	return client.StartWorkflowOptions{
		ID:                    WorkflowID(cluster),
		TaskQueue:             PromoteQueue,
		WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
	}
}

func start(ctx context.Context, args []string, logger *slog.Logger) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	cluster := fs.String("cluster", "", "the cluster to render and promote")
	commit := fs.String("commit", "", "a full commit hash on main; main's head if empty, or the commit the site pins")
	siteCommit := fs.String("site-commit", "", "for a target with a site, a full commit hash on the site's main; the site's head if empty")
	wait := fs.Bool("wait", false, "wait for the workflow and print its result")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := Request{Cluster: *cluster, Commit: *commit, Site: *siteCommit}
	if err := req.validate(); err != nil {
		return err
	}
	c, err := dial(logger)
	if err != nil {
		return err
	}
	defer c.Close()
	run, err := c.SignalWithStartWorkflow(ctx, WorkflowID(req.Cluster), SignalName, req, startOptions(req.Cluster), WorkflowName, req)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "workflow %s, run %s\n", run.GetID(), run.GetRunID())
	if !*wait {
		return nil
	}
	var summary Summary
	werr := run.Get(ctx, &summary)
	if werr != nil {
		// A refusal or a failure carries the summary as its details.
		var app interface{ Details(...any) error }
		if errors.As(werr, &app) {
			_ = app.Details(&summary)
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(summary); err != nil {
		return err
	}
	return werr
}
