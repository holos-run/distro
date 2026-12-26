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
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The hook is render-worker hook: the receiver of GitHub's push webhooks for
// the distro (the Attested_Promotion planning project, interview Q5, Q5a and
// Q20) and for each site repository a target renders with (the
// Private_Site_Overlay planning project, render-on-a-push-to-garage-site).
// Each repository's webhook has a secret of its own. It checks GitHub's HMAC
// signature with each configured repository's secret, and the one whose
// secret signed the body is the repository the delivery is for: the
// payload's repository.full_name must then name it, or the push is ignored.
// It ignores every event but a push to that repository's main, drops a
// delivery it has already handled, and asks each target cluster of that
// repository, each target that renders with no site for the distro and each
// target that renders with the site for a site, for the heads: its workflow, promote-<cluster>, with
// signal-with-start, as render-worker start does. A target that renders with
// a site renders the distro commit the site pins, so a push to the distro
// changes nothing for it and asks for nothing.
//
// It signals for the heads, never the commit the payload names: the workflow
// resolves main, or the site's main and its pin, when it gets to the
// request, a request for the heads wins its coalescing, and promote checks
// the commits it renders whatever asked for them. So a payload cannot steer
// a render to any commit but the heads; the payload's repository and after
// are only matched and logged, and nothing else of it, no commit message,
// goes anywhere.
//
// It holds the webhook's secret and a Temporal client of its own, and
// nothing else: no registry token, no key, no Kubernetes API token. The
// client's role is write on the worker's Temporal namespace, but the
// distro's Temporal server lets a temporal-hook- client make no call but
// signal-with-start (images/temporal-server/authorizer.go).
//
// The environment, beside dial's TEMPORAL_*:
//
//	RENDER_HOOK_SECRET_FILE  the distro's webhook secret, read again for every request
//	RENDER_HOOK_REPOSITORY   the distro, whose pushes count, owner/name
//	RENDER_HOOK_CLUSTERS     the clusters to render, comma-separated
//	RENDER_HOOK_SITES        the site repositories, JSON: [{"repository": "<owner/name>",
//	                         "secretFile": "<file>", "clusters": ["<cluster>"]}], none by default
//	RENDER_HOOK_ADDRESS      where it listens, :8080 by default

const (
	// mainRef is the only ref whose push starts a render.
	mainRef = "refs/heads/main"
	// maxPayload is the most of a request's body the hook reads. GitHub
	// caps a payload at 25 MB, and a push's lists up to 2048 commits, so a
	// very large push can pass it: the hook answers 413, and the poll
	// schedule picks the push up instead.
	maxPayload = 5 << 20
	// maxInFlight is how many requests the hook reads at once; one more
	// is answered 503 at once. With maxPayload it bounds the bodies in
	// memory to 20 MB, well inside the pod's limit.
	maxInFlight = 4
	// signalTimeout bounds the signals of one request. It does not end
	// when GitHub hangs up, after 10 s, so a signal that started finishes;
	// with the server's ReadTimeout, 30 s, it keeps a request inside the
	// WriteTimeout, 60 s.
	signalTimeout = 20 * time.Second
	// maxLogged is the most of an unauthenticated header value logged.
	maxLogged = 64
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

// HookRepo is a repository whose pushes to main ask for renders.
type HookRepo struct {
	// Repository is its owner/name.
	Repository string
	// Secret returns its webhook's secret.
	Secret func() ([]byte, error)
	// Clusters are the clusters each push to its main asks to render.
	Clusters []string
}

// Hook is the webhook's handler.
type Hook struct {
	// Repos are the repositories whose pushes count, the distro first, each
	// with a secret of its own.
	Repos []HookRepo
	// Signal asks for a render: signal-with-start of the cluster's
	// workflow.
	Signal func(context.Context, Request) error
	Log    *slog.Logger

	seen *deliveries
	// inFlight holds a slot per request being read (maxInFlight).
	inFlight chan struct{}

	mu sync.Mutex
	// lastHead is the after of the last push the hook signalled for, by
	// repository.
	lastHead map[string]string
}

// newHook is a Hook with its delivery record and its request slots.
func newHook(h *Hook) *Hook {
	h.seen = newDeliveries()
	h.inFlight = make(chan struct{}, maxInFlight)
	h.lastHead = map[string]string{}
	return h
}

// signedBy is the repository whose secret signed body, or nil. A secret
// that cannot be read is an error only when no other secret signed it.
func (h *Hook) signedBy(body []byte, header string) (*HookRepo, error) {
	var errs []error
	for i := range h.Repos {
		r := &h.Repos[i]
		secret, err := r.Secret()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", r.Repository, err))
			continue
		}
		if validSignature(secret, body, header) {
			return r, nil
		}
	}
	return nil, errors.Join(errs...)
}

// clip is an unauthenticated value cut to maxLogged bytes for a log line.
func clip(v string) string {
	if len(v) > maxLogged {
		return v[:maxLogged] + "..."
	}
	return v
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
	select {
	case h.inFlight <- struct{}{}:
		defer func() { <-h.inFlight }()
	default:
		h.answer(w, http.StatusServiceUnavailable, hookResult{Result: "busy", Detail: "too many requests at once"})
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
	delivery := r.Header.Get("X-GitHub-Delivery")
	event := r.Header.Get("X-GitHub-Event")
	repo, err := h.signedBy(body, r.Header.Get("X-Hub-Signature-256"))
	if repo == nil && err != nil {
		h.Log.Error("reading the webhook secrets", "error", err)
		h.answer(w, http.StatusInternalServerError, hookResult{Result: "error", Detail: "no secret"})
		return
	}
	if repo == nil {
		h.Log.Warn("refused: bad or missing signature", "delivery", clip(delivery), "event", clip(event), "remote", r.RemoteAddr)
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
		h.Log.Info("ping", "delivery", delivery, "repository", repo.Repository)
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
	if why := ignorePush(p, repo.Repository); why != "" {
		h.Log.Info("ignored", "delivery", delivery, "event", event, "ref", p.Ref, "repository", p.Repository.FullName, "why", why)
		h.answer(w, http.StatusOK, hookResult{Result: "ignored", Detail: why})
		return
	}
	if len(repo.Clusters) == 0 {
		why := "no cluster renders " + repo.Repository + "'s main: each renders the commit its site pins"
		h.Log.Info("ignored", "delivery", delivery, "repository", repo.Repository, "after", p.After, "why", why)
		h.answer(w, http.StatusOK, hookResult{Result: "ignored", Detail: why})
		return
	}
	// The signed body's ref and after, beside the delivery's id: a replay
	// of a signed push under a new id, or a second push of the head already
	// asked for, starts nothing.
	pushKey := "push " + strings.ToLower(repo.Repository) + " " + p.Ref + " " + p.After
	h.mu.Lock()
	again := p.After != "" && p.After == h.lastHead[repo.Repository]
	h.mu.Unlock()
	if again || !h.seen.claim(pushKey) {
		h.Log.Warn("ignored: head already asked for", "delivery", delivery, "repository", repo.Repository, "after", p.After)
		h.answer(w, http.StatusOK, hookResult{Result: "ignored", Detail: "main's head " + p.After + " of " + repo.Repository + " already asked for"})
		return
	}
	// The signals outlive GitHub's hang-up, within signalTimeout.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), signalTimeout)
	defer cancel()
	for _, c := range repo.Clusters {
		if err := h.Signal(ctx, Request{Cluster: c}); err != nil {
			// Forget the delivery and the push, so GitHub's redelivery
			// tries again.
			h.seen.release(delivery)
			h.seen.release(pushKey)
			h.Log.Error("signalling the workflow", "delivery", delivery, "cluster", c, "error", err)
			h.answer(w, http.StatusBadGateway, hookResult{Result: "error", Detail: "signalling " + WorkflowID(c) + " failed"})
			return
		}
	}
	h.mu.Lock()
	h.lastHead[repo.Repository] = p.After
	h.mu.Unlock()
	h.Log.Info("render requested", "delivery", delivery, "repository", repo.Repository, "after", p.After, "clusters", repo.Clusters)
	h.answer(w, http.StatusAccepted, hookResult{Result: "render requested", Detail: "the heads", Clusters: repo.Clusters})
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

// hookSite is a site repository of RENDER_HOOK_SITES.
type hookSite struct {
	Repository string   `json:"repository"`
	SecretFile string   `json:"secretFile"`
	Clusters   []string `json:"clusters"`
}

// secretReader reads a webhook secret from file, again for every request.
func secretReader(file string) func() ([]byte, error) {
	return func() ([]byte, error) {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		s := []byte(strings.TrimSpace(string(b)))
		if len(s) == 0 {
			return nil, fmt.Errorf("%s is empty", file)
		}
		return s, nil
	}
}

// hookRepos reads the repositories from the environment: the distro, with
// every cluster that renders with no site, then each site with its own.
func hookRepos(getenv func(string) string) ([]HookRepo, error) {
	secretFile := getenv("RENDER_HOOK_SECRET_FILE")
	repository := getenv("RENDER_HOOK_REPOSITORY")
	clusters, err := clusterList(getenv("RENDER_HOOK_CLUSTERS"))
	if err != nil {
		return nil, fmt.Errorf("RENDER_HOOK_CLUSTERS: %w", err)
	}
	if secretFile == "" || repository == "" || len(clusters) == 0 {
		return nil, errors.New("RENDER_HOOK_SECRET_FILE, RENDER_HOOK_REPOSITORY and RENDER_HOOK_CLUSTERS must be set")
	}
	repos := []HookRepo{{Repository: repository, Secret: secretReader(secretFile), Clusters: slices.Clone(clusters)}}
	files := map[string]bool{secretFile: true}
	if v := getenv("RENDER_HOOK_SITES"); v != "" {
		var sites []hookSite
		d := json.NewDecoder(strings.NewReader(v))
		d.DisallowUnknownFields()
		if err := d.Decode(&sites); err != nil {
			return nil, fmt.Errorf("RENDER_HOOK_SITES: %w", err)
		}
		for _, s := range sites {
			if s.Repository == "" || s.SecretFile == "" || len(s.Clusters) == 0 || strings.Count(s.Repository, "/") != 1 {
				return nil, fmt.Errorf("RENDER_HOOK_SITES: %+v needs a repository, owner/name, a secretFile and clusters", s)
			}
			for _, r := range repos {
				if strings.EqualFold(r.Repository, s.Repository) {
					return nil, fmt.Errorf("RENDER_HOOK_SITES: %s twice", s.Repository)
				}
			}
			// A secret of its own: a repository's admins could otherwise
			// sign a push of another.
			if files[s.SecretFile] {
				return nil, fmt.Errorf("RENDER_HOOK_SITES: %s shares its secret file with another repository", s.Repository)
			}
			files[s.SecretFile] = true
			for _, c := range s.Clusters {
				if err := (Request{Cluster: c}).validate(); err != nil {
					return nil, fmt.Errorf("RENDER_HOOK_SITES: %w", err)
				}
				if !slices.Contains(clusters, c) {
					return nil, fmt.Errorf("RENDER_HOOK_SITES: %s is not one of RENDER_HOOK_CLUSTERS", c)
				}
			}
			repos[0].Clusters = slices.DeleteFunc(repos[0].Clusters, func(c string) bool { return slices.Contains(s.Clusters, c) })
			repos = append(repos, HookRepo{Repository: s.Repository, Secret: secretReader(s.SecretFile), Clusters: s.Clusters})
		}
	}
	// The distro's secret must be there. A site's may come later: until a
	// platform owner makes it, a delivery for the site is refused and the
	// distro's are taken.
	if _, err := repos[0].Secret(); err != nil {
		return nil, fmt.Errorf("the webhook secret of %s: %w", repos[0].Repository, err)
	}
	return repos, nil
}

func clusterList(v string) ([]string, error) {
	var clusters []string
	for _, c := range strings.Split(v, ",") {
		if c = strings.TrimSpace(c); c == "" {
			continue
		}
		if err := (Request{Cluster: c}).validate(); err != nil {
			return nil, err
		}
		clusters = append(clusters, c)
	}
	return clusters, nil
}

func runHook(ctx context.Context, args []string, logger *slog.Logger) error {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return err
	}
	address := os.Getenv("RENDER_HOOK_ADDRESS")
	if address == "" {
		address = ":8080"
	}
	repos, err := hookRepos(os.Getenv)
	if err != nil {
		return err
	}
	c, err := dial(logger)
	if err != nil {
		return err
	}
	defer c.Close()

	h := newHook(&Hook{
		Repos: repos,
		Log:   logger,
		Signal: func(ctx context.Context, req Request) error {
			run, err := c.SignalWithStartWorkflow(ctx, WorkflowID(req.Cluster), SignalName, req, startOptions(req.Cluster), WorkflowName, req)
			if err != nil {
				return err
			}
			logger.Info("signalled", "workflow", run.GetID(), "run", run.GetRunID())
			return nil
		},
	})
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
	for _, r := range repos {
		logger.Info("repository", "repository", r.Repository, "clusters", r.Clusters)
		if _, err := r.Secret(); err != nil {
			logger.Warn("no webhook secret yet: its deliveries are refused", "repository", r.Repository, "error", err)
		}
	}
	logger.Info("listening", "address", address)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return srv.Shutdown(shut)
}
