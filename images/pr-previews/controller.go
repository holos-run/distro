package main

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/go-github/v93/github"
	"k8s.io/client-go/util/workqueue"
)

// Controller runs the reconcile of each pull request in the queue, a few at
// once, and lists the open pull requests and the previews every interval.
// The queue holds a pull request's number at most once, so a burst of
// deliveries for one pull request is one reconcile.
type Controller struct {
	Reconciler *Reconciler
	Queue      workqueue.TypedRateLimitingInterface[int]
	Workers    int
	// Interval is how often Sync runs: the poll interval in poll mode, the
	// resync interval in webhook mode.
	Interval time.Duration
	Log      *slog.Logger

	mu sync.Mutex
	// apiDownUntil is when the Holos API last answered UNIMPLEMENTED,
	// plus unimplementedWait. Until then Sync queues nothing.
	apiDownUntil time.Time
}

// unimplementedWait is the wait after the Holos API answers UNIMPLEMENTED,
// as it does where the platform does not serve the StackService yet. A
// retry sooner would not change the answer.
const unimplementedWait = 10 * time.Minute

func (c *Controller) apiDown() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Before(c.apiDownUntil)
}

// unimplemented records that the Holos API answered UNIMPLEMENTED. It warns
// once each time the API goes down, not on every call.
func (c *Controller) unimplemented(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !time.Now().Before(c.apiDownUntil) {
		c.Log.Warn("the Holos API does not implement the call; waiting", "wait", unimplementedWait, "error", err)
	}
	c.apiDownUntil = time.Now().Add(unimplementedWait)
}

// NewQueue returns the controller's queue, with client-go's default
// controller rate limiter: per-item exponential backoff on failure, and an
// overall bucket.
func NewQueue() workqueue.TypedRateLimitingInterface[int] {
	return workqueue.NewTypedRateLimitingQueueWithConfig(
		workqueue.DefaultTypedControllerRateLimiter[int](),
		workqueue.TypedRateLimitingQueueConfig[int]{Name: "pr-previews"},
	)
}

// Run runs the workers and the sync loop until ctx is done, then shuts the
// queue down and returns once every worker has stopped. A reconcile in
// flight is cancelled with ctx; each is safe to repeat.
func (c *Controller) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range c.Workers {
		wg.Go(func() {
			for c.processNext(ctx) {
			}
		})
	}
	wg.Go(func() {
		t := time.NewTicker(c.Interval)
		defer t.Stop()
		for {
			if err := c.Sync(ctx); err != nil {
				c.Log.Error("sync failed", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	<-ctx.Done()
	c.Queue.ShutDown()
	wg.Wait()
}

// processNext reconciles the next pull request in the queue. It returns
// false when the queue is shut down.
func (c *Controller) processNext(ctx context.Context) bool {
	n, shutdown := c.Queue.Get()
	if shutdown {
		return false
	}
	defer c.Queue.Done(n)
	after, err := c.Reconciler.Reconcile(ctx, n)
	switch {
	case connect.CodeOf(err) == connect.CodeUnimplemented:
		c.unimplemented(err)
		c.Queue.Forget(n)
		c.Queue.AddAfter(n, unimplementedWait)
	case err != nil:
		c.Log.Error("reconcile failed", "pr", n, "error", err)
		c.Queue.AddRateLimited(n)
	case after > 0:
		c.Queue.Forget(n)
		c.Queue.AddAfter(n, after)
	default:
		c.Queue.Forget(n)
	}
	return true
}

// Sync enqueues every open pull request to the base branch, and every pull
// request whose preview the controller made but which is no longer open, so
// that its reconcile deletes the preview.
//
// While the Holos API answers UNIMPLEMENTED it queues nothing, so the waits
// of the pull requests already queued hold.
func (c *Controller) Sync(ctx context.Context) error {
	if c.apiDown() {
		c.Log.Debug("sync skipped: the Holos API does not implement the StackService")
		return nil
	}
	r := c.Reconciler
	stacks, err := r.ManagedStacks(ctx)
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		c.unimplemented(err)
		return nil
	}
	if err != nil {
		return err
	}
	owner, repo := r.ownerRepo()
	open := map[int]bool{}
	opts := &github.PullRequestListOptions{
		State:       "open",
		Base:        r.Config.BaseBranch,
		ListOptions: github.ListOptions{PerPage: 100},
	}
	for {
		prs, resp, err := r.GitHub.PullRequests.List(ctx, owner, repo, opts)
		if err != nil {
			return fmt.Errorf("listing open pull requests of %s: %w", r.Config.Repository, err)
		}
		for _, pr := range prs {
			open[pr.GetNumber()] = true
			c.Queue.Add(pr.GetNumber())
		}
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	orphans := 0
	for _, s := range stacks {
		n, err := strconv.Atoi(s.GetLabels()[labelPR])
		if err != nil || n <= 0 {
			c.Log.Warn("stack has no pull request number in its label", "stack", s.GetName(), "label", s.GetLabels()[labelPR])
			continue
		}
		if !open[n] {
			orphans++
			c.Queue.Add(n)
		}
	}
	c.Log.Debug("synced", "open", len(open), "previews", len(stacks), "orphans", orphans)
	return nil
}
