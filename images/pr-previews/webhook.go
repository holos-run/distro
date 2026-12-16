package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
)

const (
	// maxPayload is the most of a delivery's body the receiver reads. A
	// pull_request payload is tens of kilobytes.
	maxPayload = 1 << 20
	// maxDeliveries is how many delivery IDs the receiver remembers.
	maxDeliveries = 10000
	// maxLogged is the most of an unauthenticated header logged.
	maxLogged = 64
)

// validSignature reports whether header, GitHub's X-Hub-Signature-256, is
// sha256= and the hex HMAC-SHA256 of body under secret. The comparison is
// constant-time.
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

// deliveries is a bounded set of the X-GitHub-Delivery IDs seen, so a
// redelivery is not queued twice. When full it forgets the oldest. It is in
// memory, so a restart forgets them all.
type deliveries struct {
	mu    sync.Mutex
	max   int
	seen  map[string]bool
	order []string
}

func newDeliveries(max int) *deliveries {
	return &deliveries{max: max, seen: make(map[string]bool, max)}
}

// add records id and reports true, or reports false if id was seen.
func (d *deliveries) add(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen[id] {
		return false
	}
	if len(d.order) >= d.max {
		delete(d.seen, d.order[0])
		d.order = d.order[1:]
	}
	d.seen[id] = true
	d.order = append(d.order, id)
	return true
}

// pullRequestEvent is what the receiver reads of a pull_request payload.
type pullRequestEvent struct {
	Action     string `json:"action"`
	Number     int    `json:"number"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// Receiver takes GitHub's pull_request deliveries and enqueues the number of
// the pull request. It decides nothing else: the reconcile reads the pull
// request from GitHub, so a payload cannot steer what is previewed.
type Receiver struct {
	// Secret returns the webhook's secret.
	Secret func() ([]byte, error)
	// Repository is the fork, owner/name.
	Repository string
	// Enqueue adds a pull request's number to the queue.
	Enqueue func(n int)
	Log     *slog.Logger

	seen *deliveries
}

// NewReceiver returns a Receiver that remembers maxDeliveries deliveries.
func NewReceiver(r Receiver) *Receiver {
	r.seen = newDeliveries(maxDeliveries)
	return &r
}

func clip(v string) string {
	if len(v) > maxLogged {
		return v[:maxLogged] + "..."
	}
	return v
}

func answer(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, msg+"\n")
}

func (h *Receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		answer(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPayload+1))
	if err != nil {
		answer(w, http.StatusBadRequest, "reading the body failed")
		return
	}
	if len(body) > maxPayload {
		answer(w, http.StatusRequestEntityTooLarge, "payload too large")
		return
	}
	secret, err := h.Secret()
	if err != nil {
		h.Log.Error("reading the webhook secret", "error", err)
		answer(w, http.StatusInternalServerError, "no secret")
		return
	}
	delivery := r.Header.Get("X-GitHub-Delivery")
	event := r.Header.Get("X-GitHub-Event")
	if !validSignature(secret, body, r.Header.Get("X-Hub-Signature-256")) {
		h.Log.Warn("refused delivery: bad or missing signature", "delivery", clip(delivery), "event", clip(event), "remote", r.RemoteAddr)
		answer(w, http.StatusUnauthorized, "bad or missing X-Hub-Signature-256")
		return
	}
	if delivery == "" || event == "" {
		answer(w, http.StatusBadRequest, "no X-GitHub-Delivery or X-GitHub-Event")
		return
	}
	// The delivery ID is outside the signature, so this only saves the
	// work of a redelivery; it is no defence against a replay. The
	// defence is that a delivery does nothing but queue a pull request.
	if !h.seen.add(delivery) {
		h.Log.Info("ignored delivery: already handled", "delivery", delivery, "event", event)
		answer(w, http.StatusOK, "delivery already handled")
		return
	}
	if event != "pull_request" {
		h.Log.Info("ignored delivery", "delivery", delivery, "event", event)
		answer(w, http.StatusOK, "ignored event "+event)
		return
	}
	var e pullRequestEvent
	if err := json.Unmarshal(body, &e); err != nil || e.Number <= 0 {
		answer(w, http.StatusBadRequest, "payload is not a pull_request event")
		return
	}
	if !strings.EqualFold(e.Repository.FullName, h.Repository) {
		h.Log.Warn("refused delivery: other repository", "delivery", delivery, "repository", clip(e.Repository.FullName))
		answer(w, http.StatusForbidden, "repository is not "+h.Repository)
		return
	}
	h.Enqueue(e.Number)
	h.Log.Info("enqueued", "delivery", delivery, "pr", e.Number, "action", e.Action)
	answer(w, http.StatusAccepted, "enqueued")
}
