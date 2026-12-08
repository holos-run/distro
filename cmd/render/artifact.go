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
	Tag(ctx context.Context, desc ocispec.Descriptor, reference string) error
}

// push pushes the artifact's blobs, then its manifest, then tags it. A blob
// or manifest the target holds already is not pushed again, so a second push
// of the same render changes nothing.
func (a *artifact) push(ctx context.Context, t target, tag string) error {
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
	if err := t.Tag(ctx, a.desc, tag); err != nil {
		return fmt.Errorf("the %s artifact: tagging %s as %s: %w", a.artifactKind, a.desc.Digest, tag, err)
	}
	return nil
}

// artifactTag is an artifact's tag, in commit order: the commit's time in UTC,
// then its first 12 hex digits, as 20261208T153000Z-ed03d08a1b2c. A render
// with a site directory takes the later of the two commits' times, and adds
// the site's 12 digits, so a commit to either sorts after the last.
func artifactTag(when time.Time, revision, siteRevision string) string {
	tag := when.UTC().Format("20060102T150405Z") + "-" + short(revision)
	if siteRevision != "" {
		tag += "-" + short(siteRevision)
	}
	return tag
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
