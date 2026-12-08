// Command promote takes a cluster's two candidate artifacts, which
// cmd/render --cluster pushed to the candidates organization of the
// cluster's Quay, attests them, checks the gates, and copies them to the
// cluster's trusted organization, which its Kargo and Argo CD read. The
// render worker's workflow runs it, and break-glass runs it by hand:
//
//	go run ./cmd/render --cluster marina > candidate.json
//	COSIGN_PASSWORD=... go run ./cmd/promote --candidate candidate.json --key cosign.key \
//	  --candidates-registry-config candidates.json --trusted-registry-config trusted.json
//
// # Inputs
//
// --candidate is cmd/render's output, the JSON it writes to stdout, or - for
// stdin. It is a trusted input: it must come straight from the render step
// of the same workflow, or from break-glass's own render, never from the
// registry or another party. It names what the render made: the commit, the
// digests and the tree digest of its holos.manifest.json. promote checks
// that the registry holds exactly that (the candidate gate, below), so a
// writer to candidates cannot swap what is promoted, but it does not render
// again, so it cannot tell a render step that lied.
//
// --holos is the CUE module, holos/ in a git checkout of the distro with its
// whole history, not a shallow clone. Everything promote reads from git is
// read from commits, not the working tree: the source commit, main's head,
// and, at main's head, the keys. --main names main's head, origin/main by
// default; fetch it first. It must be the head the cluster's git source
// names now, read with git ls-remote, so a stale fetch is refused.
//
// --allow-no-floor promotes with nothing to order against, which the
// newer-than-last-promoted gate otherwise refuses: the first promotion to a
// cluster, and the first after the worker's key is rotated, whose old
// attestations no longer verify. A platform owner gives it by hand, for the
// newest commit; the worker never does.
//
// --key is a cosign private key, as cosign generate-key-pair writes it,
// decrypted with $COSIGN_PASSWORD (empty if unset). It must be the private
// key of a public key main commits in holos/attestation-keys/:
//
//	holos/attestation-keys/worker.pub       the render worker's, builder https://holos.run/distro/promote/worker
//	holos/attestation-keys/breakglass.pub   break-glass's, builder https://holos.run/distro/promote/breakglass
//
// The key decides the builder the attestation names, so break-glass is
// recorded as break-glass. Nothing is logged to a transparency log.
//
// --candidates-registry-config and --trusted-registry-config are Docker
// config files of the robot that reads candidates, candidates+promote, and
// the robot that writes trusted, trusted+promote, or for break-glass the
// candidates+breakglass and trusted+breakglass robots: a Docker config holds
// one credential per host, and the two organizations are on one host. With
// none, Docker's own is used. The registry's certificate is checked against
// the system's roots, which SSL_CERT_FILE replaces, for a cluster's private
// CA.
//
// The pins gate runs verify-pins (internal/verifypins), which needs cue and
// gh on PATH and the network to ghcr.io and the GitHub API. It needs no
// GitHub credential: it reads the attestations of the public repositories
// it checks without a token, and gh verifies them offline. GH_TOKEN, where
// set, only raises the API's rate limit. Commit signatures need gpg.
//
// # The gates
//
// Every gate runs, so a refusal names each that failed and why. One that
// failed copies nothing.
//
//  0. main-head: --main is main's head in the cluster's source now, and is
//     signed by a key in holos/signing-keys/ as it holds them, as Argo CD
//     checks a head: the keys every other gate reads come from it.
//  1. candidate: the repositories are <host>/candidates/components and
//     <host>/candidates/apps; the tag resolves in each to the digest the
//     render reported; each is cmd/render's artifact, an image manifest with
//     its artifact type and one tar+gzip layer, whose annotations name the
//     cluster, the revision, the source and which artifact it is, and the
//     apps artifact names the components artifact's digest; and the tag is
//     the one cmd/render gives the revision in this checkout: the commit
//     count, the committer time and the hash. Each manifest has the empty
//     config and no subject, so the copy takes nothing else, and the files
//     of the two layers, at clusters/<cluster>/<path>, have the tree digest
//     the render reported for its holos.manifest.json (holos's: the sha256
//     of the lines "<sha256>  <path>\n", sorted by path). A candidate rendered with a
//     site directory is refused: its site commit is not checked yet.
//  2. signed-commit: git verify-commit of the revision, with a keyring of the
//     keys in holos/signing-keys/ at main's head alone, the maintainer's and
//     GitHub's web-flow key, so a merge in GitHub's UI passes. gpg's status
//     must say GOODSIG and VALIDSIG by one of those keys.
//  3. on-main: the revision is on the first-parent line of main's head: a
//     merge or a direct push that was main's head, not a commit of a branch
//     merged into main, which was never checked as a head.
//  4. newer-than-last-promoted: the floor, the last promoted, is the newest
//     tag of <host>/trusted/apps, which must have an attestation that
//     verifies with a key main commits and names that tag, the apps
//     artifact and the cluster; its commit is the source commit that
//     attestation names. A writer to candidates cannot forge it: it is read
//     from trusted and from a signed attestation, never from an annotation
//     or a tag. No tag, or a newest tag with no such attestation, is
//     refused but with --allow-no-floor. The floor's commit must be on
//     main's first-parent line, and the revision must descend from it. The same commit passes only
//     with the same tag and apps digest, and is then already promoted:
//     nothing new is pushed.
//  5. trusted-tag: the tag, in trusted, is free or names the same artifact.
//     A tag is never moved.
//  6. pins: verify-pins on the pins of the revision, holos/pins read from
//     git at that commit, and on the components artifact's files, the
//     render's output rather than the committed tree.
//  7. attestation: each artifact's attestation, signed with --key, verifies
//     with a public key main commits, and that key is --key's.
//
// # The attestation
//
// An in-toto v1 statement with the SLSA v1 provenance predicate, in a DSSE
// envelope in a sigstore bundle v0.3, attached as an OCI referrer of the
// artifact in trusted, as cosign attest --type slsaprovenance1 with a key and
// no transparency log attaches it, so cosign verifies it:
//
//	cosign verify-attestation --key holos/attestation-keys/worker.pub \
//	  --type slsaprovenance1 --insecure-ignore-tlog <host>/trusted/apps:<tag>
//
// The statement's subject is the artifact in trusted, by its digest. The
// predicate:
//
//	buildDefinition:
//	  buildType: https://holos.run/distro/render/v1
//	  externalParameters: {cluster, artifact: components|apps, tag, source, revision}
//	  internalParameters: {candidate: <host>/candidates/<artifact>@<digest>, manifest: {sha256, tree}}
//	  resolvedDependencies:
//	    - {name: source, uri: git+<source>@refs/heads/main, digest: {gitCommit}}
//	    - {name: pins, uri: git+<source>@<revision>#holos/pins/<cluster>.cue, digest: {gitBlob}}
//	    - {name: pins.<cluster>.<pin>, uri: oci://<image>:v<version>, digest: {sha256}}  each image verify-pins verified
//	    - {name: components, uri: oci://<host>/trusted/components, digest: {sha256}}       on apps only
//	runDetails:
//	  builder: {id: https://holos.run/distro/promote/worker or .../breakglass}
//	  metadata: {invocationId: --invocation, startedOn}
//
// # The copy
//
// Once every gate passed: the components artifact first, then the apps
// artifact, which names it. For each, its blobs and manifest by digest, then
// its attestation as a referrer, through the referrers API, then the tag,
// so a tag never names an artifact without its attestation. The copy is
// oras-go's, not cosign copy, which carries no referrer and pushes a
// sha256-<digest> tag (docs/promotion-registry.md, Referrers). Referrers in
// candidates are not copied: the attestation promote made is the one it
// vouches for. An artifact that already has an attestation by a committed
// key in trusted gets no second one, so a run again after a failure does
// not pile them up.
//
// # Output
//
// It writes to stdout, as JSON, whether it promoted or refused:
//
//	{
//	  "cluster", "revision", "tag", "main": "<main's head>",
//	  "builder": "worker" | "breakglass",
//	  "promoted": true | false, "alreadyPromoted": true,
//	  "last": {"tag", "revision", "digest", "builder"} | null,
//	  "gates": [{"gate", "passed", "detail"}, ...],
//	  "components": {"repository", "digest", "reference", "attestation"},
//	  "apps": {...}
//	}
//
// The exit status is 1 if a gate failed or a step failed, and 0 otherwise.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.holos.run/distro/internal/verifypins"
)

const usage = `usage: promote --candidate <file|-> --key <cosign.key> [--holos <dir>] [--main <ref>]
               [--candidates-registry-config <file>] [--trusted-registry-config <file>]
               [--invocation <id>] [--allow-no-floor]

Checks the gates on the candidate cmd/render --cluster pushed, attests both
artifacts with the key, and copies them with their attestations to the
cluster's trusted organization. A failed gate copies nothing. Writes the
result to stdout as JSON. The key's password is $COSIGN_PASSWORD.

Flags:
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv, deps{})
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "promote:", err)
		os.Exit(1)
	}
}

type options struct {
	candidate        string
	holos            string
	main             string
	key              string
	candidatesConfig string
	trustedConfig    string
	invocation       string
	allowNoFloor     bool
}

// deps are what a test replaces.
type deps struct {
	pins      pinsVerifier
	plainHTTP bool
	now       func() time.Time
	// wrapTrusted wraps the trusted repositories, to make one fail.
	wrapTrusted func(opener) opener
}

func parse(args []string, stderr io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("promote", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.candidate, "candidate", "", "cmd/render --cluster's output, a file, or - for stdin")
	fs.StringVar(&o.holos, "holos", "holos", "the CUE module, in a git checkout of the distro with its history")
	fs.StringVar(&o.main, "main", "origin/main", "main's head in the checkout, fetched")
	fs.StringVar(&o.key, "key", "", "the cosign private key to attest with, the worker's or break-glass's; its password is $COSIGN_PASSWORD")
	fs.StringVar(&o.candidatesConfig, "candidates-registry-config", "", "a Docker config file with a credential that reads candidates")
	fs.StringVar(&o.trustedConfig, "trusted-registry-config", "", "a Docker config file with a credential that writes trusted")
	fs.StringVar(&o.invocation, "invocation", "", "an id of this run for the attestation, such as the workflow's run id")
	fs.BoolVar(&o.allowNoFloor, "allow-no-floor", false, "promote with nothing in trusted to order against: the first promotion, or the first after a key rotation; by hand only")
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		fs.Usage()
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.candidate == "" || o.key == "" {
		fs.Usage()
		return o, errors.New("--candidate and --key are required")
	}
	return o, nil
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, d deps) error {
	o, err := parse(args, stderr)
	if err != nil {
		return err
	}
	var data []byte
	if o.candidate == "-" {
		data, err = io.ReadAll(io.LimitReader(stdin, 1<<20))
	} else {
		data, err = os.ReadFile(o.candidate)
	}
	if err != nil {
		return fmt.Errorf("reading the candidate: %w", err)
	}
	var c candidate
	if err := json.Unmarshal(data, &c); err != nil {
		return fmt.Errorf("reading the candidate: %w", err)
	}
	keyData, err := os.ReadFile(o.key)
	if err != nil {
		return err
	}
	key, err := parsePrivateKey(keyData, []byte(getenv("COSIGN_PASSWORD")))
	if err != nil {
		return fmt.Errorf("%s: %w", o.key, err)
	}
	co, err := openCheckout(ctx, o.holos)
	if err != nil {
		return err
	}
	cands, err := registryOpener(o.candidatesConfig, d.plainHTTP)
	if err != nil {
		return err
	}
	trusted, err := registryOpener(o.trustedConfig, d.plainHTTP)
	if err != nil {
		return err
	}
	if d.wrapTrusted != nil {
		trusted = d.wrapTrusted(trusted)
	}
	p := &promoter{
		co:           co,
		mainRef:      o.main,
		key:          key,
		candidates:   cands,
		trusted:      trusted,
		pins:         d.pins,
		stderr:       stderr,
		now:          d.now,
		invocation:   o.invocation,
		allowNoFloor: o.allowNoFloor,
	}
	if p.pins == nil {
		p.pins = verifypins.Verify
	}
	if p.now == nil {
		p.now = time.Now
	}
	res, err := p.promote(ctx, c)
	if res != nil {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if werr := enc.Encode(res); werr != nil && err == nil {
			err = werr
		}
		if res.Promoted {
			p.logf("promoted %s at %s: %s, %s", c.Cluster, c.Tag, res.Components.Reference, res.Apps.Reference)
		}
	}
	return err
}
