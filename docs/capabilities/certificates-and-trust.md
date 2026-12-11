---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Certificates and trust
group: secure
weight: 20
outcome: Every workload gets certificates from a private authority, issued under policy, with the trust bundle in every namespace. Holos builds on industry standards, such as X.509, TLS 1.3, SPIFFE, OIDC and JWT, and invents no encryption or signature algorithm of its own.
planned: false
components:
  - cert-manager
  - approver-policy
  - private-ca
  - trust-manager
  - private-ca-bundle
projects:
  - name: cert-manager
    url: https://cert-manager.io/
  - name: approver-policy
    url: https://cert-manager.io/docs/policy/approval/approver-policy/
  - name: trust-manager
    url: https://cert-manager.io/docs/trust/trust-manager/
vendors: []
---

## What it does

Every cluster has its own private certificate authority. Workloads get their
certificates from it, and each request for a certificate is approved or
denied by a written policy. Every namespace holds the authority's root, so a
workload can check the certificates of the services it calls.

Holos builds on industry standards throughout: X.509 certificates, TLS 1.3,
SPIFFE identities in the mesh, and OIDC and JWT for sign-in tokens. As a
matter of principle, Holos does not invent its own encryption or digital
signature algorithms. The vendors and projects it integrates build the
cryptography, and Holos configures it.

## How Holos delivers it

Holos renders cert-manager, approver-policy, the private authority, and
trust-manager with the trust bundle. cert-manager makes the authority's root
key inside the cluster, so neither the key nor the certificate is in git. The
root may sign only the cluster's own names, and never an IP address. So even
a leaked key cannot vouch for another cluster's host, or for one outside the
cluster's domains.

cert-manager's own approver, which approves every request, is turned off.
approver-policy approves a request only when a policy that applies to it
allows everything the request asks for. The policies are rendered from CUE,
beside the issuer they guard. trust-manager copies the root into every
namespace, including namespaces made later.

A change to a policy, or a new release of cert-manager, is one commit that
Argo CD syncs to each cluster only when a trusted key signed it.

Post-quantum: the private root is an ECDSA P-256 key today, and Holos sets
no post-quantum option. When a cert-manager release brings support for
post-quantum keys, it reaches a cluster as a version change in that
cluster's pins, rendered and synced as one signed commit. See
[Post-quantum](/post-quantum/).

## Evidence

What an auditor can read today:

- The approval policies and the root's name constraints, in git, with the
  history of every change to them.
- Each certificate request in the cluster carries its outcome: approved,
  naming the policy that approved it, or denied, naming each policy that
  applied and why it refused.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
