package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Substrate's actor states, as kubectl ate's JSON names them (ActorState in
// the fork's api/ateapi/v1/ateapi.proto at the pin).
const (
	actorCrashed   = "ACTOR_STATE_CRASHED"
	actorRunning   = "ACTOR_STATE_RUNNING"
	actorReverting = "ACTOR_STATE_REVERTING"
)

const (
	// ateCallTimeout bounds one kubectl ate call of the wait, which
	// port-forwards to Substrate's API, so a call that hangs does not hold
	// the wait up.
	ateCallTimeout = time.Minute
	// staleGrace is how long, from the first read of the actors, the step
	// waits for Substrate to crash a demo actor still recorded running from
	// before the restart, before it reverts it as it is. A worker that never
	// comes back, or one the restart did not touch, would otherwise hold
	// the wait up until its timeout.
	staleGrace = 10 * time.Minute
	// revertTries is how many reverts of one actor fail before the step
	// names the actor and goes on without it.
	revertTries = 3
)

// actorStep is the state of the hand step for Substrate's actors after a
// restart.
type actorStep struct {
	// read is when Substrate's API first answered with the actors.
	read time.Time
	// reverted, named and failed are by namespace/name: the demo's actors
	// reverted, the actors named for the person, and how many reverts of
	// each actor failed.
	reverted, named map[string]bool
	failed          map[string]int
	// waiting is what the step waits on, for the wait's pending list.
	waiting string
	said    said
}

func (s *actorStep) init() {
	if s.reverted == nil {
		s.reverted, s.named, s.failed = map[string]bool{}, map[string]bool{}, map[string]int{}
	}
}

// pending is what the step waits on, for the wait's list of hand steps not
// done.
func (s *actorStep) pending() string {
	if s.read.IsZero() {
		return "the demo's crashed actors reverted after the restart: Substrate's API has not answered"
	}
	return "the demo's crashed actors reverted after the restart: " + s.waiting
}

// ateActor is what the wait reads of an actor in kubectl ate get actors -o
// json, Substrate's ListActorsResponse as protojson writes it.
type ateActor struct {
	Metadata struct {
		Atespace   string    `json:"atespace"`
		Name       string    `json:"name"`
		UpdateTime time.Time `json:"updateTime"`
	} `json:"metadata"`
	ActorTemplate struct {
		Atespace string `json:"atespace"`
		Name     string `json:"name"`
	} `json:"actorTemplate"`
	Status struct {
		State string `json:"state"`
		Crash struct {
			Message   string    `json:"message"`
			CrashTime time.Time `json:"crashTime"`
		} `json:"crash"`
	} `json:"status"`
}

func (a ateActor) ref() string { return a.Metadata.Atespace + "/" + a.Metadata.Name }

// demo reports whether the actor is one of those the demo step makes: in
// the demo atespace, with one of the demo's names, and of the demo template
// of the same name, as the demo step creates each. Any other actor, one of
// the newcomer's, is never reverted. An actor the newcomer made again
// in the demo's place, by the same name of the same template, is the demo's.
func (a ateActor) demo() bool {
	m := a.Metadata
	return m.Atespace == demoAtespace && slices.Contains(demoActors, m.Name) &&
		a.ActorTemplate.Atespace == demoAtespace && a.ActorTemplate.Name == m.Name
}

// staleSince reports whether the actor is recorded running and has not
// changed since restart: its sandbox went with the restart, and Substrate
// crashes it once it sees its worker restarted.
func (a ateActor) staleSince(restart time.Time) bool {
	return a.Status.State == actorRunning && a.Metadata.UpdateTime.Before(restart)
}

func parseActors(data []byte) ([]ateActor, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var list struct {
		Actors []ateActor `json:"actors"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list.Actors, nil
}

// crashedActors sorts the actors after a restart, at restart: the demo's
// actors to revert, those crashed and those left reverting by a revert that
// did not finish, which a revert takes up again; every other crashed actor,
// and every other actor still recorded running from before the restart,
// which the step names; and the demo's actors still recorded running from
// before the restart, which it waits on for a while.
func crashedActors(actors []ateActor, restart time.Time) (revert, name, stale []ateActor) {
	for _, a := range actors {
		state := a.Status.State
		switch {
		case a.demo() && (state == actorCrashed || state == actorReverting):
			revert = append(revert, a)
		case a.demo() && a.staleSince(restart):
			stale = append(stale, a)
		case state == actorCrashed, a.staleSince(restart):
			name = append(name, a)
		}
	}
	return revert, name, stale
}

// revertCommand is the command that reverts the actor, as the person runs
// it, from any directory: the clone's kubectl ate, by its path, on the
// cluster's kubeconfig.
func (u *up) revertCommand(a ateActor) string {
	return fmt.Sprintf("%s revert actor %s -a %s --kubeconfig %s",
		shellQuote(u.kubectlATE), shellQuote(a.Metadata.Name), shellQuote(a.Metadata.Atespace), shellQuote(u.kubeconfig()))
}

// why says why the step reverts or names the actor.
func (a ateActor) why(restart time.Time) string {
	switch {
	case a.Status.State == actorReverting:
		return "left reverting by a revert that did not finish"
	case a.Status.State == actorRunning:
		return "recorded running from before the restart, whose sandbox went with it"
	case !a.Status.Crash.CrashTime.IsZero() && a.Status.Crash.CrashTime.Before(restart):
		return fmt.Sprintf("crashed before the restart (%s)", a.Status.Crash.Message)
	case a.Status.Crash.CrashTime.IsZero():
		return fmt.Sprintf("crashed (%s)", a.Status.Crash.Message)
	}
	return fmt.Sprintf("crashed by the restart (%s)", a.Status.Crash.Message)
}

// restartActors is the hand step after a restart for Substrate's actors.
// An actor that was running when the machines stopped comes back
// ACTOR_STATE_CRASHED ("worker restarted while hosting the actor") and
// answers nothing until it is reverted to its snapshot, after which a
// request wakes it. Once the mesh is repaired and Substrate's API answers,
// it reads the actors of every atespace, reverts the demo's own crashed
// actors, so the demo answers again, and names every other crashed actor
// with the command that reverts it, reverting none of the newcomer's. A
// demo actor still recorded running from before the restart is waited on
// for staleGrace from the first read, then reverted as it is; a newcomer's
// is named. A revert that keeps failing is named after revertTries. It
// reports whether it is done.
func (u *up) restartActors(ctx context.Context, hs *handSteps) (bool, error) {
	st := &hs.actorStep
	st.init()
	ate := func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, ateCallTimeout)
		defer cancel()
		return u.x.Output(ctx, Cmd{Name: u.kubectlATE, Args: args})
	}
	out, err := ate("get", "actors", "-A", "-o", "json")
	if err != nil {
		return false, fmt.Errorf("waiting for Substrate's API: %w", err)
	}
	actors, err := parseActors(out)
	if err != nil {
		return false, fmt.Errorf("kubectl ate get actors: %w", err)
	}
	now := u.now()
	if st.read.IsZero() {
		st.read = now
	}
	restart := hs.restart.Started
	revert, name, stale := crashedActors(actors, restart)
	graceOver := now.Sub(st.read) >= staleGrace
	if graceOver {
		revert, stale = append(revert, stale...), nil
	}
	nameOnce := func(a ateActor, what string) {
		if st.named[a.ref()] {
			return
		}
		st.named[a.ref()] = true
		u.logf("actor %s is %s, %s; revert it to its snapshot, and the next request wakes it, with:\n  %s", a.ref(), a.why(restart), what, u.revertCommand(a))
	}
	var retry []string
	for _, a := range revert {
		ref := a.ref()
		if st.failed[ref] >= revertTries {
			continue
		}
		if _, err := ate("revert", "actor", a.Metadata.Name, "-a", a.Metadata.Atespace); err != nil {
			st.failed[ref]++
			if st.failed[ref] < revertTries {
				retry = append(retry, ref)
				u.logf("reverting the demo's actor %s, %s: %v; trying again (%d of %d); by hand:\n  %s", ref, a.why(restart), err, st.failed[ref], revertTries, u.revertCommand(a))
				continue
			}
			nameOnce(a, fmt.Sprintf("and its revert failed %d times, the last with %v, so the wait goes on without it", revertTries, err))
			continue
		}
		st.reverted[ref] = true
		u.logf("reverted the demo's actor %s, %s: it answers again, woken by the next request", ref, a.why(restart))
	}
	for _, a := range name {
		nameOnce(a, "and is not the demo's, so it is left as it is")
	}
	var waiting []string
	for _, a := range stale {
		waiting = append(waiting, a.ref())
	}
	switch {
	case len(waiting) > 0:
		st.waiting = fmt.Sprintf("waiting until %s for Substrate to crash %s, recorded running from before the restart", st.read.Add(staleGrace).UTC().Format(time.RFC3339), strings.Join(waiting, " and "))
		u.say(&st.said, "%s; then they are reverted as they are", st.waiting)
		return false, nil
	case len(retry) > 0:
		st.waiting = "reverting " + strings.Join(retry, " and ") + " again"
		return false, nil
	}
	if len(st.reverted) == 0 && len(st.named) == 0 {
		u.logf("Substrate's API answers, and no actor is crashed after the restart")
	}
	return true, nil
}
