# Holos Base Distribution

> **This repository is being replaced by the Holos foundation.** The foundation is
> the open source components of Holos as signed packages, in
> [holos-run/foundation](https://github.com/holos-run/foundation). Start there for
> something new. It does not have every component of the distro yet, so the distro
> stays until it does.

## What is open source, and what needs a subscription

- **The foundation is open source**, under the Apache License 2.0. It has one release
  channel, the regular one. Security fixes come in its latest version, which is the
  only one supported.
- **Static sites is free** with an account in the Holos console, so that you can see
  what a capability is.
- **A subscription** to Holos Distributes, Inc. adds the other capabilities, the
  Capability Studio, and a stable release channel with security fixes for older
  versions.

The Capability Studio is how a platform team designs, signs and delivers capabilities of
its own, and decides which publishers its clusters trust. The Studio and the stable
channel are planned, and not available yet.

This repository has no capability in it, and no schema or guide for making one.

## Get started

This is the Holos distro: a Kubernetes platform written in CUE, rendered into
plain manifests that Argo CD syncs to Talos clusters. It is young, with one
maintainer, releases tagged `v*` with notes in
[`docs/releases/`](docs/releases/), and contracts that still change between
commits.

The maintainer's statement, which the repository cannot show:

> Holos is used in production. A neocloud's platform team has used Holos since 2025 to spin up clusters and resources for its customers. A large enterprise has deployed Holos to integrate vendor software and acquired businesses into its platform efficiently and smoothly, and has decided to integrate future acquisitions, both vendor software and other assets, using Holos. This repository, the Holos distro, packages that approach as a distribution.

Holos starts with a platform engineer. They install the platform broker once on
each cluster, say who may claim a project there, and offer capabilities. Product
engineers then claim projects and use what is offered, so the platform team does
not do each request by hand.
[Getting started](docs/getting-started.md#the-platform-engineer) has the steps, from
no cluster to a claimed project. The broker is commercial, and needs an account in the
Holos console.

With no account, climb the open source distro one rung at a time:

1. **Look.** Clone, render and read the manifests, on Linux or macOS, with no
   cluster.
2. **Build.** `tidepool`, a cluster of your own on one 16 GB Linux machine,
   with your own workload on it behind sign-in.
3. **Run it for real.** Talos on Proxmox as the maintainer's clusters run it,
   then a cloud, which it has not run on yet.

[`AGENTS.md`](AGENTS.md) says, for you or your coding agent, how far each of
those claims can be checked, what each rung takes, and where to stop and ask.
[`docs/getting-started.md`](docs/getting-started.md) has the commands of the first two
rungs, from a clone to your own workload on tidepool.

## About

This repository represents the Holos base distribution branded as the fictional
Bank of the Salish Sea.  Holos is a Kubernetes distribution: as Debian is to
Linux and GNU, this distribution is to Kubernetes and the CNCF. The problems
Holos solves are:

 1. Distributing new platform software as broadly and openly as possible to
    secure our future.
 2. Enable vendors and their customers to integrate software holistically and
    efficient into a cohesive and coherent platform, complete with rapid
    security updates and trustworthy provenance.

Bank of the Salish Sea is a fictional brand, not the software: every name the
distribution chooses for itself, its namespaces, its Keycloak client and users,
its product titles, is built from `Brand` in
[`holos/brand.cue`](holos/brand.cue), so a vendor's distribution built from
this repository sets its own brand in one place and the names follow.

As with Debian, effective governance is a primary concern of the project.
Derivative distributions are explicitly encouraged to serve customer in their
markets.

## Ecosystem

- The distribution is built with the invaluable Planboard from [R.I. Pienaar](https://github.com/ripienaar).
- Configuration is handled by [CUE](https://github.com/cue-lang/cue), and
  rendered into manifests by the [holos](https://github.com/holos-run/holos) CLI.
- Integration tools are written in [Go](https://github.com/golang).
- Platforms are built and customized with [Kubernetes](https://github.com/kubernetes/kubernetes).

## Demonstration

This repository demonstrates the integration of the following independent
projects into a holistic platform for the fictional Bank of the Salish Sea:

1. [agent-substrate](https://github.com/agent-substrate/substrate) - Zero-trust
   sandboxing for millions of agents on Kubernetes.
2. [kagent](https://github.com/kagent-dev/kagent) - Kubernetes native framework
   for building AI agents.
3. [toolhive](https://github.com/stacklok/toolhive) - The open source MCP
   platform trusted by developers and enterprises.
4. [CUE](https://cue.dev/) - The open source language thousands of
   organizations use to define, check, and generate configuration.
5. [istio](https://github.com/istio/istio) - Connect, secure, control, and
   observe services.
6. [secrets-manager](https://github.com/holos-run/secrets-manager) - Secrets
   Management integrated into the base platform so that everyone else can
   depend on reliable, consistent, and ubiquitous secrets management from the
   onset.
7. Integrated OIDC/SAML identity provider designed for federation with existing
   enterprise SSO identity providers.  Product engineering teams customize
   authorization behavior, customer security teams define authentication
   behavior.
8. Integrated OCI image repository for product engineering teams to customize
   and distribute their own software.
9. Integrated multi-tenant project structure modeled after GCP projects. Offers
   least-privilege owner / editor / viewer roles to start with.  Enables a
   clear path for product engineering teams to implement fine grained
   permissions as needed, and for their customers to claim ownership of their
   own project resources.


## The Path Forward

The approach these component definitions package is used in production, for
the use case of deploying and updating software (the maintainer's statement,
under Get started).
However, three main gaps urgently need to be filled to support agentic
products.  Agentic workflows need well defined interfaces at the component
integration layer for:

1. Controls that meet regulatory obligations, and what specifically it means
   for vendors and customers to provide the implementation of zero or more
   controls.
2. Evaluations of the controls at runtime, and what specifically it means for
   vendors and customers to provide tests that verify the system is operating
   as it should be.
3. Evidence collected by observing the running system.  How customers
   efficiently collect and record durable evidence the system is well-behaved
   at a given point in time.

The path forward for Holos and the base distribution is to develop well
defined, composeable interfaces for each of these gaps at the platform
integration layer.  Open source projects and commercial vendors will then have
a well defined target to provide custom, differentiated implementations.

## Code

The repository is the Go module `go.holos.run/distro`. Providers live under
`providers/`, in two layers with the contracts between them in
`providers/infra/`: infrastructure providers, `providers/proxmox/`, which
makes VMs, and `providers/docker/`, which makes Talos containers on one
machine, make the machines, and Kubernetes providers, starting with
`providers/talos/`, turn them into a cluster. Beside them,
`providers/plainregistry/` runs the plain registry a laptop cluster pulls its
images from. Each provider's programs live
under `providers/<provider>/cmd/<name>` and run from a checkout with
`go run ./providers/<provider>/cmd/<name>`. Programs that work on the platform
rather than a provider live under `cmd/<name>`, such as `cmd/tidepool`, which
`tidepool.sh` runs to bring the laptop cluster tidepool up in one command,
back after a reboot, and down
([docs/getting-started.md](docs/getting-started.md#rung-2-tidepool-on-your-machine)), and `cmd/quay-bootstrap`,
which mints the platform controller's Quay token
([holos/README.md](holos/README.md), Quay), and `cmd/state`, which saves what a
cluster holds before it is destroyed and restores it to the cluster that
replaces it ([holos/README.md](holos/README.md), Rebuilding a cluster). See
[the Go module](docs/go-module.md)
for how `go.holos.run/distro` resolves to this repository.
`images/temporal-server` is a Go module of its own, apart from the root's,
which builds the platform's Temporal server image
([docs/forks.md](docs/forks.md), Images).

The platform, its components and the rendered manifests live under
[`holos/`](holos/README.md), a CUE module of its own beside the Go code.

## Documentation

- [docs/getting-started.md](docs/getting-started.md), the commands from a
  clone to your own workload on tidepool.
- [docs/temporal.md](docs/temporal.md), Temporal for a claim on shipyard:
  opting in, signing in, the roles and a worker.
- [holos/README.md](holos/README.md), the platform and every component, and
  the runbook of the garage's clusters.
- [docs/glossary.md](docs/glossary.md), the distro's own terms, such as
  atespace, ksa and ate-client ksa token.
- [docs/forks.md](docs/forks.md), the Substrate, kagent and onyx-foss
  forks: their pins, their patches and how to rebase them.
- [docs/adr/](docs/adr/README.md), architecture decision records.
