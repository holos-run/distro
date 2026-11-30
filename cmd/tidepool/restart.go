package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The restart's state, in the state directory.
const (
	// restartedFile marks a cluster whose machines started since the last
	// up that ended, until a wait ends with the mesh repaired.
	restartedFile = "restarted"
	// upDoneFile holds when the last wait ended with every Application
	// Synced and Healthy. A machine that started after it was restarted,
	// whoever started it: up, talosvm create, docker start or Docker's
	// live restore.
	upDoneFile = "up-completed"
)

// restartMark is restartedFile's content: when the last machine started,
// and when the wait made the ambient pods again, once it has.
type restartMark struct {
	Started  time.Time  `json:"started"`
	Repaired *time.Time `json:"repaired,omitempty"`
}

func (u *up) readMark() (*restartMark, error) {
	data, err := os.ReadFile(filepath.Join(u.stateDir, restartedFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m restartMark
	if err := json.Unmarshal(data, &m); err != nil {
		// A mark from before it held JSON: a restart with no time.
		return &restartMark{}, nil
	}
	return &m, nil
}

func (u *up) writeMark(m restartMark) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(u.stateDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(u.stateDir, restartedFile), append(data, '\n'), 0o600)
}

// readUpDone is when the last wait ended, or the zero time.
func (u *up) readUpDone() time.Time {
	data, err := os.ReadFile(filepath.Join(u.stateDir, upDoneFile))
	if err != nil {
		return time.Time{}
	}
	t, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(string(data)))
	return t
}

// finishWait records that the wait ended with everything done: the restart,
// if there was one, is behind the cluster, and any machine that starts from
// now on is a new restart.
func (u *up) finishWait() error {
	if err := os.Remove(filepath.Join(u.stateDir, restartedFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(u.stateDir); err != nil {
		return nil
	}
	return os.WriteFile(filepath.Join(u.stateDir, upDoneFile), []byte(u.now().UTC().Format(time.RFC3339Nano)+"\n"), 0o600)
}

// detectRestart marks the cluster restarted when one of its machines
// started after the last wait that ended, which is so after a reboot or a
// restart of Docker whoever started the containers again, and after a
// docker restart of one of them. It reads each container's start from
// Docker. A cluster whose first wait has not ended yet has nothing to
// compare with, and its pods are new anyway.
func (u *up) detectRestart(ctx context.Context, names []string) error {
	done := u.readUpDone()
	if done.IsZero() || len(names) == 0 {
		return nil
	}
	out, err := u.output(ctx, Cmd{Name: "docker", Args: append([]string{"inspect", "--format", "{{.Name}} {{.State.StartedAt}}"}, names...)})
	if err != nil {
		return fmt.Errorf("when the machines started: %w", err)
	}
	var newest time.Time
	var after []string
	for _, line := range strings.Split(out, "\n") {
		name, at, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, at)
		if err != nil || !t.After(done) {
			continue
		}
		after = append(after, strings.TrimPrefix(name, "/"))
		if t.After(newest) {
			newest = t
		}
	}
	if len(after) == 0 {
		return nil
	}
	m, err := u.readMark()
	if err != nil {
		return err
	}
	if m != nil && !newest.After(m.Started) {
		return nil
	}
	slices.Sort(after)
	u.logf("%s started at %s, after the last up ended: a restart; the wait makes the ambient pods again", strings.Join(after, " and "), newest.UTC().Format(time.RFC3339))
	return u.writeMark(restartMark{Started: newest})
}
