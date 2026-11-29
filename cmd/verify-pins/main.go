// Command verify-pins checks that the holos-run images the platform deploys,
// ghcr.io/holos-run/holos-controller and ghcr.io/holos-run/holos-authenticator,
// are images the release workflow of their own repository built and attested,
// published under the version written beside them. It is what CI's Verify
// pins workflow runs, and it runs the same way by hand from the repository
// root:
//
//	go run ./cmd/verify-pins
//	go run ./cmd/verify-pins bump <pin> <version> <cluster>...
//
// It checks two things that name those images, and fails if either does not
// pass:
//
//   - The pins, every cluster's holosController and holosAuthenticator in
//     holos/pins/<cluster>.cue, read by evaluating the pins package with cue
//     (cue export ./pins -e pins, in holos/). A pin whose value is still a
//     disjunction, such as *"sha256:<a>" | "sha256:<b>", which cue export
//     resolves to its default, is refused (cue def ./pins -e pins shows it).
//   - Every reference to either image in the rendered tree,
//     holos/deploy/clusters, which is what Argo CD applies and what CI's
//     Render job checks is the render of the CUE. Each must have the form
//     <image>:v<version>@sha256:<digest>, a reference with no tag or no
//     digest fails, and it must be its cluster's pin: a render that differs
//     from the pin is an override or a stale render.
//
// Every distinct image, version and digest among them is then checked once:
//
//  1. The tag v<version> resolves in the registry to the digest, so the
//     version a reader sees beside the digest is the release that is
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
// this image's name. A reference to either image from another registry is
// not looked for.
//
// bump moves a pin: it resolves v<version> of the pin's image to its digest,
// checks it as above, writes the version and the digest into the file of each
// cluster named, and then checks the pins again. It names its clusters, since
// a bump moves only the clusters it names (holos/README.md, Versions). It
// does not vendor the release or render, so it does not scan the rendered
// tree, which has the old version until the render; it says what is left to
// do.
//
// Output is one line per distinct image, version and digest, with the
// clusters that pin and render it, then a summary. The exit status is 1 if
// anything fails, and 0 otherwise. The program needs cue and gh on PATH, gh
// signed in or GH_TOKEN set, and the network.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

const usage = `usage: verify-pins [-holos <dir>]
       verify-pins [-holos <dir>] bump <pin> <version> <cluster>...

Checks that every cluster's holosController and holosAuthenticator pin, and
every reference to their images under <dir>/deploy/clusters, is an image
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
	holos := fs.String("holos", "holos", "the CUE module whose pins/ package holds the pins and whose deploy/clusters holds the render")
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	c := &checker{cmd: cmd, tags: tags, holosDir: *holos}

	scanDeploy := true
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
