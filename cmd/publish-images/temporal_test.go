package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckTemporalServerVersion(t *testing.T) {
	for _, good := range []string{"1.32.2-holos.1", "1.32.2-holos.12", "2.0.0-holos.3"} {
		if err := checkTemporalServerVersion(good); err != nil {
			t.Errorf("%q was refused: %v", good, err)
		}
	}
	for _, bad := range []string{
		"", "1.32.2", "v1.32.2-holos.1", "1.32.2-holos.0", "1.32.2-holos.01",
		"1.32.2-holos.", "1.32-holos.1", "1.32.2-holos.1 ", "1.32.2-holos.1-rc", "latest",
	} {
		if err := checkTemporalServerVersion(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

// TestTemporalServerSourceCommitted reads the committed module, so a bump that
// moves one of its three versions and not the others fails here.
func TestTemporalServerSourceCommitted(t *testing.T) {
	dir := filepath.Join("..", "..", "images", "temporal-server")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	v := strings.TrimSpace(read("VERSION"))
	if err := checkTemporalServerVersion(v); err != nil {
		t.Fatalf("VERSION: %v", err)
	}
	if err := temporalServerSource(v, read("VERSION"), read("go.mod"), read("Dockerfile")); err != nil {
		t.Error(err)
	}
}

func TestTemporalServerSource(t *testing.T) {
	const (
		digest = "@sha256:7bf69188a6232fea14869b9cef3d94aa82a1601d99517f7e86c71f22da4e0670"
		gomod  = "module m\n\ngo 1.26.10\n\nrequire (\n\tgithub.com/urfave/cli/v2 v2.27.7\n\tgo.temporal.io/server v1.32.2\n)\n"
		docker = "FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.26.10@sha256:00 AS build\n" +
			"FROM docker.io/temporalio/server:1.32.2" + digest + "\nCOPY x y\n"
	)
	if err := temporalServerSource("1.32.2-holos.1", "1.32.2-holos.1\n", gomod, docker); err != nil {
		t.Errorf("a consistent module was refused: %v", err)
	}
	if err := temporalServerSource("1.32.2-holos.1", "1.32.2-holos.1\n", "module m\nrequire go.temporal.io/server v1.32.2\n", docker); err != nil {
		t.Errorf("a one-line require was refused: %v", err)
	}
	for name, tc := range map[string]struct{ want, version, gomod, docker string }{
		"another n requested":       {"1.32.2-holos.2", "1.32.2-holos.1", gomod, docker},
		"go.mod on another server":  {"1.32.2-holos.1", "1.32.2-holos.1", strings.Replace(gomod, "v1.32.2", "v1.32.3", 1), docker},
		"go.mod without the server": {"1.32.2-holos.1", "1.32.2-holos.1", "module m\n", docker},
		"base on another tag":       {"1.32.2-holos.1", "1.32.2-holos.1", gomod, strings.Replace(docker, "server:1.32.2", "server:1.32.1", 1)},
		"base without a digest":     {"1.32.2-holos.1", "1.32.2-holos.1", gomod, strings.Replace(docker, digest, "", 1)},
		"base from another registry": {"1.32.2-holos.1", "1.32.2-holos.1", gomod,
			strings.Replace(docker, "docker.io/temporalio", "example.com/temporalio", 1)},
		"no base":    {"1.32.2-holos.1", "1.32.2-holos.1", gomod, "FROM scratch\n"},
		"two bases":  {"1.32.2-holos.1", "1.32.2-holos.1", gomod, docker + "FROM docker.io/temporalio/server:1.32.2" + digest + "\n"},
		"no VERSION": {"1.32.2-holos.1", "", gomod, docker},
	} {
		if err := temporalServerSource(tc.want, tc.version, tc.gomod, tc.docker); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCheckTemporalServerRef(t *testing.T) {
	env := func(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }
	if err := checkTemporalServerRef(env(nil)); err != nil {
		t.Errorf("a local run was refused: %v", err)
	}
	if err := checkTemporalServerRef(env(map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_REF": "refs/heads/main"})); err != nil {
		t.Errorf("main was refused: %v", err)
	}
	for _, ref := range []string{"", "refs/heads/feature", "refs/tags/v1", "refs/pull/1/merge", "refs/heads/main2"} {
		if err := checkTemporalServerRef(env(map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_REF": ref})); err == nil {
			t.Errorf("%q was accepted in Actions", ref)
		}
	}
}

func TestRenderWorkerVersion(t *testing.T) {
	for _, v := range []string{"0.1.0", "1.20.3"} {
		if err := checkRenderWorkerVersion(v); err != nil {
			t.Errorf("%s: %v", v, err)
		}
	}
	for _, v := range []string{"", "v0.1.0", "0.1", "0.1.0-rc.1"} {
		if err := checkRenderWorkerVersion(v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	env := map[string]string{"GITHUB_ACTIONS": "true", "GITHUB_REF": "refs/heads/x"}
	if err := checkMainRef("render-worker", func(k string) string { return env[k] }); err == nil {
		t.Error("a branch accepted")
	}
	env["GITHUB_REF"] = "refs/heads/main"
	if err := checkMainRef("render-worker", func(k string) string { return env[k] }); err != nil {
		t.Error(err)
	}
}
