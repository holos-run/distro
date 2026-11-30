package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// rootApp is the root Application, which creates every other one.
const rootApp = "argocd-apps"

// want is an Application the cluster's render has, in the order the root
// syncs them: by sync wave, then by name.
type want struct {
	Name string
	Wave int
}

// wantedApps reads the Applications the root creates from the render,
// deploy/clusters/<cluster>/components/argocd-apps, the root itself among
// them.
func wantedApps(dir string) ([]want, error) {
	files, err := filepath.Glob(filepath.Join(dir, "application-*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []want
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var o struct {
				Kind     string `yaml:"kind"`
				Metadata struct {
					Name        string            `yaml:"name"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"metadata"`
			}
			if err := dec.Decode(&o); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			if o.Kind != "Application" {
				continue
			}
			w := want{Name: o.Metadata.Name}
			if s, ok := o.Metadata.Annotations["argocd.argoproj.io/sync-wave"]; ok {
				if w.Wave, err = strconv.Atoi(s); err != nil {
					return nil, fmt.Errorf("%s: sync-wave %q: %w", f, s, err)
				}
			}
			out = append(out, w)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no Application in %s; render first", dir)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Wave != out[j].Wave {
			return out[i].Wave < out[j].Wave
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// app is what the wait reads of an Application.
type app struct {
	Name      string
	Created   time.Time
	Sync      string
	Health    string
	HealthMsg string
	// Phase is the last operation's: Running, Succeeded, Failed, Error or
	// Terminating, and "" before the first.
	Phase      string
	OpMessage  string
	FinishedAt time.Time
	Retries    int
	// ReconciledAt is when Argo CD last compared the Application with the
	// cluster, which it does every few minutes and on every change.
	ReconciledAt time.Time
}

func (a app) ready() bool { return a.Sync == "Synced" && a.Health == "Healthy" }

// parseApps reads kubectl get applications -o json.
func parseApps(data []byte) (map[string]app, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name              string    `json:"name"`
				CreationTimestamp time.Time `json:"creationTimestamp"`
			} `json:"metadata"`
			Status struct {
				ReconciledAt *time.Time `json:"reconciledAt"`
				Sync         struct {
					Status string `json:"status"`
				} `json:"sync"`
				Health struct {
					Status  string `json:"status"`
					Message string `json:"message"`
				} `json:"health"`
				OperationState *struct {
					Phase      string     `json:"phase"`
					Message    string     `json:"message"`
					FinishedAt *time.Time `json:"finishedAt"`
					RetryCount int        `json:"retryCount"`
				} `json:"operationState"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	out := make(map[string]app, len(list.Items))
	for _, it := range list.Items {
		a := app{
			Name:      it.Metadata.Name,
			Created:   it.Metadata.CreationTimestamp,
			Sync:      it.Status.Sync.Status,
			Health:    it.Status.Health.Status,
			HealthMsg: it.Status.Health.Message,
		}
		if it.Status.ReconciledAt != nil {
			a.ReconciledAt = *it.Status.ReconciledAt
		}
		if op := it.Status.OperationState; op != nil {
			a.Phase, a.OpMessage, a.Retries = op.Phase, op.Message, op.RetryCount
			if op.FinishedAt != nil {
				a.FinishedAt = *op.FinishedAt
			}
		}
		out[a.Name] = a
	}
	return out, nil
}

// progress is where the cluster's Applications stand.
type progress struct {
	Ready, Total int
	// Waiting is the first wanted Application, in sync order, that is not
	// Synced and Healthy, which is what the root waits on; nil when every
	// one is.
	Waiting *app
	// Missing is true when Waiting has not been created yet.
	Missing bool
}

func (p progress) done() bool { return p.Ready == p.Total }

func summarize(wanted []want, apps map[string]app) progress {
	p := progress{Total: len(wanted)}
	for _, w := range wanted {
		a, ok := apps[w.Name]
		if ok && a.ready() {
			p.Ready++
			continue
		}
		if p.Waiting == nil {
			if !ok {
				a = app{Name: w.Name}
				p.Missing = true
			}
			p.Waiting = &a
		}
	}
	return p
}

// needsSync reports whether a's automated sync has given up: its last
// operation ended Failed or Error, its retries spent, and it is not Synced
// and Healthy. Argo CD does not try the same revision again on its own, so
// the root would stay OutOfSync until the next commit (holos/README.md,
// Bootstrap Argo CD). It waits settle after the operation ended, so a sync
// Argo CD is about to start is not raced.
func needsSync(a app, now time.Time, settle time.Duration) bool {
	if a.ready() || a.FinishedAt.IsZero() {
		return false
	}
	if a.Phase != "Failed" && a.Phase != "Error" {
		return false
	}
	return now.Sub(a.FinishedAt) >= settle
}

// syncPatch is the operation that syncs an Application again with the
// automated policy's prune and retry, holos/README.md's Bootstrap Argo CD
// patch, which needs no argocd CLI.
const syncPatch = `{"operation":{"initiatedBy":{"username":"tidepool.sh"},"sync":{"prune":true,"syncOptions":["ServerSideApply=true"]},"retry":{"limit":10,"backoff":{"duration":"5s","factor":2,"maxDuration":"3m"}}}}`

// typical is how long the root waited on each Application, from its
// creation to the next one's, on a first boot on a Debian 13 VM with a fast
// connection (holos/README.md, One command), for those that took a minute or
// more: pulling their images is most of it, and a slower connection
// stretches it.
var typical = map[string]time.Duration{
	"gateway-api":        60 * time.Second,
	"istio-base":         88 * time.Second,
	"cloudnative-pg":     78 * time.Second,
	"external-secrets":   121 * time.Second,
	"rustfs":             70 * time.Second,
	"keycloak-operator":  62 * time.Second,
	"keycloak":           205 * time.Second,
	"seabank-controller": 91 * time.Second,
	"substrate":          162 * time.Second,
}

// describe says what the wait is on, for the progress line.
func (p progress) describe(now time.Time) string {
	if p.Waiting == nil {
		return "every Application is Synced and Healthy"
	}
	a := *p.Waiting
	var b strings.Builder
	if p.Missing {
		fmt.Fprintf(&b, "waiting for the root to create %s", a.Name)
	} else {
		state := a.Sync + ", " + a.Health
		if a.Sync == "" && a.Health == "" {
			state = "no status yet"
		}
		fmt.Fprintf(&b, "waiting on %s (%s", a.Name, state)
		if !a.Created.IsZero() {
			fmt.Fprintf(&b, ", for %s", roundDuration(now.Sub(a.Created)))
		}
		b.WriteString(")")
		if msg := firstLine(a.HealthMsg); msg != "" && a.Health != "Healthy" {
			fmt.Fprintf(&b, ": %s", msg)
		} else if msg := firstLine(a.OpMessage); msg != "" && a.Sync != "Synced" {
			fmt.Fprintf(&b, ": %s", msg)
		}
	}
	if d, ok := typical[a.Name]; ok {
		fmt.Fprintf(&b, "; on a first boot it took about %s", roundDuration(d))
	}
	return b.String()
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 160 {
		s = s[:157] + "..."
	}
	return s
}

// roundDuration prints d to the second below a minute, and to the minute
// above, as 2m or 1h5m.
func roundDuration(d time.Duration) string {
	if d < time.Minute {
		return d.Round(time.Second).String()
	}
	d = d.Round(time.Minute)
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}
