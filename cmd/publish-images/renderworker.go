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

// The render worker's image is built from this repository, like the
// Temporal server's: images/render-worker is the worker's Go module, and its
// Dockerfile builds from the repository's root, since the image carries the
// root module's cmd/promote and the tools holos/tools.sh pins.
const (
	renderWorkerImage = "render-worker"
	renderWorkerFork  = "render-worker"
)

// renderWorkerPaths are what the image is built from, which must be
// committed: the module, cmd/promote and what it imports, the root module's
// go.mod and go.sum, and tools.sh.
var renderWorkerPaths = []string{"images/render-worker", "cmd/promote", "internal", "go.mod", "go.sum", "holos/tools.sh"}

// reRenderWorkerVersion is the image's version, a plain semantic version
// such as 0.1.0, which goes up with every published change.
var reRenderWorkerVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func checkRenderWorkerVersion(v string) error {
	if !reRenderWorkerVersion.MatchString(v) {
		return fmt.Errorf("-render-worker-version %q is not <major>.<minor>.<patch>, such as 0.1.0", v)
	}
	return nil
}

// checkMainRef refuses a workflow run from any ref but main, for an image
// built from this checkout. Outside Actions there is no ref to check.
func checkMainRef(image string, getenv func(string) string) error {
	if getenv("GITHUB_ACTIONS") != "true" {
		return nil
	}
	if ref := getenv("GITHUB_REF"); ref != "refs/heads/main" {
		return fmt.Errorf("the %s image is published from refs/heads/main only, not %q", image, ref)
	}
	return nil
}

// prepareRenderWorker checks the render worker's source: the ref, that
// VERSION says the requested version, and that everything the image is
// built from is the commit.
func prepareRenderWorker(ctx context.Context, x *executor, o *options) (*build, error) {
	if err := checkMainRef(renderWorkerImage, os.Getenv); err != nil {
		return nil, err
	}
	root := o.renderWorkerRoot
	v, err := os.ReadFile(filepath.Join(root, "images", "render-worker", "VERSION"))
	if err != nil {
		return nil, err
	}
	if got := strings.TrimSpace(string(v)); got != o.renderWorkerVersion {
		return nil, fmt.Errorf("images/render-worker/VERSION is %q, not the requested %q", got, o.renderWorkerVersion)
	}
	status, err := x.output(ctx, root, nil, "git", append([]string{"status", "--porcelain", "--"}, renderWorkerPaths...)...)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(status)) > 0 {
		return nil, fmt.Errorf("the render worker's sources have changes not committed:\n%s", status)
	}
	head, err := x.output(ctx, root, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	sha := strings.TrimSpace(string(head))
	if err := checkSHA("render-worker HEAD", sha); err != nil {
		return nil, err
	}
	b := &build{Repository: root, SHA: sha, Version: o.renderWorkerVersion}
	logf(x.stderr, "render-worker %s at %s", b.Version, b.SHA)
	return b, nil
}

// publishRenderWorker builds and pushes the image prepareRenderWorker
// checked.
func publishRenderWorker(ctx context.Context, x *executor, o *options, b *build) ([]subject, error) {
	root := o.renderWorkerRoot
	name := o.registry + "/" + renderWorkerImage
	ref := name + ":" + b.Version
	metadata := filepath.Join(o.workDir, renderWorkerImage+".metadata.json")
	if err := os.Remove(metadata); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	start := time.Now()
	if err := retryDenied(ctx, x, renderWorkerImage, func(x *executor) error {
		return x.run(ctx, root, forkEnv(), "docker", "buildx", "build",
			"--push",
			"--platform", strings.Join(o.platforms, ","),
			"--file", filepath.Join("images", "render-worker", "Dockerfile"),
			"--tag", ref,
			"--build-arg", "VERSION="+b.Version,
			"--build-arg", "REVISION="+b.SHA,
			"--metadata-file", metadata,
			".",
		)
	}); err != nil {
		return nil, err
	}
	elapsed(x.stderr, start, "render-worker build")
	raw, err := os.ReadFile(metadata)
	if err != nil {
		return nil, fmt.Errorf("buildx wrote no metadata for %s: %w", ref, err)
	}
	digest, err := metadataDigest(raw, ref)
	if err != nil {
		return nil, err
	}
	s, err := pushed(ctx, x, o, renderWorkerFork, "image", name, b.Version, digest)
	if err != nil {
		return nil, err
	}
	return []subject{s}, nil
}
