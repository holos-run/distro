package main

import (
	"bytes"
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

// Which actors the wait reverts after a restart, which it names, and which
// it waits on. It reverts only the demo step's own actors, in the demo
// atespace, by the demo's names and each of the demo template of its name,
// when crashed or left reverting. It waits on the demo's actors recorded
// running from before the restart. It names every other crashed actor, and
// every other actor recorded running from before the restart.
func TestCrashedActors(t *testing.T) {
	restart := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	before, after := "2026-11-29T11:00:00Z", "2026-11-29T12:05:00.123456Z"
	actors, err := parseActors(actorsJSON(
		actorJSON("demo", "echo", "echo", actorCrashed, after),
		actorJSON("demo", "other", "other", actorReverting, after),
		// The newcomer's: in the demo atespace by another name, by a
		// demo name in another atespace, by a demo name of the other
		// demo template, by another name of a demo template, or by a
		// demo name of the demo's template but in another atespace.
		actorJSON("demo", "mine", "echo", actorCrashed, after),
		actorJSON("team", "echo", "echo", actorCrashed, after),
		actorJSON("demo", "echo", "demo/other", actorCrashed, after),
		actorJSON("demo", "echo2", "echo", actorCrashed, after),
		actorJSON("team", "other", "demo/other", actorCrashed, after),
		// Not crashed: left alone, or, recorded running from before the
		// restart, waited on when the demo's and named when not.
		actorJSON("team", "idle", "idle", "ACTOR_STATE_SUSPENDED", before),
		actorJSON("team", "fresh", "fresh", actorRunning, after),
		actorJSON("team", "stale", "stale", actorRunning, before),
		actorJSON("demo", "other", "other", actorRunning, before),
		actorJSON("team", "going", "going", actorReverting, after),
	))
	if err != nil {
		t.Fatal(err)
	}
	refs := func(as []ateActor) []string {
		var out []string
		for _, a := range as {
			out = append(out, a.ref()+" "+a.ActorTemplate.Atespace+"/"+a.ActorTemplate.Name)
		}
		return out
	}
	revert, name, stale := crashedActors(actors, restart)
	if got, want := refs(revert), []string{"demo/echo demo/echo", "demo/other demo/other"}; !slices.Equal(got, want) {
		t.Errorf("reverted %q, want %q", got, want)
	}
	if got, want := refs(name), []string{"demo/mine demo/echo", "team/echo team/echo", "demo/echo demo/other", "demo/echo2 demo/echo", "team/other demo/other", "team/stale team/stale"}; !slices.Equal(got, want) {
		t.Errorf("named %q, want %q", got, want)
	}
	if got, want := refs(stale), []string{"demo/other demo/other"}; !slices.Equal(got, want) {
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

// actorsLab is an up whose restart was at restart, with a hand step state
// past the repair, answering kubectl ate from handle.
func actorsLab(t *testing.T, handle func(s string) ([]byte, error)) (*up, *bytes.Buffer, *fakeExec, *handSteps) {
	t.Helper()
	x := &fakeExec{handle: func(c Cmd) ([]byte, error) { return handle(c.String()) }}
	u, out := testUp(t, repo(t), x)
	restart := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	return u, out, x, &handSteps{needMesh: true, mesh: true, needActors: true, restart: restartMark{Started: restart}}
}

func countCalls(t *testing.T, x *fakeExec, want map[string]int) {
	t.Helper()
	for re, n := range want {
		if got := x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(x.calls, "\n"))
		}
	}
}

func saysAll(t *testing.T, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("the step did not say %q:\n%s", w, text)
		}
	}
}

// restartActors waits for Substrate's API, reverts the demo's crashed
// actors with kubectl ate revert actor, names every other crashed actor once
// with a command that reverts it, reverts none of them, and waits on a demo
// actor recorded running from before the restart until Substrate crashes it.
func TestRestartActors(t *testing.T) {
	before, after := "2026-11-29T11:00:00Z", "2026-11-29T12:05:00Z"
	reads := 0
	u, out, x, hs := actorsLab(t, func(s string) ([]byte, error) {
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
	})
	ctx := context.Background()
	if done, err := u.restartActors(ctx, hs); done || err == nil || !strings.Contains(err.Error(), "Substrate's API") {
		t.Errorf("with the API down: done %v, err %v", done, err)
	}
	if p := hs.actorStep.pending(); !strings.Contains(p, "Substrate's API has not answered") {
		t.Errorf("pending with the API down: %q", p)
	}
	if done, err := u.restartActors(ctx, hs); done || err != nil {
		t.Errorf("with demo/other recorded running from before the restart: done %v, err %v", done, err)
	}
	if p := hs.actorStep.pending(); !strings.Contains(p, "waiting until 2026-11-29T12:10:00Z for Substrate to crash demo/other") {
		t.Errorf("pending with demo/other stale: %q", p)
	}
	if done, err := u.restartActors(ctx, hs); !done || err != nil {
		t.Errorf("with every actor settled: done %v, err %v", done, err)
	}
	countCalls(t, x, map[string]int{
		`^kubectl-ate revert actor echo -a demo$`:  1,
		`^kubectl-ate revert actor other -a demo$`: 1,
		`revert actor mine`:                        0,
		`revert`:                                   2,
	})
	text := out.String()
	saysAll(t, text,
		"reverted the demo's actor demo/echo, crashed by the restart (worker restarted while hosting the actor)",
		"waiting until 2026-11-29T12:10:00Z for Substrate to crash demo/other, recorded running from before the restart",
		"reverted the demo's actor demo/other",
		"actor team/mine is crashed by the restart (worker restarted while hosting the actor), and is not the demo's, so it is left as it is",
		"\n  kubectl-ate revert actor mine -a team --kubeconfig "+u.kubeconfig()+"\n",
	)
	if n := strings.Count(text, "actor team/mine is crashed"); n != 1 {
		t.Errorf("team/mine named %d times, want once:\n%s", n, text)
	}
	if strings.Contains(text, "no actor is crashed") {
		t.Errorf("said no actor crashed after reverting two:\n%s", text)
	}
}

// A crashed actor whose crash is from before the restart is not said to be
// crashed by it.
func TestActorWhy(t *testing.T) {
	restart := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	a, _ := parseActors(actorsJSON(actorJSON("demo", "echo", "echo", actorCrashed, "2026-11-29T12:05:00Z")))
	a[0].Status.Crash.CrashTime = restart.Add(-time.Hour)
	if got := a[0].why(restart); got != "crashed before the restart (worker restarted while hosting the actor)" {
		t.Errorf("why = %q", got)
	}
}

// A demo actor left reverting, as by a revert whose call timed out, is
// reverted again, and the step does not say no actor is crashed.
func TestRestartActorsRevertsAReverting(t *testing.T) {
	u, out, x, hs := actorsLab(t, func(s string) ([]byte, error) {
		if strings.HasPrefix(s, "kubectl-ate get actors") {
			return actorsJSON(actorJSON("demo", "echo", "echo", actorReverting, "2026-11-29T12:05:00Z")), nil
		}
		return nil, nil
	})
	if done, err := u.restartActors(context.Background(), hs); !done || err != nil {
		t.Errorf("done %v, err %v", done, err)
	}
	countCalls(t, x, map[string]int{`^kubectl-ate revert actor echo -a demo$`: 1})
	saysAll(t, out.String(), "reverted the demo's actor demo/echo, left reverting by a revert that did not finish")
	if strings.Contains(out.String(), "no actor is crashed") {
		t.Errorf("said no actor is crashed:\n%s", out)
	}
}

// A revert that fails is said with the command that does it by hand, does
// not stop the rest, and is tried revertTries times in all, after which the
// actor is named and the step is done.
func TestRestartActorsBoundsAFailingRevert(t *testing.T) {
	after := "2026-11-29T12:05:00Z"
	otherDone := false
	u, out, x, hs := actorsLab(t, func(s string) ([]byte, error) {
		switch {
		case strings.HasPrefix(s, "kubectl-ate get actors"):
			other := actorCrashed
			if otherDone {
				other = "ACTOR_STATE_SUSPENDED"
			}
			return actorsJSON(
				actorJSON("demo", "echo", "echo", actorCrashed, after),
				actorJSON("demo", "other", "other", other, after),
				actorJSON("team", "mine", "mine", actorCrashed, after),
			), nil
		case strings.HasPrefix(s, "kubectl-ate revert actor echo"):
			return nil, errors.New("rpc error: code = FailedPrecondition")
		case strings.HasPrefix(s, "kubectl-ate revert actor other"):
			otherDone = true
		}
		return nil, nil
	})
	ctx := context.Background()
	for i := 1; i <= revertTries; i++ {
		done, err := u.restartActors(ctx, hs)
		if err != nil || done != (i == revertTries) {
			t.Errorf("call %d: done %v, err %v", i, done, err)
		}
		if i == 1 && !strings.Contains(hs.actorStep.pending(), "reverting demo/echo again") {
			t.Errorf("pending after a failed revert: %q", hs.actorStep.pending())
		}
	}
	countCalls(t, x, map[string]int{
		`^kubectl-ate revert actor echo -a demo$`:  revertTries,
		`^kubectl-ate revert actor other -a demo$`: 1,
		`revert actor mine`:                        0,
	})
	saysAll(t, out.String(),
		"reverting the demo's actor demo/echo, crashed by the restart (worker restarted while hosting the actor): rpc error: code = FailedPrecondition; trying again (1 of 3); by hand:\n  kubectl-ate revert actor echo -a demo --kubeconfig ",
		"reverted the demo's actor demo/other",
		"actor team/mine is crashed by the restart",
		"actor demo/echo is crashed by the restart (worker restarted while hosting the actor), and its revert failed 3 times",
	)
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
	actorsPending := func() bool {
		return slices.ContainsFunc(hs.pending(), func(p string) bool {
			return strings.HasPrefix(p, "the demo's crashed actors reverted after the restart")
		})
	}
	if !actorsPending() {
		t.Errorf("pending %q lacks the actors", hs.pending())
	}
	u.handSteps(context.Background(), hs, map[string]app{})
	if !hs.actors || x.count(`^kubectl-ate get actors -A -o json$`) != 1 {
		t.Errorf("after the repair: done %v\n%s\n%s", hs.actors, strings.Join(x.calls, "\n"), out)
	}
	if !strings.Contains(out.String(), "no actor is crashed after the restart") {
		t.Errorf("did not say no actor is crashed:\n%s", out)
	}
	if actorsPending() {
		t.Errorf("pending %q still names the actors", hs.pending())
	}
}

// restartedLab is an up after a restart whose mesh is repaired and whose
// readers of Keycloak are fresh, on a ready cluster, answering kubectl ate
// from ate.
func restartedLab(t *testing.T, ate func(s string) ([]byte, error)) (*up, *bytes.Buffer, *fakeExec) {
	t.Helper()
	ready := readyCluster(t, func() error { return nil })
	var u *up
	x := &fakeExec{}
	x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.HasPrefix(s, "kubectl-ate "):
			return ate(s)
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
	at := time.Date(2026, 11, 29, 11, 0, 0, 0, time.UTC)
	repaired := at.Add(5 * time.Minute)
	if err := u.writeMark(restartMark{Started: at, Repaired: &repaired, Answered: &repaired}); err != nil {
		t.Fatal(err)
	}
	return u, out, x
}

// A wait after a restart whose Substrate API never answers ends at the
// timeout naming the actors, and does not record the restart done, so the
// next up tries again.
func TestWaitNamesTheActorsAtTheTimeout(t *testing.T) {
	u, out, _ := restartedLab(t, func(string) ([]byte, error) {
		return nil, errors.New("failed to connect to ate-api-server")
	})
	u.timeout = 5 * time.Minute
	err := u.wait(context.Background())
	if err == nil || !strings.Contains(err.Error(), "these are not done (see above): the demo's crashed actors reverted after the restart: Substrate's API has not answered; run "+u.upCommand()+" again") {
		t.Fatalf("wait = %v, want a failure naming the actors\n%s", err, out)
	}
	if !strings.Contains(out.String(), "Substrate's actors after the restart: waiting for Substrate's API") {
		t.Errorf("the wait did not say why it waited:\n%s", out)
	}
	if m, _ := u.readMark(); m == nil {
		t.Errorf("the restart mark is gone after a wait that did not end")
	}
}

// A demo actor and a newcomer's that stay recorded running from before the
// restart for ever, as on a worker the restart did not touch or one that
// never comes back, do not hold the wait up: the newcomer's is named at
// once, the demo's is reverted staleGrace after the first read, and the
// wait ends.
func TestWaitBoundsAStaleActor(t *testing.T) {
	var firstRead time.Time
	var u *up
	u, out, x := restartedLab(t, func(s string) ([]byte, error) {
		switch {
		case strings.HasPrefix(s, "kubectl-ate get actors"):
			if firstRead.IsZero() {
				firstRead = u.now()
			}
			return actorsJSON(
				actorJSON("demo", "echo", "echo", actorRunning, "2026-11-29T10:00:00Z"),
				actorJSON("team", "mine", "mine", actorRunning, "2026-11-29T10:00:00Z"),
			), nil
		case strings.HasPrefix(s, "kubectl-ate revert actor echo"):
			if d := u.now().Sub(firstRead); d < staleGrace {
				t.Errorf("reverted demo/echo %s after the first read, before staleGrace", d)
			}
		}
		return nil, nil
	})
	u.timeout = time.Hour
	if err := u.wait(context.Background()); err != nil {
		t.Fatalf("wait: %v\n%s", err, out)
	}
	if d := u.now().Sub(firstRead); d > staleGrace+time.Minute {
		t.Errorf("the wait ended %s after the first read", d)
	}
	countCalls(t, x, map[string]int{
		`^kubectl-ate revert actor echo -a demo$`: 1,
		`revert actor mine`:                       0,
	})
	saysAll(t, out.String(),
		"actor team/mine is recorded running from before the restart, whose sandbox went with it, and is not the demo's, so it is left as it is; revert it",
		"for Substrate to crash demo/echo, recorded running from before the restart; then they are reverted as they are",
		"reverted the demo's actor demo/echo, recorded running from before the restart",
	)
	if m, _ := u.readMark(); m != nil {
		t.Errorf("the restart mark is still there")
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
	// The ending's exports, sourced, put the clone's tools first on PATH
	// and name the cluster's credentials.
	if got, want := run(u.exports()+`command -v talosvm; echo "$KUBECONFIG"; echo "$TALOSCONFIG"`), filepath.Join(bin, "talosvm")+"\n"+u.kubeconfig()+"\n"+u.talosconfig()+"\n"; got != want {
		t.Errorf("exports: %q, want %q", got, want)
	}
	// Without HOLOS_TALOS_DIR, talosvm's default is up's, and the root
	// command sets none.
	getenv := u.getenv
	u.getenv = func(k string) string {
		if k == "HOLOS_TALOS_DIR" {
			return ""
		}
		return getenv(k)
	}
	if cmd := u.rootCommand(); strings.Contains(cmd, "HOLOS_TALOS_DIR") {
		t.Errorf("root without HOLOS_TALOS_DIR: %s", cmd)
	} else if got, want := run(cmd), "talosvm root -cluster tidepool in \n"; got != want {
		t.Errorf("root without HOLOS_TALOS_DIR: %q, want %q", got, want)
	}
	quoted := `'` + clone[:strings.Index(clone, "'")] + `'\''s clone/tidepool.sh'`
	if got, want := u.upCommand(), quoted+" up"; got != want {
		t.Errorf("up: %q, want %q", got, want)
	}
	if got, want := u.downCommand(), quoted+" down"; got != want {
		t.Errorf("down: %q, want %q", got, want)
	}
}
