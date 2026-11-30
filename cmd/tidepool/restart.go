package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The restart's state, in the state directory.
const (
	// restartedFile marks a cluster whose machines started since the last
	// up that ended, until a wait ends with the mesh repaired.
	restartedFile = "restarted"
	// upDoneFile holds when the last wait ended with every Application
	// Synced and Healthy. A machine that started after it was restarted,
	// whoever started it: up, talosvm create, docker start or Docker's
	// live restore.
	upDoneFile = "up-completed"
)

// restartMark is restartedFile's content: when the first machine of the
// restart started, which is the restart, when the last one did, when the
// wait made the ambient pods again, once it has, and when Keycloak first
// answered through the ingress gateway after that. Every pod created before
// Started is from before the restart.
type restartMark struct {
	Started  time.Time  `json:"started"`
	Last     time.Time  `json:"last,omitzero"`
	Repaired *time.Time `json:"repaired,omitempty"`
	Answered *time.Time `json:"answered,omitempty"`
}

// last is when the last machine of the restart started: a mark from before
// it held Last has Started alone.
func (m restartMark) last() time.Time {
	if m.Last.IsZero() {
		return m.Started
	}
	return m.Last
}

func (u *up) readMark() (*restartMark, error) {
	data, err := os.ReadFile(filepath.Join(u.stateDir, restartedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m restartMark
	if err := json.Unmarshal(data, &m); err != nil {
		// A mark from before it held JSON: a restart with no time, which
		// detectRestart gives the machines' starts.
		return &restartMark{}, nil
	}
	return &m, nil
}

func (u *up) writeMark(m restartMark) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(u.stateDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(u.stateDir, restartedFile), append(data, '\n'), 0o600)
}

// readUpDone is when the last wait ended, or the zero time.
func (u *up) readUpDone() time.Time {
	data, err := os.ReadFile(filepath.Join(u.stateDir, upDoneFile))
	if err != nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(data)))
	return t
}

// finishWait records that the wait ended with everything done: the restart,
// if there was one, is behind the cluster, and any machine that starts from
// now on is a new restart.
func (u *up) finishWait() error {
	if err := os.Remove(filepath.Join(u.stateDir, restartedFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(u.stateDir); err != nil {
		return nil
	}
	return os.WriteFile(filepath.Join(u.stateDir, upDoneFile), []byte(u.now().UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
}

// detectRestart marks the cluster restarted when one of its machines
// started after the last wait that ended, which is so after a reboot or a
// restart of Docker whoever started the containers again, and after a
// docker restart of one of them. It reads each container's start from
// Docker, and marks the restart at the earliest start of those that started
// after the last wait. While a mark is there, the wait after it not ended,
// only a machine that started after the mark's last start is a new restart,
// marked from the earliest of those: the pods the wait made again since
// the mark's restart are from before the new one. A mark with no time, from
// before the mark held one, is given the machines' earliest and latest
// starts. A cluster whose first wait has not ended yet has nothing to
// compare with, and its pods are new anyway.
func (u *up) detectRestart(ctx context.Context, names []string) error {
	if len(names) == 0 {
		return nil
	}
	done := u.readUpDone()
	m, err := u.readMark()
	if err != nil {
		return err
	}
	legacy := m != nil && m.Started.IsZero()
	if done.IsZero() && !legacy {
		return nil
	}
	out, err := u.output(ctx, Cmd{Name: "docker", Args: append([]string{"inspect", "--format", "{{.Name}} {{.State.StartedAt}}"}, names...)})
	if err != nil {
		return fmt.Errorf("when the machines started: %w", err)
	}
	starts := map[string]time.Time{}
	for _, line := range strings.Split(out, "\n") {
		name, at, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, at); err == nil {
			starts[strings.TrimPrefix(name, "/")] = t
		}
	}
	// span is the earliest and latest start after since, and the machines
	// that started then.
	span := func(since time.Time) (earliest, newest time.Time, after []string) {
		for name, t := range starts {
			if !t.After(since) {
				continue
			}
			after = append(after, name)
			if t.After(newest) {
				newest = t
			}
			if earliest.IsZero() || t.Before(earliest) {
				earliest = t
			}
		}
		slices.Sort(after)
		return earliest, newest, after
	}
	if legacy {
		earliest, newest, _ := span(time.Time{})
		if earliest.IsZero() {
			return errors.New("the restart mark holds no time, and Docker gives no machine's start")
		}
		u.logf("the restart mark holds no time: marking the restart from the machines' earliest start, %s", earliest.UTC().Format(time.RFC3339))
		m = &restartMark{Started: earliest, Last: newest}
		if err := u.writeMark(*m); err != nil {
			return err
		}
		if done.IsZero() {
			return nil
		}
	}
	since := done
	if m != nil && m.last().After(since) {
		since = m.last()
	}
	earliest, newest, after := span(since)
	if len(after) == 0 {
		return nil
	}
	u.logf("%s started from %s, after the last up ended: a restart; the wait makes the ambient pods from before it again", strings.Join(after, " and "), earliest.UTC().Format(time.RFC3339))
	return u.writeMark(restartMark{Started: earliest, Last: newest})
}

// oidcAnswers checks that the issuer serves its discovery document and its
// JWKS through the ingress gateway at addr, as the cluster's own readers of
// it reach it, with certificates the cluster's root, rootPEM, vouches for.
// Every name is dialled at addr, so it needs no hosts line and no trust on
// the host.
func oidcAnswers(ctx context.Context, addr string, rootPEM []byte, issuer string) error {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(rootPEM) {
		return errors.New("no certificate in the cluster's root")
	}
	var d net.Dialer
	// A Transport a call, so no keep-alive: each call dials afresh and
	// leaves no idle connection behind.
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   &tls.Config{RootCAs: pool},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return d.DialContext(ctx, network, addr)
		},
	}}
	get := func(url string) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", url, resp.Status)
		}
		return body, nil
	}
	body, err := get(strings.TrimSuffix(issuer, "/") + "/.well-known/openid-configuration")
	if err != nil {
		return err
	}
	var doc struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := json.Unmarshal(body, &doc); err != nil || doc.JWKSURI == "" {
		return fmt.Errorf("%s names no jwks_uri", issuer)
	}
	body, err = get(doc.JWKSURI)
	if err != nil {
		return err
	}
	var keys struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &keys); err != nil || len(keys.Keys) == 0 {
		return fmt.Errorf("%s holds no key", doc.JWKSURI)
	}
	return nil
}
