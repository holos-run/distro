package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// cluster reads a cluster with kubectl, so the program needs no Kubernetes
// client library.
type cluster struct {
	kubeconfig string
}

func (c *cluster) args(args ...string) []string {
	if c.kubeconfig == "" {
		return args
	}
	return append([]string{"--kubeconfig", c.kubeconfig}, args...)
}

func (c *cluster) kubectl(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "kubectl", c.args(append([]string{"--request-timeout=60s"}, args...)...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("kubectl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// objects is the part of a list of namespaces or pods that is read.
type objects struct {
	Items []struct {
		Metadata struct {
			Name        string            `json:"name"`
			Namespace   string            `json:"namespace"`
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
		Status struct {
			Phase string `json:"phase"`
		} `json:"status"`
	} `json:"items"`
}

func (c *cluster) list(ctx context.Context, args ...string) (*objects, error) {
	out, err := c.kubectl(ctx, append([]string{"get", "-o", "json"}, args...)...)
	if err != nil {
		return nil, err
	}
	var o objects
	if err := json.Unmarshal(out, &o); err != nil {
		return nil, fmt.Errorf("kubectl get %s: %w", strings.Join(args, " "), err)
	}
	return &o, nil
}

// metrics returns the metrics of every ztunnel, one after the other.
func (c *cluster) metrics(ctx context.Context) ([][]byte, error) {
	pods, err := c.list(ctx, "pods", "-n", "istio-system", "-l", "app=ztunnel")
	if err != nil {
		return nil, err
	}
	if len(pods.Items) == 0 {
		return nil, fmt.Errorf("no ztunnel pod in istio-system")
	}
	var all [][]byte
	for _, p := range pods.Items {
		out, err := c.kubectl(ctx, "get", "--raw", "/api/v1/namespaces/istio-system/pods/"+p.Metadata.Name+":15020/proxy/metrics")
		if err != nil {
			return nil, err
		}
		all = append(all, out)
	}
	return all, nil
}

var forwarding = regexp.MustCompile(`^Forwarding from 127\.0\.0\.1:(\d+) `)

// query runs a LogsQL query in the log store, through a port-forward that ends
// with it: the store's NetworkPolicy does not admit the API server's proxy.
func (c *cluster) query(ctx context.Context, store, query string) ([]byte, error) {
	namespace, name, ok := strings.Cut(store, "/")
	if !ok {
		return nil, fmt.Errorf("-store %q is not namespace/name", store)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "kubectl", c.args("-n", namespace, "port-forward", "--address=127.0.0.1", "svc/"+name, ":9428")...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	line, readErr := bufio.NewReader(stdout).ReadString('\n')
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()
	m := forwarding.FindStringSubmatch(line)
	if m == nil {
		cancel()
		_ = cmd.Wait()
		return nil, fmt.Errorf("port-forward to %s: %q, %v: %s", store, line, readErr, strings.TrimSpace(stderr.String()))
	}
	// The certificate is for the name in the cluster, and the connection is the
	// port-forward's, on this machine.
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://127.0.0.1:"+m[1]+"/select/logsql/query",
		strings.NewReader(url.Values{"query": {query}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query of %s: %s: %s", store, resp.Status, bytes.TrimSpace(body))
	}
	return body, nil
}
