package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// # A cluster the site owns
//
// A site may own a cluster: the site commit holds the cluster's pins and its
// whole render, and the distro commit holds neither. The site commit says so
// in its cue/, in a file of package holos, on a line of its own at the top
// level, as it lists its clusters (sitecomponents.go):
//
//	site: clusters: ["marina"]
//	site: owns: ["marina"]
//
// For such a cluster:
//
//   - the committed render is the site commit's, deploy/clusters/<cluster>/
//     from its root, laid out as the distro's holos/deploy/clusters/<cluster>/
//     is. checkRender compares it with both artifacts as it compares a
//     distro render of a cluster with no site: the components byte for byte,
//     and the Applications and AppProjects, decoded, but for where they sync
//     from. No example value is replaced and no file is added;
//   - the pins are the site commit's cue/pins/, joined with the distro
//     commit's holos/pins/, which holds their schema.
//
// One signed commit then decides what the cluster runs, the site's, where two
// must agree on any other cluster. The distro commit still decides whether a
// site may own a cluster: a cluster is never in both places. promote refuses
// a cluster that the site owns while the distro commit holds a render of it
// or its pins file, and one that neither commit holds, and never falls back
// from one commit to the other. A list in another form, such as
// site: {owns: [...]}, is an error where promote finds it and owns nothing
// where it does not (siteLists).
//
// Every other gate is as for any render with a site directory: both commits
// are signed and on their mains, both descend from the floor's, and the tag
// names both.

// sitePinsDir is where a site commit holds pins, from its root.
const sitePinsDir = "cue/pins/"

// renderHome is the commit that holds a cluster's committed render and its
// pins: the distro's, or the site's for a cluster the site owns.
type renderHome struct {
	co      *checkout
	source  string // the repository's URL
	rev     string
	pinsDir string // the pins package's directory from the checkout's root
	site    bool
}

// pinsFile is the cluster's pins, by their path from the checkout's root.
func (h renderHome) pinsFile(cluster string) string { return h.pinsDir + cluster + ".cue" }

// homeOf is the home of the candidate's cluster. It is an error where the
// site owns the cluster and holds no pins file of it, or the distro commit
// still holds its render or its pins file.
func (p *promoter) homeOf(ctx context.Context, c candidate) (renderHome, error) {
	distro := renderHome{co: p.co, source: p.source, rev: c.Revision, pinsDir: p.co.prefix + "pins/"}
	if c.Site == nil {
		return distro, nil
	}
	files, err := p.site.co.tree(ctx, c.Site.Revision, "cue")
	if err != nil {
		return renderHome{}, fmt.Errorf("the site's files at %s: %w", short(c.Site.Revision), err)
	}
	owned, err := siteOwns(files, c.Cluster)
	if err != nil {
		return renderHome{}, fmt.Errorf("the site's clusters at %s: %w", short(c.Site.Revision), err)
	}
	if !owned {
		return distro, nil
	}
	site := renderHome{co: p.site.co, source: p.site.source, rev: c.Site.Revision, pinsDir: sitePinsDir, site: true}
	if _, ok := files[site.pinsFile(c.Cluster)]; !ok {
		return renderHome{}, fmt.Errorf("the site owns %s, but its commit %s holds no %s", c.Cluster, short(site.rev), site.pinsFile(c.Cluster))
	}
	both, err := p.co.tree(ctx, c.Revision, p.co.prefix+"deploy/clusters/"+c.Cluster, distro.pinsFile(c.Cluster))
	if err != nil {
		return renderHome{}, fmt.Errorf("the distro's files of %s at %s: %w", c.Cluster, short(c.Revision), err)
	}
	if len(both) > 0 {
		return renderHome{}, fmt.Errorf("the site owns %s, but the distro commit %s still holds %s: a cluster is never in both", c.Cluster, short(c.Revision), sortedKeys(both)[0])
	}
	return site, nil
}

// siteOwns reports whether the site's files, by their paths from its root at
// the site commit, list cluster in site: owns. It is an error where they do
// not list it in site: clusters too.
func siteOwns(files map[string][]byte, cluster string) (bool, error) {
	lists, err := siteLists(files)
	if err != nil {
		return false, err
	}
	if !slices.Contains(lists["owns"], cluster) {
		return false, nil
	}
	if !slices.Contains(lists["clusters"], cluster) {
		return false, fmt.Errorf("site: owns names %s, which site: clusters does not", cluster)
	}
	return true, nil
}

// addPins writes the home's pins into dir, which holds the distro's. As a
// render does, it takes every file but a README.md, and refuses one the
// distro has.
func (h renderHome) addPins(ctx context.Context, dir string) error {
	files, err := h.co.tree(ctx, h.rev, h.pinsDir)
	if err != nil {
		return fmt.Errorf("the site's pins at %s: %w", short(h.rev), err)
	}
	for _, p := range sortedKeys(files) {
		if path.Base(p) == "README.md" {
			continue
		}
		header := &tar.Header{Name: strings.TrimPrefix(p, h.pinsDir), Typeflag: tar.TypeReg}
		err := writeEntry(bytes.NewReader(files[p]), header, dir)
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("the site's %s is a file of the distro's pins too", p)
		}
		if err != nil {
			return fmt.Errorf("the site's %s: %w", p, err)
		}
	}
	return nil
}
