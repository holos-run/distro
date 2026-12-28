package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// A render runs as a Kubernetes Job, one per render: a new pod, with a new
// workspace and no Temporal token, which runs render-worker render and
// ends. The commit's code runs there alone, so nothing it leaves behind,
// a process, a poisoned module cache or a changed clone, outlives its
// render, and it holds nothing that reaches Temporal: it cannot poll the
// promote queue or signal a cluster's workflow. The promote worker makes
// the Job from a template the platform renders, sets its name, labels and
// arguments, waits for it, reads the pod's termination message, and
// deletes it.

// jobs runs one render as a Job and returns its pod's termination message:
// cmd/render's output when the render passed, a summary when it failed.
type jobs interface {
	render(ctx context.Context, req Request, site string, beat func()) ([]byte, error)
}

// renderFailed is a render Job that ran and failed: its message is the
// summary the pod wrote, never a rendered file.
type renderFailed struct{ msg string }

func (e *renderFailed) Error() string { return "the render job failed: " + e.msg }

// kubeJobs makes render Jobs with the Kubernetes API, as the pod's service
// account, in the pod's namespace.
type kubeJobs struct {
	api       string // https://host:port
	namespace string
	tokenFile string
	template  []byte // a batch/v1 Job, JSON
	client    *http.Client
	poll      time.Duration
}

const serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// newKubeJobs reads the pod's service account and the Job template.
func newKubeJobs(templateFile string) (*kubeJobs, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, errors.New("not in a pod: KUBERNETES_SERVICE_HOST is not set")
	}
	ns, err := os.ReadFile(filepath.Join(serviceAccountDir, "namespace"))
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(filepath.Join(serviceAccountDir, "ca.crt"))
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("the service account's ca.crt holds no certificate")
	}
	tmpl, err := os.ReadFile(templateFile)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(tmpl, new(map[string]any)); err != nil {
		return nil, fmt.Errorf("the job template %s: %w", templateFile, err)
	}
	return &kubeJobs{
		api:       "https://" + net.JoinHostPort(host, port),
		namespace: strings.TrimSpace(string(ns)),
		tokenFile: filepath.Join(serviceAccountDir, "token"),
		template:  tmpl,
		client: &http.Client{Timeout: time.Minute, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
		}},
		poll: 5 * time.Second,
	}, nil
}

// call sends a request to the API and decodes its answer into out, if
// given. The token is read again for each call: the kubelet rotates it.
func (k *kubeJobs) call(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, k.api+path, rd)
	if err != nil {
		return err
	}
	if k.tokenFile != "" {
		token, err := os.ReadFile(k.tokenFile)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := k.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var status struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &status)
		return fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, status.Message)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// jobLabel marks a render Job and its pod with the cluster and the commit.
const (
	clusterLabel = "render-worker.holos.run/cluster"
	commitLabel  = "render-worker.holos.run/commit"
)

// siteContainer is the name of the render Job's init container that clones
// the site, in a template for a worker with a target that has a site.
const siteContainer = "site"

// jobFor is the template with its name, labels and the render's arguments.
// The template names the pod's one container, which runs the image's
// render-worker; its args are replaced. For a render with a site, the
// template's init container named site clones it, with the site's
// read-only deploy key, which only that container mounts: its args are
// set, and the render's name the site's clone. For a render with none, the
// init container is dropped, so the pod mounts no key.
func (k *kubeJobs) jobFor(req Request, site string) (map[string]any, string, error) {
	cluster, commit := req.Cluster, req.Commit
	var job map[string]any
	if err := json.Unmarshal(k.template, &job); err != nil {
		return nil, "", err
	}
	suffix := make([]byte, 3)
	if _, err := rand.Read(suffix); err != nil {
		return nil, "", err
	}
	name := fmt.Sprintf("render-%s-%s-%s", cluster, commit[:8], hex.EncodeToString(suffix))
	md := mapAt(job, "metadata")
	md["name"] = name
	md["namespace"] = k.namespace
	delete(md, "generateName")
	labels := map[string]any{clusterLabel: cluster, commitLabel: commit}
	for k, v := range mapAt(md, "labels") {
		labels[k] = v
	}
	md["labels"] = labels
	pod := mapAt(mapAt(job, "spec"), "template")
	podLabels := map[string]any{clusterLabel: cluster, commitLabel: commit}
	for k, v := range mapAt(mapAt(pod, "metadata"), "labels") {
		podLabels[k] = v
	}
	mapAt(pod, "metadata")["labels"] = podLabels
	containers, _ := mapAt(pod, "spec")["containers"].([]any)
	if len(containers) != 1 {
		return nil, "", fmt.Errorf("the job template has %d containers, not one", len(containers))
	}
	c, ok := containers[0].(map[string]any)
	if !ok {
		return nil, "", errors.New("the job template's container is not an object")
	}
	args := []any{"render", "--cluster", cluster, "--commit", commit}
	podSpec := mapAt(pod, "spec")
	inits, _ := podSpec["initContainers"].([]any)
	var kept []any
	for _, ic := range inits {
		m, ok := ic.(map[string]any)
		if !ok {
			return nil, "", errors.New("the job template's init container is not an object")
		}
		if m["name"] != siteContainer {
			kept = append(kept, ic)
			continue
		}
		if site == "" {
			// A render with no site: no container mounts the key.
			continue
		}
		m["args"] = []any{"clone-site", "--site", site, "--commit", req.Site}
		kept = append(kept, m)
	}
	if site != "" {
		if !hasSiteContainer(kept) {
			return nil, "", errors.New("the job template has no init container named site, which a render with a site needs")
		}
		args = append(args, "--site-commit", req.Site)
	}
	if len(kept) == 0 {
		delete(podSpec, "initContainers")
		// The key's volume, and the site container's own /tmp, go with
		// the container that mounts them.
		if vols, ok := podSpec["volumes"].([]any); ok {
			var vs []any
			for _, v := range vols {
				if m, ok := v.(map[string]any); ok && (m["name"] == siteKeyVolume || m["name"] == siteTmpVolume) {
					continue
				}
				vs = append(vs, v)
			}
			podSpec["volumes"] = vs
		}
	} else {
		podSpec["initContainers"] = kept
	}
	c["args"] = args
	return job, name, nil
}

// siteKeyVolume is the template's volume of the site's deploy key, and
// siteTmpVolume the site container's own /tmp, in memory, where it copies
// the key.
const (
	siteKeyVolume = "site-key"
	siteTmpVolume = "site-tmp"
)

func hasSiteContainer(cs []any) bool {
	for _, c := range cs {
		if m, ok := c.(map[string]any); ok && m["name"] == siteContainer {
			return true
		}
	}
	return false
}

// mapAt is m[key] as an object, made if missing.
func mapAt(m map[string]any, key string) map[string]any {
	v, ok := m[key].(map[string]any)
	if !ok {
		v = map[string]any{}
		m[key] = v
	}
	return v
}

type jobStatus struct {
	Status struct {
		Succeeded  int `json:"succeeded"`
		Failed     int `json:"failed"`
		Conditions []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Reason  string `json:"reason"`
			Message string `json:"message"`
		} `json:"conditions"`
	} `json:"status"`
}

type containerStatus struct {
	State struct {
		Terminated *struct {
			ExitCode int    `json:"exitCode"`
			Reason   string `json:"reason"`
			Message  string `json:"message"`
		} `json:"terminated"`
	} `json:"state"`
}

type podList struct {
	Items []struct {
		Status struct {
			InitContainerStatuses []containerStatus `json:"initContainerStatuses"`
			ContainerStatuses     []containerStatus `json:"containerStatuses"`
		} `json:"status"`
	} `json:"items"`
}

func (k *kubeJobs) render(ctx context.Context, req Request, site string, beat func()) ([]byte, error) {
	job, name, err := k.jobFor(req, site)
	if err != nil {
		return nil, err
	}
	base := "/apis/batch/v1/namespaces/" + k.namespace + "/jobs"
	// The Job and its pod go when the render is done, or given up on: the
	// next render starts from nothing. That includes a render given up on
	// while the Job was being made, whose answer never came.
	defer func() {
		dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = k.call(dctx, http.MethodDelete, base+"/"+name+"?propagationPolicy=Background", nil, nil)
	}()
	if err := k.call(ctx, http.MethodPost, base, job, nil); err != nil {
		return nil, fmt.Errorf("creating the render job: %w", err)
	}
	t := time.NewTicker(k.poll)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
		}
		beat()
		var st jobStatus
		if err := k.call(ctx, http.MethodGet, base+"/"+name, nil, &st); err != nil {
			return nil, err
		}
		if st.Status.Succeeded == 0 && st.Status.Failed == 0 {
			failed := ""
			for _, c := range st.Status.Conditions {
				if c.Type == "Failed" && c.Status == "True" {
					failed = c.Reason + ": " + c.Message
				}
			}
			if failed == "" {
				continue
			}
			return nil, &renderFailed{msg: "job " + name + ": " + failed}
		}
		var pods podList
		q := url.Values{"labelSelector": {"job-name=" + name}}
		if err := k.call(ctx, http.MethodGet, "/api/v1/namespaces/"+k.namespace+"/pods?"+q.Encode(), nil, &pods); err != nil {
			return nil, err
		}
		var msg string
		var code int
		for _, p := range pods.Items {
			// An init container that failed, the site's clone, says why;
			// the render's container then never ran.
			initFailed := false
			for _, cs := range p.Status.InitContainerStatuses {
				if term := cs.State.Terminated; term != nil && term.ExitCode != 0 {
					msg, code, initFailed = term.Message, term.ExitCode, true
				}
			}
			if initFailed {
				continue
			}
			for _, cs := range p.Status.ContainerStatuses {
				if term := cs.State.Terminated; term != nil {
					msg, code = term.Message, term.ExitCode
				}
			}
		}
		if st.Status.Succeeded > 0 && code == 0 {
			return []byte(msg), nil
		}
		if msg == "" {
			msg = fmt.Sprintf("job %s failed with no message", name)
		}
		return nil, &renderFailed{msg: summarize(msg)}
	}
}

// maxSummary bounds what of a failure goes into the workflow's history.
const maxSummary = 512

// goRunExit is the line that go run adds after the error of the program it ran.
var goRunExit = regexp.MustCompile(`^exit status \d+$`)

// summarize is the last line of out that is not empty, cut to maxSummary
// bytes: a program's final error, not the files it was rendering. The line that
// go run adds is not that error, unless it is all there is.
func summarize(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if n := len(lines); n > 1 && goRunExit.MatchString(lines[n-1]) {
		lines = strings.Split(strings.TrimSpace(strings.Join(lines[:n-1], "\n")), "\n")
	}
	last := strings.TrimSpace(lines[len(lines)-1])
	if len(last) > maxSummary {
		last = last[:maxSummary] + "..."
	}
	return last
}
