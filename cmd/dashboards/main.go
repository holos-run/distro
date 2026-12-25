// Command dashboards writes the dashboards that come with the capability
// telemetry. It writes holos/dashboards/<name>.json, the spec of a
// PersesDashboard, from the CUE in dashboards/. go generate runs it, from the
// directive in holos/generate.go:
//
//	go generate ./...
//
// dashboards/ is a CUE module of its own, since it imports Perses' library, and
// the packages of holos/ do not have to load it. The files are committed, and
// CI fails when go generate changes them.
//
// It finds the repository's root from its working directory, upward, as the
// directory whose go.mod is module go.holos.run/distro.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

// module is the distro's module path, which marks the repository's root.
const module = "go.holos.run/distro"

// names are the dashboards, each a field of the package in dashboards/.
var names = []string{"app", "project", "platform"}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "dashboards: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := findRoot(wd)
	if err != nil {
		return err
	}
	// Export every dashboard before writing any, so an error leaves the files
	// as they were.
	files := map[string][]byte{}
	for _, name := range names {
		if files[name], err = export(ctx, root, name); err != nil {
			return err
		}
	}
	dir := filepath.Join(root, "holos", "dashboards")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), files[name], 0o644); err != nil {
			return err
		}
	}
	fmt.Fprintf(out, "dashboards: wrote %d dashboards in holos/dashboards\n", len(names))
	return nil
}

// export is the spec of one dashboard, as JSON. It runs the cue that
// holos/tools.sh installs when it is there, else the one on PATH.
func export(ctx context.Context, root, name string) ([]byte, error) {
	cue := filepath.Join(root, ".tools", "bin", "cue")
	if _, err := os.Stat(cue); err != nil {
		cue = "cue"
	}
	cmd := exec.CommandContext(ctx, cue, "export", ".", "-e", name+".resource.spec", "--out", "json")
	cmd.Dir = filepath.Join(root, "dashboards")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("cue export of %s in dashboards/ (holos/tools.sh cue installs cue): %w", name, err)
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("cue export of " + name + " in dashboards/ wrote nothing")
	}
	return data, nil
}

// findRoot is the first directory at or above dir whose go.mod declares the
// distro's module.
func findRoot(dir string) (string, error) {
	for d := dir; ; {
		f, err := os.Open(filepath.Join(d, "go.mod"))
		if err == nil {
			s := bufio.NewScanner(f)
			for s.Scan() {
				if strings.TrimSpace(s.Text()) == "module "+module {
					f.Close()
					return d, nil
				}
			}
			f.Close()
		}
		up := filepath.Dir(d)
		if up == d {
			return "", fmt.Errorf("%s is not in a clone of %s: no go.mod above it declares module %s", dir, module, module)
		}
		d = up
	}
}
