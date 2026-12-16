// Command pr-previews previews the pull requests of a fork through the
// Holos API. For each eligible open pull request to the fork's base branch
// it waits for the images of the head commit, makes a stack of them,
// comments the stack's URL on the pull request, follows the head as it
// moves, and deletes the stack when the pull request closes. It never
// builds or runs a pull request's code itself.
//
// It learns of pull requests from GitHub's webhook (-mode webhook), with a
// list of the open pull requests every -resync-interval to catch a missed
// delivery, or by listing them every -poll-interval (-mode poll), for a
// cluster that allows no inbound request. docs/pr-previews.md is the
// runbook, and says what each flag is for. Every flag falls back to the
// environment variable PR_PREVIEWS_<FLAG>, such as PR_PREVIEWS_API_URL.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	"github.com/google/go-github/v93/github"
	"github.com/holos-run/api/gen/holos/api/v1/apiv1connect"
	"golang.org/x/oauth2/clientcredentials"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	err := run(context.Background(), os.Args[1:], os.Getenv, logger)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pr-previews:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, logger *slog.Logger) error {
	cfg, err := parseConfig(args, getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	gh, botLogin, err := newGitHub(ctx, cfg)
	if err != nil {
		return err
	}
	stacks, err := newStacks(ctx, cfg)
	if err != nil {
		return err
	}
	queue := NewQueue()
	c := &Controller{
		Reconciler: &Reconciler{
			Config:        cfg,
			GitHub:        gh,
			Stacks:        stacks,
			Registry:      &Registry{},
			CommentAuthor: botLogin,
			Log:           logger,
		},
		Queue:    queue,
		Workers:  cfg.Workers,
		Interval: cfg.ResyncInterval,
		Log:      logger,
	}
	if cfg.Mode == ModePoll {
		c.Interval = cfg.PollInterval
	}

	var ready atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, "ok")
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !ready.Load() {
			answer(w, http.StatusServiceUnavailable, "not ready")
			return
		}
		answer(w, http.StatusOK, "ok")
	})
	if cfg.Mode == ModeWebhook {
		if _, err := readSecret(cfg.WebhookSecretFile); err != nil {
			return fmt.Errorf("the webhook secret: %w", err)
		}
		mux.Handle("/webhook", NewReceiver(Receiver{
			// Read again for every delivery, so a rotated secret takes
			// effect without a restart.
			Secret:     func() ([]byte, error) { return readSecret(cfg.WebhookSecretFile) },
			Repository: cfg.Repository,
			Enqueue:    queue.Add,
			Log:        logger,
		}))
	}
	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()

	done := make(chan struct{})
	go func() {
		c.Run(ctx)
		close(done)
	}()
	ready.Store(true)
	logger.Info("started", "mode", cfg.Mode, "repository", cfg.Repository, "listen", cfg.Listen, "interval", c.Interval)

	var serveErr error
	select {
	case serveErr = <-errc:
		stop()
	case <-ctx.Done():
	}
	ready.Store(false)
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("stopping the server", "error", err)
	}
	<-done
	return serveErr
}

// newGitHub returns a GitHub client that acts as the App's installation on
// the fork, and the login of the App's bot, whose comments are the
// controller's own.
func newGitHub(ctx context.Context, cfg *Config) (*github.Client, string, error) {
	if cfg.TokenFile != "" {
		if _, err := readSecret(cfg.TokenFile); err != nil {
			return nil, "", fmt.Errorf("the GitHub token: %w", err)
		}
		gh, err := github.NewClient(github.WithTransport(&tokenFileTransport{Path: cfg.TokenFile}), github.WithTimeout(30*time.Second))
		if err != nil {
			return nil, "", fmt.Errorf("the GitHub client: %w", err)
		}
		return gh, cfg.BotLogin, nil
	}
	key, err := os.ReadFile(cfg.PrivateKeyFile)
	if err != nil {
		return nil, "", fmt.Errorf("reading the GitHub App's private key: %w", err)
	}
	itr, err := ghinstallation.New(http.DefaultTransport, cfg.AppID, cfg.InstallationID, key)
	if err != nil {
		return nil, "", fmt.Errorf("the GitHub App's installation: %w", err)
	}
	atr, err := ghinstallation.NewAppsTransport(http.DefaultTransport, cfg.AppID, key)
	if err != nil {
		return nil, "", fmt.Errorf("the GitHub App: %w", err)
	}
	gh, err := github.NewClient(github.WithTransport(itr), github.WithTimeout(30*time.Second))
	if err != nil {
		return nil, "", fmt.Errorf("the GitHub client: %w", err)
	}
	app, err := github.NewClient(github.WithTransport(atr), github.WithTimeout(30*time.Second))
	if err != nil {
		return nil, "", fmt.Errorf("the GitHub App client: %w", err)
	}
	a, _, err := app.Apps.Get(ctx, "")
	if err != nil {
		return nil, "", fmt.Errorf("getting the GitHub App: %w", err)
	}
	return gh, a.GetSlug() + "[bot]", nil
}

// newStacks returns a client of the Holos API's StackService that signs
// in as the controller's own OIDC client, with client credentials.
func newStacks(ctx context.Context, cfg *Config) (apiv1connect.StackServiceClient, error) {
	secret, err := readSecret(cfg.ClientSecretFile)
	if err != nil {
		return nil, fmt.Errorf("the client secret: %w", err)
	}
	cc := &clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: string(secret),
		TokenURL:     cfg.TokenURL,
		Scopes:       cfg.Scopes,
	}
	// The token source refreshes the token before it expires; its context
	// is only for the token requests.
	hc := cc.Client(ctx)
	hc.Timeout = 30 * time.Second
	return apiv1connect.NewStackServiceClient(hc, strings.TrimSuffix(cfg.APIURL, "/")), nil
}
