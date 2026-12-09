@extern(embed)
package holos

import (
	"path"
	"strings"
)

// AttestationKeys are the public keys of the cosign key pairs whose
// attestations a cluster that promotes accepts (docs/promotion-registry.md,
// The promote step and its keys), by name. The two current keys sign: worker,
// the render worker's on shipyard, and breakglass, a platform owner's. A
// retired key, in attestation-keys/retired/<builder>-<date>.pub, signs
// nothing again but still verifies what it signed, so that a rollback to
// Freight it attested stays possible after a rotation (Rotating a key, in the
// same document). cmd/promote reads the same files from main's head; the
// kyverno component embeds them in the policy that checks every
// Application's source on the cluster (Promotion.policy,
// components/promotion.cue), one attestor each.
AttestationKeys: {
	worker:     _ @embed(file="attestation-keys/worker.pub", type=text)
	breakglass: _ @embed(file="attestation-keys/breakglass.pub", type=text)
	// A retired key's name is its file's, with _ for -, since the policy
	// names each attestor in CEL: worker_20261209. It starts with the
	// builder's name.
	for F, K in _retiredAttestationKeys
	let N = strings.Replace(strings.TrimSuffix(path.Base(F), ".pub"), "-", "_", -1) {
		(N): K
		if N !~ "^(worker|breakglass)(_[0-9A-Za-z]+)+$" {
			(N): "\(F) is not named <builder>-<date>.pub, with builder worker or breakglass"
		}
	}
}
AttestationKeys: [string]: =~"^-----BEGIN PUBLIC KEY-----\n"

_retiredAttestationKeys: _ @embed(glob="attestation-keys/retired/*.pub", type=text, allowEmptyGlob)
