package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The Temporal server image is built from this repository, not a fork:
// images/temporal-server is a Go module whose temporal-server is upstream's
// at the version its go.mod requires, with the member authorizer, and whose
// Dockerfile replaces that binary in upstream's image of the same version.
const (
	temporalServerImage = "temporal-server"
	temporalServerFork  = "temporal-server"
)

// reTemporalServerVersion is the image's version, upstream's server release
// and the distro's build of it, <upstream>-holos.<n>, such as 1.32.2-holos.1.
// n starts at 1 for each upstream release and goes up when the image changes
// with no upstream change.
var reTemporalServerVersion = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+)-holos\.[1-9][0-9]*$`)

func checkTemporalServerVersion(v string) error {
	if !reTemporalServerVersion.MatchString(v) {
		return fmt.Errorf("-temporal-server-version %q is not <upstream>-holos.<n>, such as 1.32.2-holos.1", v)
	}
	return nil
}

// reTemporalBase is the Dockerfile's base: upstream's image by tag and index
// digest.
var reTemporalBase = regexp.MustCompile(`^FROM\s+docker\.io/temporalio/server:([0-9]+\.[0-9]+\.[0-9]+)@sha256:[0-9a-f]{64}\s*$`)

// temporalServerSource checks that the module in dir builds want: its VERSION
// file says want, and the upstream release in want is the one go.mod requires
// go.temporal.io/server at and the one the Dockerfile's base is tagged with.
// The dispatch names the version it expects, and a run that would build
// anything else fails before it builds.
func temporalServerSource(want, versionFile, gomod, dockerfile string) error {
	got := strings.TrimSpace(versionFile)
	if got != want {
		return fmt.Errorf("VERSION is %q, not the requested %q", got, want)
	}
	upstream := reTemporalServerVersion.FindStringSubmatch(want)[1]

	var required []string
	for _, line := range strings.Split(gomod, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && f[0] == "require" {
			f = f[1:]
		}
		if len(f) >= 2 && f[0] == "go.temporal.io/server" {
			required = append(required, f[1])
		}
	}
	if len(required) != 1 {
		return fmt.Errorf("go.mod requires go.temporal.io/server %d times, want once", len(required))
	}
	if required[0] != "v"+upstream {
		return fmt.Errorf("go.mod requires go.temporal.io/server %s, but VERSION is for %s", required[0], upstream)
	}

	var bases []string
	for _, line := range strings.Split(dockerfile, "\n") {
		if strings.Contains(line, "temporalio/server") && strings.HasPrefix(strings.TrimSpace(line), "FROM") {
			m := reTemporalBase.FindStringSubmatch(strings.TrimSpace(line))
			if m == nil {
				return fmt.Errorf("Dockerfile line %q is not FROM docker.io/temporalio/server:<version>@sha256:<digest>", strings.TrimSpace(line))
			}
			bases = append(bases, m[1])
		}
	}
	if len(bases) != 1 {
		return fmt.Errorf("the Dockerfile has %d temporalio/server bases, want one", len(bases))
	}
	if bases[0] != upstream {
		return fmt.Errorf("the Dockerfile's base is temporalio/server %s, but VERSION is for %s", bases[0], upstream)
	}
	return nil
}

// checkTemporalServerRef refuses a workflow run from any ref but main. The
// image is built from this repository's checkout, so the ref decides what is
// built, as a holos-* branch does for a fork; main is the one that takes
// review. Outside Actions, such as a run against a local registry, there is
// no ref to check.
func checkTemporalServerRef(getenv func(string) string) error {
	if getenv("GITHUB_ACTIONS") != "true" {
		return nil
	}
	if ref := getenv("GITHUB_REF"); ref != "refs/heads/main" {
		return fmt.Errorf("the Temporal server image is published from refs/heads/main only, not %q", ref)
	}
	return nil
}

// prepareTemporalServer checks everything about the Temporal server image's
// source the run can check before it builds anything, the forks included, and
// returns the build it names: the ref, the module's versions, and that the
// module is the commit.
func prepareTemporalServer(ctx context.Context, x *executor, o *options) (*build, error) {
	if err := checkTemporalServerRef(os.Getenv); err != nil {
		return nil, err
	}
	dir := o.temporalServerDir
	read := func(name string) (string, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		return string(b), err
	}
	versionFile, err := read("VERSION")
	if err != nil {
		return nil, err
	}
	gomod, err := read("go.mod")
	if err != nil {
		return nil, err
	}
	dockerfile, err := read("Dockerfile")
	if err != nil {
		return nil, err
	}
	if err := temporalServerSource(o.temporalServerVersion, versionFile, gomod, dockerfile); err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}

	// The image's revision label and the result name the commit, so what is
	// built must be the commit: nothing in the module may differ from it.
	status, err := x.output(ctx, dir, nil, "git", "status", "--porcelain", "--", ".")
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(status)) > 0 {
		return nil, fmt.Errorf("%s has changes not committed:\n%s", dir, status)
	}
	head, err := x.output(ctx, dir, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	sha := strings.TrimSpace(string(head))
	if err := checkSHA("temporal-server HEAD", sha); err != nil {
		return nil, err
	}
	b := &build{Repository: dir, SHA: sha, Version: o.temporalServerVersion}
	logf(x.stderr, "temporal-server %s at %s", b.Version, b.SHA)
	return b, nil
}

// publishTemporalServer builds and pushes the image prepareTemporalServer
// checked.
func publishTemporalServer(ctx context.Context, x *executor, o *options, b *build) ([]subject, error) {
	dir := o.temporalServerDir
	name := o.registry + "/" + temporalServerImage
	ref := name + ":" + b.Version
	metadata := filepath.Join(o.workDir, temporalServerImage+".metadata.json")
	if err := os.Remove(metadata); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	start := time.Now()
	if err := retryDenied(ctx, x, temporalServerImage, func(x *executor) error {
		return x.run(ctx, dir, forkEnv(), "docker", "buildx", "build",
			"--push",
			"--platform", strings.Join(o.platforms, ","),
			"--tag", ref,
			"--build-arg", "VERSION="+b.Version,
			"--build-arg", "REVISION="+b.SHA,
			"--metadata-file", metadata,
			".",
		)
	}); err != nil {
		return nil, err
	}
	elapsed(x.stderr, start, "temporal-server build")
	raw, err := os.ReadFile(metadata)
	if err != nil {
		return nil, fmt.Errorf("buildx wrote no metadata for %s: %w", ref, err)
	}
	digest, err := metadataDigest(raw, ref)
	if err != nil {
		return nil, err
	}
	s, err := pushed(ctx, x, o, temporalServerFork, "image", name, b.Version, digest)
	if err != nil {
		return nil, err
	}
	return []subject{s}, nil
}
