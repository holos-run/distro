// Command verify-pins checks that every cluster's holosController and
// holosAuthenticator pin, in holos/pins/<cluster>.cue, is an image the
// release workflow of its own repository built and attested, and that the
// pin's version is the release that digest was published as. It is what CI's
// Verify pins workflow runs, and it runs the same way by hand from the
// repository root:
//
//	go run ./cmd/verify-pins
//	go run ./cmd/verify-pins bump <pin> <version> <cluster>...
//
// The pins are read the way the render reads them, by evaluating the pins
// package with cue (cue export ./pins -e pins, in holos/), so a pin is checked
// as CUE sees it, whatever the file's layout. Every distinct version and
// digest of each of the two pins is checked once, whichever clusters share
// it:
//
//  1. The tag v<version> resolves in the registry to the pinned digest, so
//     the version a reader sees beside the digest is the release that is
//     pulled. The tag is looked up anonymously; both images are public.
//  2. gh attestation verify finds a build provenance attestation of the image
//     at that digest, signed by the release workflow of the image's own
//     repository, .github/workflows/release.yaml, dispatched from
//     refs/heads/main, on a GitHub-hosted runner.
//
// The second is this command (ghVerifyArgs, in verify.go):
//
//	gh attestation verify oci://<image>@<digest> --repo <repo> \
//	  --signer-workflow <repo>/.github/workflows/release.yaml \
//	  --source-ref refs/heads/main --deny-self-hosted-runners --format json
//
// Both release workflows run on workflow_dispatch from main only, so the
// source ref holds for every release; both attest with
// actions/attest-build-provenance on ubuntu-latest.
//
// The images and repositories are fixed here (components, in pins.go):
// ghcr.io/holos-run/holos-controller from holos-run/controller and
// ghcr.io/holos-run/holos-authenticator from holos-run/authenticator. A digest
// that some other repository or workflow attested, or none did, fails, and so
// does a digest of the other image, which the registry does not hold under
// this image's name.
//
// bump moves a pin: it resolves v<version> of the pin's image to its digest,
// checks it as above, writes the version and the digest into the file of each
// cluster named, and then checks every pin again. It names its clusters,
// since a bump moves only the clusters it names (holos/README.md, Versions).
// It does not vendor the release or render; it says what is left to do.
//
// Output is one line per distinct pin, with the clusters on it, then a
// summary. The exit status is 1 if any pin fails, and 0 otherwise. The program
// needs cue and gh on PATH, gh signed in or GH_TOKEN set, and the network.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = `usage: verify-pins [-holos <dir>]
       verify-pins [-holos <dir>] bump <pin> <version> <cluster>...

Checks that every cluster's holosController and holosAuthenticator pin is an
image attested by its repository's release workflow, published as the pin's
version. bump writes <version> and its digest into each named cluster's pin,
holosController or holosAuthenticator, once it passes the same check.

Flags:
`

// failedError is run's error when the pins were read and checked and some
// failed; the failures are already printed.
type failedError int

func (n failedError) Error() string {
	if n == 1 {
		return "1 pin failed"
	}
	return fmt.Sprintf("%d pins failed", int(n))
}

func main() {
	err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, execCommander{}, newRegistry())
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "verify-pins:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, cmd commander, tags tagResolver) error {
	fs := flag.NewFlagSet("verify-pins", flag.ContinueOnError)
	fs.SetOutput(stderr)
	holos := fs.String("holos", "holos", "the CUE module whose pins/ package holds the pins")
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	c := &checker{cmd: cmd, tags: tags, holosDir: *holos}

	switch {
	case fs.NArg() == 0:
	case fs.Arg(0) == "bump":
		if fs.NArg() < 4 {
			fs.Usage()
			return errors.New("bump needs a pin, a version and at least one cluster")
		}
		if err := c.bump(ctx, stdout, fs.Arg(1), fs.Arg(2), fs.Args()[3:]); err != nil {
			return err
		}
	default:
		fs.Usage()
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}

	failed, err := c.verifyAll(ctx, stdout)
	if err != nil {
		return err
	}
	if failed > 0 {
		return failedError(failed)
	}
	return nil
}

// bump moves pin to version in each cluster's file, once the version's digest
// passes the check every pin is held to.
func (c *checker) bump(ctx context.Context, stdout io.Writer, pin, version string, clusters []string) error {
	comp, ok := componentByPin(pin)
	if !ok {
		return fmt.Errorf("unknown pin %q; verify-pins checks %s", pin, pinNames())
	}
	if err := checkVersion(version); err != nil {
		return err
	}
	tag := tagOf(version)
	digest, err := c.tags.resolve(ctx, comp.image, tag)
	if err != nil {
		return fmt.Errorf("resolving %s:%s: %w", comp.image, tag, err)
	}
	s := subject{component: comp, version: version, digest: digest, clusters: clusters}
	if problems := c.check(ctx, s); len(problems) > 0 {
		fmt.Fprintln(stdout, s.failLine(problems))
		return fmt.Errorf("refusing to pin %s %s: %s", pin, version, problems[0])
	}
	for _, cluster := range clusters {
		file := filepath.Join(c.holosDir, "pins", cluster+".cue")
		if err := rewritePinFile(file, pin, version, digest); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s: %s is %s %s\n", file, pin, version, digest)
	}
	vendor := filepath.Join(c.holosDir, "components", comp.component, "vendor", version)
	if _, err := os.Stat(vendor); err != nil {
		fmt.Fprintf(stdout, "next: vendor the %s release into %s, then render (holos/README.md, Render)\n", version, vendor)
	} else {
		fmt.Fprintln(stdout, "next: render (holos/README.md, Render)")
	}
	return nil
}
