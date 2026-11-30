package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// actorJSON is an actor as kubectl ate get actors -o json prints it, with
// the template ref the demo step gives it: <atespace>/<template>.
func actorJSON(atespace, name, template, state, updated string) string {
	tns, tname, ok := strings.Cut(template, "/")
	if !ok {
		tns, tname = atespace, template
	}
	crash := ""
	if state == actorCrashed {
		crash = `,"crash":{"message":"worker restarted while hosting the actor","crashTime":"2026-11-29T12:01:00Z"}`
	}
	return fmt.Sprintf(`{"metadata":{"atespace":%q,"name":%q,"uid":"u-%s","version":"7","createTime":"2026-11-28T09:00:00Z","updateTime":%q},"actorTemplate":{"atespace":%q,"name":%q},"status":{"state":%q%s}}`,
		atespace, name, name, updated, tns, tname, state, crash)
}

func actorsJSON(actors ...string) []byte {
	return []byte("{\n  \"actors\": [" + strings.Join(actors, ",") + "]\n}\n")
}

// Which actors the wait reverts after a restart and which it names: only the
// demo step's own, in the demo atespace, by the demo's names and of the
// demo's templates, and only when crashed. Every other crashed actor is
// named, and one recorded running from before the restart is waited on.
func TestCrashedActors(t *testing.T) {
	restart := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	before, after := "2026-11-29T11:00:00Z", "2026-11-29T12:05:00.123456Z"
	actors, err := parseActors(actorsJSON(
		actorJSON("demo", "echo", "echo", actorCrashed, after),
		actorJSON("demo", "other", "other", actorCrashed, after),
		// The newcomer's: in the demo atespace by another name, by a
		// demo name in another atespace, by a demo name of another
		// template, or of the demo's template in another atespace.
		actorJSON("demo", "mine", "echo", actorCrashed, after),
		actorJSON("team", "echo", "echo", actorCrashed, after),
		actorJSON("demo", "echo2", "echo", actorCrashed, after),
		actorJSON("team", "other", "demo/other", actorCrashed, after),
		// Not crashed: left alone, or waited on while recorded running
		// from before the restart.
		actorJSON("team", "idle", "idle", "ACTOR_STATE_SUSPENDED", before),
		actorJSON("team", "fresh", "fresh", actorRunning, after),
		actorJSON("team", "stale", "stale", actorRunning, before),
	))
	if err != nil {
		t.Fatal(err)
	}
	refs := func(as []ateActor) []string {
		var out []string
		for _, a := range as {
			out = append(out, a.ref())
		}
		return out
	}
	revert, name, stale := crashedActors(actors, restart)
	if got, want := refs(revert), []string{"demo/echo", "demo/other"}; !slices.Equal(got, want) {
		t.Errorf("reverted %q, want %q", got, want)
	}
	if got, want := refs(name), []string{"demo/mine", "team/echo", "demo/echo2", "team/other"}; !slices.Equal(got, want) {
		t.Errorf("named %q, want %q", got, want)
	}
	if got, want := refs(stale), []string{"team/stale"}; !slices.Equal(got, want) {
		t.Errorf("waited on %q, want %q", got, want)
	}

	// A demo actor made of a template the newcomer put in its place in
	// another atespace is theirs.
	a, _ := parseActors(actorsJSON(actorJSON("demo", "echo", "team/echo", actorCrashed, after)))
	if revert, name, _ := crashedActors(a, restart); len(revert) != 0 || len(name) != 1 {
		t.Errorf("demo/echo of team/echo: reverted %q, named %q", refs(revert), refs(name))
	}
	if a, err := parseActors(nil); err != nil || a != nil {
		t.Errorf("no output: %v, %v", a, err)
	}
}

// restartActors waits for Substrate's API, reverts the demo's crashed
// actors with kubectl ate revert actor, names every other crashed actor once
// with a command that reverts it, reverts none of them, and is done only
// once no actor is recorded running from before the restart.
func TestRestartActors(t *testing.T) {
	restart := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	before, after := "2026-11-29T11:00:00Z", "2026-11-29T12:05:00Z"
	reads := 0
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case s == "kubectl-ate get actors -A -o json":
			reads++
			switch reads {
			case 1:
				return nil, errors.New("failed to connect to ate-api-server: port-forward: connection refused")
			case 2:
				return actorsJSON(
					actorJSON("demo", "echo", "echo", actorCrashed, after),
					actorJSON("demo", "other", "other", actorRunning, before),
					actorJSON("team", "mine", "mine", actorCrashed, after),
				), nil
			}
			return actorsJSON(
				actorJSON("demo", "echo", "echo", "ACTOR_STATE_SUSPENDED", after),
				actorJSON("demo", "other", "other", actorCrashed, after),
				actorJSON("team", "mine", "mine", actorCrashed, after),
			), nil
		case strings.HasPrefix(s, "kubectl-ate revert actor"):
			return []byte("ATESPACE NAME ...\n"), nil
		}
		t.Errorf("unexpected %s", s)
		return nil, nil
	}
	u, out := testUp(t, repo(t), x)
	hs := &handSteps{needMesh: true, mesh: true, needActors: true, restart: restartMark{Started: restart}}
	ctx := context.Background()
	if done, err := u.restartActors(ctx, hs); done || err == nil || !strings.Contains(err.Error(), "Substrate's API") {
		t.Errorf("with the API down: done %v, err %v", done, err)
	}
	if done, err := u.restartActors(ctx, hs); done || err != nil {
		t.Errorf("with demo/other recorded running from before the restart: done %v, err %v", done, err)
	}
	if done, err := u.restartActors(ctx, hs); !done || err != nil {
		t.Errorf("with every actor settled: done %v, err %v", done, err)
	}
	for re, n := range map[string]int{
		`^kubectl-ate revert actor echo -a demo$`:  1,
		`^kubectl-ate revert actor other -a demo$`: 1,
		`revert actor mine`:                        0,
		`revert`:                                   2,
	} {
		if got := x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(x.calls, "\n"))
		}
	}
	text := out.String()
	for _, want := range []string{
		"reverted the demo's actor demo/echo, crashed by the restart (worker restarted while hosting the actor)",
		"waiting for Substrate to see that the workers of demo/other restarted",
		"reverted the demo's actor demo/other",
		"actor team/mine is crashed (worker restarted while hosting the actor), and is not the demo's, so it is left as it is",
		"\n  kubectl-ate revert actor mine -a team --kubeconfig " + u.kubeconfig() + "\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the step did not say %q:\n%s", want, text)
		}
	}
	if n := strings.Count(text, "actor team/mine is crashed"); n != 1 {
		t.Errorf("team/mine named %d times, want once:\n%s", n, text)
	}
	if strings.Contains(text, "no actor is crashed") {
		t.Errorf("said no actor crashed after reverting two:\n%s", text)
	}
}

// The actors step waits for the mesh's repair, and is a hand step the wait
// names while it is undone.
func TestActorsHandStep(t *testing.T) {
	x := &fakeExec{}
	u, out := testUp(t, repo(t), x)
	hs := &handSteps{needMesh: true, needActors: true, keys: true, synced: map[string]time.Time{}}
	u.handSteps(context.Background(), hs, map[string]app{})
	if n := x.count(`^kubectl-ate`); n != 0 {
		t.Errorf("read the actors before the repair:\n%s", strings.Join(x.calls, "\n"))
	}
	hs.mesh = true
	if p := hs.pending(); !slices.Contains(p, "the demo's crashed actors reverted after the restart, once Substrate's API answers") {
		t.Errorf("pending %q lacks the actors", p)
	}
	u.handSteps(context.Background(), hs, map[string]app{})
	if !hs.actors || x.count(`^kubectl-ate get actors -A -o json$`) != 1 {
		t.Errorf("after the repair: done %v\n%s\n%s", hs.actors, strings.Join(x.calls, "\n"), out)
	}
	if !strings.Contains(out.String(), "no actor is crashed after the restart") {
		t.Errorf("did not say no actor is crashed:\n%s", out)
	}
	if p := hs.pending(); slices.Contains(p, "the demo's crashed actors reverted after the restart, once Substrate's API answers") {
		t.Errorf("pending %q still names the actors", p)
	}
}

// A wait after a restart whose Substrate API never answers ends at the
// timeout naming the actors, and does not record the restart done, so the
// next up tries again.
func TestWaitNamesTheActorsAtTheTimeout(t *testing.T) {
	ready := readyCluster(t, func() error { return nil })
	var u *up
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.HasPrefix(s, "kubectl-ate get actors"):
			return nil, errors.New("failed to connect to ate-api-server")
		case strings.Contains(s, "-n istio-system get pods -l app=istiod -o json"):
			return []byte(`{"items":[{"status":{"containerStatuses":[{"state":{"running":{"startedAt":"2027-01-01T00:00:00Z"}}}]}}]}`), nil
		case strings.Contains(s, "get backends.authenticator.holos.run -A -o json"):
			return []byte(`{"items":[{"metadata":{"name":"kubernetes","namespace":"seabank-authenticator"},"status":{"conditions":[{"type":"Ready","status":"True","lastTransitionTime":"2027-01-01T00:00:00Z"}]}}]}`), nil
		case strings.Contains(s, "get applications.argoproj.io -o json"):
			out, err := ready.handle(c)
			return []byte(strings.ReplaceAll(string(out), `"status":{"sync"`, `"status":{"reconciledAt":"`+u.now().Format(time.RFC3339)+`","sync"`)), err
		}
		return ready.handle(c)
	}
	u, out := testUp(t, repo(t), x)
	u.timeout = 5 * time.Minute
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	repaired := at.Add(5 * time.Minute)
	if err := u.writeMark(restartMark{Started: at, Repaired: &repaired, Answered: &repaired}); err != nil {
		t.Fatal(err)
	}
	err := u.wait(context.Background())
	if err == nil || !strings.Contains(err.Error(), "the demo's crashed actors reverted after the restart") {
		t.Fatalf("wait = %v, want a failure naming the actors\n%s", err, out)
	}
	if !strings.Contains(out.String(), "Substrate's actors after the restart: waiting for Substrate's API") {
		t.Errorf("the wait did not say why it waited:\n%s", out)
	}
	if m, _ := u.readMark(); m == nil {
		t.Errorf("the restart mark is gone after a wait that did not end")
	}
}

// The commands the ending and down print run as printed from another
// directory, the home directory, with nothing of the clone's on PATH, and
// with a clone whose path needs quoting: talosvm root in the clone, with
// the clone's kubectl first on PATH and up's state directory; talosvm
// untrust and kubectl ate revert by their paths.
func TestPrintedCommandsRunAnywhere(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	u, _ := testUp(t, repo(t), &fakeExec{})
	clone := filepath.Join(t.TempDir(), "Jo's clone")
	u.repo, u.bin = clone, filepath.Join(clone, ".tools", "bin")
	u.kubectlATE = filepath.Join(u.bin, "kubectl-ate-e54c359")
	write(t, filepath.Join(clone, "providers", "talos", "clusters", "tidepool", "talosvm.json"), "{}\n")
	// The fakes stand for the tools: talosvm root, as talosvm does, finds
	// the cluster's config from the working directory and needs kubectl on
	// PATH.
	bin := u.bin
	script := func(name, body string) {
		t.Helper()
		write(t, filepath.Join(bin, name), "#!/bin/sh\n"+body)
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script("talosvm", `case $1 in
root)
  [ -f providers/talos/clusters/tidepool/talosvm.json ] || { echo "cannot find providers/talos/clusters/tidepool/talosvm.json: run from the repository" >&2; exit 1; }
  command -v kubectl >/dev/null || { echo "kubectl: not found" >&2; exit 1; } ;;
esac
echo "talosvm $* in $HOLOS_TALOS_DIR"
`)
	script("kubectl", `echo "kubectl $*" >&2; printf cHc=`)
	script("kubectl-ate-e54c359", `echo "kubectl-ate $*"`)
	home := t.TempDir()
	run := func(cmd string) string {
		t.Helper()
		c := exec.Command(sh, "-c", cmd)
		c.Dir, c.Env = home, []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
		out, err := c.CombinedOutput()
		if err != nil {
			t.Errorf("%s from %s: %v\n%s", cmd, home, err, out)
		}
		return string(out)
	}
	if got, want := run(u.rootCommand()), "talosvm root -cluster tidepool in "+filepath.Dir(u.stateDir)+"\n"; got != want {
		t.Errorf("root: %q, want %q", got, want)
	}
	if got, want := run(u.untrustCommand([]string{"AA:BB", "CC:DD"})), "talosvm untrust -cluster tidepool -sha256 AA:BB,CC:DD in \n"; got != want {
		t.Errorf("untrust: %q, want %q", got, want)
	}
	if got, want := run(u.passwordCommand("keycloak", "seabank-user-admin")), "kubectl --kubeconfig "+u.kubeconfig()+" -n keycloak get secret seabank-user-admin -o jsonpath={.data.password}\npw\n"; got != want {
		t.Errorf("password: %q, want %q", got, want)
	}
	var a ateActor
	a.Metadata.Atespace, a.Metadata.Name = "team", "my actor"
	if got, want := run(u.revertCommand(a)), "kubectl-ate revert actor my actor -a team --kubeconfig "+u.kubeconfig()+"\n"; got != want {
		t.Errorf("revert: %q, want %q", got, want)
	}
	if got, want := u.upCommand(), `'`+clone[:strings.Index(clone, "'")]+`'\''s clone/tidepool.sh' up`; got != want {
		t.Errorf("up: %q, want %q", got, want)
	}
}
