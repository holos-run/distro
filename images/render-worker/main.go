// Command render-worker is the render worker on shipyard (the
// Attested_Promotion planning project): a Temporal worker that renders a
// cluster at a commit on main with cmd/render and promotes the result with
// cmd/promote, one cluster at a time, and the client that asks it to.
//
//	render-worker worker render     poll the render queue: check out a commit, run its cmd/render
//	render-worker worker promote    poll the promote queue: run the workflow and the image's promote
//	render-worker start --cluster <c> [--commit <sha>] [--wait]
//
// start signals the cluster's workflow, promote-<cluster>, starting it if it
// is not running. A request while it runs coalesces: the workflow renders
// the newest commit requested once the current one is done. Without
// --commit, it renders main's head as GitHub has it when it gets there.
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
//	RENDER_WORKER_KEY     the directory of the cosign key, cosign.key and cosign.password (promote only)
//	RENDER_WORKER_PROMOTE the promote binary, promote on PATH by default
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
	"os"
	"strings"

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

const usage = `usage: render-worker worker render|promote
       render-worker start --cluster <cluster> [--commit <sha>] [--wait]`

func run(ctx context.Context, args []string, logger *slog.Logger) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	switch args[0] {
	case "worker":
		if len(args) != 2 || (args[1] != "render" && args[1] != "promote") {
			return errors.New(usage)
		}
		return runWorker(args[1], logger)
	case "start":
		return start(ctx, args[1:], logger)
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

func runWorker(role string, logger *slog.Logger) error {
	a := &Activities{
		Source:     cmp.Or(os.Getenv("RENDER_WORKER_SOURCE"), "https://github.com/holos-run/distro"),
		Clone:      os.Getenv("RENDER_WORKER_CLONE"),
		Registry:   os.Getenv("RENDER_WORKER_REGISTRY"),
		Key:        os.Getenv("RENDER_WORKER_KEY"),
		PromoteBin: cmp.Or(os.Getenv("RENDER_WORKER_PROMOTE"), "promote"),
		Run:        execRunner{},
	}
	if a.Clone == "" || a.Registry == "" {
		return errors.New("RENDER_WORKER_CLONE and RENDER_WORKER_REGISTRY must be set")
	}
	if role == "promote" && a.Key == "" {
		return errors.New("RENDER_WORKER_KEY must be set for the promote worker")
	}
	c, err := dial(logger)
	if err != nil {
		return err
	}
	defer c.Close()

	// One step at a time per worker: a render takes the clone, and promote
	// serialises on it too.
	opts := worker.Options{MaxConcurrentActivityExecutionSize: 1}
	queue := RenderQueue
	if role == "promote" {
		queue = PromoteQueue
	}
	w := worker.New(c, queue, opts)
	switch role {
	case "render":
		w.RegisterActivityWithOptions(a.Render, activity.RegisterOptions{Name: RenderActivity})
	case "promote":
		w.RegisterWorkflowWithOptions(PromoteCluster, workflowOptions())
		w.RegisterActivityWithOptions(a.ResolveMain, activity.RegisterOptions{Name: ResolveMainActivity})
		w.RegisterActivityWithOptions(a.Promote, activity.RegisterOptions{Name: PromoteActivity})
	}
	logger.Info("polling", "role", role, "taskQueue", queue, "namespace", os.Getenv("TEMPORAL_NAMESPACE"))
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
	commit := fs.String("commit", "", "a full commit hash on main; main's head if empty")
	wait := fs.Bool("wait", false, "wait for the workflow and print its result")
	if err := fs.Parse(args); err != nil {
		return err
	}
	req := Request{Cluster: *cluster, Commit: *commit}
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
