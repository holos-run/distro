package main

import (
	"fmt"
	"net/http"
)

// tokenFileTransport authorizes each request with the token in a file,
// read again for every request, so a token that something else refreshes
// in the file, such as a mounted Secret, takes effect without a restart.
type tokenFileTransport struct {
	Path string
	// Base sends the request; nil is http.DefaultTransport.
	Base http.RoundTripper
}

func (t *tokenFileTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	token, err := readSecret(t.Path)
	if err != nil {
		// A RoundTripper closes the body, even on an error.
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, fmt.Errorf("the GitHub token: %w", err)
	}
	// A RoundTripper must not change the request it is given.
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+string(token))
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}
