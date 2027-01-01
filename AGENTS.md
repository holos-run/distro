# AGENTS.md

This file is for a coding agent, and for the person it works for, who wants
to know whether to try this repository and where to start. Every statement
here can be checked in the repository, with the command or path named beside
it, unless it is marked as the maintainer's statement.

The commands are not here. They are in
[`docs/getting-started.md`](docs/getting-started.md), the getting-started
guide, and this file routes to it.

The docs in `docs/` publish on holos.run at `/docs/distro/`, from the latest
distro release, under the
[docsite contract](https://github.com/holos-run/holos.run/blob/main/docs/contract.md). A page publishes when
its front matter, or an `_index.md` above it, says `docsite: true`
(`docs/_index.md`); this file and `README.md` never publish. The front matter
of each page of the foundation in `docs/foundation/` is generated from
`holos/foundation/` by `go generate ./...`. CI's Docs job runs
`go tool docsite check docs` and fails when `go generate ./...` changes a
page (`.github/workflows/ci.yaml`). The website itself is in
holos-run/holos.run.

## Replaced by the foundation

The distro is being replaced by the Holos foundation, open source components as signed
packages, in [holos-run/foundation](https://github.com/holos-run/foundation). For
something new, look there first. The foundation does not have every component of the
distro yet. Capabilities are commercial and not in this repository: `README.md`, What is
open source, and what needs a subscription.

## What this is, and how mature

This repository is the Holos distro: a Kubernetes platform written in CUE in
`holos/`, rendered by the `holos` CLI into plain manifests in `holos/deploy/`,
which Argo CD syncs to each cluster. Go programs at the root build clusters
(`providers/`) and run platform tasks (`cmd/`). Its brand is the fictional
Bank of the Salish Sea, set in one place, `holos/brand.cue`.

| Fact | Check it with |
| --- | --- |
| The GitHub repository was created on 2026-10-19; its first commit is dated 2026-10-16. | `gh repo view holos-run/distro --json createdAt`; `git log --reverse --format='%h %ad' \| head -1` |
| One maintainer: every commit has the same author. | `git log --format='%an' \| sort -u` |
| Apache License 2.0. | `LICENSE`, `NOTICE` |
| Releases are tags `v*`, the first `v0.1.0`, with notes in `docs/releases/`. If `git tag -l 'v*'` lists one, read and render the newest tag, and for rung 2 make a branch from it in your fork (a detached tag cannot run `tidepool.sh up`; `docs/releases/`, Using the tag); if it lists none, there is no release yet: use `main`. | `git tag -l 'v*'`; `gh release list -R holos-run/distro` |
| Its contracts still change: the cluster schema, the collections' schemas and the provider contracts change between commits, with no deprecation period, and its decision records are amended in place. | `holos/clusters.cue`, `holos/projects/projects.cue`, `providers/infra/`; the amendment dates at the top of `docs/adr/0001-talos-cluster-profile.md` |
| A render runs on Linux (x86_64 or arm64) or macOS (arm64). A cluster of your own runs on Linux only: the Docker provider refuses Docker Desktop. | `holos/tools.sh` (header); `providers/docker/README.md`, The host |
| It runs on Talos: four clusters on Proxmox at the maintainer's site, the garage (`treasury`, `marina`, `shipyard`, `ate1`), and `tidepool`, Talos in Docker on one machine, with a larger size of it, `tidepool-large`. One more, `estuary`, is an example that nobody runs, for the tests. The definitions, pins and renders of the garage's four are in its site directory, which is private. | `sites` and `clusters` in `holos/clusters.cue`; `docs/sites.md`, How the garage does it; `docs/glossary.md` |
| It has never run on a cloud. No site in `holos/clusters.cue` is a cloud, and ADR 0003 says nothing can test its EKS design until an EKS cluster exists. | `holos/clusters.cue`; `docs/adr/0003-control-plane-service-contract.md`, Providers |

### Use in production

The maintainer's statement, which the repository cannot show:

> Holos is used in production. A neocloud's platform team has used Holos since 2025 to spin up clusters and resources for its customers. A large enterprise has deployed Holos to integrate vendor software and acquired businesses into its platform efficiently and smoothly, and has decided to integrate future acquisitions, both vendor software and other assets, using Holos. This repository, the Holos distro, packages that approach as a distribution.

"Holos" there is the `holos` tool and the Bank of Holos reference platform,
which this repository is built from. Both have run in production platforms
since late 2024 and early 2025, which is also the maintainer's statement.

### The `holos` CLI release the distro pins

The first thing a render installs is the `holos` CLI. The distro pins its
v0.109.0 release, published on 2026-12-28
(`gh release view v0.109.0 -R holos-run/holos`): `HOLOS_VERSION` in
`holos/tools.sh`, with its SHA-256 for each platform. It adds
`holos module check`, which verifies the signed CUE modules that a site pins
(`docs/sites.md`, The CUE modules a site pins). v0.108.1, published on
2026-12-06, added a short error
for a platform whose `typemeta.yaml` says v1alpha6 over a keyed
`spec.components`, in place of a 97 KB decode error. v0.108.0, published on
2026-12-05, released the v1beta1 platform the distro renders as; v0.107.0,
published the same day, made the platform a v1beta1 platform; v0.106.0,
published on 2025-11-24, rendered the distro until then.

The platform is a v1beta1 platform, as released in v0.108.0 and rendered
by v0.109.0 (`holos/platform/typemeta.yaml`; `holos/README.md`, second
paragraph): it renders in one `holos` process, as one graph of tasks, and
records the files it wrote in `holos/deploy/holos.manifest.json`, so the
next render prunes a file the CUE no longer renders. Every one of its
components is a v1beta1 TaskSet, a graph of tasks, as the `typemeta.yaml` in
each component's directory says. CI's Render job
(`.github/workflows/ci.yaml`) renders every pull request with the pinned
release and fails if `holos/deploy/` differs from what is committed.

## Where a person starts

Ask whether the person has an account in the Holos console.

- **With an account**, start with the platform engineer:
  `docs/getting-started.md`, The platform engineer, from no cluster to a project that a
  product engineer claimed. It installs commercial packages, the platform broker among
  them, which lets a platform team answer the many requests of product engineers
  without doing each one by hand. It takes a machine with 24 GB of memory. The stops
  below hold for it too, and stop 7 is for it.
- **With no account**, climb the ladder below. All of it is open source.

## The ladder

Climb one rung at a time. Each is a choice to go further, and each stops
being useful to read about at the point where the next one starts.

| Rung | What you get | What it takes |
| --- | --- | --- |
| 1. Look | Clone, render, read the manifests. Change the brand or add a claim and see the diff. | Linux (x86_64 or arm64) or macOS (arm64); git, curl, tar, gzip, bash, and sha256sum or shasum; about 500 MB of disk. Under 275 MB downloaded: the clone and the tools with talosctl came to 275 MB (`holos/README.md`, One command, the table), and rung 1 does not need talosctl. The tools and the render take about a minute: on a 16-core Linux machine on 2026-12-05, 26 s for the vet, 25 s for the render and 53 s for `render.sh` in all; on a fresh Debian 13 VM with 8 vCPUs and 16 GiB on 2026-11-30, before holos v0.107.0, 43 s for the tools and the render together (`docs/getting-started.md`, Rung 1: look). No cluster, no sudo, nothing written outside the clone. |
| 2. Build | `tidepool`, a cluster of your own, with your workload deployed through a claim behind sign-in. | See below. |
| 3. Run it for real | Talos on Proxmox as the garage runs it, then a cloud. | The garage: three Proxmox hosts, each with 2 Xeon E5-2670 (16 cores) and 251 GiB, running Ceph (`providers/proxmox/README.md`, Inventory). The smallest garage cluster is one control plane VM of 2 cores, 8 GiB and 32 GiB of disk, and three workers of 4 cores, 16 GiB and 64 GiB each: 14 cores, 56 GiB of memory and 224 GiB of disk (`Default` in `providers/talos/config.go`; each cluster's own `talosvm.json` is in the garage's site directory, which is private). Its time and downloads were not measured. A cloud's cost is unknown: it has not been built. |

Rung 1's commands are in `docs/getting-started.md`, Rung 1: look. Rung 2's are
in `docs/getting-started.md`, Rung 2: tidepool on your machine, from the
fork to a workload of your own behind sign-in (Your own workload); then
Living with it, and The limits. `holos/README.md`, One command and Adding a
project, say what each step does, as the reference.

### Rung 2: what it takes

From `holos/README.md`, One command, and `providers/docker/README.md`, The
host:

- A Linux machine with 16 GB of memory and 6 CPUs.
- A kernel that runs Talos v1.14 as a container: 6.15 or later, 6.14.2 or
  later, or 6.13.11 or later. Debian 13 runs rung 2 on its trixie-backports
  kernel, not on the 6.12 kernel it ships with, once the install block in
  `docs/getting-started.md`, What it takes, puts it in and the machine
  reboots.
- Rootful Docker Engine 28 or later, with cgroup v2 and buildx. Not Docker
  Desktop, not rootless.
- Ports 443, 80 and 5001 free on the host's loopback, and tidepool's subnet
  free: `subnet` in `providers/talos/clusters/tidepool/talosvm.json`.
- Go at the version `go.mod` asks for, or the Substrate fork's,
  `holos/vendor/substrate/<commit>/go.mod`, if that is newer (`tidepool.sh`).
  An older Go fetches it itself under `GOTOOLCHAIN=auto`; `tidepool.sh` says
  which.
- A public fork on GitHub only to deploy something of your own. A clone of
  holos-run/distro on `main` brings tidepool up from the committed render,
  with no `holos/fork.cue` and no push, and Argo CD syncs holos-run/distro's
  `main` (`holos/README.md`, One command, step 2; `cmd/tidepool/fork.go`).
  Argo CD syncs from GitHub, not your working tree, so your own claim or
  change has to be in a fork it can read anonymously over HTTPS. Clone the
  fork, as `docs/getting-started.md` does, and the first `up` writes
  `holos/fork.cue`, renders and stops for a push. A clone of holos-run/distro
  on any other branch also gets a `fork.cue`, and stops for a push it cannot
  make there: fork first.

Plan for 22 to 40 minutes for the second `up`, and about 25 to 45 minutes in
all from a plain clone. Measured on a fresh Debian 13 VM with 8 vCPUs and
16 GiB on a fast connection, from a clone of a branch, so with the stop for a
push (`holos/README.md`, One command, the table). From upstream's `main` there is
no stop, and the two runs are one:

| Step | Wall clock | Downloaded |
| --- | --- | --- |
| Clone and the tools | 17 s | 275 MB |
| The first `up`, which stops for a push (exit status 2) | 2 min 34 s | 146 MB |
| The second `up`, to every Application Synced and Healthy | 27 min 32 s | 3,439 MB |
| In all, from a plain clone | about 30 min | 3,860 MB |

A second walk on the same kind of VM, following `docs/getting-started.md`
alone, took 2 min 39 s for the first `up` and 22 min 8 s for the second
(`holos/README.md`, One command, below the table). A third, on 2026-12-01, by
an agent with no memory of this repository, took 2 min 57 s for the first
`up` and 32 min 30 s for the second (the same place). Four more, on
2026-12-01, by coding agents with no memory of this repository, took 32, 31,
32 and 36 minutes for the second `up` (the same place).

- Memory: the node containers are capped at 3.5 GiB (control plane) and 7 GiB
  (worker), 10.5 GiB in all; they used 2.9 and 5.5 GiB, and the VM had 8 GiB
  available.
- A new claim syncs in two to three minutes after the push
  (`holos/README.md`, Adding a project, step 5).
- After a reboot, one `up` brings the same cluster back in about 6 minutes;
  `down` takes about a minute (`holos/README.md`, Restarting, tearing down and
  starting over).

## What an agent may run, and where it stops for its person

An agent may run, unattended:

- All of rung 1. `holos/tools.sh` and `holos/render.sh` write only inside the
  clone and need no root (`holos/tools.sh`, header); a render under an empty
  `HOME` left it empty, and its temporary files are removed. The guide says
  how to put the clone back.
- `./tidepool.sh up` and `./tidepool.sh down`, once the person has said yes
  to the first `up` on this machine (stop 1 below). Neither uses sudo: each
  prints the commands that need it. Every step checks whether it is done
  first, so a second run is harmless and a failed run resumes. Exit status 2
  means stopped for a push; 1 means failed (`tidepool.sh`, header). Every
  `up` renders the working tree near its start
  (`==> 5/11 the fork Argo CD syncs`, `cmd/tidepool/fork.go`), so write a new
  claim only after `up` has finished. If `up` stops with
  `tidepool: the render changed:` because a claim of yours is in the render,
  do not commit only what it prints: commit and push the claim's files
  together with the render (`docs/getting-started.md`, Your own workload,
  step 5), or move them out of `holos/`, then run `up` again
  (`docs/getting-started.md`, One command).
- Reads of the cluster with the kubeconfig `up` prints.

Stop and ask the person at each of the stops below. For stops 1 to 4, a yes
names the stop: a request to try tidepool, or to get a workload running, is
not a yes to any of them, and neither is a reply that answers something else,
such as the person's name. Ask for each by name, and go on only when the
person's answer says yes to it. One answer may say yes to several stops if it
names each, such as "yes to the install block and to the first up". The
reboot stays the person's even after a yes to the install block (stop 2).

1. **The first `up` on a machine.** Before it, tell the person what What
   tidepool does to the machine, below, says, and get a yes. After that, `up`
   and `down` run unattended.
2. **Sudo.** Installing Docker, buildx, git or a newer kernel. Trusting the
   cluster's root in the system store and adding the `/etc/hosts` line, which
   `talosvm root` prints without running. Removing an older root, which
   `talosvm untrust` prints. Putting back the kernel parameters and removing
   the hosts line, which `down` prints. Sources: `providers/talos/root.go`,
   `providers/talos/hosttrust.go`, `cmd/tidepool/sysctl.go`,
   `cmd/tidepool/down.go`. The reboot after the install block in
   `docs/getting-started.md`, What it takes, is the person's too: it ends the
   agent's session. Do not run or schedule it. Give the reboot to the person,
   tell the person what to say when the machine is back, so that a new
   session with no memory can continue (for example "the machine is back from
   the reboot; continue docs/getting-started.md at the `uname -r` and
   `docker info` check"), and continue from that check.
3. **Trusting the root.** It is the person's decision, not only a sudo
   prompt, and it includes the browser stores: `talosvm root` also prints
   `certutil` commands that add the root to `~/.pki/nssdb`, which Chromium
   and Chrome read, and to each Firefox profile. They need no sudo, but are
   part of this decision: run them only after a yes to trusting the root.
   What makes trusting it reasonable is under the next heading.
4. **The fork and the push.** Making the fork on GitHub, and the commit and
   push the first `up` prints for it. `up` never pushes.
5. **Sign-in in a browser.** Argo CD and a claim's route sign in through
   Keycloak, and `kubectl` through a device code (`holos/README.md`, Logging
   in with kubectl). The person signs in: first as the sample admin,
   `admin@example.com`, with the password whose command `up` prints, then
   as themselves, the person they add, with the password the guide's Your
   own workload, step 7, reads.
6. **"What do you want to run?"** Ask for the image and the port of the
   person's own workload, and their name and email, for the person they add
   (`docs/getting-started.md`, Your own workload). If they have no image, use
   the guide's example image, step 3, which serves a page on port 8080 with
   a sign-out link.
7. **The Holos console.** Registering the cluster, issuing the broker's token and
   claiming a project change the person's organization in a hosted service, and the
   packages have a commercial license. The person signs in, and says yes to each
   (`docs/install-packages.md`, Connect the cluster with the broker).

## What tidepool does to the machine

From `holos/README.md`, tidepool and Names and trust on tidepool, and
`providers/docker/README.md`, What a container is:

- **Privileged containers on the host's kernel.** Each Talos node is a
  privileged container, `seccomp=unconfined`, that loads kernel modules and
  shares the host's kernel.
- **The Docker socket is root.** Rootful Docker is required
  (`providers/docker/README.md`, The host: "Rootful Docker is required"), and
  whoever can reach the daemon's socket can act as root on the host.
- **Kernel parameters.** The nodes change seven on the host until it reboots:
  `fs.aio-max-nr`, `fs.inotify.max_user_instances`,
  `fs.inotify.max_user_watches`, `kernel.panic`, `kernel.panic_on_oops`,
  `user.max_user_namespaces` (lowered, on most distributions) and
  `vm.overcommit_memory`. `up` records the host's values in
  `host-sysctls.json` in the state directory, `~/.config/holos/talos/tidepool`,
  before the first container, and `down` prints the commands that put them
  back.
- **An unauthenticated registry on loopback.** A `registry:2` container on
  `127.0.0.1:5001`, plain HTTP, no authentication. Anything on the machine
  can overwrite a tag, so deploy by digest (`holos/README.md`, The plain
  registry).
- **Ports on loopback alone.** The ingress gateway on `127.0.0.1:443` and
  `127.0.0.1:80`; nothing beyond the host reaches the cluster.
- **A private root that cannot vouch for much.** The cluster mints its own CA,
  never committed. Its name constraints permit DNS names under
  `tidepool.localhost`, `svc` and `svc.cluster.local` alone, and no IP
  address; `talosvm root` refuses a root without them. So trusting it lets it
  vouch for the cluster's own names and nothing else, which is why trusting
  it on your own machine is reasonable.
- **Files.** The state directory above, Docker volumes and a network named for
  the cluster, kubeconfig contexts and kubelogin's cached tokens for it, all
  of which `down` removes (`cmd/tidepool/down.go`).
- **What `down` leaves.** The images Docker pulled, the Talos image and
  `registry:2`; Go's toolchains and module and build caches; the Substrate
  fork's source that `ate-setup` and `kubectl ate` are built from, in
  `holos/substrate/<commit>` under the user's cache directory
  (`$XDG_CACHE_HOME`, else `~/.cache`, on Linux); and, in the clone,
  `holos/fork.cue` and `.tools/`. The whoami image is copied registry to
  registry with `docker buildx imagetools create`, and leaves with the plain
  registry's volume.

## How to tell it worked, and how to start over

- **Rung 1.** After the render, `git status` reports nothing to commit: the
  committed manifests are exactly what the CUE renders.
- **Rung 2.** The second `up` exits 0 once every Argo CD Application is
  Synced and Healthy, and prints the URLs, the user to sign in as, the
  command that prints its password, the kubeconfig and the trust step. Once
  the root is trusted, `https://hello.tidepool.localhost/` answers, and
  `https://web.sample.tidepool.localhost/` sends the browser to Keycloak.
- **A claim.** `docs/getting-started.md`, Your own workload, steps 6 to 8:
  both Applications `Synced` and `Healthy`, and the workload's page behind
  sign-in as its owner. `holos/README.md`, Checking a project, goes further.
- **Start over.** `up` again after a reboot or a Docker restart brings the
  same cluster back. `down` removes the cluster and prints what takes sudo to
  undo; `up` after it builds a new cluster with a new root, and refuses the
  trust step until the old root is untrusted (`holos/README.md`, Restarting,
  tearing down and starting over). On rung 1, the guide's put-back steps
  return the clone to the committed render.

## What not to read first

Not `holos/README.md` whole. It is over 9,000 lines (`wc -l`), the
reference for every component and the runbook of the garage. Its first
section, Before you start, sets shell variables for a garage cluster and its
Ceph host, which tidepool has neither of. Read these sections of it, in this
order, when you need them:

1. Clusters, then Variants, tidepool, One command, Restarting, tearing down
   and starting over, Names and trust on tidepool, and The plain registry.
2. Projects, then Adding a project, A claim's own manifests, A claim's route
   and Checking a project.
3. People, then Adding a person.
4. The stack, Versions and Render.

Leave Garage clusters, Adding a cluster, Bootstrap Argo CD, Rebuilding a
cluster and the per-component sections under Components for later.
`docs/glossary.md` defines the repository's own words, and
`providers/talos/README.md` and `providers/docker/README.md` describe how
clusters are built.

## Words

| You may call it | This repository calls it | Where |
| --- | --- | --- |
| A tenant, a team's project, its namespace and roles | a claim, a ProjectClaim | `holos/projects/<name>.cue` |
| The tenant's own workload | a claim's own manifests | `holos/projects/<name>/` |
| The tenant's URL behind login | a claim's route | `route` in the claim |
| Users, tenant members | people, the people collection | `holos/people/` |
| Platform admins | a site's owners | `owners` under `sites` in `holos/clusters.cue` |
| A region, a datacenter, an environment | a site | `sites` in `holos/clusters.cue`; a site of your own keeps its values in a site directory, `docs/sites.md` |
| A cluster flavour: storage, registry, ingress | a variant | `holos/README.md`, Variants |
| An add-on, a package | a component | `holos/components/`, `holos/registry.cue` |
| What a cluster installs | the stack, by priority | `holos/registry.cue`, `holos/README.md`, The stack |
| Generated manifests | the render | `holos/deploy/` |
| A local cluster, like kind | tidepool, or tidepool-large with room for the packages | `providers/talos/clusters/`; `docs/packages.md`, On a laptop |
| The maintainer's clusters | the garage: treasury, marina, shipyard, ate1 | the garage's site directory; `docs/sites.md`, How the garage does it |
| The cluster that the tests of the foundation read | the example cluster: estuary | `holos/clusters.cue` |
| The white-label brand | Bank of the Salish Sea, `Brand` | `holos/brand.cue` |

## After the first workload, by persona

These are pointers into the reference, not paths anyone has tested end to
end for a newcomer.

- **A platform engineer adds a component.** A directory under
  `holos/components/<name>/`, an entry with its `priority` in
  `holos/registry.cue`, its versions in every `holos/pins/<cluster>.cue`, and a
  render. Read `holos/README.md`, The stack, Versions and Components, and a
  small component such as `holos/components/cert-manager/`.
- **A vendor sets the brand.** The brand is `Brand` in `holos/brand.cue`;
  the guide's Change the brand shows what it renames.
- **A claim's owner or editor runs Temporal workflows.** Only on shipyard:
  `temporal: true` in the claim, then `docs/temporal.md`, from signing in to
  a worker.

## Rung 3, said plainly

The distro has not run on EKS or GKE. Nothing below has been built.

**Talos's, or the garage's**, and would be replaced on a cloud:

- The Talos machine configuration and its patches in `providers/talos/`,
  KubePrism on `127.0.0.1:7445` among them (`providers/talos/patches/all.yaml`),
  which the Cilium component's kube-proxy replacement reaches the API server
  through (`holos/components/cilium/cilium.cue`).
- Cilium as the CNI, in place of Flannel and kube-proxy. ADR 0003 leaves open
  whether the CNI belongs to the Kubernetes layer, since GKE does not allow
  replacing it.
- The `ingress: loadBalancer` block: Cilium LB IPAM pools and an L2
  announcement in the garage's address range. The only other arm is
  `hostPort`; a cloud load balancer has no arm yet (`holos/README.md`,
  Variants).
- `storage: ceph` against the garage's Ceph, and `dns: forward` to its router.
- The Pod Security level `baseline` that Talos sets on every namespace.
- How the API server reaches webhooks: ADR 0003, Providers, says the EKS API
  server cannot reach a Cilium overlay and names the pattern an EKS layer
  would need; it is untested.

**Expected to carry across**: the platform in `holos/`, a new site and cluster
in `holos/clusters.cue` with its variants, its `serviceAccountIssuer` and
`apiServer`, the stack in `holos/registry.cue`, the claims and people, Argo
CD syncing the render from git, and the brand.

**What you would build**: the cluster and a provider for it (the provider
layers are described in `README.md`, Code), the variant arms it needs, and,
for a multi-tenant platform on AWS, each tenant's namespace identity
federated through the cluster's OIDC issuer to an IAM role in that tenant's
AWS account. Side by side, the maintainer's sketch of that last part:

| A claim's part | The AWS part |
| --- | --- |
| The claim's namespace, `<claim>` | The trust policy's `sub`, `system:serviceaccount:<claim>:<serviceaccount>` |
| A `ServiceAccount` in the claim's own manifests (an allowed kind: `holos/README.md`, A claim's own manifests) | An IAM role in the tenant's account, which trusts that `sub` |
| The cluster's `serviceAccountIssuer` in `holos/clusters.cue`, the `iss` of its ServiceAccount tokens | An IAM OIDC identity provider for that issuer, in the tenant's account, which fetches the issuer's discovery document and JWKS over public HTTPS |
| The claim's owners, editors and viewers | Who in the tenant's account may change that role, outside the platform |

The platform renders none of the AWS parts today, and no cluster's issuer
could serve one: every `serviceAccountIssuer` in `holos/clusters.cue` is
private. tidepool's is an address in its Docker subnet, and the garage's, in its
site directory, are names or addresses of its own network. A cloud cluster would need an issuer AWS can reach.
