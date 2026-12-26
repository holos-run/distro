package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// The poll is the push webhook's fallback (interview Q5a): a Temporal
// schedule per target cluster, poll-main-<cluster>, which the promote
// worker creates or updates when it starts, runs PollMain every
// PollInterval. PollMain reads main's head and the cluster's workflow,
// and signals the workflow for main's head when main moved past the last
// commit the workflow rendered, so a missed delivery is picked up within
// one interval. For a target with a site, it reads the site's head and the
// distro commit that head pins, and signals when that pair is not the one the
// workflow rendered last: a push to the distro alone moves neither.
const (
	PollWorkflowName = "PollMain"

	LastRenderedActivity  = "LastRendered"
	SignalPromoteActivity = "SignalPromote"

	// PollInterval is how often the schedule polls by default.
	PollInterval = 5 * time.Minute
)

// ScheduleID is a cluster's poll schedule.
func ScheduleID(cluster string) string { return "poll-main-" + cluster }

// PromoteState is what the poll reads of a cluster's workflow: whether it
// has a run Temporal still keeps, whether that run is running, and the
// commit the closed run tried last, empty if it tried none or its result
// cannot be read.
type PromoteState struct {
	Found      bool   `json:"found"`
	Running    bool   `json:"running"`
	RunID      string `json:"runId,omitempty"`
	Status     string `json:"status,omitempty"`
	LastCommit string `json:"lastCommit,omitempty"`
	// LastSite is the site commit of that attempt, for a target with a
	// site.
	LastSite string `json:"lastSite,omitempty"`
}

// PollResult is PollMain's result.
type PollResult struct {
	Cluster   string       `json:"cluster"`
	Head      string       `json:"head"`
	Site      string       `json:"site,omitempty"`
	State     PromoteState `json:"state"`
	Signalled bool         `json:"signalled"`
}

// movedPast reports whether main's head moved past the last commit the
// cluster's workflow rendered, so the poll should ask for it:
//
//   - no run kept (none yet, or past the namespace's retention): ask, which
//     at worst renders main once more and promote answers alreadyPromoted;
//   - a run is running: ask; the request coalesces, and the run drops a
//     request for main's head that resolves to the commit it just rendered;
//   - the run closed: ask only if the heads are not the pair it tried
//     last, main's head or, for a target with a site, the site's head and
//     the distro commit it pins, whether that pair was promoted, already promoted, refused or failed.
//     A refused or failed pair is not tried again every interval: a new
//     commit on that main, or a start by hand, tries again.
func movedPast(heads Heads, st PromoteState) bool {
	switch {
	case heads.Commit == "":
		return false
	case !st.Found, st.Running:
		return true
	}
	return st.LastCommit != heads.Commit || st.LastSite != heads.Site
}

var pollActivityOptions = workflow.ActivityOptions{
	TaskQueue:           PromoteQueue,
	StartToCloseTimeout: time.Minute,
	RetryPolicy: &temporal.RetryPolicy{
		InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 3,
	},
}

// PollMain is one poll of a cluster: main's head, the cluster's workflow,
// and a signal for main's head if main moved past what it rendered.
func PollMain(ctx workflow.Context, req Request) (PollResult, error) {
	res := PollResult{Cluster: req.Cluster}
	if err := req.validate(); err != nil {
		return res, temporal.NewNonRetryableApplicationError(err.Error(), ErrFailed, nil)
	}
	ctx = workflow.WithActivityOptions(ctx, pollActivityOptions)
	var heads Heads
	if workflow.GetVersion(ctx, siteVersion, workflow.DefaultVersion, 1) == 1 {
		if err := workflow.ExecuteActivity(ctx, ResolveHeadsActivity, Request{Cluster: req.Cluster}).Get(ctx, &heads); err != nil {
			return res, err
		}
	} else if err := workflow.ExecuteActivity(ctx, ResolveMainActivity).Get(ctx, &heads.Commit); err != nil {
		return res, err
	}
	res.Head, res.Site = heads.Commit, heads.Site
	if err := workflow.ExecuteActivity(ctx, LastRenderedActivity, req.Cluster).Get(ctx, &res.State); err != nil {
		return res, err
	}
	if !movedPast(heads, res.State) {
		return res, nil
	}
	if err := workflow.ExecuteActivity(ctx, SignalPromoteActivity, Request{Cluster: req.Cluster}).Get(ctx, nil); err != nil {
		return res, err
	}
	res.Signalled = true
	workflow.GetLogger(ctx).Info("main moved; asked for the heads", "cluster", req.Cluster, "head", res.Head, "site", res.Site,
		"last", res.State.LastCommit, "lastSite", res.State.LastSite)
	return res, nil
}

func pollWorkflowOptions() workflow.RegisterOptions {
	return workflow.RegisterOptions{Name: PollWorkflowName}
}

// temporalClient is what the poll's activities use of a Temporal client.
type temporalClient interface {
	DescribeWorkflowExecution(ctx context.Context, workflowID, runID string) (*workflowDescription, error)
	LastSummary(ctx context.Context, workflowID, runID string) (Summary, error)
	SignalWithStart(ctx context.Context, req Request) error
}

// Poller holds the poll's activities, which need the worker's client.
type Poller struct {
	Client temporalClient
}

// LastRendered reads the cluster's workflow: its latest run, and, when it
// closed, the commit it tried last.
func (p *Poller) LastRendered(ctx context.Context, cluster string) (PromoteState, error) {
	var st PromoteState
	id := WorkflowID(cluster)
	d, err := p.Client.DescribeWorkflowExecution(ctx, id, "")
	if err != nil {
		var nf *serviceerror.NotFound
		if errors.As(err, &nf) {
			return st, nil
		}
		return st, err
	}
	st.Found, st.RunID, st.Status = true, d.RunID, d.Status.String()
	if d.Status == enums.WORKFLOW_EXECUTION_STATUS_RUNNING {
		st.Running = true
		return st, nil
	}
	s, err := p.Client.LastSummary(ctx, id, d.RunID)
	if err != nil {
		// A run that ended without a summary, terminated or timed out:
		// no commit, so the poll asks again.
		return st, nil
	}
	if n := len(s.Attempts); n > 0 {
		st.LastCommit, st.LastSite = s.Attempts[n-1].Commit, s.Attempts[n-1].Site
	}
	return st, nil
}

// SignalPromote asks the cluster's workflow for req, starting it if it is
// not running, as render-worker start and the hook do.
func (p *Poller) SignalPromote(ctx context.Context, req Request) error {
	if err := req.validate(); err != nil {
		return temporal.NewNonRetryableApplicationError(err.Error(), ErrFailed, nil)
	}
	return p.Client.SignalWithStart(ctx, req)
}

// workflowDescription is what LastRendered reads of a run.
type workflowDescription struct {
	RunID  string
	Status enums.WorkflowExecutionStatus
}

// sdkClient is temporalClient over the SDK's client.
type sdkClient struct{ c client.Client }

func (s sdkClient) DescribeWorkflowExecution(ctx context.Context, id, runID string) (*workflowDescription, error) {
	d, err := s.c.DescribeWorkflowExecution(ctx, id, runID)
	if err != nil {
		return nil, err
	}
	info := d.GetWorkflowExecutionInfo()
	return &workflowDescription{RunID: info.GetExecution().GetRunId(), Status: info.GetStatus()}, nil
}

// LastSummary is a closed run's summary: its result, or a failure's
// details, which carry it.
func (s sdkClient) LastSummary(ctx context.Context, id, runID string) (Summary, error) {
	var summary Summary
	err := s.c.GetWorkflow(ctx, id, runID).Get(ctx, &summary)
	if err == nil {
		return summary, nil
	}
	var app interface{ Details(...any) error }
	if errors.As(err, &app) {
		if derr := app.Details(&summary); derr == nil {
			return summary, nil
		}
	}
	return summary, err
}

func (s sdkClient) SignalWithStart(ctx context.Context, req Request) error {
	_, err := s.c.SignalWithStartWorkflow(ctx, WorkflowID(req.Cluster), SignalName, req, startOptions(req.Cluster), WorkflowName, req)
	return err
}

// scheduleOptions are a cluster's poll schedule: PollMain every interval,
// a poll skipped while the last one runs, and none caught up after the
// worker or the server was down.
func scheduleOptions(cluster string, every time.Duration) client.ScheduleOptions {
	return client.ScheduleOptions{
		ID:   ScheduleID(cluster),
		Spec: client.ScheduleSpec{Intervals: []client.ScheduleIntervalSpec{{Every: every}}},
		Action: &client.ScheduleWorkflowAction{
			ID:                       ScheduleID(cluster),
			Workflow:                 PollWorkflowName,
			Args:                     []any{Request{Cluster: cluster}},
			TaskQueue:                PromoteQueue,
			WorkflowExecutionTimeout: 4 * time.Minute,
		},
		Overlap:       enums.SCHEDULE_OVERLAP_POLICY_SKIP,
		CatchupWindow: time.Minute,
		Note:          "render-worker: poll main for " + cluster + " (docs/render-worker.md)",
	}
}

// ensureSchedules creates each cluster's poll schedule, or updates it to
// this worker's interval and action.
func ensureSchedules(ctx context.Context, c client.Client, clusters []string, every time.Duration, logger *slog.Logger) error {
	var errs []error
	for _, cluster := range clusters {
		opts := scheduleOptions(cluster, every)
		_, err := c.ScheduleClient().Create(ctx, opts)
		if err == nil {
			logger.Info("created the poll schedule", "schedule", opts.ID, "every", every)
			continue
		}
		if !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
			errs = append(errs, fmt.Errorf("creating schedule %s: %w", opts.ID, err))
			continue
		}
		h := c.ScheduleClient().GetHandle(ctx, opts.ID)
		err = h.Update(ctx, client.ScheduleUpdateOptions{
			DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
				s := in.Description.Schedule
				s.Spec = &opts.Spec
				s.Action = opts.Action
				if s.Policy == nil {
					s.Policy = &client.SchedulePolicies{}
				}
				s.Policy.Overlap = opts.Overlap
				s.Policy.CatchupWindow = opts.CatchupWindow
				return &client.ScheduleUpdate{Schedule: &s}, nil
			},
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("updating schedule %s: %w", opts.ID, err))
			continue
		}
		logger.Info("updated the poll schedule", "schedule", opts.ID, "every", every)
	}
	return errors.Join(errs...)
}
