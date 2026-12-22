// Package verifypins is cmd/verify-pins: it checks that the holos-run images
// the platform deploys are images the release workflow of their own
// repository built and attested, published under the version written beside
// them. cmd/verify-pins's package comment says what it checks; cmd/promote
// runs the same check, Verify, on the components artifact it promotes.
package verifypins

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
)

const usage = `usage: verify-pins [-holos <dir>] [-deploy <dir>]
       verify-pins [-holos <dir>] bump <pin> <version> <cluster>...

Checks that every cluster's holosController and holosAuthenticator pin, and
every reference to their images under <dir>/deploy/clusters, or the
rendered tree -deploy names, is an image
attested by its repository's release workflow, published as the version
beside it. bump writes <version> and its digest into each named cluster's
pin, holosController or holosAuthenticator, once it passes the same check.

Flags:
`

// failedError is run's error when everything was read and checked and some
// of it failed; the failures are already printed.
type failedError int

func (n failedError) Error() string {
	if n == 1 {
		return "1 check failed"
	}
	return fmt.Sprintf("%d checks failed", int(n))
}

// RateLimitedError is Verify's error when some checks failed, and every one
// of them only because GitHub's rate limit was spent. It says nothing about
// the images: the same check may pass from Until on.
type RateLimitedError struct {
	Failed int
	Until  time.Time
}

func (e *RateLimitedError) Error() string {
	return fmt.Sprintf("%v, on GitHub's rate limit alone, which is spent until %s", failedError(e.Failed), e.Until.UTC().Format(time.RFC3339))
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, cmd commander, tags tagResolver, att attestationSource) error {
	fs := flag.NewFlagSet("verify-pins", flag.ContinueOnError)
	fs.SetOutput(stderr)
	holos := fs.String("holos", "holos", "the CUE module whose pins/ package holds the pins and whose deploy/clusters holds the render")
	deploy := fs.String("deploy", "", "the rendered tree to scan, a directory per cluster, in place of <holos>/deploy/clusters")
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	c := &checker{cmd: cmd, tags: tags, att: att, holosDir: *holos, deploy: *deploy}

	scanDeploy := true
	switch {
	case fs.NArg() == 0:
	case fs.Arg(0) == "bump":
		if *deploy != "" {
			fs.Usage()
			return errors.New("-deploy is not taken with bump, which does not scan the rendered tree")
		}
		if fs.NArg() < 4 {
			fs.Usage()
			return errors.New("bump needs a pin, a version and at least one cluster")
		}
		if err := c.bump(ctx, stdout, fs.Arg(1), fs.Arg(2), fs.Args()[3:]); err != nil {
			return err
		}
		scanDeploy = false
	default:
		fs.Usage()
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	failed, err := c.verifyAll(ctx, stdout, scanDeploy)
	if err != nil {
		return err
	}
	if failed > 0 {
		return failedError(failed)
	}
	return nil
}

// Run is cmd/verify-pins: it parses args as the command's and checks with
// cue and gh on PATH and the registries and GitHub's API over the network.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return run(ctx, args, stdout, stderr, execCommander{}, newRegistry(), newGitHub(os.Getenv))
}

// Image is one distinct image, version and digest that passed: the pin that
// names it, and the clusters that pin it and whose rendered tree names it.
type Image struct {
	Pin      string   `json:"pin"`
	Image    string   `json:"image"`
	Version  string   `json:"version"`
	Digest   string   `json:"digest"`
	Pinned   []string `json:"pinned,omitempty"`
	Rendered []string `json:"rendered,omitempty"`
}

// Verify is verify-pins -holos holosDir -deploy deployDir: it checks every
// cluster's pins in holosDir/pins and every reference in deployDir, a
// directory per cluster, prints what verify-pins prints to stdout, and
// returns the images that passed. It fails if any check fails, with a
// *RateLimitedError if GitHub's rate limit is all that failed. It needs cue
// and gh on PATH and the network. gh needs no sign-in: the attestations are
// read from GitHub's API without a token, or with GH_TOKEN where it is set.
func Verify(ctx context.Context, holosDir, deployDir string, stdout io.Writer) ([]Image, error) {
	return verify(ctx, holosDir, deployDir, stdout, execCommander{}, newRegistry(), newGitHub(os.Getenv))
}

func verify(ctx context.Context, holosDir, deployDir string, stdout io.Writer, cmd commander, tags tagResolver, att attestationSource) ([]Image, error) {
	c := &checker{cmd: cmd, tags: tags, att: att, holosDir: holosDir, deploy: deployDir}
	failed, err := c.verifyAll(ctx, stdout, true)
	if err != nil {
		return nil, err
	}
	if failed > 0 && c.limited == failed {
		return c.verified, &RateLimitedError{Failed: failed, Until: c.limitedUntil}
	}
	if failed > 0 {
		return c.verified, failedError(failed)
	}
	return c.verified, nil
}
