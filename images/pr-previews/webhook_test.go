package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var testSecret = []byte("webhook-secret")

func sign(secret []byte, body string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestValidSignature(t *testing.T) {
	body := []byte(`{"action":"opened"}`)
	good := sign(testSecret, string(body))
	tests := []struct {
		name   string
		secret []byte
		body   []byte
		header string
		want   bool
	}{
		{name: "good", secret: testSecret, body: body, header: good, want: true},
		{name: "missing", secret: testSecret, body: body, header: ""},
		{name: "other secret", secret: testSecret, body: body, header: sign([]byte("other"), string(body))},
		{name: "body changed", secret: testSecret, body: []byte(`{"action":"closed"}`), header: good},
		{name: "sha1 prefix", secret: testSecret, body: body, header: "sha1=" + strings.TrimPrefix(good, "sha256=")},
		{name: "not hex", secret: testSecret, body: body, header: "sha256=zz"},
		{name: "short", secret: testSecret, body: body, header: good[:len(good)-2]},
		{name: "empty secret", secret: nil, body: body, header: sign(nil, string(body))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validSignature(tt.secret, tt.body, tt.header); got != tt.want {
				t.Errorf("validSignature = %v, want %v", got, tt.want)
			}
		})
	}
}

func prPayload(repo string, n int) string {
	return `{"action":"synchronize","number":` + strconv.Itoa(n) + `,"repository":{"full_name":"` + repo + `"}}`
}

// TestReceiver sends deliveries to one receiver in order, so a replay
// follows the delivery it replays.
func TestReceiver(t *testing.T) {
	var enqueued []int
	h := NewReceiver(Receiver{
		Secret:     func() ([]byte, error) { return testSecret, nil },
		Repository: testRepo,
		Enqueue:    func(n int) { enqueued = append(enqueued, n) },
		Log:        slog.New(slog.DiscardHandler),
	})
	good := prPayload(testRepo, 12)
	tests := []struct {
		name      string
		method    string
		delivery  string
		event     string
		body      string
		signature string
		wantCode  int
		wantQueue []int
	}{
		{name: "good", delivery: "d1", event: "pull_request", body: good, signature: sign(testSecret, good), wantCode: http.StatusAccepted, wantQueue: []int{12}},
		{name: "redelivery", delivery: "d1", event: "pull_request", body: good, signature: sign(testSecret, good), wantCode: http.StatusOK},
		{name: "bad signature", delivery: "d2", event: "pull_request", body: good, signature: sign([]byte("wrong"), good), wantCode: http.StatusUnauthorized},
		{name: "missing signature", delivery: "d3", event: "pull_request", body: good, wantCode: http.StatusUnauthorized},
		{name: "other repository", delivery: "d4", event: "pull_request", body: prPayload("someone/onyx-foss", 13), signature: sign(testSecret, prPayload("someone/onyx-foss", 13)), wantCode: http.StatusForbidden},
		{name: "ping", delivery: "d5", event: "ping", body: `{"zen":"hi"}`, signature: sign(testSecret, `{"zen":"hi"}`), wantCode: http.StatusOK},
		{name: "other event", delivery: "d6", event: "issues", body: `{}`, signature: sign(testSecret, `{}`), wantCode: http.StatusOK},
		{name: "no delivery id", event: "pull_request", body: good, signature: sign(testSecret, good), wantCode: http.StatusBadRequest},
		{name: "not a pull request", delivery: "d7", event: "pull_request", body: `{"action":"opened"}`, signature: sign(testSecret, `{"action":"opened"}`), wantCode: http.StatusBadRequest},
		{name: "GET", method: http.MethodGet, wantCode: http.StatusMethodNotAllowed},
		{name: "second delivery for the same pull request", delivery: "d8", event: "pull_request", body: good, signature: sign(testSecret, good), wantCode: http.StatusAccepted, wantQueue: []int{12}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enqueued = nil
			method := tt.method
			if method == "" {
				method = http.MethodPost
			}
			req := httptest.NewRequest(method, "/webhook", strings.NewReader(tt.body))
			for k, v := range map[string]string{"X-GitHub-Delivery": tt.delivery, "X-GitHub-Event": tt.event, "X-Hub-Signature-256": tt.signature} {
				if v != "" {
					req.Header.Set(k, v)
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.wantCode {
				t.Errorf("code = %d, want %d (%s)", rec.Code, tt.wantCode, rec.Body)
			}
			if !slices.Equal(enqueued, tt.wantQueue) {
				t.Errorf("enqueued %v, want %v", enqueued, tt.wantQueue)
			}
		})
	}
}

func TestReceiverSecretError(t *testing.T) {
	h := NewReceiver(Receiver{
		Secret:     func() ([]byte, error) { return nil, errors.New("no file") },
		Repository: testRepo,
		Enqueue:    func(int) { t.Error("enqueued without a secret") },
		Log:        slog.New(slog.DiscardHandler),
	})
	req := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("code = %d, want 500", rec.Code)
	}
}

func TestDeliveriesBounded(t *testing.T) {
	d := newDeliveries(2)
	steps := []struct {
		id   string
		want bool
	}{
		{"a", true},
		{"b", true},
		{"a", false},
		{"c", true}, // forgets a, the oldest
		{"b", false},
		{"a", true},
	}
	for i, s := range steps {
		if got := d.add(s.id); got != s.want {
			t.Errorf("step %d: add(%q) = %v, want %v", i, s.id, got, s.want)
		}
	}
	if len(d.seen) != 2 || len(d.order) != 2 {
		t.Errorf("remembers %d (%d in order), want 2", len(d.seen), len(d.order))
	}
}
