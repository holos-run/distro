package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	digest "github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/credentials"
	"oras.land/oras-go/v2/registry/remote/errcode"
	"oras.land/oras-go/v2/registry/remote/retry"
)

// repository is a repository in a registry, or one in a test.
type repository interface {
	content.Storage
	Resolve(ctx context.Context, reference string) (ocispec.Descriptor, error)
	Tag(ctx context.Context, desc ocispec.Descriptor, reference string) error
	Tags(ctx context.Context, last string, fn func(tags []string) error) error
	Referrers(ctx context.Context, desc ocispec.Descriptor, artifactType string, fn func(referrers []ocispec.Descriptor) error) error
}

// opener opens a repository, <host>/<organization>/<name>.
type opener func(repository string) (repository, error)

// registryOpener opens repositories over HTTPS, or HTTP with plainHTTP, with
// the credentials of configFile, a Docker config file, or, with none,
// Docker's own. A repository opened with it uses the referrers API and never
// the referrers tag schema: a push of a manifest with a subject writes no
// sha256-<digest> index tag, which a Kargo Warehouse would trip on
// (docs/promotion-registry.md, Referrers).
func registryOpener(configFile string, plainHTTP bool) (opener, error) {
	var (
		store credentials.Store
		err   error
	)
	if configFile != "" {
		store, err = credentials.NewStore(configFile, credentials.StoreOptions{})
	} else {
		store, err = credentials.NewStoreFromDocker(credentials.StoreOptions{})
	}
	if err != nil {
		return nil, fmt.Errorf("the registry credentials: %w", err)
	}
	client := &auth.Client{
		Client:     retry.DefaultClient,
		Cache:      auth.NewCache(),
		Credential: credentials.Credential(store),
	}
	client.SetUserAgent("holos-distro-promote")
	return func(name string) (repository, error) {
		repo, err := remote.NewRepository(name)
		if err != nil {
			return nil, err
		}
		repo.Client = client
		repo.PlainHTTP = plainHTTP
		if err := repo.SetReferrersCapability(true); err != nil {
			return nil, err
		}
		return repo, nil
	}, nil
}

// maxManifest and maxLayer bound what is read from a registry.
const (
	maxManifest = 4 << 20
	maxLayer    = 1 << 30
)

// fetchManifest fetches and decodes an image manifest, checking its digest.
func fetchManifest(ctx context.Context, r repository, desc ocispec.Descriptor) (ocispec.Manifest, []byte, error) {
	var m ocispec.Manifest
	if desc.Size > maxManifest {
		return m, nil, fmt.Errorf("the manifest %s is %d bytes", desc.Digest, desc.Size)
	}
	data, err := content.FetchAll(ctx, r, desc)
	if err != nil {
		return m, nil, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return m, nil, fmt.Errorf("the manifest %s: %w", desc.Digest, err)
	}
	return m, data, nil
}

// unpack writes the files of a tar+gzip layer under dir. Only regular files
// and directories at clean relative paths are taken; anything else is
// refused.
func unpack(layer []byte, dir string) error {
	zr, err := gzip.NewReader(bytes.NewReader(layer))
	if err != nil {
		return err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := writeEntry(tr, h, dir); err != nil {
			return fmt.Errorf("the layer: %w", err)
		}
	}
}

// findAttestation is the first referrer of desc in r that is a sigstore
// bundle that verifies with a committed key, with desc as its subject, and
// whose statement accept, if given, takes. Referrers that do not are skipped
// and named in skipped: a referrer anyone pushed is never trusted for being
// there.
func findAttestation(ctx context.Context, r repository, desc ocispec.Descriptor, keys []committedKey, accept func(statement) error) (*verified, ocispec.Descriptor, []string, error) {
	var refs []ocispec.Descriptor
	// Every referrer, not those of the bundle's artifact type: a registry
	// may report a referrer's config media type as its artifact type, as
	// go-containerregistry's does, and the manifest itself is checked below.
	err := r.Referrers(ctx, desc, "", func(rs []ocispec.Descriptor) error {
		refs = append(refs, rs...)
		return nil
	})
	if err != nil {
		return nil, ocispec.Descriptor{}, nil, fmt.Errorf("listing the referrers of %s: %w", desc.Digest, err)
	}
	var skipped []string
	for _, ref := range refs {
		if ref.MediaType != ocispec.MediaTypeImageManifest {
			continue
		}
		var v *verified
		b, err := readAttestation(ctx, r, ref, desc)
		if err == nil {
			v, err = verifyBundleOf(b, keys, desc.Digest)
		}
		if err == nil && accept != nil {
			err = accept(v.statement)
		}
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", ref.Digest, err))
			continue
		}
		return v, ref, skipped, nil
	}
	return nil, ocispec.Descriptor{}, skipped, nil
}

// rawBundle is a bundle read from a referrer, not yet verified.
type rawBundle []byte

func readAttestation(ctx context.Context, r repository, ref, subj ocispec.Descriptor) (rawBundle, error) {
	m, _, err := fetchManifest(ctx, r, ref)
	if err != nil {
		return nil, err
	}
	if m.ArtifactType != bundleMediaType {
		return nil, fmt.Errorf("of artifact type %q, not a sigstore bundle", m.ArtifactType)
	}
	if m.Subject == nil || m.Subject.Digest != subj.Digest {
		return nil, errors.New("its subject is not the artifact")
	}
	if len(m.Layers) != 1 || m.Layers[0].MediaType != bundleMediaType || m.Layers[0].Size > maxManifest {
		return nil, errors.New("not one sigstore bundle layer")
	}
	return content.FetchAll(ctx, r, m.Layers[0])
}

func verifyBundleOf(b rawBundle, keys []committedKey, want digest.Digest) (*verified, error) {
	v, err := verifyBundle(b, keys, want)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// lastPromoted is the artifact of the newest tag of trusted's apps
// repository, the floor a new promotion must be newer than, and the source
// commit its attestation names. Its tag sorts last: cmd/render's tags sort in
// commit order.
type lastPromoted struct {
	Tag      string `json:"tag"`
	Revision string `json:"revision"`
	// SiteRevision is the site commit its attestation names, for a render
	// with a site directory.
	SiteRevision string `json:"siteRevision,omitempty"`
	Digest       string `json:"digest"`
	Builder      string `json:"builder"`
}

// errNoFloor is findLastPromoted's error when there is no floor to order
// against: trusted's apps has no tag, or its newest tag has no attestation
// that verifies.
var errNoFloor = errors.New("no floor")

// findLastPromoted reads the floor from trusted's apps repository: the
// newest tag must have an attestation that verifies with a committed key and
// names that tag, the apps artifact and the cluster, and its commit is the
// source commit the attestation names. Without one, it fails with
// errNoFloor, unless allowNoFloor, when it falls back to the newest tag that
// has one, or to none: the first promotion to a cluster, and the first after
// a worker key is removed rather than retired, need it, given by hand.
func findLastPromoted(ctx context.Context, apps repository, keys []committedKey, cluster string, allowNoFloor bool, log func(string, ...any)) (*lastPromoted, error) {
	var tags []string
	err := apps.Tags(ctx, "", func(ts []string) error {
		tags = append(tags, ts...)
		return nil
	})
	if err != nil && !isNotFound(err) {
		return nil, fmt.Errorf("listing the tags of trusted's apps: %w", err)
	}
	if len(tags) == 0 {
		if allowNoFloor {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: trusted's apps holds no tag, so nothing orders this promotion; the first promotion to a cluster is made by hand with --allow-no-floor", errNoFloor)
	}
	slices.Sort(tags)
	slices.Reverse(tags)
	for i, tag := range tags {
		desc, err := apps.Resolve(ctx, tag)
		if err != nil {
			return nil, fmt.Errorf("resolving trusted's apps:%s: %w", tag, err)
		}
		accept := func(st statement) error {
			ep := st.Predicate.BuildDefinition.ExternalParameters
			if ep.Tag != tag || ep.Artifact != "apps" || ep.Cluster != cluster {
				return fmt.Errorf("it attests %s's %s artifact at %s, not %s's apps at %s", ep.Cluster, ep.Artifact, ep.Tag, cluster, tag)
			}
			return nil
		}
		v, _, skipped, err := findAttestation(ctx, apps, desc, keys, accept)
		if err != nil {
			return nil, err
		}
		if v == nil {
			why := fmt.Sprintf("trusted apps:%s, the newest tag, has no attestation of it that verifies with a committed key (%s)", tag, strings.Join(skipped, "; "))
			if i == 0 && !allowNoFloor {
				return nil, fmt.Errorf("%w: %s; with no floor, nothing orders this promotion: find who pushed it, or promote by hand with --allow-no-floor", errNoFloor, why)
			}
			log("%s; passed over, with --allow-no-floor", why)
			continue
		}
		rev, err := v.statement.sourceRevision()
		if err != nil {
			return nil, fmt.Errorf("trusted apps:%s: %w", tag, err)
		}
		return &lastPromoted{Tag: tag, Revision: rev, SiteRevision: v.statement.siteRevision(), Digest: desc.Digest.String(), Builder: v.key.name}, nil
	}
	return nil, nil
}

// copyArtifact copies the artifact desc from src to dst: its blobs and its
// manifest, by digest, then the attestation as a referrer, and tags it last,
// so the tag never names an artifact without its attestation. Referrers in
// src are not copied: the attestation pushed is the only one promote vouches
// for.
func copyArtifact(ctx context.Context, src, dst repository, desc ocispec.Descriptor, att *attestation, tag string) error {
	if err := oras.CopyGraph(ctx, src, dst, desc, oras.CopyGraphOptions{}); err != nil {
		return fmt.Errorf("copying %s: %w", desc.Digest, err)
	}
	if att != nil {
		blobs := []struct {
			desc ocispec.Descriptor
			data []byte
		}{
			{att.configDesc, emptyConfig},
			{att.bundleDesc, att.bundle},
			{att.desc, att.manifest},
		}
		for _, b := range blobs {
			ok, err := dst.Exists(ctx, b.desc)
			if err != nil {
				return err
			}
			if ok {
				continue
			}
			if err := dst.Push(ctx, b.desc, bytes.NewReader(b.data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
				return fmt.Errorf("pushing the attestation's %s: %w", b.desc.Digest, err)
			}
		}
	}
	if err := dst.Tag(ctx, desc, tag); err != nil {
		return fmt.Errorf("tagging %s as %s: %w", desc.Digest, tag, err)
	}
	return nil
}

// isNotFound reports whether err is a registry's 404, or oras's not found.
func isNotFound(err error) bool {
	var er *errcode.ErrorResponse
	return errors.Is(err, errdef.ErrNotFound) || errors.As(err, &er) && er.StatusCode == http.StatusNotFound
}
