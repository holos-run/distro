package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.holos.run/distro/providers/infra"
)

// repo is the repository's root, two directories up from this package.
func repo(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeExec answers each program up runs from handle, and records them.
type fakeExec struct {
	mu     sync.Mutex
	calls  []string
	handle func(c Cmd) ([]byte, error)
}

func (f *fakeExec) record(c Cmd) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, c.String())
	f.mu.Unlock()
	if f.handle == nil {
		return nil, nil
	}
	return f.handle(c)
}

func (f *fakeExec) Run(_ context.Context, c Cmd) error {
	_, err := f.record(c)
	return err
}

func (f *fakeExec) Output(_ context.Context, c Cmd) ([]byte, error) { return f.record(c) }

// count is how many recorded calls match re.
func (f *fakeExec) count(re string) int {
	n := 0
	for _, c := range f.calls {
		if regexp.MustCompile(re).MatchString(c) {
			n++
		}
	}
	return n
}

// testUp is an up on the committed tidepool, with a fake Exec and clock and
// its state in a temporary directory.
func testUp(t *testing.T, root string, x Exec) (*up, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	getenv := func(k string) string {
		switch k {
		case "HOLOS_TALOS_DIR":
			return t.TempDir()
		case "PATH":
			return os.Getenv("PATH")
		}
		return ""
	}
	path := os.Getenv("PATH")
	t.Cleanup(func() { os.Setenv("PATH", path) })
	u, err := newUp(root, "tidepool", getenv, &out, &out)
	if err != nil {
		t.Fatal(err)
	}
	u.x = x
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	u.now = func() time.Time { return now }
	u.sleep = func(context.Context, time.Duration) error { now = now.Add(10 * time.Second); return nil }
	u.talosvm, u.plainRegistry, u.ateSetup, u.kubectlATE, u.talosctl = "talosvm", "plain-registry", "ate-setup", "kubectl-ate", "talosctl"
	u.start = now
	return u, &out
}

func TestForkURL(t *testing.T) {
	for _, tc := range []struct{ origin, want, err string }{
		{origin: "https://github.com/alice/distro.git", want: "https://github.com/alice/distro.git"},
		{origin: "https://github.com/alice/distro", want: "https://github.com/alice/distro.git"},
		{origin: "https://github.com/alice/distro/\n", want: "https://github.com/alice/distro.git"},
		{origin: "https://alice:ghp_secret@github.com/alice/distro.git", want: "https://github.com/alice/distro.git"},
		{origin: "git@github.com:alice/distro.git", want: "https://github.com/alice/distro.git"},
		{origin: "git@github.com:alice/my-distro", want: "https://github.com/alice/my-distro.git"},
		{origin: "ssh://git@github.com/alice/distro.git", want: "https://github.com/alice/distro.git"},
		{origin: "ssh://git@GitHub.com:22/alice/distro", want: "https://github.com/alice/distro.git"},
		{origin: "http://github.com/alice/distro.git", want: "https://github.com/alice/distro.git"},
		{origin: "/home/alice/distro", err: "not a URL"},
		{origin: "file:///home/alice/distro", err: "not a URL"},
		{origin: "https://github.com/", err: "names no repository"},
		{origin: "ftp://github.com/alice/distro", err: "over HTTPS"},
		{origin: "ftp://alice:secret@github.com/alice/distro", err: "over HTTPS"},
		{origin: "https://alice:secret@github.com/", err: "names no repository"},
	} {
		got, err := forkURL(tc.origin)
		switch {
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("forkURL(%q) = %q, %v; want an error with %q", tc.origin, got, err, tc.err)
		case tc.err == "" && (err != nil || got != tc.want):
			t.Errorf("forkURL(%q) = %q, %v; want %q", tc.origin, got, err, tc.want)
		}
		if strings.Contains(got, "secret") || (err != nil && strings.Contains(err.Error(), "secret")) {
			t.Errorf("forkURL(%q) kept the credential: %q, %v", tc.origin, got, err)
		}
	}
}

func TestForkCUE(t *testing.T) {
	if got := forkCUE(upstreamURL, "main"); got != "" {
		t.Errorf("upstream's main: fork.cue %q, want none", got)
	}
	if got := forkCUE("https://github.com/Holos-Run/distro.git", "main"); got != "" {
		t.Errorf("upstream's main, another case: fork.cue %q, want none", got)
	}
	for _, tc := range []struct{ url, rev string }{
		{upstreamURL, "tidepool-e2e"},
		{"https://github.com/alice/distro.git", "main"},
	} {
		got := forkCUE(tc.url, tc.rev)
		for _, want := range []string{"package holos\n", fmt.Sprintf("repoURL:        %q", tc.url), fmt.Sprintf("targetRevision: %q", tc.rev)} {
			if !strings.Contains(got, want) {
				t.Errorf("forkCUE(%q, %q) lacks %q:\n%s", tc.url, tc.rev, want, got)
			}
		}
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "holos"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := forkCUE("https://github.com/alice/distro.git", "main")
	for i, tc := range []struct {
		content string
		changed bool
	}{
		{"", false}, {content, true}, {content, false}, {"", true}, {"", false},
	} {
		changed, err := writeFork(dir, tc.content)
		if err != nil || changed != tc.changed {
			t.Errorf("step %d: writeFork changed %v, %v; want %v", i, changed, err, tc.changed)
		}
		data, err := os.ReadFile(filepath.Join(dir, forkFile))
		if tc.content == "" && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("step %d: fork.cue is there, want none", i)
		}
		if tc.content != "" && string(data) != tc.content {
			t.Errorf("step %d: fork.cue is %q", i, data)
		}
	}
}

// forkRepo is a copy of what the fork step reads, so it may write fork.cue.
func forkRepo(t *testing.T) string {
	t.Helper()
	src := repo(t)
	dir := t.TempDir()
	for _, f := range []string{
		"providers/talos/clusters/tidepool/talosvm.json",
		"providers/talos/clusters/tidepool/all.yaml",
	} {
		data, err := os.ReadFile(filepath.Join(src, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "holos"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// codeErr is a program's failure with an exit status.
type codeErr int

func (c codeErr) Error() string { return fmt.Sprintf("exit status %d", int(c)) }
func (c codeErr) ExitCode() int { return int(c) }

func TestFork(t *testing.T) {
	exitErr := codeErr(1)
	const alice = "https://github.com/alice/distro.git"
	for _, tc := range []struct {
		name, cluster     string
		origin, branch    string
		revision          string
		status            string
		lsErr, diffErr    error
		behind, ahead     bool
		wantErr           error
		wantFork          string
		wantSays, notSays []string
	}{
		{name: "render changed", origin: "git@github.com:alice/distro.git", branch: "main", status: "?? holos/fork.cue\n M holos/deploy/clusters/tidepool/components/argocd-apps/application-hello.yaml",
			wantErr: errPush, wantFork: `"` + alice + `"`, wantSays: []string{"so commit the render and push it:", `git commit -m "Sync tidepool from my fork"`, "git push origin HEAD:main"}},
		{name: "render of the larger cluster changed", cluster: "tidepool-large", origin: alice, branch: "main", status: "?? holos/fork.cue",
			wantErr: errPush, wantSays: []string{`git commit -m "Sync tidepool-large from my fork"`, "tidepool.sh up -cluster tidepool-large again"}},
		{name: "larger cluster behind", cluster: "tidepool-large", origin: alice, branch: "main", diffErr: exitErr, behind: true,
			wantErr: errPush, wantSays: []string{"tidepool.sh up -cluster tidepool-large again"}},
		{name: "pushed", origin: alice, branch: "main", wantFork: `"` + alice + `"`, wantSays: []string{"holds this render of tidepool"}},
		{name: "no branch on the fork", origin: alice, branch: "try", lsErr: codeErr(2), wantErr: errPush, wantFork: `targetRevision: "try"`, wantSays: []string{"has no branch try yet", "git push origin HEAD:try"}},
		{name: "unreachable anonymously", origin: "https://alice:ghp_secret@github.com/alice/distro.git", branch: "main", lsErr: codeErr(128), wantErr: errors.New("Is the fork public"), notSays: []string{"ghp_secret"}},
		{name: "not pushed", origin: alice, branch: "main", diffErr: exitErr, ahead: true, wantErr: errPush, wantSays: []string{"does not hold this clone's render", "git push origin HEAD:main"}},
		{name: "behind", origin: alice, branch: "main", diffErr: exitErr, behind: true, wantErr: errPush, wantSays: []string{"is ahead of this clone", "git pull --ff-only origin main"}, notSays: []string{"git push"}},
		{name: "diverged", origin: alice, branch: "main", diffErr: exitErr, wantErr: errPush, wantSays: []string{"have diverged", "git pull --rebase origin main"}},
		{name: "upstream main", origin: upstreamURL, branch: "main", wantSays: []string{"no fork.cue"}, notSays: []string{"WARNING"}},
		{name: "upstream on a branch", origin: upstreamURL, branch: "main", revision: "tidepool-e2e-one-command", status: "?? holos/fork.cue", wantErr: errPush,
			wantFork: `targetRevision: "tidepool-e2e-one-command"`, wantSays: []string{"WARNING: origin is holos-run/distro itself", "git add holos/fork.cue holos/deploy", `git commit -m "Sync tidepool from holos-run/distro tidepool-e2e-one-command"`, "never tells you to push to", "pushes that branch by hand, never main", "so commit the render:"},
			notSays: []string{"git push", "push it"}},
		{name: "upstream diverged", origin: upstreamURL, branch: "try", diffErr: exitErr, wantErr: errPush, wantSays: []string{"have diverged", "git pull --rebase origin try", "never tells you to push to"}, notSays: []string{"git push"}},
		{name: "upstream branch missing", origin: upstreamURL, branch: "try", lsErr: codeErr(2), wantErr: errPush, wantSays: []string{"never tells you to push to"}, notSays: []string{"git push"}},
		{name: "detached", origin: alice, branch: "", wantErr: errors.New("no branch is checked out")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := forkRepo(t)
			if tc.name == "upstream main" {
				os.WriteFile(filepath.Join(root, forkFile), []byte("stale"), 0o644)
			}
			x := &fakeExec{handle: func(c Cmd) ([]byte, error) {
				s := c.String()
				switch {
				case s == "git remote get-url origin":
					return []byte(tc.origin + "\n"), nil
				case strings.HasPrefix(s, "git symbolic-ref"):
					if tc.branch == "" {
						return nil, exitErr
					}
					return []byte(tc.branch + "\n"), nil
				case strings.HasPrefix(s, "git status"):
					return []byte(tc.status), nil
				case strings.Contains(s, "ls-remote"):
					if !strings.HasPrefix(s, "git -c credential.helper= ls-remote --exit-code https://") || !slices.Contains(c.Env, "GIT_TERMINAL_PROMPT=0") {
						t.Errorf("not an anonymous HTTPS ls-remote: %s %v", s, c.Env)
					}
					return nil, tc.lsErr
				case strings.Contains(s, "fetch"):
					if !strings.HasPrefix(s, "git -c credential.helper= fetch --quiet https://") {
						t.Errorf("not an anonymous HTTPS fetch: %s", s)
					}
					return nil, nil
				case strings.HasPrefix(s, "git diff"):
					return nil, tc.diffErr
				case s == "git merge-base --is-ancestor HEAD FETCH_HEAD":
					if tc.behind {
						return nil, nil
					}
					return nil, exitErr
				case s == "git merge-base --is-ancestor FETCH_HEAD HEAD":
					if tc.ahead {
						return nil, nil
					}
					return nil, exitErr
				}
				return nil, nil
			}}
			u, out := testUp(t, root, x)
			if tc.cluster != "" {
				u.cluster = tc.cluster
			}
			u.revision = tc.revision
			err := u.fork(context.Background())
			switch {
			case tc.wantErr == nil && err != nil:
				t.Fatalf("fork: %v\n%s", err, out)
			case tc.wantErr != nil && (err == nil || !strings.Contains(err.Error(), tc.wantErr.Error())):
				t.Fatalf("fork: %v, want %v\n%s", err, tc.wantErr, out)
			}
			data, _ := os.ReadFile(filepath.Join(root, forkFile))
			if tc.wantFork != "" && !strings.Contains(string(data), tc.wantFork) {
				t.Errorf("fork.cue lacks %s:\n%s", tc.wantFork, data)
			}
			if tc.name == "upstream main" && len(data) != 0 {
				t.Errorf("fork.cue is still there on upstream's main: %q", data)
			}
			said := out.String()
			if err != nil {
				said += err.Error()
			}
			for _, w := range tc.wantSays {
				if !strings.Contains(said, w) {
					t.Errorf("fork did not say %q:\n%s", w, said)
				}
			}
			for _, w := range tc.notSays {
				if strings.Contains(said, w) {
					t.Errorf("fork said %q:\n%s", w, said)
				}
			}
			if tc.branch != "" && x.count(`render\.sh$`) != 1 {
				t.Errorf("rendered %d times, want once: %v", x.count(`render\.sh$`), x.calls)
			}
			if n := x.count(`^git push`); n != 0 {
				t.Errorf("fork pushed: %v", x.calls)
			}
		})
	}
}

func TestWantedApps(t *testing.T) {
	wanted, err := wantedApps(filepath.Join(repo(t), "holos", "deploy", "clusters", "tidepool", "components", "argocd-apps"))
	if err != nil {
		t.Fatal(err)
	}
	if len(wanted) < 20 {
		t.Fatalf("%d Applications, want the whole platform: %v", len(wanted), wanted)
	}
	if last := wanted[len(wanted)-1]; last.Name != rootApp {
		t.Errorf("last Application %s, want the root, %s", last.Name, rootApp)
	}
	seen := map[string]bool{}
	for i, w := range wanted {
		if seen[w.Name] {
			t.Errorf("%s twice", w.Name)
		}
		seen[w.Name] = true
		if i > 0 && w.Wave < wanted[i-1].Wave {
			t.Errorf("%s (wave %d) after %s (wave %d)", w.Name, w.Wave, wanted[i-1].Name, wanted[i-1].Wave)
		}
	}
	for _, name := range []string{"cilium", "argocd", "private-ca-bundle", "substrate", "keycloak-realm"} {
		if !seen[name] {
			t.Errorf("no Application %s", name)
		}
	}
	for name := range typical {
		if !seen[name] {
			t.Errorf("typical names %s, which tidepool does not have", name)
		}
	}
}

// appsJSON is kubectl's list of Applications, each as name, sync, health,
// phase and finishedAt.
func appsJSON(apps ...[5]string) []byte {
	var items []string
	for _, a := range apps {
		op := ""
		if a[3] != "" {
			op = fmt.Sprintf(`,"operationState":{"phase":%q,"message":"one or more objects failed","finishedAt":%q,"retryCount":10}`, a[3], a[4])
		}
		items = append(items, fmt.Sprintf(`{"metadata":{"name":%q,"creationTimestamp":"2026-11-29T11:50:00Z"},"status":{"sync":{"status":%q},"health":{"status":%q,"message":"waiting for rollout"}%s}}`, a[0], a[1], a[2], op))
	}
	return []byte(`{"items":[` + strings.Join(items, ",") + `]}`)
}

func TestSummarize(t *testing.T) {
	wanted := []want{{"cilium", 0}, {"keycloak", 5}, {"substrate", 9}, {rootApp, 29}}
	apps, err := parseApps(appsJSON(
		[5]string{"cilium", "Synced", "Healthy"},
		[5]string{"keycloak", "Synced", "Progressing"},
		[5]string{rootApp, "OutOfSync", "Progressing", "Failed", "2026-11-29T11:58:00Z"},
	))
	if err != nil {
		t.Fatal(err)
	}
	p := summarize(wanted, apps)
	if p.Ready != 1 || p.Total != 4 || p.Waiting == nil || p.Waiting.Name != "keycloak" || p.Missing || p.done() {
		t.Fatalf("summarize = %+v", p)
	}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	if got, want := p.describe(now), "waiting on keycloak (Synced, Progressing, for 10m): waiting for rollout; on a first boot it took about 3m"; got != want {
		t.Errorf("describe = %q, want %q", got, want)
	}
	if !needsSync(apps[rootApp], now, 30*time.Second) {
		t.Error("the root's retries are spent and it is OutOfSync: want a sync")
	}
	if needsSync(apps[rootApp], apps[rootApp].FinishedAt.Add(10*time.Second), 30*time.Second) {
		t.Error("a sync 10s after the last ended: want it left to settle")
	}
	for _, name := range []string{"cilium", "keycloak"} {
		if needsSync(apps[name], now, 0) {
			t.Errorf("%s: want no sync", name)
		}
	}
	running := apps[rootApp]
	running.Phase = "Running"
	if needsSync(running, now, 0) {
		t.Error("a running operation: want no sync")
	}

	delete(apps, "keycloak")
	apps["keycloak"] = app{Name: "keycloak", Sync: "Synced", Health: "Healthy"}
	p = summarize(wanted, apps)
	if p.Waiting == nil || p.Waiting.Name != "substrate" || !p.Missing {
		t.Fatalf("summarize = %+v, want substrate missing", p)
	}
	if got := p.describe(now); got != "waiting for the root to create substrate; on a first boot it took about 3m" {
		t.Errorf("describe = %q", got)
	}
}

func TestRoundDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		1500 * time.Millisecond:      "2s",
		59 * time.Second:             "59s",
		90 * time.Second:             "2m",
		time.Hour:                    "1h",
		time.Hour + 5*time.Minute:    "1h5m",
		2*time.Hour + 29*time.Second: "2h",
	} {
		if got := roundDuration(d); got != want {
			t.Errorf("roundDuration(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestStartedBefore(t *testing.T) {
	written := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	pod := func(started string) string {
		if started == "" {
			return `{"status":{"containerStatuses":[{"state":{"waiting":{}}}]}}`
		}
		return fmt.Sprintf(`{"status":{"containerStatuses":[{"state":{"running":{"startedAt":%q}}}]}}`, started)
	}
	for _, tc := range []struct {
		pods []string
		want bool
	}{
		{nil, true},
		{[]string{pod("2026-11-29T11:59:00Z")}, true},
		{[]string{pod("2026-11-29T12:01:00Z")}, false},
		{[]string{pod("2026-11-29T12:01:00Z"), pod("2026-11-29T11:00:00Z")}, true},
		{[]string{pod("")}, true},
	} {
		got, err := startedBefore([]byte(`{"items":[`+strings.Join(tc.pods, ",")+`]}`), written)
		if err != nil || got != tc.want {
			t.Errorf("startedBefore(%v) = %v, %v; want %v", tc.pods, got, err, tc.want)
		}
	}
}

func TestMetadataNames(t *testing.T) {
	got, err := metadataNames([]byte(`{"actorTemplates":[{"metadata":{"atespace":"demo","name":"echo"},"containers":[{"name":"whoami"}]},{"metadata":{"atespace":"demo","name":"other"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got["echo"] || !got["other"] {
		t.Errorf("metadataNames = %v, want echo and other", got)
	}
	if got, err := metadataNames([]byte("{}\n")); err != nil || len(got) != 0 {
		t.Errorf("metadataNames({}) = %v, %v", got, err)
	}
}

// TestCommittedTidepool reads what up reads of the committed tidepool: its
// registry mirror and its Keycloak owner.
func TestCommittedTidepool(t *testing.T) {
	root := repo(t)
	name, err := mirrorName(filepath.Join(root, "providers", "talos", "clusters", "tidepool", "all.yaml"))
	if err != nil || name != "localhost:5001" {
		t.Errorf("mirrorName = %q, %v; want localhost:5001", name, err)
	}
	people, err := owners(filepath.Join(root, "holos", "deploy", "clusters", "tidepool", "components", "keycloak-realm"))
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 1 || people[0].Username != "admin" || people[0].Email != "admin@example.com" || people[0].Secret != "keycloak/seabank-user-admin" {
		t.Errorf("owners = %+v, want the sample admin", people)
	}
	if !strings.Contains(actorTemplate("echo", "localhost:5001/demo/echo@"+demoDigest), "image: localhost:5001/demo/echo@sha256:c4717a8d") {
		t.Error("the demo template does not name the image by digest")
	}
}

// TestCommittedClusters checks that up reads the pin and the domain of each
// laptop cluster, the hyphen in tidepool-large's name included, which CUE
// takes for a minus sign outside quotes, and that both run the same Talos, the
// one tools.sh fetches talosctl for.
func TestCommittedClusters(t *testing.T) {
	root := repo(t)
	small, _ := testUp(t, root, &fakeExec{})
	for _, name := range []string{"tidepool", "tidepool-large"} {
		var out bytes.Buffer
		u, err := newUp(root, name, func(k string) string {
			if k == "HOLOS_TALOS_DIR" {
				return t.TempDir()
			}
			return ""
		}, &out, &out)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := u.clusterPath("ingressDomain"), `clusters."`+name+`".ingressDomain`; got != want {
			t.Errorf("clusterPath = %s, want %s", got, want)
		}
		if u.cfg.TalosVersion != small.cfg.TalosVersion {
			t.Errorf("%s runs Talos %s, tidepool %s", name, u.cfg.TalosVersion, small.cfg.TalosVersion)
		}
		mirror, err := mirrorName(filepath.Join(root, "providers", "talos", "clusters", name, "all.yaml"))
		if err != nil || mirror != "localhost:5001" {
			t.Errorf("%s: mirrorName = %q, %v; want localhost:5001", name, mirror, err)
		}
	}
}

// TestTalosctlPin holds tools.sh's talosctl to tidepool's talosVersion, the
// one talosvm requires.
func TestTalosctlPin(t *testing.T) {
	root := repo(t)
	data, err := os.ReadFile(filepath.Join(root, "holos", "tools.sh"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^TALOSCTL_VERSION=(\S+)$`).FindSubmatch(data)
	if m == nil {
		t.Fatal("tools.sh has no TALOSCTL_VERSION")
	}
	u, _ := testUp(t, root, &fakeExec{})
	if string(m[1]) != u.cfg.TalosVersion {
		t.Errorf("tools.sh pins talosctl %s, tidepool's talosVersion is %s", m[1], u.cfg.TalosVersion)
	}
	for _, p := range []string{"linux_amd64", "linux_arm64", "darwin_arm64"} {
		if !regexp.MustCompile(`(?m)^TALOSCTL_SHA256_` + p + `=[0-9a-f]{64}$`).Match(data) {
			t.Errorf("tools.sh has no talosctl checksum for %s", p)
		}
	}
}

type fakeDocker struct {
	kernel string
	err    error
}

func (f fakeDocker) Check(context.Context) error { return f.err }
func (f fakeDocker) Host(context.Context) (infra.Host, error) {
	return infra.Host{KernelRelease: f.kernel, MemoryMiB: 16000}, nil
}

func TestDockerCheck(t *testing.T) {
	for _, tc := range []struct {
		d    fakeDocker
		want string
	}{
		{fakeDocker{kernel: "7.3.4+deb13-amd64"}, ""},
		{fakeDocker{kernel: "6.12.118+deb13-amd64"}, "cannot run as a container on host kernel 6.12.118"},
		{fakeDocker{err: errors.New("rootless Docker")}, "rootless Docker"},
	} {
		x := &fakeExec{}
		u, _ := testUp(t, repo(t), x)
		u.docker = func() (dockerHost, error) { return tc.d, nil }
		err := u.dockerCheck(context.Background())
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("kernel %s: dockerCheck = %v, want %q", tc.d.kernel, err, tc.want)
		}
		if len(x.calls) != 0 {
			t.Errorf("dockerCheck ran %v", x.calls)
		}
	}
}

func TestTools(t *testing.T) {
	x := &fakeExec{handle: func(c Cmd) ([]byte, error) {
		switch {
		case strings.HasSuffix(c.Name, "tools.sh"):
			return nil, errors.New("exit status 1")
		case strings.HasPrefix(c.Name, "talosctl"):
			return []byte("Client:\nTalos v1.13.0\n"), nil
		}
		return nil, nil
	}}
	u, out := testUp(t, repo(t), x)
	u.lookPath = func(name string) (string, error) {
		if name == "git" {
			return "", errors.New("not found")
		}
		return "/usr/bin/" + name, nil
	}
	err := u.tools(context.Background())
	if err == nil || !strings.Contains(err.Error(), "3 missing") {
		t.Fatalf("tools = %v, want 3 missing\n%s", err, out)
	}
	for _, want := range []string{"    holos/tools.sh\n", "    holos/tools.sh talosctl\n", "talosctl v1.14.7 (talosctl-v1.14.7 is v1.13.0, want v1.14.7)", "sudo apt install git"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("tools did not print %q:\n%s", want, out)
		}
	}
}

// TestWait runs the wait against a cluster that comes up over a few polls:
// the root's retries run out once, Substrate's namespaces appear, and
// private-ca-bundle turns Healthy. Each hand step runs once, the root is
// synced again once, and the wait ends when every Application is ready.
func TestWait(t *testing.T) {
	root := repo(t)
	wanted, err := wantedApps(filepath.Join(root, "holos", "deploy", "clusters", "tidepool", "components", "argocd-apps"))
	if err != nil {
		t.Fatal(err)
	}
	poll := 0
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "get applications.argoproj.io -o json"):
			poll++
			var apps [][5]string
			for i, w := range wanted {
				switch {
				case poll >= 6:
					apps = append(apps, [5]string{w.Name, "Synced", "Healthy"})
				case w.Name == rootApp:
					apps = append(apps, [5]string{w.Name, "OutOfSync", "Progressing", "Failed", "2026-11-29T11:00:00Z"})
				case i < poll*5:
					apps = append(apps, [5]string{w.Name, "Synced", "Healthy"})
				}
			}
			return appsJSON(apps...), nil
		case strings.Contains(s, "get namespace -o name ate-system"):
			if poll < 3 {
				return nil, errors.New("NotFound")
			}
			return nil, nil
		case strings.Contains(s, "get configmap private-ca"):
			return []byte("2026-11-29T11:30:00Z"), nil
		case strings.Contains(s, "get pods -l app.kubernetes.io/name=argocd-server"):
			return []byte(`{"items":[{"status":{"containerStatuses":[{"state":{"running":{"startedAt":"2026-11-29T11:10:00Z"}}}]}}]}`), nil
		}
		return nil, nil
	}
	u, out := testUp(t, root, x)
	u.timeout = time.Hour
	if err := u.wait(context.Background()); err != nil {
		t.Fatalf("wait: %v\n%s", err, out)
	}
	for re, n := range map[string]int{
		`^ate-setup create podcertificate-controller-cas$`:        1,
		`^ate-setup create egress-mitm-ca-pool$`:                  1,
		`^talosvm trust -cluster tidepool$`:                       1,
		`rollout restart deploy/argocd-server$`:                   1,
		`patch applications.argoproj.io argocd-apps --type merge`: 1,
	} {
		if got := x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(x.calls, "\n"))
		}
	}
	if !strings.Contains(out.String(), fmt.Sprintf("%d of %d Applications Synced and Healthy; every Application", len(wanted), len(wanted))) {
		t.Errorf("the wait did not say it was done:\n%s", out)
	}
}

func TestWaitGivesUp(t *testing.T) {
	x := &fakeExec{handle: func(c Cmd) ([]byte, error) {
		if strings.Contains(c.String(), "get applications") {
			return appsJSON([5]string{"cilium", "Synced", "Healthy"}), nil
		}
		return nil, errors.New("NotFound")
	}}
	u, _ := testUp(t, repo(t), x)
	u.timeout = 5 * time.Minute
	if err := u.wait(context.Background()); err == nil || !strings.Contains(err.Error(), "tidepool.sh up again") {
		t.Errorf("wait = %v, want it to give up and say to run again", err)
	}
}

func TestRegistryStep(t *testing.T) {
	digest := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/v2/demo/echo/manifests/v1.12.0" || digest == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Docker-Content-Digest", digest)
	}))
	defer srv.Close()
	x := &fakeExec{handle: func(c Cmd) ([]byte, error) {
		if strings.Contains(c.String(), "imagetools create") {
			digest = demoDigest
		}
		return nil, nil
	}}
	u, _ := testUp(t, repo(t), x)
	u.registryURL = srv.URL
	for i := 0; i < 2; i++ {
		if err := u.registryStep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got := x.count(`^docker buildx imagetools create -t localhost:5001/demo/echo:v1.12.0 docker.io/traefik/whoami:v1.12.0@sha256:c4717a8d`); got != 1 {
		t.Errorf("copied the image %d times over two runs, want once: %v", got, x.calls)
	}
	if got := x.count(`^plain-registry up -cluster tidepool$`); got != 2 {
		t.Errorf("plain-registry up ran %d times, want each run", got)
	}
}

func TestFirstAppliesSkipsWithTheRoot(t *testing.T) {
	x := &fakeExec{}
	u, _ := testUp(t, repo(t), x)
	if err := u.firstApplies(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(x.calls) != 1 {
		t.Errorf("with the root there, ran %v, want the one get", x.calls)
	}
	waits := 0
	x = &fakeExec{handle: func(c Cmd) ([]byte, error) {
		if strings.Contains(c.String(), "get applications.argoproj.io argocd-apps") {
			return nil, errors.New("NotFound")
		}
		// The first wait finds a CRD with no conditions yet.
		if strings.Contains(c.String(), "wait --for=condition=Established") {
			if waits++; waits == 1 {
				return nil, errors.New(".status.conditions accessor error")
			}
		}
		return nil, nil
	}}
	u.x = x
	if err := u.firstApplies(context.Background()); err != nil {
		t.Fatal(err)
	}
	applies := []string{}
	for _, c := range x.calls {
		if i := strings.Index(c, "apply --server-side --field-manager=argocd-controller"); i >= 0 {
			applies = append(applies, filepath.Base(c))
		}
	}
	// Argo CD's namespace and its three CRDs are one apply, which ends with
	// the last CRD, ahead of its directory, which holds an AppProject.
	want := []string{"cilium", "coredns", "customresourcedefinition-appprojects.argoproj.io.yaml", "argocd", "management-namespaces", "application-argocd-apps.yaml"}
	if strings.Join(applies, " ") != strings.Join(want, " ") {
		t.Errorf("applied %v, want %v", applies, want)
	}
	if x.count(`apply .* -f \S*/namespace-argocd\.yaml -f \S*/customresourcedefinition-applications\.argoproj\.io\.yaml`) != 1 {
		t.Errorf("ran %v, want one apply of Argo CD's namespace with its CRDs", x.calls)
	}
	if waits != 2 {
		t.Errorf("waited for the CRDs %d times, want a second try after the first failed", waits)
	}
}

// TestScript checks tidepool.sh's Go check against fake go programs.
func TestScript(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	root := repo(t)
	for _, tc := range []struct {
		name, version, toolchain, want string
		ok                             bool
	}{
		{name: "new enough", version: "go9.99.0", toolchain: "local", ok: true},
		// The newest of the fork's go.mod files, one per pinned commit,
		// newer than the module's, sets the version.
		{name: "old and local", version: "go1.24.4", toolchain: "local", want: "go env -w GOTOOLCHAIN=go1.26.0+auto"},
		{name: "old and auto", version: "go1.24.4", toolchain: "auto", want: "will fetch", ok: true},
		{name: "old, named and auto", version: "go1.24.4", toolchain: "go1.24.4+auto", want: "will fetch", ok: true},
		{name: "old and path", version: "go1.24.4", toolchain: "path", want: "must be on PATH"},
		{name: "old, named and path", version: "go1.24.4", toolchain: "go1.27.4+path", want: "must be on PATH"},
		{name: "old, named too old", version: "go1.24.4", toolchain: "go1.24.9", want: "GOTOOLCHAIN is go1.24.9"},
		{name: "old, named new enough", version: "go1.24.4", toolchain: "go1.99.0", want: "will fetch go1.99.0", ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			script := fmt.Sprintf(`#!/bin/sh
case "$*" in
  "env GOVERSION") echo %s ;;
  "env GOTOOLCHAIN") echo %s ;;
  build*) printf '#!/bin/sh\necho ran tidepool "$@"\n' > "$3"; chmod +x "$3" ;;
esac
`, tc.version, tc.toolchain)
			if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			// The script builds into .tools/bin; the fake go writes a
			// stand-in there, which a copy of the script keeps out of the
			// clone's.
			dir := t.TempDir()
			data, err := os.ReadFile(filepath.Join(root, "tidepool.sh"))
			if err != nil {
				t.Fatal(err)
			}
			os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module go.holos.run/distro\n\ngo 1.25\n"), 0o644)
			for commit, v := range map[string]string{"93bc4641f4c4ac45a1cf64d4bbcd74c8c04f1cca": "1.26.0", "daccfce39ca75573b9433a405de6f81204ac1f3f": "1.25.5"} {
				os.MkdirAll(filepath.Join(dir, "holos", "vendor", "substrate", commit), 0o755)
				os.WriteFile(filepath.Join(dir, "holos", "vendor", "substrate", commit, "go.mod"), []byte("module go.ate.dev/substrate\n\ngo "+v+"\n"), 0o644)
			}
			os.MkdirAll(filepath.Join(dir, ".tools", "bin"), 0o755)
			if err := os.WriteFile(filepath.Join(dir, "tidepool.sh"), data, 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", filepath.Join(dir, "tidepool.sh"), "up")
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.ok {
				t.Fatalf("tidepool.sh: %v, want ok %v:\n%s", err, tc.ok, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("tidepool.sh did not say %q:\n%s", tc.want, out)
			}
			if tc.ok && !strings.Contains(string(out), "ran tidepool up") {
				t.Errorf("tidepool.sh did not run the command:\n%s", out)
			}
		})
	}
}

// TestEnding checks that what the ending prints runs in the newcomer's own
// shell: the tools on PATH, the cluster's credentials, the trust step and the
// sample admin's password.
func TestEnding(t *testing.T) {
	x := &fakeExec{handle: func(c Cmd) ([]byte, error) {
		if c.Name == "cue" {
			return []byte("tidepool.localhost\n"), nil
		}
		return nil, nil
	}}
	u, out := testUp(t, repo(t), x)
	if err := u.ending(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  export PATH=" + filepath.Join(repo(t), ".tools", "bin") + `:"$PATH"` + "\n",
		"  export KUBECONFIG=" + u.kubeconfig() + "\n",
		"from any directory",
		"  (cd " + repo(t) + " && HOLOS_TALOS_DIR=" + filepath.Dir(u.stateDir) + " PATH=" + u.bin + `:"$PATH" talosvm root -cluster tidepool)` + "\n",
		"  https://argocd.tidepool.localhost/",
		"Sign in as admin (admin@example.com)",
		"  PATH=" + u.bin + `:"$PATH" kubectl --kubeconfig ` + u.kubeconfig() + " -n keycloak get secret seabank-user-admin -o jsonpath='{.data.password}' | base64 -d; echo\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the ending lacks %q:\n%s", want, out)
		}
	}
}

// TestWaitOnAReadyCluster is a second run on a cluster that is up: the wait
// ends at the first read, after making sure of the hand steps, which an
// earlier run that stopped part way may have left undone. Each is harmless
// to run again, and argocd-server, started after the root was written, is
// not restarted.
func TestWaitOnAReadyCluster(t *testing.T) {
	root := repo(t)
	wanted, err := wantedApps(filepath.Join(root, "holos", "deploy", "clusters", "tidepool", "components", "argocd-apps"))
	if err != nil {
		t.Fatal(err)
	}
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "get applications.argoproj.io -o json"):
			var apps [][5]string
			for _, w := range wanted {
				apps = append(apps, [5]string{w.Name, "Synced", "Healthy"})
			}
			return appsJSON(apps...), nil
		case strings.Contains(s, "get configmap private-ca"):
			return []byte("2026-11-29T11:30:00Z"), nil
		case strings.Contains(s, "get pods -l app.kubernetes.io/name=argocd-server"):
			return []byte(`{"items":[{"status":{"containerStatuses":[{"state":{"running":{"startedAt":"2026-11-29T11:40:00Z"}}}]}}]}`), nil
		}
		return nil, nil
	}
	u, out := testUp(t, root, x)
	u.timeout = time.Hour
	if err := u.wait(context.Background()); err != nil {
		t.Fatalf("wait: %v\n%s", err, out)
	}
	for re, n := range map[string]int{
		`get applications.argoproj.io -o json`: 1,
		`^ate-setup create`:                    5,
		`^talosvm trust -cluster tidepool$`:    1,
		`rollout restart`:                      0,
		`patch applications.argoproj.io`:       0,
	} {
		if got := x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(x.calls, "\n"))
		}
	}
	if !strings.Contains(out.String(), "are Synced and Healthy already") {
		t.Errorf("the wait did not say they were ready already:\n%s", out)
	}
}

// readyCluster answers as a cluster whose every Application is ready, with
// argocd-server started after the root was written, and trust from fails.
func readyCluster(t *testing.T, trust func() error) *fakeExec {
	t.Helper()
	wanted, err := wantedApps(filepath.Join(repo(t), "holos", "deploy", "clusters", "tidepool", "components", "argocd-apps"))
	if err != nil {
		t.Fatal(err)
	}
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "get applications.argoproj.io -o json"):
			var apps [][5]string
			for _, w := range wanted {
				apps = append(apps, [5]string{w.Name, "Synced", "Healthy"})
			}
			return appsJSON(apps...), nil
		case strings.HasPrefix(s, "talosvm trust"):
			return nil, trust()
		case strings.Contains(s, "get configmap private-ca"):
			return []byte("2026-11-29T11:30:00Z"), nil
		case strings.Contains(s, "get pods -l app.kubernetes.io/name=argocd-server"):
			return []byte(`{"items":[{"status":{"containerStatuses":[{"state":{"running":{"startedAt":"2026-11-29T11:40:00Z"}}}]}}]}`), nil
		}
		return nil, nil
	}
	return x
}

// TestWaitRetriesAFailedHandStep: on a ready cluster, a talosvm trust that
// fails once keeps the wait polling, and it ends once trust has worked.
func TestWaitRetriesAFailedHandStep(t *testing.T) {
	fails := 1
	x := readyCluster(t, func() error {
		if fails > 0 {
			fails--
			return errors.New("exit status 1")
		}
		return nil
	})
	u, out := testUp(t, repo(t), x)
	u.timeout = time.Hour
	if err := u.wait(context.Background()); err != nil {
		t.Fatalf("wait: %v\n%s", err, out)
	}
	if got := x.count(`^talosvm trust -cluster tidepool$`); got != 2 {
		t.Errorf("talosvm trust ran %d times, want 2\n%s", got, out)
	}
	if got := x.count(`get applications.argoproj.io -o json`); got != 2 {
		t.Errorf("read the Applications %d times, want 2", got)
	}
	if !strings.Contains(out.String(), "still to do: the nodes' trust of the private root") {
		t.Errorf("the wait did not say what was left:\n%s", out)
	}
}

// TestWaitFailsWithAHandStepUndone: a hand step that never works fails the
// wait at the timeout, naming it, rather than ending as if the cluster were
// up.
func TestWaitFailsWithAHandStepUndone(t *testing.T) {
	x := readyCluster(t, func() error { return errors.New("exit status 1") })
	u, out := testUp(t, repo(t), x)
	u.timeout = 5 * time.Minute
	err := u.wait(context.Background())
	if err == nil || !strings.Contains(err.Error(), "talosvm trust") {
		t.Fatalf("wait = %v, want a failure naming talosvm trust\n%s", err, out)
	}
}

// TestDemo makes the atespace, the templates and the actors once, and counts
// an actor a failed create made as done.
func TestDemo(t *testing.T) {
	made := map[string]bool{}
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.HasPrefix(s, "kubectl-ate get actors"):
			var items []string
			for n := range made {
				items = append(items, fmt.Sprintf(`{"metadata":{"atespace":"demo","name":%q}}`, n))
			}
			return []byte(`{"actors":[` + strings.Join(items, ",") + `]}`), nil
		case strings.HasPrefix(s, "kubectl-ate get"):
			return []byte("{}"), nil
		case strings.HasPrefix(s, "kubectl-ate create actor echo"):
			// Made, then failed, as a dropped connection would.
			made["echo"] = true
			return nil, errors.New("connection reset")
		case strings.HasPrefix(s, "kubectl-ate create actor other"):
			made["other"] = true
		}
		return nil, nil
	}
	u, out := testUp(t, repo(t), x)
	if err := u.demo(context.Background()); err != nil {
		t.Fatalf("demo: %v\n%s", err, out)
	}
	for re, n := range map[string]int{
		`^kubectl-ate create atespace demo$`:       1,
		`^kubectl-ate create actor-template -f -$`: 2,
		`^kubectl-ate create actor echo -a demo`:   1,
		`^kubectl-ate create actor other -a demo`:  1,
	} {
		if got := x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(x.calls, "\n"))
		}
	}
}
