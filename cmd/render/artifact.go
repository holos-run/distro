package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"
	digest "github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
)

// The media types of an artifact. Argo CD's OCI source takes a manifest whose
// one content layer is a tar+gzip, and reads neither the config nor the
// artifact type unless the config is a Helm chart's (v3.5.7,
// util/oci/client.go). Kargo's Warehouse discovers a single manifest, never an
// index (akuity/kargo#8170). The artifact type is the one the Kargo spike on
// marina proved (Attested_Promotion/prove-kargo-syncs-an-oci-artifact-by-
// digest-on-marina); the annotation artifactAnnotation tells the two apart.
const (
	artifactType    = "application/vnd.holos.platform.v1"
	layerMediaType  = ocispec.MediaTypeImageLayerGzip // application/vnd.oci.image.layer.v1.tar+gzip
	configMediaType = ocispec.MediaTypeEmptyJSON      // application/vnd.oci.empty.v1+json
)

// The annotations of an artifact's manifest. There is no
// org.opencontainers.image.created, which would make a render of the same
// commit a new digest.
const (
	revisionAnnotation   = ocispec.AnnotationRevision // org.opencontainers.image.revision
	sourceAnnotation     = ocispec.AnnotationSource   // org.opencontainers.image.source
	clusterAnnotation    = "run.holos.distro.cluster"
	artifactAnnotation   = "run.holos.distro.artifact"   // components or apps
	componentsAnnotation = "run.holos.distro.components" // on apps: the components artifact's digest
	siteAnnotation       = "run.holos.distro.site"       // with a site: the site directory's commit
)

// emptyConfig is the OCI empty descriptor's content, the config of every
// artifact.
var emptyConfig = []byte("{}")

// file is a file of an artifact: its path in the artifact, slash-separated
// and relative, and its content.
type file struct {
	path string
	data []byte
}

// epoch is the time of every entry in a layer.
var epoch = time.Unix(0, 0).UTC()

// layer is files as a tar archive compressed with gzip, the same bytes for
// the same files in any order: the entries are sorted by path, each directory
// a file is in has an entry of its own before it, every entry has the time 0,
// owner and group 0 with no names, and mode 0644 for a file and 0755 for a
// directory, and the gzip header has no name, no comment and the time 0.
//
// The compression is github.com/klauspost/compress's, at the version go.mod
// pins, not the standard library's: compress/flate's output changed between
// Go 1.26 and 1.27, so with it the digest of a commit's render would follow
// the Go toolchain that built cmd/render.
func layer(files []file) ([]byte, error) {
	sorted := slices.Clone(files)
	slices.SortFunc(sorted, func(a, b file) int { return strings.Compare(a.path, b.path) })
	type entry struct {
		name string
		f    *file
	}
	var entries []entry
	dirs := map[string]bool{}
	for i := range sorted {
		f := &sorted[i]
		if err := checkPath(f.path); err != nil {
			return nil, err
		}
		if i > 0 && sorted[i-1].path == f.path {
			return nil, fmt.Errorf("%s: twice in one artifact", f.path)
		}
		entries = append(entries, entry{name: f.path, f: f})
		for d := path.Dir(f.path); d != "."; d = path.Dir(d) {
			if !dirs[d] {
				dirs[d] = true
				entries = append(entries, entry{name: d + "/"})
			}
		}
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.name, b.name) })

	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		h := &tar.Header{
			Name:    e.name,
			ModTime: epoch,
			Format:  tar.FormatPAX,
		}
		if e.f == nil {
			h.Typeflag = tar.TypeDir
			h.Mode = 0o755
		} else {
			h.Typeflag = tar.TypeReg
			h.Mode = 0o644
			h.Size = int64(len(e.f.data))
		}
		if err := tw.WriteHeader(h); err != nil {
			return nil, fmt.Errorf("%s: %w", e.name, err)
		}
		if e.f != nil {
			if _, err := tw.Write(e.f.data); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// checkPath refuses a path that is not relative, clean and slash-separated.
func checkPath(p string) error {
	if p == "" || path.IsAbs(p) || path.Clean(p) != p || p == ".." || strings.HasPrefix(p, "../") || strings.Contains(p, "\\") {
		return fmt.Errorf("%q: not a clean relative path", p)
	}
	return nil
}

// artifact is a packaged artifact: its manifest and the two blobs it names.
type artifact struct {
	manifest     []byte
	desc         ocispec.Descriptor // the manifest's
	layer        []byte
	layerDesc    ocispec.Descriptor
	configDesc   ocispec.Descriptor
	annotations  map[string]string
	layerTitle   string
	artifactKind string
}

// pack packages files as an artifact of kind, components or apps, with the
// manifest annotations given: one image manifest, never an index, with the
// empty config and one tar+gzip layer.
func pack(kind string, files []file, annotations map[string]string) (*artifact, error) {
	if len(files) == 0 {
		return nil, fmt.Errorf("the %s artifact has no file", kind)
	}
	l, err := layer(files)
	if err != nil {
		return nil, fmt.Errorf("the %s artifact: %w", kind, err)
	}
	a := &artifact{layer: l, artifactKind: kind, layerTitle: kind + ".tar.gz"}
	a.configDesc = ocispec.Descriptor{
		MediaType: configMediaType,
		Digest:    digest.FromBytes(emptyConfig),
		Size:      int64(len(emptyConfig)),
		Data:      emptyConfig,
	}
	a.layerDesc = ocispec.Descriptor{
		MediaType:   layerMediaType,
		Digest:      digest.FromBytes(l),
		Size:        int64(len(l)),
		Annotations: map[string]string{ocispec.AnnotationTitle: a.layerTitle},
	}
	a.annotations = map[string]string{artifactAnnotation: kind}
	for k, v := range annotations {
		a.annotations[k] = v
	}
	m := ocispec.Manifest{
		Versioned:    specs.Versioned{SchemaVersion: 2},
		MediaType:    ocispec.MediaTypeImageManifest,
		ArtifactType: artifactType,
		Config:       a.configDesc,
		Layers:       []ocispec.Descriptor{a.layerDesc},
		Annotations:  a.annotations,
	}
	// encoding/json writes a map's keys sorted, so the bytes are a function
	// of the fields.
	a.manifest, err = json.Marshal(m)
	if err != nil {
		return nil, err
	}
	a.desc = ocispec.Descriptor{
		MediaType:    ocispec.MediaTypeImageManifest,
		ArtifactType: artifactType,
		Digest:       digest.FromBytes(a.manifest),
		Size:         int64(len(a.manifest)),
	}
	return a, nil
}

// target is where an artifact is pushed: a repository in a registry, or a
// store in a test.
type target interface {
	content.Storage
	Resolve(ctx context.Context, reference string) (ocispec.Descriptor, error)
	Tag(ctx context.Context, desc ocispec.Descriptor, reference string) error
}

// upload pushes the artifact's blobs, then its manifest, and tags nothing. A
// blob or manifest the target holds already is not pushed again, so a second
// push of the same render changes nothing.
func (a *artifact) upload(ctx context.Context, t target) error {
	blobs := []struct {
		desc ocispec.Descriptor
		data []byte
	}{
		{a.configDesc, emptyConfig},
		{a.layerDesc, a.layer},
		{a.desc, a.manifest},
	}
	for _, b := range blobs {
		desc := b.desc
		desc.Data = nil
		ok, err := t.Exists(ctx, desc)
		if err != nil {
			return fmt.Errorf("the %s artifact: %s: %w", a.artifactKind, desc.Digest, err)
		}
		if ok {
			continue
		}
		if err := t.Push(ctx, desc, bytes.NewReader(b.data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
			return fmt.Errorf("the %s artifact: pushing %s: %w", a.artifactKind, desc.Digest, err)
		}
	}
	return nil
}

// tagged reports whether tag names the artifact in t already, and refuses a
// tag that names another digest: a tag names one render, so a render that
// gives another digest for the same commits is a fault to find, not a tag to
// move.
func (a *artifact) tagged(ctx context.Context, t target, repo, tag string) (bool, error) {
	desc, err := t.Resolve(ctx, tag)
	switch {
	case errors.Is(err, errdef.ErrNotFound):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("the %s artifact: resolving %s:%s: %w", a.artifactKind, repo, tag, err)
	case desc.Digest != a.desc.Digest:
		return false, fmt.Errorf("the %s artifact: %s:%s names %s, not this render's %s; a tag names one render of its commits, so it is not moved: find why the render changed",
			a.artifactKind, repo, tag, desc.Digest, a.desc.Digest)
	}
	return true, nil
}

// artifactTag is an artifact's tag, which sorts in commit order, as a Kargo
// Warehouse with lexical selection takes the greatest:
//
//	<count>-<time>-<revision>                                 with no site
//	<count>.<site count>-<time>-<revision>-<site revision>    with a site
//
// count is the number of commits in the distro commit's history, git
// rev-list --count, eight digits with leading zeros; site count is the site
// commit's, the same way; time is the distro commit's committer time in UTC,
// 20261208T153000Z; and each revision is the first 12 hex digits of the
// commit. A descendant's count is always greater, so a later commit sorts
// after an earlier one whatever their times say: two commits in the same
// second, or a stale checkout whose commit is older but whose clock or time
// is later. With a site, the distro's count comes first and the site's
// second: a new commit to the site with the same distro commit sorts after,
// and a new distro commit sorts after any site commit with an older one.
//
// The limit: the count orders commits along one line of history. Two
// commits neither of which is in the other's history, such as a break-glass
// commit on a laptop's branch and a merge on main, can have the same count,
// and their tags then sort by the committer time, which is the laptop's
// clock and may be skewed, and then by the hash. The promote step's check
// that a commit is reachable from main and newer than the last one promoted
// is what orders those.
func artifactTag(src commit, site *commit) string {
	tag := fmt.Sprintf("%08d", src.count)
	if site != nil {
		tag += fmt.Sprintf(".%08d", site.count)
	}
	tag += "-" + src.time.UTC().Format("20060102T150405Z") + "-" + short(src.revision)
	if site != nil {
		tag += "-" + short(site.revision)
	}
	return tag
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
