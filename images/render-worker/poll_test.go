package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
)

func TestMovedPast(t *testing.T) {
	for name, tc := range map[string]struct {
		head string
		st   PromoteState
		want bool
	}{
		"no head":                {"", PromoteState{}, false},
		"no run kept":            {commitB, PromoteState{}, true},
		"running":                {commitB, PromoteState{Found: true, Running: true, LastCommit: commitB}, true},
		"closed at head":         {commitB, PromoteState{Found: true, LastCommit: commitB}, false},
		"closed before head":     {commitB, PromoteState{Found: true, LastCommit: commitA}, true},
		"closed with no attempt": {commitB, PromoteState{Found: true}, true},
	} {
		if got := movedPast(Heads{Commit: tc.head}, tc.st); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

type fakeTemporal struct {
	desc     *workflowDescription
	descErr  error
	summary  Summary
	sumErr   error
	signals  []Request
	describe int
}

func (f *fakeTemporal) DescribeWorkflowExecution(context.Context, string, string) (*workflowDescription, error) {
	f.describe++
	return f.desc, f.descErr
}

func (f *fakeTemporal) LastSummary(context.Context, string, string) (Summary, error) {
	return f.summary, f.sumErr
}

func (f *fakeTemporal) SignalWithStart(_ context.Context, r Request) error {
	f.signals = append(f.signals, r)
	return nil
}

func TestLastRendered(t *testing.T) {
	ctx := context.Background()
	closed := &workflowDescription{RunID: "r1", Status: enums.WORKFLOW_EXECUTION_STATUS_COMPLETED}
	for name, tc := range map[string]struct {
		f    *fakeTemporal
		want PromoteState
		err  bool
	}{
		"not found":      {&fakeTemporal{descErr: serviceerror.NewNotFound("gone")}, PromoteState{}, false},
		"describe fails": {&fakeTemporal{descErr: errors.New("unavailable")}, PromoteState{}, true},
		"running": {&fakeTemporal{desc: &workflowDescription{RunID: "r1", Status: enums.WORKFLOW_EXECUTION_STATUS_RUNNING}},
			PromoteState{Found: true, Running: true, RunID: "r1", Status: "Running"}, false},
		"closed, last attempt": {&fakeTemporal{desc: closed, summary: Summary{Attempts: []Attempt{{Commit: commitA}, {Commit: commitB}}}},
			PromoteState{Found: true, RunID: "r1", Status: "Completed", LastCommit: commitB}, false},
		"closed with no summary": {&fakeTemporal{desc: &workflowDescription{RunID: "r1", Status: enums.WORKFLOW_EXECUTION_STATUS_TERMINATED}, sumErr: errors.New("terminated")},
			PromoteState{Found: true, RunID: "r1", Status: "Terminated"}, false},
	} {
		p := &Poller{Client: tc.f}
		got, err := p.LastRendered(ctx, "marina")
		if (err != nil) != tc.err {
			t.Errorf("%s: error %v", name, err)
		}
		if got != tc.want {
			t.Errorf("%s: got %+v, want %+v", name, got, tc.want)
		}
	}
}

// runPoll runs PollMain with main's head at head and the cluster's
// workflow in state st, and reports whether it signalled.
func runPoll(t *testing.T, head string, st PromoteState) (PollResult, []Request) {
	return runPollHeads(t, Heads{Commit: head}, st)
}

// runPollHeads runs PollMain with the heads, main's and the site's.
func runPollHeads(t *testing.T, heads Heads, st PromoteState) (PollResult, []Request) {
	t.Helper()
	var s testsuite.WorkflowTestSuite
	e := s.NewTestWorkflowEnvironment()
	var signals []Request
	e.RegisterWorkflowWithOptions(PollMain, pollWorkflowOptions())
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) (Heads, error) { return Heads{}, nil }, activity.RegisterOptions{Name: ResolveHeadsActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, c string) (PromoteState, error) { return PromoteState{}, nil }, activity.RegisterOptions{Name: LastRenderedActivity})
	e.RegisterActivityWithOptions(func(ctx context.Context, r Request) error { return nil }, activity.RegisterOptions{Name: SignalPromoteActivity})
	e.OnActivity(ResolveHeadsActivity, mock.Anything, Request{Cluster: "marina"}).Return(heads, nil)
	e.OnActivity(LastRenderedActivity, mock.Anything, "marina").Return(st, nil)
	e.OnActivity(SignalPromoteActivity, mock.Anything, mock.Anything).Return(func(_ context.Context, r Request) error {
		signals = append(signals, r)
		return nil
	})
	e.ExecuteWorkflow(PollWorkflowName, Request{Cluster: "marina"})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var res PollResult
	if err := e.GetWorkflowResult(&res); err != nil {
		t.Fatal(err)
	}
	return res, signals
}

func TestPollSignalsWhenMainMoved(t *testing.T) {
	res, signals := runPoll(t, commitB, PromoteState{Found: true, LastCommit: commitA})
	if !res.Signalled || len(signals) != 1 || signals[0] != (Request{Cluster: "marina"}) {
		t.Errorf("result %+v, signals %+v: want one request for marina's main head", res, signals)
	}
}

func TestPollQuietWhenRendered(t *testing.T) {
	res, signals := runPoll(t, commitB, PromoteState{Found: true, LastCommit: commitB})
	if res.Signalled || len(signals) != 0 {
		t.Errorf("result %+v, signals %+v: want none", res, signals)
	}
}

func TestPollSignalsWithNoRun(t *testing.T) {
	if res, signals := runPoll(t, commitB, PromoteState{}); !res.Signalled || len(signals) != 1 {
		t.Errorf("result %+v, signals %+v", res, signals)
	}
}

func TestScheduleOptions(t *testing.T) {
	o := scheduleOptions("marina", 5*time.Minute)
	a, ok := o.Action.(*client.ScheduleWorkflowAction)
	if o.ID != "poll-main-marina" || !ok || a.Workflow != PollWorkflowName || a.TaskQueue != PromoteQueue {
		t.Fatalf("%+v", o)
	}
	if len(o.Spec.Intervals) != 1 || o.Spec.Intervals[0].Every != 5*time.Minute {
		t.Errorf("spec %+v", o.Spec)
	}
	if o.Overlap != enums.SCHEDULE_OVERLAP_POLICY_SKIP {
		t.Errorf("overlap %v", o.Overlap)
	}
	if len(a.Args) != 1 || a.Args[0] != (Request{Cluster: "marina"}) {
		t.Errorf("args %+v", a.Args)
	}
}
