package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// The names the workflow, its signal and its activities are registered
// under, and the two task queues. The render queue's worker runs code from
// the commit it renders, cmd/render, and holds only the candidates push
// tokens; the promote queue's worker runs the workflow and the promote step
// from its own image, and holds the cosign key and the trusted push tokens.
// So no code of a commit runs where the key is.
const (
	WorkflowName = "PromoteCluster"
	SignalName   = "promote"

	RenderQueue  = "render"
	PromoteQueue = "promote"

	ResolveMainActivity = "ResolveMain"
	RenderActivity      = "Render"
	PromoteActivity     = "Promote"

	// maxRuns is how many commits one run of the workflow renders before
	// it continues as new, which bounds its history.
	maxRuns = 20
)

// Error types an activity fails with that no retry can change.
const (
	ErrNotOnMain      = "NotOnMain"
	ErrUnknownCluster = "UnknownCluster"
	ErrBadCandidate   = "BadCandidate"
	ErrRefused        = "Refused"
	ErrFailed         = "Failed"
)

// WorkflowID is the one workflow of a cluster: one render and promotion of
// a cluster runs at a time, and a request for a cluster whose workflow runs
// joins it as a signal.
func WorkflowID(cluster string) string { return "promote-" + cluster }

// Request asks for a cluster to be rendered and promoted at a commit on
// main, or, with no commit, at main's head when the workflow gets to it.
type Request struct {
	Cluster string `json:"cluster"`
	Commit  string `json:"commit,omitempty"`
}

var (
	clusterRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	commitRE  = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func (r Request) validate() error {
	if !clusterRE.MatchString(r.Cluster) {
		return fmt.Errorf("cluster %q is not a cluster name", r.Cluster)
	}
	if r.Commit != "" && !commitRE.MatchString(r.Commit) {
		return fmt.Errorf("commit %q is not a full commit hash", r.Commit)
	}
	return nil
}

// Candidate is cmd/render --cluster's output: commits, digests and tags,
// never a rendered file, so it may go into the workflow's history. Its
// fields are exactly cmd/render's: the activity refuses output with any
// other, so nothing render adds later is dropped on the way to promote.
type Candidate struct {
	Cluster    string   `json:"cluster"`
	Revision   string   `json:"revision"`
	Source     string   `json:"source"`
	Site       *Site    `json:"site,omitempty"`
	Tag        string   `json:"tag"`
	Manifest   Manifest `json:"manifest"`
	Components Artifact `json:"components"`
	Apps       Artifact `json:"apps"`
}

type Site struct {
	Revision string `json:"revision"`
}

type Manifest struct {
	SHA256 string `json:"sha256"`
	Tree   string `json:"tree"`
}

type Artifact struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
	Size       int64  `json:"size"`
	Reference  string `json:"reference"`
}

// PromoteRequest is the promote activity's input: the candidate, from the
// render activity of the same workflow, and the id the attestation records.
type PromoteRequest struct {
	Candidate  Candidate `json:"candidate"`
	Invocation string    `json:"invocation"`
}

// PromoteResult is cmd/promote's output, whether it promoted or refused.
type PromoteResult struct {
	Cluster         string    `json:"cluster"`
	Revision        string    `json:"revision"`
	Tag             string    `json:"tag"`
	Main            string    `json:"main"`
	Builder         string    `json:"builder,omitempty"`
	Promoted        bool      `json:"promoted"`
	AlreadyPromoted bool      `json:"alreadyPromoted,omitempty"`
	Last            *Last     `json:"last"`
	Gates           []Gate    `json:"gates"`
	Components      *Promoted `json:"components,omitempty"`
	Apps            *Promoted `json:"apps,omitempty"`
}

type Last struct {
	Tag      string `json:"tag"`
	Revision string `json:"revision"`
	Digest   string `json:"digest"`
	Builder  string `json:"builder"`
}

type Gate struct {
	Gate   string `json:"gate"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type Promoted struct {
	Repository  string `json:"repository"`
	Digest      string `json:"digest"`
	Reference   string `json:"reference"`
	Attestation string `json:"attestation"`
}

// Failed is the gates that failed, by name.
func (r PromoteResult) Failed() []string {
	var failed []string
	for _, g := range r.Gates {
		if !g.Passed {
			failed = append(failed, g.Gate)
		}
	}
	return failed
}

// Attempt is one commit the workflow rendered and tried to promote, and how
// it ended: promoted, already promoted, refused by the gates it names, or
// failed with an error before promote decided.
type Attempt struct {
	Commit          string   `json:"commit"`
	Tag             string   `json:"tag,omitempty"`
	Components      string   `json:"components,omitempty"`
	Apps            string   `json:"apps,omitempty"`
	Promoted        bool     `json:"promoted"`
	AlreadyPromoted bool     `json:"alreadyPromoted,omitempty"`
	FailedGates     []string `json:"failedGates,omitempty"`
	Error           string   `json:"error,omitempty"`
}

func (a Attempt) ok() bool { return a.Error == "" && len(a.FailedGates) == 0 }

// Summary is the workflow's result: each commit it tried, in order.
type Summary struct {
	Cluster  string    `json:"cluster"`
	Attempts []Attempt `json:"attempts"`
}

// Activity options: each step retries what may be transient a few times,
// and an error type no retry changes not at all. A refusal is not an
// error: promote returns it as a result, recorded in the history with its
// gates, and is not retried.
var (
	nonRetryable = []string{ErrNotOnMain, ErrUnknownCluster, ErrBadCandidate}

	resolveOptions = workflow.ActivityOptions{
		TaskQueue:           PromoteQueue,
		StartToCloseTimeout: time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 10 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 5,
		},
	}
	renderOptions = workflow.ActivityOptions{
		TaskQueue:           RenderQueue,
		StartToCloseTimeout: 45 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 30 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 3,
			NonRetryableErrorTypes: nonRetryable,
		},
	}
	promoteOptions = workflow.ActivityOptions{
		TaskQueue:           PromoteQueue,
		StartToCloseTimeout: 20 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 30 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 3,
			NonRetryableErrorTypes: nonRetryable,
		},
	}
)

// PromoteCluster renders a cluster at a commit on main and promotes it, then
// does the same for the newest commit requested while it ran, until no
// request is left. A burst of requests coalesces: only the last one that
// arrived during a render is rendered next, and a request for the commit
// just rendered is dropped. It fails, after the last commit, if that
// commit was refused or failed, naming the gates or the error.
func PromoteCluster(ctx workflow.Context, req Request) (Summary, error) {
	summary := Summary{Cluster: req.Cluster}
	if err := req.validate(); err != nil {
		return summary, temporal.NewNonRetryableApplicationError(err.Error(), ErrFailed, nil)
	}
	logger := workflow.GetLogger(ctx)
	signals := workflow.GetSignalChannel(ctx, SignalName)

	wanted, pending := req.Commit, true
	done := "" // the commit the last attempt rendered
	drain := func() {
		for {
			var r Request
			if !signals.ReceiveAsync(&r) {
				return
			}
			if r.Cluster != req.Cluster || r.validate() != nil {
				logger.Warn("ignoring a request for another cluster or a bad commit", "cluster", r.Cluster, "commit", r.Commit)
				continue
			}
			if r.Commit != "" && r.Commit == done {
				continue
			}
			wanted, pending = r.Commit, true
		}
	}

	info := workflow.GetInfo(ctx)
	invocation := info.WorkflowExecution.ID + "/" + info.WorkflowExecution.RunID
	for runs := 0; ; runs++ {
		drain()
		if !pending {
			break
		}
		if runs == maxRuns {
			return summary, workflow.NewContinueAsNewError(ctx, WorkflowName, Request{Cluster: req.Cluster, Commit: wanted})
		}
		pending = false

		commit := wanted
		if commit == "" {
			if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, resolveOptions), ResolveMainActivity).Get(ctx, &commit); err != nil {
				summary.Attempts = append(summary.Attempts, Attempt{Error: "resolving main: " + err.Error()})
				continue
			}
			if commit == done {
				continue
			}
		}
		a := attempt(ctx, req.Cluster, commit, invocation)
		done = commit
		summary.Attempts = append(summary.Attempts, a)
		logger.Info("attempt", "commit", a.Commit, "promoted", a.Promoted, "alreadyPromoted", a.AlreadyPromoted,
			"failedGates", a.FailedGates, "error", a.Error)
	}

	if n := len(summary.Attempts); n > 0 && !summary.Attempts[n-1].ok() {
		last := summary.Attempts[n-1]
		if len(last.FailedGates) > 0 {
			return summary, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("promotion of %s to %s refused by gates: %s", last.Commit, req.Cluster, strings.Join(last.FailedGates, ", ")),
				ErrRefused, nil, summary)
		}
		return summary, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("render and promotion of %s to %s failed: %s", last.Commit, req.Cluster, last.Error),
			ErrFailed, nil, summary)
	}
	return summary, nil
}

// attempt renders one commit and promotes it.
func attempt(ctx workflow.Context, cluster, commit, invocation string) Attempt {
	a := Attempt{Commit: commit}
	var cand Candidate
	err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, renderOptions), RenderActivity,
		Request{Cluster: cluster, Commit: commit}).Get(ctx, &cand)
	if err != nil {
		a.Error = "render: " + err.Error()
		return a
	}
	a.Tag, a.Components, a.Apps = cand.Tag, cand.Components.Digest, cand.Apps.Digest

	var res PromoteResult
	err = workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, promoteOptions), PromoteActivity,
		PromoteRequest{Candidate: cand, Invocation: invocation}).Get(ctx, &res)
	if err != nil {
		a.Error = "promote: " + err.Error()
		return a
	}
	a.Promoted, a.AlreadyPromoted = res.Promoted, res.AlreadyPromoted
	if !res.Promoted {
		a.FailedGates = res.Failed()
		if len(a.FailedGates) == 0 {
			a.Error = "promote: neither promoted nor refused by a gate"
		}
	}
	return a
}

// workflowOptions registers the workflow under its name.
func workflowOptions() workflow.RegisterOptions {
	return workflow.RegisterOptions{Name: WorkflowName}
}
