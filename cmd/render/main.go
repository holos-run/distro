// Command render renders the platform, the CUE module in holos/, from the
// repository's root:
//
//	go run ./cmd/render
//	go run ./cmd/render --site-dir <dir> --out <dir>
//
// With no flag it does what holos/render.sh does, in the same order, so a
// render that cannot work stops before anything is written:
//
//  1. holos/tools.sh check: holos, cue, helm and kubectl are the versions
//     deploy/ is rendered with. The tools tools.sh installed, in .tools/bin
//     at the repository's root, come first on PATH, for holos too, which runs
//     helm and kubectl itself.
//  2. cue vet ./..., in holos/, because the render does not report every
//     error in clusters.cue or projects/.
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
//	<dir>/cue/<d>/.../*.cue  any other CUE file, in the module's directory <d>
//
// Only the CUE files are taken: every *.cue file under cue/, at any depth, at
// the same path below the module's root. Any other file there, such as
// cue/README.md, is left out, even where the module has its path. A CUE file
// adds to the module and never replaces one of its files: a site CUE file
// whose path the module already has is refused, and so is anything under
// deploy/ or cue.mod/. A site with no CUE file is refused. A site directory
// in the git checkout, or whose cue/ is, links resolved, is refused: a site's
// values are never in a checkout.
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
// directory, and adds the site's CUE files there. The copy holds no link into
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
//     RFC 3849's, 2001:db8::/32, or a name RFC 2606 reserves for examples,
//     under example.com, example.net or example.org, or in the TLDs .example
//     and .test.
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

Renders the platform as holos/render.sh does, into holos/deploy. With
--site-dir, renders the clusters the site lists, with its CUE files, into
--out, outside the checkout, and fails if their render holds an example
value (RFC 5737, RFC 3849 or RFC 2606).

Flags:
`

func main() {
	// An interrupt cancels ctx: each command gets SIGINT, and run returns,
	// removing the temporary module, before the process exits.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stderr, os.Getenv)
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
	holos   string
	siteDir string
	out     string
}

func parse(args []string, stderr io.Writer, getenv func(string) string) (options, error) {
	var o options
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&o.holos, "holos", "holos", "the CUE module to render")
	fs.StringVar(&o.siteDir, "site-dir", getenv("HOLOS_SITE_DIR"), "a site directory, whose cue/ holds the site's CUE files (HOLOS_SITE_DIR)")
	fs.StringVar(&o.out, "out", "", "with --site-dir, the directory to render into, outside the git checkout")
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
	case o.siteDir != "" && o.out == "":
		return o, errors.New("--site-dir needs --out, a directory outside the git checkout to render into")
	case o.siteDir == "" && o.out != "":
		return o, errors.New("--out needs --site-dir; with no site, render writes holos/deploy")
	}
	return o, nil
}

func run(ctx context.Context, args []string, stderr io.Writer, getenv func(string) string) error {
	o, err := parse(args, stderr, getenv)
	if err != nil {
		return err
	}
	r, err := newRenderer(o.holos, stderr)
	if err != nil {
		return err
	}
	if o.siteDir == "" {
		return r.renderCheckout(ctx)
	}
	return r.renderSite(ctx, o.siteDir, o.out)
}
