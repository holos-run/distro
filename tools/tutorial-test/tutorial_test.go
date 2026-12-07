// Package tutorialtest runs the testscripts of the v1beta1 tutorial, which
// site/pages/docs/tutorial/ shows. Each script runs the pinned holos binary
// and writes the files its page shows beside the page, in
// site/pages/docs/tutorial/_<tutorial>/script-<name>/.
//
// The tests need holos and helm on PATH, and network access, which helm uses
// to fetch a chart. Install both at the pinned versions with holos/tools.sh.
// HOLOS_UPDATE_SCRIPTS=1 rewrites the files the page shows from what the
// scripts print:
//
//	HOLOS_UPDATE_SCRIPTS=1 go test ./tools/tutorial-test/...
package tutorialtest

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
)

// Run these with go test -v to see the verbose names
func TestHelloHolos(t *testing.T) {
	runTutorial(t, "_hello-holos")
}

func TestHelmValues(t *testing.T) {
	runTutorial(t, "_helm-values")
}

func TestKustomize(t *testing.T) {
	runTutorial(t, "_kustomize")
}

func TestCUE(t *testing.T) {
	runTutorial(t, "_cue")
}

func TestValidators(t *testing.T) {
	runTutorial(t, "_validators")
}

// runTutorial runs the scripts in examples/ of the tutorial directory dir,
// in order.
func runTutorial(t *testing.T, dir string) {
	t.Helper()
	root := repoRoot(t)
	setPath(t, root)
	tutorial := filepath.Join(root, "site", "pages", "docs", "tutorial", dir)
	t.Run(dir, func(t *testing.T) {
		for _, file := range sortedTestScripts(t, filepath.Join(tutorial, "examples")) {
			t.Run(strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)), func(t *testing.T) {
				runOneScript(t, tutorial, file)
			})
		}
	})
}

// setPath puts the directory holos/tools.sh installs the tools in first on
// PATH, so the scripts' exec holos finds the pinned binary, and fails the
// test when holos there is not the version holos/tools.sh pins.
func setPath(t *testing.T, root string) {
	t.Helper()
	script := filepath.Join(root, "holos", "tools.sh")
	out, err := exec.Command(script, "bin").Output()
	if err != nil {
		t.Fatalf("%s bin: %v", script, err)
	}
	bin := strings.TrimSpace(string(out))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	src, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^HOLOS_VERSION=(\S+)$`).FindSubmatch(src)
	if m == nil {
		t.Fatalf("no HOLOS_VERSION in %s", script)
	}
	want := string(m[1])
	cmd := exec.Command(filepath.Join(bin, "holos"), "--version")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("holos %s is not installed in %s: run holos/tools.sh: %v", want, bin, err)
	}
	if got := strings.TrimSpace(stdout.String()); got != want {
		t.Fatalf("holos in %s is %s, want %s: run holos/tools.sh", bin, got, want)
	}
}

func runOneScript(t *testing.T, dir string, file string) {
	params := testscript.Params{
		Dir:                 "",
		Files:               []string{file},
		RequireExplicitExec: true,
		RequireUniqueNames:  false,
		WorkdirRoot:         dir,
		UpdateScripts:       os.Getenv("HOLOS_UPDATE_SCRIPTS") != "",
		Setup: func(env *testscript.Env) error {
			// Needed for update.sh to determine if we need to update output files.
			env.Setenv("HOLOS_UPDATE_SCRIPTS", os.Getenv("HOLOS_UPDATE_SCRIPTS"))
			// Just like cmd/cue/cmd.TestScript, set up separate cache and config dirs per test.
			env.Setenv("CUE_CACHE_DIR", filepath.Join(env.WorkDir, "tmp/cachedir"))
			configDir := filepath.Join(env.WorkDir, "tmp/configdir")
			env.Setenv("CUE_CONFIG_DIR", configDir)
			return nil
		},
	}

	testscript.Run(t, params)
}

// repoRoot returns the root of the repository, two directories above the
// directory of this file.
func repoRoot(t *testing.T) string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("could not get runtime caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func sortedTestScripts(t *testing.T, dir string) (files []string) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		// Continue to helpful error on len(files) == 0 below.
	} else if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasSuffix(name, ".txtar") || strings.HasSuffix(name, ".txt") {
			files = append(files, filepath.Join(dir, name))
		}
	}
	if len(files) == 0 {
		t.Fatalf("no txtar nor txt scripts found in dir %s", dir)
	}
	slices.Sort(files)
	return files
}
