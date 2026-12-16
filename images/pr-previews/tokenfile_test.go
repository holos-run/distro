package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTokenFileTransport(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "token")
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hc := &http.Client{Transport: &tokenFileTransport{Path: path}}
	get := func() error {
		t.Helper()
		resp, err := hc.Get(srv.URL)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	}

	write("ghs_one\n")
	if err := get(); err != nil {
		t.Fatal(err)
	}
	if got != "Bearer ghs_one" {
		t.Errorf("Authorization = %q, want the first token", got)
	}
	// A refreshed token is used by the next request, with no restart.
	write("ghs_two")
	if err := get(); err != nil {
		t.Fatal(err)
	}
	if got != "Bearer ghs_two" {
		t.Errorf("Authorization = %q, want the refreshed token", got)
	}
	// An empty file fails the request rather than sending it unsigned.
	write("")
	got = "unsent"
	if err := get(); err == nil {
		t.Error("an empty token file was accepted")
	}
	if got != "unsent" {
		t.Errorf("a request was sent without a token: %q", got)
	}
}

// closeRecorder records that the transport closed a request's body.
type closeRecorder struct {
	io.Reader
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}

// TestTokenFileTransportClosesBody checks that a request it cannot send,
// for want of a token, has its body closed, as a RoundTripper must.
func TestTokenFileTransportClosesBody(t *testing.T) {
	tr := &tokenFileTransport{Path: filepath.Join(t.TempDir(), "missing")}
	body := &closeRecorder{Reader: strings.NewReader("{}")}
	req, err := http.NewRequest(http.MethodPost, "http://example.invalid/", body)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tr.RoundTrip(req); err == nil {
		t.Fatal("a request with no token file was sent")
	}
	if !body.closed {
		t.Error("the request's body was not closed")
	}
}
