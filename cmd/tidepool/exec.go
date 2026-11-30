package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// Cmd is one program to run: in Dir, the repository's root when empty, with
// Stdin when set.
type Cmd struct {
	Dir string
	// Env is set over the environment the program would otherwise get.
	Env   []string
	Name  string
	Args  []string
	Stdin io.Reader
}

func (c Cmd) String() string { return strings.Join(append([]string{c.Name}, c.Args...), " ") }

// Exec runs programs. Run shows what the program writes, as at the shell;
// Output returns what it writes to its standard output, and an error that
// carries its standard error. Tests replace it.
type Exec interface {
	Run(ctx context.Context, c Cmd) error
	Output(ctx context.Context, c Cmd) ([]byte, error)
}

// osExec runs programs with the environment env, which sets the cluster's
// KUBECONFIG and TALOSCONFIG and puts .tools/bin first on PATH, over the
// process's own.
type osExec struct {
	dir      string
	env      []string
	out, err io.Writer
}

func (x osExec) cmd(ctx context.Context, c Cmd) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	if cmd.Dir == "" {
		cmd.Dir = x.dir
	}
	cmd.Env = append(append(os.Environ(), x.env...), c.Env...)
	cmd.Stdin = c.Stdin
	return cmd
}

func (x osExec) Run(ctx context.Context, c Cmd) error {
	cmd := x.cmd(ctx, c)
	cmd.Stdout, cmd.Stderr = x.out, x.err
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", c, err)
	}
	return nil
}

func (x osExec) Output(ctx context.Context, c Cmd) ([]byte, error) {
	cmd := x.cmd(ctx, c)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return out, fmt.Errorf("%s: %w: %s", c, err, msg)
		}
		return out, fmt.Errorf("%s: %w", c, err)
	}
	return out, nil
}

// shellQuote quotes s for a POSIX shell, leaving a plain word, such as most
// paths, as it is, so a printed command reads plainly and runs as printed.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r == '-' || r == '_' || r == '.' || r == '/' || r == '=' || r == ':' || r == ',' ||
			'0' <= r && r <= '9' || 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z')
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
