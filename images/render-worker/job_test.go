package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const jobTemplate = `{"apiVersion":"batch/v1","kind":"Job",
 "metadata":{"labels":{"app.kubernetes.io/part-of":"render-worker"}},
 "spec":{"backoffLimit":0,"template":{"metadata":{"labels":{"app":"render-worker-render"}},
  "spec":{"restartPolicy":"Never","containers":[{"name":"render","image":"render-worker","args":["placeholder"]}]}}}}`

// fakeAPI is the Kubernetes API of a render Job: it records the Job made,
// answers its status with succeeded or failed after polls, and the pod's
// termination message.
type fakeAPI struct {
	mu      sync.Mutex
	created map[string]any
	deleted []string
	polls   int
	exit    int
	message string
	// initMessage, if set, is the site's init container's, which failed.
	initMessage string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/apis/batch/v1/namespaces/seabank-render/jobs":
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &f.created)
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte("{}"))
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/apis/batch/v1/namespaces/seabank-render/jobs/"):
		f.polls++
		st := map[string]any{}
		if f.polls >= 2 {
			if f.exit == 0 {
				st["succeeded"] = 1
			} else {
				st["failed"] = 1
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": st})
	case r.Method == http.MethodGet && r.URL.Path == "/api/v1/namespaces/seabank-render/pods":
		status := map[string]any{
			"containerStatuses": []any{map[string]any{"state": map[string]any{"terminated": map[string]any{"exitCode": f.exit, "message": f.message}}}}}
		if f.initMessage != "" {
			status["initContainerStatuses"] = []any{map[string]any{"state": map[string]any{"terminated": map[string]any{"exitCode": 1, "message": f.initMessage}}}}
		}
		json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"status": status}}})
	case r.Method == http.MethodDelete:
		f.deleted = append(f.deleted, r.URL.Path+"?"+r.URL.RawQuery)
		w.Write([]byte("{}"))
	default:
		http.Error(w, "unexpected "+r.Method+" "+r.URL.String(), http.StatusNotFound)
	}
}

func newFakeJobs(t *testing.T, api *fakeAPI) *kubeJobs {
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	return &kubeJobs{api: srv.URL, namespace: "seabank-render", template: []byte(jobTemplate), client: srv.Client(), poll: time.Millisecond}
}

func TestJobRender(t *testing.T) {
	api := &fakeAPI{message: `{"cluster":"marina"}`}
	k := newFakeJobs(t, api)
	beats := 0
	out, err := k.render(context.Background(), Request{Cluster: "marina", Commit: commitA}, "", func() { beats++ })
	if err != nil || string(out) != `{"cluster":"marina"}` {
		t.Fatalf("got %s, %v", out, err)
	}
	md := api.created["metadata"].(map[string]any)
	name := md["name"].(string)
	if !strings.HasPrefix(name, "render-marina-aaaaaaaa-") || md["namespace"] != "seabank-render" {
		t.Errorf("metadata %v", md)
	}
	labels := md["labels"].(map[string]any)
	if labels[clusterLabel] != "marina" || labels[commitLabel] != commitA || labels["app.kubernetes.io/part-of"] != "render-worker" {
		t.Errorf("labels %v", labels)
	}
	pod := api.created["spec"].(map[string]any)["template"].(map[string]any)
	if pod["metadata"].(map[string]any)["labels"].(map[string]any)["app"] != "render-worker-render" {
		t.Errorf("pod labels %v", pod["metadata"])
	}
	c := pod["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if got, _ := json.Marshal(c["args"]); string(got) != `["render","--cluster","marina","--commit","`+commitA+`"]` {
		t.Errorf("args %s", got)
	}
	if beats == 0 {
		t.Error("no heartbeat")
	}
	if len(api.deleted) != 1 || !strings.Contains(api.deleted[0], name+"?propagationPolicy=Background") {
		t.Errorf("deleted %v", api.deleted)
	}
}

// TestJobRenderFails: a failed render is a renderFailed with the last line
// of the pod's message alone, and its Job is deleted.
func TestJobRenderFails(t *testing.T) {
	api := &fakeAPI{exit: 1, message: "apiVersion: v1\nkind: Secret\nrender: the render failed and pruned nothing"}
	k := newFakeJobs(t, api)
	_, err := k.render(context.Background(), Request{Cluster: "marina", Commit: commitA}, "", func() {})
	var rf *renderFailed
	if !errors.As(err, &rf) || rf.msg != "render: the render failed and pruned nothing" {
		t.Fatalf("got %v", err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.deleted) != 1 {
		t.Errorf("deleted %v", api.deleted)
	}
}

// TestJobRenderCancelled: a render given up on deletes its Job.
func TestJobRenderCancelled(t *testing.T) {
	api := &fakeAPI{}
	k := newFakeJobs(t, api)
	k.poll = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			api.mu.Lock()
			made := api.created != nil
			api.mu.Unlock()
			if made {
				cancel()
				return
			}
			time.Sleep(time.Millisecond)
		}
	}()
	if _, err := k.render(ctx, Request{Cluster: "marina", Commit: commitA}, "", func() {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	if len(api.deleted) != 1 {
		t.Errorf("deleted %v", api.deleted)
	}
}
