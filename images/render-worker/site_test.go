package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/temporal"
)

// The tests of a target that renders with a site directory. The site's
// repository is an example name; the real one is in RenderWorker.sites.
const (
	siteURL = "ssh://git@github.invalid/example/site.git"
	siteS1  = "1111111111111111111111111111111111111111"
	siteS2  = "2222222222222222222222222222222222222222"
)

func sitePush(after string) string {
	return `{"ref":"refs/heads/main","before":"` + commitA + `","after":"` + after +
		`","deleted":false,"repository":{"full_name":"holos-run/garage-site"},"head_commit":{"message":"not read"}}`
}

func (e *hookEnv) sendSigned(secret []byte, event, delivery, body string) int {
	sig := sign(secret, []byte(body))
	return e.send(event, delivery, body, &sig).Code
}

// TestHookSite: a push to the site's main, signed with the site's secret,
// asks the site's clusters for the heads; the secret that signed a body
// names the repository it is for, and a body that names another is
// ignored.
func TestHookSite(t *testing.T) {
	e := newHookEnv()
	if code := e.sendSigned(siteSecret, "push", "s1", sitePush(commitB)); code != http.StatusAccepted {
		t.Fatalf("a site push: %d", code)
	}
	if len(e.signals) != 1 || e.signals[0] != (Request{Cluster: "marina"}) {
		t.Fatalf("signals %+v, want one for marina's heads", e.signals)
	}
	// The site's secret signing a push that names the distro, and the
	// distro's signing one that names the site: neither starts anything.
	if code := e.sendSigned(siteSecret, "push", "s2", pushOf(mainRef, commitC)); code != http.StatusOK {
		t.Errorf("the distro's push under the site's secret: %d", code)
	}
	if code := e.sendSigned(hookSecret, "push", "s3", sitePush(commitC)); code != http.StatusOK {
		t.Errorf("the site's push under the distro's secret: %d", code)
	}
	if code := e.sendSigned([]byte("another"), "push", "s4", sitePush(commitC)); code != http.StatusUnauthorized {
		t.Errorf("a push under no secret: %d", code)
	}
	if len(e.signals) != 1 {
		t.Fatalf("signals %+v after pushes that do not count", e.signals)
	}
	// The same after in the distro is the distro's own head: each
	// repository's last head is its own.
	if code := e.sendSigned(hookSecret, "push", "d1", pushOf(mainRef, commitB)); code != http.StatusAccepted {
		t.Errorf("the distro's push of the same after: %d", code)
	}
	if code := e.sendSigned(siteSecret, "push", "s5", sitePush(commitB)); code != http.StatusOK {
		t.Errorf("the site's head again: %d", code)
	}
	if code := e.sendSigned(siteSecret, "push", "s1", sitePush(commitC)); code != http.StatusConflict {
		t.Errorf("a delivery again: %d", code)
	}
	if len(e.signals) != 2 {
		t.Errorf("%d signals, want 2", len(e.signals))
	}
}

// TestHookSiteSecretUnreadable: a site's secret that cannot be read does
// not stop the distro's pushes.
func TestHookSiteSecretUnreadable(t *testing.T) {
	e := newHookEnv()
	e.h.Repos[1].Secret = func() ([]byte, error) { return nil, errors.New("gone") }
	if code := e.sendSigned(hookSecret, "push", "d1", pushOf(mainRef, commitB)); code != http.StatusAccepted {
		t.Errorf("the distro's push: %d", code)
	}
	if code := e.sendSigned(siteSecret, "push", "s1", sitePush(commitB)); code != http.StatusInternalServerError {
		t.Errorf("the site's push with its secret gone: %d", code)
	}
}

func TestHookRepos(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"distro", "site"} {
		os.WriteFile(filepath.Join(dir, f), []byte(f+"-secret\n"), 0o600)
	}
	env := func(sites string) func(string) string {
		return func(k string) string {
			return map[string]string{
				"RENDER_HOOK_SECRET_FILE": filepath.Join(dir, "distro"),
				"RENDER_HOOK_REPOSITORY":  "holos-run/distro",
				"RENDER_HOOK_CLUSTERS":    "marina,shipyard",
				"RENDER_HOOK_SITES":       sites,
			}[k]
		}
	}
	site := func(repo, file, clusters string) string {
		return `[{"repository":"` + repo + `","secretFile":"` + filepath.Join(dir, file) + `","clusters":[` + clusters + `]}]`
	}
	repos, err := hookRepos(env(site("holos-run/garage-site", "site", `"marina"`)))
	if err != nil || len(repos) != 2 || repos[1].Repository != "holos-run/garage-site" || strings.Join(repos[1].Clusters, ",") != "marina" || strings.Join(repos[0].Clusters, ",") != "marina,shipyard" {
		t.Fatalf("%v %+v", err, repos)
	}
	if s, _ := repos[1].Secret(); string(s) != "site-secret" {
		t.Errorf("the site's secret: %q", s)
	}
	if repos, err := hookRepos(env("")); err != nil || len(repos) != 1 {
		t.Errorf("no sites: %v %+v", err, repos)
	}
	// A site's secret may come later; the distro's may not.
	if repos, err := hookRepos(env(site("holos-run/garage-site", "missing", `"marina"`))); err != nil || len(repos) != 2 {
		t.Errorf("a site's secret not made yet: %v", err)
	}
	defer func() {
		os.Remove(filepath.Join(dir, "distro"))
		if _, err := hookRepos(env("")); err == nil {
			t.Error("no distro secret accepted")
		}
	}()
	for name, sites := range map[string]string{
		"the distro's secret":    site("holos-run/garage-site", "distro", `"marina"`),
		"the distro again":       site("holos-run/distro", "site", `"marina"`),
		"a cluster not a target": site("holos-run/garage-site", "site", `"elsewhere"`),
		"no clusters":            site("holos-run/garage-site", "site", ``),
		"another field":          `[{"repository":"holos-run/garage-site","secretFile":"x","clusters":["marina"],"commit":"x"}]`,
	} {
		if _, err := hookRepos(env(sites)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestSiteHeads: for a target with a site, a request for the heads renders
// the pair, a request for the heads that resolves to the pair just
// rendered renders nothing, and a new site head renders the same distro
// commit with it.
func TestSiteHeads(t *testing.T) {
	run := func(moveSite bool) (string, Summary) {
		e := newEnv(t, passed)
		e.head, e.site = commitB, siteS1
		// During the first render, ten minutes long, a request for the
		// heads, with the site moved or not.
		e.RegisterDelayedCallback(func() {
			if moveSite {
				e.site = siteS2
			}
			e.SignalWorkflow(SignalName, Request{Cluster: "marina"})
		}, 5*time.Minute)
		e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina"})
		if err := e.GetWorkflowError(); err != nil {
			t.Fatal(err)
		}
		var s Summary
		if err := e.GetWorkflowResult(&s); err != nil {
			t.Fatal(err)
		}
		return strings.Join(e.rendered, ","), s
	}
	if got, _ := run(false); got != commitB+"+"+siteS1 {
		t.Errorf("the same heads: rendered %s, want B with S1 once", got)
	}
	got, s := run(true)
	if want := commitB + "+" + siteS1 + "," + commitB + "+" + siteS2; got != want {
		t.Errorf("the site moved: rendered %s, want %s", got, want)
	}
	if len(s.Attempts) != 2 || s.Attempts[1].Site != siteS2 {
		t.Errorf("attempts %+v", s.Attempts)
	}
}

// TestSitePair: a request for a pair renders it, and one for a distro
// commit alone renders it with the site's head.
func TestSitePair(t *testing.T) {
	e := newEnv(t, passed)
	e.site = siteS2
	e.signal(time.Minute, commitB)
	e.ExecuteWorkflow(WorkflowName, Request{Cluster: "marina", Commit: commitA, Site: siteS1})
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(e.rendered, ","), commitA+"+"+siteS1+","+commitB+"+"+siteS2; got != want {
		t.Errorf("rendered %s, want %s", got, want)
	}
	if err := (Request{Cluster: "marina", Site: siteS1}).validate(); err == nil {
		t.Error("a site commit with no distro commit accepted")
	}
}

func TestMovedPastSite(t *testing.T) {
	st := PromoteState{Found: true, LastCommit: commitB, LastSite: siteS1}
	if movedPast(Heads{Commit: commitB, Site: siteS1}, st) {
		t.Error("the pair rendered last: moved")
	}
	if !movedPast(Heads{Commit: commitB, Site: siteS2}, st) {
		t.Error("the site moved: not moved")
	}
	if !movedPast(Heads{Commit: commitC, Site: siteS1}, st) {
		t.Error("main moved: not moved")
	}
	res, signals := runPollHeads(t, Heads{Commit: commitB, Site: siteS2}, st)
	if !res.Signalled || len(signals) != 1 || res.Site != siteS2 {
		t.Errorf("result %+v, signals %+v", res, signals)
	}
}

// siteRun is fakeRun with ls-remote answering each repository's main.
type siteRun struct {
	fakeRun
	remote map[string]string
	envs   map[string][]string
}

func (f *siteRun) run(ctx context.Context, dir string, env []string, stdin []byte, name string, args ...string) ([]byte, error) {
	if f.envs == nil {
		f.envs = map[string][]string{}
	}
	f.envs[name+" "+strings.Join(args, " ")] = env
	if name == "git" && args[0] == "ls-remote" {
		f.calls = append(f.calls, name+" "+strings.Join(args, " "))
		if h, ok := f.remote[args[1]]; ok {
			return []byte(h + "\trefs/heads/main\n"), nil
		}
		return nil, errors.New("no such repository")
	}
	return f.fakeRun.run(ctx, dir, env, stdin, name, args...)
}

func siteActivities(t *testing.T, f *siteRun, j *fakeJobs) *Activities {
	a := newActivities(t, &f.fakeRun, j)
	a.Run = f
	a.Sites = map[string]string{"marina": siteURL}
	a.SiteClones = t.TempDir()
	a.SiteEnv = func() ([]string, error) { return []string{"GIT_SSH_COMMAND=ssh -i key"}, nil }
	return a
}

func TestResolveHeads(t *testing.T) {
	f := &siteRun{remote: map[string]string{"https://example.invalid/distro": commitB, siteURL: siteS1}}
	a := siteActivities(t, f, &fakeJobs{})
	ctx := context.Background()
	for _, tc := range []struct {
		req  Request
		want Heads
	}{
		{Request{Cluster: "marina"}, Heads{Commit: commitB, Site: siteS1}},
		{Request{Cluster: "marina", Commit: commitA}, Heads{Commit: commitA, Site: siteS1}},
		{Request{Cluster: "marina", Commit: commitA, Site: siteS2}, Heads{Commit: commitA, Site: siteS2}},
		{Request{Cluster: "shipyard"}, Heads{Commit: commitB}},
	} {
		if got, err := a.ResolveHeads(ctx, tc.req); err != nil || got != tc.want {
			t.Errorf("%+v: %+v %v, want %+v", tc.req, got, err, tc.want)
		}
	}
	if env := f.envs["git ls-remote "+siteURL+" refs/heads/main"]; !strings.Contains(strings.Join(env, " "), "GIT_SSH_COMMAND") {
		t.Errorf("the site's ls-remote ran with %v", env)
	}
	if _, err := a.ResolveHeads(ctx, Request{Cluster: "shipyard", Commit: commitA, Site: siteS1}); err == nil {
		t.Error("a site commit for a target with no site accepted")
	}
}

// TestRenderSite: a target with a site checks the site commit with
// check-source and renders the pair; a request whose site does not fit the
// target is refused before anything runs.
func TestRenderSite(t *testing.T) {
	c := candidate(commitA)
	c.Site = &Site{Revision: siteS1}
	out, _ := json.Marshal(c)
	f := &siteRun{}
	f.check = [][]byte{checked(true, Gate{Gate: "main-head", Passed: true})}
	j := &fakeJobs{out: out}
	a := siteActivities(t, f, j)
	got, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA, Site: siteS1})
	if err != nil || got.Site == nil || got.Site.Revision != siteS1 {
		t.Fatalf("%+v %v", got, err)
	}
	if strings.Join(j.ran, ",") != "marina@"+commitA+"+"+siteURL+"@"+siteS1 {
		t.Errorf("rendered %v", j.ran)
	}
	var check, fetch string
	for _, call := range f.calls {
		switch {
		case strings.HasPrefix(call, "promote check-source"):
			check = call
		case strings.Contains(call, "fetch") && fetch == "":
			fetch = call
		}
	}
	if !strings.Contains(check, "--site-source "+siteURL) || !strings.Contains(check, "--site-revision "+siteS1) || !strings.Contains(check, "--site "+filepath.Join(a.SiteClones, "marina")) {
		t.Errorf("check-source %q", check)
	}

	for _, req := range []Request{
		{Cluster: "marina", Commit: commitA},
	} {
		_, err := a.Render(context.Background(), req)
		var app *temporal.ApplicationError
		if !errors.As(err, &app) || app.Type() != ErrBadCandidate {
			t.Errorf("%+v: %v", req, err)
		}
	}
	// A render that reports another site commit is refused.
	c.Site.Revision = siteS2
	j.out, _ = json.Marshal(c)
	f.check = [][]byte{checked(true, Gate{Gate: "main-head", Passed: true})}
	if _, err := a.Render(context.Background(), Request{Cluster: "marina", Commit: commitA, Site: siteS1}); err == nil {
		t.Error("a render of another site commit accepted")
	}
}

func TestPromoteSite(t *testing.T) {
	f := &siteRun{}
	c := candidate(commitA)
	c.Site = &Site{Revision: siteS1}
	r := passed(c)
	out, _ := json.Marshal(r)
	f.promote = [][]byte{out}
	a := siteActivities(t, f, &fakeJobs{})
	if _, err := a.Promote(context.Background(), PromoteRequest{Candidate: c, Invocation: "i"}); err != nil {
		t.Fatal(err)
	}
	var call string
	for _, c := range f.calls {
		if strings.HasPrefix(c, "promote --candidate") {
			call = c
		}
	}
	if !strings.Contains(call, "--site-source "+siteURL+" --site "+filepath.Join(a.SiteClones, "marina")+" --site-main origin/main") {
		t.Errorf("promote %q", call)
	}
}

func TestJobForSite(t *testing.T) {
	const tmpl = `{"apiVersion":"batch/v1","kind":"Job","spec":{"template":{"spec":{
	 "initContainers":[{"name":"site","args":["placeholder"]}],
	 "containers":[{"name":"render","args":["placeholder"]}],
	 "volumes":[{"name":"work"},{"name":"site-key"},{"name":"site-tmp"}]}}}}`
	k := &kubeJobs{namespace: "seabank-render", template: []byte(tmpl)}
	job, _, err := k.jobFor(Request{Cluster: "marina", Commit: commitA, Site: siteS1}, siteURL)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(job)
	for _, want := range []string{
		`"args":["clone-site","--site","` + siteURL + `","--commit","` + siteS1 + `"]`,
		`"args":["render","--cluster","marina","--commit","` + commitA + `","--site-commit","` + siteS1 + `"]`,
		`{"name":"site-key"}`,
	} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("the job %s does not hold %s", b, want)
		}
	}
	job, _, err = k.jobFor(Request{Cluster: "shipyard", Commit: commitA}, "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(job)
	if bytes.Contains(b, []byte("initContainers")) || bytes.Contains(b, []byte("site-key")) || bytes.Contains(b, []byte("site-tmp")) || bytes.Contains(b, []byte("--site-commit")) {
		t.Errorf("a render with no site: %s", b)
	}
	k.template = []byte(jobTemplate)
	if _, _, err := k.jobFor(Request{Cluster: "marina", Commit: commitA, Site: siteS1}, siteURL); err == nil {
		t.Error("a template with no site container accepted for a render with a site")
	}
}

// TestJobInitFails: a site clone that failed says why, from its init
// container's termination message.
func TestJobInitFails(t *testing.T) {
	api := &fakeAPI{exit: 1}
	api.initMessage = "git: could not read from the site"
	k := newFakeJobs(t, api)
	_, err := k.render(context.Background(), Request{Cluster: "marina", Commit: commitA}, "", func() {})
	if err == nil || !strings.Contains(err.Error(), "could not read from the site") {
		t.Errorf("got %v", err)
	}
}

// TestCloneSite clones a site from a local repository, as the init
// container clones it over ssh, and renderIn's site check reads it.
func TestCloneSite(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	src := t.TempDir()
	os.MkdirAll(filepath.Join(src, "cue"), 0o755)
	os.WriteFile(filepath.Join(src, "cue", "site.cue"), []byte("package holos\n"), 0o644)
	gitIn(t, src, "init", "-q", "-b", "main")
	gitIn(t, src, "add", "-A")
	gitIn(t, src, "commit", "-q", "-m", "s1")
	commit := gitIn(t, src, "rev-parse", "HEAD")
	keys := t.TempDir()
	key, hosts := filepath.Join(keys, "key"), filepath.Join(keys, "known_hosts")
	os.WriteFile(key, []byte("not a key\n"), 0o400)
	os.WriteFile(hosts, []byte("github.invalid ssh-ed25519 AAAA\n"), 0o444)
	dir := t.TempDir()
	var stderr bytes.Buffer
	if err := cloneSiteIn(context.Background(), src, commit, dir, key, hosts, &stderr); err != nil {
		t.Fatalf("%v: %s", err, stderr.String())
	}
	if got := gitIn(t, filepath.Join(dir, "site"), "rev-parse", "HEAD"); got != commit {
		t.Errorf("cloned at %s", got)
	}
	if err := cloneSiteIn(context.Background(), src, commit, dir, key, hosts, &stderr); err == nil {
		t.Error("a site directory that is not empty accepted")
	}
	if err := cloneSiteIn(context.Background(), src, strings.Repeat("0", 40), t.TempDir(), key, hosts, &stderr); err == nil {
		t.Error("a commit the site does not hold accepted")
	}
	if c := sshCommand(key, hosts); !strings.Contains(c, "StrictHostKeyChecking=yes") || !strings.Contains(c, "UserKnownHostsFile="+hosts) || !strings.Contains(c, "IdentitiesOnly=yes") {
		t.Errorf("ssh command %q", c)
	}
}

// TestWorkerStartsWithNoKey: a worker whose site key Secret is not made yet
// starts; a target with no site resolves, and a site target's step fails
// naming the credential.
func TestWorkerStartsWithNoKey(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"RENDER_WORKER_SOURCE":      "https://example.invalid/distro",
		"RENDER_WORKER_CLONE":       filepath.Join(dir, "clone"),
		"RENDER_WORKER_REGISTRY":    filepath.Join(dir, "registry"),
		"RENDER_WORKER_REGISTRIES":  "marina=quay.marina.example,shipyard=quay.shipyard.example",
		"RENDER_WORKER_KEY":         filepath.Join(dir, "key"),
		"RENDER_WORKER_SITES":       "marina=" + siteURL,
		"RENDER_WORKER_SITE_CLONES": filepath.Join(dir, "sites"),
		"RENDER_WORKER_SITE_KEY":    filepath.Join(dir, "no-such-key"),
		"RENDER_WORKER_KNOWN_HOSTS": filepath.Join(dir, "known_hosts"),
	}
	a, cleanup, err := workerActivities(func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("the worker did not start: %v", err)
	}
	defer cleanup()
	f := &siteRun{remote: map[string]string{"https://example.invalid/distro": commitB}}
	a.Run = f
	if h, err := a.ResolveHeads(context.Background(), Request{Cluster: "shipyard"}); err != nil || h.Commit != commitB {
		t.Errorf("a target with no site: %+v %v", h, err)
	}
	if _, err := a.ResolveHeads(context.Background(), Request{Cluster: "marina"}); err == nil || !strings.Contains(err.Error(), "read credential") {
		t.Errorf("a site target with no key: %v", err)
	}
	if _, err := a.siteClone(context.Background(), "marina"); err == nil || !strings.Contains(err.Error(), "read credential") {
		t.Errorf("a site clone with no key: %v", err)
	}
}
