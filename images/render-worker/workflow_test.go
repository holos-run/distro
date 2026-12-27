package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

const (
	commitA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	commitB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	commitC = "cccccccccccccccccccccccccccccccccccccccc"
)

func candidate(commit string) Candidate {
	return Candidate{
		Cluster:    "marina",
		Revision:   commit,
		Source:     "https://github.com/holos-run/distro",
		Tag:        "00000001-20261208T000000Z-" + commit[:12],
		Manifest:   Manifest{SHA256: "sha256:m", Tree: "sha256:t"},
		Components: Artifact{Repository: "quay/candidates/components", Digest: "sha256:c-" + commit[:4]},
		Apps:       Artifact{Repository: "quay/candidates/apps", Digest: "sha256:a-" + commit[:4]},
	}
}

func passed(c Candidate) PromoteResult {
	r := PromoteResult{Cluster: c.Cluster, Revision: c.Revision, Tag: c.Tag, Promoted: true}
	for _, g := range []string{"main-head", "candidate", "signed-commit", "on-main", "newer-than-last-promoted", "trusted-tag", "pins", "attestation"} {
		r.Gates = append(r.Gates, Gate{Gate: g, Passed: true, Detail: "ok"})
	}
	return r
}

type env struct {
	testsuite.WorkflowTestSuite
	*testsuite.TestWorkflowEnvironment
	rendered []string
	promoted []PromoteRequest
	// head and site are main's head and, for a target with a site, the
	// site's, as ResolveHeads reads them.
	head, site string
	resolved   int
	// unchanged answers for Unchanged, which counts its calls in asked.
	unchanged func(Request) (bool, error)
	asked     int
}

// registerHeads stands in for ResolveHeads: a request's own commits, or the
// heads.
func (e *env) registerHeads() {
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (Heads, error) {
		e.resolved++
		h := Heads{Commit: r.Commit, Site: r.Site}
		if h.Commit == "" {
			h.Commit = e.head
		}
		if h.Site == "" {
			h.Site = e.site
		}
		return h, nil
	}, activity.RegisterOptions{Name: ResolveHeadsActivity})
}

// newEnv registers the workflow and stands in for its activities: render
// takes ten minutes of the workflow's clock, and promote answers with what
// result gives for the candidate.
func newEnv(t *testing.T, result func(Candidate) PromoteResult) *env {
	e := &env{}
	e.TestWorkflowEnvironment = e.NewTestWorkflowEnvironment()
	e.SetStartWorkflowOptions(startOptions("marina"))
	e.RegisterWorkflowWithOptions(PromoteCluster, workflowOptions())
	e.registerHeads()
	e.RegisterActivityWithOptions(func(ctx context.Context) (string, error) { return "", nil }, activity.RegisterOptions{Name: ResolveMainActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, c []string) (string, error) { return "", nil }, activity.RegisterOptions{Name: NewestActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, cluster string, hs []Heads) (Heads, error) { return Heads{}, nil }, activity.RegisterOptions{Name: NewestHeadsActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (bool, error) {
		e.asked++
		if e.unchanged == nil {
			return false, nil
		}
		return e.unchanged(r)
	}, activity.RegisterOptions{Name: UnchangedActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (Candidate, error) { return Candidate{}, nil }, activity.RegisterOptions{Name: RenderActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r PromoteRequest) (PromoteResult, error) { return PromoteResult{}, nil }, activity.RegisterOptions{Name: PromoteActivity})
	// main's first-parent line is C, B, A: C is the newest.
	e.OnActivity(NewestActivity, mock.Anything, mock.Anything).Return(func(_ context.Context, cs []string) (string, error) {
		for _, want := range []string{commitC, commitB, commitA} {
			if slices.Contains(cs, want) {
				return want, nil
			}
		}
		return cs[len(cs)-1], nil
	})
	// The site's line is S2, S1, for a request with a site.
	e.OnActivity(NewestHeadsActivity, mock.Anything, mock.Anything, mock.Anything).Return(func(_ context.Context, _ string, hs []Heads) (Heads, error) {
		for _, want := range []string{siteS2, siteS1, commitC, commitB, commitA} {
			for _, h := range hs {
				if want == h.Site || h.Site == "" && want == h.Commit {
					return h, nil
				}
			}
		}
		return hs[len(hs)-1], nil
	})
	e.OnActivity(RenderActivity, mock.Anything, mock.Anything).After(10 * time.Minute).Return(
		func(_ context.Context, r Request) (Candidate, error) {
			if r.Site != "" {
				e.rendered = append(e.rendered, r.Commit+"+"+r.Site)
			} else {
				e.rendered = append(e.rendered, r.Commit)
			}
			c := candidate(r.Commit)
			if r.Site != "" {
				c.Site = &Site{Revision: r.Site}
			}
			return c, nil
		})
	e.OnActivity(PromoteActivity, mock.Anything, mock.Anything).Return(
		func(_ context.Context, r PromoteRequest) (PromoteResult, error) {
			e.promoted = append(e.promoted, r)
			return result(r.Candidate), nil
		})
	return e
}

func (e *env) signal(after time.Duration, commit string) {
	e.RegisterDelayedCallback(func() {
		e.SignalWorkflow(SignalName, Request{Cluster: "marina", Commit: commit})
	}, after)
}

// TestCoalesces: requests that arrive while a render runs collapse to the
// newest, and a request for the commit just rendered is dropped.
func TestCoalesces(t *testing.T) {
	e := newEnv(t, passed)
	// The first render runs from 0 to 10 minutes: B and then C arrive.
	e.signal(time.Minute, commitB)
	e.signal(2*time.Minute, commitC)
	// The second render, of C, runs from 10 to 20: C again, which is
	// what it renders, arrives.
	e.signal(15*time.Minute, commitC)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})

	if !e.IsWorkflowCompleted() {
		t.Fatal("not completed")
	}
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.rendered, ","); got != commitA+","+commitC {
		t.Errorf("rendered %s, want A then C", got)
	}
	var s Summary
	if err := e.GetWorkflowResult(&s); err != nil {
		t.Fatal(err)
	}
	if len(s.Attempts) != 2 || !s.Attempts[0].Promoted || !s.Attempts[1].Promoted {
		t.Errorf("summary %+v", s)
	}
	// The invocation recorded in the attestation names the run.
	for _, p := range e.promoted {
		if !strings.HasPrefix(p.Invocation, WorkflowID("marina")+"/") {
			t.Errorf("invocation %q", p.Invocation)
		}
	}
}

// TestRefusalNamesGate: a refusal is the promote activity's result, with
// its gates, and the workflow fails naming the gate that failed.
func TestRefusalNamesGate(t *testing.T) {
	e := newEnv(t, func(c Candidate) PromoteResult {
		r := passed(c)
		r.Promoted = false
		r.Gates[2] = Gate{Gate: "signed-commit", Passed: false, Detail: "no good signature by a key in holos/signing-keys/"}
		return r
	})
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})

	err := e.GetWorkflowError()
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrRefused {
		t.Fatalf("got %v, want a %s ApplicationError", err, ErrRefused)
	}
	if !strings.Contains(app.Error(), "signed-commit") {
		t.Errorf("%q does not name the gate", app.Error())
	}
	var s Summary
	if err := app.Details(&s); err != nil {
		t.Fatal(err)
	}
	if len(s.Attempts) != 1 || strings.Join(s.Attempts[0].FailedGates, ",") != "signed-commit" {
		t.Errorf("summary %+v", s)
	}
	if len(e.promoted) != 1 {
		t.Errorf("promote ran %d times, want once: a refusal is not retried", len(e.promoted))
	}
}

// TestAlreadyPromoted: a commit promoted before completes, as already
// promoted, and is rendered once.
func TestAlreadyPromoted(t *testing.T) {
	e := newEnv(t, func(c Candidate) PromoteResult {
		r := passed(c)
		r.AlreadyPromoted = true
		r.Last = &Last{Tag: c.Tag, Revision: c.Revision, Digest: c.Apps.Digest, Builder: "worker"}
		return r
	})
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var s Summary
	if err := e.GetWorkflowResult(&s); err != nil {
		t.Fatal(err)
	}
	if len(s.Attempts) != 1 || !s.Attempts[0].AlreadyPromoted || !s.Attempts[0].Promoted {
		t.Errorf("summary %+v", s)
	}
}

// TestMainHead: with no commit, the workflow renders main's head as it
// resolves it, and a second request for main resolving to the same commit
// renders nothing more.
func TestMainHead(t *testing.T) {
	e := newEnv(t, passed)
	e.head = commitB
	e.signal(time.Minute, "")
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina"})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.rendered, ","); got != commitB {
		t.Errorf("rendered %s, want B once", got)
	}
}

// TestUnchanged: a request for the heads renders nothing where the site's head
// changes nothing for the cluster, and renders where that is not known. One
// that names a commit renders without asking.
func TestUnchanged(t *testing.T) {
	yes := func(Request) (bool, error) { return true, nil }
	fails := func(Request) (bool, error) { return false, errors.New("no floor") }
	for _, tc := range []struct {
		name      string
		req       Request
		site      string
		unchanged func(Request) (bool, error)
		rendered  int
		asked     int
	}{
		{"unchanged", Request{Cluster: "marina"}, siteS1, yes, 0, 1},
		{"not known", Request{Cluster: "marina"}, siteS1, fails, 1, 2},
		{"a named commit", Request{Cluster: "marina", Commit: commitA, Site: siteS1}, siteS1, yes, 1, 0},
		{"a named site commit", Request{Cluster: "marina", Site: siteS1}, siteS1, yes, 1, 0},
		{"no site", Request{Cluster: "marina"}, "", yes, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, passed)
			e.head, e.site, e.unchanged = commitA, tc.site, tc.unchanged
			e.ExecuteWorkflow(WorkflowName, tc.req)
			if err := e.GetWorkflowError(); err != nil {
				t.Fatal(err)
			}
			var s Summary
			if err := e.GetWorkflowResult(&s); err != nil {
				t.Fatal(err)
			}
			if len(e.rendered) != tc.rendered || e.asked != tc.asked {
				t.Errorf("rendered %v, asked %d times", e.rendered, e.asked)
			}
			// The poll reads the last attempt's commits, so it asks for no more.
			if len(s.Attempts) != 1 || s.Attempts[0].Site != tc.site || s.Attempts[0].Commit != commitA || s.Attempts[0].Unchanged != (tc.rendered == 0) {
				t.Errorf("summary %+v", s)
			}
		})
	}
}

// TestPairedPushes: a push to the distro and one to the site a few seconds
// apart are one render, of both commits.
func TestPairedPushes(t *testing.T) {
	e := newEnv(t, passed)
	e.head, e.site = commitA, commitB
	e.RegisterDelayedCallback(func() {
		e.site = commitC
		e.SignalWorkflow(SignalName, Request{Cluster: "marina"})
	}, 10*time.Second)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina"})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.rendered, ","); got != commitA+"+"+commitC {
		t.Errorf("rendered %s, want one render of A with site C", got)
	}
	if e.resolved != 1 {
		t.Errorf("resolved the heads %d times, want once", e.resolved)
	}
}

// TestLaterSitePush: a site push after the wait, during the render, is a
// render of its own, of the same distro commit.
func TestLaterSitePush(t *testing.T) {
	e := newEnv(t, passed)
	e.head, e.site = commitA, commitB
	e.RegisterDelayedCallback(func() {
		e.site = commitC
		e.SignalWorkflow(SignalName, Request{Cluster: "marina"})
	}, time.Minute)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina"})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.rendered, ","); got != commitA+"+"+commitB+","+commitA+"+"+commitC {
		t.Errorf("rendered %s, want A with site B, then A with site C", got)
	}
}

// TestSettleWait: only a request for the heads waits, and a run that
// started before the wait replays without it.
func TestSettleWait(t *testing.T) {
	const work = 10 * time.Minute // the render
	for _, tc := range []struct {
		name string
		req  Request
		old  bool
		want time.Duration
	}{
		{name: "heads", req: Request{Cluster: "marina"}, want: work + settleWait},
		{name: "commit", req: Request{Cluster: "marina", Commit: commitA}, want: work},
		{name: "heads, before the wait", req: Request{Cluster: "marina"}, old: true, want: work},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, passed)
			e.head = commitA
			if tc.old {
				e.OnGetVersion(siteVersion, workflow.DefaultVersion, workflow.Version(1)).Return(workflow.Version(1))
				e.OnGetVersion(settleVersion, workflow.DefaultVersion, workflow.Version(1)).Return(workflow.DefaultVersion)
			}
			start := e.Now()
			e.ExecuteWorkflow(WorkflowName, tc.req)
			if err := e.GetWorkflowError(); err != nil {
				t.Fatal(err)
			}
			if d := e.Now().Sub(start).Round(time.Second); d != tc.want {
				t.Errorf("took %v, want %v", d, tc.want)
			}
		})
	}
}

// TestRenderFails: a render that fails after its retries fails the
// workflow with the error, and promote never runs.
func TestRenderFails(t *testing.T) {
	e := &env{}
	e.TestWorkflowEnvironment = e.NewTestWorkflowEnvironment()
	e.RegisterWorkflowWithOptions(PromoteCluster, workflowOptions())
	e.registerHeads()
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (Candidate, error) { return Candidate{}, nil }, activity.RegisterOptions{Name: RenderActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r PromoteRequest) (PromoteResult, error) { return PromoteResult{}, nil }, activity.RegisterOptions{Name: PromoteActivity})
	e.OnActivity(RenderActivity, mock.Anything, mock.Anything).Return(Candidate{},
		temporal.NewNonRetryableApplicationError("commit aaaa may not be rendered: on-main: not on main's first-parent line", ErrSourceRefused, nil))
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})
	var app *temporal.ApplicationError
	if err := e.GetWorkflowError(); !errors.As(err, &app) || app.Type() != ErrFailed || !strings.Contains(app.Error(), "first-parent") {
		t.Fatalf("got %v", err)
	}
}

// TestBadRequest: a request that is not a cluster and a full commit fails
// before anything runs.
func TestBadRequest(t *testing.T) {
	e := newEnv(t, passed)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: "main"})
	if err := e.GetWorkflowError(); err == nil {
		t.Fatal("no error")
	}
	if len(e.rendered) != 0 {
		t.Error("rendered")
	}
}

// TestOlderNeverReplacesNewer: C then B arrive during A's render; C is
// newer on main, so C is rendered next and B never.
func TestOlderNeverReplacesNewer(t *testing.T) {
	e := newEnv(t, passed)
	e.signal(time.Minute, commitC)
	e.signal(2*time.Minute, commitB)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.rendered, ","); got != commitA+","+commitC {
		t.Errorf("rendered %s, want A then C", got)
	}
}

// TestMainHeadWins: a request for main's head and one for B arrive during
// A's render: main's head is rendered next, as it resolves.
func TestMainHeadWins(t *testing.T) {
	e := newEnv(t, passed)
	e.head = commitC
	e.signal(time.Minute, "")
	e.signal(2*time.Minute, commitB)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.rendered, ","); got != commitA+","+commitC {
		t.Errorf("rendered %s, want A then main's head, C", got)
	}
}

// TestCopyFailedRetried: a copy that fails once is retried by the
// activity's retry policy, and the commit is promoted.
func TestCopyFailedRetried(t *testing.T) {
	e := &env{}
	e.TestWorkflowEnvironment = e.NewTestWorkflowEnvironment()
	e.RegisterWorkflowWithOptions(PromoteCluster, workflowOptions())
	e.registerHeads()
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (Candidate, error) { return Candidate{}, nil }, activity.RegisterOptions{Name: RenderActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r PromoteRequest) (PromoteResult, error) { return PromoteResult{}, nil }, activity.RegisterOptions{Name: PromoteActivity})
	e.OnActivity(RenderActivity, mock.Anything, mock.Anything).Return(candidate(commitA), nil)
	e.OnActivity(PromoteActivity, mock.Anything, mock.Anything).Return(PromoteResult{},
		temporal.NewApplicationError("promote passed every gate but did not finish: the registry went away", ErrCopyFailed)).Once()
	e.OnActivity(PromoteActivity, mock.Anything, mock.Anything).Return(passed(candidate(commitA)), nil).Once()
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var s Summary
	if err := e.GetWorkflowResult(&s); err != nil || len(s.Attempts) != 1 || !s.Attempts[0].Promoted {
		t.Fatalf("summary %+v, %v", s, err)
	}
}

// TestRateLimitedWaits: a promotion GitHub's rate limit refused runs again
// once the limit is reset, not at the retry policy's interval.
func TestRateLimitedWaits(t *testing.T) {
	e := &env{}
	e.TestWorkflowEnvironment = e.NewTestWorkflowEnvironment()
	e.RegisterWorkflowWithOptions(PromoteCluster, workflowOptions())
	e.registerHeads()
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (Candidate, error) { return Candidate{}, nil }, activity.RegisterOptions{Name: RenderActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r PromoteRequest) (PromoteResult, error) { return PromoteResult{}, nil }, activity.RegisterOptions{Name: PromoteActivity})
	e.OnActivity(RenderActivity, mock.Anything, mock.Anything).Return(candidate(commitA), nil)
	e.OnActivity(PromoteActivity, mock.Anything, mock.Anything).Return(PromoteResult{},
		temporal.NewApplicationErrorWithOptions("the pins gate met GitHub's rate limit", ErrRateLimited,
			temporal.ApplicationErrorOptions{NextRetryDelay: 40 * time.Minute})).Once()
	e.OnActivity(PromoteActivity, mock.Anything, mock.Anything).Return(passed(candidate(commitA)), nil).Once()
	start := e.Now()
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var s Summary
	if err := e.GetWorkflowResult(&s); err != nil || len(s.Attempts) != 1 || !s.Attempts[0].Promoted {
		t.Fatalf("summary %+v, %v", s, err)
	}
	if d := e.Now().Sub(start); d < 40*time.Minute {
		t.Errorf("promoted after %v, before the limit was reset", d)
	}
}
