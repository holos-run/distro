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
// the submodule's api/ateapi/v1/ateapi.proto).
const (
	actorCrashed = "ACTOR_STATE_CRASHED"
	actorRunning = "ACTOR_STATE_RUNNING"
)

// ateCallTimeout bounds one kubectl ate call of the wait, which port-forwards
// to Substrate's API, so a call that hangs does not hold the wait up.
const ateCallTimeout = time.Minute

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
			Message string `json:"message"`
		} `json:"crash"`
	} `json:"status"`
}

func (a ateActor) ref() string { return a.Metadata.Atespace + "/" + a.Metadata.Name }

// demo reports whether the actor is one of those the demo step makes: in
// the demo atespace, with one of the demo's names, and of the demo template
// of the same name, as the demo step creates each. Any other actor, one of
// the newcomer's, is never reverted.
func (a ateActor) demo() bool {
	m := a.Metadata
	return m.Atespace == demoAtespace && slices.Contains(demoActors, m.Name) &&
		a.ActorTemplate.Atespace == demoAtespace && a.ActorTemplate.Name == m.Name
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
// crashed actors, which the wait reverts; every other crashed actor, which it
// names; and those still recorded running from before the restart, whose
// sandboxes went with it and which Substrate crashes once it sees their
// worker restarted.
func crashedActors(actors []ateActor, restart time.Time) (revert, name, stale []ateActor) {
	for _, a := range actors {
		switch {
		case a.Status.State == actorCrashed && a.demo():
			revert = append(revert, a)
		case a.Status.State == actorCrashed:
			name = append(name, a)
		case a.Status.State == actorRunning && a.Metadata.UpdateTime.Before(restart):
			stale = append(stale, a)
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

// restartActors is the hand step after a restart for Substrate's actors.
// An actor that was running when the machines stopped comes back
// ACTOR_STATE_CRASHED ("worker restarted while hosting the actor") and
// answers nothing until it is reverted to its snapshot, after which a
// request wakes it. Once the mesh is repaired and Substrate's API answers,
// it reads the actors of every atespace, reverts the demo's own crashed
// actors, so the demo answers again, and names every other crashed actor
// with the command that reverts it, reverting none of the newcomer's. It
// reports whether it is done: no actor is still recorded running from
// before the restart.
func (u *up) restartActors(ctx context.Context, hs *handSteps) (bool, error) {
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
	revert, name, stale := crashedActors(actors, hs.restart.Started)
	for _, a := range revert {
		if _, err := ate("revert", "actor", a.Metadata.Name, "-a", a.Metadata.Atespace); err != nil {
			return false, err
		}
		hs.reverted++
		u.logf("reverted the demo's actor %s, crashed by the restart (%s): it answers again, woken by the next request", a.ref(), a.Status.Crash.Message)
	}
	if hs.named == nil {
		hs.named = map[string]bool{}
	}
	for _, a := range name {
		if hs.named[a.ref()] {
			continue
		}
		hs.named[a.ref()] = true
		u.logf("actor %s is crashed (%s), and is not the demo's, so it is left as it is; revert it to its snapshot, and the next request wakes it, with:\n  %s", a.ref(), a.Status.Crash.Message, u.revertCommand(a))
	}
	if len(stale) > 0 {
		var refs []string
		for _, a := range stale {
			refs = append(refs, a.ref())
		}
		u.say(&hs.actorsSaid, "waiting for Substrate to see that the workers of %s restarted: they are recorded running from before the restart", strings.Join(refs, " and "))
		return false, nil
	}
	if hs.reverted == 0 && len(hs.named) == 0 {
		u.logf("Substrate's API answers, and no actor is crashed after the restart")
	}
	return true, nil
}
