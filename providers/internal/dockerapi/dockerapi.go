// Package dockerapi is the Docker Engine API's transport, over HTTP on the
// local daemon's unix socket with net/http alone: the calls, their errors and
// streamed answers. The Docker compute provider (providers/docker) and the
// plain registry beside it (providers/plainregistry) each keep the parts of
// the API's types they read and write.
package dockerapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// APIVersion is the Docker Engine API version every call names. 1.44 is
// Docker 25, and the oldest version Docker 29 still serves, so the calls run
// against every Docker from 25 on and mean the same on each.
const APIVersion = "v1.44"

// DefaultSocket is the rootful Docker daemon's socket.
const DefaultSocket = "/var/run/docker.sock"

// Client is a Docker Engine API client over HTTP, which is all the API is:
// the Docker provider and the plain registry need a dozen calls between them,
// and the module takes no dependency for them (docs/go-module.md).
type Client struct {
	base string
	hc   *http.Client
}

// New returns a Client for the Docker daemon at the socket.
func New(socket string) *Client {
	return NewHTTP("http://docker", unixClient(socket))
}

// NewHTTP returns a Client for the Docker Engine API at baseURL, through hc.
// It is for tests, which serve a fake API over TCP.
func NewHTTP(baseURL string, hc *http.Client) *Client {
	return &Client{base: strings.TrimSuffix(baseURL, "/"), hc: hc}
}

// SocketHost returns the socket path of a DOCKER_HOST value: the default
// socket for an empty one, the path of a unix:// one. Any other, such as
// tcp:// or ssh://, is refused: the Docker provider checks the host's routes,
// ports and memory as the machine it runs on sees them, and the plain
// registry publishes its port on that machine's loopback, so its Docker must
// be that machine's.
func SocketHost(dockerHost string) (string, error) {
	if dockerHost == "" {
		return DefaultSocket, nil
	}
	path, ok := strings.CutPrefix(dockerHost, "unix://")
	if !ok || path == "" {
		return "", fmt.Errorf("DOCKER_HOST %q: want unix:///path/to/docker.sock, the Docker of this machine", dockerHost)
	}
	return path, nil
}

// unixClient is an HTTP client that reaches the daemon over its socket.
func unixClient(socket string) *http.Client {
	return &http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
		DisableCompression: true,
	}}
}

// APIError is an answer of the daemon other than success.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("docker: %d %s: %s", e.Status, http.StatusText(e.Status), e.Message)
}

// NotFound reports whether err is the daemon's 404.
func NotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// Do sends one call and decodes a JSON answer into out, when out is not nil.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body, out any) error {
	resp, err := c.send(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	return nil
}

// Stream sends one call whose answer is a stream of JSON messages, as an
// image pull's is, reads it to its end, and fails on a message that carries
// an error, which the daemon sends after its 200.
func (c *Client) Stream(ctx context.Context, method, path string, query url.Values) error {
	resp, err := c.send(ctx, method, path, query, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	dec := json.NewDecoder(bufio.NewReader(resp.Body))
	for {
		var msg struct {
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if err := dec.Decode(&msg); err == io.EOF {
			return nil
		} else if err != nil {
			return fmt.Errorf("docker: %s %s: %w", method, path, err)
		}
		if msg.Error != "" {
			return fmt.Errorf("docker: %s %s: %s", method, path, msg.Error)
		}
	}
}

func (c *Client) send(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	u := c.base + "/" + APIVersion + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("docker: %s %s: %w", method, path, err)
	}
	if resp.StatusCode >= 300 && resp.StatusCode != http.StatusNotModified {
		defer resp.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var m struct {
			Message string `json:"message"`
		}
		msg := strings.TrimSpace(string(data))
		if json.Unmarshal(data, &m) == nil && m.Message != "" {
			msg = m.Message
		}
		return nil, &APIError{Status: resp.StatusCode, Message: msg}
	}
	return resp, nil
}
