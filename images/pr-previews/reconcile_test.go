package main

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/google/go-github/v93/github"
	apiv1 "github.com/holos-run/api/gen/holos/api/v1"
	"google.golang.org/genproto/googleapis/rpc/status"
)

const (
	sha1 = "1111111111111111111111111111111111111111"
	sha2 = "2222222222222222222222222222222222222222"
)

// TestReconcileLifecycle walks one pull request from open to closed. Each
// step runs one reconcile after its change, in order.
func TestReconcileLifecycle(t *testing.T) {
	h := newHarness(t)
	const n = 7
	name := "projects/onyx/stacks/pr-7"
	h.gh.openPR(n, testAgent, sha1)

	steps := []struct {
		name      string
		change    func()
		wantAfter time.Duration
		check     func(t *testing.T)
	}{
		{
			name:      "waits for images",
			wantAfter: imageWait,
			check: func(t *testing.T) {
				if s := h.stacks.get(name); s != nil {
					t.Fatalf("stack made before its images: %v", s)
				}
			},
		},
		{
			name:      "creates the stack when the images exist",
			change:    func() { h.pushImages(sha1) },
			wantAfter: stackWait,
			check: func(t *testing.T) {
				s := h.stacks.get(name)
				if s == nil {
					t.Fatal("no stack")
				}
				if got, want := s.GetKind(), "projects/onyx/kinds/onyx-preview"; got != want {
					t.Errorf("kind = %q, want %q", got, want)
				}
				if got, want := s.GetLayers(), []string{"projects/onyx/layers/onyx-data"}; !slices.Equal(got, want) {
					t.Errorf("layers = %q, want %q", got, want)
				}
				if got, want := s.GetImage(), h.registry+"/holos-run/onyx-app:sha-"+sha1+"@sha256:"; !strings.HasPrefix(got, want) {
					t.Errorf("image = %q, want %q<digest>", got, want)
				}
				if got, want := s.GetImages()["web"], h.registry+"/holos-run/onyx-web:sha-"+sha1+"@sha256:"; !strings.HasPrefix(got, want) {
					t.Errorf("images[web] = %q, want %q<digest>", got, want)
				}
				if s.GetImages()["api"] != s.GetImage() {
					t.Errorf("images[api] = %q, want the stack's image %q", s.GetImages()["api"], s.GetImage())
				}
				wantLabels := map[string]string{
					"pr": "7", "author": "holos-agent-bot", "developer": "Ada-Lovelace",
					"head-sha": sha1, "managed-by": "pr-previews",
				}
				for k, v := range wantLabels {
					if s.GetLabels()[k] != v {
						t.Errorf("label %s = %q, want %q", k, s.GetLabels()[k], v)
					}
				}
				if c := h.gh.commentsOf(n); len(c) != 0 {
					t.Errorf("comments before the stack is ready: %q", c)
				}
			},
		},
		{
			name:      "waits while the stack is made",
			wantAfter: stackWait,
		},
		{
			name:   "comments the URL when the stack is ready",
			change: func() { h.stacks.ready(name, "https://pr-7.preview.example.com/") },
			check: func(t *testing.T) {
				c := h.gh.commentsOf(n)
				if len(c) != 1 || !strings.Contains(c[0], "https://pr-7.preview.example.com/") || !strings.HasPrefix(c[0], commentMarker) {
					t.Fatalf("comments = %q, want one marked comment with the URL", c)
				}
			},
		},
		{
			name: "does nothing more when nothing changed",
			check: func(t *testing.T) {
				if h.gh.edits != 0 || len(h.gh.commentsOf(n)) != 1 {
					t.Errorf("edits = %d, comments = %d, want 0 and 1", h.gh.edits, len(h.gh.commentsOf(n)))
				}
			},
		},
		{
			name: "updates the stack when the head moves",
			change: func() {
				h.pushImages(sha2)
				h.gh.update(n, func(pr *github.PullRequest) { pr.Head.SHA = github.Ptr(sha2) })
			},
			wantAfter: stackWait,
			check: func(t *testing.T) {
				s := h.stacks.get(name)
				if got, want := s.GetImage(), h.registry+"/holos-run/onyx-app:sha-"+sha2+"@sha256:"; !strings.HasPrefix(got, want) {
					t.Errorf("image = %q, want %q<digest>", got, want)
				}
				if got := s.GetLabels()["head-sha"]; got != sha2 {
					t.Errorf("head-sha = %q, want %q", got, sha2)
				}
				if got, want := h.stacks.masks, [][]string{{"image", "images", "labels"}}; !slices.EqualFunc(got, want, slices.Equal) {
					t.Errorf("update masks = %q, want %q", got, want)
				}
			},
		},
		{
			name:   "edits the comment when the new head is ready",
			change: func() { h.stacks.ready(name, "https://pr-7.preview.example.com/") },
			check: func(t *testing.T) {
				c := h.gh.commentsOf(n)
				if len(c) != 1 || !strings.Contains(c[0], sha2) {
					t.Fatalf("comments = %q, want one comment naming %s", c, sha2)
				}
				if h.gh.edits != 1 {
					t.Errorf("edits = %d, want 1", h.gh.edits)
				}
			},
		},
		{
			name:   "deletes the stack when the pull request closes",
			change: func() { h.gh.update(n, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") }) },
			check: func(t *testing.T) {
				if s := h.stacks.get(name); s != nil {
					t.Fatalf("stack still there: %v", s)
				}
				c := h.gh.commentsOf(n)
				if len(c) != 1 || !strings.Contains(c[0], "deleted") {
					t.Errorf("comments = %q, want one saying the preview was deleted", c)
				}
			},
		},
		{
			name: "is quiet once closed",
			check: func(t *testing.T) {
				if got := len(h.stacks.deleted); got != 1 {
					t.Errorf("deletes = %d, want 1", got)
				}
				if c := h.gh.commentsOf(n); len(c) != 1 || !strings.Contains(c[0], "was deleted") {
					t.Errorf("comments = %q, want the deleted note kept", c)
				}
			},
		},
	}
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			if step.change != nil {
				step.change()
			}
			if got := h.reconcile(n); got != step.wantAfter {
				t.Errorf("requeue after %v, want %v", got, step.wantAfter)
			}
			if step.check != nil {
				step.check(t)
			}
		})
	}
}

func TestReconcileEligibility(t *testing.T) {
	tests := []struct {
		name    string
		author  string
		perm    string // the author's role on the fork; empty for none
		labels  []string
		edit    func(*github.PullRequest)
		preview bool
	}{
		{name: "allowed author", author: testAgent, preview: true},
		{name: "allowed author, any case", author: "Holos-Agent[bot]", preview: true},
		{name: "write permission", author: "dev", perm: "write", preview: true},
		{name: "maintain permission", author: "dev", perm: "maintain", preview: true},
		{name: "admin permission", author: "dev", perm: "admin", preview: true},
		{name: "read permission", author: "dev", perm: "read"},
		{name: "triage permission", author: "dev", perm: "triage"},
		{name: "not a collaborator", author: "stranger"},
		{name: "label a maintainer added", author: "stranger", labels: []string{"preview"}, preview: true},
		{name: "another label", author: "stranger", labels: []string{"bug"}},
		{
			name: "head in another repository", author: testAgent,
			edit: func(pr *github.PullRequest) { pr.Head.Repo.FullName = github.Ptr("someone/onyx-foss") },
		},
		{
			name: "head in another repository with the label", author: "stranger", labels: []string{"preview"},
			edit: func(pr *github.PullRequest) { pr.Head.Repo.FullName = github.Ptr("someone/onyx-foss") },
		},
		{
			name: "another base branch", author: testAgent,
			edit: func(pr *github.PullRequest) { pr.Base.Ref = github.Ptr("main") },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.pushImages(sha1)
			h.gh.openPR(1, tt.author, sha1, tt.labels...)
			if tt.perm != "" {
				h.gh.perms[tt.author] = tt.perm
			}
			if tt.edit != nil {
				h.gh.update(1, tt.edit)
			}
			h.reconcile(1)
			if got := h.stacks.get("projects/onyx/stacks/pr-1") != nil; got != tt.preview {
				t.Errorf("previewed = %v, want %v", got, tt.preview)
			}
		})
	}
}

func TestReconcileDeletesWhenNoLongerEligible(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	h.gh.openPR(4, "dev", sha1, "preview")
	h.reconcile(4)
	if h.stacks.get("projects/onyx/stacks/pr-4") == nil {
		t.Fatal("no stack while labelled")
	}
	h.gh.update(4, func(pr *github.PullRequest) { pr.Labels = nil })
	h.reconcile(4)
	if h.stacks.get("projects/onyx/stacks/pr-4") != nil {
		t.Error("stack kept after the label was removed")
	}
}

func TestReconcileCap(t *testing.T) {
	h := newHarness(t)
	h.r.Config.MaxPreviews = 2
	h.pushImages(sha1)
	for _, n := range []int{1, 2, 3} {
		h.gh.openPR(n, testAgent, sha1)
	}
	if got := h.reconcile(1); got != stackWait {
		t.Fatalf("pr 1: requeue after %v, want %v", got, stackWait)
	}
	if got := h.reconcile(2); got != stackWait {
		t.Fatalf("pr 2: requeue after %v, want %v", got, stackWait)
	}
	if got := h.reconcile(3); got != capWait {
		t.Errorf("pr 3: requeue after %v, want %v", got, capWait)
	}
	if h.stacks.get("projects/onyx/stacks/pr-3") != nil {
		t.Error("pr 3 got a stack over the cap")
	}
	c := h.gh.commentsOf(3)
	if len(c) != 1 || !strings.Contains(c[0], "No preview yet") {
		t.Errorf("pr 3 comments = %q, want one saying it is over the cap", c)
	}

	// A preview closes, and pr 3 gets one, with its comment edited.
	h.gh.update(1, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") })
	h.reconcile(1)
	if got := h.reconcile(3); got != stackWait {
		t.Errorf("pr 3 after a close: requeue after %v, want %v", got, stackWait)
	}
	h.stacks.ready("projects/onyx/stacks/pr-3", "https://pr-3.preview.example.com/")
	h.reconcile(3)
	c = h.gh.commentsOf(3)
	if len(c) != 1 || !strings.Contains(c[0], "https://pr-3.preview.example.com/") {
		t.Errorf("pr 3 comments = %q, want its one comment edited to the URL", c)
	}
}

func TestReconcileStackFailed(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	h.gh.openPR(5, testAgent, sha1)
	h.reconcile(5)
	s := h.stacks.get("projects/onyx/stacks/pr-5")
	s.State = apiv1.Stack_STATE_FAILED
	s.Conditions = []*apiv1.Condition{{Type: "Ready", Message: "pulling from an internal host failed"}}
	h.stacks.put(s)
	if got := h.reconcile(5); got != failedWait {
		t.Errorf("requeue after %v, want %v", got, failedWait)
	}
	c := h.gh.commentsOf(5)
	if len(c) != 1 || !strings.Contains(c[0], "failed") {
		t.Fatalf("comments = %q, want one saying the preview failed", c)
	}
	if strings.Contains(c[0], "internal host") {
		t.Errorf("comment %q carries the stack's conditions", c[0])
	}
}

func TestReconcileIgnoresOthersMarkedComments(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	h.gh.openPR(6, testAgent, sha1)
	h.gh.comments[6] = []*github.IssueComment{{
		ID:   github.Ptr(int64(99)),
		Body: github.Ptr(commentMarker + "\nnot the controller's"),
		User: &github.User{Login: github.Ptr("someone")},
	}}
	h.gh.nextID = 100
	h.reconcile(6)
	h.stacks.ready("projects/onyx/stacks/pr-6", "https://pr-6.preview.example.com/")
	h.reconcile(6)
	c := h.gh.commentsOf(6)
	if len(c) != 2 || !strings.Contains(c[1], "https://pr-6.preview.example.com/") {
		t.Errorf("comments = %q, want the other comment kept and one of the controller's", c)
	}
}

// drain reconciles every pull request in the controller's queue, until it
// holds none that is ready now.
func drain(t *testing.T, c *Controller) []int {
	t.Helper()
	var seen []int
	for c.Queue.Len() > 0 {
		n, _ := c.Queue.Get()
		seen = append(seen, n)
		if _, err := c.Reconciler.Reconcile(context.Background(), n); err != nil {
			t.Errorf("reconcile %d: %v", n, err)
		}
		c.Queue.Forget(n)
		c.Queue.Done(n)
	}
	slices.Sort(seen)
	return seen
}

func newTestController(h *harness) *Controller {
	q := NewQueue()
	h.t.Cleanup(q.ShutDown)
	return &Controller{Reconciler: h.r, Queue: q, Workers: 2, Interval: time.Hour, Log: h.r.Log}
}

func TestSyncDeletesOrphans(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	for _, n := range []int{1, 2, 3} {
		h.gh.openPR(n, testAgent, sha1)
		h.reconcile(n)
	}
	// A stack another controller made is not the controller's to delete.
	h.stacks.put(&apiv1.Stack{Name: "projects/onyx/stacks/other", Labels: map[string]string{"pr": "3"}})
	h.gh.update(2, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") })
	delete(h.gh.prs, 3) // gone from GitHub altogether

	c := newTestController(h)
	if err := c.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := drain(t, c), []int{1, 2, 3}; !slices.Equal(got, want) {
		t.Errorf("reconciled %v, want %v", got, want)
	}
	for name, want := range map[string]bool{
		"projects/onyx/stacks/pr-1":  true,
		"projects/onyx/stacks/pr-2":  false,
		"projects/onyx/stacks/pr-3":  false,
		"projects/onyx/stacks/other": true,
	} {
		if got := h.stacks.get(name) != nil; got != want {
			t.Errorf("%s exists = %v, want %v", name, got, want)
		}
	}
}

// TestPollMode runs the controller as poll mode does, with a short
// interval, and waits for it to find and preview a pull request opened
// after it started.
func TestPollMode(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	h.gh.openPR(1, testAgent, sha1)
	c := newTestController(h)
	c.Interval = 20 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		c.Run(ctx)
		close(done)
	}()
	waitFor(t, func() bool { return h.stacks.get("projects/onyx/stacks/pr-1") != nil })
	h.gh.openPR(2, testAgent, sha1)
	waitFor(t, func() bool { return h.stacks.get("projects/onyx/stacks/pr-2") != nil })
	h.gh.update(1, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") })
	waitFor(t, func() bool { return h.stacks.get("projects/onyx/stacks/pr-1") == nil })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestReconcileCapConcurrent reconciles more pull requests than the cap
// allows, all at once, with slow creates, and counts the stacks.
func TestReconcileCapConcurrent(t *testing.T) {
	h := newHarness(t)
	h.r.Config.MaxPreviews = 2
	h.stacks.createDelay = 20 * time.Millisecond
	h.pushImages(sha1)
	prs := []int{1, 2, 3, 4, 5, 6}
	for _, n := range prs {
		h.gh.openPR(n, testAgent, sha1)
	}
	var wg sync.WaitGroup
	for _, n := range prs {
		wg.Go(func() {
			if _, err := h.r.Reconcile(context.Background(), n); err != nil {
				t.Errorf("reconcile %d: %v", n, err)
			}
		})
	}
	wg.Wait()
	stacks, err := h.r.ManagedStacks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 2 || h.stacks.creates != 2 {
		t.Errorf("%d stacks from %d creates, want 2 and 2", len(stacks), h.stacks.creates)
	}
}

func TestReconcileOperationFailed(t *testing.T) {
	failed := &status.Status{Code: int32(connect.CodeFailedPrecondition), Message: "layer not ready"}
	tests := []struct {
		name  string
		setup func(h *harness)
	}{
		{
			name:  "create",
			setup: func(h *harness) { h.stacks.opError = failed },
		},
		{
			name: "update",
			setup: func(h *harness) {
				h.reconcile(1)
				h.stacks.opError = failed
				h.pushImages(sha2)
				h.gh.update(1, func(pr *github.PullRequest) { pr.Head.SHA = github.Ptr(sha2) })
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHarness(t)
			h.pushImages(sha1)
			h.gh.openPR(1, testAgent, sha1)
			tt.setup(h)
			_, err := h.r.Reconcile(context.Background(), 1)
			if got := connect.CodeOf(err); got != connect.CodeFailedPrecondition {
				t.Errorf("error %v has code %v, want %v", err, got, connect.CodeFailedPrecondition)
			}
		})
	}
}

func TestReconcileCreateAlreadyExists(t *testing.T) {
	h := newHarness(t)
	h.stacks.lostCreate = true
	h.pushImages(sha1)
	h.gh.openPR(1, testAgent, sha1)
	if got := h.reconcile(1); got != stackWait {
		t.Errorf("requeue after %v, want %v", got, stackWait)
	}
	if h.stacks.get("projects/onyx/stacks/pr-1") == nil {
		t.Error("no stack")
	}
}

func TestReconcileLeavesUnmanagedStack(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	name := "projects/onyx/stacks/pr-8"
	h.stacks.put(&apiv1.Stack{Name: name, Image: "example.com/hand-made:v1", Labels: map[string]string{"pr": "8"}})
	h.gh.openPR(8, testAgent, sha1)
	if got := h.reconcile(8); got != 0 {
		t.Errorf("requeue after %v, want 0", got)
	}
	if got := h.stacks.get(name).GetImage(); got != "example.com/hand-made:v1" || len(h.stacks.masks) != 0 {
		t.Errorf("image = %q after %d updates, want the stack untouched", got, len(h.stacks.masks))
	}
	h.gh.update(8, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") })
	h.reconcile(8)
	if h.stacks.get(name) == nil || h.stacks.deleteCalls != 0 {
		t.Errorf("deleted a stack the controller did not make (%d delete calls)", h.stacks.deleteCalls)
	}
}

func TestReconcileIneligibleWithoutStack(t *testing.T) {
	h := newHarness(t)
	h.gh.openPR(9, "stranger", sha1)
	h.reconcile(9)
	if h.stacks.deleteCalls != 0 {
		t.Errorf("%d delete calls for a pull request with no stack, want 0", h.stacks.deleteCalls)
	}
	h.gh.update(9, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") })
	h.reconcile(9)
	if c := h.gh.commentsOf(9); len(c) != 0 {
		t.Errorf("comments = %q, want none", c)
	}
}

func TestClosedOverCap(t *testing.T) {
	h := newHarness(t)
	h.r.Config.MaxPreviews = 1
	h.pushImages(sha1)
	h.gh.openPR(1, testAgent, sha1)
	h.gh.openPR(2, testAgent, sha1)
	h.reconcile(1)
	h.reconcile(2)
	h.gh.update(2, func(pr *github.PullRequest) { pr.State = github.Ptr("closed") })
	h.reconcile(2)
	c := h.gh.commentsOf(2)
	if len(c) != 1 || !strings.Contains(c[0], "closed before it had a preview") {
		t.Errorf("comments = %q, want the over-cap comment edited to say it closed with no preview", c)
	}
}

// TestUnimplemented checks that an API that answers UNIMPLEMENTED puts the
// pull request off for unimplementedWait, and that Sync queues nothing
// meanwhile.
func TestUnimplemented(t *testing.T) {
	h := newHarness(t)
	h.pushImages(sha1)
	h.gh.openPR(1, testAgent, sha1)
	h.gh.openPR(2, testAgent, sha1)
	h.stacks.unimplemented = true
	c := newTestController(h)

	c.Queue.Add(1)
	if !c.processNext(context.Background()) {
		t.Fatal("queue shut down")
	}
	if !c.apiDown() {
		t.Error("API not marked down after UNIMPLEMENTED")
	}
	if err := c.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := c.Queue.Len(); got != 0 {
		t.Errorf("queue holds %d ready now, want 0: pr 1 waits and Sync queues nothing", got)
	}

	// Sync is what finds the API down first, too.
	c2 := newTestController(h)
	if err := c2.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !c2.apiDown() || c2.Queue.Len() != 0 {
		t.Errorf("down = %v, queued %d; want down and none queued", c2.apiDown(), c2.Queue.Len())
	}
}

// TestPaging puts more pull requests, stacks and comments than one page of
// the fakes holds.
func TestPaging(t *testing.T) {
	h := newHarness(t)
	h.r.Config.MaxPreviews = 10
	h.pushImages(sha1)
	for n := 1; n <= 5; n++ {
		h.gh.openPR(n, testAgent, sha1)
		h.reconcile(n)
	}
	for n := 6; n <= 7; n++ {
		h.stacks.put(&apiv1.Stack{
			Name:   "projects/onyx/stacks/pr-" + strconv.Itoa(n),
			Labels: map[string]string{"pr": strconv.Itoa(n), "managed-by": "pr-previews"},
		})
	}
	stacks, err := h.r.ManagedStacks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(stacks) != 7 {
		t.Errorf("listed %d stacks, want 7", len(stacks))
	}

	c := newTestController(h)
	if err := c.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, want := drain(t, c), []int{1, 2, 3, 4, 5, 6, 7}; !slices.Equal(got, want) {
		t.Errorf("reconciled %v, want %v", got, want)
	}
	for _, n := range []int{6, 7} {
		if h.stacks.get("projects/onyx/stacks/pr-"+strconv.Itoa(n)) != nil {
			t.Errorf("orphan pr-%d on a later page kept", n)
		}
	}

	// The controller's comment comes after a few pages of others'.
	for i := range 5 {
		h.gh.comments[1] = append(h.gh.comments[1], &github.IssueComment{
			ID: github.Ptr(int64(1000 + i)), Body: github.Ptr("lgtm"), User: &github.User{Login: github.Ptr("someone")},
		})
	}
	h.stacks.ready("projects/onyx/stacks/pr-1", "https://one.preview.example.com/")
	h.reconcile(1)
	h.stacks.ready("projects/onyx/stacks/pr-1", "https://two.preview.example.com/")
	h.reconcile(1)
	var ours []string
	for _, b := range h.gh.commentsOf(1) {
		if strings.HasPrefix(b, commentMarker) {
			ours = append(ours, b)
		}
	}
	if len(ours) != 1 || !strings.Contains(ours[0], "two.preview") {
		t.Errorf("controller comments = %q, want one, edited to the second URL", ours)
	}
}
