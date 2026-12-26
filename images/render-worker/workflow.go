package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// The names the workflow, its signal and its activities are registered
// under, and its one task queue. The promote worker runs the workflow and
// every activity from its own image, and holds the Temporal token, the
// cosign key and the trusted push tokens. The code of a commit runs only in
// a render Job (job.go), which holds no Temporal token, so it can neither
// poll this queue nor touch a cluster's workflow.
const (
	WorkflowName = "PromoteCluster"
	SignalName   = "promote"

	PromoteQueue = "promote"

	ResolveMainActivity  = "ResolveMain"
	ResolveHeadsActivity = "ResolveHeads"
	NewestActivity       = "Newest"
	NewestHeadsActivity  = "NewestHeads"
	UnchangedActivity    = "Unchanged"
	RenderActivity       = "Render"
	PromoteActivity      = "Promote"

	// maxRuns is how many commits one run of the workflow renders before
	// it continues as new, which bounds its history.
	maxRuns = 20

	// settleWait is how long a request for the heads waits before the
	// workflow reads them, so that two pushes a few seconds apart make one
	// render. Every promotion pays it, so it stays well under a minute.
	settleWait = 20 * time.Second
)

// Error types an activity fails with. Each but ErrCopyFailed and
// ErrRateLimited is one no retry can change.
const (
	ErrSourceRefused  = "SourceRefused"
	ErrCopyFailed     = "CopyFailed"
	ErrRateLimited    = "RateLimited"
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
// For a target that renders with a site directory (RenderWorker.sites), the
// render is of a pair, a site commit and the distro commit it pins: with no
// site commit, the site's main's head when the workflow gets to it. A distro
// commit named for such a target must be the one pinned.
type Request struct {
	Cluster string `json:"cluster"`
	Commit  string `json:"commit,omitempty"`
	Site    string `json:"site,omitempty"`
}

// Heads is what a request resolves to: the distro commit to render and, for
// a target with a site, the site commit.
type Heads struct {
	Commit string `json:"commit"`
	Site   string `json:"site,omitempty"`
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
	if r.Site != "" && !commitRE.MatchString(r.Site) {
		return fmt.Errorf("site commit %q is not a full commit hash", r.Site)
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
	Cluster         string `json:"cluster"`
	Revision        string `json:"revision"`
	Tag             string `json:"tag"`
	Main            string `json:"main"`
	Builder         string `json:"builder,omitempty"`
	Promoted        bool   `json:"promoted"`
	AlreadyPromoted bool   `json:"alreadyPromoted,omitempty"`
	Last            *Last  `json:"last"`
	Gates           []Gate `json:"gates"`
	// RetryAt is when the same promotion may pass, where GitHub's rate limit
	// is all that refused it.
	RetryAt    *time.Time `json:"retryAt,omitempty"`
	Components *Promoted  `json:"components,omitempty"`
	Apps       *Promoted  `json:"apps,omitempty"`
}

type Last struct {
	Tag          string `json:"tag"`
	Revision     string `json:"revision"`
	SiteRevision string `json:"siteRevision,omitempty"`
	Digest       string `json:"digest"`
	Builder      string `json:"builder"`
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
	Commit          string `json:"commit"`
	Site            string `json:"site,omitempty"`
	Tag             string `json:"tag,omitempty"`
	Components      string `json:"components,omitempty"`
	Apps            string `json:"apps,omitempty"`
	Promoted        bool   `json:"promoted"`
	AlreadyPromoted bool   `json:"alreadyPromoted,omitempty"`
	// Unchanged says that the site commit changes nothing the cluster runs,
	// so nothing was rendered.
	Unchanged   bool     `json:"unchanged,omitempty"`
	FailedGates []string `json:"failedGates,omitempty"`
	Error       string   `json:"error,omitempty"`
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
// gates, and is not retried, but for one that GitHub's rate limit alone
// caused: that is an error, whose next attempt waits for the limit to reset.
var (
	nonRetryable = []string{ErrSourceRefused, ErrUnknownCluster, ErrBadCandidate}

	resolveOptions = workflow.ActivityOptions{
		TaskQueue:           PromoteQueue,
		StartToCloseTimeout: time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 10 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 5,
		},
	}
	// Newest waits for its turn at the clone, behind the gates of other
	// clusters, so it gets the time promote gets.
	newestOptions = workflow.ActivityOptions{
		TaskQueue:           PromoteQueue,
		StartToCloseTimeout: 20 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy:         resolveOptions.RetryPolicy,
	}
	// Unchanged waits for its turn too. It saves a render, so a failure is
	// tried once more and then the cluster is rendered.
	unchangedOptions = workflow.ActivityOptions{
		TaskQueue:           PromoteQueue,
		StartToCloseTimeout: 20 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 2,
			NonRetryableErrorTypes: nonRetryable,
		},
	}
	renderOptions = workflow.ActivityOptions{
		TaskQueue:           PromoteQueue,
		StartToCloseTimeout: 45 * time.Minute,
		HeartbeatTimeout:    2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 30 * time.Second, BackoffCoefficient: 2, MaximumAttempts: 3,
			NonRetryableErrorTypes: nonRetryable,
		},
	}
	// The 20 minutes cover the wait for the turn and the gates: each
	// cluster's gates take about a minute, and four run in turn.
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

// siteVersion marks the workflow's code that resolves a site commit beside
// the distro's (the ResolveHeads activity), so a run that started before it
// replays on the code it ran.
const siteVersion = "site-heads"

// settleVersion marks the workflow's code that waits settleWait before it
// reads the heads, so a run that started before it replays without the wait.
const settleVersion = "settle-heads"

// pinVersion marks the workflow's code that orders the requests of a target
// with a site by their site commits, which pin their distro commits
// (NewestHeads), so a run that started before it replays with Newest.
const pinVersion = "site-pins-commit"

// unchangedVersion marks the workflow's code that asks whether the site's head
// changes the cluster before it renders (the Unchanged activity), so a run that
// started before it replays without.
const unchangedVersion = "skip-unchanged"

// PromoteCluster renders a cluster at a commit on main and promotes it, then
// does the same for the newest commit requested while it ran, until no
// request is left. A burst of requests coalesces to one: a request for
// main's head wins over any commit, and among commits the newest on main's
// first-parent line (the Newest activity), so an older commit requested
// later never replaces a newer one; a request for the commit just rendered
// is dropped. For a target with a site, each is a pair of a site commit and
// the distro commit it pins, ordered by the site commits, and the heads are
// the site's main's head and its pin: the ResolveHeads activity reads them
// when the workflow gets to it, and a pair that is the one just rendered is
// dropped. So a push to the distro alone renders nothing for it. A request for the heads waits settleWait
// before they are read, and takes in what is requested meanwhile, so two
// pushes close together are one render; a request that names a commit does
// not wait. Where the site's head changes nothing the cluster runs since its
// last promotion, a request for the heads renders nothing; a request that
// names a commit always renders. It fails, after the last commit, if that
// commit was refused or failed, naming the gates or the error.
func PromoteCluster(ctx workflow.Context, req Request) (Summary, error) {
	summary := Summary{Cluster: req.Cluster}
	if err := req.validate(); err != nil {
		return summary, temporal.NewNonRetryableApplicationError(err.Error(), ErrFailed, nil)
	}
	logger := workflow.GetLogger(ctx)
	signals := workflow.GetSignalChannel(ctx, SignalName)
	withSite := workflow.GetVersion(ctx, siteVersion, workflow.DefaultVersion, 1) == 1
	settles := workflow.GetVersion(ctx, settleVersion, workflow.DefaultVersion, 1) == 1
	pins := workflow.GetVersion(ctx, pinVersion, workflow.DefaultVersion, 1) == 1
	skips := workflow.GetVersion(ctx, unchangedVersion, workflow.DefaultVersion, 1) == 1

	wanted, pending := Heads{Commit: req.Commit, Site: req.Site}, true
	var done Heads // the pair the last attempt rendered
	drain := func() {
		head := pending && wanted == (Heads{})
		var asked []Heads
		if pending && !head {
			asked = append(asked, wanted)
		}
		for {
			var r Request
			if !signals.ReceiveAsync(&r) {
				break
			}
			if r.Cluster != req.Cluster || r.validate() != nil {
				logger.Warn("ignoring a request for another cluster or a bad commit", "cluster", r.Cluster, "commit", r.Commit, "site", r.Site)
				continue
			}
			h := Heads{Commit: r.Commit, Site: r.Site}
			switch {
			case h == (Heads{}):
				head = true
			case h != done && !slices.Contains(asked, h):
				asked = append(asked, h)
			}
		}
		switch {
		case head:
			wanted, pending = Heads{}, true
		case len(asked) == 1:
			wanted, pending = asked[0], true
		case len(asked) > 1 && pins:
			wanted, pending = asked[len(asked)-1], true
			var newest Heads
			if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, newestOptions), NewestHeadsActivity, req.Cluster, asked).Get(ctx, &newest); err != nil {
				logger.Warn("ordering the requested commits failed; taking the last", "error", err)
			} else {
				wanted = newest
			}
		case len(asked) > 1:
			var commits []string
			for _, h := range asked {
				if !slices.Contains(commits, h.Commit) {
					commits = append(commits, h.Commit)
				}
			}
			newest := asked[len(asked)-1].Commit
			if len(commits) > 1 {
				if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, newestOptions), NewestActivity, commits).Get(ctx, &newest); err != nil {
					logger.Warn("ordering the requested commits failed; taking the last", "error", err)
					newest = asked[len(asked)-1].Commit
				}
			}
			// The last request of the newest commit: a later request for
			// a site commit replaces an earlier one.
			for _, h := range asked {
				if h.Commit == newest {
					wanted = h
				}
			}
			pending = true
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
			return summary, workflow.NewContinueAsNewError(ctx, WorkflowName, Request{Cluster: req.Cluster, Commit: wanted.Commit, Site: wanted.Site})
		}
		if settles && wanted == (Heads{}) {
			if err := workflow.Sleep(ctx, settleWait); err != nil {
				return summary, err
			}
			drain()
		}
		pending = false

		heads := wanted
		switch {
		case withSite && (heads.Commit == "" || heads.Site == ""):
			// The site's head, or the site commit asked for, and the distro
			// commit it pins; for a target with no site, main's head or the
			// commit asked for, and the site stays empty.
			r := Request{Cluster: req.Cluster, Commit: heads.Commit, Site: heads.Site}
			if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, resolveOptions), ResolveHeadsActivity, r).Get(ctx, &heads); err != nil {
				summary.Attempts = append(summary.Attempts, Attempt{Commit: wanted.Commit, Site: wanted.Site, Error: "resolving the heads: " + err.Error()})
				continue
			}
			if heads == done {
				continue
			}
		case heads.Commit == "":
			if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, resolveOptions), ResolveMainActivity).Get(ctx, &heads.Commit); err != nil {
				summary.Attempts = append(summary.Attempts, Attempt{Error: "resolving main: " + err.Error()})
				continue
			}
			if heads == done {
				continue
			}
		}
		if skips && wanted == (Heads{}) && heads.Site != "" {
			var same bool
			r := Request{Cluster: req.Cluster, Commit: heads.Commit, Site: heads.Site}
			if err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, unchangedOptions), UnchangedActivity, r).Get(ctx, &same); err != nil {
				logger.Warn("whether the site's head changes the cluster is not known; rendering", "error", err)
			}
			if same {
				done = heads
				summary.Attempts = append(summary.Attempts, Attempt{Commit: heads.Commit, Site: heads.Site, Unchanged: true})
				logger.Info("unchanged since the last promotion; not rendered", "commit", heads.Commit, "site", heads.Site)
				continue
			}
		}
		a := attempt(ctx, req.Cluster, heads, invocation)
		done = heads
		summary.Attempts = append(summary.Attempts, a)
		logger.Info("attempt", "commit", a.Commit, "site", a.Site, "promoted", a.Promoted, "alreadyPromoted", a.AlreadyPromoted,
			"failedGates", a.FailedGates, "error", a.Error)
	}

	if n := len(summary.Attempts); n > 0 && !summary.Attempts[n-1].ok() {
		last := summary.Attempts[n-1]
		what := last.Commit
		if last.Site != "" {
			what += " with site " + last.Site
		}
		if len(last.FailedGates) > 0 {
			return summary, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("promotion of %s to %s refused by gates: %s", what, req.Cluster, strings.Join(last.FailedGates, ", ")),
				ErrRefused, nil, summary)
		}
		return summary, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("render and promotion of %s to %s failed: %s", what, req.Cluster, last.Error),
			ErrFailed, nil, summary)
	}
	return summary, nil
}

// attempt renders one commit, or one pair, and promotes it.
func attempt(ctx workflow.Context, cluster string, heads Heads, invocation string) Attempt {
	a := Attempt{Commit: heads.Commit, Site: heads.Site}
	var cand Candidate
	err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, renderOptions), RenderActivity,
		Request{Cluster: cluster, Commit: heads.Commit, Site: heads.Site}).Get(ctx, &cand)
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
