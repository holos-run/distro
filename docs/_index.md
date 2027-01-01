---
title: Holos distro
linkTitle: Distro
description: A Kubernetes platform written in CUE, rendered into plain manifests that Argo CD syncs to Talos clusters.
docsite: true
---

The Holos distro is a Kubernetes platform written in CUE. The `holos` CLI
renders it into plain manifests, and Argo CD syncs them to Talos clusters. Its
brand is the fictional Bank of the Salish Sea, set in one place,
[`holos/brand.cue`](../holos/brand.cue), so a vendor's distribution sets its
own brand there and the names follow.

**The distro is being replaced by the Holos foundation**, the same kind of open
source components as signed packages, in
[holos-run/foundation](https://github.com/holos-run/foundation). Start there for
something new. The foundation does not have every component of the distro yet.

The distro is young. It has one maintainer, releases tagged `v*`, and
contracts that still change between releases. These pages are the docs of its
latest release. The source is
[holos-run/distro](https://github.com/holos-run/distro) on GitHub.

## Where to start

Holos starts with a platform engineer. They install the platform broker once on
each cluster, say who may claim a project there, and offer capabilities. Product
engineers then claim projects and use what is offered, so the platform team does
not do each request by hand.
[Getting started](getting-started.md#the-platform-engineer) has the steps, from no
cluster to a claimed project. The broker is commercial, and needs an account in the
Holos console.

With no account, climb the open source distro one rung at a time:

1. **Look.** Clone, render and read the manifests, on Linux or macOS, with no
   cluster.
2. **Build.** `tidepool`, a cluster of your own on one 16 GB Linux machine,
   with your own workload on it behind sign-in.
3. **Run it for real.** Talos on Proxmox as the maintainer's clusters run it,
   then a cloud, which it has not run on yet.

- [Getting started](getting-started.md) has the steps of the platform engineer and the
  product engineer, and the commands of the first two rungs.
- [`AGENTS.md`](../AGENTS.md) says,
  for you or your coding agent, how far each claim can be checked, what each
  rung takes, and where to stop and ask.
- [`README.md`](../README.md) says
  what the distro is for and which projects it brings together.
- [Foundation](foundation/) lists what the distro does for a platform, and
  what capabilities and controls stand on.
- [Install and upgrade the Holos packages](install-packages.md) adds the Holos API, static
  sites and the broker to a cluster. They are commercial, and static sites is free with an
  account.
- [The platform broker](platform-broker.md) connects a cluster to the Holos
  Console: how to install it, tell that it works and uninstall it.
- [Glossary](glossary.md) defines the distro's own words.
- [Releases](releases/) has the notes of each release.
