// Command verify-pins checks that the holos-run images the platform deploys,
// ghcr.io/holos-run/holos-controller and ghcr.io/holos-run/holos-authenticator,
// are images the release workflow of their own repository built and attested,
// published under the version written beside them. It is what CI's Verify
// pins workflow runs, and it runs the same way by hand from the repository
// root:
//
//	go run ./cmd/verify-pins
//	go run ./cmd/verify-pins -deploy <dir>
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
// -deploy <dir> scans <dir>, laid out as holos/deploy/clusters is, a
// directory per cluster, in place of the committed tree: cmd/promote runs
// the same check (internal/verifypins, Verify) on the files of the
// components artifact it promotes, the render's output.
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
// The second is this command (ghVerifyArgs, in internal/verifypins/verify.go):
//
//	gh attestation verify oci://<image>@<digest> --repo <repo> \
//	  --signer-workflow <repo>/.github/workflows/release.yaml \
//	  --source-ref refs/heads/main --deny-self-hosted-runners --format json
//
// Both release workflows run on workflow_dispatch from main only, so the
// source ref holds for every release; both attest with
// actions/attest-build-provenance on ubuntu-latest.
//
// The images and repositories are fixed here (components, in internal/verifypins/pins.go):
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
// anything fails, and 0 otherwise. The program needs cue and gh on PATH, and
// the network.
//
// It needs no GitHub credential. It reads each digest's attestations from
// GitHub's REST API, GET /repos/{owner}/{repo}/attestations/{digest}, which
// answers without a token for a public repository, as both are, and gh
// attestation verify --bundle checks them offline, with every flag above,
// against the public-good Sigstore root, and makes no call to the API. A
// token in GH_TOKEN, where set, as in CI, is sent to the API to raise its
// rate limit, 60 calls an hour without one; a run makes one call per
// distinct image and digest.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"go.holos.run/distro/internal/verifypins"
)

func main() {
	err := verifypins.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "verify-pins:", err)
		os.Exit(1)
	}
}
