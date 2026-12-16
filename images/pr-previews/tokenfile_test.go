package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
