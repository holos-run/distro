package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

var (
	hookSecret = []byte("a-webhook-secret")
	siteSecret = []byte("the-site-webhook-secret")
)

func sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

type hookEnv struct {
	h       *Hook
	signals []Request
	fail    error
}

func newHookEnv() *hookEnv {
	e := &hookEnv{}
	e.h = newHook(&Hook{
		Repos: []HookRepo{
			{Repository: "holos-run/distro", Secret: func() ([]byte, error) { return hookSecret, nil }, Clusters: []string{"marina"}},
			{Repository: "holos-run/garage-site", Secret: func() ([]byte, error) { return siteSecret, nil }, Clusters: []string{"marina"}},
		},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Signal: func(ctx context.Context, r Request) error {
			if e.fail != nil {
				return e.fail
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			e.signals = append(e.signals, r)
			return nil
		},
	})
	return e
}

func push(ref string) string { return pushOf(ref, commitB) }

func pushOf(ref, after string) string {
	return `{"ref":"` + ref + `","before":"` + commitA + `","after":"` + after +
		`","deleted":false,"repository":{"full_name":"holos-run/distro"}}`
}

// send posts body as event and delivery, signed with secret unless
// signature is given.
func (e *hookEnv) send(event, delivery, body string, signature *string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/github", strings.NewReader(body))
	r.Header.Set("X-GitHub-Event", event)
	r.Header.Set("X-GitHub-Delivery", delivery)
	if signature == nil {
		r.Header.Set("X-Hub-Signature-256", sign(hookSecret, []byte(body)))
	} else if *signature != "" {
		r.Header.Set("X-Hub-Signature-256", *signature)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func ptr(s string) *string { return &s }

func TestValidSignature(t *testing.T) {
	body := []byte(push(mainRef))
	good := sign(hookSecret, body)
	for name, tc := range map[string]struct {
		secret []byte
		header string
		want   bool
	}{
		"valid":          {hookSecret, good, true},
		"missing":        {hookSecret, "", false},
		"other secret":   {hookSecret, sign([]byte("another"), body), false},
		"sha1 prefix":    {hookSecret, "sha1=" + strings.TrimPrefix(good, "sha256="), false},
		"no prefix":      {hookSecret, strings.TrimPrefix(good, "sha256="), false},
		"not hex":        {hookSecret, "sha256=zz", false},
		"short":          {hookSecret, good[:len(good)-2], false},
		"no secret":      {nil, good, false},
		"tampered digit": {hookSecret, good[:len(good)-1] + map[bool]string{true: "0", false: "1"}[good[len(good)-1] != '0'], false},
	} {
		if got := validSignature(tc.secret, body, tc.header); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
	// A valid signature of another body is refused.
	if validSignature(hookSecret, []byte(push("refs/heads/other")), good) {
		t.Error("a signature of another body was accepted")
	}
}

func TestHookSignature(t *testing.T) {
	for name, sig := range map[string]*string{
		"missing": ptr(""),
		"invalid": ptr(sign([]byte("wrong"), []byte(push(mainRef)))),
	} {
		e := newHookEnv()
		if w := e.send("push", "d-"+name, push(mainRef), sig); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d, want 401", name, w.Code)
		}
		if len(e.signals) != 0 {
			t.Errorf("%s: signalled", name)
		}
		// An unsigned request does not use up the delivery.
		if w := e.send("push", "d-"+name, push(mainRef), nil); w.Code != http.StatusAccepted {
			t.Errorf("%s: the signed delivery after it: %d, want 202", name, w.Code)
		}
	}
	e := newHookEnv()
	if w := e.send("push", "d-valid", push(mainRef), nil); w.Code != http.StatusAccepted {
		t.Fatalf("valid: %d %s", w.Code, w.Body)
	}
	// main's head, not the payload's after.
	if len(e.signals) != 1 || e.signals[0] != (Request{Cluster: "marina"}) {
		t.Errorf("signals %+v, want one for marina's main head", e.signals)
	}
}

func TestHookFiltersEvents(t *testing.T) {
	other := `{"ref":"refs/heads/main","after":"` + commitB + `","repository":{"full_name":"someone/fork"}}`
	deleted := `{"ref":"refs/heads/main","after":"0000000000000000000000000000000000000000","deleted":true,"repository":{"full_name":"holos-run/distro"}}`
	for name, tc := range map[string]struct {
		event, body string
		code        int
		signalled   bool
	}{
		"ping":           {"ping", `{"zen":"z","hook_id":1}`, http.StatusOK, false},
		"pull request":   {"pull_request", push(mainRef), http.StatusOK, false},
		"another branch": {"push", push("refs/heads/feature"), http.StatusOK, false},
		"main as a tag":  {"push", push("refs/tags/main"), http.StatusOK, false},
		"tag":            {"push", push("refs/tags/v1.0.0"), http.StatusOK, false},
		"other repo":     {"push", other, http.StatusOK, false},
		"main deleted":   {"push", deleted, http.StatusOK, false},
		"not json":       {"push", `not json`, http.StatusBadRequest, false},
		"push to main":   {"push", push(mainRef), http.StatusAccepted, true},
		"push, any case": {"push", strings.Replace(push(mainRef), "holos-run/distro", "Holos-Run/Distro", 1), http.StatusAccepted, true},
	} {
		e := newHookEnv()
		w := e.send(tc.event, "d", tc.body, nil)
		if w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", name, w.Code, w.Body, tc.code)
		}
		if got := len(e.signals) > 0; got != tc.signalled {
			t.Errorf("%s: signalled %v, want %v", name, got, tc.signalled)
		}
	}
}

func TestHookMethodsAndHealth(t *testing.T) {
	e := newHookEnv()
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/github", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", w.Code)
	}
	w = httptest.NewRecorder()
	e.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if w.Code != http.StatusOK {
		t.Errorf("healthz: %d", w.Code)
	}
}

func TestHookDedupe(t *testing.T) {
	e := newHookEnv()
	if w := e.send("push", "d1", push(mainRef), nil); w.Code != http.StatusAccepted {
		t.Fatalf("first: %d", w.Code)
	}
	// GitHub's redelivery keeps the delivery's id.
	if w := e.send("push", "d1", push(mainRef), nil); w.Code != http.StatusConflict {
		t.Errorf("replay: %d, want 409", w.Code)
	}
	// The same signed push under a fresh id, a replay GitHub never sent,
	// starts nothing: the body's ref and after are remembered too.
	if w := e.send("push", "d2", push(mainRef), nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "already asked for") {
		t.Errorf("replay under a fresh id: %d %s, want 200 ignored", w.Code, w.Body)
	}
	// A new head is asked for.
	if w := e.send("push", "d2b", pushOf(mainRef, commitC), nil); w.Code != http.StatusAccepted {
		t.Errorf("a new head: %d", w.Code)
	}
	if len(e.signals) != 2 {
		t.Errorf("%d signals, want 2", len(e.signals))
	}
	// An ignored delivery is remembered too.
	e.send("push", "d3", push("refs/heads/feature"), nil)
	if w := e.send("push", "d3", push("refs/heads/feature"), nil); w.Code != http.StatusConflict {
		t.Errorf("replayed ignored delivery: %d, want 409", w.Code)
	}
	// A request with no delivery id is refused.
	if w := e.send("push", "", push(mainRef), nil); w.Code != http.StatusBadRequest {
		t.Errorf("no delivery: %d, want 400", w.Code)
	}
}

func TestHookSignalFailureAllowsRedelivery(t *testing.T) {
	e := newHookEnv()
	e.fail = errors.New("temporal is down")
	if w := e.send("push", "d1", push(mainRef), nil); w.Code != http.StatusBadGateway {
		t.Fatalf("failing signal: %d, want 502", w.Code)
	}
	e.fail = nil
	if w := e.send("push", "d1", push(mainRef), nil); w.Code != http.StatusAccepted {
		t.Errorf("redelivery after a failure: %d, want 202", w.Code)
	}
}

func TestDeliveriesExpireAndBound(t *testing.T) {
	d := newDeliveries()
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	d.now = func() time.Time { return now }
	if !d.claim("a") || d.claim("a") {
		t.Fatal("claim")
	}
	now = now.Add(deliveryTTL)
	if !d.claim("a") {
		t.Error("an expired delivery is still remembered")
	}
	for i := 0; i < maxDeliveries+10; i++ {
		now = now.Add(time.Millisecond)
		d.claim(strconv.Itoa(i))
	}
	if len(d.seen) > maxDeliveries {
		t.Errorf("%d remembered, more than %d", len(d.seen), maxDeliveries)
	}
}

// TestHookLastHead: a push whose after is the head last asked for starts
// nothing, even under another ref key, such as a re-sent body that
// differs only in fields the hook does not read.
func TestHookLastHead(t *testing.T) {
	e := newHookEnv()
	e.send("push", "a", pushOf(mainRef, commitC), nil)
	body := strings.Replace(pushOf(mainRef, commitC), `"before":"`+commitA, `"before":"`+commitB, 1)
	if w := e.send("push", "b", body, nil); w.Code != http.StatusOK {
		t.Errorf("same head again: %d, want 200", w.Code)
	}
	if len(e.signals) != 1 {
		t.Errorf("%d signals, want 1", len(e.signals))
	}
}

// TestHookSignalOutlivesHangUp: GitHub hangs up after 10 s; the signal's
// context is not the request's, so it is not cancelled with it.
func TestHookSignalOutlivesHangUp(t *testing.T) {
	e := newHookEnv()
	body := push(mainRef)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest(http.MethodPost, "/github", strings.NewReader(body)).WithContext(ctx)
	r.Header.Set("X-GitHub-Event", "push")
	r.Header.Set("X-GitHub-Delivery", "hangup")
	r.Header.Set("X-Hub-Signature-256", sign(hookSecret, []byte(body)))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != http.StatusAccepted || len(e.signals) != 1 {
		t.Errorf("%d, %d signals: want 202 and one signal", w.Code, len(e.signals))
	}
}

// TestHookInFlight: past maxInFlight requests at once, the next is
// answered 503 before its body is read.
func TestHookInFlight(t *testing.T) {
	e := newHookEnv()
	for i := 0; i < maxInFlight; i++ {
		e.h.inFlight <- struct{}{}
	}
	if w := e.send("push", "busy", push(mainRef), nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("%d, want 503", w.Code)
	}
	<-e.h.inFlight
	if w := e.send("push", "busy", push(mainRef), nil); w.Code != http.StatusAccepted {
		t.Errorf("with a slot free: %d, want 202", w.Code)
	}
}

func TestClip(t *testing.T) {
	if got := clip(strings.Repeat("x", 1000)); len(got) != maxLogged+3 {
		t.Errorf("clip gave %d bytes", len(got))
	}
	if clip("short") != "short" {
		t.Error("clip changed a short value")
	}
}
