# AGENTS.md

This file is for a coding agent, and for the person it works for, who wants
to know whether to try this repository and where to start. Every statement
here can be checked in the repository, with the command or path named beside
it, unless it is marked as the maintainer's statement.

The commands are not here. They are in
[`docs/getting-started.md`](docs/getting-started.md), the getting-started
guide, and this file routes to it.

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
| The first release is `v0.1.0`. Until that tag exists, use `main`. | `git tag` |
| Its contracts still change: the cluster schema, the collections' schemas and the provider contracts change between commits, with no deprecation period, and its decision records are amended in place. | `holos/clusters.cue`, `holos/projects/projects.cue`, `providers/infra/`; the amendment dates at the top of `docs/adr/0001-talos-cluster-profile.md` |
| A render runs on Linux (x86_64, arm64) and macOS (arm64). A cluster of your own runs on Linux only: the Docker provider refuses Docker Desktop. | `holos/tools.sh` (header); `providers/docker/README.md`, The host |
| It runs on Talos: three clusters on Proxmox in the maintainer's lab, the garage (`treasury`, `cartography`, `marina`), and `tidepool`, Talos in Docker on one machine. | `sites` and `clusters` in `holos/clusters.cue`; `docs/glossary.md` |
| It has never run on a cloud. No site in `holos/clusters.cue` is a cloud, and ADR 0003 says nothing can test its EKS design until an EKS cluster exists. | `holos/clusters.cue`; `docs/adr/0003-control-plane-service-contract.md`, Providers |

### Use in production

The maintainer's statement, which the repository cannot show:

> Holos is used in production. A neocloud's platform team has used Holos since 2025 to spin up clusters and resources for its customers. A large enterprise has deployed Holos to integrate vendor software and acquired businesses into its platform efficiently and smoothly, and has decided to integrate future acquisitions, both vendor software and other assets, using Holos. This repository, the Holos distro, packages that approach as a distribution.

"Holos" there is the `holos` tool and the pattern of rendering a platform
from CUE. This repository is younger than that use, and is not itself what
runs there.

### Why the `holos` CLI's last release is a year old

The first thing a render installs is the `holos` CLI, and its latest release,
v0.106.0, was published on 2025-11-24
(`gh release view v0.106.0 -R holos-run/holos`). That is the release the distro
pins: `HOLOS_VERSION` in `holos/tools.sh`, with its SHA-256 for each platform.
The platform uses its v1alpha6 API (`holos/README.md`, first paragraph). The
work since has been the CUE in `holos/`, in this repository, not the CLI. CI's
Render job (`.github/workflows/ci.yaml`) renders every pull request with that
release and fails if `holos/deploy/` differs from what is committed.

## The ladder

Climb one rung at a time. Each is a choice to go further, and each stops
being useful to read about at the point where the next one starts.

| Rung | What you get | What it takes |
| --- | --- | --- |
| 1. Look | Clone, render, read the manifests. Change the brand or add a claim and see the diff. | Linux or macOS arm64; git, curl, tar, bash; about 500 MB of disk. The tools install in under a minute; the vet takes about 7 s and the render about 10 s. No cluster, no sudo, nothing written outside the clone. |
| 2. Build | `tidepool`, a cluster of your own, with your workload deployed through a claim behind sign-in. | See below. |
| 3. Run it for real | Talos on Proxmox as the garage runs it, then a cloud. | Described below, not built for a cloud. |

Rung 1's commands are in `docs/getting-started.md`, Rung 1: look. Rung 2's are
in `docs/getting-started.md`, Rung two: tidepool on your machine, and in
`holos/README.md`, One command, which says what each step does. A workload of
your own on tidepool is `holos/README.md`, Adding a project.

### Rung 2: what it takes

From `holos/README.md`, One command, and `providers/docker/README.md`, The
host:

- A Linux machine with 16 GB of memory and 6 CPUs.
- A kernel that runs Talos v1.14 as a container: 6.15 or later, 6.14.2 or
  later, or 6.13.11 or later. Debian 13's stable 6.12 kernel is refused; the
  trixie-backports kernel works.
- Rootful Docker Engine 28 or later, with cgroup v2 and buildx. Not Docker
  Desktop, not rootless.
- Ports 443, 80 and 5001 free on the host's loopback, and the subnet
  10.213.17.0/24 free.
- Go at the version `go.mod` asks for. An older Go fetches it itself under
  `GOTOOLCHAIN=auto`; `tidepool.sh` says which.
- A public fork of holos-run/distro on GitHub, cloned. Argo CD on tidepool
  syncs the fork anonymously over HTTPS, not your working tree.

Measured once, on a fresh Debian 13 VM with 8 vCPUs and 16 GiB on a fast
connection (`holos/README.md`, One command, the table):

| Step | Wall clock | Downloaded |
| --- | --- | --- |
| Clone and the tools | 17 s | 275 MB |
| The first `up`, which stops for a push (exit status 2) | 2 min 34 s | 146 MB |
| The second `up`, to every Application Synced and Healthy | 27 min 32 s | 3,439 MB |
| In all, from a plain clone | about 30 min | 3,860 MB |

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
  clone and need no root; the guide says how to put the clone back.
- `./tidepool.sh up` and `./tidepool.sh down`. Neither uses sudo: each prints
  the commands that need it. Every step checks whether it is done first, so a
  second run is harmless and a failed run resumes. Exit status 2 means stopped
  for a push; 1 means failed (`tidepool.sh`, header).
- Reads of the cluster with the kubeconfig `up` prints.

Stop and ask the person:

1. **Sudo.** Installing Docker, buildx, git or a newer kernel. Trusting the
   cluster's root and adding the `/etc/hosts` line, which `talosvm root`
   prints and runs nothing. Removing an older root, which `talosvm untrust`
   prints. Putting back the kernel parameters and removing the hosts line,
   which `down` prints. Sources: `providers/talos/root.go`,
   `providers/talos/hosttrust.go`, `cmd/tidepool/sysctl.go`,
   `cmd/tidepool/down.go`.
2. **Trusting the root.** It is the person's decision, not only a sudo
   prompt. What makes it reasonable is under the next heading.
3. **The fork and the push.** Making the fork on GitHub, and the commit and
   push the first `up` prints. `up` never pushes.
4. **Sign-in in a browser.** Argo CD and a claim's route sign in through
   Keycloak, and `kubectl` through a device code (`holos/README.md`, Logging
   in with kubectl). The person signs in, as `admin@example.com` with the
   password whose command `up` prints.
5. **"What do you want to run?"** Ask for the image and the port of the
   person's own workload. If they have none, use the sample:
   `holos/projects/sample.cue` and `holos/projects/sample/`, Traefik's whoami,
   which every tidepool already runs at `https://web.sample.tidepool.localhost`.

## What tidepool does to the machine

From `holos/README.md`, tidepool and Names and trust on tidepool, and
`providers/docker/README.md`, What a container is:

- **Privileged containers on the host's kernel.** Each Talos node is a
  privileged container, `seccomp=unconfined`, that loads kernel modules and
  shares the host's kernel.
- **The Docker socket is root.** Rootful Docker is required, and whoever can
  reach its socket can act as root on the host.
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
  the cluster, and kubeconfig contexts, all of which `down` removes.

## How to tell it worked, and how to start over

- **Rung 1.** After the render, `git status` reports nothing to commit: the
  committed manifests are exactly what the CUE renders.
- **Rung 2.** The second `up` exits 0 once every Argo CD Application is
  Synced and Healthy, and prints the URLs, the user to sign in as, the
  command that prints its password, the kubeconfig and the trust step. Once
  the root is trusted, `https://hello.tidepool.localhost/` answers, and
  `https://web.sample.tidepool.localhost/` sends the browser to Keycloak.
- **A claim.** `holos/README.md`, Checking a project, and Adding a project,
  steps 5 to 7.
- **Start over.** `up` again after a reboot or a Docker restart brings the
  same cluster back. `down` removes the cluster and prints what takes sudo to
  undo; `up` after it builds a new cluster with a new root, and refuses the
  trust step until the old root is untrusted (`holos/README.md`, Restarting,
  tearing down and starting over). On rung 1, the guide's put-back steps
  return the clone to `main`'s render.

## What not to read first

Not `holos/README.md` whole. It is about 8,500 lines, the reference for every
component and the runbook of the garage. Its first section, Before you
start, sets shell variables for a garage cluster and its Ceph host, which
tidepool has neither of. Read these sections of it, in this order, when you
need them:

1. Clusters, then Variants, tidepool, One command, Restarting, tearing down
   and starting over, Names and trust on tidepool, and The plain registry.
2. Projects, then Adding a project, A claim's own manifests, A claim's route
   and Checking a project.
3. People, then Adding a person.
4. The stack, Versions and Render.
5. Products and bindings.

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
| Software a vendor ships to tenants | a product | `holos/products/` |
| A tenant choosing to run a product | a binding | `holos/bindings/<claim>-<product>.cue` |
| A region, a datacenter, an environment | a site | `sites` in `holos/clusters.cue` |
| A cluster flavour: storage, registry, ingress | a variant | `holos/README.md`, Variants |
| An add-on, a package | a component | `holos/components/`, `holos/registry.cue` |
| What a cluster installs | the stack, by priority | `holos/registry.cue`, `holos/README.md`, The stack |
| Generated manifests | the render | `holos/deploy/` |
| A local cluster, like kind | tidepool | `providers/talos/clusters/tidepool/` |
| The maintainer's lab clusters | the garage: treasury, cartography, marina | `holos/clusters.cue` |
| The white-label brand | Bank of the Salish Sea, `Brand` | `holos/brand.cue` |

## After the first workload, by persona

These are pointers into the reference, not paths anyone has tested end to
end for a newcomer.

- **A platform engineer adds a component.** A directory under
  `holos/components/<name>/`, an entry with its `priority` in
  `holos/registry.cue`, its versions in every `holos/pins/<cluster>.cue`, and a
  render. Read `holos/README.md`, The stack, Versions and Components, and a
  small component such as `holos/components/cert-manager/`.
- **A vendor makes a product and sets the brand.** A product in
  `holos/products/<product>.cue`, rendered by
  `holos/components/product-<product>/`, which a claim's owner binds in
  `holos/bindings/`; `holos/products/planboard.cue` is the one example. Read
  `holos/README.md`, Products and bindings. The brand is `Brand` in
  `holos/brand.cue`; the guide's Change the brand shows what it renames.
  Planboard's images are in Quay, so it cannot be bound on tidepool, whose
  registry is plain.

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
`apiServer`, the stack in `holos/registry.cue`, the claims, people, products
and bindings, Argo CD syncing the render from git, and the brand.

**What you would build**: the cluster and a provider for it (the provider
layers are described in `README.md`, Code), the variant arms it needs, and,
for a multi-tenant platform on AWS, each tenant's namespace identity
federated through the cluster's OIDC issuer to an IAM role in that tenant's
AWS account. Side by side, the maintainer's sketch of that last part:

| A claim's part | The AWS part |
| --- | --- |
| The claim's namespace, `<claim>` | The trust policy's `sub`, `system:serviceaccount:<claim>:<serviceaccount>` |
| A `ServiceAccount` in the claim's own manifests (an allowed kind: `holos/README.md`, A claim's own manifests) | An IAM role in the tenant's account, which trusts that `sub` |
| The cluster's `serviceAccountIssuer` in `holos/clusters.cue`, the `iss` of its ServiceAccount tokens | An IAM OIDC identity provider for that issuer, in the tenant's account |
| The claim's owners, editors and viewers | Who in the tenant's account may change that role, outside the platform |

The platform renders none of the AWS parts today.
