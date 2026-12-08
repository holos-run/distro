@extern(embed)
package holos

// AttestationKeys are the public keys of the two cosign key pairs whose
// attestations a cluster that promotes accepts (docs/promotion-registry.md,
// The promote step and its keys), by the name of the builder each records:
// worker, the render worker's on shipyard, and breakglass, a platform
// owner's. cmd/promote reads the same files from main's head; the kyverno
// component embeds them in the policy that checks every Application's
// source on the cluster (Promotion.policy, components/promotion.cue). A
// rotation commits the new public key here, which both read.
AttestationKeys: {
	worker:     _ @embed(file="attestation-keys/worker.pub", type=text)
	breakglass: _ @embed(file="attestation-keys/breakglass.pub", type=text)
}
AttestationKeys: [string]: =~"^-----BEGIN PUBLIC KEY-----\n"
