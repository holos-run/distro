package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"

	"go.holos.run/distro/internal/verifypins"
)

// candidate is cmd/render --cluster's output, what it pushed to candidates.
type candidate struct {
	Cluster  string `json:"cluster"`
	Revision string `json:"revision"`
	Source   string `json:"source"`
	Site     *struct {
		Revision string `json:"revision"`
	} `json:"site,omitempty"`
	Tag        string         `json:"tag"`
	Manifest   manifestDigest `json:"manifest"`
	Components artifactRef    `json:"components"`
	Apps       artifactRef    `json:"apps"`
}

type manifestDigest struct {
	SHA256 string `json:"sha256"`
	Tree   string `json:"tree"`
}

type artifactRef struct {
	Repository string `json:"repository"`
	Digest     string `json:"digest"`
	Size       int64  `json:"size"`
	Reference  string `json:"reference"`
}

// The organizations of a cluster's Quay (Promotion, holos/components/promotion.cue).
const (
	candidatesOrg = "candidates"
	trustedOrg    = "trusted"
)

// The annotations cmd/render writes on an artifact's manifest.
const (
	artifactType         = "application/vnd.holos.platform.v1"
	revisionAnnotation   = ocispec.AnnotationRevision
	sourceAnnotation     = ocispec.AnnotationSource
	clusterAnnotation    = "run.holos.distro.cluster"
	artifactAnnotation   = "run.holos.distro.artifact"
	componentsAnnotation = "run.holos.distro.components"
	siteAnnotation       = "run.holos.distro.site"
)

// The gates, in the order they run.
const (
	gateMain        = "main-head"
	gateCandidate   = "candidate"
	gateCommitted   = "committed-render"
	gateSigned      = "signed-commit"
	gateOnMain      = "on-main"
	gateNewer       = "newer-than-last-promoted"
	gateTrustedTag  = "trusted-tag"
	gatePins        = "pins"
	gateAttestation = "attestation"

	// The site gates, for a candidate rendered with a site directory, run
	// after on-main.
	gateSiteSigned = "site-signed-commit"
	gateSiteOnMain = "site-on-main"
	gateSitePin    = "site-pin"
)

// pinsVerifier is verify-pins over a module's pins and a rendered tree, a
// directory per cluster.
type pinsVerifier func(ctx context.Context, holosDir, deployDir string, stdout io.Writer) ([]verifypins.Image, error)

// promoter promotes one candidate.
type promoter struct {
	co *checkout
	// source is the cluster's git source and registry its Quay's host, which
	// the worker or break-glass gives, never the candidate: a candidate
	// that names another is refused.
	source     string
	registry   string
	mainRef    string
	key        *ecdsa.PrivateKey
	candidates opener
	trusted    opener
	pins       pinsVerifier
	stderr     io.Writer
	now        func() time.Time
	invocation string
	// allowNoFloor promotes with no floor to order against: the first
	// promotion to a cluster, or the first after a key rotation.
	allowNoFloor bool
	// site is the site directory's repository the cluster renders with, or
	// nil for a cluster that renders without one.
	site *siteRepo
}

// siteRepo is the repository of the site directory a cluster renders with:
// its URL, which the worker or break-glass gives, never the candidate, and
// a full clone of it with its main fetched, which promote reads git objects
// from alone.
type siteRepo struct {
	co      *checkout
	source  string
	mainRef string
}

// siteRev is the candidate's site commit, or empty for a render with no
// site directory.
func (c candidate) siteRev() string {
	if c.Site == nil {
		return ""
	}
	return c.Site.Revision
}

func (p *promoter) logf(format string, args ...any) {
	fmt.Fprintf(p.stderr, "promote: "+format+"\n", args...)
}

// result is what promote writes to stdout, as JSON, whether it promoted or
// refused.
type result struct {
	Cluster         string        `json:"cluster"`
	Revision        string        `json:"revision"`
	Tag             string        `json:"tag"`
	Main            string        `json:"main"`
	Builder         string        `json:"builder,omitempty"`
	Promoted        bool          `json:"promoted"`
	AlreadyPromoted bool          `json:"alreadyPromoted,omitempty"`
	Last            *lastPromoted `json:"last"`
	Gates           []gateResult  `json:"gates"`
	// RetryAt is when the same promotion may pass, for a refusal by the pins
	// gate alone that GitHub's rate limit alone caused.
	RetryAt    *time.Time        `json:"retryAt,omitempty"`
	Components *promotedArtifact `json:"components,omitempty"`
	Apps       *promotedArtifact `json:"apps,omitempty"`
}

type gateResult struct {
	Gate   string `json:"gate"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type promotedArtifact struct {
	Repository  string `json:"repository"`
	Digest      string `json:"digest"`
	Reference   string `json:"reference"`
	Attestation string `json:"attestation"`
}

// refusedError is promote's error when a gate failed; nothing was copied.
type refusedError []gateResult

func (r refusedError) Error() string {
	var s []string
	for _, g := range r {
		s = append(s, fmt.Sprintf("%s: %s", g.Gate, g.Detail))
	}
	return "refused, nothing copied: " + strings.Join(s, "; ")
}

// clusterName is a cluster's name, which is a directory of a committed render.
var clusterName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

var hexRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)

// artifactState is what the gates learn of one of the two artifacts.
type artifactState struct {
	kind      string
	candRepo  string
	trustRepo string
	desc      ocispec.Descriptor
	manifest  ocispec.Manifest
	src, dst  repository
	att       *attestation
	statement statement
	layer     []byte // the one layer, fetched and checked against its digest
}

// promote runs the gates on c and, if every one passes, copies both
// artifacts to trusted with their attestations. It returns the result,
// and a refusedError if a gate failed.
func (p *promoter) promote(ctx context.Context, c candidate) (*result, error) {
	res := &result{Cluster: c.Cluster, Revision: c.Revision, Tag: c.Tag}
	started := p.now()
	gate := func(name string, err error, ok string) bool {
		g := gateResult{Gate: name, Passed: err == nil, Detail: ok}
		if err != nil {
			g.Detail = err.Error()
			p.logf("gate %s: FAILED: %s", name, g.Detail)
		} else {
			p.logf("gate %s: passed: %s", name, ok)
		}
		res.Gates = append(res.Gates, g)
		return err == nil
	}
	skip := func(name, why string) {
		res.Gates = append(res.Gates, gateResult{Gate: name, Passed: false, Detail: "not run: " + why})
		p.logf("gate %s: not run: %s", name, why)
	}

	mainRev, err := p.co.commitOf(ctx, p.mainRef)
	if err != nil {
		return nil, err
	}
	res.Main = mainRev
	keys, err := p.committedKeys(ctx, mainRev)
	if err != nil {
		return nil, err
	}
	if k := keyFor(keys, p.key); k != nil {
		res.Builder = k.name
	}

	// Main's head is the trust root: the keys are read from it. It must be
	// the head the cluster's source names now, and signed by a key in
	// signing-keys/ as it holds them, as Argo CD checks a head.
	gate(gateMain, p.checkMain(ctx, p.source, mainRev), fmt.Sprintf("%s is main's head in %s, signed by a key in %s%s/", mainRev, p.source, p.co.prefix, signingKeysDir))

	// The candidate: the render's output, checked against the registry and
	// the checkout, so nothing below trusts what a writer to candidates
	// says.
	arts, host, candErr := p.checkCandidate(ctx, c)
	candOK := gate(gateCandidate, candErr, fmt.Sprintf("%s and %s at %s are the render of %s, tagged %s", arts.comps().desc.Digest, arts.apps().desc.Digest, c.Tag, c.Revision, c.Tag))
	revKnown := hexRevision.MatchString(c.Revision)
	if revKnown {
		if _, err := p.co.commitOf(ctx, c.Revision); err != nil {
			revKnown = false
		}
	}

	// The render: both artifacts' files are the committed render of the
	// cluster, at the revision or, for a cluster the site owns, at the site
	// commit, read from git, so a render step that lied cannot put anything
	// else in trusted.
	var home renderHome
	if candOK {
		var detail string
		if home, err = p.homeOf(ctx, c); err == nil {
			detail, err = p.checkCommitted(ctx, c, home, arts, host)
		}
		candOK = gate(gateCommitted, err, detail)
	} else {
		skip(gateCommitted, "the candidate did not pass")
	}

	// The source commit.
	if revKnown {
		fpr, err := p.co.verifyCommit(ctx, mainRev, c.Revision)
		gate(gateSigned, err, fmt.Sprintf("%s is signed by %s, a key in %s%s/ at main", c.Revision, fpr, p.co.prefix, signingKeysDir))
		gate(gateOnMain, p.checkOnMain(ctx, c.Revision, mainRev), fmt.Sprintf("%s is on the first-parent line of %s, main's head %s", c.Revision, p.mainRef, mainRev))
	} else {
		skip(gateSigned, fmt.Sprintf("the commit %q is not in %s", c.Revision, p.co.top))
		skip(gateOnMain, fmt.Sprintf("the commit %q is not in %s", c.Revision, p.co.top))
	}

	// The site commit, for a render with a site directory: signed by a key
	// the distro's main commits, as a distro commit is, on the first-parent
	// line of the site's main, and pinning the candidate's distro commit.
	if c.Site != nil || p.site != nil {
		if why := p.siteUnknown(ctx, c); why != "" {
			skip(gateSiteSigned, why)
			skip(gateSiteOnMain, why)
			skip(gateSitePin, why)
		} else {
			for _, g := range p.siteGates(ctx, mainRev, c.Site.Revision, c.Revision) {
				gate(g.Gate, g.err, g.Detail)
			}
		}
	}

	// The order: the last promoted, by the attestation in trusted.
	trustedApps, err := p.trusted(p.registry + "/" + trustedOrg + "/apps")
	if err != nil {
		return nil, err
	}
	switch {
	case !revKnown:
		skip(gateNewer, fmt.Sprintf("the commit %q is not in %s", c.Revision, p.co.top))
	default:
		last, already, detail, err := p.checkNewer(ctx, trustedApps, keys, c, arts, mainRev)
		res.Last = last
		res.AlreadyPromoted = err == nil && already
		gate(gateNewer, err, detail)
	}

	// The tag in trusted: a tag names one render, and is never moved.
	if candOK {
		gate(gateTrustedTag, p.checkTrustedTag(ctx, arts, c.Tag), fmt.Sprintf("%s in trusted is free or names the same artifacts", c.Tag))
	} else {
		skip(gateTrustedTag, "the candidate did not pass")
	}

	// The pins: verify-pins over the cluster's committed pins and the
	// components artifact's files.
	var images []verifypins.Image
	var limit *verifypins.RateLimitedError
	if candOK && revKnown {
		images, err = p.checkPins(ctx, c, home, arts.comps())
		errors.As(err, &limit)
		gate(gatePins, err, fmt.Sprintf("verify-pins passed on %s's pins at %s and the components artifact", c.Cluster, short(home.rev)))
	} else {
		skip(gatePins, "the candidate did not pass")
	}

	// The attestations: signed with the key, and verified with a committed
	// public key read from main.
	if candOK && revKnown {
		gate(gateAttestation, p.attest(ctx, c, home, arts, keys, images, started), fmt.Sprintf("both attestations verify with %s%s", p.co.prefix, keyPath(res.Builder)))
	} else {
		skip(gateAttestation, "the candidate did not pass")
	}

	var failed refusedError
	for _, g := range res.Gates {
		if !g.Passed {
			failed = append(failed, g)
		}
	}
	if len(failed) > 0 {
		if limit != nil && len(failed) == 1 {
			until := limit.Until.UTC()
			res.RetryAt = &until
		}
		return res, failed
	}

	// The copy: components first, then apps, which names it, so a tag in
	// apps always has its components in trusted.
	for _, a := range arts {
		// Quay answers the referrers of a manifest it does not hold with
		// 400 MANIFEST_INVALID, so look only once trusted holds it.
		var existing *verified
		held, err := a.dst.Exists(ctx, a.desc)
		if err != nil {
			return res, fmt.Errorf("looking for %s@%s: %w", a.trustRepo, a.desc.Digest, err)
		}
		if held {
			if existing, _, _, err = findAttestation(ctx, a.dst, a.desc, keys, attests(c, a.kind)); err != nil {
				return res, err
			}
		}
		att := a.att
		if existing != nil {
			p.logf("%s@%s already has an attestation by the %s key; pushing no other", a.trustRepo, a.desc.Digest, existing.key.name)
			att = nil
		}
		p.logf("copy %s@%s to %s:%s", a.candRepo, a.desc.Digest, a.trustRepo, c.Tag)
		if err := copyArtifact(ctx, a.src, a.dst, a.desc, att, c.Tag); err != nil {
			return res, fmt.Errorf("the %s artifact: %w", a.kind, err)
		}
	}
	// Read back what trusted holds.
	for _, a := range arts {
		desc, err := a.dst.Resolve(ctx, c.Tag)
		if err != nil {
			return res, fmt.Errorf("resolving %s:%s after the copy: %w", a.trustRepo, c.Tag, err)
		}
		if desc.Digest != a.desc.Digest {
			return res, fmt.Errorf("%s:%s names %s after the copy, not %s", a.trustRepo, c.Tag, desc.Digest, a.desc.Digest)
		}
		v, ref, skipped, err := findAttestation(ctx, a.dst, desc, keys, attests(c, a.kind))
		if err != nil {
			return res, err
		}
		if v == nil {
			return res, fmt.Errorf("%s@%s has no attestation verified with a committed key after the copy: %s", a.trustRepo, desc.Digest, strings.Join(skipped, "; "))
		}
		pa := &promotedArtifact{Repository: a.trustRepo, Digest: desc.Digest.String(), Reference: a.trustRepo + "@" + desc.Digest.String(), Attestation: ref.Digest.String()}
		if a.kind == "components" {
			res.Components = pa
		} else {
			res.Apps = pa
		}
	}
	res.Promoted = true
	return res, nil
}

func keyPath(builder string) string {
	for _, k := range attestationKeys {
		if k.name == builder {
			return attestationKeysDir + "/" + k.file
		}
	}
	return attestationKeysDir + "/"
}

// attestationKeysDir holds the committed public keys of attestations, from
// the module's root.
const attestationKeysDir = "attestation-keys"

// retiredKeysDir holds the retired attestation keys, each named
// <builder>-<date>.pub, which verify and never sign.
const retiredKeysDir = attestationKeysDir + "/retired"

// committedKeys reads the attestation public keys main holds at mainRev: the
// current key of each builder, then every retired key.
func (p *promoter) committedKeys(ctx context.Context, mainRev string) ([]committedKey, error) {
	var keys []committedKey
	for _, k := range attestationKeys {
		file := attestationKeysDir + "/" + k.file
		data, err := p.co.show(ctx, mainRev, file)
		if err != nil {
			return nil, fmt.Errorf("main, at %s, has no %s%s: %w", mainRev, p.co.prefix, file, err)
		}
		pub, err := parsePublicKey(data)
		if err != nil {
			return nil, fmt.Errorf("%s%s at %s: %w", p.co.prefix, file, mainRev, err)
		}
		keys = append(keys, committedKey{name: k.name, builder: k.builder, path: p.co.prefix + file, pub: pub})
	}
	files, err := p.co.list(ctx, mainRev, retiredKeysDir)
	if err != nil {
		return nil, fmt.Errorf("listing %s%s at %s: %w", p.co.prefix, retiredKeysDir, mainRev, err)
	}
	for _, file := range files {
		base := path.Base(file)
		if !strings.HasSuffix(base, ".pub") {
			continue
		}
		var k *committedKey
		for _, a := range attestationKeys {
			if strings.HasPrefix(base, a.name+"-") {
				k = &committedKey{name: a.name, builder: a.builder, path: p.co.prefix + file, retired: true}
			}
		}
		if k == nil {
			return nil, fmt.Errorf("%s%s at %s is not named <builder>-<date>.pub, with builder worker or breakglass", p.co.prefix, file, mainRev)
		}
		data, err := p.co.show(ctx, mainRev, file)
		if err != nil {
			return nil, fmt.Errorf("reading %s%s at %s: %w", p.co.prefix, file, mainRev, err)
		}
		if k.pub, err = parsePublicKey(data); err != nil {
			return nil, fmt.Errorf("%s%s at %s: %w", p.co.prefix, file, mainRev, err)
		}
		keys = append(keys, *k)
	}
	return keys, nil
}

type artifacts []*artifactState

func (a artifacts) comps() *artifactState {
	if len(a) > 0 {
		return a[0]
	}
	return &artifactState{}
}

func (a artifacts) apps() *artifactState {
	if len(a) > 1 {
		return a[1]
	}
	return &artifactState{}
}

// checkCandidate checks the candidate against the registry and the
// checkout: both repositories are <host>/candidates/<name> on one host, the
// tag names the digests the render reported in each, each manifest is
// cmd/render's artifact of the cluster at the revision, the apps artifact
// names the components artifact, and the tag is the one cmd/render gives
// the revision. It returns both artifacts, components first.
func (p *promoter) checkCandidate(ctx context.Context, c candidate) (artifacts, string, error) {
	arts := artifacts{
		{kind: "components", candRepo: c.Components.Repository},
		{kind: "apps", candRepo: c.Apps.Repository},
	}
	switch {
	case c.Site != nil && p.site == nil:
		return arts, "", errors.New("the candidate is a render with a site directory, and promote was given none: name the site's repository and its checkout with --site-source and --site")
	case c.Site == nil && p.site != nil:
		return arts, "", fmt.Errorf("the candidate is a render with no site directory, and the cluster renders with %s's", p.site.source)
	case c.Site != nil && !hexRevision.MatchString(c.Site.Revision):
		return arts, "", fmt.Errorf("the site revision %q is not a full commit hash", c.Site.Revision)
	case c.Site != nil:
		if _, err := p.site.co.commitOf(ctx, c.Site.Revision); err != nil {
			return arts, "", fmt.Errorf("the site commit %s is not in the site's checkout: %w", c.Site.Revision, err)
		}
	}
	if c.Cluster == "" {
		return arts, "", errors.New("the candidate names no cluster")
	}
	if !clusterName.MatchString(c.Cluster) {
		return arts, "", fmt.Errorf("the candidate's cluster %q is not a cluster's name", c.Cluster)
	}
	if c.Source != p.source {
		return arts, "", fmt.Errorf("the candidate names the source %q, not the cluster's, %s", c.Source, p.source)
	}
	if !hexRevision.MatchString(c.Revision) {
		return arts, "", fmt.Errorf("the revision %q is not a full commit hash", c.Revision)
	}
	var host string
	for _, a := range arts {
		h, rest, _ := strings.Cut(a.candRepo, "/")
		if rest != candidatesOrg+"/"+a.kind {
			return arts, "", fmt.Errorf("the %s repository %q is not <host>/%s/%s", a.kind, a.candRepo, candidatesOrg, a.kind)
		}
		if h != p.registry {
			return arts, "", fmt.Errorf("the %s repository %q is not on the cluster's registry, %s", a.kind, a.candRepo, p.registry)
		}
		host = h
		a.trustRepo = host + "/" + trustedOrg + "/" + a.kind
	}
	for i, ref := range []artifactRef{c.Components, c.Apps} {
		a := arts[i]
		var err error
		if a.src, err = p.candidates(a.candRepo); err != nil {
			return arts, host, err
		}
		if a.dst, err = p.trusted(a.trustRepo); err != nil {
			return arts, host, err
		}
		desc, err := a.src.Resolve(ctx, c.Tag)
		if err != nil {
			return arts, host, fmt.Errorf("resolving %s:%s: %w", a.candRepo, c.Tag, err)
		}
		if desc.Digest.String() != ref.Digest {
			return arts, host, fmt.Errorf("%s:%s names %s, not the render's %s", a.candRepo, c.Tag, desc.Digest, ref.Digest)
		}
		if desc.MediaType != ocispec.MediaTypeImageManifest {
			return arts, host, fmt.Errorf("%s:%s is a %s, not an image manifest", a.candRepo, c.Tag, desc.MediaType)
		}
		a.desc = ocispec.Descriptor{MediaType: desc.MediaType, Digest: desc.Digest, Size: desc.Size}
		m, _, err := fetchManifest(ctx, a.src, a.desc)
		if err != nil {
			return arts, host, fmt.Errorf("%s@%s: %w", a.candRepo, desc.Digest, err)
		}
		a.manifest = m
		want := map[string]string{
			revisionAnnotation: c.Revision,
			sourceAnnotation:   p.source,
			clusterAnnotation:  c.Cluster,
			artifactAnnotation: a.kind,
		}
		if a.kind == "apps" {
			want[componentsAnnotation] = c.Components.Digest
		}
		// A render with a site directory names its site commit, and one
		// without names none.
		want[siteAnnotation] = c.siteRev()
		for k, v := range want {
			if got := m.Annotations[k]; got != v {
				return arts, host, fmt.Errorf("%s@%s has %s %q, not %q", a.candRepo, desc.Digest, k, got, v)
			}
		}
		if m.ArtifactType != artifactType || len(m.Layers) != 1 || m.Layers[0].MediaType != ocispec.MediaTypeImageLayerGzip {
			return arts, host, fmt.Errorf("%s@%s is not cmd/render's artifact: artifact type %q with %d layers", a.candRepo, desc.Digest, m.ArtifactType, len(m.Layers))
		}
		// The copy takes every node the manifest names: it must name its
		// empty config and its layer, and no subject.
		if m.Subject != nil {
			return arts, host, fmt.Errorf("%s@%s has a subject, %s; cmd/render's artifact has none", a.candRepo, desc.Digest, m.Subject.Digest)
		}
		if m.Config.MediaType != ocispec.MediaTypeEmptyJSON || m.Config.Digest != digest.FromBytes(emptyConfig) || m.Config.Size != int64(len(emptyConfig)) {
			return arts, host, fmt.Errorf("%s@%s's config is %s %s, not the empty config", a.candRepo, desc.Digest, m.Config.MediaType, m.Config.Digest)
		}
		if m.Layers[0].Size > maxLayer {
			return arts, host, fmt.Errorf("%s@%s's layer is %d bytes", a.candRepo, desc.Digest, m.Layers[0].Size)
		}
		if a.layer, err = content.FetchAll(ctx, a.src, m.Layers[0]); err != nil {
			return arts, host, fmt.Errorf("fetching %s@%s's layer: %w", a.candRepo, desc.Digest, err)
		}
	}
	// The two layers are the cluster's render: their files, at
	// clusters/<cluster>/<path>, give the tree digest of the render's
	// holos.manifest.json.
	var entries []treeEntry
	for _, a := range arts {
		es, err := layerEntries(a.layer)
		if err != nil {
			return arts, host, fmt.Errorf("the %s artifact's layer: %w", a.kind, err)
		}
		for _, e := range es {
			e.path = "clusters/" + c.Cluster + "/" + e.path
			entries = append(entries, e)
		}
	}
	if got := treeDigest(entries); got != c.Manifest.Tree {
		return arts, host, fmt.Errorf("the files of the two artifacts have the tree digest %s, not the render's holos.manifest.json's %s", got, c.Manifest.Tree)
	}
	var siteCo *checkout
	if c.Site != nil {
		siteCo = p.site.co
	}
	tag, err := p.co.expectedTag(ctx, c.Revision, siteCo, c.siteRev())
	if err != nil {
		return arts, host, fmt.Errorf("the commit %s: %w", c.Revision, err)
	}
	if tag != c.Tag {
		return arts, host, fmt.Errorf("the tag %s is not cmd/render's tag of %s, %s", c.Tag, c.Revision, tag)
	}
	return arts, host, nil
}

// checkCommitted checks both artifacts' files against the committed render
// of the cluster in home (checkRender). A cluster the site owns must match
// the site's committed render at every byte. For any other render with a site
// directory, a file may differ from the committed one where it holds an
// example value, by a value of the site's files at the site commit, read
// from git objects of the site's checkout (substitute.go). It returns the
// gate's detail: which commits, and how many example values were replaced,
// never which.
func (p *promoter) checkCommitted(ctx context.Context, c candidate, home renderHome, arts artifacts, host string) (string, error) {
	committed, err := home.co.committedTree(ctx, home.rev, c.Cluster)
	if err != nil {
		switch {
		case home.site:
			return "", fmt.Errorf("the site owns %s: %w", c.Cluster, err)
		case c.Site != nil:
			return "", fmt.Errorf("%w, and the site commit %s does not list it in site: owns", err, short(c.Site.Revision))
		}
		return "", err
	}
	comps, err := layerFiles(arts.comps().layer)
	if err != nil {
		return "", fmt.Errorf("the components artifact's layer: %w", err)
	}
	apps, err := layerFiles(arts.apps().layer)
	if err != nil {
		return "", fmt.Errorf("the apps artifact's layer: %w", err)
	}
	var sub *substitution
	var values *siteValues
	if c.Site != nil && !home.site {
		files, err := p.site.co.tree(ctx, c.Site.Revision, "network.json", "clusters/"+c.Cluster, "cue", siteRenderPrefix+c.Cluster+"/components")
		if err != nil {
			return "", fmt.Errorf("the site's files at %s: %w", short(c.Site.Revision), err)
		}
		values, sub = readSiteValues(files, c.Cluster), newSubstitution()
		if sub.components, err = siteComponents(files, c.Cluster); err != nil {
			return "", fmt.Errorf("the site's components at %s: %w", short(c.Site.Revision), err)
		}
		if len(sub.components) > 0 {
			// The distro commit's registry and components, which say whether
			// a name is free for a site's own component (checkSiteNames).
			reg, err := p.co.tree(ctx, c.Revision, p.co.prefix+"registry.cue")
			if err != nil {
				return "", fmt.Errorf("the registry at %s: %w", short(c.Revision), err)
			}
			mod := map[string][]byte{}
			for _, name := range sortedKeys(sub.components) {
				files, err := p.co.tree(ctx, c.Revision, p.co.prefix+"components/"+name)
				if err != nil {
					return "", fmt.Errorf("the module's components at %s: %w", short(c.Revision), err)
				}
				for f, data := range files {
					mod[strings.TrimPrefix(f, p.co.prefix)] = data
				}
			}
			if err := checkSiteNames(sub.components, reg[p.co.prefix+"registry.cue"], mod, committed); err != nil {
				return "", fmt.Errorf("the site's components at %s: %w", short(c.Site.Revision), err)
			}
		}
	}
	trusted := "oci://" + host + "/" + trustedOrg + "/"
	err = checkRender(committed, comps, apps, renderTarget{
		cluster:       c.Cluster,
		source:        p.source,
		deployPrefix:  p.co.prefix + "deploy/clusters/" + c.Cluster + "/",
		componentsURL: trusted + "components",
		appsURL:       trusted + "apps",
		digest:        arts.comps().desc.Digest.String(),
	}, sub)
	if err != nil {
		return "", err
	}
	if home.site {
		return fmt.Sprintf("both artifacts are the site's committed render of %s, which it owns, at %s, %s%s/", c.Cluster, short(home.rev), siteRenderPrefix, c.Cluster), nil
	}
	detail := fmt.Sprintf("both artifacts are the committed render of %s at %s, deploy/clusters/%s/", c.Cluster, short(c.Revision), c.Cluster)
	if sub == nil {
		return detail, nil
	}
	if err := sub.check(values); err != nil {
		return "", err
	}
	detail = fmt.Sprintf("%s, with %d example values replaced by the site's values at %s", detail, sub.replaced(), short(c.Site.Revision))
	if sub.added > 0 {
		detail += fmt.Sprintf(", and %d files of its own components, %s", sub.added, strings.Join(sortedKeys(sub.components), ", "))
	}
	return detail, nil
}

// checkNewer passes when trusted holds no promoted artifact, when the
// candidate's commit is a descendant of the last promoted one, or when it is
// the same commit with the same artifacts, already promoted. With a site
// directory the order is the pair: the distro commit descends from the
// floor's, or is it, and, when the floor names a site commit, the site
// commit descends from the floor's, or is it. A floor rendered with no site
// directory orders a candidate with one by its distro commit alone, so the
// first render with a site follows it; a floor with a site directory admits
// no candidate without one. The same pair is already promoted with the same
// tag and apps artifact, and refused with any other.
func (p *promoter) checkNewer(ctx context.Context, apps repository, keys []committedKey, c candidate, arts artifacts, mainRev string) (*lastPromoted, bool, string, error) {
	last, err := findLastPromoted(ctx, apps, keys, c.Cluster, p.allowNoFloor, p.logf)
	if err != nil {
		return nil, false, "", err
	}
	if last == nil {
		return nil, false, "no floor: promoted with --allow-no-floor", nil
	}
	siteRev := c.siteRev()
	// A site commit is ordered only in the site's checkout, given to
	// promote, and only once it is a full hash of a commit there.
	if c.Site != nil {
		if why := p.siteUnknown(ctx, c); why != "" {
			return last, false, "", fmt.Errorf("the site commit cannot be ordered: %s", why)
		}
	}
	if last.SiteRevision != "" && !hexRevision.MatchString(last.SiteRevision) {
		return last, false, "", fmt.Errorf("the last promoted, %s, names the site commit %q, which is not a full commit hash", last.Tag, last.SiteRevision)
	}
	if last.SiteRevision != "" && siteRev == "" {
		return last, false, "", fmt.Errorf("the last promoted, %s, is a render with the site commit %s, and this candidate is a render with no site directory", last.Tag, last.SiteRevision)
	}
	if last.Revision == c.Revision && last.SiteRevision == siteRev {
		if last.Tag == c.Tag && last.Digest == arts.apps().desc.Digest.String() {
			return last, true, fmt.Sprintf("%s is the last promoted, %s, with the same apps artifact: already promoted", c.Revision, last.Tag), nil
		}
		return last, false, "", fmt.Errorf("%s is the commit of the last promoted, %s %s, which is not this candidate's apps artifact %s", c.Revision, last.Tag, last.Digest, arts.apps().desc.Digest)
	}
	var details []string
	if last.Revision == c.Revision {
		details = append(details, fmt.Sprintf("%s is the commit of the last promoted, %s", c.Revision, last.Tag))
	} else {
		if err := descends(ctx, p.co, mainRev, last.Revision, c.Revision, last.Tag); err != nil {
			return last, false, "", err
		}
		details = append(details, fmt.Sprintf("%s descends from %s, the commit of the last promoted, %s", c.Revision, last.Revision, last.Tag))
	}
	switch {
	case last.SiteRevision == "":
		if siteRev != "" {
			details = append(details, "the last promoted is a render with no site directory")
		}
	case last.SiteRevision == siteRev:
		details = append(details, fmt.Sprintf("its site commit %s is the last promoted's", siteRev))
	default:
		siteMain, err := p.site.co.commitOf(ctx, p.site.mainRef)
		if err != nil {
			return last, false, "", err
		}
		if err := descends(ctx, p.site.co, siteMain, last.SiteRevision, siteRev, last.Tag); err != nil {
			return last, false, "", fmt.Errorf("the site: %w", err)
		}
		details = append(details, fmt.Sprintf("its site commit %s descends from %s, the last promoted's", siteRev, last.SiteRevision))
	}
	return last, false, strings.Join(details, "; "), nil
}

// descends passes when rev descends from floor, the commit of the last
// promoted, tag, which is on the first-parent line of mainRev, main's head
// in co.
func descends(ctx context.Context, co *checkout, mainRev, floor, rev, tag string) error {
	if _, err := co.commitOf(ctx, floor); err != nil {
		return fmt.Errorf("the last promoted, %s, is of %s, which is not in %s, so the order is not known: %w", tag, floor, co.top, err)
	}
	line, err := co.firstParent(ctx, mainRev)
	if err != nil {
		return err
	}
	if !line[floor] {
		return fmt.Errorf("the last promoted, %s, is of %s, which is not on the first-parent line of main's head %s, so the order is not known", tag, floor, mainRev)
	}
	ok, err := co.isAncestor(ctx, floor, rev)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("%s is not newer than %s, the commit of the last promoted, %s: it is not a descendant of it", rev, floor, tag)
	}
	return nil
}

// checkTrustedTag refuses a tag in trusted that names another artifact.
func (p *promoter) checkTrustedTag(ctx context.Context, arts artifacts, tag string) error {
	for _, a := range arts {
		desc, err := a.dst.Resolve(ctx, tag)
		switch {
		case isNotFound(err):
		case err != nil:
			return fmt.Errorf("resolving %s:%s: %w", a.trustRepo, tag, err)
		case desc.Digest != a.desc.Digest:
			return fmt.Errorf("%s:%s names %s, not %s; a tag is never moved", a.trustRepo, tag, desc.Digest, a.desc.Digest)
		}
	}
	return nil
}

// checkPins runs verify-pins on the pins of the source commit, read from
// git, not the working tree, and on the components artifact's files, the
// render, unpacked as <cluster>/<path>. For a cluster the site owns, the
// site commit's pins join the source commit's, which hold their schema, as a
// render joins them.
func (p *promoter) checkPins(ctx context.Context, c candidate, home renderHome, comps *artifactState) ([]verifypins.Image, error) {
	tmp, err := os.MkdirTemp("", "promote-pins-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)

	deploy := filepath.Join(tmp, "deploy")
	if err := unpack(comps.layer, filepath.Join(deploy, c.Cluster)); err != nil {
		return nil, fmt.Errorf("unpacking the components artifact: %w", err)
	}

	src := filepath.Join(tmp, "src")
	if err := os.Mkdir(src, 0o755); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "git", "archive", "--format=tar", c.Revision, "--", p.co.prefix+"cue.mod/module.cue", p.co.prefix+"pins")
	cmd.Dir = p.co.top
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git archive of the pins at %s: %w: %s", c.Revision, err, strings.TrimSpace(stderr.String()))
	}
	if err := untar(&out, src); err != nil {
		return nil, fmt.Errorf("the pins at %s: %w", c.Revision, err)
	}
	if home.site {
		if err := home.addPins(ctx, filepath.Join(src, filepath.FromSlash(p.co.prefix), "pins")); err != nil {
			return nil, err
		}
	}
	var log bytes.Buffer
	images, err := p.pins(ctx, filepath.Join(src, filepath.FromSlash(strings.TrimSuffix(p.co.prefix, "/"))), deploy, &log)
	for _, l := range strings.Split(strings.TrimRight(log.String(), "\n"), "\n") {
		if l != "" {
			p.logf("verify-pins: %s", l)
		}
	}
	if err != nil {
		var fails []string
		for _, l := range strings.Split(log.String(), "\n") {
			if strings.Contains(l, "FAIL") {
				fails = append(fails, strings.TrimSpace(l))
			}
		}
		if len(fails) > 0 {
			return nil, fmt.Errorf("verify-pins: %w: %s", err, strings.Join(fails, "; "))
		}
		if home.site {
			// No check failed, so the pins were not read. The cause may quote
			// a value of the site, which a gate's detail never names.
			return nil, fmt.Errorf("verify-pins could not check the site's pins at %s joined with the distro's at %s: run it by hand for the cause", short(home.rev), short(c.Revision))
		}
		return nil, fmt.Errorf("verify-pins: %w", err)
	}
	// verify-pins checks the clusters the pins name, and this one must be one.
	if home.site && !slices.ContainsFunc(images, func(im verifypins.Image) bool { return slices.Contains(im.Pinned, c.Cluster) }) {
		return nil, fmt.Errorf("the site's pins at %s joined with the distro's at %s hold no pins of %s", short(home.rev), short(c.Revision), c.Cluster)
	}
	return images, nil
}

// attest makes each artifact's attestation, signed with p.key, and checks
// that it verifies with a committed key.
func (p *promoter) attest(ctx context.Context, c candidate, home renderHome, arts artifacts, keys []committedKey, images []verifypins.Image, started time.Time) error {
	builderID := "unknown: the key is not a committed key"
	if k := keyFor(keys, p.key); k != nil {
		builderID = k.builder
	}
	pinsFile := home.pinsFile(c.Cluster)
	blob, err := home.co.git(ctx, "rev-parse", home.rev+":"+pinsFile)
	if err != nil {
		return fmt.Errorf("the pins file of %s at %s: %w", c.Cluster, home.rev, err)
	}
	sourceURI := "git+" + p.source
	deps := []resourceDescriptor{
		{Name: depSource, URI: sourceURI + "@refs/heads/main", Digest: map[string]string{"gitCommit": c.Revision}},
	}
	var site *siteParameter
	if c.Site != nil {
		site = &siteParameter{Source: p.site.source, Revision: c.Site.Revision}
		deps = append(deps, resourceDescriptor{Name: depSite, URI: "git+" + p.site.source + "@refs/heads/main", Digest: map[string]string{"gitCommit": c.Site.Revision}})
	}
	deps = append(deps, resourceDescriptor{Name: depPins, URI: "git+" + home.source + "@" + home.rev + "#" + pinsFile, Digest: map[string]string{"gitBlob": strings.TrimSpace(blob)}})
	for _, im := range images {
		if !slices.Contains(im.Pinned, c.Cluster) {
			continue
		}
		d := digest.Digest(im.Digest)
		deps = append(deps, resourceDescriptor{
			Name:   depPins + "." + c.Cluster + "." + im.Pin,
			URI:    "oci://" + im.Image + ":v" + im.Version,
			Digest: map[string]string{string(d.Algorithm()): d.Encoded()},
		})
	}
	for _, a := range arts {
		ds := slices.Clone(deps)
		if a.kind == "apps" {
			cd := arts.comps().desc.Digest
			ds = append(ds, resourceDescriptor{
				Name:   depComponents,
				URI:    "oci://" + arts.comps().trustRepo,
				Digest: map[string]string{string(cd.Algorithm()): cd.Encoded()},
			})
		}
		a.statement = statement{
			Type:          statementType,
			Subject:       []subject{{Name: a.trustRepo, Digest: map[string]string{"sha256": a.desc.Digest.Encoded()}}},
			PredicateType: predicateType,
			Predicate: provenance{
				BuildDefinition: buildDefinition{
					BuildType: buildType,
					ExternalParameters: externalParameters{
						Cluster:  c.Cluster,
						Artifact: a.kind,
						Tag:      c.Tag,
						Source:   c.Source,
						Revision: c.Revision,
						Site:     site,
					},
					InternalParameters: internalParameters{
						Candidate: a.candRepo + "@" + a.desc.Digest.String(),
						Manifest:  c.Manifest,
					},
					ResolvedDependencies: ds,
				},
				RunDetails: runDetails{
					Builder:  builder{ID: builderID},
					Metadata: metadata{InvocationID: p.invocation, StartedOn: started.UTC().Format(time.RFC3339)},
				},
			},
		}
		b, err := sign(a.statement, p.key)
		if err != nil {
			return fmt.Errorf("signing the %s attestation: %w", a.kind, err)
		}
		v, err := verifyBundle(b, keys, a.desc.Digest)
		if err != nil {
			return fmt.Errorf("the %s attestation: %w", a.kind, err)
		}
		if !v.key.pub.Equal(&p.key.PublicKey) {
			return fmt.Errorf("the %s attestation verifies with %s, not the key it was signed with", a.kind, v.key.path)
		}
		if a.att, err = referrer(b, a.desc, p.now()); err != nil {
			return err
		}
	}
	return nil
}

// untar writes the regular files and directories of a tar stream under dir,
// passing over a pax global header, which git archive writes first.
func untar(r io.Reader, dir string) error {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if err := writeEntry(tr, h, dir); err != nil {
			return err
		}
	}
}

// writeEntry writes one tar entry under dir: a directory or a regular file
// at a clean relative path, and nothing else.
func writeEntry(r io.Reader, h *tar.Header, dir string) error {
	name := strings.TrimSuffix(h.Name, "/")
	if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
		return fmt.Errorf("%q is not a clean relative path", h.Name)
	}
	target := filepath.Join(dir, filepath.FromSlash(name))
	switch h.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(target, 0o755)
	case tar.TypeReg:
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, io.LimitReader(r, maxLayer))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return err
	default:
		return fmt.Errorf("%q is of tar type %q, not a file or a directory", h.Name, h.Typeflag)
	}
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}

// attests accepts a statement about c's artifact of kind: its tag, cluster
// and revision.
func attests(c candidate, kind string) func(statement) error {
	return func(st statement) error {
		ep := st.Predicate.BuildDefinition.ExternalParameters
		if ep.Tag != c.Tag || ep.Artifact != kind || ep.Cluster != c.Cluster || ep.Revision != c.Revision {
			return fmt.Errorf("it attests %s's %s artifact at %s, %s", ep.Cluster, ep.Artifact, ep.Tag, ep.Revision)
		}
		var site string
		if ep.Site != nil {
			site = ep.Site.Revision
		}
		if site != c.siteRev() || st.siteRevision() != c.siteRev() {
			return fmt.Errorf("it attests %s's %s artifact at %s with the site commit %q", ep.Cluster, ep.Artifact, ep.Tag, site)
		}
		return nil
	}
}

// checkSource runs the main-head, signed-commit and on-main gates on rev,
// and, for a cluster that renders with a site directory, the site gates on
// siteRev.
func (p *promoter) checkSource(ctx context.Context, rev, siteRev string) (*sourceResult, error) {
	mainRev, err := p.co.commitOf(ctx, p.mainRef)
	if err != nil {
		return nil, err
	}
	res := &sourceResult{Revision: rev, Main: mainRev}
	gate := func(name string, err error, ok string) {
		g := gateResult{Gate: name, Passed: err == nil, Detail: ok}
		if err != nil {
			g.Detail = err.Error()
		}
		p.logf("gate %s: passed %v: %s", name, g.Passed, g.Detail)
		res.Gates = append(res.Gates, g)
	}
	gate(gateMain, p.checkMain(ctx, p.source, mainRev), fmt.Sprintf("%s is main's head in %s, signed by a key in %s%s/", mainRev, p.source, p.co.prefix, signingKeysDir))
	if _, err := p.co.commitOf(ctx, rev); err != nil {
		gate(gateSigned, err, "")
		gate(gateOnMain, err, "")
	} else {
		fpr, err := p.co.verifyCommit(ctx, mainRev, rev)
		gate(gateSigned, err, fmt.Sprintf("%s is signed by %s, a key in %s%s/ at main", rev, fpr, p.co.prefix, signingKeysDir))
		gate(gateOnMain, p.checkOnMain(ctx, rev, mainRev), fmt.Sprintf("%s is on the first-parent line of %s, main's head %s", rev, p.mainRef, mainRev))
	}
	if p.site != nil {
		res.Site = siteRev
		if _, err := p.site.co.commitOf(ctx, siteRev); err != nil {
			gate(gateSiteSigned, err, "")
			gate(gateSiteOnMain, err, "")
			gate(gateSitePin, err, "")
		} else {
			for _, g := range p.siteGates(ctx, mainRev, siteRev, rev) {
				gate(g.Gate, g.err, g.Detail)
			}
		}
	}
	var failed refusedError
	for _, g := range res.Gates {
		if !g.Passed {
			failed = append(failed, g)
		}
	}
	res.Passed = len(failed) == 0
	if len(failed) > 0 {
		return res, failed
	}
	return res, nil
}

// checkMain checks main's head: the cluster's source, at source, names it as
// refs/heads/main now, so a stale fetch is refused, and it is signed by a
// key in signing-keys/ as it holds them.
func (p *promoter) checkMain(ctx context.Context, source, mainRev string) error {
	remote, err := p.co.remoteMain(ctx, source)
	if err != nil {
		return fmt.Errorf("reading main's head from %s: %w", source, err)
	}
	if remote != mainRev {
		return fmt.Errorf("%s is %s, but main's head in %s is %s: fetch it", p.mainRef, mainRev, source, remote)
	}
	if _, err := p.co.verifyCommit(ctx, mainRev, mainRev); err != nil {
		return fmt.Errorf("main's head %s: %w", mainRev, err)
	}
	return nil
}

// checkOnMain passes when rev is on the first-parent line of main's head:
// a merge or a direct push to main, not a commit of a branch merged into it,
// which was never main's head and was never checked as one.
func (p *promoter) checkOnMain(ctx context.Context, rev, mainRev string) error {
	return onFirstParent(ctx, p.co, p.mainRef, rev, mainRev)
}

func onFirstParent(ctx context.Context, co *checkout, mainRef, rev, mainRev string) error {
	line, err := co.firstParent(ctx, mainRev)
	if err != nil {
		return err
	}
	if line[rev] {
		return nil
	}
	if ok, err := co.isAncestor(ctx, rev, mainRev); err == nil && ok {
		return fmt.Errorf("%s is reachable from %s, main's head %s, but is not on its first-parent line: it is a commit of a branch merged into main, never main's head", rev, mainRef, mainRev)
	}
	return fmt.Errorf("%s is not reachable from %s, main's head %s", rev, mainRef, mainRev)
}

// siteUnknown is why the site gates cannot run on the candidate's site
// commit, or empty when they can.
func (p *promoter) siteUnknown(ctx context.Context, c candidate) string {
	switch {
	case c.Site == nil:
		return "the candidate is a render with no site directory"
	case p.site == nil:
		return "promote was given no site"
	case !hexRevision.MatchString(c.Site.Revision):
		return fmt.Sprintf("the site revision %q is not a full commit hash", c.Site.Revision)
	}
	if _, err := p.site.co.commitOf(ctx, c.Site.Revision); err != nil {
		return fmt.Sprintf("the site commit %s is not in %s", c.Site.Revision, p.site.co.top)
	}
	return ""
}

// siteGate is a site gate's result, with its error.
type siteGate struct {
	gateResult
	err error
}

// siteGates checks a site commit as signed-commit and on-main check a
// distro commit: signed by a key in signing-keys/ as the distro's main
// holds them at mainRev, the keyring signed-commit reads, GitHub's web-flow
// key among them, so a merge in GitHub's UI passes; and on the first-parent
// line of the site's main, in the site's checkout; and pinning rev, the
// distro commit it is rendered with (sitepin.go).
func (p *promoter) siteGates(ctx context.Context, mainRev, siteRev, rev string) []siteGate {
	var out []siteGate
	fpr, err := p.co.verifyCommitIn(ctx, p.site.co.top, mainRev, siteRev)
	out = append(out, siteGate{gateResult{Gate: gateSiteSigned, Detail: fmt.Sprintf("site commit %s is signed by %s, a key in %s%s/ at main", siteRev, fpr, p.co.prefix, signingKeysDir)}, err})
	siteMain, err := p.site.co.commitOf(ctx, p.site.mainRef)
	if err == nil {
		err = onFirstParent(ctx, p.site.co, p.site.mainRef, siteRev, siteMain)
	}
	out = append(out, siteGate{gateResult{Gate: gateSiteOnMain, Detail: fmt.Sprintf("site commit %s is on the first-parent line of the site's %s, %s", siteRev, p.site.mainRef, siteMain)}, err})
	out = append(out, siteGate{gateResult{Gate: gateSitePin, Detail: fmt.Sprintf("site commit %s pins the distro commit %s", siteRev, rev)}, p.checkSitePin(ctx, siteRev, rev)})
	return out
}

// treeEntry is a file of a render: its path and the hex sha256 of its bytes.
type treeEntry struct {
	path   string
	sha256 string
}

// treeDigest is holos's tree digest of a manifest's entries: the hex sha256
// over the lines "<hex>  <path>\n", sorted by the bytes of their paths.
func treeDigest(entries []treeEntry) string {
	sorted := slices.Clone(entries)
	slices.SortFunc(sorted, func(a, b treeEntry) int { return strings.Compare(a.path, b.path) })
	h := sha256.New()
	for _, e := range sorted {
		io.WriteString(h, e.sha256+"  "+e.path+"\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// layerEntries is the regular files of a tar+gzip layer, with their digests.
func layerEntries(layer []byte) ([]treeEntry, error) {
	zr, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	var out []treeEntry
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		sum := sha256.New()
		if _, err := io.Copy(sum, io.LimitReader(tr, maxLayer)); err != nil {
			return nil, err
		}
		out = append(out, treeEntry{path: h.Name, sha256: hex.EncodeToString(sum.Sum(nil))})
	}
}
