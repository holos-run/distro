---
# Generated from holos/foundation by go generate ./... (cmd/foundation-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: foundation
title: Zero-trust network
group: contain
weight: 10
outcome: Workloads enrolled in the ambient mesh get a mesh identity and mutual TLS between them, with policy enforced at each node and at the gateways, for a defense in depth security posture that can evolve rapidly to keep pace with the innovation across the industry today and in the coming years.
planned: false
components:
  - cilium
  - cilium-resources
  - gateway-api
  - istio-base
  - istiod
  - istio-cni
  - ztunnel
  - ingress-gateway
projects:
  - name: Istio
    url: https://istio.io/
  - name: Cilium
    url: https://cilium.io/
  - name: Gateway API
    url: https://gateway-api.sigs.k8s.io/
vendors:
  - name: Solo.io
    offer: Solo Enterprise for Istio
    project: Istio
    url: https://www.solo.io/products/istio-enterprise
---

## What it does

Workloads in the service mesh get an identity of their own and talk to each
other over mutual TLS, which encrypts the traffic and proves who is at each
end. Who may call whom is written as policy, and the mesh enforces it at its
gateways and at the proxies that guard chosen services. The mesh covers the
namespaces enrolled in it, not every namespace: Agent Substrate's namespaces,
for example, stay out and rely on network policy instead.

Layering identity, encryption, policy at gateways and proxies, and network
policy gives a defense in depth security posture. Because each layer is
configuration that a reviewed commit changes, the posture can evolve rapidly
to keep pace with the innovation across the industry today and in the coming
years.

## How Holos delivers it

Holos renders Cilium as the cluster network, the Gateway API, and Istio in
ambient mode, which adds no proxy to each workload: its base, istiod, its
network plugin, the per-node agent that carries the mutual TLS, and the
ingress gateway. A namespace joins the mesh with one label, and each
workload in it gets an identity named after its namespace and service
account. One ingress gateway serves every platform service.

A project is closed to the others. Its workloads refuse calls from every other
namespace, a rule names each platform service that is let in, and the cluster
refuses a pod that asks to leave the mesh. The project's owner writes nothing for
this, and cannot turn it off.

Requests to the Kubernetes API's public address go through the gateway to
the authenticator, and the gateway does not let a request through when the
authenticator does not answer.

The Istio release and its images are pinned by digest for each cluster. A
change to a policy, or a new release, is one commit that Argo CD syncs to the
each cluster only when a trusted key signed it.

Post-quantum: Holos sets no post-quantum option for the mesh today. The
Istio version the distribution pins already offers a post-quantum key
exchange as a setting you opt in to. Turning it on is one reviewed change,
rendered and synced as one signed commit, and a later release of Istio, or
of Solo.io's enterprise build of it, arrives the same way.

## Evidence

What an auditor can read today:

- The mesh's authorization policies and the namespace labels that enroll
  workloads, in git, with the history of every change.
- The Istio version and image digests each cluster runs, in its pins file.
- Argo CD's sync status for each Application, and the commit it synced.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](controls-and-evidence.md).
