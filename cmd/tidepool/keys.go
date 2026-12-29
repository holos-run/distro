package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"go.holos.run/distro/providers/talos"
)

// backendGrace is how long after the authenticator's restart the wait
// waits for a Backend to turn Ready before it names it and goes on.
const backendGrace = 5 * time.Minute

// keyReaders is the state of the hand step that makes the readers of
// Keycloak's keys read them again after a restart.
type keyReaders struct {
	// render is what the render says reads Keycloak: read once a run.
	render *readersInRender
	// restarted is when this run restarted each authenticator, by
	// namespace, and gaveUp the Backends it stopped waiting for.
	restarted map[string]time.Time
	gaveUp    map[string]bool
	// said is the last thing the step said, to say it again only when it
	// changes or a minute on.
	said said
}

// said is a message and when it was last said.
type said struct {
	msg string
	at  time.Time
}

// say logs a message when it differs from the last one in s, or when a
// minute has gone since that was said.
func (u *up) say(s *said, format string, a ...any) {
	msg := fmt.Sprintf(format, a...)
	now := u.now()
	if msg == s.msg && now.Sub(s.at) < time.Minute {
		return
	}
	s.msg, s.at = msg, now
	u.logf("%s", msg)
}

// readersInRender is what reads Keycloak's keys, as the render has it: the
// issuers of the RequestAuthentications, which istiod fetches the JWKS of,
// those of the Backends, which the authenticator reads, and the
// authenticator's Deployments, by namespace.
type readersInRender struct {
	jwtIssuers, backendIssuers []string
	authenticators             map[string][]string
}

// issuers are the ones that the cluster's own gateway serves. The issuer of
// delegated writes is the Holos console's, on the internet, and says nothing of
// Keycloak.
func (r readersInRender) issuers() []string {
	var out []string
	for _, iss := range slices.Concat(r.jwtIssuers, r.backendIssuers) {
		u, err := url.Parse(iss)
		if err == nil && talos.UnderLocalhost(u.Hostname()) && !slices.Contains(out, iss) {
			out = append(out, iss)
		}
	}
	slices.Sort(out)
	return out
}

// renderedObject is what readRenderReaders reads of an object.
type renderedObject struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		JWTRules []struct {
			Issuer string `yaml:"issuer"`
		} `yaml:"jwtRules"`
		OIDC struct {
			IssuerURL string `yaml:"issuerURL"`
		} `yaml:"oidc"`
	} `yaml:"spec"`
}

// readRenderReaders reads the cluster's components in the render, dir. The
// authenticator's Deployments are those of the component that holds the
// Backend CRD.
func readRenderReaders(dir string) (readersInRender, error) {
	r := readersInRender{authenticators: map[string][]string{}}
	comps, err := os.ReadDir(dir)
	if err != nil {
		return r, err
	}
	add := func(list []string, v string) []string {
		if v == "" || slices.Contains(list, v) {
			return list
		}
		return append(list, v)
	}
	for _, c := range comps {
		if !c.IsDir() {
			continue
		}
		cdir := filepath.Join(dir, c.Name())
		_, err := os.Stat(filepath.Join(cdir, "customresourcedefinition-backends.authenticator.holos.run.yaml"))
		authenticator := err == nil
		files, err := filepath.Glob(filepath.Join(cdir, "*.yaml"))
		if err != nil {
			return r, err
		}
		for _, f := range files {
			base := filepath.Base(f)
			if !strings.HasPrefix(base, "requestauthentication-") && !strings.HasPrefix(base, "backend-") &&
				!(authenticator && strings.HasPrefix(base, "deployment-")) {
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				return r, err
			}
			dec := yaml.NewDecoder(bytes.NewReader(data))
			for {
				var o renderedObject
				if err := dec.Decode(&o); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					return r, fmt.Errorf("%s: %w", f, err)
				}
				switch o.Kind {
				case "RequestAuthentication":
					for _, j := range o.Spec.JWTRules {
						r.jwtIssuers = add(r.jwtIssuers, j.Issuer)
					}
				case "Backend":
					r.backendIssuers = add(r.backendIssuers, o.Spec.OIDC.IssuerURL)
				case "Deployment":
					if authenticator {
						ns := o.Metadata.Namespace
						r.authenticators[ns] = add(r.authenticators[ns], o.Metadata.Name)
					}
				}
			}
		}
	}
	slices.Sort(r.jwtIssuers)
	slices.Sort(r.backendIssuers)
	for ns := range r.authenticators {
		slices.Sort(r.authenticators[ns])
	}
	return r, nil
}

// keycloakReaders makes sure, after the mesh's repair, that the two readers
// of Keycloak that retry slowly hold its keys again, and reports whether
// they do. Keycloak is out of the mesh until the repair and starts again
// after it, so each failed to read it when it started.
//
// Keycloak is back once every issuer the render names serves its discovery
// document and JWKS through the ingress gateway, which is a little after
// its Application turns Healthy. The wait records when it first does, in
// the restart mark, and says why it does not while it does not.
//
// istiod fetches the JWKS of each RequestAuthentication's issuer, and on a
// failure keeps a key that matches nothing, rejecting every token through
// the Substrate shim until a refresh many minutes after Keycloak answers
// again: it is restarted, once a run, when a pod of it started before
// Keycloak answered, and counts once every pod of it started since.
//
// The authenticator's Backend, which kubectl's logins through k8s go to,
// reads the issuer's discovery document, and on a failure retries with a
// backoff that grows to minutes. A Backend counts as Ready once its Ready
// condition turned True since the repair; while one does not, its
// namespace's authenticator Deployments, by name from the render, are
// restarted, once a run, and a Backend still not Ready backendGrace after
// that is named, and the step goes on without it.
func (u *up) keycloakReaders(ctx context.Context, hs *handSteps) (bool, error) {
	kr := &hs.readers
	if kr.render == nil {
		r, err := readRenderReaders(filepath.Join(u.repo, "holos", "deploy", "clusters", u.cluster, "components"))
		if err != nil {
			return false, err
		}
		kr.render = &r
	}
	r := kr.render
	issuers := r.issuers()
	if len(issuers) == 0 {
		u.logf("nothing in the render reads Keycloak's keys")
		return true, nil
	}
	if hs.restart.Answered == nil {
		if u.ingressAddr == "" {
			return false, errors.New("talosvm.json publishes no port on the host's 443, where the ingress gateway is reached")
		}
		root, err := u.servedRoot(ctx)
		if err != nil {
			return false, err
		}
		for _, iss := range issuers {
			if err := oidcAnswers(ctx, u.ingressAddr, root.PEM, iss); err != nil {
				u.say(&kr.said, "waiting for Keycloak through the ingress gateway at %s: %v", u.ingressAddr, err)
				return false, nil
			}
		}
		at := u.now().UTC()
		hs.restart.Answered = &at
		if err := u.writeMark(hs.restart); err != nil {
			return false, err
		}
		u.logf("Keycloak answers through the ingress gateway again: %s", strings.Join(issuers, " "))
	}
	answered := *hs.restart.Answered
	if kr.restarted == nil {
		kr.restarted, kr.gaveUp = map[string]time.Time{}, map[string]bool{}
	}
	done := true
	if len(r.jwtIssuers) > 0 {
		data, err := u.x.Output(ctx, u.kubectl("-n", "istio-system", "get", "pods", "-l", "app=istiod", "-o", "json"))
		if err != nil {
			return false, err
		}
		stale, err := startedBefore(data, answered)
		if err != nil {
			return false, err
		}
		if stale {
			done = false
			if _, ok := kr.restarted["istiod"]; !ok {
				u.logf("restarting istiod, which started before Keycloak answered, so that it fetches Keycloak's signing keys again")
				if err := u.x.Run(ctx, u.kubectl("-n", "istio-system", "rollout", "restart", "deploy/istiod")); err != nil {
					return false, err
				}
				kr.restarted["istiod"] = u.now()
			}
		}
	}
	if len(r.backendIssuers) > 0 {
		data, err := u.x.Output(ctx, u.kubectl("get", "backends.authenticator.holos.run", "-A", "-o", "json"))
		if err != nil && strings.Contains(err.Error(), "the server doesn't have a resource type") {
			data, err = []byte(`{"items":[]}`), nil
		}
		if err != nil {
			return false, err
		}
		unready, err := unreadyBackends(data, hs.meshAt)
		if err != nil {
			return false, err
		}
		for _, b := range unready {
			if kr.gaveUp[b] {
				continue
			}
			ns, _, _ := strings.Cut(b, "/")
			names := r.authenticators[ns]
			at, ok := kr.restarted[ns]
			switch {
			case len(names) == 0:
				u.logf("Backend %s is not Ready since the restart, and the render has no authenticator in %s to restart; going on without it", b, ns)
				kr.gaveUp[b] = true
				continue
			case !ok:
				u.logf("restarting the authenticator in %s, whose Backend %s is not Ready since the restart, so that it reads Keycloak now rather than at its next retry", ns, b)
				for _, n := range names {
					if err := u.x.Run(ctx, u.kubectl("-n", ns, "rollout", "restart", "deploy/"+n)); err != nil {
						return false, err
					}
				}
				kr.restarted[ns] = u.now()
			case u.now().Sub(at) >= backendGrace:
				u.logf("WARNING: Backend %s is still not Ready %s after the authenticator's restart; kubectl logins through it fail until it is: see kubectl -n %s describe backend", b, roundDuration(backendGrace), ns)
				kr.gaveUp[b] = true
				continue
			}
			done = false
		}
	}
	if done {
		u.logf("istiod and the authenticator hold Keycloak's keys again")
	}
	return done, nil
}

// unreadyBackends are the Backends in the list, as namespace/name, sorted,
// whose Ready condition is not True, or turned True before since: a
// condition left from before the restart says nothing of now.
func unreadyBackends(data []byte, since time.Time) ([]string, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"metadata"`
			Status struct {
				Conditions []struct {
					Type               string    `json:"type"`
					Status             string    `json:"status"`
					LastTransitionTime time.Time `json:"lastTransitionTime"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	var out []string
	for _, b := range list.Items {
		ready := false
		for _, c := range b.Status.Conditions {
			if c.Type == "Ready" {
				ready = c.Status == "True" && c.LastTransitionTime.After(since)
			}
		}
		if !ready {
			out = append(out, b.Metadata.Namespace+"/"+b.Metadata.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}
