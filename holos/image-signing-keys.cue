@extern(embed)
package holos

import (
	"path"
	"strings"
)

// ImageSigningKeys are the public keys of the image signers, by cluster
// (Capabilities.signer, components/image-signer.cue; docs/production-images.md). A
// cluster's signer has a key pair of its own, whose private half never leaves the
// cluster. current signs. A retired key, in
// image-signing-keys/retired/<cluster>-<date>.pub, signs nothing again, but what it signed
// still counts, so that production can go back to an older image after a rotation. Both
// are apart from AttestationKeys, which are for what the platform itself runs.
ImageSigningKeys: [CLUSTER=string]: {
	current?: #PublicKey
	retired: [string]: #PublicKey
	#PublicKey: =~"^-----BEGIN PUBLIC KEY-----\n"
}
ImageSigningKeys: {
	for F, K in _imageSigningKeys {
		(strings.TrimSuffix(path.Base(F), ".pub")): current: K
	}
	for F, K in _retiredImageSigningKeys
	let N = strings.TrimSuffix(path.Base(F), ".pub")
	let I = strings.LastIndex(N, "-") {
		if I > 0 {
			(strings.SliceRunes(N, 0, I)): retired: (N): K
		}
		if N !~ "^[a-z][-a-z0-9]*-[0-9]{8}$" {
			(N): retired: (N): "\(F) is not named <cluster>-<yyyymmdd>.pub"
		}
	}
}

_imageSigningKeys:        _ @embed(glob="image-signing-keys/*.pub", type=text, allowEmptyGlob)
_retiredImageSigningKeys: _ @embed(glob="image-signing-keys/retired/*.pub", type=text, allowEmptyGlob)
