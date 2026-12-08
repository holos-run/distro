package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The hook is render-worker hook: the receiver of GitHub's push webhook for
// the distro (the Attested_Promotion planning project, interview Q5, Q5a and
// Q20). It checks GitHub's HMAC signature with the webhook's secret, ignores
// every event but a push to main of the distro, drops a delivery it has
// already handled, and asks each target cluster's workflow, promote-<cluster>,
// for main's head, with signal-with-start, as render-worker start does.
//
// It signals main's head, never the commit the payload names: the workflow
// resolves main with git ls-remote when it gets to the request, a request
// for main's head wins its coalescing, and promote checks the commit it
// renders whatever asked for it. So a payload cannot steer a render to any
// commit but main's head, and the payload's after is only logged.
//
// It holds the webhook's secret and a Temporal client of its own, which may
// signal and start workflows in the worker's Temporal namespace, and nothing
// else: no registry token, no key, no Kubernetes API token.
//
// The environment, beside dial's TEMPORAL_*:
//
//	RENDER_HOOK_SECRET_FILE  the webhook's secret, read again for every request
//	RENDER_HOOK_REPOSITORY   the repository whose pushes count, owner/name
//	RENDER_HOOK_CLUSTERS     the clusters to render, comma-separated
//	RENDER_HOOK_ADDRESS      where it listens, :8080 by default

const (
	// mainRef is the only ref whose push starts a render.
	mainRef = "refs/heads/main"
	// maxPayload is the most of a request's body the hook reads. GitHub
	// caps a payload at 25 MB; a push's, of at most 20 commits, is far less.
	maxPayload = 5 << 20
	// deliveryTTL is how long the hook remembers a delivery: GitHub
	// redelivers a delivery of the last three days.
	deliveryTTL = 72 * time.Hour
	// maxDeliveries bounds the deliveries remembered.
	maxDeliveries = 100000
)

// validSignature reports whether header, GitHub's X-Hub-Signature-256, is
// sha256= and the hex HMAC-SHA256 of body under secret.
func validSignature(secret, body []byte, header string) bool {
	if len(secret) == 0 {
		return false
	}
	hexsum, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return false
	}
	got, err := hex.DecodeString(hexsum)
	if err != nil || len(got) != sha256.Size {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}

// deliveries are the X-GitHub-Delivery ids the hook has handled, or is
// handling, each with when. They are in memory, so a restart forgets them;
// a repeated push of main's head then renders main again, which promote
// answers with alreadyPromoted.
type deliveries struct {
	mu   sync.Mutex
	seen map[string]time.Time
	now  func() time.Time
}

func newDeliveries() *deliveries {
	return &deliveries{seen: map[string]time.Time{}, now: time.Now}
}

// claim records id and reports true, or reports false if id is already
// recorded and not expired.
func (d *deliveries) claim(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if t, ok := d.seen[id]; ok && now.Sub(t) < deliveryTTL {
		return false
	}
	if len(d.seen) >= maxDeliveries {
		for k, t := range d.seen {
			if now.Sub(t) >= deliveryTTL {
				delete(d.seen, k)
			}
		}
		// Still full: forget the oldest.
		for len(d.seen) >= maxDeliveries {
			var oldest string
			var ot time.Time
			for k, t := range d.seen {
				if oldest == "" || t.Before(ot) {
					oldest, ot = k, t
				}
			}
			delete(d.seen, oldest)
		}
	}
	d.seen[id] = now
	return true
}

// release forgets id, so that GitHub's redelivery of a delivery the hook
// failed to act on is acted on.
func (d *deliveries) release(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.seen, id)
}

// Hook is the webhook's handler.
type Hook struct {
	// Secret returns the webhook's secret.
	Secret func() ([]byte, error)
	// Repository is the repository whose pushes count, owner/name.
	Repository string
	// Clusters are the clusters each push to main asks to render.
	Clusters []string
	// Signal asks for a render: signal-with-start of the cluster's
	// workflow.
	Signal func(context.Context, Request) error
	Log    *slog.Logger

	seen *deliveries
}

// pushEvent is what the hook reads of a push's payload.
type pushEvent struct {
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// hookResult is the hook's answer, as JSON, which GitHub shows with the
// delivery.
type hookResult struct {
	Result   string   `json:"result"`
	Detail   string   `json:"detail,omitempty"`
	Clusters []string `json:"clusters,omitempty"`
}

func (h *Hook) answer(w http.ResponseWriter, code int, res hookResult) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(res)
}

func (h *Hook) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		h.answer(w, http.StatusOK, hookResult{Result: "ok"})
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.answer(w, http.StatusMethodNotAllowed, hookResult{Result: "refused", Detail: "POST only"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPayload+1))
	if err != nil {
		h.answer(w, http.StatusBadRequest, hookResult{Result: "refused", Detail: "reading the body"})
		return
	}
	if len(body) > maxPayload {
		h.answer(w, http.StatusRequestEntityTooLarge, hookResult{Result: "refused", Detail: "payload too large"})
		return
	}
	secret, err := h.Secret()
	if err != nil {
		h.Log.Error("reading the webhook secret", "error", err)
		h.answer(w, http.StatusInternalServerError, hookResult{Result: "error", Detail: "no secret"})
		return
	}
	delivery := r.Header.Get("X-GitHub-Delivery")
	event := r.Header.Get("X-GitHub-Event")
	if !validSignature(secret, body, r.Header.Get("X-Hub-Signature-256")) {
		h.Log.Warn("refused: bad or missing signature", "delivery", delivery, "event", event, "remote", r.RemoteAddr)
		h.answer(w, http.StatusUnauthorized, hookResult{Result: "refused", Detail: "bad or missing X-Hub-Signature-256"})
		return
	}
	if delivery == "" || event == "" {
		h.answer(w, http.StatusBadRequest, hookResult{Result: "refused", Detail: "no X-GitHub-Delivery or X-GitHub-Event"})
		return
	}
	if !h.seen.claim(delivery) {
		h.Log.Warn("refused: delivery already handled", "delivery", delivery, "event", event)
		h.answer(w, http.StatusConflict, hookResult{Result: "refused", Detail: "delivery " + delivery + " already handled"})
		return
	}
	switch event {
	case "ping":
		h.Log.Info("ping", "delivery", delivery)
		h.answer(w, http.StatusOK, hookResult{Result: "pong"})
		return
	case "push":
	default:
		h.Log.Info("ignored", "delivery", delivery, "event", event)
		h.answer(w, http.StatusOK, hookResult{Result: "ignored", Detail: "event " + event})
		return
	}
	var p pushEvent
	if err := json.Unmarshal(body, &p); err != nil {
		h.seen.release(delivery)
		h.answer(w, http.StatusBadRequest, hookResult{Result: "refused", Detail: "payload is not a push event"})
		return
	}
	if why := ignorePush(p, h.Repository); why != "" {
		h.Log.Info("ignored", "delivery", delivery, "event", event, "ref", p.Ref, "repository", p.Repository.FullName, "why", why)
		h.answer(w, http.StatusOK, hookResult{Result: "ignored", Detail: why})
		return
	}
	for _, c := range h.Clusters {
		if err := h.Signal(r.Context(), Request{Cluster: c}); err != nil {
			// Forget the delivery, so GitHub's redelivery tries again.
			h.seen.release(delivery)
			h.Log.Error("signalling the workflow", "delivery", delivery, "cluster", c, "error", err)
			h.answer(w, http.StatusBadGateway, hookResult{Result: "error", Detail: "signalling " + WorkflowID(c) + " failed"})
			return
		}
	}
	h.Log.Info("render requested", "delivery", delivery, "after", p.After, "clusters", h.Clusters)
	h.answer(w, http.StatusAccepted, hookResult{Result: "render requested", Detail: "main's head", Clusters: h.Clusters})
}

// ignorePush is why a push starts no render, or empty if it does: a push to
// main of the repository that is not main's deletion.
func ignorePush(p pushEvent, repository string) string {
	switch {
	case !strings.EqualFold(p.Repository.FullName, repository):
		return "repository " + p.Repository.FullName + " is not " + repository
	case p.Ref != mainRef:
		return "ref " + p.Ref + " is not " + mainRef
	case p.Deleted:
		return "main was deleted"
	}
	return ""
}

func runHook(ctx context.Context, args []string, logger *slog.Logger) error {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	secretFile := os.Getenv("RENDER_HOOK_SECRET_FILE")
	repository := os.Getenv("RENDER_HOOK_REPOSITORY")
	address := os.Getenv("RENDER_HOOK_ADDRESS")
	if address == "" {
		address = ":8080"
	}
	var clusters []string
	for _, c := range strings.Split(os.Getenv("RENDER_HOOK_CLUSTERS"), ",") {
		if c = strings.TrimSpace(c); c == "" {
			continue
		}
		if err := (Request{Cluster: c}).validate(); err != nil {
			return fmt.Errorf("RENDER_HOOK_CLUSTERS: %w", err)
		}
		clusters = append(clusters, c)
	}
	if secretFile == "" || repository == "" || len(clusters) == 0 {
		return errors.New("RENDER_HOOK_SECRET_FILE, RENDER_HOOK_REPOSITORY and RENDER_HOOK_CLUSTERS must be set")
	}
	readSecret := func() ([]byte, error) {
		b, err := os.ReadFile(secretFile)
		if err != nil {
			return nil, err
		}
		s := []byte(strings.TrimSpace(string(b)))
		if len(s) == 0 {
			return nil, fmt.Errorf("%s is empty", secretFile)
		}
		return s, nil
	}
	if _, err := readSecret(); err != nil {
		return fmt.Errorf("the webhook secret: %w", err)
	}
	c, err := dial(logger)
	if err != nil {
		return err
	}
	defer c.Close()

	h := &Hook{
		Secret:     readSecret,
		Repository: repository,
		Clusters:   clusters,
		Log:        logger,
		seen:       newDeliveries(),
		Signal: func(ctx context.Context, req Request) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			run, err := c.SignalWithStartWorkflow(ctx, WorkflowID(req.Cluster), SignalName, req, startOptions(req.Cluster), WorkflowName, req)
			if err != nil {
				return err
			}
			logger.Info("signalled", "workflow", run.GetID(), "run", run.GetRunID())
			return nil
		},
	}
	srv := &http.Server{
		Addr:              address,
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("listening", "address", address, "repository", repository, "clusters", clusters)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return srv.Shutdown(shut)
}
