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

// The PR previews controller's image is built from this repository, like
// the render worker's, but its build context is images/pr-previews alone:
// the controller is its own Go module and needs nothing else of the
// repository (images/pr-previews/Dockerfile).
const (
	prPreviewsImage = "pr-previews"
	prPreviewsFork  = "pr-previews"
)

// prPreviewsDir is the controller's module, everything the image is built
// from, which must be committed.
var prPreviewsDir = filepath.Join("images", "pr-previews")

// rePRPreviewsVersion is the image's version, a plain semantic version such
// as 0.2.0, which goes up with every published change.
var rePRPreviewsVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func checkPRPreviewsVersion(v string) error {
	if !rePRPreviewsVersion.MatchString(v) {
		return fmt.Errorf("-pr-previews-version %q is not <major>.<minor>.<patch>, such as 0.2.0", v)
	}
	return nil
}

// preparePRPreviews checks the controller's source: the ref, that VERSION
// says the requested version, and that the module is the commit.
func preparePRPreviews(ctx context.Context, x *executor, o *options) (*build, error) {
	if err := checkMainRef(prPreviewsImage, os.Getenv); err != nil {
		return nil, err
	}
	root := o.prPreviewsRoot
	v, err := os.ReadFile(filepath.Join(root, prPreviewsDir, "VERSION"))
	if err != nil {
		return nil, err
	}
	if got := strings.TrimSpace(string(v)); got != o.prPreviewsVersion {
		return nil, fmt.Errorf("images/pr-previews/VERSION is %q, not the requested %q", got, o.prPreviewsVersion)
	}
	status, err := x.output(ctx, root, nil, "git", "status", "--porcelain", "--", prPreviewsDir)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(status)) > 0 {
		return nil, fmt.Errorf("the PR previews controller's sources have changes not committed:\n%s", status)
	}
	head, err := x.output(ctx, root, nil, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	sha := strings.TrimSpace(string(head))
	if err := checkSHA("pr-previews HEAD", sha); err != nil {
		return nil, err
	}
	b := &build{Repository: root, SHA: sha, Version: o.prPreviewsVersion}
	logf(x.stderr, "pr-previews %s at %s", b.Version, b.SHA)
	return b, nil
}

// publishPRPreviews builds and pushes the image preparePRPreviews checked.
func publishPRPreviews(ctx context.Context, x *executor, o *options, b *build) ([]subject, error) {
	dir := filepath.Join(o.prPreviewsRoot, prPreviewsDir)
	name := o.registry + "/" + prPreviewsImage
	ref := name + ":" + b.Version
	metadata := filepath.Join(o.workDir, prPreviewsImage+".metadata.json")
	if err := os.Remove(metadata); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	start := time.Now()
	if err := retryDenied(ctx, x, prPreviewsImage, func(x *executor) error {
		return x.run(ctx, dir, forkEnv(), "docker", "buildx", "build",
			"--push",
			"--platform", strings.Join(o.platforms, ","),
			"--file", "Dockerfile",
			"--tag", ref,
			"--build-arg", "VERSION="+b.Version,
			"--build-arg", "REVISION="+b.SHA,
			"--metadata-file", metadata,
			".",
		)
	}); err != nil {
		return nil, err
	}
	elapsed(x.stderr, start, "pr-previews build")
	raw, err := os.ReadFile(metadata)
	if err != nil {
		return nil, fmt.Errorf("buildx wrote no metadata for %s: %w", ref, err)
	}
	digest, err := metadataDigest(raw, ref)
	if err != nil {
		return nil, err
	}
	s, err := pushed(ctx, x, o, prPreviewsFork, "image", name, b.Version, digest)
	if err != nil {
		return nil, err
	}
	return []subject{s}, nil
}
