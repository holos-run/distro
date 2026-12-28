// Command render renders the platform, the CUE module in holos/, from the
// repository's root:
//
//	go run ./cmd/render
//	go run ./cmd/render --site-dir <dir> --out <dir>
//	go run ./cmd/render --cluster <cluster> [--site-dir <dir>]
//
// With no flag it does what holos/render.sh does, in the same order, so a
// render that cannot work stops before anything is written:
//
//  1. holos/tools.sh check: holos, cue, helm and kubectl are the versions
//     deploy/ is rendered with. The tools tools.sh installed, in .tools/bin
//     at the repository's root, come first on PATH, for holos too, which runs
//     helm and kubectl itself.
//  2. holos/vet.sh, which is cue vet ./... with a process for each package,
//     because the render does not report every error in clusters.cue or
//     projects/.
//  3. holos render platform, in holos/, which writes holos/deploy/ and its
//     manifest, deploy/holos.manifest.json, and prunes each file the previous
//     manifest lists and this render does not write.
//  4. The stray-file check: every file in deploy/, in git or not ignored by
//     it, but the manifest and its checksum, is in the manifest. A file that
//     is not is named; no render prunes it.
//
// An unchanged clone renders to exactly what is committed, so git status is
// clean afterwards. render.sh stays; CI's Render job runs it.
//
// # A site directory
//
// --site-dir <dir> (HOLOS_SITE_DIR) renders with a site's values, which are
// not in the checkout, into --out <dir>, which is not in it either. The site
// directory holds its CUE under cue/, laid out as the module is:
//
//	<dir>/cue/*.cue          files of package holos, at the module's root
//	<dir>/cue/pins/<c>.cue   a file of package pins, the pins of cluster <c>
//	<dir>/cue/cue.mod/<file> module.cue, holos.sum and holos.keys, the CUE modules the site pins
//	<dir>/cue/<d>/.../<file> any other file, in the module's directory <d>
//
// Every regular file under cue/ is taken, at any depth, at the same path below
// the module's root, CUE or not: a CUE file may embed a text, a key or a JSON
// file, and a claim's own manifests are YAML. A file is never skipped in
// silence, since a glob that embeds files may allow no match and the render
// would then lack what the file holds with no error. So one that cannot be
// taken, such as a link, is refused by name. A README.md alone is left out, even
// where the module has its path, and the render says so.
//
// A directory cue/components/<name>/ whose components/<name> the module does
// not have is a component of the site's own, taken whole, a README.md with it,
// its typemeta.yaml and what it vendors. The site names each in a file of
// package holos, in one of two ways. One the module's registry marks siteOnly
// it lists, and promote reads the list:
//
//	site: components: ["holos-api"]
//
// One the module says nothing of it adds to the registry itself, with its
// priority and its place in the sync order (site: registry,
// holos/registry.cue). promote refuses a render that holds one:
//
//	site: registry: reports: {priority: "optional", after: "kargo"}
//
// A directory that neither names, or a name with no directory, is refused. A
// cluster of the site that takes a siteOnly entry of the registry the site
// does not list renders without it, with a warning, and promote refuses that
// render, which drops the entry and its Application. The site commits the
// render of its own components, which promote checks every file of them
// against (cmd/promote, A site's own components). A file adds to the module
// and never replaces one of its files: a site file whose path the module
// already has is refused, and so is anything under deploy/. A site
// with no CUE file is refused. A site directory in the git checkout, or whose
// cue/ is, links resolved, is refused: a site's values are never in a
// checkout.
//
// A site that pins CUE modules has three files in cue/cue.mod/, all or none, and
// anything else there is refused: module.cue, which takes the place of the
// module's own and differs from it only in deps, holos.keys and holos.sum. Such
// a render first runs holos module check on them, in the registry that
// CUE_REGISTRY names, or packages.holos.run=quay.io/holos-run without it, and
// refuses a holos.sum that is not what the check writes. CUE's cache is a new one
// in the temporary directory, which cue vet fills, and the render then runs with
// CUE_REGISTRY=none (modules.go; docs/sites.md, The CUE modules a site pins).
//
// A site lists the clusters whose values it sets, in a file of package
// holos, as a list of names:
//
//	site: clusters: ["laptop"]
//
// Each must be a cluster of the platform, in clusters, whether the site's
// files or the module's define it. A site that lists none is refused.
//
// With --site-dir, render writes no file into the checkout. It copies the
// module, every directory and file of holos/ but deploy/, to a temporary
// directory, and adds the site's files there. The copy holds no link into
// holos/, unlike holos/rendertest's module(), so nothing holos writes in it
// reaches the checkout: a chart it pulls into a component's vendor/ for a
// version a site pins that the module has not vendored stays in the copy. A
// relative link within holos/ is copied as the same link; a render refuses
// any other link there. The steps above run in the copy, with these
// differences:
//
//   - The tools check comes after the paths are checked, so a refused path
//     needs no tools.
//   - holos render platform renders only the site's clusters, with
//     --selector cluster=<c> for each, and writes to --out with --write-to.
//     The copy has no deploy/, so no render writes to the checkout's.
//   - The stray-file check reads every file under --out, since --out is not
//     in git. A file there from anything but a render of this site fails it.
//   - After the render, render fails when any file of a site's cluster,
//     --out/clusters/<c>/, holds an example value, and names its file and
//     line: an IPv4 address in RFC 5737's documentation networks,
//     192.0.2.0/24, 198.51.100.0/24 and 203.0.113.0/24, an IPv6 address in
//     RFC 3849's, 2001:db8::/32, a name RFC 2606 reserves for examples,
//     under example.com, example.net or example.org, or in the TLDs .example
//     and .test, or a UUID whose first twelve hex digits are zero, such as
//     the nil UUID, which no real site's UUID is.
//
// The example check depends on the module's defaults being example values.
// A value a site sets is written in the module as a public example, a
// default such as *"192.0.2.10" | string, so a site that leaves it out
// renders the example, which no real site uses, and the check finds it. A
// default that is not an example value is not found. Three things are not
// read, because the render holds them whatever a site sets: a YAML document
// whose top-level kind is CustomResourceDefinition, whose schema's upstream
// descriptions name example.com and which no site value reaches; a name
// under .invalid, which RFC 2606 reserves too, and which upstream uses for a
// name meant never to resolve, such as atenet's
// sni-required.egress.ate.invalid; and a name under .localhost, reserved too,
// which is a laptop site's own zone, tidepool's among them.
//
// --out is resolved through its links, as far as it exists. It is refused
// when it is in the git checkout holos/ is in, found by walking up to the
// directory holding .git, or holds that checkout; when it exists and is
// neither empty nor a previous render, with holos.manifest.json at its root;
// and when it holds a link anywhere, which a render would write through.
// --site-dir with no --out is refused, as is --out with no --site-dir.
//
// A CUE error names the file it is in. A path in the temporary module is
// mapped back: a site's file, by its absolute path or its path from the
// module's root, to its path under <dir>/cue/, and any other absolute path to
// its path under holos/. Any other path from the module's root, such as
// ./clusters.cue, is already the file's path in holos/.
//
// A render that fails the example check stays in --out, so its files can be
// read; it is in no checkout. An interrupt stops the command running, and
// removes the temporary module.
//
// # Two artifacts
//
// --cluster <cluster> renders one cluster into two OCI artifacts and pushes
// them to the candidates organization of the cluster's own Quay (Promotion,
// holos/components/promotion.cue), where the promote step gates them and
// copies them to trusted, which the cluster's Kargo and Argo CD read. Only a
// cluster that promotes, with Quay and kargo, is taken. With --site-dir too,
// it renders with the site's values, as above; the site must list the
// cluster.
//
// The artifacts are the render of a commit of each repository, and say
// which, so the git checkout --holos is in must have no change git has not
// committed, tracked or untracked, anywhere in it, cmd/render, internal/,
// go.mod and go.sum among them, and no file git ignores under --holos. A site
// directory must be in a git checkout, held to the same rules, with its
// cue/ for --holos. Neither may be a shallow clone, whose commit count is not
// known (the tag, below). The render needs the tools, as above, and no
// network but the push and the registry of the modules a site pins.
//
//  1. The tools check and vet.sh, as above.
//  2. Pass one: holos render platform --selector cluster=<cluster> into a
//     temporary directory, the stray-file check on it, the example check for
//     a site, and contract-check (cmd/contract-check), which CI's Render job
//     runs over deploy/.
//  3. The components artifact: every file of the cluster's tree,
//     clusters/<cluster>/, but those holding an Argo CD Application or
//     AppProject, at its path below clusters/<cluster>/, such as
//     components/cert-manager/... and projects/<claim>/.... An object of any
//     other kind of group argoproj.io, such as an ApplicationSet, is
//     refused.
//  4. Pass two: the same render with -t componentsDigest=<digest>, the
//     components artifact's (holos/argocd.cue). Every Application then syncs
//     its directory of the components artifact in the cluster's trusted
//     organization, oci://<host>/trusted/components, at that digest, every
//     AppProject allows only the trusted repositories and requires no
//     signing keys, and the render holds no root Application, which
//     bootstrap applies (Sync, holos/components/promotion.cue). Its files but
//     the Applications and AppProjects must be those of pass one, byte for
//     byte; every Application must sync a directory the components artifact
//     holds, at its digest, and so none syncs the apps artifact; the
//     platform's AppProject must allow exactly the trusted components and
//     apps repositories, and a claim's exactly the components repository;
//     and no AppProject may require signatureKeys.
//  5. The apps artifact: those Applications and AppProjects, claims'
//     included, at their paths in the tree, such as
//     components/argocd-apps/application-<name>.yaml. The root Application
//     syncs it with directory.recurse.
//  6. The push, once both passes are rendered and checked: the tag is
//     resolved in <host>/candidates/apps and <host>/candidates/components,
//     and a tag that names another digest is refused, with nothing pushed or
//     tagged; one that names the same digest is left as it is. Then both
//     artifacts' blobs and manifests are pushed, and the apps artifact is
//     tagged first and the components artifact last, so a failure never
//     leaves a new newest components tag without its apps.
//
// Each artifact is one OCI image manifest, never an index, with artifactType
// application/vnd.holos.platform.v1, the empty config, and one layer of media
// type application/vnd.oci.image.layer.v1.tar+gzip, as Argo CD's OCI source
// and Kargo's Warehouse take. The packaging is reproducible, so a render of
// the same commit gives the same digests and an unchanged render promotes
// nothing: the tar entries are sorted by path, each directory before what is
// in it, with time 0, owner and group 0 and no names, mode 0644 for a file
// and 0755 for a directory; the gzip header has no name and time 0, and the
// compression is github.com/klauspost/compress at the version go.mod pins,
// since the standard library's output changes between Go releases; and the
// manifest has no org.opencontainers.image.created. It carries
// org.opencontainers.image.revision, the commit, org.opencontainers.image.source,
// the cluster's git source, run.holos.distro.cluster and
// run.holos.distro.artifact, components or apps, the apps artifact
// run.holos.distro.components, the components artifact's digest, and, with a
// site, both run.holos.distro.site, the site directory's commit, which
// cmd/promote checks against the commit the render reported.
//
// Both artifacts get one tag, which sorts in commit order, as a Warehouse
// with lexical selection takes the greatest:
//
//	00001234-20261208T153000Z-ed03d08a1b2c
//	00001234.00000056-20261208T153000Z-ed03d08a1b2c-0123456789ab   with a site
//
// The first field is the number of commits in the distro commit's history,
// git rev-list --count, in eight digits, and with a site, after a dot, the
// site commit's; then the distro commit's committer time in UTC, its first
// 12 hex digits, and the site commit's. A descendant's count is greater, so a
// later commit sorts after an earlier one whatever their times: two commits
// in the same second, or a stale checkout with a later clock. A new distro
// commit sorts after any render of an older one, whatever its site commit,
// and a new site commit after the same distro commit with an older one. The
// limit: two commits neither of which is in the other's history, such as a
// break-glass commit on a laptop's branch and a merge on main, can have the
// same count, and then sort by committer time, the laptop's clock, which may
// be skewed. The promote step's check that a commit is on main and newer than
// the last promoted orders those.
//
// The registry is the cluster's Quay, or --registry <host>. The credentials
// are Docker's, $DOCKER_CONFIG/config.json or ~/.docker/config.json, or the
// Docker config file --registry-config names, such as the candidates+render
// robot's Secret, candidates-render, decoded. The registry's certificate is
// checked against the system's roots, which SSL_CERT_FILE replaces, for a
// cluster's private CA.
//
// It writes to stdout, as JSON, what the attestation names:
//
//	{
//	  "cluster": "<cluster>",
//	  "revision": "<the commit, 40 hex digits>",
//	  "source": "<the cluster's git source>",
//	  "site": {"revision": "<the site's commit>"},
//	  "tag": "<the tag of both artifacts>",
//	  "manifest": {"sha256": "<hex>", "tree": "<hex>"},
//	  "components": {"repository": "<host>/candidates/components", "digest": "sha256:<hex>", "size": <n>, "reference": "<repository>@<digest>"},
//	  "apps": {...}
//	}
//
// site is there only with a site directory. manifest is
// pass two's holos.manifest.json, the list of every file of the cluster's
// render, with the digest of its bytes, as its .sha256 sidecar holds, and its
// tree digest.
//
// The exit status is 1 if a step fails, and 0 otherwise.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

const usage = `usage: render [--holos <dir>]
       render [--holos <dir>] --site-dir <dir> --out <dir>
       render [--holos <dir>] --cluster <cluster> [--site-dir <dir>] [--registry <host>] [--registry-config <file>]

Renders the platform as holos/render.sh does, into holos/deploy. With
--site-dir, renders the clusters the site lists, with its files, into
--out, outside the checkout, and fails if their render holds an example
value (RFC 5737, RFC 3849, RFC 2606 or an example UUID). With --cluster, renders the
cluster into its components and apps artifacts, pushes both to its
candidates organization, and writes their digests to stdout as JSON.

Flags:
`

func main() {
	// An interrupt cancels ctx: each command gets SIGINT, and run returns,
	// removing the temporary module, before the process exits.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("interrupted: %w", err)
	}
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "render:", err)
		os.Exit(1)
	}
}

// options are run's flags.
type options struct {
	holos          string
	siteDir        string
	out            string
	cluster        string
	registry       string
	registryConfig string
}

func parse(args []string, stderr io.Writer, getenv func(string) string) (options, error) {
	var o options
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.holos, "holos", "holos", "the CUE module to render")
	fs.StringVar(&o.siteDir, "site-dir", getenv("HOLOS_SITE_DIR"), "a site directory, whose cue/ holds the files the site adds to the module (HOLOS_SITE_DIR)")
	fs.StringVar(&o.out, "out", "", "with --site-dir, the directory to render into, outside the git checkout")
	fs.StringVar(&o.cluster, "cluster", "", "render this cluster into its two artifacts and push them to its candidates organization")
	fs.StringVar(&o.registry, "registry", "", "with --cluster, the registry host to push to, in place of the cluster's Quay")
	fs.StringVar(&o.registryConfig, "registry-config", "", "with --cluster, a Docker config file of registry credentials, in place of Docker's own")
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
	switch {
	case o.cluster == "" && (o.registry != "" || o.registryConfig != ""):
		return o, errors.New("--registry and --registry-config need --cluster")
	case o.cluster != "" && o.out != "":
		return o, errors.New("--out is not taken with --cluster, which renders into a temporary directory and pushes")
	case o.cluster != "":
		return o, nil
	case o.siteDir != "" && o.out == "":
		return o, errors.New("--site-dir needs --out, a directory outside the git checkout to render into")
	case o.siteDir == "" && o.out != "":
		return o, errors.New("--out needs --site-dir; with no site, render writes holos/deploy")
	}
	return o, nil
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	o, err := parse(args, stderr, getenv)
	if err != nil {
		return err
	}
	r, err := newRenderer(o.holos, stderr)
	if err != nil {
		return err
	}
	if o.cluster != "" {
		push, err := registryTarget(o.registryConfig)
		if err != nil {
			return err
		}
		return r.renderArtifacts(ctx, artifactOptions{
			cluster:        o.cluster,
			siteDir:        o.siteDir,
			registry:       o.registry,
			registryConfig: o.registryConfig,
		}, push, stdout)
	}
	if o.siteDir == "" {
		return r.renderCheckout(ctx)
	}
	return r.renderSite(ctx, o.siteDir, o.out)
}
