---
# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).
# Edit the CUE, not this front matter. The prose below is written by hand.
type: capabilities
title: Signed and governed delivery
group: control
weight: 20
outcome: Argo CD syncs a cluster only from commits signed by a trusted key, and images are stored in a registry inside the platform.
planned: false
components:
  - argocd
  - argocd-apps
  - kro
  - quay
  - product-buildkit
projects:
  - name: Argo CD
    url: https://argo-cd.readthedocs.io/
  - name: KRO
    url: https://kro.run/
  - name: Quay
    url: https://www.projectquay.io/
  - name: BuildKit
    url: https://github.com/moby/buildkit
vendors:
  - name: Akuity
    offer: Akuity Platform
    project: Argo CD
    url: https://akuity.io/akuity-platform
  - name: Red Hat
    offer: Red Hat Quay
    project: Quay
    url: https://www.redhat.com/en/technologies/cloud-computing/quay
---

## What it does

Every change to a cluster is a commit in git, and each cluster takes it
only when a trusted key signed it. A stolen password or a commit pushed by mistake
does not reach the cluster on its own. Images are stored in the platform's
own registry, and an image builder runs inside the platform.

## How Holos delivers it

Holos renders Argo CD and its Applications, KRO, Quay and the BuildKit
builder. The platform is written in CUE, and the `holos` tool renders it into
plain Kubernetes manifests, which are committed beside the CUE. So a pull
request shows a reviewer both the change and the exact manifests it makes.
CI renders every pull request again and fails if the committed manifests
differ.

Argo CD syncs each cluster from the `main` branch of the public
repository, and checks the signature on the newest commit. The trusted keys
are each cluster's choice: a newcomer's own cluster that follows their fork
lists none, and checks no signature. If no trusted key signed it,
every Application stops with an error, and nothing syncs until a commit
signed by a trusted key is on top. The trusted public keys are in git.

KRO turns an app's one record into the objects it stands for, under admission
policies that limit what it may write. Quay is the registry. BuildKit
runs in a sandbox, a small virtual machine, rather than as a privileged pod; it
is meant to be driven by Temporal, and nothing calls it yet.

## Evidence

What an auditor can read today:

- The git history, with the signature on each commit. `git log
  --show-signature` shows which key signed it.
- The trusted keys in `holos/signing-keys/`, and each cluster's list of
  keys, in git.
- Argo CD's sync status for each Application, the commit it synced, and the
  error it shows when the newest commit is not signed by a trusted key.
- CI's result on each pull request, which shows the committed manifests are
  the render of the CUE beside them.

A contract that states each control and a schema for its evidence is planned:
[Controls contract and evidence](/capabilities/controls-and-evidence/).
