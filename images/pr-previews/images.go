package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/types"
)

// readyMediaTypes are the manifest media types an image may have. A
// multi-platform image is an OCI index or a Docker manifest list; a
// single-platform one a manifest.
var readyMediaTypes = map[types.MediaType]bool{
	types.OCIImageIndex:         true,
	types.DockerManifestList:    true,
	types.OCIManifestSchema1:    true,
	types.DockerManifestSchema2: true,
}

// Registry checks that a head commit's images exist, anonymously.
type Registry struct {
	// Options are passed to every request; tests set a transport here.
	Options []remote.Option
}

// Resolve returns the reference of each image's sha-<sha> tag by
// container, pinned to the digest the registry has for it, such as
// ghcr.io/holos-run/onyx-app:sha-<sha>@sha256:<digest>, and the tags that
// do not exist yet. It returns an error if the registry could not say.
func (r *Registry) Resolve(ctx context.Context, images []Image, sha string) (map[string]string, []string, error) {
	refs := make(map[string]string, len(images))
	var missing []string
	for _, img := range images {
		ref := img.Ref(sha)
		digest, err := r.digest(ctx, ref)
		if err != nil {
			return nil, nil, err
		}
		if digest == "" {
			missing = append(missing, ref)
			continue
		}
		refs[img.Container] = ref + "@" + digest
	}
	return refs, missing, nil
}

// digest returns the digest of ref, or empty if it does not exist.
func (r *Registry) digest(ctx context.Context, ref string) (string, error) {
	parsed, err := name.ParseReference(ref)
	if err != nil {
		return "", fmt.Errorf("parsing image reference %s: %w", ref, err)
	}
	opts := append([]remote.Option{remote.WithContext(ctx), remote.WithAuth(authn.Anonymous)}, r.Options...)
	desc, err := remote.Head(parsed, opts...)
	if err != nil {
		var terr *transport.Error
		if errors.As(err, &terr) && terr.StatusCode == http.StatusNotFound {
			return "", nil
		}
		return "", fmt.Errorf("checking image %s: %w", ref, err)
	}
	if !readyMediaTypes[desc.MediaType] {
		return "", fmt.Errorf("image %s has media type %s, not an image or an index", ref, desc.MediaType)
	}
	return desc.Digest.String(), nil
}
