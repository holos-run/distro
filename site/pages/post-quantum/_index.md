---
title: "Post-quantum"
description: >
  Holos does not build post-quantum cryptography. It makes your platform ready
  to adopt it as quickly as your vendors can ship it to you.
---

## What works now

Post-quantum cryptography changes how a platform encrypts: the key exchange,
the cipher suites, the certificates and the versions of the components that
carry them. In Holos each of those is a line in git.

- **A setting changes once.** A setting such as a key exchange policy is
  written once, in the component that uses it, and rendered for every cluster.
- **A version moves one cluster at a time.** Each cluster pins its own
  versions, so one cluster can try a new release before the others take it.
- **Every change is reviewed and signed.** A pull request is reviewed, its
  commit is signed, and Argo CD syncs the rendered result only when the
  signature is from a trusted key.
- **The history is the evidence.** Git records who changed what, who approved
  it and when it reached each cluster.

So when a vendor ships a post-quantum feature, adopting it is the same
reviewed change as any other. See
[Signed and governed delivery](/capabilities/signed-and-governed-delivery/).

## Where encryption happens in a Holos platform

A post-quantum change runs through the capabilities a bank already runs, not
through a capability of its own.

- **The ingress gateways.** Istio's main gateway, an Envoy proxy, terminates
  TLS for sign-in, Argo CD, the boards and the apps. Connections to the
  Kubernetes API and to the agent hosts pass through it to Istio gateways of
  their own, which terminate TLS. [Zero-trust network](/capabilities/zero-trust-network/),
  [Identity](/capabilities/identity/),
  [Agent and MCP control](/capabilities/agent-and-mcp-control/).
- **The mesh.** Inside the cluster, Istio's ambient mesh encrypts traffic
  between workloads with mutual TLS, in ztunnel on each node and in the
  waypoint proxies. [Zero-trust network](/capabilities/zero-trust-network/).
- **The identity provider.** Keycloak signs the tokens that people and agents
  sign in with. [Identity](/capabilities/identity/).
- **The certificates.** cert-manager issues every certificate inside the
  cluster from a private certificate authority, whose root key is ECDSA P-256.
  [Certificates and trust](/capabilities/certificates-and-trust/).
- **The Holos services.** holos-authenticator, holos-controller, the secrets
  manager and the Machines API are written in Go and use Go's TLS.

## What upstream has shipped

NIST published the first post-quantum standards, ML-KEM for key exchange
([FIPS 203](https://csrc.nist.gov/pubs/fips/203/final)) and ML-DSA for
signatures ([FIPS 204](https://csrc.nist.gov/pubs/fips/204/final)), on
August 13, 2024. The table lists what the projects Holos integrates have
shipped since, and whether the version the distribution pins today includes
it. It lists only released features, not announced ones.

| Where | Project | Shipped post-quantum feature | Pinned today | Included |
|---|---|---|---|---|
| Ingress gateway, mesh, waypoints | Istio | A `pqc` compliance policy: TLS 1.3 with the hybrid X25519MLKEM768 key exchange ([Istio 1.27.0](https://istio.io/latest/news/releases/1.27.x/announcing-1.27/change-notes/), August 11, 2025) | Istio 1.31.5 | Yes, not turned on |
| Holos services | Go | Hybrid X25519MLKEM768 key exchange in `crypto/tls`, on by default ([Go 1.24](https://go.dev/doc/go1.24#cryptotlspkgcryptotls), February 11, 2025) | Go 1.25 or later | Yes, Go's default |
| Identity provider | Keycloak | No post-quantum token signing. The Java primitive it would build on, ML-DSA, exists only from JDK 24 ([JEP 497](https://openjdk.org/jeps/497), March 18, 2025) | Keycloak 26.8.2, whose [image](https://github.com/keycloak/keycloak/blob/26.8.2/quarkus/container/Dockerfile) installs OpenJDK 21 | — |
| Certificates | cert-manager | None | cert-manager 1.21.3: RSA, ECDSA and Ed25519 keys | — |

**Holos sets no post-quantum option.** The only post-quantum key exchange on
today is Go's default in the Holos services, which Holos leaves as it is.

## Who builds what

Holos does not build cryptography. The projects and their vendors build it:
Istio's maintainers and vendors such as Solo.io for the network, Keycloak's
maintainers for identity, the Go and Java teams for the libraries underneath.
Holos integrates their work into one distribution, tests it on
[its own clusters](/clusters/), and gives you the reviewed, signed change that turns it on in
your platform.
