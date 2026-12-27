package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
)

// # A cluster that a site commit does not change
//
// promote unchanged says whether a site commit changes what a cluster runs,
// for a cluster the site owns (siteowned.go). The render worker runs it before
// a render, since a site has several clusters and most of its commits change
// one:
//
//	go run ./cmd/promote unchanged --cluster marina --registry <the cluster's Quay host> \
//	  --trusted-registry-config trusted.json --site-source <url> --site <dir> --site-revision <commit>
//
// The cluster is unchanged where the site commit of the last promoted, the
// floor that newer-than-last-promoted reads from trusted's signed attestation,
// is on the first-parent line of the site's main, is the site commit or one of
// its ancestors, owns the cluster too, and holds the same render and the same
// pins of it, by the hashes of git's objects. A promotion would then copy the
// same files under a new digest, and Argo CD would sync every Application for
// nothing.
//
// A site commit that changes the site's source, cue/ or distro.commit, and no
// file of deploy/ is a change for every cluster. Its render may be forgotten,
// and the promotion refuses it then. One that renders some clusters and forgets
// this one is beyond what this can see: the site's own check of its render has
// to stop it.
//
// It promotes nothing, and nothing it says lets anything into trusted: a wrong
// answer leaves the cluster at what it runs. Anything it cannot tell is an
// error or a change, and the caller renders.

// unchangedResult is what promote unchanged writes to stdout, as JSON.
type unchangedResult struct {
	Cluster   string        `json:"cluster"`
	Site      string        `json:"site"`
	Unchanged bool          `json:"unchanged"`
	Detail    string        `json:"detail"`
	Last      *lastPromoted `json:"last"`
}

func unchanged(ctx context.Context, args []string, stdout, stderr io.Writer, d deps) error {
	fs := flag.NewFlagSet("promote unchanged", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cluster := fs.String("cluster", "", "the cluster")
	registry := fs.String("registry", "", "the host of the cluster's Quay")
	config := fs.String("trusted-registry-config", "", "a Docker config file with a credential that reads trusted")
	holos := fs.String("holos", "holos", "the CUE module, in a git checkout of the distro with its history")
	mainRef := fs.String("main", "origin/main", "main's head in the checkout, fetched")
	revision := fs.String("site-revision", "", "the site commit, a full hash")
	var siteSource, siteDir, siteMain string
	siteFlags(fs, &siteSource, &siteDir, &siteMain)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *cluster == "" || *registry == "" || siteSource == "" || siteDir == "" || !hexRevision.MatchString(*revision) {
		fs.Usage()
		return errors.New("unchanged needs --cluster, --registry, --site-source, --site and --site-revision, a full commit hash")
	}
	co, err := openCheckout(ctx, *holos)
	if err != nil {
		return err
	}
	site, err := openSite(ctx, siteSource, siteDir, siteMain)
	if err != nil {
		return err
	}
	trusted, err := registryOpener(*config, d.plainHTTP)
	if err != nil {
		return err
	}
	p := &promoter{co: co, registry: *registry, mainRef: *mainRef, trusted: trusted, stderr: stderr, site: site}
	res, err := p.unchanged(ctx, *cluster, *revision)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(res)
}

func (p *promoter) unchanged(ctx context.Context, cluster, siteRev string) (*unchangedResult, error) {
	mainRev, err := p.co.commitOf(ctx, p.mainRef)
	if err != nil {
		return nil, err
	}
	keys, err := p.committedKeys(ctx, mainRev)
	if err != nil {
		return nil, err
	}
	apps, err := p.trusted(p.registry + "/" + trustedOrg + "/apps")
	if err != nil {
		return nil, err
	}
	last, err := findLastPromoted(ctx, apps, keys, cluster, false, p.logf)
	if err != nil {
		return nil, err
	}
	res := &unchangedResult{Cluster: cluster, Site: siteRev, Last: last}
	if !hexRevision.MatchString(last.SiteRevision) {
		res.Detail = fmt.Sprintf("the last promoted, %s, names no site commit", last.Tag)
		return res, nil
	}
	siteMain, err := p.site.co.commitOf(ctx, p.site.mainRef)
	if err != nil {
		return nil, err
	}
	if err := descends(ctx, p.site.co, siteMain, last.SiteRevision, siteRev, last.Tag); err != nil {
		return nil, fmt.Errorf("the site: %w", err)
	}
	before, err := p.ownedObjects(ctx, last.SiteRevision, cluster)
	if err != nil {
		return nil, err
	}
	after, err := p.ownedObjects(ctx, siteRev, cluster)
	if err != nil {
		return nil, err
	}
	switch {
	case before == nil || after == nil:
		res.Detail = fmt.Sprintf("the site does not own %s at both %s, the last promoted's commit, and %s", cluster, short(last.SiteRevision), short(siteRev))
		return res, nil
	case *before != *after:
		res.Detail = fmt.Sprintf("the render or the pins of %s differ between %s, the last promoted's commit, and %s", cluster, short(last.SiteRevision), short(siteRev))
		return res, nil
	}
	alone, err := p.sourceAlone(ctx, last.SiteRevision, siteRev)
	if err != nil {
		return nil, err
	}
	if alone {
		res.Detail = fmt.Sprintf("the site's source differs between %s, the last promoted's commit, and %s, and nothing in deploy/ does", short(last.SiteRevision), short(siteRev))
		return res, nil
	}
	res.Unchanged = true
	res.Detail = fmt.Sprintf("the render and the pins of %s are the same at %s, the last promoted's commit, and %s", cluster, short(last.SiteRevision), short(siteRev))
	return res, nil
}

// objects are the hashes of the git objects that hold a cluster's committed
// render, a tree, and its pins, a file.
type objects struct{ render, pins string }

// ownedObjects are the objects of cluster at the site commit rev, or nil where
// the site does not own the cluster there.
func (p *promoter) ownedObjects(ctx context.Context, rev, cluster string) (*objects, error) {
	files, err := p.site.co.tree(ctx, rev, "cue")
	if err != nil {
		return nil, fmt.Errorf("the site's files at %s: %w", short(rev), err)
	}
	owned, err := siteOwns(files, cluster)
	if err != nil {
		return nil, fmt.Errorf("the site's clusters at %s: %w", short(rev), err)
	}
	if !owned {
		return nil, nil
	}
	render, err := p.site.co.objectOf(ctx, rev, siteRenderPrefix+cluster)
	if err != nil {
		return nil, err
	}
	pins, err := p.site.co.objectOf(ctx, rev, sitePinsDir+cluster+".cue")
	if err != nil {
		return nil, err
	}
	return &objects{render: render, pins: pins}, nil
}

// sourceAlone reports whether the site's source, cue/ or distro.commit, differs
// between two commits whose deploy/ is the same.
func (p *promoter) sourceAlone(ctx context.Context, before, after string) (bool, error) {
	var differ [3]bool
	for i, path := range []string{"deploy", "cue", sitePinFile} {
		a, err := p.site.co.objectOf(ctx, before, path)
		if err != nil {
			return false, err
		}
		b, err := p.site.co.objectOf(ctx, after, path)
		if err != nil {
			return false, err
		}
		differ[i] = a != b
	}
	return !differ[0] && (differ[1] || differ[2]), nil
}
