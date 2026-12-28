package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// fakeRun answers git and promote from a script, and records every call.
type fakeRun struct {
	calls   []string
	env     [][]string // promote's environment, for each call
	main    string     // origin/main's first-parent line, newest first
	promote [][]byte   // promote's answers, in turn
	check   [][]byte   // promote check-source's answers, in turn
}

func (f *fakeRun) run(_ context.Context, dir string, env []string, stdin []byte, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch {
	case name == "git" && args[0] == "rev-list":
		return []byte(f.main), nil
	case name == "git":
		return nil, nil
	case args[0] == "check-source":
		out := f.check[0]
		f.check = f.check[1:]
		if !strings.Contains(string(out), `"passed": true`) {
			return out, errors.New("promote: exit status 1")
		}
		return out, nil
	case args[0] == "unchanged":
		out := f.promote[0]
		f.promote = f.promote[1:]
		return out, nil
	default: // promote
		f.env = append(f.env, env)
		out := f.promote[0]
		f.promote = f.promote[1:]
		var r PromoteResult
		_ = json.Unmarshal(out, &r)
		if !r.Promoted {
			return out, errors.New("promote: exit status 1")
		}
		return out, nil
	}
}

// fakeJobs answers a render Job with out or err, and records it.
type fakeJobs struct {
	ran []string
	out []byte
	err error
}

func (f *fakeJobs) render(_ context.Context, req Request, site string, beat func()) ([]byte, error) {
	run := req.Cluster + "@" + req.Commit
	if site != "" {
		run += "+" + site + "@" + req.Site
	}
	f.ran = append(f.ran, run)
	beat()
	return f.out, f.err
}

func newActivities(t *testing.T, f *fakeRun, j *fakeJobs) *Activities {
	dir := t.TempDir()
	for _, s := range []string{"marina-candidates-promote", "marina-trusted-promote"} {
		os.MkdirAll(filepath.Join(dir, "registry", s), 0o755)
		os.WriteFile(filepath.Join(dir, "registry", s, ".dockerconfigjson"), []byte("{}"), 0o600)
	}
	os.MkdirAll(filepath.Join(dir, "key"), 0o755)
	os.WriteFile(filepath.Join(dir, "key", "cosign.password"), []byte("pw\n"), 0o600)
	os.MkdirAll(filepath.Join(dir, "clone", ".git"), 0o755)
	return &Activities{Source: "https://example.invalid/distro", Clone: filepath.Join(dir, "clone"),
		Registry: filepath.Join(dir, "registry"), Registries: map[string]string{"marina": "quay.marina.example"},
		Key: filepath.Join(dir, "key"), PromoteBin: "promote", Run: f, Jobs: j}
}

func checked(passed bool, gates ...Gate) []byte {
	b, _ := json.MarshalIndent(map[string]any{"passed": passed, "gates": gates}, "", "  ")
	return b
}

// TestRenderChecksSourceFirst: a commit check-source refuses never gets a
// render Job, and the refusal names the gate, once main-head alone is
// retried.
func TestRenderChecksSourceFirst(t *testing.T) {
	f := &fakeRun{check: [][]byte{
		checked(false, Gate{Gate: "main-head", Detail: "stale"}, Gate{Gate: "signed-commit", Passed: true}, Gate{Gate: "on-main", Passed: true}),
		checked(false, Gate{Gate: "main-head", Passed: true}, Gate{Gate: "signed-commit", Passed: true}, Gate{Gate: "on-main", Detail: "not on its first-parent line"}),
	}}
	j := &fakeJobs{}
	a := newActivities(t, f, j)
	_, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA})
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrSourceRefused || !strings.Contains(app.Error(), "on-main") {
		t.Fatalf("got %v", err)
	}
	if len(j.ran) != 0 {
		t.Errorf("rendered %v", j.ran)
	}
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "promote check-source") {
			n++
			if !strings.Contains(c, "--revision "+commitA) || !strings.Contains(c, "--source https://example.invalid/distro") {
				t.Errorf("check-source %q", c)
			}
		}
	}
	if n != 2 {
		t.Errorf("check-source ran %d times, want 2", n)
	}
}

func TestRenderUnknownCluster(t *testing.T) {
	a := newActivities(t, &fakeRun{}, &fakeJobs{})
	_, err := a.Render(context.Background(), Request{Cluster: "shipyard", Commit: commitA})
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrUnknownCluster {
		t.Fatalf("got %v", err)
	}
}

func TestRenderStrict(t *testing.T) {
	good, _ := json.Marshal(candidate(commitA))
	ok := checked(true, Gate{Gate: "main-head", Passed: true})
	f := &fakeRun{check: [][]byte{ok, ok, ok}}
	j := &fakeJobs{out: good}
	a := newActivities(t, f, j)
	c, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA})
	if err != nil || c.Revision != commitA || strings.Join(j.ran, ",") != "marina@"+commitA {
		t.Fatalf("got %+v, %v, %v", c, err, j.ran)
	}
	// A field cmd/render has and the worker does not would be dropped on
	// the way to promote: refused.
	j.out = []byte(strings.Replace(string(good), `"cluster"`, `"extra":1,"cluster"`, 1))
	if _, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA}); err == nil {
		t.Fatal("unknown field accepted")
	}
	// A render of another commit is refused.
	j.out, _ = json.Marshal(candidate(commitB))
	if _, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA}); err == nil {
		t.Fatal("another commit's render accepted")
	}
}

func TestNewest(t *testing.T) {
	a := newActivities(t, &fakeRun{main: commitC + "\n" + commitB + "\n" + commitA + "\n"}, &fakeJobs{})
	for _, tc := range []struct {
		in   []string
		want string
	}{
		{[]string{commitA, commitC, commitB}, commitC},
		{[]string{commitB, commitA}, commitB},
		{[]string{commitB, strings.Repeat("d", 40)}, commitB},
		{[]string{strings.Repeat("d", 40), strings.Repeat("e", 40)}, strings.Repeat("e", 40)},
	} {
		got, err := a.Newest(context.Background(), tc.in)
		if err != nil || got != tc.want {
			t.Errorf("Newest(%v) = %s, %v; want %s", tc.in, got, err, tc.want)
		}
	}
}

func TestPromoteRefusalIsResult(t *testing.T) {
	refused := passed(candidate(commitA))
	refused.Promoted = false
	refused.Gates[3] = Gate{Gate: "on-main", Passed: false, Detail: "not on main"}
	out, _ := json.Marshal(refused)
	f := &fakeRun{promote: [][]byte{out}}
	a := newActivities(t, f, &fakeJobs{})
	r, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA), Invocation: "promote-marina/run"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(r.Failed(), ",") != "on-main" {
		t.Errorf("failed %v", r.Failed())
	}
}

func TestPromoteMainMoved(t *testing.T) {
	moved := passed(candidate(commitA))
	moved.Promoted = false
	moved.Gates[0] = Gate{Gate: "main-head", Passed: false, Detail: "stale"}
	m, _ := json.Marshal(moved)
	ok, _ := json.Marshal(passed(candidate(commitA)))
	f := &fakeRun{promote: [][]byte{m, ok}}
	a := newActivities(t, f, &fakeJobs{})
	r, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA), Invocation: "x"})
	if err != nil || !r.Promoted {
		t.Fatalf("got %+v, %v", r, err)
	}
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, "promote ") {
			n++
			if !strings.Contains(c, "--invocation x") || !strings.Contains(c, "--main origin/main") ||
				!strings.Contains(c, "--source https://example.invalid/distro") || !strings.Contains(c, "--registry quay.marina.example") {
				t.Errorf("promote %q", c)
			}
		}
	}
	if n != 2 {
		t.Errorf("promote ran %d times, want 2", n)
	}
}

func TestPromoteNoResultIsError(t *testing.T) {
	f := &fakeRun{promote: [][]byte{[]byte("not json")}}
	a := newActivities(t, f, &fakeJobs{})
	if _, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA)}); err == nil {
		t.Fatal("no error")
	}
}

// TestPromoteCopyFailed: promote exits 1 after every gate passed, in the
// copy: an error the activity's retries run again, with promote's last
// line.
func TestPromoteCopyFailed(t *testing.T) {
	r := passed(candidate(commitA))
	r.Promoted = false
	out, _ := json.Marshal(r)
	f := &fakeRun{promote: [][]byte{out}}
	a := newActivities(t, f, &fakeJobs{})
	_, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA)})
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrCopyFailed || app.NonRetryable() {
		t.Fatalf("got %v", err)
	}
}

// TestPromoteGitHubToken: promote gets the token the file holds at each
// promotion, and none, with no failure, where there is none.
func TestPromoteGitHubToken(t *testing.T) {
	ok, _ := json.Marshal(passed(candidate(commitA)))
	file := filepath.Join(t.TempDir(), "token")
	for _, tc := range []struct {
		name, file string
		write      func()
		want       string
	}{
		{"not configured", "", func() {}, ""},
		{"no file", file, func() {}, ""},
		{"a token", file, func() { os.WriteFile(file, []byte("one\n"), 0o600) }, "GH_TOKEN=one"},
		{"a refreshed token", file, func() { os.WriteFile(file, []byte("two"), 0o600) }, "GH_TOKEN=two"},
		{"an empty file", file, func() { os.WriteFile(file, []byte("\n"), 0o600) }, ""},
	} {
		tc.write()
		f := &fakeRun{promote: [][]byte{ok}}
		a := newActivities(t, f, &fakeJobs{})
		a.GitHubToken = tc.file
		if r, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA)}); err != nil || !r.Promoted {
			t.Fatalf("%s: got %+v, %v", tc.name, r, err)
		}
		got := ""
		for _, e := range f.env[0] {
			if strings.HasPrefix(e, "GH_TOKEN") {
				got = e
			}
		}
		if got != tc.want {
			t.Errorf("%s: promote got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestPromoteRateLimited: a refusal GitHub's rate limit alone caused is an
// error whose next attempt waits for the reset; with another gate failed, it
// is a refusal.
func TestPromoteRateLimited(t *testing.T) {
	r := passed(candidate(commitA))
	r.Promoted = false
	until := time.Now().Add(20 * time.Minute)
	r.RetryAt = &until
	for i := range r.Gates {
		if r.Gates[i].Gate == "pins" {
			r.Gates[i] = Gate{Gate: "pins", Detail: "rate limit"}
		}
	}
	if got := strings.Join(r.Failed(), ","); got != "pins" {
		t.Fatalf("the fixture fails %q, want pins", got)
	}
	out, _ := json.Marshal(r)
	a := newActivities(t, &fakeRun{promote: [][]byte{out}}, &fakeJobs{})
	_, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA)})
	var app *temporal.ApplicationError
	if !errors.As(err, &app) || app.Type() != ErrRateLimited || app.NonRetryable() {
		t.Fatalf("got %v", err)
	}
	if d := app.NextRetryDelay(); d < 20*time.Minute || d > 21*time.Minute {
		t.Errorf("the next attempt is in %v", d)
	}

	r.Gates[0] = Gate{Gate: "on-main", Detail: "not on main"}
	out, _ = json.Marshal(r)
	a = newActivities(t, &fakeRun{promote: [][]byte{out}}, &fakeJobs{})
	if res, err := a.Promote(context.Background(), PromoteRequest{Candidate: candidate(commitA)}); err != nil || len(res.Failed()) != 2 {
		t.Errorf("with another gate failed: got %+v, %v", res, err)
	}
}

func TestLimitWait(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for _, tc := range []struct{ in, want time.Duration }{
		{-time.Minute, minLimitWait},
		{10 * time.Minute, 10*time.Minute + limitSlack},
		{24 * time.Hour, maxLimitWait},
	} {
		if got := limitWait(now.Add(tc.in), now); got != tc.want {
			t.Errorf("limitWait(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

func TestSummarize(t *testing.T) {
	long := strings.Repeat("x", 2000)
	got := summarize("apiVersion: v1\nkind: Secret\ndata: c2VjcmV0\n\nrender: " + long + "\n")
	if strings.Contains(got, "Secret") || !strings.HasPrefix(got, "render: ") || len(got) > maxSummary+3 {
		t.Errorf("summarize: %q", got)
	}
}

// TestPromoteOutwaitsHeartbeatTimeout: a promote that waits for its turn
// longer than the heartbeat timeout, which the SDK's test environment enforces
// in real time, is not timed out, and promotes in its one attempt.
func TestPromoteOutwaitsHeartbeatTimeout(t *testing.T) {
	const timeout = 2 * time.Second
	ok, _ := json.Marshal(passed(candidate(commitA)))
	f := &fakeRun{promote: [][]byte{ok}}
	a := newActivities(t, f, &fakeJobs{})
	a.Heartbeat = timeout / 40
	done, err := a.turn.take(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetTestTimeout(time.Minute)
	env.RegisterActivityWithOptions(a.Promote, activity.RegisterOptions{Name: PromoteActivity})
	time.AfterFunc(2*timeout+timeout/2, done)
	env.ExecuteWorkflow(func(ctx workflow.Context) (PromoteResult, error) {
		o := promoteOptions
		o.HeartbeatTimeout = timeout
		o.RetryPolicy = &temporal.RetryPolicy{MaximumAttempts: 1}
		var r PromoteResult
		err := workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, o), PromoteActivity,
			PromoteRequest{Candidate: candidate(commitA), Invocation: "x"}).Get(ctx, &r)
		return r, err
	})
	var r PromoteResult
	if err := env.GetWorkflowResult(&r); err != nil || !r.Promoted {
		t.Fatalf("got %+v, %v", r, err)
	}
}

// TestPromoteCancelledLeavesQueue: a promote cancelled while it waits for its
// turn ends without running anything, and the turn goes to the next.
func TestPromoteCancelledLeavesQueue(t *testing.T) {
	ok, _ := json.Marshal(passed(candidate(commitA)))
	f := &fakeRun{promote: [][]byte{ok}}
	a := newActivities(t, f, &fakeJobs{})
	done, err := a.turn.take(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	req := PromoteRequest{Candidate: candidate(commitA), Invocation: "x"}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := a.Promote(ctx, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want the context's error", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("the cancelled promote ran %v", f.calls)
	}
	done()
	if r, err := a.Promote(context.Background(), req); err != nil || !r.Promoted {
		t.Fatalf("the next promote got %+v, %v", r, err)
	}
}

func TestSummarizeGoRun(t *testing.T) {
	for _, tc := range []struct{ out, want string }{
		{"render: vetting\nrender: no signature\nexit status 1\n", "render: no signature"},
		{"exit status 1\n", "exit status 1"},
		{"", ""},
	} {
		if got := summarize(tc.out); got != tc.want {
			t.Errorf("summarize(%q) = %q, want %q", tc.out, got, tc.want)
		}
	}
}
