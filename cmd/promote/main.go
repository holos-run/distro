// Command promote takes a cluster's two candidate artifacts, which
// cmd/render --cluster pushed to the candidates organization of the
// cluster's Quay, attests them, checks the gates, and copies them to the
// cluster's trusted organization, which its Kargo and Argo CD read. The
// render worker's workflow runs it, and break-glass runs it by hand:
//
//	go run ./cmd/render --cluster marina > candidate.json
//	COSIGN_PASSWORD=... go run ./cmd/promote --candidate candidate.json --key cosign.key \
//	  --source https://github.com/holos-run/distro.git --registry <the cluster's Quay host> \
//	  --candidates-registry-config candidates.json --trusted-registry-config trusted.json
//
// promote check-source checks a commit before anything runs its code: the
// main-head, signed-commit and on-main gates alone, on --revision, with the
// same flags, and for a cluster that renders with a site directory the site
// gates on --site-revision. The render worker runs it before each render:
//
//	go run ./cmd/promote check-source --source <url> --revision <commit> [--holos holos] [--main origin/main]
//	  [--site-source <url> --site <dir> --site-revision <commit> [--site-main origin/main]]
//
// promote unchanged says whether a site commit changes what a cluster that the
// site owns runs, so that the render worker renders only those it does
// (unchanged.go).
//
// # Inputs
//
// --candidate is cmd/render's output, the JSON it writes to stdout, or - for
// stdin. promote trusts none of it: the render step runs the code of the
// commit it renders, so it may lie, or be made to. The candidate names the
// commit, the tag and the digests; every gate checks them against git and
// the registry, and the committed-render gate checks every file of both
// artifacts against the committed render of the cluster at that commit, or at
// the site commit for a cluster the site owns, read from git objects. A
// render that added, dropped or changed a file, or made its own tree digest
// to match, is refused.
//
// --source is the cluster's git source, the distro's repository, whose main
// promote reads with git ls-remote, and --registry the host of the
// cluster's Quay. The worker sets them from its own configuration, and
// break-glass gives them by hand; a candidate that names another source or
// registry is refused.
//
// --holos is the CUE module, holos/ in a git checkout of the distro with its
// whole history, not a shallow clone. Everything promote reads from git is
// read from commits, not the working tree: the source commit, main's head,
// and, at main's head, the keys. --main names main's head, origin/main by
// default; fetch it first. It must be the head the cluster's git source
// names now, read with git ls-remote, so a stale fetch is refused.
//
// --site-source and --site name the repository of the site directory the
// cluster renders with (docs/sites.md) and a full clone of it, with its main
// fetched as --site-main, origin/main by default. The worker sets them from
// its own configuration for a target with a site, and break-glass gives them
// by hand. A candidate rendered with a site directory is refused without
// them, and, with them, one rendered without is refused: a cluster whose
// values are in its site would run the example values. promote reads only
// git objects of the site's clone, never its working tree.
//
// --allow-no-floor promotes with nothing to order against, which the
// newer-than-last-promoted gate otherwise refuses: the first promotion to a
// cluster, and the first after a worker key is removed rather than retired
// (holos/attestation-keys/retired/), whose attestations no longer verify. A
// platform owner gives it by hand, for the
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
// recorded as break-glass. Nothing is logged to a transparency log. A key
// retired by a rotation moves to holos/attestation-keys/retired/, as
// <builder>-<date>.pub: it still verifies the floor and the attestations it
// made, so a rotation needs no --allow-no-floor and Freight it attested can
// still be promoted again, but it no longer signs.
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
// set, only raises the API's rate limit. Where that limit is all that refused
// the promotion, the result's retryAt says when it is over. Commit signatures
// need gpg.
//
// # The gates
//
// Every gate runs, so a refusal names each that failed and why. One that
// failed copies nothing.
//
//  0. main-head: --main is main's head in the cluster's source now, and is
//     signed by a key in holos/signing-keys/ as it holds them, as Argo CD
//     checks a head: the keys every other gate reads come from it.
//  1. candidate: the candidate names --source, and the repositories are
//     <--registry>/candidates/components and <--registry>/candidates/apps;
//     the tag resolves in each to the digest the
//     render reported; each is cmd/render's artifact, an image manifest with
//     its artifact type and one tar+gzip layer, whose annotations name the
//     cluster, the revision, the source and which artifact it is, and the
//     apps artifact names the components artifact's digest; and the tag is
//     the one cmd/render gives the revision in this checkout: the commit
//     count, the committer time and the hash. Each manifest has the empty
//     config and no subject, so the copy takes nothing else, and the files
//     of the two layers, at clusters/<cluster>/<path>, have the tree digest
//     the render reported for its holos.manifest.json (holos's: the sha256
//     of the lines "<sha256>  <path>\n", sorted by path). For a render with a
//     site directory, the candidate names its site commit, a commit of
//     --site, both artifacts' run.holos.distro.site name it, and the tag is
//     cmd/render's with a site, which names the site commit's count and
//     hash; a render without one names no site commit. A candidate with a
//     site is refused without --site-source, and one without with it.
//  2. committed-render: every file of the two layers is the committed render
//     of the cluster at the revision, deploy/clusters/<cluster>/ read from
//     git objects (committed.go): the components artifact is exactly the
//     committed files but the Applications and AppProjects, byte for byte;
//     the apps artifact is exactly the committed Applications and
//     AppProjects but the root Application, at the same paths, each the
//     committed document with its source moved to its directory of the
//     components artifact, at its digest, in trusted, and each AppProject
//     allowing exactly the trusted repositories, with no signature keys.
//     Nothing else may differ, and nothing may be added. For a render with a
//     site directory, a file or a document may differ from the committed one
//     at an example value the committed one holds, an RFC 5737 or RFC 3849
//     address, an RFC 2606 name or an example UUID (internal/examplevalue),
//     and nowhere else:
//     each example value stands for one value in every file of both
//     artifacts, no two for the same one, and each value in place of one is
//     of the example's kind and a value the site gives at the site commit,
//     read from git objects of --site: a string of network.json or of the
//     cluster's clusters/<cluster>/*.json, or a string literal of
//     cue/**/*.cue but cue/components/, or an IPv4 address in a first/last
//     or start/stop range they give, or in a CIDR they give but for its
//     network and broadcast addresses. A YAML file must also decode to the
//     same data, its scalars of the same types (substitute.go). A render
//     with a site directory may add files only for a component of the
//     site's own, one the site commit lists in site: components, with its
//     directory cue/components/<name>/, where it lists the cluster in site:
//     clusters, and the distro commit's registry.cue marks siteOnly while
//     its committed render holds no file of that name: files below
//     components/<name>/ of the components artifact, exactly those the site
//     commit holds in deploy/clusters/<cluster>/components/<name>/, byte for
//     byte, none an Application or AppProject, and the component's
//     Application, application-<name>.yaml beside the root's, which is the
//     committed Applications' template with the component's name, directory
//     and the sync wave the registry keeps for it, syncing components/<name>
//     of the components artifact at its digest (sitecomponents.go). Its
//     detail counts the values replaced and the files added, and names no
//     value. A cluster the site commit lists in site: owns is compared with
//     that commit's deploy/clusters/<cluster>/ in place of the distro's, with
//     no value replaced and no file added, and is refused while the distro
//     commit holds a render of it or its pins file (siteowned.go).
//  3. signed-commit: git verify-commit of the revision, with a keyring of the
//     keys in holos/signing-keys/ at main's head alone, the maintainer's and
//     GitHub's web-flow key, so a merge in GitHub's UI passes. gpg's status
//     must say GOODSIG and VALIDSIG by one of those keys.
//  4. on-main: the revision is on the first-parent line of main's head: a
//     merge or a direct push that was main's head, not a commit of a branch
//     merged into main, which was never checked as a head.
//     For a render with a site directory, three gates follow it:
//     site-signed-commit, git verify-commit of the site commit, in --site,
//     with the keyring signed-commit reads from the distro's main, GitHub's
//     web-flow key among them; site-on-main, the site commit is on the
//     first-parent line of the site's main, --site-main in --site; and
//     site-pin, the revision is the distro commit that the site commit's
//     distro.commit names (sitepin.go).
//  5. newer-than-last-promoted: the floor, the last promoted, is the newest
//     tag of <host>/trusted/apps, which must have an attestation that
//     verifies with a key main commits and names that tag, the apps
//     artifact and the cluster; its commit is the source commit that
//     attestation names. A writer to candidates cannot forge it: it is read
//     from trusted and from a signed attestation, never from an annotation
//     or a tag. No tag, or a newest tag with no such attestation, is
//     refused but with --allow-no-floor. The floor's commit must be on
//     main's first-parent line, and the revision must descend from it. The same commit passes only
//     with the same tag and apps digest, and is then already promoted:
//     nothing new is pushed. With a site directory, the order is of the
//     pair: the distro commit descends from the floor's, or is it, and when
//     the floor's attestation names a site commit, the site commit descends
//     from it, or is it, and that commit is on the site's main's first-parent
//     line. A floor with no site admits a candidate with one at the same
//     distro commit, the first render with the site; a floor with a site
//     admits no candidate without one. The same pair is already promoted
//     with the same tag and apps digest.
//  6. trusted-tag: the tag, in trusted, is free or names the same artifact.
//     A tag is never moved.
//  7. pins: verify-pins on the pins of the revision, holos/pins read from
//     git at that commit, and on the components artifact's files, which the
//     committed-render gate checked are the committed render's. For a cluster
//     the site owns, the site commit's cue/pins/ joins them.
//  8. attestation: each artifact's attestation, signed with --key, verifies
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
//	  externalParameters: {cluster, artifact: components|apps, tag, source, revision, site: {source, revision}}
//	  internalParameters: {candidate: <host>/candidates/<artifact>@<digest>, manifest: {sha256, tree}}
//	  resolvedDependencies:
//	    - {name: source, uri: git+<source>@refs/heads/main, digest: {gitCommit}}
//	    - {name: site, uri: git+<site source>@refs/heads/main, digest: {gitCommit}}         with a site only
//	    - {name: pins, uri: git+<source>@<revision>#holos/pins/<cluster>.cue, digest: {gitBlob}}
//	      or, for a cluster the site owns, git+<site source>@<site revision>#cue/pins/<cluster>.cue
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
//	  "last": {"tag", "revision", "siteRevision", "digest", "builder"} | null,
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

const usage = `usage: promote --candidate <file|-> --key <cosign.key> --source <url> --registry <host>
               [--holos <dir>] [--main <ref>]
               [--candidates-registry-config <file>] [--trusted-registry-config <file>]
               [--invocation <id>] [--allow-no-floor]
               [--site-source <url> --site <dir> [--site-main <ref>]]
       promote check-source --source <url> --revision <commit> [--holos <dir>] [--main <ref>]
               [--site-source <url> --site <dir> --site-revision <commit> [--site-main <ref>]]
       promote unchanged --cluster <name> --registry <host> --site-source <url> --site <dir>
               --site-revision <commit> [--site-main <ref>] [--holos <dir>] [--main <ref>]
               [--trusted-registry-config <file>]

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
	source           string
	registry         string
	holos            string
	main             string
	key              string
	candidatesConfig string
	trustedConfig    string
	invocation       string
	allowNoFloor     bool
	siteSource       string
	site             string
	siteMain         string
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
	fs.StringVar(&o.source, "source", "", "the cluster's git source, the distro's repository; the candidate must name it")
	fs.StringVar(&o.registry, "registry", "", "the host of the cluster's Quay; the candidate's repositories must be on it")
	fs.StringVar(&o.holos, "holos", "holos", "the CUE module, in a git checkout of the distro with its history")
	fs.StringVar(&o.main, "main", "origin/main", "main's head in the checkout, fetched")
	fs.StringVar(&o.key, "key", "", "the cosign private key to attest with, the worker's or break-glass's; its password is $COSIGN_PASSWORD")
	fs.StringVar(&o.candidatesConfig, "candidates-registry-config", "", "a Docker config file with a credential that reads candidates")
	fs.StringVar(&o.trustedConfig, "trusted-registry-config", "", "a Docker config file with a credential that writes trusted")
	fs.StringVar(&o.invocation, "invocation", "", "an id of this run for the attestation, such as the workflow's run id")
	fs.BoolVar(&o.allowNoFloor, "allow-no-floor", false, "promote with nothing in trusted to order against: the first promotion, or the first after a key rotation; by hand only")
	siteFlags(fs, &o.siteSource, &o.site, &o.siteMain)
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
	if o.candidate == "" || o.key == "" || o.source == "" || o.registry == "" {
		fs.Usage()
		return o, errors.New("--candidate, --key, --source and --registry are required")
	}
	if (o.siteSource == "") != (o.site == "") {
		fs.Usage()
		return o, errors.New("--site-source and --site go together")
	}
	return o, nil
}

// siteFlags are the flags of the site directory's repository a cluster
// renders with.
func siteFlags(fs *flag.FlagSet, source, dir, mainRef *string) {
	fs.StringVar(source, "site-source", "", "the repository of the site directory the cluster renders with, as the attestation names it; a candidate with a site needs it, and one without is then refused")
	fs.StringVar(dir, "site", "", "a full git clone of --site-source, with its main fetched")
	fs.StringVar(mainRef, "site-main", "origin/main", "the site's main's head in --site, fetched")
}

// openSite is the site's repository, or nil with no --site-source.
func openSite(ctx context.Context, source, dir, mainRef string) (*siteRepo, error) {
	if source == "" {
		return nil, nil
	}
	co, err := openSiteCheckout(ctx, dir)
	if err != nil {
		return nil, err
	}
	return &siteRepo{co: co, source: source, mainRef: mainRef}, nil
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string, d deps) error {
	if len(args) > 0 && args[0] == "check-source" {
		return checkSource(ctx, args[1:], stdout, stderr)
	}
	if len(args) > 0 && args[0] == "unchanged" {
		return unchanged(ctx, args[1:], stdout, stderr, d)
	}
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
	site, err := openSite(ctx, o.siteSource, o.site, o.siteMain)
	if err != nil {
		return err
	}
	p := &promoter{
		co:           co,
		source:       o.source,
		registry:     o.registry,
		mainRef:      o.main,
		key:          key,
		candidates:   cands,
		trusted:      trusted,
		pins:         d.pins,
		stderr:       stderr,
		now:          d.now,
		invocation:   o.invocation,
		allowNoFloor: o.allowNoFloor,
		site:         site,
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

// sourceResult is what check-source writes to stdout, as JSON.
type sourceResult struct {
	Revision string       `json:"revision"`
	Site     string       `json:"site,omitempty"`
	Main     string       `json:"main"`
	Passed   bool         `json:"passed"`
	Gates    []gateResult `json:"gates"`
}

// checkSource runs the gates on a commit that come before any of its code
// runs: main-head, signed-commit and on-main, as promote runs them. It
// writes the result as JSON, and fails with a refusedError if a gate failed.
func checkSource(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("promote check-source", flag.ContinueOnError)
	fs.SetOutput(stderr)
	source := fs.String("source", "", "the cluster's git source, the distro's repository")
	revision := fs.String("revision", "", "the commit to check, a full hash")
	holos := fs.String("holos", "holos", "the CUE module, in a git checkout of the distro with its history")
	mainRef := fs.String("main", "origin/main", "main's head in the checkout, fetched")
	siteRevision := fs.String("site-revision", "", "the site commit to check, a full hash, with --site-source and --site")
	var siteSource, siteDir, siteMain string
	siteFlags(fs, &siteSource, &siteDir, &siteMain)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *source == "" || !hexRevision.MatchString(*revision) {
		fs.Usage()
		return errors.New("check-source needs --source and --revision, a full commit hash")
	}
	if (siteSource == "") != (siteDir == "") || (siteSource == "") != (*siteRevision == "") || (*siteRevision != "" && !hexRevision.MatchString(*siteRevision)) {
		fs.Usage()
		return errors.New("--site-source, --site and --site-revision, a full commit hash, go together")
	}
	co, err := openCheckout(ctx, *holos)
	if err != nil {
		return err
	}
	site, err := openSite(ctx, siteSource, siteDir, siteMain)
	if err != nil {
		return err
	}
	p := &promoter{co: co, source: *source, mainRef: *mainRef, stderr: stderr, site: site}
	res, err := p.checkSource(ctx, *revision, *siteRevision)
	if res != nil {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if werr := enc.Encode(res); werr != nil && err == nil {
			err = werr
		}
	}
	return err
}
