# The Bank of the Salish Sea platform

Terms with a meaning of their own here, such as atespace or ate-client ksa
token, are in the [glossary](../docs/glossary.md).

This directory is the distro's platform, Bank of the Salish Sea: CUE that
renders every component's Kubernetes manifests into `deploy/`, as a v1beta1
platform of the holos tool, as released in holos v0.108.0 and rendered with
the v0.108.1 that `tools.sh` pins. The platform's components are moving
from v1alpha6 BuildPlans to v1beta1 TaskSets, and the `typemeta.yaml` in
each component's directory says which. Bank of the Salish Sea is the brand,
`Brand` in `brand.cue`, which every name the distribution chooses for
itself is built from; a vendor's distribution sets its own there, and the
names follow. It is its own CUE module
(`go.holos.run/distro/holos`) beside the Go module at the repository root.

```text
holos/
├── cue.mod/        CUE module; the v1alpha6 and v1beta1 schemas holos init platform writes
├── brand.cue       the distribution's brand, Bank of the Salish Sea, which its own names are built from
├── clusters.cue    per-site and per-cluster data
├── pins/           every cluster's versions and digests: their schema, and a file per cluster
├── registry.cue    the components, in sync order
├── collections.cue the ProjectClaim, people, product and binding collections, bound into the platform, which claims, people and bindings each cluster takes, and the owners' group and user definitions
├── argocd.cue      Argo CD's namespace and project, the shape of a cluster's source, and upstream, the garage's
├── private-ca.cue  the names of the private CA and its trust bundle, and the shape of its requesters
├── istio.cue       the mesh's namespace, charts and trust domain
├── substrate.cue   the names Substrate is reached by
├── kagent.cue      kagent's namespace and controller identity, which Substrate trusts
├── signing-keys/   the public keys upstream's commits on main are signed with
├── attestation-keys/ the public keys of cmd/promote's attestations: the render worker's and break-glass's
├── projects/       the ProjectClaim collection: its schema, and a file per project
├── people/         the people collection: its schema, and a file per person
├── products/       the product collection: its schema, and a file per product
├── bindings/       the collection of bindings: its schema, and a file per binding
├── platform/       the Platform: the registry, rendered per cluster
├── components/     one directory per component, each producing a BuildPlan
├── vendor/         the Substrate fork's files a component renders from, at the pinned commit (go generate ./...)
├── tools.sh        installs the tools a render runs, at their pinned versions
├── render.sh       checks the tools, then cue vet and the render
└── deploy/         rendered manifests, committed; never edited by hand
```

## Before you start

This README is the reference for every component and the runbook of the
garage, the maintainer's clusters. A newcomer starts with the
[getting-started guide](../docs/getting-started.md) instead, which has every
command from a clone to a workload of your own on tidepool, the laptop
cluster; tidepool has none of the garage's shell variables below, nor its
Ceph host. The tidepool sections here, under Clusters and Projects, say what
the guide's commands do.

The commands in this README act on one cluster, named by five shell
variables. Set them first, in every shell the commands run in:

```sh
cluster=treasury
domain=$cluster.bank.internal
root_ca=$HOME/$cluster-root-ca.pem
ceph_pool=$cluster-rbd
ceph_user=$cluster
```

`cluster` is the cluster the commands act on. `domain` is its
`ingressDomain`, the zone every service is named in, `<service>.$domain`.
`root_ca` is the file its private root is exported to (The private CA,
below). `ceph_pool` and `ceph_user` are its `storage.ceph.pool` and
`storage.ceph.user` in `clusters.cue`. `ceph_user` is the bare name, as `clusters.cue` has it and
as the Secret's `userID` holds it: `cartography`, not `client.cartography`.
The commands add `client.` where Ceph wants the full name, and the Secret is
`ceph-client-$ceph_user`.

Another cluster changes `cluster=`. Every garage cluster's Ceph names are
`<cluster>-rbd` and `<cluster>`, since treasury was rebuilt on 2026-12-12
with them in place of its old `k8s-rbd` and `k8s`. A pool or user left over from another cluster would act on that
cluster's volumes or key, so check them against the render, from this
directory:

```sh
grep -E ' pool:|node-stage-secret-name:' deploy/clusters/$cluster/components/ceph-csi-rbd/storageclass-ceph-rbd.yaml
# ceph-client-$ceph_user, then $ceph_pool
```

`domain` and `root_ca` follow from `$cluster`, and so do the admin configs,
while the cluster keeps the default `ingressDomain`,
`<cluster>.<privateDomain>` (Clusters, below), and was built with
`talosvm up` with `HOLOS_TALOS_DIR` unset, so its admin
kubeconfig and talosconfig are in `~/.config/holos/talos/<cluster>/`. Every block that runs admin commands
starts by exporting `KUBECONFIG`, and `TALOSCONFIG` where it runs
`talosctl`, from `$cluster`, so it never acts on whatever cluster the shell
last pointed at. The blocks that log in through Keycloak use the kubectl
context and user `$cluster-oidc` instead (Logging in with kubectl, below).

The commands that reach Ceph run on the Ceph host (`ssh root@$CEPH_HOST`),
which is the same for every cluster on the site (Storage, below).

The same names stand for their values outside the shell too: a URL to open
in a browser, such as `https://argocd.$domain`, or a path in an instruction,
is your cluster's. Email addresses are identities, not hostnames, such as
`jeff@bank.internal`, on every cluster, and never take `$domain`. The ones the
platform derives are in the site's `emailDomain` (Clusters, below), which in
the garage is `bank.internal`, as its zone is.
Expected-output comments follow `$domain` and `$cluster` too. Prose that
describes the platform as it runs names `treasury`, the garage's first cluster,
and its hosts, such as `keycloak.treasury.bank.internal`, and recorded logs
and IP addresses, such as the gateway's <gateway address>, are treasury's.

## Clusters

`clusters.cue` holds everything that differs between clusters: the site the
cluster runs in, the repository Argo CD syncs it from and the keys a commit
there must be signed with (`source`, Argo CD, below), the Kubernetes networks
Talos configured, the node uplink, its storage, registry and ingress (Variants,
below), the optional components it takes, and any labels of its own. Components read their cluster as
`Cluster`; none names a cluster, an address or a person. Every cluster in
`clusters` gets the registry's stack up to `standard`, less the entries that
require a variant it is not on, the optional components it names and the
ProjectClaims that select it (The stack, below), rendered to
`deploy/clusters/<cluster>/components/<component>/`, one file per resource.

A site, `sites.<name>` (`#Site`), is what its clusters share:

- `privateDomain`, its private DNS zone, which every hostname is under.
- `emailDomain`, the domain of the emails the platform derives,
  `<user>@<emailDomain>`: `svc-quay-controller`'s, each Quay organization's
  and the planning agent's of a claim bound to `planboard`,
  `planboard-agent@<emailDomain>`. It is
  required and has no default, and is not the zone: an email is an identity,
  and a zone such as `localhost` is no domain anyone has mail in. The
  garage's is `bank.internal`, the same as its zone.
- `owners`, the platform's people, keyed by email with a first and last name,
  at least one. Each is a realm user, a `User` in `keycloak` with a password
  generated in the cluster, a member of `/platform/owners`, a `kubectl` user
  and a Quay superuser, on every cluster of the site (The realm, below). The garage's is
  `jeff@bank.internal`.
- `dns`, how a pod resolves the names under the zone, one of two, with no
  default. `forward: resolvers: [...]` is the garage's: its router serves the
  zone, and CoreDNS forwards the zone to it. `rewrite: {}` is for a site with
  no resolver to forward to: CoreDNS answers every name under the cluster's
  `ingressDomain` with the ingress Gateway's Service (CoreDNS, below), so a
  cluster there names its API endpoint by address or outside `ingressDomain`,
  which `cue vet` checks (tidepool, below). tidepool's site, `laptop`, is the
  one on it.
- `ceph`, the Ceph cluster its hosts run, which a site with none leaves out.
  A cluster whose `storage` is `ceph` on such a site fails `cue vet` with a
  sentence naming the cluster and the site (`#Cluster.cephCluster`).

A site that leaves out `emailDomain`, `dns` or an owner's name fails `cue vet`,
and so `render.sh`, which says only that some instances are incomplete;
`cue vet -c` names the field.

```cue
sites: example: {
	privateDomain: "example.internal"
	emailDomain:   "example.com"
	owners: "alice@example.com": {firstName: "Alice", lastName: "Smith"}
	dns: forward: resolvers: ["192.0.2.53"]
	ceph: {fsid: "...", monitors: ["192.0.2.1:6789"]}
}
```

`metadata.labels` is what a claim's `clusterSelector` selects on, under
Kubernetes' rules for a label's key and value. Every cluster gets two from
its data, as Kubernetes sets `kubernetes.io/metadata.name`, and `clusters.cue`
does not spell them out; treasury's are `holos.run/cluster-name: treasury` and
`holos.run/site: garage`. A cluster adds its own with
`metadata: labels: "example.com/tier": "lab"`.

### Variants

Every cluster states three unions, writing exactly one arm of each. None has
a default, so a cluster that states none of a union, or both arms of one,
fails `cue vet` (`cue vet -c` names the field), and nothing a cluster lacks
is assumed of it:

| Union | Arms | What the arm brings |
| --- | --- | --- |
| `storage` | `ceph: {pool, user}` | `ceph-csi-rbd`, whose `ceph-rbd` is the default class, against the site's Ceph |
| | `localPath: {}` | no `ceph-csi-rbd`; `local-path` is the default class |
| `registry` | `quay: {}` | `quay`, and everything that couples to it |
| | `plain: {host: "<host>[:<port>]", address?}` | no Quay; a claim's ConfigMap `project` names `host` as its images' registry, and on `localhost` atelet pulls from `address` (The plain registry, below) |
| `ingress` | `loadBalancer: {start, stop, gateway?}` | LB IPAM pools, an L2 announcement policy and a Gateway at a reserved address |
| | `hostPort: {nodePorts?}` | a NodePort gateway Service on pinned ports, `https: 30443` and `http: 30080` by default |

The garage's clusters are on `ceph`, `quay` and `loadBalancer`, and write all
three out. A laptop cluster, Talos in Docker, is on the other three.

A registry entry that works on one arm alone says so with `requires`
(`#Registration`, The stack, below): `ceph-csi-rbd` requires `storage: "ceph"`
and `quay` `registry: "quay"`, and a cluster on the other arm does not take
them. `local-path` is on every cluster: the fallback where storage is `ceph`,
and the default class where it is `localPath`. Every component claims its
volumes on the default class (`Storage`, `components/storage.cue`): CloudNativePG
clusters leave the class out, and `rustfs`, whose chart must name one, names
`Storage.defaultClass`.

What couples to Quay renders only where `registry` is `quay` (`Quay.enabled`,
`components/quay.cue`): the realm user `svc-quay-controller`, the platform
controller's Quay credential, which the `quay` component copies, a claim's
`Organization`, the names Quay reserves (`Projects.reserved`), RustFS's `quay`
bucket and the gateway's `quay` host. A product whose images are in Quay says
so with its own `requires` (`#Product`, `products/products.cue`), as
`planboard` does, and a binding of it on a `plain` cluster fails `cue vet` and
the render of its component with a sentence naming the product, the claim and
the cluster (`productVariants`, `collections.cue`):

```
productVariants.tidepool."product-planboard-choria": conflicting values
"product planboard, bound to claim choria, requires registry quay, which
cluster tidepool is not on: its registry is plain (clusters.cue)" and "choria"
```

Where `ingress` is `hostPort`, `cilium-resources` renders no pool and no L2
policy, the ingress `Gateway` asks for no address, and its Service, which
istiod makes, is a NodePort by the Gateway's
`networking.istio.io/service-type` annotation, with the node ports merged in
from the `service` key of its parameters ConfigMap. Publishing them on the
host, 443 to `nodePorts.https` and 80 to `nodePorts.http`, is the provider's
job: the Docker Compute provider publishes the ports the cluster's
`talosvm.json` lists as the worker's `publishedPorts`, on the host's loopback
([Docker provider](../providers/docker/README.md)).

### Garage clusters

The garage's ingress range is <gateway address> to .49, five blocks of four
addresses. `treasury` has the first, <gateway address> to .33, `cartography` the
second, .34 to .37, `marina` the third, .38 to .41, `shipyard` the fourth,
.42 to .45, and `ate1` the fifth, .46 to .49, so no block is free. A new cluster takes the next free block, syncs `upstream`, holos-run/distro's `main` signed with either
key (Signed commits, below), and states its control plane's address and its
Ceph pool and user, which have no defaults:

```cue
clusters: example: {
	site: sites.garage
	source: upstream
	storage: ceph: {pool: "example-rbd", user: "example"}
	registry: quay: {}
	ingress: loadBalancer: {start: "<gateway address>", stop: "<last gateway address>"}
	// With no endpoint in talosvm.json: "https://<control plane address>:6443".
	serviceAccountIssuer: "https://api.example.bank.internal:6443"
	apiServer: address: "<control plane address>"
}
```

`serviceAccountIssuer` and `apiServer.address` are recorded, not chosen.
`apiServer.address` is always the control plane's address, its slot's first,
which `talosvm.json` sets as `firstAddress`. `serviceAccountIssuer` is the
endpoint `talosvm gen` generates the cluster with:
`https://<address>:6443` on the same address, unless `talosvm.json` sets
`endpoint`, a DNS name, which makes it `https://<endpoint>:6443`
([Config](../providers/talos/README.md#config)). A cluster whose `talosvm.json`
sets `kubernetesVersion` records that here as `kubernetesVersion` too.

Its names are `<service>.example.bank.internal`, under its own
`*.example.bank.internal` wildcard, and the router gets a line of its own
pointing that subdomain at its Gateway, `/example.bank.internal/<gateway address>`
(`providers/proxmox/README.md`, "DNS"). A cluster that names its endpoint, as
this one does, needs a second, more specific line for the name, at its control
plane's address, `/api.example.bank.internal/<control plane address>`. The whole procedure is
under Adding a cluster, below.

The ingress Gateway's address, `ingress.loadBalancer.gateway`, the block's first
unless set, is reserved, so the private zone's wildcard record stays right
when the Gateway or the cluster is recreated. `cilium-resources` splits the
block into two `CiliumLoadBalancerIPPool`s that do not overlap:

- `<cluster>` (`treasury`) holds only the gateway's address and selects only
  the gateway's Service, by the `gateway.networking.k8s.io/gateway-name` label
  istiod sets on it and the `io.kubernetes.service.namespace` label LB IPAM
  adds to every Service. No other Service can be given the address, whatever
  order things start in, even one that asks for it; it stays Pending with
  `pool_selector_mismatch`.
- `<cluster>-general` (`treasury-general`) holds the rest of the block,
  the rest of the site's range, for every namespace but the gateway's. The gateway's
  Service matches only the first pool, so it can be given nothing else.

The pool holding the gateway's address keeps the cluster's name, the name the
single pool had: narrowing a pool in place carries the gateway's allocation
over, where removing or renaming it releases the address first and the
Service would lose it, however briefly, until the new pool appeared.

`ingress.loadBalancer` requires the block to run forward and `gateway` to lie
in it, comparing the addresses as numbers, so a bad value fails `cue vet`.
`holos render platform` does not report it: it renders no components and
exits 0, which is why the render procedure runs `cue vet` first.

To change the gateway's address, set `ingress.loadBalancer.gateway` (or the block)
and render; the Gateway's `spec.addresses` and both pools follow. Then
change the cluster's router line, `/<cluster>.bank.internal/<address>`, to
match.

### tidepool

`tidepool` is a newcomer's laptop cluster: Talos in Docker on one 16 GB Linux
machine, one control plane and one worker. It is on the site `laptop`, whose
zone is `localhost` and whose email domain is `example.com`, both reserved by
RFC 2606, with `dns: rewrite: {}`, no Ceph, and one owner, a sample admin,
`admin@example.com`, so the committed render serves every newcomer unchanged.
`admin` is a name Keycloak keeps in its master realm alone, and Quay, which
reserves names of its own, is not on tidepool.

- Its names are `<service>.tidepool.localhost`, the default `ingressDomain`.
- It is on the other arm of every union: `storage: localPath: {}`,
  `registry: plain: {host: "localhost:5001", address: "10.213.17.5"}` and
  `ingress: hostPort: {}`, so its tree has no `ceph-csi-rbd`, no Quay and no
  load balancer pool. Its images are in the plain registry beside it (The
  plain registry, below).
- It takes `substrate` and `substrate-shim`, which a claim's atespace needs,
  and no other optional component, and runs the gVisor class alone.
- Its nodes are on the Docker network 10.213.17.0/24, `tidepool-cp-1` at .10
  and `tidepool-general-1` at .11
  ([`talosvm.json`](../providers/talos/clusters/tidepool/talosvm.json)). The
  subnet is fixed, since the API server's address and the issuer are baked
  into the render, and chosen clear of home networks, VPNs, Docker's own pools
  and talosctl's 10.5.0.0/24.
- `serviceAccountIssuer` is `https://10.213.17.10:6443`, the control plane's
  address. On a `dns: rewrite` site a name under `ingressDomain` resolves, for
  a pod, to the ingress Gateway, and Substrate discovers the issuer from a pod,
  so a cluster there whose issuer is under its `ingressDomain` fails `cue vet`
  with a sentence naming the cluster, the issuer and the site
  (`issuerOutsideIngressDomain`, `clusters.cue`).
- Its `source` is `upstream`, holos-run/distro's `main` with its two signing
  keys, when there is no `fork.cue`, and the fork's URL with no signing keys
  when `fork.cue` defines `fork.repoURL`, at `fork.targetRevision`, or `main`
  when that is left out (Argo CD and Signed commits, below). The committed
  render, made upstream with no `fork.cue`, syncs holos-run/distro signed; a
  fork's render follows the fork unsigned. `tidepool.sh up` writes `fork.cue`
  (One command, below).
- It carries the label `holos.run/tier: laptop` beside the two every cluster
  gets, so a claim selects it as `holos.run/cluster-name: tidepool` or any
  laptop cluster by its tier.

Each node's memory limit is its `talosvm.json`'s, 3.5 GiB for the control
plane and 7 GiB for the worker. A limit does not change what the kubelet reads
as the node's memory, which is the host's. tidepool's kubelet reservations are
its own Talos patches beside it
([Patches](../providers/talos/README.md#patches)); the hard eviction threshold
depends on the host, so `talosvm gen` works it out for each node from the
host's memory, which the Docker provider reads, the node's limit, and its
`evictionMarginMiB` in `talosvm.json`.

The control plane keeps its `NoSchedule` taint, so every pod but a
DaemonSet's lands on the one worker, and the scheduler places pods by their
memory requests, not by what they use. A cluster's `sizing` (`#Cluster`,
`clusters.cue`) is where it departs from the garage's counts and requests,
and a cluster that states none renders as the garage does. tidepool's runs one
of each replicated pod, the ingress gateway, the authenticator and its
Gateway, CoreDNS, Cilium's operator, ate-api-server, ate-idp-server and the
Substrate shim's Gateway, and one gVisor worker in place of three, the trims
the gVisor spike measured. Cilium's operator runs one to a node and keeps off
the control plane, so a second one fits only on a control plane Talos has not
labelled yet, at bootstrap, and its kubelet refuses it when the node next
starts, which leaves the operator one short and `cilium` never `Healthy`
after a restart; `TestTidepoolOneToANode` holds every such Deployment on
tidepool to one replica. It lowers the requests of the pods that ask for far more than they
use, to the working sets the spike read on marina with headroom:

| Container | Request | tidepool | Working set on marina |
| --- | --- | --- | --- |
| istiod | 2048Mi | 256Mi | 161 MiB with Istio CNI and ztunnel |
| ztunnel | 512Mi | 128Mi | in the 161 MiB |
| Keycloak operator | 450Mi | 320Mi | 279 MiB |
| Keycloak's database | 256Mi | 192Mi | 121 MiB |
| Substrate's database | 256Mi | 192Mi | in ate-system's 445 MiB |
| atenet-egress's sdsmint | 512Mi | 128Mi | in ate-system's 445 MiB |

Keycloak keeps its 1Gi, of which its 752 MiB is three quarters; its realm
import's Job inherits the same request on the first boot. `holos/rendertest`'s
`TestTidepoolWorkerMemoryRequests` adds up what the worker's pods request and
fails when it is more than the worker's allocatable on a 16 GiB host (Render,
below).

The Docker provider builds tidepool's machines and the Talos layer
configures them ([tidepool, on Docker](../providers/talos/README.md#tidepool-on-docker)),
and `plain-registry` runs its registry (The plain registry, below).
`tidepool.sh up` does all of it, and the steps below that Adding a cluster
does by hand (One command, below).

#### One command

`tidepool.sh up`, at the repository's root, brings tidepool up from a clone
of a fork of the distro, unattended, and is the whole of Adding a cluster,
above, for tidepool: the pull request of steps 1 to 3 is the push it asks
for, and steps 4 to 17 are its own, but for the trust of the private root on
the host, which it prints for the newcomer to run, since that takes sudo. The
commands, `holos/tools.sh`, `holos/tools.sh talosctl` and `tidepool.sh up`
twice, with the push between, are the getting-started guide's
([One command](../docs/getting-started.md#one-command)).

The host is a Linux machine with rootful Docker 28 or later, a kernel at
Talos v1.14's floor ([The image](../providers/talos/README.md#the-image)),
16 GB of memory and 6 CPUs, and the ports 443, 80 and 5001 free on its
loopback. The tools are git, Docker's CLI with buildx, Go at the version
`go.mod` and the Substrate fork's, `holos/vendor/substrate/go.mod`, ask for,
the four `tools.sh` installs and `talosctl`; `tidepool.sh` checks Go first,
and Debian 13's `golang-go` is older but fetches the toolchain the module
asks for itself, under its `GOTOOLCHAIN=auto`. The Talos containers are privileged and share the host's kernel,
so the cluster changes some of the host's kernel parameters, such as
`user.max_user_namespaces` and `kernel.panic`, until the host reboots ([The
Docker provider](../providers/docker/README.md#what-a-container-is)). What the
command does, in order, each step checking whether it is done before doing
anything, so a run that fails resumes where it stopped and a second run is
harmless:

1. **The preflight.** Docker answers, rootful, with cgroup v2, and its
   kernel runs Talos as a container, before anything is downloaded or made;
   then the tools, printing the command that installs each one missing
   (`holos/tools.sh`, `holos/tools.sh talosctl`) and installing nothing
   itself; then it builds `talosvm`, `plain-registry`, and `ate-setup` and
   `kubectl-ate` from the Substrate fork's source at the cluster's pin, into
   `.tools/bin`. The source is GitHub's archive of holos-run/substrate at the
   commit, extracted once into `holos/substrate/<commit>` in the user's cache
   directory (`~/.cache` on Linux) and reused; then `talosvm check -cluster tidepool`, the host's memory,
   CPUs, subnet and ports.
2. **The fork.** Argo CD syncs the fork on GitHub, not the working tree. The
   command writes `fork.cue` from `git remote get-url origin`, as HTTPS
   without a credential, an SSH origin included, and the branch checked out
   (`-revision` names another), and renders with `render.sh`. If the render
   changed, it stops with exit status 2 and prints the commit and the push
   to make. It never pushes. Then it reads the fork's branch as Argo CD
   does, anonymously over HTTPS at the URL `fork.cue` names, with `git
   ls-remote` and `git fetch` and no credential helper, not through
   `origin`, which may be SSH with this machine's keys. A branch that is not
   there, or that does not hold this render of tidepool, stops it the same
   way, with a push to make, or a pull where the fork is ahead of the clone
   or has diverged from it. A fork it cannot read anonymously is a failure,
   exit status 1, with what to check: that the fork is public, and that
   `origin` is not an SSH host alias, whose name would become the URL's
   host. A clone of holos-run/distro itself on `main` needs no `fork.cue`,
   and its committed render is used as it is. A clone of holos-run/distro
   itself on another branch gets a `fork.cue` that points tidepool at that
   branch unsigned, with a loud warning; where the render changed, the
   command prints the `git add` and `git commit` to make, as it does for a
   fork, but never a push to holos-run/distro: a newcomer forks it first.
   The fork commits `fork.cue` and the render made from it, since that render
   is what Argo CD syncs (Argo CD, below). Only holos-run/distro itself
   refuses them: its CI fails on a tracked `fork.cue`, and on a committed
   tidepool that syncs anything but holos-run/distro `main` with both signing
   keys (the `no fork.cue upstream` step, `.github/workflows/ci.yaml`, which
   runs on holos-run/distro alone, so a fork's own CI passes). A pull request
   from the fork back to holos-run/distro removes `fork.cue`, with `git rm
   holos/fork.cue`, and commits a fresh `./render.sh` made without it, since
   upstream's CI also checks that `deploy/` is the render.
3. **The machines and Talos.** `talosvm create`, the wait for each node to
   answer in maintenance mode, and `talosvm up`, unless the API server
   answers with both nodes registered.
4. **The plain registry**, `plain-registry up`, and the demo actor's image,
   `traefik/whoami` v1.12.0, copied whole into it as
   `localhost:5001/demo/echo:v1.12.0` with `docker buildx imagetools
   create`, which keeps its index digest, `sha256:c4717a8d…`, the garage's
   pin, rather than a digest of the host's platform alone.
5. **The first applies** of Bootstrap Argo CD, below: Cilium, CoreDNS, Argo
   CD and the management namespaces, each rolled out before the next, then
   the AppProject and the root, unless the root Application is there.
6. **The wait.** It reads the Applications every ten seconds and says which
   one the root waits on, its state, for how long, and how long it took on
   the first boot recorded below, and each Application as it turns `Synced`
   and `Healthy`. On the way it makes Substrate's key pools with `ate-setup`
   as soon as `ate-system` and `podcertificate-controller-system` exist,
   well inside their ten minutes; once `private-ca-bundle` is `Healthy` it
   gives the nodes the private root with `talosvm trust` and restarts
   `argocd-server` if a pod of it started before the root's ConfigMap was
   written; and it syncs again, with the patch below, any `Application`
   whose last sync ended `Failed` or `Error` with its retries spent, the
   root's ten retries above all, which a first pull of every image on a home
   connection outlasts. It ends when every Application is `Synced` and
   `Healthy` and each of those hand steps has worked; a hand step that
   fails is tried again on the next read. It gives up after `-timeout`, two
   hours by default, naming what is left, and a second run carries on
   waiting and makes sure of each hand step again, each being harmless to
   repeat.
7. **The demo atespace** and an actor of each of its two templates, from the
   image in the plain registry by digest (Bringing Substrate up, below).
8. **The ending.** The URLs, the sample admin's username, the command that
   prints its password, the kubeconfig, and the trust step, `talosvm root`
   (Names and trust on tidepool, below). Each command it prints, and each
   that `down` prints, runs as printed from any directory, the home
   directory too, with nothing of the clone's on `PATH`: `talosvm root` as
   `(cd <clone> && PATH=<clone>/.tools/bin:"$PATH" talosvm root -cluster
   tidepool)`, since it finds `talosvm.json` from the working directory and
   runs `kubectl`, with `HOLOS_TALOS_DIR=<dir>` in front when `up` ran with
   it set, so `talosvm` reads the same state directory; `talosvm untrust`, `kubectl ate` and `tidepool.sh` by
   their paths in the clone; and `kubectl` with the cluster's kubeconfig.

`istio-cni`'s DNS capture, which has to be off before Keycloak's users are
made (Names and trust on tidepool, below), is in the render the command
checks is on the fork, so Argo CD syncs it from the first wave.

On a fresh Debian 13 VM (QEMU on KVM, 8 vCPUs, 16 GiB, the trixie-backports
kernel 7.3.4, Docker 29.10.1 and Debian's `golang-go` 1.24.4) with a fast
connection, on 2026-11-30, from a clone of a branch of holos-run/distro:

| Step | Wall clock | Downloaded |
| --- | --- | --- |
| `git clone`, `tools.sh`, `tools.sh talosctl` | 17 s | 275 MB |
| The first `tidepool.sh up`, to the push it asked for, exit status 2: Go 1.25 and 1.27.4 fetched by `golang-go`, the Substrate programs' modules and their build | 2 min 34 s | 146 MB |
| The commit and the push | seconds | |
| The second `tidepool.sh up`, to every Application `Synced` and `Healthy` and the demo actors | 27 min 32 s | 3,439 MB |
| In all, from the first `tidepool.sh up` | 30 min 16 s | 3,585 MB, 3,860 MB with the clone and the tools |

Most of the second run is the wait, 21 minutes from the root's creation to
the root `Synced` and `Healthy`, and most of that is image pulls: Keycloak
took 3 minutes, `substrate` 3 and `external-secrets` 2. The root's retries
did not run out on that connection. A third run, on the cluster that was up,
took 71 seconds, of which the render is most, and changed nothing. The
nodes' containers then used 2.9 of 3.5 GiB and 5.5 of 7 GiB, and the VM had
8 GiB available.

A second walk, later on 2026-11-30, followed the [getting-started
guide](../docs/getting-started.md) alone on a VM built the same way: the
first `tidepool.sh up` stopped for the push after 2 min 39 s, the second
took 22 min 8 s, the guide's claim, `rosa-app`, was `Synced` and `Healthy`
143 seconds after its push, and `tidepool.sh down` took 76 seconds. A third
walk, on 2026-12-01, on a VM built the same way, was made by a coding agent
with no memory of this repository, given a newcomer's question: the first
`tidepool.sh up` stopped for the push after 2 min 57 s, and the second took
32 min 30 s. Four more runs, on 2026-12-01, on VMs built the same way, by
coding agents with no memory of this repository, took 32, 31, 32 and 36
minutes for the second `tidepool.sh up`. Plan for 22 to 40 minutes for the
second `tidepool.sh up`, and about 25 to 45 minutes in all from a plain
clone.

#### Restarting, tearing down and starting over

`tidepool.sh up` after a reboot or a restart of Docker brings the same
cluster back; `tidepool.sh down` tears it down and prints what takes sudo to
undo; `tidepool.sh up` after a down builds a new cluster, with a new root. The
commands are the getting-started guide's
([Living with it](../docs/getting-started.md#living-with-it)).

**Restart.** The Talos containers and the plain registry have no restart
policy, so after the host reboots, or Docker restarts, they are stopped, and
`tidepool.sh up` is the restart. The machines' state is on named volumes and
their addresses are fixed, so `talosvm create` starts the same containers on
the same volumes, `plain-registry up` the registry on its own, and the
machines, which kept their config, bring etcd and the API server back
themselves: the step waits for the API server rather than running `talosvm
up`. The cluster is the one that was there, with the same private root, the
same generated passwords and the workloads it ran. Every other step finds
itself done. A pod from before the restart is not in the ambient mesh, and
its traffic fails until it is made again, whenever its containers started:
the pod object keeps its `ambient.istio.io/redirection: enabled`
annotation, but the CNI add for the sandbox the kubelet gives it fails with
"no ztunnel connection" while ztunnel is not ready, and istio-cni then finds
the old pod without a network namespace and leaves it. A wait that ends
records the time in `up-completed` in the state directory, and the machines
step reads each Talos container's start from Docker: one that started after
the last `up` ended was restarted, whoever started it, `up` itself,
`talosvm create`, `docker start` or Docker's live restore, and the step
marks the cluster restarted (`restarted`), at the earliest start of those
containers. While a mark is there, the `up` after it not ended, a
container that starts again after the mark's last start is a new restart,
from its own start, so the pods made again since are made again once more.
The wait then makes again, once every istio-cni and ztunnel pod is ready
with containers started since, the pods of the mesh created before the
restart: Running or Pending pods a controller owns, a running Job's among
them, in a namespace labelled `istio.io/dataplane-mode=ambient` or labelled
so themselves, and not opted out with `none`. A bare pod from before the
restart is not deleted, since nothing would make it again: the wait names
each one, out of the mesh, for you to delete and create again.

Two readers of Keycloak start while it is down and retry slowly. istiod,
which comes back with its node while Keycloak is still out of the mesh,
fails to fetch the realm's JWKS and keeps a key that matches nothing, so
every token through the Substrate shim gets `Jwt verification fails` until
a refresh, 17 minutes after `up` ended on the VM below (Checking the shim,
below). The authenticator, made again by the repair before Keycloak is
ready, fails its Backend's OIDC discovery and retries with a backoff that
grows to minutes, and `kubectl --context tidepool-oidc` gets a 403 until
then. So after the repair the wait reads the render's issuers, those of the
`RequestAuthentication`s and the `Backend`s, and waits for each to serve its
discovery document and JWKS through the ingress gateway, at the port
`talosvm.json` publishes on the host's 443, trusting the cluster's root. That
is a little after Keycloak's Application turns `Healthy`, and the wait says
why it is still waiting, once a minute. It records when Keycloak first
answered in the mark, then restarts istiod if a pod of it started before
that, and the authenticator's Deployment, by its name in the render, if a
`Backend`'s `Ready` condition has not turned `True` since the repair. It goes
on until istiod runs from since Keycloak answered and every `Backend` is
`Ready`, or names a `Backend` still not `Ready` five minutes after the
authenticator's restart and goes on without it. The mark records the repair
and Keycloak's answer and goes when the wait ends, so a rerun neither
repeats the repair or the restarts nor skips the wait for fresh statuses.
Right after the machines start, Argo CD and the kubelets still report what
they saw before they stopped, so on a restart the wait counts an Application
only once Argo CD has reconciled it since the pods were made again, and the
demo step waits for Substrate's API.

An actor that was running when the machines stopped comes back
`ACTOR_STATE_CRASHED`, "worker restarted while hosting the actor", and
answers nothing, the shim reporting a 503, until it is reverted to its
snapshot (`kubectl ate revert actor`), after which the next request wakes
it. So after the repair, once Substrate's API answers, the wait reads the
actors of every atespace (`kubectl ate get actors -A`). It reverts the
demo's own crashed actors, and any left `ACTOR_STATE_REVERTING` by a revert
that did not finish: those the demo step makes, `echo` and `other` in the
`demo` atespace, each of the demo template of its name. That is all it
checks, so an actor you make again yourself as `demo/echo` of the template
`demo/echo` counts as the demo's. It reverts no other actor, but names each
crashed one, once, with the command that reverts it, by the path of the
clone's `kubectl-ate-<commit>` and with the cluster's kubeconfig, for you to
run if you want it back. An actor still recorded running from before the
restart, whose sandbox went with the machines, is crashed by Substrate once
it sees its worker restarted; but a worker the restart did not touch, as
after a `docker restart` of the control plane alone, or one that never comes
back, never re-registers. So the wait names such an actor of yours at once,
and waits ten minutes from Substrate's first answer for the demo's to
crash, then reverts them as they are. A revert that fails is said with the
command, and tried on the next reads, three times in all, after which the
actor is named and the wait goes on. The wait does not end until this is
done; if Substrate's API never answers, it names the step at the timeout,
and the mark stays, so the next `up` tries again. One restart is not
repaired: a `docker restart` of the control plane's container alone. The
mesh repair waits for every istio-cni and ztunnel pod to have started since
the restart, those DaemonSets run only on the worker, and the worker's never
restart, so `up` waits to its timeout although the cluster keeps working.
Restart both containers instead, or Docker itself. The ending says that the machine trusts
the root already when it does, and names its hosts. One node cannot be
restarted alone: Talos refuses `talosctl reboot` in a container, and
`talosvm restart` refuses tidepool by name.

On the Debian 13 VM above, after a reboot of the VM, `tidepool.sh up` took
6 minutes: 50 seconds to the containers started, a minute more to the API
server, 2 to istio-cni and ztunnel ready and the pods made again, and 2 to
every Application read again and `Synced` and `Healthy`. The cluster came
back with the same root, the same generated password for
`admin@example.com`, the demo actors and `https://hello.tidepool.localhost/`
answering; the kubelogin token cached before the reboot still refreshed, and a
new device-code sign-in gave `oidc:admin`. After a restart of Docker with the
containers started by hand, and no pods made again, `hello` answered 503 for
the seven minutes it was watched, while every Application read `Synced` and
`Healthy`; Docker was then restarted again and `tidepool.sh up` run, which
found the containers stopped, and `hello` answered 200. That run came before
the check of the containers' start times: with it, `up` run on the containers
started by hand counts the restart as well, which the tests cover and the VM
run did not.

That run's repair chose the pods by when their containers started, and
missed most of them. On the same VM on 2026-11-30, with a bare pod
`hello/bare` added beforehand, the repair by creation time made eight pods
again, Keycloak's, hello's and the authenticator's among them, and named
`hello/bare`. After a reboot `tidepool.sh up` took 6 minutes, and after
`docker stop` and `docker start` of the containers 4; each time, with no pod
deleted by hand, `hello` answered 200, `admin@example.com` signed in to Argo
CD through Keycloak in Chromium, a new device-code sign-in gave `kubectl
--context tidepool-oidc auth whoami` `oidc:admin`, and a token got past the
Substrate shim's JWT check within a second of `up` ending. Before the wait
restarted istiod and the authenticator, the shim refused tokens for 17
minutes after `up` ended, and `auth whoami` failed with a 403 until the
authenticator's next retry. The demo actors came back `ACTOR_STATE_CRASHED`
after every restart, which the shim reports as a 503; `kubectl ate revert
actor echo -a demo` made `echo` answer again, which the wait now does
itself (above).

**Tear down.** `tidepool.sh down` removes, in order, the plain registry's
container and its volume with the images in it (`plain-registry down
-volume`), the Talos containers, their volumes and their network (`talosvm
destroy -yes`), checks that no container, volume or network carrying the
cluster's labels is left on Docker, then removes, from `~/.kube/config` and
the files `$KUBECONFIG` names, every context whose cluster is at
`k8s.tidepool.localhost` or the API server's address, with its cluster and
user, and the `tidepool-oidc` context of Logging in with kubectl, below,
working over every file together as kubectl merges them, so a user or
cluster that a context staying in any of them uses stays, and a file whose
current context went has it unset;
kubelogin's cached tokens whose issuer is the cluster's Keycloak, and
kubectl's discovery cache for those servers; and last the state directory,
`~/.config/holos/talos/tidepool`, whose `secrets.yaml` a later `up` would
otherwise reuse. Each part checks whether it is there first, so a second run
removes nothing and says so. It changes no trust store, `/etc/hosts` or
kernel parameter, which take sudo: it prints the commands that remove every
root of the cluster this machine still trusts, read from the stores, named by
fingerprint (`talosvm untrust`, below), the `sed` that removes the
`# holos tidepool` line from `/etc/hosts`, and the commands that put back the
kernel parameters the Talos containers changed. Those are the seven a node
changes on the host it shares, `fs.aio-max-nr`, `fs.inotify.max_user_instances`
and `max_user_watches`, `kernel.panic`, `kernel.panic_on_oops`,
`user.max_user_namespaces` and `vm.overcommit_memory`, which `up` records in
`host-sysctls.json` in the state directory before it makes the first
container; a reboot puts them back too. When every one of them holds Talos's
value already, as after an earlier cluster with no reboot since, the host's
own values are not known: `up` records none, and `down` names the ones still
at Talos's values instead of printing commands. Only those seven are ever
written back from the record.

It took about a minute on that VM, most of it the containers' 30-second
stop, and a second run removed nothing.

**Start over.** Every new cluster mints a new private root, all with the same
subject, so the roots of earlier tidepools would pile up in the trust stores,
each one still able to vouch for `*.tidepool.localhost`. `talosvm untrust
-cluster tidepool -sha256 <fingerprint>[,...]` reads this machine's stores,
the Debian and Fedora system stores, `~/.pki/nssdb` and every Firefox
profile's, and prints, running nothing, the commands that remove the roots
it names wherever they are ([The cluster's private
root](../providers/talos/README.md#the-clusters-private-root)). The ending of
`up` reads the same stores, and while one of them holds a root of the
cluster, a CA whose name constraints permit `tidepool.localhost`, that is not
the one the cluster serves, it refuses to give the trust step and gives the
untrust command instead, to run first; `talosvm root` refuses the same way.
`up` also removes a `trusted-roots.yaml` and `root-ca.pem` an earlier cluster
left in the state directory when it makes the machines anew, so the new
nodes are not given the old root.

On that VM a rebuild after a tear down, with the old root left trusted in the
system store and `~/.pki/nssdb`, took 26 minutes and ended by naming
`talosvm untrust` with the old root's fingerprint in place of the trust step,
and `talosvm root` refused the same way. The new root was added to
`~/.pki/nssdb` too, under the same nickname, before the untrust commands ran;
afterwards the store held the new root alone, and the next `up`, 58 seconds,
gave the trust step.

#### Names and trust on tidepool

A browser, `kubectl` and a pod each reach tidepool's
`<service>.tidepool.localhost` by name, and the host trusts the certificates
behind those names, in four pieces.

**The host's port.** The ingress gateway's Service is a `NodePort` on pinned
ports, the `hostPort` variant (The ingress gateway, below): 443 on 30443 and
80 on 30080. The Docker provider publishes the worker's two node ports on
the host's 127.0.0.1:443 and 127.0.0.1:80, from `publishedPorts` in
tidepool's `talosvm.json`, and nowhere beyond the host. Every listener of the
gateway is on one of the two: `https`, and the `ate` and `k8s` passthroughs
beside it, on 443, and the redirect on 80, so the one port serves the
browser, the actors and `kubectl` alike. Publishing them needs rootful Docker
and the two ports free on the host; `talosvm check -cluster tidepool` refuses
rootless Docker, and names the container or socket that holds either port,
before anything is made. The ports are on IPv4 loopback alone: a client that
tries `::1` first, as curl does for a `.localhost` name, falls back to
127.0.0.1.

**Names on the host.** Browsers and curl resolve every name under
`.localhost` to the loopback address themselves. Go programs built without
cgo, as `kubectl`, kubelogin, `argocd` and `talosctl` are released, ask DNS,
which answers `.localhost` only where systemd-resolved's stub is the
resolver; elsewhere `kubectl` fails with `no such host`. So the platform
names those programs use go into `/etc/hosts`: `k8s.tidepool.localhost`, the
API through the authenticator, `keycloak.tidepool.localhost`, which kubelogin
asks for a token, and `argocd.tidepool.localhost` (`talos.PlatformHosts`).
`talosctl` dials the nodes by address. A tenant's names, and the platform's
other names, are opened in a browser and need no line.

**Names in the cluster.** CoreDNS answers every name under
`tidepool.localhost` with the gateway's Service, the `dns: rewrite` of the
site (CoreDNS, below), so Argo CD, the authenticator and a claim's proxy reach
Keycloak at the name the browser uses, and the gateway serves it with the
same certificate. That needs the pods' queries to reach CoreDNS. In an
ambient namespace istio-cni sends a pod's DNS to ztunnel's proxy by default,
and ztunnel answers every name under `.localhost` with the loopback itself,
so the controller dialled `[::1]:443` for `keycloak.tidepool.localhost` and
the realm's users were never made. On a cluster whose names are under
`.localhost` the `istio-cni` component turns that capture off
(`ambient.dnsCapture: false`), and an ambient pod asks CoreDNS as any other
pod does. The capture's other use, answering a `ServiceEntry`'s hosts, is
lost there, and the Planboard product needs it (below). A client in a pod
that special-cases `.localhost` as curl does reaches its own loopback instead
and never asks CoreDNS: `curl https://hello.tidepool.localhost` in a pod is
refused, and `curl --resolve` to the address CoreDNS gives, or a Go or Java
client, is not. The platform's own callers are Go and Java.

**Trust.** The private root is minted in the cluster and never committed
(The private CA, below), and it may sign names only under
`tidepool.localhost`, `svc` and `svc.cluster.local`, and no IP address, which
is what makes trusting it on one's own machine reasonable. Once
`private-ca-bundle` is synced, `talosvm root` writes it to a file and prints,
without running them, the commands that trust it for Debian and Ubuntu, for
Fedora and for the NSS stores Chromium and Firefox read, with what those
miss, such as a snap's Chromium, then the `/etc/hosts` line and the commands
that undo all of it ([The cluster's private
root](../providers/talos/README.md#the-clusters-private-root)). It is one stop
for sudo, made by the newcomer or their agent; nothing changes a trust store
behind their back. `talosvm trust` gives the nodes the root, as the garage
does too (Trusting the root on the workers, under Quay, below).

```sh
go run ./providers/talos/cmd/talosvm trust -cluster tidepool
go run ./providers/talos/cmd/talosvm root  -cluster tidepool   # then run what it prints
```

`tidepool.sh up` runs the first itself and prints the second; the newcomer's
side of it, and the check that `https://hello.tidepool.localhost/` answers
after, are the getting-started guide's ([Trust the cluster's
root](../docs/getting-started.md#trust-the-clusters-root)).

`holos/rendertest`'s `TestTidepoolNames` holds these pieces together in the
committed render: the root's domain, a route on the gateway for each name
`talosvm root` puts in `/etc/hosts`, the listeners on 443 and 80, the node
ports and `talosvm.json`'s published ports, CoreDNS's rewrite and
`istio-cni`'s capture turned off. `TestDNSCaptureAndServiceEntries` checks,
on every cluster, that the capture is off exactly where the domain is under
`localhost`, and that no such cluster renders a `ServiceEntry`, whose hosts
only ztunnel's DNS proxy answers: the Planboard product's board reaches its
actor through one, so it cannot be bound to tidepool on that ground as well.

**A cluster on another machine.** `.localhost` is the machine the browser runs
on, so a tidepool on a remote machine, a VM or a box under the desk, is
reached through an SSH forward of its port 443 to the same port here, with
the root exported there, copied here and trusted here, and the `/etc/hosts`
line written here. The commands are the getting-started guide's ([The
limits](../docs/getting-started.md#the-limits)). Forward 443 itself, not a
port of your choosing: the gateway routes by name alone, but Keycloak sends
the browser to `https://keycloak.tidepool.localhost/...`, without a port,
during every sign-in.

### The plain registry

A cluster whose `registry` is `plain` pulls its claims' images from a registry
the platform does not run, with no authentication and no TLS. A claim gets no
Quay organization and no credential; its ConfigMap `project` names the
registry its images are under, as `registry`, and its images are
`<registry>/<claim>/<image>`. Anything that reaches the registry can overwrite
a tag the cluster then runs, which is acceptable on one person's machine, and
why the variant is named `plain` and no shared cluster takes it: deploy by
digest.

tidepool's is a `registry:2` container beside the cluster, on its Docker
network at 10.213.17.5, listening on 5001 and published on the host's
127.0.0.1:5001, which
[`plain-registry`](../providers/plainregistry/README.md) runs after
`talosvm create` has made the network:

```sh
go run ./providers/plainregistry/cmd/plain-registry up -cluster tidepool
docker push localhost:5001/<claim>/<image>:<tag>
```

The registry has no restart policy, so after the host reboots run
`plain-registry up` again, once `talosvm create` has started the machines.

Its name is `localhost:5001`, and one image name works from the three places
that pull it, each of which reaches a plain HTTP registry its own way:

| Client | How it reaches `localhost:5001` over plain HTTP |
| --- | --- |
| `docker push` on the host | Docker uses plain HTTP for `localhost` with no configuration, and the port is published there |
| containerd on a node | the cluster's Talos registry mirror, [`providers/talos/clusters/tidepool/all.yaml`](../providers/talos/clusters/tidepool/all.yaml), sends the name to `http://10.213.17.5:5001`, with no fallback to the node's own loopback |
| atelet in a pod | atelet pulls actor images itself and reads no containerd configuration, so the mirror does not reach it, and `localhost` in its pod is its own loopback: the `substrate` component gives it `--localhost-registry-replacement=10.213.17.5:5001`, upstream's flag for its kind install, which rewrites a reference on `localhost` to that address and pulls it over plain HTTP |

The address is `registry.plain.address`, which a plain registry on
`localhost` must state: one that does not fails `cue vet` with a sentence
naming the cluster and the registry (`registryAddress`, `clusters.cue`). The
port is 5001 and not `registry:2`'s 5000, which macOS's AirPlay receiver
holds. `holos/rendertest`'s `TestTidepoolPlainRegistry` holds the committed
render's atelet flag, the mirror and `talosvm.json` to one name and one
address, and `plain-registry` reads the mirror for where to run the registry.

A name under `tidepool.localhost`, such as `registry.tidepool.localhost:5000`,
was the first design, and does not work from the host: Docker 29 with its
default containerd image store asks such a name for HTTPS even when it
resolves to 127.0.0.1, so every newcomer would edit `/etc/docker/daemon.json`
and restart Docker before the cluster exists; and in a pod CoreDNS answers
every name under `tidepool.localhost` with the ingress gateway (CoreDNS,
below).

Products whose images are in Quay, Planboard among them, still require a
`quay` registry and refuse a `plain` cluster: their images would first have to
be copied into the plain registry under the claim.

### Versions

Every version and digest the platform renders into a cluster is in that
cluster's own file, `pins/<cluster>.cue`: charts, images, vendored releases and
the Substrate and kagent forks' commits. `clusters.cue` reads it as the cluster's
`pins`, and a component reads its own cluster's as `Cluster.pins`. What is not a
version, such as a name, a port or a policy, is the component's and shared.

`#Pins` (`pins/pins.cue`) is closed and has no defaults, and every cluster sets
every pin, those of components it does not take included. A pin left out fails
`cue vet` with the cluster and the pin, such as
`pinned."marina.cilium.version"`, a misspelt one with
`clusters.marina.pins.ciliun: field not allowed`, and a cluster with no file, or a
file of no cluster, with `pinFiles.example`. The render alone does not report
every one of these, so `cue vet ./...` comes first.

A bump edits one file and renders into one cluster's tree, so a merge moves that
cluster alone. To give another cluster the same versions, make the same edit in
its file. Substrate's files are vendored once for each commit a cluster pins,
in `vendor/substrate/<commit>/`, so its pin moves one cluster too (Substrate,
Bumping the pin, below). A chart or
a vendored release a bump brings, in `components/<name>/vendor/<version>/`,
stays beside what pins it until no cluster does. So delete a version's directory only once
`grep -rF '<version>' pins/` finds no cluster on it.

A component's code is shared. An edit to it, such as the new value a new chart
needs, renders into every cluster that takes it, so after a bump check that
`git status deploy/` lists only the cluster the bump names. An edit that must not
reach the others is conditional on the pin, such as
`if Cluster.pins.<name>.version == "<version>"`.

Two versions are not here. The Talos and Kubernetes versions are `talosVersion`
and `kubernetesVersion` in the cluster's `talosvm.json`, and the second in
`clusters.cue` too.

#### The holos-run images' pins are verified

`holosController` and `holosAuthenticator` pin images that holos-run builds,
`ghcr.io/holos-run/holos-controller` from `holos-run/controller` and
`ghcr.io/holos-run/holos-authenticator` from `holos-run/authenticator`.
`cmd/verify-pins` checks two things that name them:

- every cluster's two pins, read with `cue export ./pins -e pins`. A pin
  that is still a disjunction, such as `*"sha256:<a>" | "sha256:<b>"`, fails,
  since `cue export` takes its default and the render may take the other arm;
- every reference to either image under `deploy/clusters`, which must be
  `<image>:v<version>@sha256:<digest>` and its cluster's pin. One with no tag
  or no digest fails, and so does one that differs from the pin, an override
  in the CUE or a render not redone after a bump.

For each distinct image, version and digest among them it resolves the tag
`v<version>` in the registry, which must be the digest, and runs

```sh
gh attestation verify oci://<image>@<digest> --repo holos-run/<name> \
  --signer-workflow holos-run/<name>/.github/workflows/release.yaml \
  --source-ref refs/heads/main --deny-self-hosted-runners --format json
```

and exits 1 if anything fails: a digest no attestation from that workflow
covers, one of the other image, and one the version's tag does not point at.
It needs `cue` (`tools.sh`, or `tools.sh cue` for it alone) and `gh`, signed
in, on `PATH`. From the repository's root:

```sh
go run ./cmd/verify-pins
```

A reference to either image from another registry is not looked for.

CI's Verify pins workflow (`.github/workflows/verify-pins.yaml`) runs it on
every pull request and push to main, so a hand edit is caught too. It runs
the verifier, and the `tools.sh` that installs its `cue`, from the base
commit, and reads only `holos/` from the change, so a change cannot weaken
the check that judges it; a change to the verifier is checked by the old
one. The check is meant to be a required status check on main.

To move one of these pins, let the program do the edit. It checks the
version's digest, then writes the version and the digest into each cluster
named, all or none, and checks the pins again:

```sh
go run ./cmd/verify-pins bump holosController 0.24.1 marina
```

It does not vendor the release or render, so it does not read `deploy/`,
which has the old version until the render. It says whether
`components/<name>/vendor/<version>/` is still to vendor; then render as for
any bump, and run `go run ./cmd/verify-pins` again, which checks the render.

### The stack

The platform is a stack. Every entry in the registry (`registry.cue`) states
a `priority`, its level in the stack, in Debian's vocabulary: `required` at
the bottom, then `important`, then `standard`, and `optional` at the top.
The field has no default: a forgotten one that defaulted to `optional` would
render nowhere with every check passing. Left out, it fails `cue vet`, which
says only that some instances are incomplete; `cue vet -c` names the entry.

A cluster takes the stack up to `standard`, plus the optional components it
names in `components`. The cluster picks its components, as a Debian machine
picks its packages, and a component never names clusters. Treasury takes all
seven:

```cue
clusters: treasury: components: [
	"substrate",
	"substrate-shim",
	"kagent-crds",
	"kagent",
	"toolhive-crds",
	"toolhive-operator",
	"toolhive",
]
```

A cluster that sets no `components` takes none of them. Each name must be an
optional entry (`#OptionalComponents`), so a typo, a component further down
the stack, such as `quay`, or a claim, such as `project-payments`, fails
`cue vet`. As with `ingress.loadBalancer`, `holos render platform` does not
report it: it renders no components and exits 0.

A ProjectClaim's entry is `optional` too, but no cluster names it: a claim
runs the other way, and selects its clusters by label (Projects, below). A
claim's atespace and route land in `ate-system` and `substrate-shim`, so they
render only on a cluster that names both `substrate` and `substrate-shim`. On
any other cluster it selects, a claim renders the rest of what it stands for.
A binding's entry is `optional` and named by no cluster either: it follows its
claim onto the clusters that name its products' components (Products and
bindings, below).

An entry may also require an arm of a cluster's unions (Variants, above):
`requires: storage: "ceph"` on `ceph-csi-rbd`, `requires: registry: "quay"` on
`quay`. A cluster on another arm does not take the entry, whatever its
priority, so not every cluster takes Ceph and Quay. `requires` is not a level
of the stack: `quay` is still `standard`, and the rule below stands. What
depends on an entry that requires an arm renders only where the cluster is on
that arm, as a claim's `Organization` does.

`clusterRegistry`, in `registry.cue`, is the result: the registry as each
cluster takes it, keyed by cluster, in the registry's order.
`platform/platform.cue` renders each cluster's list and `argocd-apps` makes
its `Application`s from it, so a cluster's sync waves are indexes into its
own list and an entry it does not take can never move them. It is a map in
the root files, not a filter on `Cluster`, because the platform instance does
not load `components/component.cue`, where `Cluster` is defined, and never
gets the `clusterName` tag: a filter on that would quietly read its default,
marina, for every cluster. `clusterProjects`, in `collections.cue`, is the
claims each cluster takes, `clusterPeople` the people and `clusterBindings` the
bindings, each a map for the same reason. `Projects.reserved`
reads the whole registry, so a name is reserved whether or not a cluster
takes it.

Nothing may depend on a component above it in the stack, further up toward
`optional`: that is a layering violation
([glossary](../docs/glossary.md#the-platform)). Stack order is not sync
order. The registry's order is the sync order, whatever the priorities, so
`hello`, `standard`, syncs before `ceph-csi-rbd`, `important`.

Nothing at `standard` or beneath it renders for an optional entry the cluster
does not name, either. An object that serves one stays in its component, so the
`Application` that owns it does not change, and is conditional on the entry
through `Takes` (`components/component.cue`):

| Objects | Render on a cluster that names |
| --- | --- |
| `private-ca-ate-system`, RustFS's `substrate` consumer, Quay's `demo` `Organization` and `demo-echo` `Repository` | `substrate` |
| `private-ca-substrate-shim`, the ingress `Gateway`'s `ate` listener | `substrate-shim` |
| The ingress `Gateway`'s `apps` listener, its `apps-wildcard` `Certificate` and that wildcard in `private-ca-istio-ingress` | `machines-api` |
| The `kagent` atespace's wildcard in `private-ca-substrate-shim` | `substrate-shim` and `kagent` |
| Argo CD's `MCPServer` health check | `toolhive` |
| A claim's atespace objects | `substrate` and `substrate-shim` |

A name stays reserved on every cluster that runs Quay, whether its objects
render there or not (`Projects.reserved`), so a claim cannot take `demo` on a
cluster with no `demo` `Organization`. A cluster whose registry is `plain` has
no Quay organizations to reserve.

### Adding a cluster

This is the whole procedure for a new cluster, in order. It crosses this
README, [`providers/proxmox/README.md`](../providers/proxmox/README.md) and
[`providers/talos/README.md`](../providers/talos/README.md), which link here
rather than repeat it, and each step points at the section with its commands.
A rebuild of a cluster that exists is not this procedure from the top: start
at Rebuilding a cluster, below, which saves the cluster's state first and uses
these steps from step 8.

A cluster at a site of your own keeps its real values in the site's
directory, outside the checkout, and example values here: [A site of your
own](../docs/sites.md) says what goes where.

Steps 1 to 3 are a pull request, which merges before anything boots, since
Argo CD syncs a cluster's tree from `main`. The rest are by hand.

A step marked *Only with* an entry belongs to that optional entry. A cluster
that does not name the entry in `components` skips the step, and nothing on it
waits for what the step makes. A cluster that names no optional entry skips
steps 11, 14 and 15: no `ate-setup` and no Anthropic key. The other optional
entries have no hand step.

1. **Take the addresses.** The next free cluster slot and ingress block, from the
   site's address plan, which the garage keeps private. The control
   plane takes the slot's first address. Choose the endpoint's name now, if the
   cluster is to have one, such as `api.<cluster>.bank.internal`: it is fixed
   when step 8 generates the cluster, and it needs a record of its own in step 6.
2. **Add the cluster.** Its entry in `clusters.cue`, as in the example under
   Garage clusters, above, with its source, its three variants and the
   optional components it takes in `components`. Its
   config at `clusters/<cluster>/talosvm.json` in the site directory, which
   holds the site's node network in `network.json` beside it and which
   `talosvm -site-dir <site directory>` or `HOLOS_SITE_DIR` names
   ([Config](../providers/talos/README.md#config)), with `cluster`,
   `talosVersion` and `firstAddress`: `talosvm create` and `talosvm up` refuse a
   cluster with no file, and a Proxmox cluster with no site directory. A named endpoint is `endpoint` there and the
   host of `serviceAccountIssuer` in `clusters.cue`, and `kubernetesVersion`,
   when set, is in both. Nothing compares the two files, so compare them by
   hand, until the tech debt item
   `compare-clusters-cue-with-talosvm-json-in-a-test` (Marina_Cluster_Tech_Debt
   in the planning board) adds the check. Its versions at `pins/<cluster>.cue`
   (Versions, above): copy the file of the cluster whose versions it starts on, and change the cluster's name in it. It
   needs at least three workers, since ceph-csi's three provisioner replicas take one worker each. *Only with
   `substrate`*, one pool is named `general`, which `WorkerPool` `gvisor`
   selects.
3. **Render and merge.** Render and run `contract-check` (Render, below). The
   cluster's tree appears under `deploy/clusters/<cluster>/`, and no other
   cluster's tree changes. Merge to `main`: the bootstrap applies from a
   checkout of it, and the cluster syncs from it.
4. **Set the variables.** All five under Before you start, above, in every
   shell from here on.
5. **Make the Ceph pool and user.** [Ceph pool and
   user](../providers/proxmox/README.md#ceph-pool-and-user), over root SSH to
   the Ceph host. ceph-csi creates no pool and no user, and step 9 reads the user's
   key.
6. **Add the router line.** `/<cluster>.bank.internal/<gateway address>`
   (the site's DNS runbook, which the garage keeps private). Pods reach Keycloak and Quay at
   `$domain` through it from their first sync, by CoreDNS's forward to the
   router, and so do the laptop and `quay-bootstrap`. *Only with* a named
   endpoint, add its line too, `/<endpoint>/<control plane address>`, in the
   same change, and make both lookups shown there before step 8: the cluster's
   line alone answers the name with the Gateway's address.
7. **Install the cluster's `talosctl`.** `talosvm up` takes `talosctl-<version>`
   for the cluster's `talosVersion`, or a plain `talosctl` of that version, and
   refuses any other, printing the install steps, which are also under
   [Bringing a cluster up](../providers/talos/README.md#bringing-a-cluster-up).
   Clusters can pin different versions: `marina`, `shipyard` and `ate1` are on v1.14.7,
   `cartography` on v1.14.5 and `treasury` on v1.14.4, so a machine that runs all
   four keeps `talosctl-v1.14.7` and `talosctl-v1.14.5` beside `talosctl`. On a cluster
   whose binary has the version in its name, every `talosctl` run by hand below
   means that binary, and `talosvm restart` is passed it, such as
   `-talosctl talosctl-v1.14.7`.
8. **Make the VMs and the cluster.** `talosvm create`, the wait for maintenance
   mode and `talosvm up`, under [Bringing a cluster
   up](../providers/talos/README.md#bringing-a-cluster-up).
9. **Bootstrap Argo CD.** The hand applies, the Ceph key and the root, under
   Bootstrap Argo CD, below. On a rebuild, `state restore` runs in this step,
   after the Ceph key and before the root (Rebuilding a cluster, below). The
   steps after this one are the hand steps that section names, in the order
   the root reaches them.
10. **Trust the new root.** Once `private-ca-bundle` is `Healthy`, restart
    `argocd-server` (Bootstrap Argo CD, below) and export the cluster's root for
    the laptop (The private CA, below). It goes beside any other cluster's
    root, which stays. A rebuild that restored the root restarts `argocd-server`
    and checks the fingerprint instead of exporting anything: the laptop already
    trusts it (Rebuilding a cluster, below).
11. *Only with `substrate`.* **The key pools**, with `ate-setup`, within ten
    minutes of the namespaces syncing (Bringing Substrate up, under Substrate,
    below).
12. **Quay's credential.** Once Quay's pod is up,
    `quay-bootstrap token -quay-url https://quay.$domain -email-domain
    bank.internal` (Bringing Quay up, under Quay, below). Every run passes
    `-quay-url`, whose default is
    treasury's, and `-email-domain`, the site's `emailDomain`, which has no
    default.
13. **The workers' trust.** `talosvm trust`, `talosvm gen` and `talosvm
    restart` (Trusting the root on the workers, under Quay, below). A rebuild
    does this even when it restored the root, since the patch went with the
    old nodes. A pod that outlives its worker's reboot can come back outside
    the mesh: `restart` finds such a pod on each worker and evicts it, so its
    controller makes it again in the mesh, and names one it does not repair,
    such as one no controller owns, which you delete and recreate by hand. For a reboot `restart` does
    not drive, install the mesh repair timer for the cluster (Trusting the
    root on the workers).
14. *Only with `substrate`.* **The demo atespace and its actors** (Bringing
    Substrate up, under Substrate, below). Their image is copied into Quay, so
    this comes after step 12. *Only with the `microvm` class* in the
    cluster's `sandboxClasses`, stage its assets too, once `rustfs` has synced
    (The microVM class, under Substrate, below); a rebuild that did not
    restore the bucket stages them again. So does a later bump of the cluster's
    Substrate pin whose template names new digests, on marina or shipyard,
    before the bump is applied (Bumping the pin, under Substrate, below):
    shipyard's pins follow marina's, so each bump marina has run reaches
    shipyard as a bump of its own, and stages its assets again.
15. *Only with `kagent`.* **The Anthropic key** (Adding the Anthropic key, under
    kagent, below). A rebuild skips this only if `state restore` listed
    the key as created or left as is. If it skipped the key, this step stands:
    `kagent` stays `Degraded` until the key is in. Where a binding runs an
    agent, `kagent` copies no key and does not wait for it, but the step
    stands all the same, since `state save` requires the platform secret.
16. **Finish the root's sync.** If its retries ran out during these steps, sync
    it again (Bootstrap Argo CD, below). Every `Application` the cluster takes
    is then `Synced` and `Healthy`; `kagent`, on a cluster that takes it, is the
    last before the root but for the bindings (Products and bindings, below). A
    running cluster with a claim that takes `substrate` later is the exception: `project-<claim>` syncs at the merge, ahead of
    `ate-system` and `substrate-shim`. On `cartography` a retry landed between
    the two, applied the `HTTPRoute` without its `ListenerSet`, and then waited
    on the route for good, `Running` with retries left. Out of retries it would
    read `Degraded`. Either stops the root at the claim, and re-syncing the root
    does not move it. Once `substrate-shim` is `Healthy`, end the operation if
    it is still `Running`, and sync the claim with the same patch under its
    name:

    ```sh
    kubectl -n argocd patch app project-$claim --type merge \
      -p '{"status":{"operationState":{"phase":"Terminating"}}}'
    ```

    The root's own retries then carried it on; sync it only if they ran out.
17. **Log in and check.** As `jeff`, with the password from Secret
    `keycloak/seabank-user-jeff`, generated per cluster (Logging in, below), and
    with `kubectl` as `$cluster-oidc` (Logging in with kubectl, under
    holos-authenticator, below). Then Check, below.

## Components

| Component | What it renders |
| --- | --- |
| `cilium` | Cilium 1.20.4 from its Helm chart, in `kube-system`: CNI, kube-proxy replacement, LB IPAM and L2 announcements |
| `cilium-resources` | The cluster's two `CiliumLoadBalancerIPPool`s, one reserving the gateway's address and one for the rest of the block, a `CiliumL2AnnouncementPolicy` on `eth0`, and the `allow-ambient-hostprobes` `CiliumClusterwideNetworkPolicy` |
| `coredns` | CoreDNS from the CoreDNS project's Helm chart, replacing the one Talos deploys, with the site's private zone forwarded to its resolvers, or the cluster's hostnames rewritten to the ingress Gateway's Service where the site's `dns` is `rewrite` |
| `argocd` | Argo CD v3.5.7 from argo-helm's `argo-cd` chart 10.11.7, in `argocd`, syncing this repository's `main` |
| `gateway-api` | The Gateway API v1.6.3 CRDs, standard channel, vendored from the release, ahead of Istio |
| `cert-manager` | cert-manager v1.21.3 from Jetstack's OCI chart, in `cert-manager`, with its CRDs and its webhook, and its own approver off |
| `approver-policy` | approver-policy v0.29.0 from Jetstack's OCI chart, in `cert-manager`, with its `CertificateRequestPolicy` CRD and its webhook |
| `private-ca` | The self-signed bootstrap `Issuer`, the root `Certificate`, the `private-ca` `ClusterIssuer`, and the `CertificateRequestPolicy`s and RBAC that approve every certificate request but a claim's wildcard, which renders its own |
| `trust-manager` | trust-manager v0.26.0 from Jetstack's OCI chart, in `cert-manager`, with its `Bundle` CRD and its webhook |
| `private-ca-bundle` | The `private-ca` `Bundle`: the root as ConfigMap `private-ca`, key `ca.crt`, in every namespace |
| `istio-base` | Istio's CRDs from its OCI `base` chart, of the release the cluster pins (1.31.5), the `istio-system` namespace (privileged) and the default revision's validating webhook |
| `istiod` | Istio's control plane in ambient mode, in `istio-system`, with its webhooks, the private root as its JWKS trust and the platform authenticator as an ext_authz provider |
| `istio-cni` | Istio's CNI node agent, chained after Cilium on every worker, which from 1.31.5 checks every minute that each ambient pod is still enrolled |
| `ztunnel` | Ambient's node proxy on every worker |
| `cloudnative-pg` | The CloudNativePG operator 1.30.1 from its `cloudnative-pg` chart 0.29.1, in `cnpg-system`, with its CRDs and its webhooks; no `Cluster` |
| `external-secrets` | The External Secrets operator v2.14.0 from its `external-secrets` chart 2.14.0, in `external-secrets`, with its CRDs and its webhook; no store, no `ExternalSecret` |
| `management-namespaces` | The Secrets Manager's management organization `seabank-org-platform` and project `seabank-prj-platform`, and the `RoleBinding` granting the server its `secrets` verbs in the project |
| `ingress-gateway` | The `ingress` `Gateway` in `istio-ingress` at the pinned address, its `*.treasury.bank.internal` certificate, the HTTP to HTTPS redirect, Argo CD's `HTTPRoute`, the `ate` passthrough listener for `*.ate.treasury.bank.internal` on a cluster that names `substrate-shim`, the `k8s` passthrough listener for `k8s.treasury.bank.internal`, and the `apps` listener for the fly apps' zone, `*.app.<cluster>.bank.internal`, with its own certificate, on a cluster that names `machines-api` |
| `hello` | An echo service in the ambient namespace `hello`, at `hello.treasury.bank.internal` |
| `start` | The cluster's start page, `ghcr.io/holos-run/start` by digest, in the ambient namespace `start`, at `start.treasury.bank.internal`, behind no sign-in: a link to each host of the ingress Gateway whose component the cluster takes, but those that are no page, and on a cluster that sets `liveLayer`, to its live Onyx app, from the ConfigMap `start` the component renders (`components/start`) |
| `ceph-csi-rbd` | ceph-csi 3.17.2's RBD driver from its `ceph-csi-rbd` chart, in `ceph-csi-rbd` (privileged), against the hosts' Ceph, and the default StorageClass `ceph-rbd` |
| `local-path` | local-path-provisioner v0.0.37 from its release manifest, in `local-path-storage` (privileged), and the `local-path` StorageClass, not the default |
| `metrics-server` | metrics-server 0.9.0 from its `metrics-server` chart 3.14.0, image by digest, on every cluster, in `kube-system`: the resource metrics API, the `APIService` `v1beta1.metrics.k8s.io` that `kubectl top` and the HorizontalPodAutoscaler read (metrics-server, below) |
| `rustfs` | RustFS 1.0.4 standalone from its `rustfs` chart 1.0.4, in the ambient namespace `rustfs`: one pod, one `ceph-rbd` volume, the S3 endpoint `rustfs-svc.rustfs.svc:9000`, generated keys, and a Job that registers the `quay` bucket and user, and `substrate`'s on a cluster that names it |
| `keycloak-operator` | The Keycloak Operator 26.8.2 from the release's manifests, vendored, in the ambient namespace `keycloak`, with its four CRDs; no `Keycloak` |
| `keycloak` | Keycloak 26.8.2 in `keycloak`, at `keycloak.treasury.bank.internal`: the `Keycloak` resource, its one-instance CloudNativePG cluster `keycloak-db` on `ceph-rbd`, and its generated admin and database credentials |
| `seabank-controller` | The platform controller, holos-controller 0.24.1 from `holos-run/controller`'s manifests, vendored, from `components/holos-controller`, in the ambient namespace `seabank-controller`, its objects renamed from the release's `holos-controller` names, with its eight CRDs and the private root in its trust; no resources of its kinds |
| `keycloak-realm` | The realm `default`: its `KeycloakRealmImport` and generated secrets, a password for each person who signs in to it, the `User`s `jeff` and `svc-quay-controller`, the platform controller's credential, the `Instance`, the group `/platform/owners` and its membership, a `User` for each person in `people/` that selects the cluster (People, below), and the Job that writes the `Instance`'s `caBundle` |
| `seabank-authenticator` | The platform authenticator, holos-authenticator 0.22.0 from `holos-run/authenticator`, from `components/holos-authenticator`, in the ambient namespace `seabank-authenticator`: its `Backend` CRD, vendored, the manager and its RBAC, the impersonator and its grants, the `Backend` for `k8s.treasury.bank.internal`, `/platform/owners` as `cluster-admin`, and the ClusterIP `Gateway` `k8s` behind `ingress`'s `k8s` listener, with the ext_authz policy, the Lua `TrafficExtension` and the TLS to the API server |
| `secrets-manager` | The Bank of the Salish Sea Secrets Manager, holos-run/secrets-manager v0.20.0, in the ambient namespace `secrets-manager`, at `secrets.treasury.bank.internal`, its Keycloak `Client` `secrets-manager`, and its RBAC |
| `toolhive-crds` | ToolHive 0.63.0's fourteen `toolhive.stacklok.dev` CRDs from its `toolhive-operator-crds` OCI chart, which Argo CD neither prunes nor deletes |
| `toolhive-operator` | The ToolHive operator 0.63.0 from its `toolhive-operator` OCI chart, images by digest, in `toolhive-system`, watching only the `toolhive` namespace, which it renders too (both restricted, not in the mesh) |
| `toolhive` | The MCP server `everything` in `toolhive`, at `toolhive.treasury.bank.internal/mcp`: its `MCPServer`, the `MCPOIDCConfig` that checks the realm's `kubectl` ID tokens, the `MCPAuthzConfig` with its Cedar policies, the `HTTPRoute` that sends `/mcp` and `/.well-known/` to the proxy runner and every other path to the page, the NetworkPolicies that make the proxy the only way to the server, and the page at `toolhive.treasury.bank.internal/`: oauth2-proxy with the public client `toolhive-ui`, and the start page's image with the server and the commands that connect a client (ToolHive, below) |
| `substrate` | Agent Substrate from the holos-run fork's install tree at the pinned commit, vendored in `holos/vendor/substrate/<commit>`, images from `ghcr.io/holos-run/substrate` by digest, in `ate-system` (privileged, not in the mesh) and `podcertificate-controller-system`: the pod certificate controller, the API server, the IdP, the controller, the router, the egress gateway, the Kubernetes Secrets credential provider and atelet; its one-instance CloudNativePG cluster `substrate-db` and role Job, snapshots in RustFS's bucket `substrate`, the gVisor `WorkerPool` `gvisor` in `ate-workers`, and the `NetworkPolicy` that admits the claims' atespace Jobs to the API server |
| `substrate-shim` | The Substrate shim: the ClusterIP `Gateway` `ate` in `substrate-shim` behind `ingress`'s `ate` listener, a listener and `*.<atespace>.ate.treasury.bank.internal` certificate per atespace of the platform's (`demo`, `kagent`; a claim brings its own), the Keycloak token and group policy, the Lua `TrafficExtension` that sets `ate-target-actor` from the host, the `HTTPRoute`s in `ate-system` and the mutual TLS to the router |
| `kagent-crds` | kagent's eight `api.kagent.dev` CRDs from the holos-run fork's `kagent-crds` OCI chart, which Argo CD neither prunes nor deletes |
| `kagent` | kagent from the holos-run fork's `kagent` OCI chart, images by digest, in `kagent` (not in the mesh), at `kagent.treasury.bank.internal` behind oauth2-proxy and Keycloak: the controller, the UI, the read-only tool server and oauth2-proxy; its schema and roles in `substrate-db`, with their role Job and passwords in `ate-system`; its Keycloak `Client` `kagent`, the copy of the platform secret `anthropic-api-key`, a zero-replica placeholder `WorkerPool` `gvisor` naming the platform pool, and the NetworkPolicies that admit only the hop before each pod; on a cluster where a binding runs an agent, the controller's `Role`s in each such claim's namespace too, a login limited to `/platform/owners` and those claims' owner and editor groups, and `kagent` closed to those users: no default `ModelConfig`, tool server, `kagent-api` `RemoteMCPServer`, Anthropic key or management `Role` there (The agent, below) |
| `quay` | Quay 3.17.6 in the ambient namespace `quay`, at `quay.treasury.bank.internal`: one Deployment, its one-instance CloudNativePG cluster `quay-db`, an ephemeral Redis, blobs in RustFS's bucket `quay`, its Keycloak `Client` `quay`, the platform controller's Quay credential, and on a cluster that names `substrate`, the `Organization` `demo` and its public `Repository` `demo/echo` |
| `machines-api` | machines-api from holos-run/machines-api-release, the release each cluster's pins name, on marina and shipyard, in the ambient namespace `machines-api`, labeled `ate.dev/api-access`, at `machines-api.<cluster>.bank.internal`: one replica, replaced rather than rolled, which verifies each caller's ServiceAccount token against the cluster's issuer (machines-api, below) |
| `kro` | KRO 0.10.0 from its OCI chart, image by digest, on marina and shipyard, in `kro` (restricted, not in the mesh): its three CRDs, which Argo CD neither prunes nor deletes, the controller with the chart's aggregation RBAC and two ClusterRoles that aggregate into it for its children's kinds alone, and the write guard, three `ValidatingAdmissionPolicy`s in the wave before the rest, that hold KRO's writes to its own instances' children, its CRDs and its own Leases (KRO, below) |
| `temporal` | The Temporal server 1.32.2 from temporalio's `temporal` chart 1.8.0, images by digest, on shipyard, in the ambient namespace `temporal` (restricted): the frontend, internal frontend, history, matching and worker Deployments, the admin tools, its one-instance CloudNativePG cluster `temporal-db` with the default and visibility databases, the schema Job, an ALLOW `AuthorizationPolicy` on each server service, and the `GroupAttribute` that grants `/platform/owners` the system read role (Temporal, below) |
| `temporal-worker-controller-crds` | temporal-worker-controller 1.15.0's six `temporal.io` CRDs from its `temporal-worker-controller-crds` OCI chart 0.34.0, on shipyard, which Argo CD neither prunes nor deletes |
| `temporal-worker-controller` | temporal-worker-controller 1.15.0 from its `temporal-worker-controller` OCI chart 0.34.0, image by digest, on shipyard, in `temporal-worker-controller` (restricted, not in the mesh): two controller replicas, its `WorkerResourceTemplate` webhook with a serving `Certificate` from the private CA, its cluster-wide `ClusterRole`, and its end-user roles, of which those for `WorkerDeployment` and `WorkerResourceTemplate` aggregate into `admin`, `edit` and `view`, and the `Connection` viewer's into `view` alone (Temporal's worker controller, below) |
| `kyverno` | Kyverno 1.20.0 from its OCI chart 3.10.0, images by digest, on marina, in `kyverno` (restricted, not in the mesh): its CRDs, which Argo CD neither prunes nor deletes, and the admission controller alone, three replicas with a PodDisruptionBudget; on a cluster that promotes, the check before the sync, the `ValidatingAdmissionPolicy` `trusted-application-sources` and the `ImageValidatingPolicy` `trusted-artifacts-attested` on every `Application` (Kyverno, below) |
| `kargo` | Kargo 1.12.8 from its OCI chart 1.12.8, image by digest, on marina, in `kargo` (restricted, not in the mesh): its eleven `kargo.akuity.io` CRDs, which Argo CD neither prunes nor deletes, its controller, management controller, webhook server with a serving `Certificate` from the private CA, and garbage collector, and the `Role` in `argocd` that lets the controller patch `Application`s; on a cluster that promotes, its own `Project`, `Warehouse` and `Stage`, which promote the trusted apps artifact into the root; no API server or UI (Kargo, below) |
| `coder` | Upstream Coder's Community edition, Coder v2.39.7 from Coder's own image by digest, on marina, in `coder`, outside the mesh, at `coder.marina.bank.internal`, which Holos neither redistributes nor supports: coderd as one Deployment written in CUE, not Coder's chart, behind its NetworkPolicy, sign-in limited to `/platform/owners` and the workspace claim's groups, its one-instance CloudNativePG cluster `coder-db`, its Keycloak `Client` `coder` with sign-in by OIDC alone, the `ResourceGraphDefinition` `onyx-workspace` of the namespaced kind `OnyxWorkspace` in `workspaces.holos.run`, which KRO expands into a workspace's pod, home volume and NetworkPolicy on the workspace pool, the kind's writers' admission policy and its viewers' aggregated role, the namespace `coder-agents` of the agent token Secrets, and the provisioner's `Role` on that kind alone in `tax-assistant`, its `Role` on Secrets in `coder-agents` and its CRD reader ([docs/coder.md](../docs/coder.md)) |
| `app-definition` | On a cluster that names it with `kro`, `machines-api` and holos-controller 0.28.0 or later (marina), from `components/project` with the parameter `app`: the `ResourceGraphDefinition` `app` of the cluster-scoped kind `App` in `machines.holos.run`, whose instance KRO expands into what a claim that opts in to the Machines API stands for, with KRO's aggregated roles for the `App` and its children's kinds, the write guard of those children and the admission policies of who writes an App, its name and the kinds it shares with a claim (KRO, The App definition, below) |
| `project-<name>` | One per ProjectClaim in `projects/` that selects the cluster, from `components/project` (Projects, below): the project's ambient namespace, its Keycloak groups, members and memberships, its Quay `Organization`, the owners' `RoleBinding`, its `AppProject` and `Application`, and on a cluster that names `substrate` and `substrate-shim`, its Substrate atespace with its route through the shim; its zone on the ingress Gateway, a `ListenerSet` with a wildcard of its own; and where it declares a route, the route, its sign-in proxy, the proxy's Keycloak client and the mesh policy in front of its workload (A claim's route, below) |
| `product-<product>-<claim>` | One per product of a binding in `bindings/` that lands on the cluster, from `components/product-<product>` (Products and bindings, below). `product-planboard-<claim>` is the board: the claim's three public Quay `Repository` objects, the credential provider's `Role` on the two Secrets the owner makes, an `AuthorizationPolicy` for the board's host on the shim's `Gateway`, the Sync hook `planboard-<claim>` in `ate-system`, which makes the actor, a `ConfigMap` of that name beside it, which carries the hook's hash so that a change to the hook starts a sync (The board as an actor, below), the board's `HTTPRoute` on the ingress Gateway, and the login it routes to: oauth2-proxy `planboard-oauth2-proxy` in the claim's namespace, its cookie secret, the Istio `AuthorizationPolicy` that admits the ingress Gateway to it, and the Keycloak public `Client` `planboard-<claim>`, and the waypoint the login reaches the board through: its `Gateway` and parameters `ConfigMap` `planboard-waypoint`, the `ServiceEntry` and `DestinationRule` `planboard-shim` and the `TrafficExtension` `planboard-waypoint`, in the claim's namespace, with the waypoint's `RequestAuthentication` and `AuthorizationPolicy` `planboard` in the claim's own directory (The board's hostname and The board's login, below); and the agent, on kagent's Claude harness: the `Harness` `claude`, the `ModelConfig`, `AgentTemplate` and `Agent` `<claim>-planning` and `<claim>-planning-test`, the `EgressPolicy` `github` and a placeholder `WorkerPool` `<class>` in the claim's namespace, and the `WorkerPool` `<class>-<claim>` in `ate-workers` that its actors run on, `<class>` the claim's `runtime.sandboxClass`, `gvisor` by default (The agent, below) |
| `argocd-apps` | The `platform` `AppProject` and an Argo CD `Application` per component its cluster takes, its own being the root `Application` |

Helm charts are cached in `components/<name>/vendor/<version>/`, which is
committed, so a render needs no network and reads the same chart everywhere.
Versions that different clusters pin sit side by side (Versions, above). A
component installed from release manifests rather than a chart vendors them in the same place, unmodified, and renders them with `#FileArtifact`, or `#FileTasks` in a
v1beta1 component.

### Cilium

The values follow the Talos guide: Kubernetes IPAM from the node podCIDRs,
kube-proxy replacement reaching the API server through KubePrism on
`localhost:7445`, the agent and clean-state capability lists, and Talos's own
cgroup2 mount. The overlay is VXLAN, as ADR 0001 decided. For Istio ambient,
`cni.exclusive` is off, `socketLB.hostNamespaceOnly` is on and BPF
masquerading stays off.

Cilium 1.20's tested Kubernetes versions stop at 1.36; 1.37 is first tested
by 1.21, which is still a pre-release. 1.20.4, the latest stable release, runs
on 1.37 here; move to 1.21 once it is released.

The agent and Envoy DaemonSets tolerate every taint and run on every node,
the control plane included, as upstream Talos runs its CNI there: the
control plane turns `Ready`, and the API server, a host-network static pod,
reaches Services in the cluster (ADR 0003). The operator has a required node
affinity `node-role.kubernetes.io/control-plane DoesNotExist` and stays on the
workers. `policyCIDRMatchMode` is `nodes`, so a NetworkPolicy's `ipBlock` on
the control plane's address still matches once the address carries a node
identity (ToolHive, below). The socket load balancer serves host-namespace
processes, the API server's among them: the kube-proxy replacement turns it
on although the rendered `bpf-lb-sock` reads `false`, and `cilium-dbg status
--verbose` reports `Socket LB: Enabled`, coverage `Hostns-only`. Cilium
registers no admission webhook and no APIService.

Cilium is in `kube-system`, which Talos exempts from its baseline Pod
Security enforcement, so no namespace label is needed. The chart also creates
the `cilium-secrets` namespace, which holds only Secrets and RBAC.

Hubble's TLS certificates are made in the cluster by the chart's certgen Job
and CronJob (`hubble.tls.auto.method=cronJob`), not by `helm template`, which
would put a new private key in `deploy/` on every render.

### CoreDNS

Talos deploys CoreDNS itself, but its `KubeCoreDNSConfig` has only `enabled`
and `image`, and `talosctl upgrade-k8s` re-applies Talos's own Corefile and
prunes objects it no longer renders. The Corefile is platform policy, so the
platform owns CoreDNS: `providers/talos/patches/controlplane.yaml`
sets `KubeCoreDNSConfig` `enabled: false`, and this component deploys CoreDNS
as the same `kube-dns` Service at `10.96.0.10`, the address every kubelet was
given. The chart's CoreDNS is 1.14.7, the version Talos 1.14.4 deploys.

The Corefile has two server blocks: `.` resolves cluster names and forwards
the rest to the node's resolver (Talos host DNS, which forwards to the LAN
resolver), and `bank.internal.` forwards straight to <LAN resolver>, so the
private zone does not depend on how the nodes' resolvers are set. That second
block is the site's `dns: forward` (`clusters.cue`), the garage's.

A site whose `dns` is `rewrite` has no resolver that serves its zone, so its
clusters' Corefile has the `.` block alone, with one more line:

```
rewrite name regex \.<ingressDomain>\.$ ingress-istio.istio-ingress.svc.cluster.local answer auto
```

Every name under the cluster's `ingressDomain`, of any number of labels, is
asked of the `kubernetes` plugin as the ingress Gateway's Service, so a pod
reaches `<service>.<ingressDomain>` at the Gateway's cluster IP, and `answer
auto` puts the name asked for back in the answer. The pattern is the cluster's
`ingressDomain`, with its dots escaped, and never the site's zone: with a zone
of `localhost` it would otherwise answer for `localhost.` itself, and for
another cluster's names. The domain itself is not rewritten, and nothing
outside the cluster resolves a name this way. Where the domain is under
`.localhost`, an ambient pod's query reaches this rewrite only because
`istio-cni` leaves its DNS to CoreDNS: ztunnel's DNS proxy would answer it
with the pod's own loopback (Names and trust on tidepool, above). No garage
cluster renders it;
`holos/rendertest`'s `TestSiteData` renders a cluster that does.

### metrics-server

`metrics-server` serves the resource metrics API, `metrics.k8s.io`, which
`kubectl top nodes`, `kubectl top pods` and the HorizontalPodAutoscaler read.
It scrapes each kubelet's `/metrics/resource` every 15 seconds by the node's
InternalIP and keeps only the latest values; it is not a monitoring system.
The chart registers the `APIService` `v1beta1.metrics.k8s.io`, and the API
server forwards the group to the `metrics-server` Service in `kube-system`.

A Talos kubelet serves a self-signed certificate: the garage's machine config
does not set `rotate-server-certificates`, so no CA signs the kubelets'
serving certificates and none can verify them. metrics-server runs with
`--kubelet-insecure-tls`. It still authenticates to each kubelet with its
ServiceAccount token, and the kubelet still authorizes it through the API
server.

To check it, once its Application is Synced and Healthy:

```sh
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
kubectl get apiservice v1beta1.metrics.k8s.io
# v1beta1.metrics.k8s.io   kube-system/metrics-server   True
kubectl top nodes
```

### Admission webhooks

Every webhook configuration names its webhook's Service by the `service:`
reference its chart ships, with the chart's `failurePolicy` and
`timeoutSeconds`, as ADR 0003 requires. The API server reaches the Service
as a pod does: the control plane runs a Cilium agent (Cilium, above), so
the API server, a host-network static pod, reaches pods on the overlay, and
`--enable-aggregator-routing` makes it dial the Service's endpoints rather
than its ClusterIP (`providers/talos/patches/controlplane.yaml`). A webhook
needs nothing outside its own component: no route, no host entry on the
control plane and no extra name on its serving certificate. `contract-check`
holds every render to this (Render, below).

cert-manager's cainjector fills each configuration's `caBundle`. istiod
fills its own (see Istio below). CloudNativePG and External Secrets would
fill their own too, each with a CA of its own, and are told not to
(CloudNativePG and External Secrets, below).

Every webhook fails closed: while its pods are down, a request it matches is
refused, such as any write of a cert-manager resource, a `Bundle`, an Istio
resource or a CloudNativePG resource, and any write or delete of an
`ExternalSecret` or a store. Pods and other core objects are not matched
(the sidecar injector matches only Pods that ask for a sidecar), so a
webhook's own pods can always be restarted, and no component's objects are
matched by a webhook its own sync brings up.

A cluster bootstraps with its webhooks failing closed. The root
`Application` creates each component's `Application` in registry order and
waits for it to be `Synced` and `Healthy` (Bootstrap Argo CD, below), so a
webhook's pods are up before a later component writes an object it matches:
cert-manager's and approver-policy's before `private-ca`'s issuers and
policies, trust-manager's before `private-ca-bundle`, istiod's before
anything of Istio's, CloudNativePG's and External Secrets' before their
first consumers. `istio-base`'s validator fails closed from its first sync,
before istiod exists, and `istiod`, `istio-cni` and `ztunnel`, which come
next, write no Istio resource. A call made before cainjector or istiod has
written the `caBundle` fails, and Argo CD retries the sync it refused.

`private-ca`'s root `Certificate` syncs in a wave after the policies that
approve it, so its request never meets `deny-all` alone: approver-policy
v0.29.0 denies a request reviewed before a policy that would approve it is
in its cache, for good, and cert-manager would then back off for an hour.
A policy that exists but has no `Ready` condition yet leaves the request
unprocessed instead, until it does. The `private-ca` `ClusterIssuer` syncs
in the wave after the root's: it is not `Ready` until the root's Secret
exists, and Argo CD holds a wave back while an earlier one is `Degraded`.
`treasury`'s rebuild of 2026-11-02 was the first bootstrap with
approver-policy alone, and the root was approved on its first request
(Approval, under The private CA, below).

Check that every webhook answers with a request each must refuse, as
server-side dry runs; each error names the webhook that refused it:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl apply --dry-run=server -f - <<'YAML'
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: bad, namespace: default}
spec:
  secretName: bad
  issuerRef: {group: cert-manager.io, kind: ClusterIssuer, name: private-ca}
YAML
# admission webhook "webhook.cert-manager.io" denied the request: ... at least one of commonName ... must be set
kubectl apply --dry-run=server -f - <<'YAML'
apiVersion: trust.cert-manager.io/v1alpha1
kind: Bundle
metadata: {name: bad}
spec:
  sources: [{useDefaultCAs: true}]
  target:
    configMap: {key: ca.crt}
    namespaceSelector: {matchExpressions: [{key: a, operator: Bogus}]}
YAML
# admission webhook "trust.cert-manager.io" denied the request: ... not a valid selector operator
kubectl apply --dry-run=server -f - <<'YAML'
apiVersion: security.istio.io/v1
kind: AuthorizationPolicy
metadata: {name: bad, namespace: default}
spec: {action: CUSTOM, rules: [{}]}
YAML
# admission webhook "validation.istio.io" denied the request: ... `provider.name` must not be empty
kubectl create --dry-run=server -v=8 -f - <<'YAML' 2>&1 | grep -o 'admission webhook [^:]*: [^:]*'
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {name: bad, namespace: default}
spec:
  instances: 1
  storage: {size: 1Gi}
  postgresql: {parameters: {listen_addresses: "*"}}
YAML
# admission webhook \"vcluster.cnpg.io\" denied the request: Cluster.postgresql.cnpg.io \"bad\" is invalid
kubectl create --dry-run=server -f - <<'YAML'
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: bad, namespace: default}
spec:
  target: {creationPolicy: Merge, deletionPolicy: Delete}
  dataFrom: [{sourceRef: {generatorRef: {kind: Password, name: bad}}}]
YAML
# admission webhook "validate.externalsecret.external-secrets.io" denied the request: deletionPolicy=Delete must not be used ...
kubectl create --dry-run=server -f - <<'YAML'
apiVersion: external-secrets.io/v1
kind: ClusterSecretStore
metadata: {name: bad}
spec:
  provider: {fake: {data: []}}
  conditions: [{namespaceRegexes: ["("]}]
YAML
# admission webhook "validate.clustersecretstore.external-secrets.io" denied the request: failed to compile 0th namespace regex ...
kubectl create --dry-run=server -f - <<'YAML'
apiVersion: policy.cert-manager.io/v1alpha1
kind: CertificateRequestPolicy
metadata: {name: bad}
spec:
  allowed: {dnsNames: {required: true}}
  selector: {}
YAML
# admission webhook "policy.cert-manager.io" denied the request: [spec.selector: Required value: one of issuerRef or namespace must be defined, ...]
```

A `Bundle` with two kinds of source is refused too, but by the CRD's own
validation, before any webhook is called, so it proves nothing about the
webhook. kubectl rewrites CloudNativePG's refusal, a `422 Invalid`, as `The
Cluster "bad" is invalid: ... Can't set fixed configuration parameter`,
without the webhook's name; `-v=8` shows the API server's message, which
names it.

### The private CA

The cluster's certificates come from a private CA (`private-ca.cue` has the
names). The self-signed `Issuer` `cert-manager/private-ca-bootstrap` signs the
root, `Certificate` `cert-manager/private-ca-root`, an ECDSA P-256 CA valid
for ten years whose key cert-manager generates in the cluster, so neither the
key nor the certificate is in git. The `ClusterIssuer` `private-ca` issues
from it. trust-manager writes the root to ConfigMap `private-ca`, key
`ca.crt`, in every namespace, including ones created later. The root's key
is only in Secret `cert-manager/private-ca-root`; cert-manager and
trust-manager, whose trust namespace is `cert-manager`, can both read it. Its
`rotationPolicy` is `Never`, so a reissue keeps the root's key, though not
its certificate (Renewing the root in place, below).

The root carries name constraints, marked critical. It may sign DNS names
only within three subtrees, `PrivateCA.permittedDNSDomains` in
`components/private-ca.cue`: the cluster's `ingressDomain`, `$domain`, and
the in-cluster Service names under `svc` and `svc.cluster.local`. Every IP
address, v4 and v6, is excluded. So a machine that trusts it, the laptop,
the claude VM or a pod, refuses a certificate it signed for another
cluster's host, such as `keycloak.other.bank.internal`, for a host outside
the garage, or for an IP address, even if the root's key leaked or a
request was approved that should not have been. The names the issuer signs
are each a Service's, `<service>.<namespace>.svc` or the same under
`svc.cluster.local`, or one in `$domain`; a short name such as
`substrate-db-rw` or `substrate-db-rw.ate-system` is in no subtree, so the
database's certificate carries only the two long ones, which every client
dials. The render checks
that every name in `PrivateCA.requesters` is within a subtree, and fails on
one that is not. approver-policy cannot check the constraints: it approves
the root's request whatever constraints it carries, so only the root's
`Certificate` in git sets them.

A new cluster has a new root. A rebuild keeps the old one when it saves and
restores it with `cmd/state` (Rebuilding a cluster, below), and then nothing
here is needed. Otherwise, export the root for the laptop, and for the kubectl
plugin, from any namespace's ConfigMap, and check it carries the name
constraints:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' > "$root_ca"
openssl x509 -in "$root_ca" -noout -subject -dates -fingerprint -sha256
openssl x509 -in "$root_ca" -noout -text | grep -A7 'Name Constraints'
# macOS: trust it for TLS
sudo security add-trusted-cert -d -r trustRoot \
  -k /Library/Keychains/System.keychain "$root_ca"
# Debian or Ubuntu
sudo cp "$root_ca" "/usr/local/share/ca-certificates/$cluster-root-ca.crt"
sudo update-ca-certificates
```

On treasury, the constraints read:

```text
        X509v3 Name Constraints: critical
            Permitted:
              DNS:treasury.bank.internal
              DNS:svc
              DNS:svc.cluster.local
            Excluded:
              IP:0.0.0.0/0.0.0.0
              IP:0:0:0:0:0:0:0:0/0:0:0:0:0:0:0:0
```

Before replacing a trusted root, remove the old one: macOS's Keychain Access
lists it as `Bank of the Salish Sea $cluster root CA`, and from a shell:

```sh
security find-certificate -a -c "Bank of the Salish Sea $cluster root CA" -Z /Library/Keychains/System.keychain | grep SHA-1
sudo security delete-certificate -Z <sha1> /Library/Keychains/System.keychain   # for each old one
```

On Debian or Ubuntu the `cp` above overwrites the old file. curl takes the
root without installing it, `--cacert "$root_ca"`.

#### Renewing the root in place

A rebuild needs none of this: it restores the root, or it takes a new one by
the steps above. cert-manager does not reissue a certificate whose only
change is its name constraints, so a change to them reaches a running
cluster only when the root is renewed by hand. With `rotationPolicy` `Never`
the renew keeps the key and subject, so every certificate already issued
still verifies, but it makes a new root certificate. Never delete Secret
`private-ca-root` to force a reissue: that mints a new key, and every
existing certificate stops verifying.

Renew only once every `Certificate`'s names are within the new subtrees,
since a client that enforces them refuses one that is not. Renew the root
with cmctl, cert-manager's CLI (v2.6.2 is built against cert-manager
v1.21.3; the kubectl plugin form is `kubectl cert-manager renew`), wait for
the new revision and for trust-manager to copy it to the ConfigMap, check
what it carries, then renew every leaf the issuer signed, so each leaf
Secret's `ca.crt` is the new root too:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
cmctl() { go run github.com/cert-manager/cmctl/v2@v2.6.2 "$@"; }
fp() { kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' | openssl x509 -noout -fingerprint -sha256; }
old=$(fp)
rev=$(kubectl -n cert-manager get certificate private-ca-root -o jsonpath='{.status.revision}')
cmctl renew -n cert-manager private-ca-root
kubectl -n cert-manager wait certificate/private-ca-root \
  --for=jsonpath='{.status.revision}'=$((rev + 1)) --timeout=5m
until [ "$(fp)" != "$old" ]; do sleep 5; done
kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' \
  | openssl x509 -noout -text | grep -A7 'Name Constraints'
kubectl get certificates -A -o jsonpath='{range .items[?(@.spec.issuerRef.name=="private-ca")]}{.metadata.namespace} {.metadata.name}{"\n"}{end}' \
  | while read -r ns name; do cmctl renew -n "$ns" "$name"; done
```

The leaves are renewed by name, not with `renew --all -A`, which would
renew the root a second time and leave the export a revision behind. Each
leaf's `ca.crt` feeds CloudNativePG's `serverCASecret` for `substrate-db`,
the cnpg and External Secrets webhooks' `caBundle`s (cert-manager's
`inject-ca-from`) and Keycloak's `caBundle`. istiod reads the root once, at
start, so restart it (below), and give the workers the new root (Trusting
the root on the workers, below).

Off the cluster, every copy of the old root certificate stays trusted until
replaced, and with both trusted a client may build its path through the old
one, since both have the same subject and key, and enforce only its
constraints, or none. Replace each: export and trust `$root_ca` as above,
removing the old one first; re-run `kubectl config set-cluster
$cluster-oidc ... --embed-certs` (Logging in with kubectl, below); on the
claude VM, `/etc/docker/certs.d/quay.$domain/ca.crt` (Checking Quay, below);
`$DOCKER_CONFIG/root.pem` (Bringing Substrate up, below); and any `root.pem`
the curl checks use (Keycloak, below).

#### Approval

cert-manager signs nothing until a `CertificateRequest` is approved. A
`Certificate` makes a key and a `CertificateRequest` holding the CSR, in its
own namespace; cert-manager's mutating webhook stamps the request with who
created it, `spec.username` and `spec.groups`, which for a request made from
a `Certificate` is cert-manager's controller,
`system:serviceaccount:cert-manager:cert-manager`, whatever the namespace;
an approver sets `Approved` or `Denied`, either final; and the issuer signs
only an approved request. A denied request fails its `Certificate`, which
tries again with a new request after a back-off.

cert-manager's own approver approves every request for any issuer, so anyone
who may create a `Certificate` anywhere, such as a project owner with `admin`
in the project's namespace, could have `private-ca` sign
`keycloak.treasury.bank.internal`, or a CA, which laptops, pods,
the platform controller and the Talos nodes all trust. That approver is off
(`disableAutoApproval` in `components/cert-manager`), and approver-policy
(`components/approver-policy`) decides instead, by the
`CertificateRequestPolicy`s the `private-ca` component renders beside the
issuers they guard. A policy applies to a request when its `issuerRef`
selector matches the request's issuer, its namespace selector the request's
namespace, and the requester may `use` the policy, which approver-policy asks
the API server with a SubjectAccessReview for the request's user and groups
in its namespace. The request is approved if one policy that applies allows
everything it asks for, naming that policy, and denied otherwise, naming
every policy that applied and why each refused; with no policy that applies
it would be left unprocessed, with no condition, for good. A policy allows
only what its `allowed` lists: a request carrying a DNS name, usage, common
name or subject field the policy does not list is denied. No policy sets a
duration constraint, since one denies a request that names no duration, as
most of the platform's do not. `treasury` was rebuilt on 2026-11-02 with
approver-policy as the sole approver from its first sync: its root request,
`private-ca-root-1`, names cert-manager's ServiceAccount as its user and
was approved by policy `private-ca-root`.

| Policy | Issuer | Namespace | Allows | Bound to |
| --- | --- | --- | --- | --- |
| `private-ca-root` | `Issuer` `private-ca-bootstrap` | `cert-manager` | the root's common name and subject, a CA | cert-manager's controller |
| `trust-manager-webhook` | `Issuer` `trust-manager` | `cert-manager` | trust-manager's webhook's DNS name and common name | cert-manager's controller |
| `private-ca-<namespace>` | `ClusterIssuer` `private-ca` | that namespace | exactly the DNS names, usages and common name its `Certificate`s list, no CA | cert-manager's controller |
| `project-<name>` | `ClusterIssuer` `private-ca` | `substrate-shim` | exactly the claim's `*.<name>.ate.treasury.bank.internal`, no CA | cert-manager's controller |
| `ingress-project-<name>` | `ClusterIssuer` `private-ca` | `istio-ingress` | exactly the claim's zone, `*.<name>.treasury.bank.internal`, no CA, for every claim | cert-manager's controller |
| `deny-all` | any | any | nothing: it requires a DNS name from an empty list | `system:authenticated` |

The `private-ca-<namespace>` policies are `ate-system`, `cnpg-system`,
`external-secrets`, `seabank-authenticator`, `istio-ingress` and
`substrate-shim`, the first and last only on a cluster that names `substrate`
and `substrate-shim` respectively. A policy's `values` are patterns in which `*` matches any
string, so a namespace with a wildcard name, `istio-ingress`'s
`*.treasury.bank.internal` or `substrate-shim`'s atespace wildcards, also has
a CEL rule that each name be one of the listed ones exactly; without it
`*.treasury.bank.internal` would allow `keycloak.treasury.bank.internal`.

A ProjectClaim's wildcards are the only `Certificate`s from `private-ca` with
no entry in `PrivateCA.requesters`. The claim renders the policy
`project-<name>` itself, with the `ClusterRole` and `ClusterRoleBinding`
`approver-policy:project-<name>` that let cert-manager's controller use it, at
sync wave -1, and Argo CD holds the wave until the policy is `Ready`; and, for
its zone on the ingress Gateway, `ingress-project-<name>` the same way (The
board's hostname, below). An entry in `PrivateCA.requesters` would reach the
cluster on `private-ca`'s own sync, which nothing orders against the claim's,
and a request denied first would wait on cert-manager's back-off.
`private-ca-substrate-shim` does not list the claim's name, nor
`private-ca-istio-ingress` its zone's, and need not: one policy that allows a
request is enough.

So the namespace selector keeps out every namespace not listed, a project's
included: only `deny-all` applies there, and the request is denied. RBAC is
the second gate: the ClusterRole and ClusterRoleBinding
`approver-policy:platform` bind the platform policies only to cert-manager's
controller, so a `CertificateRequest` someone writes by hand, even in a
platform namespace and for a listed name, is bound only to `deny-all` and is
denied. A namespace's `admin` cannot grant itself `use` on a platform policy
with a `RoleBinding`, since RBAC refuses a binding to a permission its author
does not hold. `system:masters` is the exception: it passes every
SubjectAccessReview, so a request made by hand with the Talos admin
kubeconfig is approved wherever a policy's names and namespace allow it, as
such a user could approve it anyway.

`deny-all` applies to every issuer, not only `private-ca`, so an `Issuer` a
project makes in its own namespace, even a self-signed one, issues nothing:
its requests are denied like any other the platform's policies do not list.
A project gets certificates only once a policy names it, which is the
question in the tech-debt item on an issuer per project.

A component that adds a `Certificate` from `private-ca` adds one entry to
`PrivateCA.requesters` in `components/private-ca.cue`, under its namespace
and the `Certificate`'s name, with the DNS names and any usages or common
name. The `Certificate` takes those fields from the entry
(`spec: {PrivateCA.requesters[NS][Name], secretName: ...}`), so the names are
written once and the policy follows them. Without an entry its first request
is denied, by `deny-all`, the first time it syncs, not at a renewal months
later.

Check that each request is approved by its own policy:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl get certificaterequestpolicies   # every one READY True
kubectl get certificaterequests -A -o 'custom-columns=NS:.metadata.namespace,NAME:.metadata.name,USER:.spec.username,APPROVED:.status.conditions[?(@.type=="Approved")].message,DENIED:.status.conditions[?(@.type=="Denied")].message'
# ate-system  substrate-db-server-2  system:serviceaccount:cert-manager:cert-manager  Approved by CertificateRequestPolicy: "private-ca-ate-system"  <none>
```

A denied `Certificate` is `Ready=False`, and its `Issuing` condition and
events give the request's message; here one for
`keycloak.treasury.bank.internal` in a namespace outside the list:

```text
$ kubectl -n approver-test describe certificate keycloak
...
    Message:                 The certificate request has failed to complete and will be retried: No policy approved this request: [deny-all: spec.allowed.dnsNames.values: Invalid value: ["keycloak.treasury.bank.internal"]]
    Reason:                  policy.cert-manager.io
    Status:                  False
    Type:                    Issuing
```

The request, `kubectl describe certificaterequest keycloak-1`, has
`Denied=True` with the same message and reason `policy.cert-manager.io`, and
a `Denied` event from `policy.cert-manager.io`. The message lists, in
brackets, each policy that applied and the `allowed` fields it refused: here
`deny-all` alone, so no namespace policy applied and the namespace needs an
entry in `PrivateCA.requesters`. A platform namespace asking for a name
outside its list gets its own policy too, with the names it does allow:
`[private-ca-seabank-authenticator: spec.allowed.dnsNames.values: Invalid
value: ["keycloak.treasury.bank.internal"]: k8s.treasury.bank.internal]`. The
issuers' `WaitingForApproval` events on a request are normal. A request
pending with no condition and an `Unprocessed` event matched no policy, which
`deny-all` rules out for any request with a user.

istiod trusts the root when it fetches the JWKS for a RequestAuthentication
through `/cacerts/extra.pem`, which Istio's chart mounts from ConfigMap
`pilot-jwks-extra-cacerts`, not from the `cacerts` Secret. The `istiod`
component mounts this ConfigMap there instead:

```cue
// istiod chart values
volumes: [{name: "jwks-extra-cacerts", configMap: {name: PrivateCA.bundle, items: [{key: PrivateCA.bundleKey, path: "extra.pem"}]}}]
volumeMounts: [{name: "jwks-extra-cacerts", mountPath: "/cacerts", readOnly: true}]
```

The chart's own `jwksResolverExtraRootCA` value stays empty: setting it
mounts `pilot-jwks-extra-cacerts` at the same path. istiod reads the file
once, at start, so a new root needs an istiod restart.
No `cacerts` Secret is created: one holding any of `ca-cert.pem`,
`ca-key.pem`, `root-cert.pem`, `cert-chain.pem` or `tls.crt` switches istiod
to a plugged-in CA, or stops it starting if the set is incomplete.

### Argo CD

Argo CD syncs every component a cluster takes from its directory under
`holos/deploy/clusters/<cluster>/components/`, in the repository and at the
revision of the cluster's `source` (`#Cluster.source`, `clusters.cue`). The
garage's clusters write `source: upstream` (`argocd.cue`):
https://github.com/holos-run/distro.git at `main`, with its two signing keys
(Signed commits, below). The repository is public, so Argo CD reads it
anonymously: there is no deploy key and no repository Secret. Every
`Application` and `AppProject` the platform renders on a cluster, the
platform's and each claim's, reads its cluster's `source`, so a cluster that
follows another repository or another branch needs no change anywhere else.
`argocd.cue` also has the namespace and the `platform` project.

A cluster that syncs a newcomer's GitHub fork names the fork's URL as
`fork.repoURL`, which `fork.cue` beside `argocd.cue` holds, with the branch
to follow as `fork.targetRevision`, optional, `main` where it is left out.
`tidepool.sh up` writes it from the clone's `origin` and the branch checked
out, so the newcomer edits no file for it (One command, under tidepool,
above):

```cue
// fork.cue, written by tidepool.sh up
package holos

fork: {
	repoURL:        "https://github.com/<owner>/distro.git"
	targetRevision: "main"
}
```

A fork commits `fork.cue`, since the render Argo CD syncs is made from it,
and CI's Render job renders it too: left out of git, a fresh checkout's render
would not reproduce the committed tree. A pull request back to
holos-run/distro leaves it out, and the render it changed, with `git rm
holos/fork.cue` and a render: CI there refuses a tracked `fork.cue`, and a
committed tidepool that syncs anything but holos-run/distro `main` with both
signing keys.

```cue
clusters: example: source: {
	repoURL:        fork.repoURL
	targetRevision: "main"
	signingKeys: {}
}
```

Upstream has no `fork.cue`. A cluster that names `fork.repoURL` bare, in a
clone without the file, fails `cue vet` with `cannot reference optional
field: fork`. tidepool names it guarded, so the upstream render vets and syncs
`upstream`, keys and all, and a fork's follows the fork with none:

```cue
clusters: tidepool: {
	if fork.repoURL == _|_ {source: upstream}
	if fork.repoURL != _|_ {
		source: {repoURL: fork.repoURL, targetRevision: *fork.targetRevision | "main", signingKeys: {}}
	}
}
```

A public fork needs no credential in Argo CD.

GitHub cannot reach the garage to deliver a webhook, so Argo CD polls:
`timeout.reconciliation` is 30 seconds with no jitter, and a merge to the
cluster's revision, `main` in the garage, is synced in under a minute. `argocd app sync` syncs at once.

`argocd-apps` renders the `platform` `AppProject` and one `Application` per
entry its cluster takes, its list in `clusterRegistry` (The stack, above):

- `argocd-apps` is last; its own `Application` is the root, which syncs the
  directory the `Application`s are rendered to. A component added to the
  registry gets its `Application` from the merge alone, on each cluster that
  takes it. Each `Application`'s sync wave is the component's index in its
  cluster's own list, so an entry a cluster does not take never moves its
  waves, and `argocd-cm` has the health check for `Application`s that Argo CD
  dropped in 1.8. Argo CD's own health for an `Application` counts only the
  objects that exist, so one that has created only its namespace is `Healthy`;
  the check is `Healthy` only once the `Application` is also `Synced` to its
  spec's source. Until then, and while its sync runs or retries, it is
  `Progressing`, and a sync waits on a wave while anything in it is. It is
  `Degraded` once its sync has ended with the component `Degraded`, or has
  failed and left it `OutOfSync`, and a `Degraded` object fails the sync,
  which then retries from the first wave. A component that is done but never
  `Synced`, such as one with a diff that comes back after every sync, holds
  the root with no timeout. The waves order the root's own syncs: at bootstrap
  it creates one `Application`, waits for it to be `Synced` and `Healthy`,
  then creates the next, and every later sync of the root, such as a merge
  that adds a component, walks the same waves, so it creates the new
  `Application` only once every component ahead of it is `Synced` and
  `Healthy`. They do not order the components themselves: once created, each
  `Application` polls `main` and syncs on its own, so a later merge syncs the
  components it touches in parallel, and a component whose dependency is not
  ready yet relies on its retry. The `AppProject` is wave -1. A claim's
  `Application`, labelled `holos.run/project`, is the exception: the check
  reports it `Healthy` to its parent once it exists, whatever its own state,
  so a claim its owner leaves `OutOfSync` or broken holds back neither its
  `project-<claim>` nor, on a cluster that promotes, the root, which syncs
  the claims' `AppProject`s and `Application`s at waves after every
  component (`ClaimWave`, `components/project/claim.cue`).
  `argocd-cm` also overrides Argo CD's health check for `ExternalSecret`,
  for generated secrets (External Secrets, below).
- On a cluster with `autoSync: false` (`#Cluster.autoSync`, `clusters.cue`;
  `ate1` sets it), no `Application` has an `automated` block: it syncs only
  when asked, and a change made by hand stays until a sync. Every other
  cluster is as the next item says.
- Every `Application` syncs automatically, with `prune` and `selfHeal`: a
  change made by hand is reverted, and an object the render no longer has is
  deleted. Pruning considers only objects carrying the `Application`'s
  tracking annotation (`argocd.argoproj.io/tracking-id`), so taking over
  objects applied by hand deletes nothing. Label tracking would instead
  label every object `argocd.argoproj.io/instance`, a label an operator
  copying its owner's labels would spread to objects Argo CD would then
  count as its own. A failed sync is retried ten times, from 5 seconds
  doubling to 3 minutes, about 17 minutes in all.
- `ServerSideApply=true` everywhere: a client-side apply's last-applied
  annotation cannot hold the Gateway API's 429KB HTTPRoute CRD. Diffs are
  server-side too (`controller.diff.server.side`), so a field another
  manager owns, such as the `caBundle` cert-manager's cainjector writes into
  each webhook configuration, is not a difference. There are two
  `ignoreDifferences`. A registry entry's (`registry.cue`) is
  `keycloak-realm`'s, for the `Instance`'s `caBundle`, which its `PostSync`
  Job writes under its own field manager: the server-side diff already
  leaves that field alone, and the entry says so where a reader looks. The
  other is `argocd-apps`' own, on a claim's `project-<claim>` where a binding
  names the claim: `/spec/syncPolicy/automated` of the claim's `Application`
  `<claim>`, with `RespectIgnoreDifferences=true`, so the claim's owners can
  turn its self-heal off and on (Editing a bound claim's policy live, below).
- `cilium-resources` also has `SkipDryRunOnMissingResource=true`: its kinds
  exist once the Cilium operator has registered their CRDs, after `cilium`
  is synced.
- No `Application` has the resources finalizer, so deleting one, or the root
  pruning one whose component left the registry, leaves the component's
  objects in place. Delete them by hand once they are no longer wanted.

#### Signed commits

Which signatures a commit needs is the cluster's policy: the keys in its
`source.signingKeys`. Every `AppProject` the platform renders on the cluster,
`platform` and each claim's, lists them in `signatureKeys`, and Argo CD syncs
a commit only if it is signed by one of them. `upstream`, which the garage's
clusters sync, has two:

- `7716CCA9F8F7BE25`, Jeff McCune's key, for commits pushed to `main`.
- `B5690EEEBB952194`, GitHub's web-flow key, which signs the merge commit
  when a pull request is merged in GitHub's UI.

Argo CD checks the commit at the head of the cluster's revision, `main`'s in
the garage. Their public keys are in `signing-keys/` and the `argocd`
component puts the cluster's keys in Argo CD's keyring
(`argocd-gpg-keys-cm`). A head signed by any other key, or not signed, stops
every `Application` with a `ComparisonError`, and nothing syncs until a
commit signed by a listed key is on top. A key outside the keyring reports
`signed with key not in keyring (key_id=<long key ID>)`; one in the keyring
but not in `signatureKeys` reports `signed with unallowed key`.
To add a key, export it with `gpg --armor --export <long key ID>` into
`signing-keys/<long key ID>.asc` and add it to `upstream.signingKeys`, or to
the `signingKeys` of the cluster's own source.

A cluster with no keys, `signingKeys: {}`, has no signature check: its
`AppProject`s render without `signatureKeys`, its keyring is empty, and every
commit at the head of its revision syncs, signed or not, by whoever pushed
it. That is tidepool's choice once it syncs a newcomer's own fork (tidepool,
above); without a `fork.cue` it syncs `upstream`, keys and all. On a fork a key would be one more
thing to set up before the first sync. What it gives up is the second gate: on the garage, a push to `main`
needs a trusted key as well as write access to the repository, so a stolen
GitHub session or token, a compromised account, or a commit pushed to the
branch by mistake does not reach the cluster. On a cluster with no keys,
anyone who can push to the fork's branch, or merge to it, deploys to the
cluster within a minute, and a claim's owner can point their `Application` at
any commit in the fork (Projects, below).

#### Developing with two signing keys

Sign every commit, and keep a second key that the platform does not trust.
GitHub shows both as Verified, because both are on the author's GitHub
account, but Argo CD syncs only the first. The second key makes the refusal
testable: a commit signed with it is a signed commit from a known author that
the platform must still refuse, which is a sharper test than an unsigned one,
and it leaves `commit.gpgsign` on for every other commit. It also keeps work
that must not reach the cluster, such as a commit to a branch that may later
be pushed to `main` by mistake, signed without it being deployable.

Jeff's test key is `8627879688494E44`, an ed25519 signing key with no
passphrase, on his GitHub account and deliberately not in `signing-keys/` or
`upstream.signingKeys`. The trusted key stays the default
(`user.signingkey 7716CCA9F8F7BE25`), and a commit names the test key with
`-S`:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# Make a passphrase-less signing key in gpg-agent's keyring; the private key
# never leaves it.
gpg --batch --pinentry-mode loopback --passphrase '' --quick-gen-key \
  "Name (untrusted test key) <email>" ed25519 sign never
gpg --armor --export <long key ID>   # the public key, for GitHub's SSH and GPG keys

# Test the refusal, then recover with a commit signed by the trusted key.
git commit --allow-empty -S<test key ID> -m 'Test the refusal of an untrusted key'
git push origin main
kubectl -n argocd get applications   # every one reports a ComparisonError
git commit --allow-empty -S -m 'Recover from the untrusted key test'
git push origin main
```

Run the two pushes back to back, because the refusal stops GitOps for the
whole cluster until the second lands. This was run for the milestone's login
through Keycloak: all 25 `Application`s refused the test key's head within a
minute.

Nothing secret is rendered. On first start the server writes its session
signing key (`server.secretkey`), a self-signed TLS certificate and the
initial admin password into `argocd-secret` and
`argocd-initial-admin-secret`. Redis's password is made by the chart's
pre-install hook, a Job running `argocd admin redis-initial-password`, which
creates `argocd-redis` if it is missing; without it Redis does not start, and
rendering the password would put a new one into `deploy/` on every render.
This component therefore renders Helm hooks (`enableHooks`): Argo CD runs
them as `PreSync` hooks, and applied by hand the Job runs once and deletes
itself a minute after it finishes.

Login is through Keycloak, realm `default`, client `argocd`, or as the local
`admin`, which stays until the milestone's login through Keycloak has passed
(Logging in, below); Dex is off. Argo CD is at
https://argocd.treasury.bank.internal, `global.domain`, through the ingress
gateway, which terminates TLS with the private CA's wildcard and sends plain
HTTP to the server: `server.insecure` is set, so the server serves no TLS of
its own, on either of its Service's ports. The `HTTPRoute` is rendered by
`ingress-gateway`, not by this component, so this component still applies by
hand before the Gateway API CRDs exist. The `argocd` namespace is not in
ambient, so the hop from the gateway to the server is plain HTTP inside the
cluster; enrolling it would put ztunnel in the path Argo CD needs to repair
the platform. Argo CD runs Deployments and one StatefulSet, no DaemonSet, so
the control plane's `NoSchedule` taint keeps it on the workers. Its pods meet
the restricted Pod Security standard, so the `argocd` namespace needs no
label. The images are pinned by digest.

### Istio

Istio in ambient mode (interview Q16), 1.31.5 on every cluster, from the charts at
`oci://ghcr.io/istio/release/charts`, in four components applied in this
order: `istio-base` (the CRDs and the `istio-system` namespace), `istiod`,
`istio-cni` and `ztunnel`. The release and the images, pinned by digest, are the
cluster's `pins.istio`, and `istio.cue` has the trust domain, `cluster.local`. A
workload's mesh identity is
`spiffe://cluster.local/ns/<namespace>/sa/<service account>`.

- `istio-system` is labeled `pod-security.kubernetes.io/enforce=privileged`:
  istio-cni and ztunnel run privileged pods on every node, which Talos's
  baseline enforcement refuses.
- istio-cni and ztunnel tolerate every taint, so both carry the affinity
  `node-role.kubernetes.io/control-plane DoesNotExist` and stay off the
  control plane, where istio-cni would rewrite the API server's host-network
  sockets. istiod is a Deployment and the control plane's taint keeps it off.
- istio-cni's default paths are Talos's (`/opt/cni/bin`, `/etc/cni/net.d`,
  `/var/run/netns`) and it chains after `05-cilium.conflist`; the Cilium
  values carry what Istio needs (see Cilium above) and
  `cilium-resources` admits the kubelet probes ambient SNATs to
  169.254.7.127.
- On 1.31.5 or later, istio-cni-node runs with
  `AMBIENT_RECONCILE_ENROLLMENT_INTERVAL=1m`, set through the chart's `env`.
  A pod that outlives its node's reboot gets a new network namespace, and
  istio-cni's startup reconcile fails with `can't find netns for pod`. 1.31.5
  re-enrols such a pod when its IPs change (istio/istio#61183). With the
  interval, the agent also checks every enrolled pod once a minute, and
  re-enrols one whose network namespace is not the one it enrolled.
  `Istio.reconcilesEnrollment` (`components/istio.cue`) gates it on the
  version, so a cluster pinned to an older release renders without it. Every
  cluster runs it; marina showed it re-enrolling a pod after a worker reboot
  (Trusting the root on the workers, under Quay, below).
- 1.31.5 also makes ztunnel enforce an `AuthorizationPolicy`'s trust domain
  fields. No policy here uses `trustDomains` or `notTrustDomains`, and every
  `principals` and `notPrincipals` entry is an exact identity in
  `cluster.local`. Marina ran its `notPrincipals` policies on 1.31.5 before
  the other clusters moved.
- istiod runs one replica without the chart's `HorizontalPodAutoscaler`:
  there is no metrics server, and Argo CD reports an autoscaler that cannot
  read metrics as `Degraded`.
- `ENABLE_INGRESS_WAYPOINT_ROUTING` is set, Istio 1.31's default stated: a
  gateway sends a request for a Service labeled
  `istio.io/ingress-use-waypoint` through the Service's waypoint. It was
  turned on for the platform authenticator, which in the end runs on a Gateway of
  its own and needs no waypoint, so nothing relies on it yet.
- The mesh configuration lists one extension provider,
  `seabank-authenticator`: ext_authz over gRPC to
  `seabank-authenticator.seabank-authenticator.svc.cluster.local:9000`,
  two seconds, not failing open (holos-authenticator, below).
- A namespace joins the mesh with the label
  `istio.io/dataplane-mode=ambient` (`Istio.ambient`). Substrate's
  namespaces stay out: their port-scoped NetworkPolicies would have to admit
  the mesh port 15008, and with it every mesh identity.
- On a cluster with a binding, `istio-base` also renders the `ClusterRole`
  `istio-security-admin`, labeled `rbac.authorization.k8s.io/aggregate-to-admin`,
  which adds `AuthorizationPolicy` and `RequestAuthentication` of
  `security.istio.io`, and no other Istio or Gateway API kind, to the built-in
  `admin`, with the verbs `admin` holds on any other namespaced kind. A claim's
  owner group is `admin` in its own namespace, so its owners can edit a bound
  product's policy there with `kubectl` (Editing a bound claim's policy live,
  below). Nothing vendored aggregates an Istio kind into `admin`, `edit` or
  `view`, and a cluster with no binding renders no such role.

istiod serves three configurations: the validator
`istio-validator-istio-system`, `istio-base`'s `istiod-default-validator`
and the sidecar injector (idle in ambient: it matches only pods or
namespaces that ask for a sidecar). Each keeps its chart's `service:`
reference to `istiod` (ADR 0003), and istiod's serving certificate carries
only the names istiod gives it. istiod manages these configurations itself,
which works with Argo CD:

- It writes its own CA's root into every webhook's `caBundle`. The render
  leaves `caBundle` out, and Argo CD diffs server-side, so the field istiod
  owns is no difference.
- It switches a validator's `failurePolicy` from `Ignore` to `Fail` once a
  dry-run create of a known-invalid Istio `Gateway` is refused by the
  webhook, and remembers that until it restarts, setting `Fail` again
  whenever the configuration changes. `helm template` cannot tell an install
  from an upgrade, so the charts render `Ignore`; left so, Argo CD's
  self-heal and istiod would take turns, `istio-base` and `istiod` would go
  `OutOfSync`, and every turn would bump the configurations'
  `resourceVersion`. Measured on the first garage cluster: about ten updates
  a configuration in the first 90 seconds with `Ignore` rendered; none in
  six minutes with `Fail` rendered.
- So both validators render `Fail` through the charts'
  `base.validationFailurePolicy`, which the charts offer for exactly this
  case, and the render agrees with istiod. The sidecar injector keeps the
  chart's `Fail`.

### The ingress gateway

One Gateway API `Gateway`, `istio-ingress/ingress` of class `istio`, for
every platform service (`IngressGateway` in `components/ingress.cue`). istiod
deploys it: a Deployment and a Service both named `ingress-istio`, which it
owns; none is rendered. The Service is a `LoadBalancer` where the cluster's
`ingress` is `loadBalancer`, as the garage's are, and a `NodePort` where it
is `hostPort` (Variants, above).

- **Address.** Where `ingress` is `loadBalancer`, `spec.addresses` requests
  <gateway address>, the cluster's
  `ingress.loadBalancer.gateway`, which the cluster's pool reserves for the gateway
  (see Clusters). istiod sets it as the Service's `loadBalancerIP`, LB IPAM
  allocates it from that pool, and one worker answers ARP for it. The private
  zone's `*.treasury.bank.internal` points there. The request is
  `spec.addresses`, not Cilium's `lbipam.cilium.io/ips` annotation
  (`io.cilium/lb-ipam-ips` is its older alias): it is the Gateway API's own
  field and the Gateway reports the address it was given beside it, and Cilium
  1.20 reads `loadBalancerIP` and the annotation alike, as one list of
  requested addresses. Kubernetes deprecated `loadBalancerIP`, but Cilium
  supports it until it is removed; if istiod or Cilium stops honoring it, the
  annotation can reach the Service through the Gateway's
  `spec.infrastructure.annotations`. The pool would hand the gateway the
  address without any request, since it is the only address its Service can
  take; the request makes a mismatch show as a Pending Service with a reason
  rather than a different address.
- **Node ports.** Where `ingress` is `hostPort`, the Gateway requests no
  address and carries `networking.istio.io/service-type: NodePort`, and the
  parameters ConfigMap's `service` key, which istiod merges into the Service,
  pins the node ports by listener port: 443 to `nodePorts.https`, 30443 by
  default, and 80 to `nodePorts.http`, 30080. The status port's is left to the
  API server. Publishing the two on the host's 443 and 80 is the provider's
  job: the Docker Compute provider publishes the worker's `publishedPorts` in
  tidepool's `talosvm.json`, 443 to 30443 and 80 to 30080, on loopback.
- **Hostnames.** Every service is `<service>.<ingressDomain>`, named in
  `IngressGateway.hosts`, one label under the cluster's `ingressDomain`
  (`clusters.cue`), which is `<cluster>.<privateDomain>` unless a cluster
  sets it (the Cluster_Qualified_Hostnames planning project): treasury's
  are `hello.treasury.bank.internal`, `argocd.treasury.bank.internal` and so
  on. Email addresses are not hostnames and are in neither: the ones the
  platform derives are `<user>@<emailDomain>`, the site's (Clusters, above). The
  router answers NXDOMAIN for a name in no cluster's subdomain
  (`providers/proxmox/README.md`, "DNS"), so `Could not resolve host:
  <service>.bank.internal` from curl, or the like from docker or a browser,
  means a name from before the rename, in a kubeconfig, a Docker login or a
  bookmark.
- **Listeners.** `https` on 443 for `*.treasury.bank.internal`, terminating
  TLS with the `wildcard` `Certificate` from `ClusterIssuer` `private-ca`
  (Secret `istio-ingress/wildcard-tls`), open to routes from the platform's
  namespaces alone: those labelled `holos.run/ingress: platform`
  (`IngressGateway.routes`). `http` on 80 takes only the `https-redirect`
  route, which answers every request with a 301 to the same URL over HTTPS. A
  route attaches with `IngressGateway.parentRef`, which names the `https`
  listener. `https` names no route kinds, so it takes both kinds Istio
  serves on an HTTPS listener, `HTTPRoute` and `GRPCRoute` (the Gateway's
  `status.listeners[].supportedKinds`); Temporal's frontend is the one
  `GRPCRoute`.
- **The platform's namespaces.** A route on `https` could take a path on any
  host under the wildcard, Keycloak's and Argo CD's among them, so the
  listener refuses a route from a namespace without the label: its status
  says `Accepted=False` with the reason `NotAllowedByListeners`, and its host
  does not answer. The label is on each `Namespace` whose component renders a
  route there: `argocd`, `hello`, `kagent`, `keycloak`, `machines-api` (its
  API's route; every app's, `signin-<app>`, is on `apps`), `quay`, `secrets-manager`,
  `start`, `temporal` and `toolhive`, where the cluster takes them. A component that adds a route on
  `https` labels its namespace with `IngressGateway.routes`, and
  holos/rendertest's `TestSharedListenerNamespaces` fails the render of a
  route on the listener in a namespace without it, and a claim's namespace
  with it. No claim's namespace carries the label: only the platform writes a
  `Namespace`, a claim's owner may not change one, and a claim's route is on
  its own zone (A claim's route, below).
- **Ate listener.** `ate` on 443 for `*.ate.<ingressDomain>`, protocol `TLS`
  in `Passthrough` mode, beside `https` on the same port: Envoy matches the
  SNI to the most specific name, so `echo.demo.ate.treasury.bank.internal`
  comes here and every other host under the zone to `https`. It accepts only
  `TLSRoute`s from `substrate-shim`, whose one route forwards the connection
  to the Substrate shim's own Gateway (The Substrate shim, below). `ingress`
  never terminates those connections, so none of the shim's policy runs on
  it.
- **K8s listener.** `k8s` on 443 for `k8s.<ingressDomain>`, protocol `TLS`
  in `Passthrough` mode, an exact name, so it wins over `https`'s wildcard.
  It accepts only `TLSRoute`s from `seabank-authenticator`, whose one
  route forwards the connection to the platform authenticator's own Gateway
  (holos-authenticator, below). The impersonator's token and the Lua that
  writes `Impersonate-Group` never run on `ingress`.
- **Apps listener.** One for each deployment provider the cluster enables
  with a zone of its own, from the provider's `#Platform.gateway`
  (`IngressGateway.providerZones`, `components/ingress.cue`). On a cluster
  that names `machines-api`, `apps` on 443
  for `*.app.<ingressDomain>`, protocol `HTTPS`,
  terminating TLS with a certificate of its own, `apps-wildcard`: the fly
  apps' zone, so an app answers at `<app>.app.<ingressDomain>` and never
  beside a platform service. It accepts only `HTTPRoute`s from
  `machines-api`, where every route to an app's name is, each claim's
  `signin-<app>` among them, though the claim's own `Application` renders
  it. `app` is a name no claim may take, as `ate` is.
- **Claims' zones.** On a cluster with a claim, the Gateway sets
  `allowedListeners` to its own namespace, and each claim adds an HTTPS
  listener for `*.<claim>.<ingressDomain>` with a certificate of its own, as
  the `ListenerSet` `ingress-project-<claim>`, which takes routes only from
  the claim's namespace: its route's (A claim's route, below) and its bound
  products' (The board's hostname, below). Every claim has one, route or
  binding or neither.
- **ServiceAccount.** The `gateway.istio.io/service-account` annotation names
  it `ingress-gateway`, so the gateway's mesh identity is
  `spiffe://cluster.local/ns/istio-ingress/sa/ingress-gateway`. Without the
  annotation it would be `ingress-istio`, a side effect of the class. The
  Substrate router does not admit it; only the shim's gateway reaches the
  router.
- **Deployment.** `infrastructure.parametersRef` names ConfigMap
  `istio-ingress/ingress-gateway`, whose `deployment` key istiod merges into
  the Deployment it generates: two replicas spread across nodes, so draining
  a worker does not drop the gateway.
- `istio-ingress` is not in ambient: the gateway is its own mesh proxy and
  reaches an ambient workload over HBONE through the workload's ztunnel.

### Storage

A cluster's `storage` is `ceph` or `localPath` (Variants, under Clusters,
above), and every component claims its volumes on the default class, which
that decides (`Storage`, `components/storage.cue`): `ceph-rbd` where it is
`ceph`, as on every garage cluster, and `local-path` where it is `localPath`.
The rest of this section is the `ceph` arm but for local-path, at its end.

On a `ceph` cluster Ceph RBD is the default StorageClass and the answer for
every volume. `ceph-csi-rbd` runs ceph-csi's RBD driver against the Ceph cluster the
Proxmox hosts already run (Tentacle, three monitors on the hosts'
`<ceph mesh subnet>` mesh, size-3 pools), so a volume is replicated across the
hosts, survives losing one, and follows its pod to any worker.
`clusters.cue` has the Ceph cluster as the site's (`ceph.fsid`,
`ceph.monitors`) and the pool and Ceph user as the cluster's
(`storage.ceph.pool`, `storage.ceph.user`). `cartography` uses pool `cartography-rbd` as
`client.cartography`, `marina` uses `marina-rbd` as `client.marina`, `shipyard`
uses `shipyard-rbd` as `client.shipyard`, and `treasury` uses `treasury-rbd` as `client.treasury`.
A user's caps are `profile rbd`, limited to its own pool on the OSDs and the
manager. The driver creates no pool and no user, so both are made by hand, once
per cluster ([Ceph pool and
user](../providers/proxmox/README.md#ceph-pool-and-user)).

The `ceph-rbd` class is the cluster default: ext4, image features
`layering,exclusive-lock,object-map,fast-diff`, volume expansion on, reclaim
policy `Delete`, and `Immediate` binding, since an image attaches to any
node. Volumes are `ReadWriteOnce`. There is no CephFS, no snapshot controller
and no `VolumeSnapshotClass`; the provisioner's `csi-snapshotter` sidecar,
which the chart always renders, is patched out until CNPG backups need it.

- ceph-csi is 3.17.2, not the latest, 3.18.2: from 3.18.0 its image is built
  on Rocky Linux 10, whose glibc needs x86-64-v3, and the garage's Xeon
  E5-2670 hosts have no AVX2, so the plugin exits with `Fatal glibc error:
  CPU does not support x86-64-v3`. 3.17.2 is on CentOS Stream 9 with
  Tentacle's client libraries.
- The monitors are listed by their v1 addresses, port 6789, which the kernel
  RBD client maps with by default. RBD is built into the Talos kernel, so the
  node plugin loads no module; the chart's read-only `/lib/modules` mount is
  unused. kubelet's directory is Talos's `/var/lib/kubelet`, the chart's
  default.
- The node plugin runs privileged with host networking and kubelet's plugin
  paths, so the component labels `ceph-csi-rbd`
  `pod-security.kubernetes.io/enforce=privileged`. The node plugin's
  DaemonSet and the provisioner carry the affinity
  `node-role.kubernetes.io/control-plane DoesNotExist`, since storage has
  nothing to mount on the node that holds the cluster's secrets; the
  provisioner's three replicas take one worker each, by the chart's required
  pod anti-affinity.
- ceph-csi registers no admission webhook and no APIService.

The Ceph user's key is never in git, since the repository is public. Ceph
keeps it, outside the cluster, so `ceph auth get-key client.$ceph_user` reads
it again for a rebuilt cluster. It is a platform secret,
`ceph-client-$ceph_user` (`Cluster.storage.ceph.secret`), with keys `userID`, the bare
name, and `userKey`, in the management
namespace, `seabank-prj-platform`, written there once per cluster at bootstrap
(Bootstrap Argo CD, below). It carries the label
`app.kubernetes.io/managed-by=holos.run` and the annotation
`holos.run/share-roles='[{"principal":"/platform/owners","role":"owner"}]'`,
so the Secrets Manager lists it under Platform/Platform and platform owners
can read it. No `Application` tracks it, so Argo CD neither prunes nor
reverts it, and the namespace carries `Prune=false,Delete=false`.

`ceph-csi-rbd` copies it into its namespace through its own store,
`SecretStore` `platform` (Per-namespace stores, under Secrets Manager), whose
Role may `get` that one Secret, and `ExternalSecret`
`ceph-client-$ceph_user`, with
`creationPolicy: Owner` and a `refreshInterval` of an hour. The copy is the
Secret the class's provisioner, controller-expand, controller-publish and
node-stage secret parameters name. Deleting and re-creating the
`ExternalSecret` copies the same key back. Without the management copy the
driver's pods run, but the `ExternalSecret` reports `SecretSyncedError`,
`Application` `ceph-csi-rbd` is `Degraded`, nothing later in the registry
syncs, and
every claim on `ceph-rbd` stays `Pending`.

Check that the copy is ESO's and matches Ceph, without the key reaching the
terminal:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n ceph-csi-rbd get secretstore,externalsecret   # Valid; SecretSynced
kubectl -n ceph-csi-rbd get secret ceph-client-$ceph_user -o jsonpath='{.metadata.labels.reconcile\.external-secrets\.io/managed} {.metadata.ownerReferences[0].kind}/{.metadata.ownerReferences[0].name}{"\n"}'   # true ExternalSecret/ceph-client-$ceph_user
cmp -s <(kubectl -n ceph-csi-rbd get secret ceph-client-$ceph_user -o jsonpath='{.data.userKey}' | base64 -d) \
  <(ssh root@$CEPH_HOST ceph auth get-key client.$ceph_user) && echo same || echo differ
```

To rotate the key, give Ceph a new one, write it into the management copy,
and force a refresh rather than wait the hour. Rotating invalidates the old
key at once: provisioning and staging fail until the copy refreshes, and a
volume already mapped keeps the old key in the node's kernel client, which
fails the next time it authenticates, such as after a monitor or OSD
restart. So restart every pod with a `ceph-rbd` volume afterwards, which
stages its volume again with the new key:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
ssh root@$CEPH_HOST ceph auth rotate client.$ceph_user > /dev/null
key=$(ssh root@$CEPH_HOST ceph auth get-key client.$ceph_user) && [ -n "$key" ] &&
printf %s "$key" | jq -Rc '{data: {userKey: @base64}}' |
  kubectl -n seabank-prj-platform patch secret ceph-client-$ceph_user --type=merge --patch-file=/dev/stdin
unset key
kubectl -n ceph-csi-rbd annotate externalsecret ceph-client-$ceph_user force-sync=$(date +%s) --overwrite
```

A cluster that ran on a Secret made by hand in `ceph-csi-rbd`, as `treasury`
did, hands over in place. Write the management copy with the bootstrap
step's `key=$(ssh …)` pipeline alone, check that `seabank-prj-platform` holds
it, then merge; the `ExternalSecret` adopts the existing Secret. In
External Secrets 2.14.0 an `Owner` target that already exists is labelled
managed, its data replaced with the source's, and given the `ExternalSecret`
as its controller (`externalsecret_controller.go`, `applyOwnership`); it is
refused only when another `ExternalSecret` controls it. The key is the same,
so the driver sees no change. Check it as above.

local-path is on every cluster. On a `ceph` cluster it is installed beside
ceph-rbd but not used without a compelling reason: the garage models GKE and EKS, whose clusters provision network block
storage and ship no host-path provisioner. `local-path` vendors the v0.0.37
release manifest unmodified, and Kustomize patches put its volumes in
`/var/mnt/local-path-provisioner` (Talos's `/opt`, the release's default, is
an overlay), label `local-path-storage` privileged (its helper pods mount the
node's directory as a hostPath), and keep the provisioner off the control
plane. Its class is `WaitForFirstConsumer`, and not the default where storage
is `ceph`: a volume is a directory on one node, and its pod is pinned there.
Where storage is `localPath`, a further patch makes it the default, and it is
the cluster's only class.

The directory is a Talos user volume, `local-path-provisioner`, which the
workers' machine config makes
([`patches/worker.yaml`](../providers/talos/README.md#patches)). The kubelet
runs in its own mount namespace and checks there that a volume's path exists.
Talos propagates a user volume into the kubelet, so a `volumeType: local`
volume works as the manifest's hostPath volumes do. The control plane has no
such volume, and the kubelet cannot make the directory there, `/var/mnt` being
read-only to it, so it keeps none of local-path's. The path is written twice, in `components/local-path` and as the
volume's name in the patch; `holos/rendertest` checks that they agree. A
cluster generated before the patch takes the volume as [Bringing a cluster
up](../providers/talos/README.md#bringing-a-cluster-up) ends, before this
path is synced.

### CloudNativePG

`cloudnative-pg` is the operator alone, 1.30.1 from the `cloudnative-pg`
chart 0.29.1, in `cnpg-system`, watching every namespace. It renders no
`Cluster`: each consumer writes its own, in its own namespace, and its
volume comes from the default class, `ceph-rbd`. The operator is a
Deployment with no tolerations, so the control plane's taint keeps it, and
every PostgreSQL pod it makes, on the workers. Its pods meet the restricted
Pod Security standard, so `cnpg-system` needs no label. The chart's
PodMonitor and Grafana dashboard are off, its defaults: there is no
Prometheus Operator.

Its webhooks follow the platform's model (Admission webhooks, above), but
not with the operator's own certificate. By default the operator makes a CA,
Secret `cnpg-ca-secret`, and a serving certificate, Secret
`cnpg-webhook-cert`, and every hour writes that CA into both
configurations' `caBundle`. `WEBHOOK_CERT_DIR`, set on the Deployment,
turns all of that off: the operator serves `apiserver.crt` and
`apiserver.key` from the directory and leaves the configurations alone. The
component mounts Secret `cnpg-system/cnpg-webhook-tls` there, from
`Certificate` `cnpg-webhook`, which `private-ca` issues for the Service's
`.svc` name. The configurations carry `cert-manager.io/inject-ca-from:
cnpg-system/cnpg-webhook`, so cainjector writes the private root into
their `caBundle`, and nothing else writes it. The root does not change when
the certificate is renewed, and the operator reloads the files when the
kubelet updates them. The operator reads the variable before its
ConfigMap, so it cannot go in `config.data`.

It needs only cert-manager and `private-ca` before it.

Check that a one-instance `Cluster` comes up on `ceph-rbd`, takes a
connection with its app credentials, and leaves no volume once deleted:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n cnpg-system get pods -o wide   # one operator, on a worker
kubectl -n cnpg-system get secrets        # cnpg-webhook-tls only
kubectl create ns cnpg-test
kubectl -n cnpg-test apply -f - <<'EOF'
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata: {name: pg}
spec:
  instances: 1
  storage: {size: 1Gi}
  bootstrap: {initdb: {database: app, owner: app}}
EOF
kubectl -n cnpg-test wait --for=condition=Ready --timeout=6m cluster/pg
img=ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie
kubectl -n cnpg-test run psql --image=$img --restart=Never --overrides='{"spec":{
  "securityContext":{"runAsNonRoot":true,"runAsUser":26,"seccompProfile":{"type":"RuntimeDefault"}},
  "containers":[{"name":"psql","image":"'$img'",
    "command":["sh","-c","psql \"$PGURI\" -Atc \"select current_user, current_database()\""],
    "env":[{"name":"PGURI","valueFrom":{"secretKeyRef":{"name":"pg-app","key":"uri"}}}],
    "securityContext":{"allowPrivilegeEscalation":false,"capabilities":{"drop":["ALL"]}}}]}}'
kubectl -n cnpg-test wait --for=jsonpath='{.status.phase}'=Succeeded pod/psql
kubectl -n cnpg-test logs psql            # app|app
PV=$(kubectl -n cnpg-test get pvc pg-1 -o jsonpath='{.spec.volumeName}')
kubectl delete ns cnpg-test
kubectl wait --for=delete --timeout=2m pv/$PV
```

### External Secrets

`external-secrets` is the External Secrets operator, ESO, alone: v2.14.0
from the `external-secrets` chart 2.14.0, in `external-secrets`, watching
every namespace. It renders no `SecretStore` and no `ExternalSecret`: a
component generates its own secrets with `#GeneratedSecret`, below, and
copies a secret from another namespace through a per-namespace store,
`#ScopedSecretStore` (Secrets Manager, below). The
controller and the webhook are one replica each, Deployments with no
tolerations, so the control plane's taint keeps them on the workers. Their
pods meet the restricted Pod Security standard, so `external-secrets` needs
no label. The ServiceMonitor, the Grafana dashboard and the Bitwarden SDK
server are off, their defaults.

Its webhook validates `ExternalSecret`s, `SecretStore`s and
`ClusterSecretStore`s, on create, update and delete, and follows the
platform's model (Admission webhooks, above), but not with the chart's own
certificate. By default the chart deploys a cert-controller that makes a CA
and a serving certificate into Secret `external-secrets-webhook`, and
writes that CA into both configurations' `caBundle` and the CRDs'. The
component sets `certController.create: false` and
`webhook.certManager.enabled: true`, which drops the cert-controller and
that Secret from the output and puts `cert-manager.io/inject-ca-from:
external-secrets/external-secrets-webhook` on both configurations, so
cainjector writes the private root into their `caBundle` and nothing else
writes it. The chart's own `Certificate` is off too, and the component
renders `Certificate` `external-secrets-webhook`, which `private-ca` issues
for the Service's `.svc` name into the Secret the webhook mounts. The
webhook mints and rotates nothing: it serves the Secret's files,
reloads them when the kubelet updates them, and every five minutes checks
they chain to `ca.crt` and are valid for the `.svc` name at now plus
`--lookahead-interval`. Its default, 90 days, is longer than the
certificate's whole life, so the webhook would stop five minutes after it
started; the component sets one hour, the margin its readiness check
uses.

No CRD has a conversion webhook: since 2.0 each serves one version, and
the chart renders no `spec.conversion` (`crds.conversion.enabled` is
false, its default, which would only add an `inject-ca-from` annotation).
The chart puts `argocd.argoproj.io/sync-options: Prune=false,Delete=false`
on every CRD (`crds.annotations`): Argo CD ignores
`helm.sh/resource-policy: keep`, and deleting a CRD deletes every resource
of its kind, generated secrets' `ExternalSecret`s and generators with it.

It needs only cert-manager and `private-ca` before it.

#### Generated secrets

A secret the platform can mint for itself, such as a database or an admin
password, is generated in the cluster by an ESO generator, not made by hand
or by a Job (interview Q46). `#GeneratedSecret`
(`components/generated-secret.cue`) renders one from a name, a namespace
and, optionally, the generator's kind and spec:

```cue
resources: (#GeneratedSecret & {
	name:      "rustfs-root"
	namespace: "rustfs"
	// generator: spec: {length: 48, secretKeys: ["access-key", "secret-key"]}
	// generator: {kind: "UUID", spec: {}}
	// username: "keycloak"
}).resources
```

It renders a `Password` generator, by default 32 letters and digits under
the key `password`, and an `ExternalSecret` of the same name with
`refreshPolicy: CreatedOnce`, `target.creationPolicy: Orphan` and
`target.immutable: true`, which writes Secret `<name>` once. Both carry
`argocd.argoproj.io/sync-options: Prune=false,Delete=false`.

With `ignoreExtraneous: true`, both also carry
`argocd.argoproj.io/compare-options: IgnoreExtraneous`. It is for a secret
the component stops rendering in the normal course: a person's login in
keycloak-realm, which goes when they leave the cluster (Adding a person, and
Removing a project). `Prune=false` leaves the two behind on purpose, and without the
option the `Application` stays `OutOfSync` on them for good, which holds the
root's sync on that `Application`'s wave forever. With it, Argo CD (v3.5.7,
`controller/state.go`, `CompareAppState`) leaves an object that needs
pruning out of the `Application`'s sync status. Their health still counts,
and stays `Healthy`: the `ExternalSecret` has synced once, and Argo CD has
no health check for a generator. The Secret they wrote has neither Argo CD's
tracking annotation nor an owner, so it is in no `Application`.

With `username` set, the Secret is a login for a consumer that reads a
`kubernetes.io/basic-auth` Secret, such as CloudNativePG's `initdb` or the
Keycloak Operator's bootstrap admin: the `ExternalSecret`'s
`target.template` gives it that type and the data `username`, as written,
and `password`, from the generator. The username is in git; the password is
not. It needs the default generator, a `Password` with the one key.

The rule (Q47): a generated secret survives a delete and re-create of its
`ExternalSecret` or its generator, by hand or by Argo CD, and is
regenerated only when the cluster is rebuilt, so nothing backs it up
outside the cluster. It lives in its consumer's namespace, which nothing
here protects: deleting the namespace deletes the Secret. Three layers hold
it (Q48):

- The Secret has no owner reference, so deleting the `ExternalSecret`
  leaves it, and it is immutable, so the API server refuses any change to
  its data. A re-created `ExternalSecret` finds it; ESO, seeing an
  immutable target, leaves its data alone and reports it synced. The new
  password the generator makes is discarded.
- Argo CD never prunes or deletes the `ExternalSecret` or the generator,
  so a rename or a deleted `Application` does not re-create them in the
  first place.
- Argo CD's health check for `ExternalSecret`, in the `argocd` component,
  is its built-in one except that the `Ready=False` ESO sets only because
  the target is immutable, reason `SecretImmutable` and message `could not
  update secret, target is immutable: unable to update secret <target>:
  secret is immutable`, is `Healthy`. ESO 2.14 sets it only for an
  `ExternalSecret` that would change an immutable Secret's data, such as
  one re-created without `target.immutable` onto an existing Secret. Every
  other `Ready=False` is `Degraded`, a missing generator's included.

To rotate a generated secret, first stop every pod that names it, on
every node, and wait until they are gone; then delete the Secret by hand,
then the `ExternalSecret`; then start the pods again.

- **Stop the pods first.** The kubelet does not watch an immutable Secret.
  It keeps the copy it fetched for as long as any pod on the node names
  the Secret, running or finished, and gives that copy to every new pod
  there. A pod started on such a node after the rotation gets the old
  value, while pods on other nodes get the new one. A rolling restart is
  not enough, and neither is a `Recreate` Deployment: its new pod can
  start before the kubelet has let go of the old one. Scale the
  workloads to 0, delete finished Job pods, and wait for the pods to be
  deleted.
- **Pause Argo CD first.** Self-heal puts a scaled-down workload back at
  once. Turn automation off on the root, `argocd-apps`, so it does not
  restore the next one, and then on the component's `Application`; a
  sync of `argocd-apps` turns both back on.
- **Delete the Secret, then the `ExternalSecret`.** Deleting the Secret
  alone writes nothing: with `Orphan` and `CreatedOnce`, an
  `ExternalSecret` that has synced never writes again. The
  `ExternalSecret` Argo CD re-creates (or `kubectl apply` does) has not
  synced, and writes a new Secret at once.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
for a in argocd-apps <app>; do
  kubectl -n argocd patch application $a --type merge -p '{"spec":{"syncPolicy":{"automated":null}}}'
done
kubectl -n <ns> scale deploy/<workload> --replicas=0
kubectl -n <ns> delete job --field-selector status.successful=1
kubectl -n <ns> wait --for=delete pod -l <workload's selector> --timeout=5m
kubectl get pods -A -o json | jq -r --arg s <name> '.items[] | select(
  ([.spec.containers[], .spec.initContainers[]? | (.env[]?.valueFrom.secretKeyRef.name,
    .envFrom[]?.secretRef.name)] + [.spec.volumes[]?.secret.secretName]) | index($s)) |
  "\(.metadata.namespace)/\(.metadata.name)"'   # nothing, in <ns>
kubectl -n <ns> delete secret <name>
kubectl -n <ns> delete externalsecret <name>
argocd app sync argocd-apps   # automation back on; <app> then syncs: a new ExternalSecret, and replicas back
```

Check the mechanism with a throwaway generated secret, rendered from the
definition:

```sh
cue export ./components --out text -e 'yaml.MarshalStream([for K, V in (#GeneratedSecret &
  {name: "eso-test", namespace: "eso-test"}).resources for R in V {R}])' > es.yaml
```

Then:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n external-secrets get pods -o wide     # controller and webhook, on workers
kubectl -n external-secrets get secrets          # external-secrets-webhook only
kubectl create ns eso-test
kubectl apply --server-side -f es.yaml
kubectl -n eso-test wait --for=condition=Ready externalsecret/eso-test
kubectl -n eso-test get secret eso-test -o jsonpath='{.immutable} {.metadata.ownerReferences}{"\n"}'   # true, no owner
kubectl -n eso-test get secret eso-test -o jsonpath='{.data.password}' | sha256sum
kubectl -n eso-test delete externalsecret eso-test
kubectl apply --server-side -f es.yaml           # Ready, SecretSynced; the same sha256sum
kubectl -n eso-test delete externalsecret,password --all
kubectl delete ns eso-test                       # the Secret, orphaned on purpose, goes with it
```

Check a health result with Argo CD's own Lua, from the server's Pod:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
P=$(kubectl -n argocd get pod -l app.kubernetes.io/name=argocd-server -o name)
kubectl -n eso-test get externalsecret eso-test -o yaml |
  kubectl -n argocd exec -i $P -- sh -c 'cat > /tmp/es.yaml'
kubectl -n argocd exec $P -- argocd admin settings resource-overrides health /tmp/es.yaml \
  --load-cluster-settings --namespace argocd                       # STATUS: Healthy
```

### RustFS

`rustfs` is the base's one S3 store: RustFS 1.0.4 from the `rustfs` chart
1.0.4 (https://charts.rustfs.com), in standalone mode, a Deployment of one
pod and one 50Gi claim on `ceph-rbd`, so the store follows its pod to any
worker. The image is pinned by tag. The S3 API is the ClusterIP Service
`rustfs-svc.rustfs.svc:9000`, path-style, region `us-east-1`; the console
listens on 9001 in the cluster only. No route reaches either from outside.
The claim carries `Prune=false,Delete=false`: `ceph-rbd` reclaims with
`Delete`, so pruning it would drop every bucket. Logs go to stdout, not to
a second volume, and RustFS's check for a newer release is off. RustFS
logs that its storage class has no parity, which is so for one drive: the
redundancy is Ceph's.

`rustfs` is in the mesh (`istio.io/dataplane-mode=ambient`), like `hello`:
a client in the mesh reaches it over HBONE, and one outside, such as
Substrate's `ate-system`, in plaintext through ztunnel.

Every key is generated in the cluster with `#GeneratedSecret` (Generated
secrets, above), each a `Password` generator with two `secretKeys`, 32
letters and digits each:

- `rustfs-root`, keys `RUSTFS_ACCESS_KEY` and `RUSTFS_SECRET_KEY`, the root
  user. The chart passes the Secret whole to RustFS (`secret.existingSecret`).
- `rustfs-substrate` and `rustfs-quay`, keys `access-key` and `secret-key`,
  one per consumer. The access key is the user's name in RustFS. `substrate`
  is a consumer only on a cluster that names it.
- `rustfs-substrate-assets`, the same two keys, on a cluster that runs
  Substrate's microVM class (The microVM class, under Substrate, below): the
  consumer of the bucket `substrate-assets`, whose key only the operator
  uses, to stage the class's files from outside the cluster. Nothing in the
  cluster copies it.

Job `rustfs-register` registers them with RustFS's own client, `rc`
(`rustfs/rc`), whose `admin` commands speak RustFS's IAM API. For each
consumer it creates the bucket, writes a policy of the same name, adds
the user with the Secret's keys (which resets the secret key of a user
that exists), attaches the policy, and removes any other user holding the
policy. The policy allows listing the bucket, its location and its
multipart uploads, and reading, writing and deleting its objects,
multipart included, and nothing else: a consumer cannot set the bucket's
policy, open it to anonymous access, or delete it. On a cluster that runs
the microVM class, it then lets the `substrate` user read
`substrate-assets`, since atelet fetches the class's files with
`rustfs-substrate`: policy `substrate-assets-read`, which allows listing the
bucket and its location and reading its objects, attached to group
`substrate-assets-readers`, whose one member is that user. The grant is on a
group because `rc admin policy attach` replaces a user's policies with the
ones it names, so the user's own registration would drop it; a rotated key's
user leaves the group when it is removed, and the Job removes any other
member. The Job mints nothing,
and every step converges. It is an Argo CD `PostSync` hook, so every sync
of `rustfs` creates it once RustFS is `Healthy`; on a rebuilt cluster,
whose keys are new, it makes users that match. Its delete policy is
`BeforeHookCreation,HookSucceeded`: it is deleted, with its pod, as soon
as it succeeds, so no finished pod keeps a node's copy of the Secrets
alive (below). A failed Job stays, for its logs, until the next sync. The consumers' copies, in their own namespaces, come
from the per-namespace stores, not from here.

To rotate a consumer's key, rotate its Secret as above; the example is
`rustfs-substrate`, which a cluster has if it names `substrate`, and
`rustfs-quay` works the same way. Only the Job's
pods name it, and they are gone once it succeeds, so there is nothing to
scale down or pause: check that no pod names it, rotate, and sync
`rustfs` (`argocd app sync rustfs`). The Job adds the new user and
removes the old one, whose access key no longer matches, so the old key
stops working at once; then rotate the consumer's copy.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n rustfs get pods                      # rustfs only; no rustfs-register
kubectl -n rustfs delete secret rustfs-substrate
kubectl -n rustfs delete externalsecret rustfs-substrate
argocd app sync rustfs
```

To rotate the root, follow the whole procedure above for `rustfs-root`,
with the `rustfs` Application and `deploy/rustfs` scaled to 0. IAM and
the buckets live on the volume, not in the root's keys, so the users
survive it. Afterwards the pod's keys match the Secret's:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
for k in RUSTFS_ACCESS_KEY RUSTFS_SECRET_KEY; do
  [ "$(kubectl -n rustfs get secret rustfs-root -o jsonpath="{.data.$k}" | base64 -d)" = \
    "$(kubectl -n rustfs exec deploy/rustfs -c rustfs -- printenv $k)" ] && echo "$k matches"
done
```

Check the store, the Job and the policies, with a pod holding the
consumers' keys. On a cluster that does not name `substrate`, use `rustfs-quay`
and the bucket `quay`, with no second bucket to be denied:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n rustfs get pods,pvc          # rustfs Running; rustfs-data Bound on ceph-rbd
kubectl -n rustfs get secret -o custom-columns='NAME:.metadata.name,IMMUTABLE:.immutable,OWNER:.metadata.ownerReferences'
kubectl -n rustfs run s3-test --image=docker.io/rustfs/rc:v0.1.36 --restart=Never \
  --overrides='{"spec":{"containers":[{"name":"s3-test","image":"docker.io/rustfs/rc:v0.1.36",
    "command":["sleep","3600"],"env":[
      {"name":"AK","valueFrom":{"secretKeyRef":{"name":"rustfs-substrate","key":"access-key"}}},
      {"name":"SK","valueFrom":{"secretKeyRef":{"name":"rustfs-substrate","key":"secret-key"}}},
      {"name":"RC_HOST_s","value":"http://$(AK):$(SK)@rustfs-svc.rustfs.svc:9000"}]}]}}'
kubectl -n rustfs wait --for=condition=Ready pod/s3-test
kubectl -n rustfs exec s3-test -- sh -c 'echo hi > /tmp/x &&
  rc cp /tmp/x s/substrate/x && rc cat s/substrate/x && rc rm s/substrate/x
  rc ls s/quay/; rc anonymous set public s/substrate'   # hi, then AccessDenied twice
kubectl -n rustfs delete pod s3-test     # it names rustfs-substrate, so it must not outlive the check
```

### Keycloak

Keycloak is the platform's one identity provider (interview Q11), at
`https://keycloak.treasury.bank.internal`, which is also the issuer every token
carries: `https://keycloak.treasury.bank.internal/realms/<realm>`. Pods and the
laptop resolve the name alike, to the gateway, so a client in the cluster
calls the same URL a browser does. This is the server and its database; the
realm `default` is `keycloak-realm`'s (The realm, below), and the master realm
holds only the admin.

Two components, so Argo CD applies the CRDs before the resource that uses
them:

- `keycloak-operator` is the Keycloak Operator 26.8.2 from the release's
  manifests, `kubernetes/` at tag 26.8.2 of
  https://github.com/keycloak/keycloak-k8s-resources, vendored unmodified
  in `components/keycloak-operator/vendor/<version>/` and rendered with
  `#FileArtifact`, which gives the namespace-less manifests the namespace as
  `kubectl apply -n keycloak` would. It holds all four CRDs, `Keycloak`,
  `KeycloakRealmImport`, `KeycloakOIDCClient` and `KeycloakSAMLClient`: the
  operator starts a controller for each, and one without its CRD stops it.
  The CRDs carry `Prune=false,Delete=false`, since deleting one deletes
  every resource of its kind. The operator watches its own namespace only,
  registers no admission webhook, and gets a restricted security context
  the release leaves out, and its image and the server's by digest
  (`Keycloak.images`), where the release has tags. This component renders
  the namespace, `keycloak`,
  in the mesh (`istio.io/dataplane-mode=ambient`).
- `keycloak` is the `Keycloak` resource, its database, its credentials and
  its route. The operator runs the server as StatefulSet `keycloak`, one
  pod, with the `quay.io/keycloak/keycloak` image at the operator's own
  version: the resource names no image, so the two move together. With a
  database set it runs `start`, the production mode. The server listens on
  plain HTTP, 8080, behind the gateway, with its full URL set
  (`hostname.hostname`) and the gateway's `X-Forwarded` headers trusted
  (`proxy.headers: xforwarded`). From outside the cluster only the gateway
  reaches the server, but a pod can call `keycloak-service:8080` directly
  and forge `X-Forwarded-For`, which affects only the client address
  Keycloak logs, since the hostname is fixed. The operator's own Ingress
  is off, and
  `HTTPRoute` `keycloak` sends `keycloak.treasury.bank.internal` to Service
  `keycloak-service:8080`. Health is on the management port, 9000, which
  the kubelet probes from 169.254.7.127, admitted by `cilium-resources`'
  policy. The server's truststore adds the private root, from the
  `private-ca` ConfigMap trust-manager keeps in the namespace (the CR's
  `truststores` takes a ConfigMap), beside the image's public roots, so an
  outbound call to a `bank.internal` name, such as an identity broker's
  discovery through the gateway, verifies.

The database is CloudNativePG `Cluster` `keycloak-db`: one instance, a 10Gi
`ceph-rbd` volume, PostgreSQL 18.6 pinned by image
(`ghcr.io/cloudnative-pg/postgresql:18.6-system-trixie`, CloudNativePG
1.30.1's default, stated), and a bootstrap `initdb` creating database
`keycloak` owned by `keycloak`. Keycloak connects as the owner to
`keycloak-db-rw`; the superuser stays disabled. Nothing stands in the way
of a `backup` stanza later. The `Cluster` carries `Prune=false,Delete=false`:
it owns its volume, which `ceph-rbd` reclaims with `Delete`, so pruning it
would drop every realm. It sets `enablePDB: false`: with one instance,
CloudNativePG's `keycloak-db-primary` budget allows no disruption, and a
drain or upgrade of the node holding the database would hang forever.
One instance means downtime on a drain anyway; a hang is worse. The database's pods are in the mesh too, so
Keycloak reaches PostgreSQL over HBONE.

The operator puts a `NetworkPolicy`, `keycloak-network-policy`, on the
server's pods, admitting 8080, 9000 and JGroups' ports alone. In the mesh,
ztunnel delivers a meshed client's connection, the gateway's included, to
the pod on 15008, HBONE, so that policy alone would drop every request
through the gateway; the CRD can narrow the policy's sources but not add a
port. `NetworkPolicy` `keycloak-allow-hbone` admits 15008 to the same pods
beside it. Should a meshed client get `Connection reset` from Keycloak while
the pod is Ready, check that it exists. Since 15008 is open to any source,
a meshed pod reaches every port in the Keycloak pod through ztunnel, so the
operator's per-port policy constrains only clients outside the mesh; an
Istio `AuthorizationPolicy` would be the control for meshed ones.

Both credentials are generated in the cluster with `#GeneratedSecret`
(Generated secrets, above), with a fixed username, so each is a
`kubernetes.io/basic-auth` Secret with `username` and `password`:

- `keycloak-admin`, username `admin`, the master realm's admin. The operator
  gives it to the server, which creates the user in the master realm on its
  first start, against an empty database. Keycloak marks a bootstrap admin
  temporary and says so in the admin console; the mark changes nothing else.
  After the first start the server ignores the Secret, so CronJob
  `keycloak-admin` keeps the two in step: each hour it logs in as `admin`
  with the Secret's password, and when that fails it makes a temporary admin
  with `kc.sh bootstrap-admin`, creates or enables `admin`, gives it the
  `admin` role, sets its password to the Secret's and deletes the temporary
  admin. The Secret is therefore always the credential, after a rebuild, a
  restored database or a password set by hand.
- `keycloak-db`, username `keycloak`, the database's owner, which `initdb`
  creates and Keycloak connects as.

Read the admin's credential, to log in at
`https://keycloak.$domain/admin/`:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n keycloak get secret keycloak-admin -o json | jq '.data | map_values(@base64d)'
```

Both are immutable and written once, so rotating either follows the
procedure in Generated secrets, with the `keycloak` Application paused. The
operator owns StatefulSet `keycloak` and puts back any change to it, so
stop the server by setting the `Keycloak` resource's `spec.instances` to 0,
not by scaling the StatefulSet; the sync that turns automation back on sets
it to 1 again. Each Secret then needs one more thing:

- `keycloak-db`: nothing more by hand. CloudNativePG's instance manager
  reads the `initdb` Secret through the API, not a mount, and sets the
  owner's password in PostgreSQL to the new one when the Secret changes, so
  the database needs no restart; Keycloak, stopped, starts with the new one.
- `keycloak-admin`: delete the Secret and let the `ExternalSecret` make a
  new one, then run the CronJob at once, which sets the admin's password to
  the new Secret's:
  `kubectl -n keycloak create job --from=cronjob/keycloak-admin keycloak-admin-now`.

The `keycloak-db` rotation has not been exercised on a cluster yet. The
CronJob's recovery was exercised on treasury on 2026-12-13: with the admin's
password set to another value, one run made the Secret's log in again.

Check the server, the route and the admin, from the claude VM and from a
pod, without printing a credential:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n keycloak get cluster,keycloak,pods,pvc   # healthy, Ready, keycloak-db-1 Bound on ceph-rbd
kubectl -n keycloak get pod keycloak-0 -o jsonpath='{.spec.containers[0].args}'   # ends in start
kubectl -n keycloak get secret keycloak-admin keycloak-db \
  -o custom-columns='NAME:.metadata.name,TYPE:.type,IMMUTABLE:.immutable,OWNER:.metadata.ownerReferences'
kubectl -n keycloak get configmap private-ca -o jsonpath='{.data.ca\.crt}' > root.pem
curl -s --cacert root.pem https://keycloak.$domain/realms/master/.well-known/openid-configuration |
  jq -r .issuer                                     # https://keycloak.$domain/realms/master
u=$(kubectl -n keycloak get secret keycloak-admin -o jsonpath='{.data.username}' | base64 -d)
p=$(kubectl -n keycloak get secret keycloak-admin -o jsonpath='{.data.password}' | base64 -d)
curl -s --cacert root.pem https://keycloak.$domain/realms/master/protocol/openid-connect/token \
  -d grant_type=password -d client_id=admin-cli --data-urlencode "username=$u" \
  --data-urlencode "password=$p" | jq 'has("access_token")'   # true
unset u p
```

### The realm

The platform's realm is `default`, issuer
`https://keycloak.treasury.bank.internal/realms/default`. It is not part of
the brand: every distribution names its realm `default`, and the issuer's
host tells them apart (ADR 0002). holos-controller 0.24.1, the platform
controller, has no kind for a realm, a client scope or a protocol mapper, nor a
field for the device grant, so the realm comes in two halves (interview Q50):

- A `KeycloakRealmImport`, `default` in `keycloak`, creates the realm with
  what the controller cannot reconcile:
  - the `groups` client scope, whose `oidc-group-membership-mapper` writes
    each user's groups by full path (`/platform/owners`) into the claim
    `groups` of the ID token, the access token and userinfo (Q6). It is a
    realm default default scope, so every client gets it, the controller's
    included. An import that lists any client scope gets none of Keycloak's
    built-in ones, so those are listed too, as the master realm of a fresh
    26.8.2 has them (`components/keycloak-realm/client-scopes.json`).
  - the public client `kubectl`, with the device grant, and the standard
    flow for kubelogin's loopback redirects. PKCE is not required on it:
    Keycloak 26.8.1 then demands a `code_challenge` on the device grant too,
    which not every device-flow client sends.
  - the public client `argocd`, with PKCE S256 required (Q51), redirects
    `/auth/callback` and `/pkce/verify` on
    `https://argocd.treasury.bank.internal` and
    `http://localhost:8085/auth/callback` for the CLI.
  - the confidential client `svc-seabank-controller`, named
    `seabank-controller`, client credentials only, whose service account holds the `realm-management` roles
    `manage-clients`, `manage-realm`, `manage-users`, `query-clients` and
    `query-groups`. `manage-realm` is for a `Group`'s `custodians`
    (Custodians, below), whose policies Keycloak lets only that role write.
    Keycloak 26.8.2 asks two more things of a client like this one (The
    Admin API since 26.8.2, below): `kc-admin-api` among its default scopes,
    and the realm attribute
    `allowedProtocolMapperTypesForClientAdministrators` naming the mapper
    the controller writes, which `manage-realm` no longer needs but a realm
    imported before it still does.
  - fine-grained admin permissions, version 2: `adminPermissionsEnabled`,
    which makes the system client `admin-permissions` that custodians are
    written on. Keycloak 26.8.2 enables the server feature,
    `ADMIN_FINE_GRAINED_AUTHZ_V2`, by default; the realm turns it on. On its
    own it grants nobody anything.
  - one user, the client's service account, `service-account-svc-seabank-controller`,
    which is how Keycloak's import format grants the client those roles, and
    no other: the controller has no kind for a client's service-account
    roles, so this entry stays in the import. Nobody signs in as it and it
    has no password. Every other user is a `User`, below.
- the platform controller's resources, in `keycloak` beside the import: the
  `Instance` `default`, the `Group` `platform-owners` at path
  `platform/owners`, the `GroupMembership` `platform-owners` putting the
  site's owners, `jeff@bank.internal`, in it, and a `User` for each of the
  site's owners (`#Site.owners`, `clusters.cue`, read as `Keycloak.users`), in
  the garage `jeff`, for each person of the people collection the cluster has
  by their own selector (People, below), and, where the cluster runs Quay, for
  the service user `svc-quay-controller`, `svc-quay-controller@<emailDomain>`,
  so `svc-quay-controller@bank.internal`, Quay's superuser, which
  `cmd/quay-bootstrap` logs in to Quay as (Quay, below). Each `User` sets its
  first and last name, so Keycloak never interposes its `VERIFY_PROFILE`
  form, and its password from its generated Secret, `passwordSecretRef`
  (below); the controller verifies the email, and Keycloak gives a user made
  through the admin API the realm's default role, `default-roles-default`,
  whose `offline_access` the Secrets Manager's login asks for. Each is
  `adopt: true`, so a realm that has the user already, from an import that
  once listed it, keeps it and its new resource takes it over, and
  `deletionPolicy: Orphan`, so removing one leaves the realm's user. The
  controller finds a member of the group by email among the realm's users,
  which the `User`s make. All of these are in the `Instance`'s namespace, so
  there is no `ReferenceGrant`. The controller creates the parent group
  `/platform`, which it does not own.

**The user profile.** Group membership by email trusts the email: the
controller puts in a group whatever realm user holds an email its
`GroupMembership` lists, the site owners' in `/platform/owners` and every
claim's members in its roles' groups alike. Keycloak's default user profile
lets a user edit their own email, from the account console, its REST API
(`POST /realms/default/account/`) or the update-profile form, so a user who
set theirs to an email no realm user held, such as a site owner's before
their `User` made them, was put in that group at the controller's next retry,
within 30 seconds: on marina on 2026-12-03 a throwaway user did so with a
`kubectl` token and joined a throwaway group. So the realm's profile,
`components/keycloak-realm/user-profile.json`, is Keycloak 26.8.2's default
with `username` and `email` editable by an administrator alone; Keycloak
answers a user's edit of either with 400, `error-user-attribute-read-only`,
and the form shows the field read-only. The controller sets both through the
admin API, as before. Attributes the profile does not declare stay off, so a
user sets none, `holos.run/owner-uid` among them. The import gives a new
realm the profile, as a realm export holds it, and the `PostSync` Job
`realm-user-profile` puts the same file, from its ConfigMap, on the realm
after every sync of `keycloak-realm`, with `svc-seabank-controller`'s login,
whose `manage-realm` writes it: the import is one-shot, so this is how a
running realm gets it, and a profile changed in the admin console goes back
at the next sync. Its curl reaches Keycloak through the gateway at the
address `getent` gives for Keycloak's host, with `--resolve`, and verifies the
certificate against the private root, since curl alone would send tidepool's
`keycloak.tidepool.localhost` to the pod's own loopback (Names and trust on
tidepool, above). A failure logs Keycloak's status and response body, with
any token removed; the token reaches curl from a file in the Job's
`emptyDir`, not its arguments. Change the file to change the profile; holos/rendertest's
`TestRealmUserProfile` checks the lock. To see it on a cluster, with the
master admin's `u` and `p` (Keycloak, above):

```sh
t=$(curl -s --cacert root.pem https://keycloak.$domain/realms/master/protocol/openid-connect/token \
  -d grant_type=password -d client_id=admin-cli --data-urlencode "username=$u" --data-urlencode "password=$p" | jq -r .access_token)
curl -s --cacert root.pem -H "Authorization: Bearer $t" https://keycloak.$domain/admin/realms/default/users/profile |
  jq -c '.attributes[] | select(.name == "username" or .name == "email") | {name, edit: .permissions.edit}'
  # {"name":"username","edit":["admin"]}
  # {"name":"email","edit":["admin"]}
```

Two components. `seabank-controller`, from `components/holos-controller`,
is the manager, holos-controller from `holos-run/controller` at tag
`v0.24.1`: all eight CRDs (`keycloak.holos.run`,
`quay.holos.run`, `security.holos.run`; the manager starts a controller for
every kind) with `Prune=false,Delete=false`, its RBAC and its Deployment,
vendored unmodified in `components/holos-controller/vendor/<version>/`, with the
image set to `ghcr.io/holos-run/holos-controller:v0.24.1`
pinned by digest. From 0.25.0, which marina pins, the release has a ninth
CRD, `substrate.holos.run`'s `Atespace`, and on a cluster whose claims get an
atespace the manager runs its reconciler for `ate-system` (Checking a
project, The Atespace beside the hook Job). The release names its namespace
`holos-controller` and its
objects `holos-controller-<suffix>`; the component's Kustomize patches give
them the distribution's names, namespace `seabank-controller`,
`Deployment` and `ServiceAccount` `seabank-controller-manager` and so
on, and the vendored files stay as released. Since 0.24.0 its ClusterRole
can get, list, watch, create, update and delete Secrets in every namespace, for
the push credential an `Organization`'s `robot` delivers to another namespace:
RBAC cannot narrow that to the namespaces a ReferenceGrant allows, so the gates
are in the controller, a grant naming the Secret and the
`quay.holos.run/robot-owner` annotation it checks before any update or delete,
and its Secret cache holds only Secrets labelled
`quay.holos.run/robot-secret=true`, stripped of their data. It registers no webhook. It mounts the namespace's
`private-ca` ConfigMap at `/etc/ssl/private-ca` and adds it to Go's system
trust with `SSL_CERT_DIR=/etc/ssl/certs:/etc/ssl/private-ca`, as
argocd-server does, so the Quay resources need no `caBundle` (Quay, below).
`keycloak-realm`, after it, is
everything above plus the credential, so the CRDs are established before
Argo CD applies the resources.

The realm's secrets are generated in `keycloak` (Generated secrets, above),
once per cluster, so none is in git and a rebuilt cluster has new ones:
`svc-seabank-controller`, username the client ID, password the client's
secret; `seabank-user-<username>`, a `kubernetes.io/basic-auth` login for
each person who signs in with a password, the site's owners, the people the
cluster has and every member of every claim it takes (`Projects.accounts`,
`components/project.cue`), in the garage `seabank-user-jeff`; and
`svc-quay-controller`, username `svc-quay-controller`, where the cluster runs
Quay. The import's `spec.placeholders` hands the client's secret alone to the
import Job as an environment variable, which Keycloak puts in place of
`${SVC_CONTROLLER_CLIENT_SECRET}`, since the import's placeholders read
Secrets in the import's own namespace; every password is a `User`'s
`passwordSecretRef`. The controller sets the password when it makes or adopts
the user, and again whenever the Secret's value changes, as on a rebuild. A
password the person changes in Keycloak lasts only until one of those: the
Secret changes, or a new `User` adopts them, as when a second claim names
them, their selector comes or goes, or their claim is renamed, since adopting
sets the Secret's value again. It does not watch Secrets, so a change reaches
Keycloak at the `User`'s next resync, within the hour. A `User` in a claim's namespace reads its member's Secret in `keycloak`
through the claim's `ReferenceGrant`, which names the Secret: the controller
counts a grant toward a password only if it names the Secret, since one with
no name would reach every Secret in `keycloak`, `keycloak-admin`'s among them.
Keycloak's password policy applies to every password set this way; the realm
sets none, and a password it refused would leave the `User` `Ready=False`
with reason `PasswordRejected`. A person who names an upstream identity
provider in the people collection gets no password: their `User` sets
`identityProviderLink` instead (People, below).

To read a person's password back, on the cluster, for the browser or the
admin console:

```sh
kubectl -n keycloak get secret seabank-user-<user> -o jsonpath='{.data.password}' | base64 -d
```

A rebuild changes it, as it does every generated Secret.

The controller reads its credential from its own namespace, from the
downward API's `POD_NAMESPACE`, whatever the `Instance`'s namespace. An
`ExternalSecret` there, `seabank-controller-keycloak-creds`, copies
`svc-seabank-controller` into the keys the controller reads, `clientId` and
`clientSecret`, through `SecretStore` `keycloak`, External Secrets'
`kubernetes` provider, which authenticates as ServiceAccount
`keycloak-secret-reader` and may `get` that one Secret in `keycloak`: a
per-namespace store, `#ScopedSecretStore` (Secrets Manager, below), with
`source: "keycloak"`. The
value is generated once, in one place; the copy is not immutable and follows
its source hourly, or at once with
`kubectl -n seabank-controller annotate externalsecret seabank-controller-keycloak-creds force-sync=$(date +%s) --overwrite`.

The `Instance` names `https://keycloak.treasury.bank.internal`, through the
gateway, whose certificate is the private CA's. The root is minted in the
cluster, so it is not rendered (Q52): the `PostSync` Job `instance-cabundle`, in
`keycloak`, base64-encodes `ca.crt` of the namespace's `private-ca`
ConfigMap into the `Instance`'s `spec.caBundle` with a merge patch, as field
manager `instance-cabundle`, after every sync of `keycloak-realm`. Its Role
may `get` and `patch` that one `Instance`. Argo CD's server-side apply does
not own the field and leaves it, and the `Application` ignores it. Until the
Job has run, as on the first sync, the `Instance` and everything naming it
report `x509: certificate signed by unknown authority`. To run it by hand,
`argocd app sync keycloak-realm`, or apply
`deploy/clusters/<cluster>/components/keycloak-realm/job-instance-cabundle.yaml`
and delete the Job once it completes.

**The import is one-shot.** The operator runs the import as Job `default`
with `--override false`, from the server's image straight into the
database; a realm that exists is left as it is, and the `KeycloakRealmImport`
reports `Done`. So a change to the realm in `keycloak-realm.cue` renders and
syncs, but changes nothing in Keycloak. To apply one, re-import, which
drops the realm: every session, the users' passwords other than the
imported ones, and every client and group the controller made, until it
makes them again. With automation paused on `keycloak-realm` (and on the
root, `argocd-apps`, which would turn it back on):

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# 1. Let the controller remove what it made: its finalizers delete the
#    groups, memberships and clients in Keycloak. Deleting the realm first
#    would leave its resources reporting errors with finalizers stuck.
kubectl -n keycloak delete groupmembership,group,users.keycloak.holos.run --all     # and any Client or User in other namespaces
# 2. The import, then the realm, with the master admin's token.
kubectl -n keycloak delete keycloakrealmimport default
t=$(curl -s --cacert root.pem https://keycloak.$domain/realms/master/protocol/openid-connect/token \
  -d grant_type=password -d client_id=admin-cli --data-urlencode "username=$u" --data-urlencode "password=$p" | jq -r .access_token)
curl -s --cacert root.pem -X DELETE -H "Authorization: Bearer $t" https://keycloak.$domain/admin/realms/default -w '%{http_code}\n'  # 204
# 3. Turn automation back on; the sync re-creates the import, the groups,
#    the memberships and the people's users, and its PostSync Job runs again.
```

`u` and `p` are the master admin's, as in the check under Keycloak, above.
The generated Secrets are kept, so the controller's credential and everyone's
password survive a re-import: the `User`s make the users again, each with the
password in its Secret. This procedure was run once on treasury. The import
Job's completed pod names the controller's Secret, so rotating it (Generated
secrets, above) needs that pod gone first, and a re-import after, since the
realm holds the value it was imported with. A person's password is rotated by
rotating their Secret alone: no pod names it, and their `User` sets the new
one at its next resync.

**Custodians.** A `Group` may name custodian groups in `spec.custodians`,
whose members then manage its membership and nothing else
(holos-run/controller #54). For each such group the controller writes, on the
`admin-permissions` client, the policy `holos:custodians:<path>` and the
permission `holos:membership:<path>` (`manage-membership` on that group), and,
across all of them, the policy `holos:custodian-directory` with the
permissions `holos:custodian-groups` (`view` on each delegated group) and
`holos:custodian-users` (`view` and `manage-group-membership` on all users).
A custodian can open the groups that name them, add and remove users, and
read every user's full record in the realm (FGAP `view` on all users); never
change or delete a user (`view-members` and `manage-members` are never
granted). Without `adminPermissionsEnabled` such a `Group` is
`Ready=False`, "the "admin-permissions" client is not present; FGAP v2 must be
enabled to configure custodians", and without `manage-realm` its writes get
403. No `Group` rendered here names a custodian yet.

A custodian reaches a delegated group by ID, `GET /groups/{id}`, or by path,
`GET /group-by-path/...`, and not by search: `GET /groups`,
`GET /groups?search=...`, `/groups/count` and a parent's `/children` answer
403. In Keycloak 26.8.2 with FGAP v2, listing and searching groups takes the
`realm-management` client role `query-groups` as well, and with
`adminPermissionsEnabled` only a realm admin (`realm-management`
`realm-admin`, or the master realm's `admin`) may map any `realm-management`
role (`RolePermissionsV2.canMapRealmAdminRole`). The controller is
deliberately not given `realm-admin`, so its role mapping of `query-groups`
onto a custodian group answers 403, and search is not offered.

`manage-realm` amounts to `realm-admin` of the realm `default`, so what it
adds is worth saying plainly. Before it, `manage-users` and `manage-clients` already let the
credential set any user's password, put anyone in `/platform/owners` (Argo CD
admin) and make clients, so it could already take over every login the realm
serves. `manage-realm` adds the realm's own settings: its login, token and
session settings, brute-force detection and password policy, authentication
flows and required actions, user federation, realm roles
and their composites, the realm's keys (a key provider it adds signs tokens
every client trusts), and the fine-grained permissions themselves, which can
hand any user, the controller's own included, any admin scope, such as
`impersonate` on every user. It also reaches every other role:
`POST /admin/realms/default/partialImport` checks only `manage-realm`, and
importing a user with `realm-management` `realm-admin` succeeds with the
controller's exact roles. The role-mapping endpoints refuse to map an admin
role the caller does not hold, and with FGAP v2 on refuse to map any admin
role unless the caller is a realm admin; partialImport does not ask, so no
role in `default` is out of its reach.

It is still the narrowest role that works: in 26.8.2 the `admin-permissions`
client's authorization endpoints take only `manage-realm` to write, and
`view-realm` or `manage-realm` to read; `manage-authorization` gets 403. The
real limits are two:

- the realm boundary: it is `realm-management` of `default` alone, so it
  reaches neither `master`, whose admin is `keycloak-admin`, nor another
  realm;
- who can read its Secret. `svc-seabank-controller` is generated in
  `keycloak` and copied only to `seabank-controller-keycloak-creds` in
  `seabank-controller`, through a store whose ServiceAccount may `get` that
  one Secret. Whoever can read Secrets in either namespace, or cluster-wide,
  holds the realm: cluster admins, External Secrets' controller, and the
  controller itself, whose ClusterRole can get, list and watch Secrets in
  every namespace (above).

A realm imported without `adminPermissionsEnabled` and `manage-realm`, as
every realm was before both were added (marina's, treasury's and
cartography's), gets them by hand, once, since the import is one-shot. Run
this with the master admin's `u` and `p`, as above; it is safe to run again.
A realm's `PUT` with only the one field leaves the rest as they are,
attributes included, except the device grant's code lifespan and polling
interval, which Keycloak resets to their defaults, 600 and 5 seconds, when the
body leaves them out. The import sets neither, so they are the defaults
already and nothing else changes today:

```sh
t=$(curl -s --cacert root.pem https://keycloak.$domain/realms/master/protocol/openid-connect/token \
  -d grant_type=password -d client_id=admin-cli --data-urlencode "username=$u" --data-urlencode "password=$p" | jq -r .access_token)
a=https://keycloak.$domain/admin/realms/default
curl -s --cacert root.pem -X PUT -H "Authorization: Bearer $t" -H 'Content-Type: application/json' "$a" \
  -d '{"adminPermissionsEnabled": true}' -w '%{http_code}\n'                     # 204
cid=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/clients?clientId=svc-seabank-controller" | jq -r '.[0].id')
sa=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/clients/$cid/service-account-user" | jq -r .id)
rm=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/clients?clientId=realm-management" | jq -r '.[0].id')
curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/clients/$rm/roles/manage-realm" | jq -c '[.]' |
  curl -s --cacert root.pem -X POST -H "Authorization: Bearer $t" -H 'Content-Type: application/json' \
  "$a/users/$sa/role-mappings/clients/$rm" -d @- -w '%{http_code}\n'                # 204
curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a" | jq -r '.adminPermissionsEnabled, .adminPermissionsClient.clientId'   # true, admin-permissions
curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/users/$sa/role-mappings/clients/$rm" | jq -r '.[].name' | sort
# manage-clients manage-realm manage-users query-clients query-groups
```

The controller's next token carries the role, within the realm's access token
lifespan (five minutes, Keycloak's default, which the import keeps), so a
`Group` with custodians that failed before is `Ready` at a later retry.

A person with two `User`s, one in each of two claims on the cluster, comes out
of a re-import with one of them `Ready=False`, reason `Conflict`, which the
controller does not retry: the first `User` to reconcile makes the user again,
and the second finds a user with an ID other than the one it recorded. Delete
the stuck one, and Argo CD makes it again with no status, so it adopts the user;
adopting sets the same password from the same Secret:

```sh
kubectl get users.keycloak.holos.run -A   # READY False, reason Conflict
kubectl -n <namespace> delete users.keycloak.holos.run <username>
```

`deletionPolicy: Orphan` leaves the realm's user as the resource goes.

**The Admin API since 26.8.2.** Two security fixes in 26.8.2 change what the
controller's client needs, and the import carries both, so a realm imported
from 26.8.2 on has them:

- The Admin REST API refuses a token without the built-in `kc-admin-api`
  scope, and the audience it adds, with 401 (CVE-2026-19688). The migration
  creates the scope in every realm but gives it only to `admin-cli` and
  `security-admin-console`, so the master admin's calls in this README keep
  working and the controller's stop: each `keycloak.holos.run` resource
  reports the 401 at its next reconcile, and until then still reads Ready,
  so Ready alone does not show the realm is fixed. No realm default carries
  the scope, so `kubectl`'s and
  every other client's tokens do not get that audience.
- Only `manage-realm` may write a protocol mapper, unless the realm's
  `allowedProtocolMapperTypesForClientAdministrators` lists its type. The
  controller makes one `oidc-usermodel-client-role-mapper` on every `Client`
  it reconciles, before it delivers the client's secret. One that has the
  mapper is left alone, so a running Client does not notice, but a new one
  gets 403 and never its secret.

A realm imported before 26.8.2 needs both by hand, once, since the import is
one-shot: the operator does not run its Job again for the new render. Run
this after the server has started on 26.8.2, on each cluster; until then the
controller cannot write, and logins are unaffected. `u` and `p` as above,
with the restart's rollout finished before the check is read:

```sh
t=$(curl -s --cacert root.pem https://keycloak.$domain/realms/master/protocol/openid-connect/token \
  -d grant_type=password -d client_id=admin-cli --data-urlencode "username=$u" --data-urlencode "password=$p" | jq -r .access_token)
a=https://keycloak.$domain/admin/realms/default
sid=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/client-scopes" | jq -r '.[] | select(.name=="kc-admin-api").id')
cid=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/clients?clientId=svc-seabank-controller" | jq -r '.[0].id')
curl -s --cacert root.pem -X PUT -H "Authorization: Bearer $t" "$a/clients/$cid/default-client-scopes/$sid" -w '%{http_code}\n'  # 204
# A realm's PUT replaces its attributes, so the body keeps the ones it has.
curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a" |
  jq '{attributes: (.attributes + {allowedProtocolMapperTypesForClientAdministrators: "oidc-usermodel-client-role-mapper"})}' |
  curl -s --cacert root.pem -X PUT -H "Authorization: Bearer $t" -H 'Content-Type: application/json' "$a" -d @- -w '%{http_code}\n'  # 204
kubectl -n seabank-controller rollout restart deploy/seabank-controller-manager   # clears the failed reconciles' backoff
kubectl -n seabank-controller rollout status deploy/seabank-controller-manager
kubectl get clients.keycloak.holos.run,users.keycloak.holos.run,groups.keycloak.holos.run,groupmemberships.keycloak.holos.run -A   # READY True
curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a" | jq .attributes     # the mapper's type, beside the rest
```

jeff's password, to log in at
`https://keycloak.$domain/realms/default/account` or to Argo CD, or anyone
else's with their username in place of `jeff`:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n keycloak get secret seabank-user-jeff -o jsonpath='{.data.password}' | base64 -d
```

Check the realm, the controller and a token, without printing a secret
(`root.pem`, `u` and `p` as under Keycloak, above):

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
curl -s --cacert root.pem https://keycloak.$domain/realms/default/.well-known/openid-configuration |
  jq -r .issuer                                  # https://keycloak.$domain/realms/default
kubectl -n keycloak get keycloakrealmimport default \
  -o jsonpath='{.status.conditions[?(@.type=="Done")].status}'   # True
kubectl -n seabank-controller get deploy,externalsecret,secretstore   # 1/1, SecretSynced, Valid
kubectl -n keycloak get instance,group,groupmembership             # READY True
t=$(curl -s --cacert root.pem https://keycloak.$domain/realms/master/protocol/openid-connect/token \
  -d grant_type=password -d client_id=admin-cli --data-urlencode "username=$u" --data-urlencode "password=$p" | jq -r .access_token)
a=https://keycloak.$domain/admin/realms/default
uid=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/users?email=jeff@bank.internal&exact=true" | jq -r '.[0].id')
cid=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/clients?clientId=kubectl" | jq -r '.[0].id')
curl -s --cacert root.pem -H "Authorization: Bearer $t" \
  "$a/clients/$cid/evaluate-scopes/generate-example-id-token?userId=$uid&scope=openid" |
  jq -c '{aud, groups}'                          # {"aud":"kubectl","groups":["/platform/owners"]}
curl -s --cacert root.pem https://keycloak.$domain/realms/default/protocol/openid-connect/auth/device \
  -d client_id=kubectl -d scope=openid | jq 'has("device_code")'   # true
```

### holos-authenticator

`seabank-authenticator`, the platform authenticator from
`components/holos-authenticator`, puts the Kubernetes API at
`https://k8s.treasury.bank.internal` behind a Keycloak login (interview Q60 to
Q63): a person's kubeconfig carries the ID token kubelogin prints for the
`kubectl` client, and the API server sees the request as an impersonation of
them, `oidc:<username>` with their groups by full path, so Kubernetes RBAC
does the rest. `PlatformAuthenticator` (`components/holos-authenticator.cue`)
has the release, the names, built from the brand (namespace, `Deployment`,
`ServiceAccount` and `Service` `seabank-authenticator`), and the users and groups that may be impersonated.

**The names from 0.25.0.** Where a cluster pins holos-authenticator 0.25.0 or
later (`PlatformAuthenticator.oidcNames`), a person is `oidc:<email>` and a
group `oidc:<full path>`, both lowercased, such as `oidc:jeff@bank.internal`
and `oidc:/platform/owners`, and the token's `email_verified` must be true.
The `oidc:` prefix on groups keeps a realm group from ever naming a
Kubernetes group such as `system:masters`, and the `Backend` sets
`requirePrefix`, which holds the manager to that. `PlatformAuthenticator.#User`
and `#Group` make each name, and every binding, `GroupGrant`, impersonator
`ClusterRole`, admission policy and KRO definition the platform renders uses
them, so the bump to 0.25.0 renames every `kubectl` user and group once, in
the same render (Bumping to 0.25.0, below). Below, `oidc:<username>` and a
bare full path are the names before 0.25.0; read `oidc:<email>` and
`oidc:<full path>` on a cluster past it.
A kubeconfig needs no change: the token carries `email` and
`email_verified` without asking for a scope, since `email` is one of the
realm's default client scopes (`DefaultScopes`,
`components/keycloak-realm/keycloak-realm.cue`), which every client gets.

holos-authenticator 0.22.0, from `holos-run/authenticator`, is an Envoy external
authorization server, plaintext gRPC on 9000, and a controller of
`Backend` resources (`authenticator.holos.run/v1alpha1`) in its own
namespace. It is not a proxy: Envoy asks it about each request. A request
takes this path:

1. `ingress`'s `k8s` listener passes the connection through, on SNI, to the
   ClusterIP Service `k8s-istio` of the `Gateway` `seabank-authenticator/k8s`
   (`TLSRoute` `seabank-authenticator/k8s`).
2. That Gateway terminates TLS with the `Certificate` `k8s` from the
   `private-ca` ClusterIssuer.
3. The `CUSTOM` `AuthorizationPolicy` `k8s` sends every request to the
   extension provider `seabank-authenticator` (Istio, above). The manager
   refuses with 403 a request carrying any `Impersonate-*` header or
   `x-impersonate-groups`, and with 401 one with no bearer token or a token
   it cannot verify. A request for any other host gets 404 from the
   gateway, which has no route for it. It verifies the
   token as an ID token (ADR 0002): signature against the realm's JWKS,
   `iss`, `aud` holding `kubectl`, `exp` and `nbf`. It answers OK with
   three headers to overwrite: `Impersonate-User: oidc:<preferred_username>`
   (`oidc:<email>` from 0.25.0),
   `x-impersonate-groups` with the forwarded groups joined by `|`, and
   `Authorization: Bearer <the impersonator's token>`.
4. The `TrafficExtension` `impersonate-groups`, a few lines of Lua, splits
   `x-impersonate-groups` into one `Impersonate-Group` per group and removes
   it. Envoy's ext_authz drops an appended header the request did not
   carry, which is why the groups come back as one header.
5. The `HTTPRoute` `seabank-authenticator/kubernetes` sends the request to the
   `kubernetes` Service in `default`, which the `ReferenceGrant`
   `default/seabank-authenticator-kubernetes` allows, and the
   `DestinationRule` `kubernetes` originates TLS to it, checking the API
   server's certificate against the cluster's CA at the ServiceAccount path
   for `kubernetes.default.svc`.
6. The API server authenticates the impersonator, checks that it may
   impersonate the user and each group, adds `system:authenticated`, and
   authorizes the request as the impersonated user.

- **Its own Gateway.** As the Substrate shim has (The Substrate shim,
  below), for a different reason: the Lua turns a header into
  `Impersonate-Group` lines and the gateway holds the impersonator's token,
  and neither should be on `ingress`, in front of every other backend. Two
  replicas, preferably on two nodes. Its pods carry
  `istio.io/dataplane-mode: none`, as every gateway istiod deploys does, so
  the ambient namespace does not capture them.
- **The filter order.** `TrafficExtension` has no phase, so istiod puts it
  after the authorization filters. The gateway's listener, from
  `pilot-agent request GET config_dump`, runs `istio.metadata_exchange`,
  `envoy.filters.http.rbac`, `envoy.filters.http.ext_authz`, the Lua, then
  the stats and CORS filters and the router: the Lua sees the manager's
  headers. Had it run first, a client's `x-impersonate-groups` would have
  reached the manager as `Impersonate-Group` and been refused, so the
  order fails closed either way.
- **The manager.** `Deployment` `seabank-authenticator`, two replicas, each
  answering ext_authz from its own copy of the Backends; leader election
  decides only which writes their status. It watches only its own namespace
  (`POD_NAMESPACE`), so a `Backend` anywhere else is never served, and a
  `Role` there is all its RBAC: Backends, their status, events, its
  `Lease`, and a token for the impersonator alone. It trusts the private
  root as the platform controller does, by `SSL_CERT_DIR` on a mount of the
  `private-ca` ConfigMap, so the `Backend`'s `oidc.caBundle`, base64 PEM,
  stays empty and out of git. Metrics are off.
- **Who may call it.** The Check response carries the impersonator's token,
  so `AuthorizationPolicy` `seabank-authenticator-grpc` admits port 9000 only
  from the gateway's mesh identity,
  `cluster.local/ns/seabank-authenticator/sa/k8s-gateway`. The namespace is in
  ambient, so ztunnel enforces it; any other pod gets its connection reset
  (`policy rejection: allow policies exist, but none allowed` in ztunnel's
  log). The gateway speaks HBONE to the manager itself. The exception is
  the node's own network namespace, which istio-cni lets through unchecked
  for the kubelet's probes: a hostNetwork pod on a manager's node can reach
  port 9000. Only cilium and the ceph-csi node plugin run there today.
- **The Backend.** `kubernetes`, for host `k8s.treasury.bank.internal`, matched
  exactly against `:authority`, so a client that sends `:443` in `Host` is
  refused as an unknown host. `oidc.clientID` is `kubectl` (Q61, ADR 0002):
  the audience kubelogin's token already has, so one login serves the API
  and the shim. The user is `oidc:` and `preferred_username` (Q62), or from
  0.25.0 `oidc:` and the verified `email`, lowercased; the
  groups are the `groups` claim, `oidc:`-prefixed and lowercased from 0.25.0,
  forwarded only if in `groupMapping.anyOf`. The credential is a token for
  `seabank-authenticator-impersonator`, minted with the TokenRequest API for
  an hour and renewed.
- **The allowlist.** `PlatformAuthenticator.users` and `.groups`.
  The impersonator's `ClusterRole` may impersonate exactly those users and
  groups, as the `Backend` names them, and nothing else, so its token can
  become only them. `groups` is also the `Backend`'s `anyOf`, so a group in
  a token but not on the list is dropped, and logged, rather than refusing
  the whole request, which the API server would do for a group the
  impersonator may not impersonate. A user not on `users` is refused by the
  API server with 403. `users` is the site's owners (`Keycloak.users`, in the
  garage `jeff`) and the owners and editors of every project on the cluster,
  and `groups` is `/platform/owners` and those projects' owner and editor
  groups (`#ProjectBoundGroupClaims` and `#ProjectBoundMembers`, in
  `collections.cue`); they come from the ProjectClaim collection (Projects,
  below), so an owner or editor on another cluster is on neither list here.
  A project's viewer group and viewers are on neither, since nothing binds
  them.
- **A claim's own grant.** Where the cluster pins holos-authenticator 0.23.0
  or later (`PlatformAuthenticator.groupGrants`), each claim also renders,
  in its `project-<claim>` Application, a `GroupGrant` `project-<claim>` in
  `seabank-authenticator` that adds `/projects/<claim>/roles/owner` and
  `/projects/<claim>/roles/editor` to the `kubernetes` Backend's `anyOf`, and
  a `ClusterRole` and `ClusterRoleBinding`
  `seabank-authenticator-impersonator-project-<claim>` that let the
  impersonator impersonate those groups and the claim's owners and editors,
  `oidc:<username>` (`oidc:<email>` from 0.25.0), by name. The manager forwards a group in its `anyOf` or
  in any grant naming the Backend; a grant only widens a list that is not
  empty. The shared lists keep each claim's entries beside these, so
  turning the gate on adds objects and removes none. Once every claim's
  grant is `Ready` on the cluster, `holosAuthenticator.groupGrantsOnly:
  true` in its pins, in a change of its own, takes the claims' entries out:
  `users` is then the site's owners alone and `groups` `/platform/owners`
  alone, so neither list is ever empty (marina, from 2026-11-30). A grant that does not take shows on the claim's Application:
  Argo CD reads its `Ready` condition (`components/argocd`), and
  `kubectl -n seabank-authenticator get groupgrants` shows the same.
- **What a group may do** is a binding of its own: `ClusterRoleBinding`
  `platform-owners-cluster-admin` makes `/platform/owners` (from 0.25.0,
  `oidc:/platform/owners`) `cluster-admin` (Q63), as it is Argo CD's
  `role:admin`.
- **The Secrets Manager's Backend.** From 0.25.0
  (`PlatformAuthenticator.secretsManager`), a second `Backend`,
  `secrets-manager`, serves the Secrets Manager (below) on its own in-cluster
  host, `k8s-secrets-manager.seabank-authenticator.svc`: a second listener
  on the `k8s` Gateway, on port 8443, with the `Certificate`
  `k8s-secrets-manager` from `private-ca`, the `Service`
  `k8s-secrets-manager`, whose 443 is the gateway's pods' 8443, and the
  `kubernetes` HTTPRoute serving both hosts. It takes the
  console's ID tokens: `oidc.clientID` is the console's client,
  `SecretsManager.clientId`, and the groups claim the console's
  `--roles-claim`, `SecretsManager.rolesClaim`; the user and groups are named
  as the `kubernetes` Backend names them, `oidc:<email>` and
  `oidc:<full path>`, with `requirePrefix` and no delegated impersonation.
  It has no allowlist: its impersonator, the ServiceAccount
  `seabank-authenticator-secrets-manager-impersonator`, may impersonate any
  user and any group, and nothing else, not a ServiceAccount and not a UID,
  and the prefixes keep what it can become to people and realm groups, whose
  bindings decide the rest. So the host is the console's alone. The gateway
  terminates plain TLS, with no client certificate, and its pods are not in
  the mesh, so the gateway knows no caller's identity, and the network keeps
  the others off: the `NetworkPolicy` `secrets-manager` admits to 8443 only
  the console's pods, in `secrets-manager` with the labels
  `SecretsManager.labels`, and leaves every other TCP port of the gateway's
  pods open to every source, as it was. The `DENY` `AuthorizationPolicy`
  `secrets-manager` on the `k8s` Gateway refuses the console's host, with or
  without a port in `Host`, on any port but 8443, so a request for it on
  kubectl's listener, which every pod reaches, never meets its `Backend`
  though the manager picks the `Backend` by `:authority`, and refuses any
  other host on 8443. From secrets-manager 0.22.0 the console has this
  URL as `--kubernetes-backend-url`
  (`PlatformAuthenticator.secretsManager.url`), and calls it only in the
  shadow and kubernetes modes, so nothing calls the host until a cluster
  moves its mode (Secrets Manager RBAC, below). None of this has
  met a real request yet: before the console relies on it, confirm on
  tidepool, with a console ID token and the private root, that
  1. from the console's pod, through an ephemeral container (`kubectl
     debug`), which shares the pod's network and so its identity to Cilium,
     `https://k8s-secrets-manager.seabank-authenticator.svc/version`
     answers;
  2. the same request from a pod in another namespace times out;
  3. from the console's pod, the same token on kubectl's listener,
     `curl --connect-to k8s.tidepool.localhost:443:k8s-istio.seabank-authenticator.svc:443 -H 'Host: k8s-secrets-manager.seabank-authenticator.svc' https://k8s.tidepool.localhost/version`,
     gets 403 from the gateway.
- **Streaming.** `get -w`, `logs -f`, `exec`, `exec -i` and
  `port-forward` work with kubectl 1.37, which upgrades to WebSocket
  (`v5.channel.k8s.io`): Envoy passes WebSocket upgrades and the route has
  no timeout. A client that speaks only SPDY, kubectl before 1.30 for
  `exec` or with `KUBECTL_REMOTE_COMMAND_WEBSOCKETS=false`, gets `unable to
  upgrade connection: empty server response`: Envoy does not pass the
  `SPDY/3.1` upgrade.
- **Client addresses.** `ingress` passes the connection through, so the
  API server's audit log has the gateway pod's address, not the client's.
  The route removes `X-Forwarded-For` and `X-Real-IP`, since the gateway
  appends to a client's own `X-Forwarded-For` and the API server records
  every entry in `sourceIPs`.

#### Logging in with kubectl

From a machine that trusts the private root (The private CA, above), with
kubelogin (`kubectl oidc-login`). `--grant-type=device-code` prints a URL to
open anywhere, for a machine without a browser; leave it out on a laptop,
and kubelogin opens the browser and listens on `localhost:8000`, a redirect
the `kubectl` client allows. The cluster, user and context are all
`$cluster-oidc`, so each cluster's login keeps its own issuer: on treasury
this renames the user from `oidc`, as earlier versions of this block named
it, to `treasury-oidc`, and running the block again adds it and repoints
the context. The block unsets `KUBECONFIG`, which an earlier block may have
pointed at the Talos admin kubeconfig, so the login goes in
`~/.kube/config`.

The block reads three variables. On a garage cluster they are the ones
Before you start sets, treasury's here:

```sh
cluster=treasury
domain=$cluster.bank.internal
root_ca=$HOME/$cluster-root-ca.pem   # exported as in The private CA, above
```

On marina, as a member of the Machines service's organization does it (A
member's first app, below), with the root your platform owner gives you:

```sh
cluster=marina
domain=marina.bank.internal
root_ca=$HOME/marina-root-ca.pem
```

On tidepool the domain is `tidepool.localhost`, and the root is the file
`talosvm root` wrote beside the admin kubeconfig, the one the trust step of
`tidepool.sh up` runs. `kubectl` is the clone's, in `.tools/bin`, which the
login runs again for every token, so it goes first on `PATH`; run this from
anywhere in the clone:

```sh
cluster=tidepool
domain=tidepool.localhost
root_ca=$HOME/.config/holos/talos/tidepool/root-ca.pem
export PATH="$(git rev-parse --show-toplevel)/.tools/bin:$PATH"
```

kubelogin is not among the clone's tools; install it as `kubectl-oidc_login`
on `PATH` from its releases (int128/kubelogin). Then, on either:

```sh
unset KUBECONFIG
kubectl config set-cluster $cluster-oidc --server=https://k8s.$domain \
  --certificate-authority="$root_ca" --embed-certs
kubectl config set-credentials $cluster-oidc --exec-api-version=client.authentication.k8s.io/v1 \
  --exec-interactive-mode=IfAvailable --exec-command=kubectl \
  --exec-arg=oidc-login --exec-arg=get-token \
  --exec-arg=--oidc-issuer-url=https://keycloak.$domain/realms/default \
  --exec-arg=--oidc-client-id=kubectl --exec-arg=--grant-type=device-code
kubectl config set-context $cluster-oidc --cluster=$cluster-oidc --user=$cluster-oidc
kubectl --context $cluster-oidc auth whoami   # oidc:jeff, [/platform/owners system:authenticated]
    # from holos-authenticator 0.25.0: oidc:jeff@bank.internal, [oidc:/platform/owners system:authenticated]
```

The block makes the context `$cluster-oidc` but does not make it current.
Give `--context $cluster-oidc` to each command, or make it current:
`kubectl config use-context $cluster-oidc`. A kubectl plugin that reads the
kubeconfig, such as `kubectl machines`, fails with `no configuration has been
provided` when no context is current.

The ID token lasts five minutes; kubelogin renews it with its refresh token
from its cache, the same cache `kubectl oidc-login get-token` reads for the
Substrate shim. On a machine with no keyring, kubelogin warns that
`org.freedesktop.secrets was not provided`; the warning is harmless, and the
token is cached in a file.

#### Adding a person or a group

- **A person**: as the owner of a project, through its claim (Projects,
  below). A person with a login and no access, in the people collection
  (People, below), is not on this list until a claim makes them an owner.
  The only other people on it are the site's owners (`#Site.owners`,
  `clusters.cue`), and an owner is more than a `kubectl` user: a member of
  `/platform/owners`, so cluster admin and Argo CD admin, and a Quay
  superuser. Each owner is a `User` in `keycloak` with the password the
  render generates for them there, `seabank-user-<username>` (The realm,
  above), so one added to a site whose clusters are running is made in each
  realm by the same sync that adds them to the group.
- **A group**: add its full path to `PlatformAuthenticator.groups`, and bind
  it to what it may do, with a binding of its own.

Render and commit. The sync changes the impersonator's `ClusterRole` and the
`Backend`, which the manager reloads.

#### Rotation

- **The impersonator's token** is minted for an hour and renewed by the
  manager before it expires.
- **Keycloak's signing keys**: the manager fetches the JWKS itself and
  refreshes it when it sees an unknown key.
- **The private root**: Go reads the pool once, so a new root needs a
  restart of the manager (`kubectl -n seabank-authenticator rollout restart
  deploy/seabank-authenticator`).
- **The certificate** `k8s` is renewed by cert-manager, and istiod hands it
  to the gateway as it changes.

#### Bumping to 0.25.0

The bump is a pin change like any other
(`go run ./cmd/verify-pins bump holosAuthenticator 0.25.0 <cluster>`,
Versions, above), and it renames every `kubectl` user and group (The names
from 0.25.0, above). Check one thing before it, and sync it in order.

**People whose email is not verified.** From 0.25.0 both `Backend`s set
`oidc.requireEmailVerified`, so the manager refuses a token whose
`email_verified` is not `true`: the person still signs in to Keycloak, and
loses `kubectl`, Headlamp and the console. Nothing in the platform sets it.
holos-controller's `User` has no field for it
(`components/holos-controller/vendor/<version>/crd/keycloak.holos.run_users.yaml`),
every `User` the platform renders adopts the realm's user of its email and
keeps what Keycloak has, and the realm import makes no person. So before
the bump, on each cluster, list the users of its realm whose email is not
verified, with the master admin's token `t` (The realm, above):

```sh
a=https://keycloak.$domain/admin/realms/default
curl -s --cacert root.pem -H "Authorization: Bearer $t" --get --data emailVerified=false --data max=1000 "$a/users" |
  jq -r '.[] | [.id, .username, .email // "-"] | @tsv'   # the people to fix, if any
```

A client's service-account user, `service-account-<client>`, is listed too
and needs nothing: it signs in to nothing. A person on the list whose email
is the one the platform knows them by, in `people/` or a claim's members,
which only an admin may change (the realm's user profile, The realm, above),
can be marked verified, with their id from the list:

```sh
id=<the user's id>
curl -s --cacert root.pem -H "Authorization: Bearer $t" "$a/users/$id" | jq -c '.emailVerified = true' |
  curl -s --cacert root.pem -X PUT -H "Authorization: Bearer $t" -H 'Content-Type: application/json' \
  "$a/users/$id" -d @- -w '%{http_code}\n'   # 204
```

The whole user goes back, so nothing else about it changes. Anyone else,
such as a user made by hand, proves the address first. Nothing keeps the
flag, so list the users again after adding a person.

**The order of the sync.** The render renames everything at once, but the
names are in several Argo CD Applications, and each syncs on its own:

- `seabank-authenticator`: both `Backend`s, the impersonators' `ClusterRole`s
  and `platform-owners-cluster-admin`;
- each claim's `project-<name>`: its `RoleBinding`s, its `GroupGrant` and its
  impersonator `ClusterRole`;
- `app-definition`, where the cluster has it: the admission policies and
  the App definitions, and, once it has synced, each App's children, which
  KRO writes again from the new definition.

Until every one has synced, a person whose binding is in one not yet synced
is refused. Once `seabank-authenticator` has synced, a claim's owners and
editors are refused in its namespace until its `project-<name>` syncs, and
an App's creator until KRO has written the App's children; a site owner
keeps `kubectl`, whose binding syncs with the `Backend`. The admission
policy `app-groupgrants`, from `app-definition`, holds a claim's
`GroupGrant` to the groups under `/projects/<name>/` as it names them, so
until `app-definition` has synced it refuses a claim's new `GroupGrant`,
under `oidc:/projects/<name>/`: that `project-<name>` sync fails, and Argo CD
retries it, backing off, ten times. Argo CD polls every 30 seconds
(`timeout.reconciliation`, Argo CD, above), so left alone the whole move
syncs within a few minutes, in no set order. To keep the window short and
the retries out of it, sync by hand, in this order, as soon as the bump
merges, so that a claim's owners wait only for their own project's sync, and
an App's creator only from `app-definition`'s to `seabank-authenticator`'s:

```sh
argocd app sync app-definition
argocd app sync seabank-authenticator
argocd app sync project-<name>   # each claim on the cluster
```

Then check a claim's owner as in Adding a project, step 7 (`kubectl auth
whoami` names `oidc:<email>`).

**The manager's rollout.** The `Backend`s change in the same sync as the
manager's image, so until the `Deployment`'s rollout is done, the old pods,
0.24.4 on most clusters, serve the new `Backend`s: they take the user from `email` and put
the prefixes on, but do not know `requireEmailVerified`,
`lowercaseUsername`, `lowercaseGroups` or `requirePrefix`, so they neither
refuse an unverified email nor lowercase a name. Until then a name with a
capital letter, which no binding has, is refused, and a person whose email
is unverified is let in. Nothing calls the console's `Backend` until its
cluster is in the shadow or kubernetes mode (Secrets Manager RBAC, below).

#### Checking holos-authenticator

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n seabank-authenticator get gateway,certificate,backend,pods -o wide
    # k8s PROGRAMMED True; k8s Ready; backend kubernetes READY True;
    # two seabank-authenticator and two k8s-istio pods, on two nodes each
kubectl -n istio-ingress get gateway ingress \
  -o jsonpath='{range .status.listeners[*]}{.name} {.attachedRoutes}{"\n"}{end}'   # k8s 1
# The Lua after ext_authz:
kubectl -n seabank-authenticator exec deploy/k8s-istio -c istio-proxy -- \
  pilot-agent request GET 'config_dump?resource=dynamic_listeners' \
  | jq -r '.. | .http_filters? // empty | [.[].name] | join(" -> ")'
# With $TOKEN a kubectl ID token for a member of /platform/owners (The Substrate shim):
kubectl --kubeconfig=/dev/null --server=https://k8s.$domain \
  --certificate-authority="$root_ca" --token="$TOKEN" auth whoami
curl --cacert "$root_ca" https://k8s.$domain/api                  # 401
curl --cacert "$root_ca" -H "Authorization: Bearer $TOKEN" \
  -H 'Impersonate-Group: system:masters' https://k8s.$domain/api            # 403
curl --cacert "$root_ca" -H "Authorization: Bearer $TOKEN" \
  -H 'x-impersonate-groups: system:masters' https://k8s.$domain/api         # 403
# An ID token for another client, such as argocd, gets 401. The impersonator
# may impersonate only the listed users and groups:
kubectl create -o jsonpath='{.status.allowed}{"\n"}' -f - <<'YAML'                 # false
apiVersion: authorization.k8s.io/v1
kind: SubjectAccessReview
spec:
  user: system:serviceaccount:seabank-authenticator:seabank-authenticator-impersonator
  resourceAttributes: {verb: impersonate, resource: users, name: "oidc:svc-quay-controller"}   # oidc:svc-quay-controller@<its domain> from 0.25.0
YAML
```

### Secrets Manager

The Bank of the Salish Sea Secrets Manager (holos-run/secrets-manager) is
where platform secrets are made (interview Q18): a Go server with a web UI,
at `https://secrets.treasury.bank.internal`, that manages Kubernetes Secrets
directly, with Keycloak login and grants, so there is no external store. A
secret is made in the management namespace through the UI, and an
`ExternalSecret` in the consumer's namespace copies it there through that
consumer's own store. `SecretsManager` (`components/secrets-manager.cue`)
holds the release, the names and the URL; the `secrets-manager` component
renders the rest.

- **The server.** One Deployment in the ambient namespace
  `secrets-manager`, the release's distroless nonroot image pinned by
  digest, restricted: non-root, a read-only root, all capabilities dropped.
  It serves plain HTTP on 8080 behind the gateway, which terminates TLS as
  it does for Keycloak (`--plain-http --listen=:8080`), and its public URL
  is `--origin=https://secrets.treasury.bank.internal`. It trusts the private
  root from the namespace's `private-ca` ConfigMap, mounted and named by
  `--ca-cert`, for its calls to the issuer. The kubelet probes `/healthz`
  and `/readyz`. It keeps no state beyond Namespaces and Secrets, and acts
  as its own ServiceAccount, `secrets-manager`, impersonating no one.
- **Its RBAC.** Two ClusterRoles, each `get`, `list`, `create`, `update`
  and `delete`. `secrets-manager`, on `namespaces`, is bound cluster wide,
  since organizations and projects are Namespaces the server may make at
  runtime. `secrets-manager-secrets`, on `secrets`, is bound only by a
  `RoleBinding` in each project namespace git renders, beside the
  namespace, so in `seabank-prj-platform` alone for now: the server reads and
  writes Secrets only in project namespaces, which in this distro come from
  git. The cost is that a project made in the UI has no access to its
  secrets until git adds its `RoleBinding`. A ProjectClaim renders no
  Secrets Manager project yet (interview Q64); rendering one for each claim
  is the tech debt item secrets-manager-project-for-each-projectclaim. The
  namespace writes are still cluster wide: the
  ServiceAccount may update or delete any Namespace, and deleting one
  deletes everything in it. A `ValidatingAdmissionPolicy` holding them to
  `seabank-` namespaces with the server's labels is open hardening.
- **Login.** OIDC against the realm `default` (`--issuer`, which must always
  be set: an empty issuer turns authentication off), through the public
  client `secrets-manager`, which a platform controller `Client` in
  `secrets-manager` creates, with the `ReferenceGrant`
  `secrets-manager-clients` in `keycloak` allowing it to name the
  `Instance` there. Its redirect is
  `https://secrets.treasury.bank.internal/pkce/verify` and its web origin the
  URL; the SPA runs the code flow with PKCE and asks for `openid profile email
  groups offline_access`. The server verifies the bearer as an ID token whose
  `aud` is `secrets-manager` (ADR 0002) and reads roles from `groups`
  (`--roles-claim`), full paths. The `Client` has no field for a post-logout
  redirect, so logging out ends on Keycloak's page.
- **Organizations.** Only `/platform/owners` may create one
  (`--disable-org-creation --org-creator-roles=/platform/owners`, Q55).
  Never `--enable-insecure-dex`.
- **Brand.** `--app-name=Bank of the Salish Sea Secrets Manager`
  (`SecretsManager.appName`, from `Brand.name`) is the page title and the
  name in the SPA's sidebar, and `--namespace-prefix=seabank-`
  (`SecretsManager.namespacePrefix`, from `Brand.slug`) puts every
  organization and project namespace under the brand, in place of the
  release's defaults, `Holos Secrets Manager` and `holos-`. The label and
  annotation keys keep the release's domain, `holos.run`
  (`--metadata-domain`), the software's.
- **The route.** `HTTPRoute` `secrets-manager` on the gateway's HTTPS
  listener. The server's `/metrics` is unauthenticated on the same port, so
  the route's first rule, path prefix `/metrics` with no backend, wins for
  it and everything under it, and the gateway answers 500 without reaching
  the server. The gateway normalizes paths before matching (`/%6Detrics`,
  `/a/../metrics`), and the server redirects `//metrics` to `/metrics`.

v0.19.0's SPA sends the access token, which the server refuses, so with it
the UI loads and login succeeds but every call after fails as
unauthenticated. The release that sends the ID token replaces it, a change
to `SecretsManager.version` and `image` alone.

#### The management namespaces

`seabank-prj-platform` (Q54) is a Secrets Manager project, `platform`,
under the server's prefixes, `seabank-` (`--namespace-prefix`) and
`prj-`, in the organization `platform`, `seabank-org-platform`. The SPA lists projects only within the
organization chosen, so the project needs one. The server lists a namespace
only when it carries its labels, so git renders both with them, in the
`management-namespaces` component, early in the registry:
`app.kubernetes.io/managed-by: holos.run`, `holos.run/resource-type`
(`organization` or `project`), and `holos.run/organization: platform`; the
project also carries `holos.run/project: platform`, and it is the
`organization` label the server's project list filters on. Both are shown
as Platform. Their annotations are the server's grants, JSON lists:

- `holos.run/share-roles`, on both:
  `[{"principal":"/platform/owners","role":"owner"}]`. On the organization
  it lets owners see it and make projects in it. On the project, owners may
  list, create, update and delete its secrets and change its grants. In
  the annotations and shadow modes a project grant never lets anyone read a
  secret's data by itself, but an owner may share a secret to themselves,
  as a secret admin, and then read it. In the kubernetes mode Kubernetes
  has no write without read: a project grant is a RoleBinding to
  `holos-project-viewer`, `-editor` or `-owner`, each of which may `get`
  every Secret in the project.
- `holos.run/default-share-roles`, on the project, the same list, which the
  server puts on every secret made in the project, so platform owners may
  read and share each one. The person who makes a secret is always its
  owner too.

Beside the project is `RoleBinding` `secrets-manager-secrets`, which lets
the server work with its Secrets (Its RBAC, above).

Both are `SecretsManager.git` (`components/secrets-manager.cue`), the
organizations and projects git owns, with their names, display names,
descriptions and grants: one added there is rendered the same way, a project
with its `secrets-manager-secrets`, and from 0.22.0 it is one of the
Namespaces Argo CD may share from git (Secrets Manager RBAC, below).

Both namespaces carry `Prune=false,Delete=false`: the project's secrets are
not in git, and deleting it deletes them all. A platform owner can still
delete the project from the UI, which deletes the namespace; Argo CD would
re-create it empty. Git owns the rendered annotations: the server writes a
Namespace only when someone edits the organization or project in the UI,
and an edit there to the display name, the description or a role grant
shows as out of sync in Argo CD and is put back by self-heal. A grant to a
person (`share-users`) is not rendered and stays.

#### Per-namespace stores

A consumer reads platform secrets through a store of its own, in its own
namespace, that may read the named Secrets and nothing else (Q18).
`#ScopedSecretStore` (`components/secret-store.cue`) renders it from a
name, the consumer's namespace and the Secret names; the source defaults to
`seabank-prj-platform`:

```cue
resources: (#ScopedSecretStore & {
	name:      "platform"
	namespace: "ceph-csi-rbd"
	secrets: ["ceph-client-k8s"]
	// source: "keycloak"
}).resources
```

It renders four resources: ServiceAccount `<namespace>-<name>-reader` in
the consumer's namespace; a Role of the same name in the source namespace that
may `get` only the named Secrets (`resourceNames`, no `list`); its
RoleBinding there; and `SecretStore` `<name>` of the `kubernetes` provider
in the consumer's namespace, reading the source namespace as that
ServiceAccount and verifying the API server against `kube-root-ca.crt`.
There is no `ClusterSecretStore`: with one, a project Owner with admin in
their namespace could write an `ExternalSecret` copying the Keycloak admin
credential. The Role is in the source namespace, which no consumer
controls, and which every consumer of it shares, so its default name
carries the consumer's namespace. The store reports `ReadWrite`
capabilities, as every `kubernetes` provider store does, but its Role may
only `get`, so a `PushSecret` through it is refused. `keycloak-realm` uses
it for the platform controller's credential, with `source: "keycloak"` and
`reader: "keycloak-secret-reader"`, the name it had before.

The consumer then writes its own `ExternalSecret` against the store, with
`creationPolicy: Owner`, since the source is the truth and the copy follows
it within its `refreshInterval`:

```cue
ExternalSecret: "ceph-client-k8s": {
	metadata: namespace: "ceph-csi-rbd"
	spec: {
		refreshInterval: "1h"
		secretStoreRef: {kind: "SecretStore", name: "platform"}
		target: creationPolicy: "Owner"
		dataFrom: [{extract: key: "ceph-client-k8s"}]
	}
}
```

The consumer comes after `management-namespaces` in the registry, so the
namespace its Role and RoleBinding land in exists first. That is all the
order guarantees: the secret itself is made through the UI, so on a new
cluster a consumer's `ExternalSecret` reports `SecretSyncedError` until
someone makes it, and a component earlier than `secrets-manager` cannot
depend on a platform secret to come up. The Ceph key is the exception:
bootstrap writes it with `kubectl`, before Argo CD, so `ceph-csi-rbd` copies
it on its first sync (Storage, above).

#### Adding a platform secret

1. Log in at `https://secrets.$domain` as a member of
   `/platform/owners`, such as `jeff` (Logging in, under Bootstrap Argo
   CD: the same password), choose the `Platform` organization and open
   its `Platform` project.
2. Create the secret, with the name and keys the consumer expects. The
   server makes it in `seabank-prj-platform`, owned by you and, by the
   project's default grant, by `/platform/owners`.
3. To let someone else read it, share it with them, a user by email or a
   role by group path, as viewer: reading a secret's data needs a grant on
   the secret itself. External Secrets needs no grant in the Secrets
   Manager; it reads through Kubernetes RBAC, the consumer's Role.
4. Name the secret in the consumer's `#ScopedSecretStore`, add its
   `ExternalSecret`, render and merge. A store asked for any other Secret
   gets a 403 from the API server, and its `ExternalSecret` reports
   `SecretSyncedError`.

Check the server, the client and the route (`root.pem` as under Keycloak,
above):

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n secrets-manager get deploy,client               # 1/1, READY True
kubectl -n secrets-manager get httproute secrets-manager \
  -o jsonpath='{.status.parents[0].conditions[?(@.type=="Accepted")].status}'   # True
kubectl -n keycloak get referencegrants.security.holos.run
kubectl get ns -L holos.run/resource-type,holos.run/organization -l app.kubernetes.io/managed-by=holos.run
kubectl -n seabank-prj-platform get rolebinding secrets-manager-secrets
curl -s --cacert root.pem -o /dev/null -w '%{http_code}\n' https://secrets.$domain/          # 200
curl -s --cacert root.pem -o /dev/null -w '%{http_code}\n' https://secrets.$domain/metrics   # 500
kubectl -n secrets-manager exec deploy/secrets-manager -- /bin/secrets-manager --version           # the pinned release
```

Check a store with a throwaway consumer, rendered from the definition, and a
secret `sm-test` made in the UI:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
cue export ./components --out text -e 'yaml.MarshalStream([for K, V in (#ScopedSecretStore &
  {name: "platform", namespace: "sm-test", secrets: ["sm-test"]}).resources for R in V {R}])' > store.yaml
kubectl create ns sm-test
kubectl apply --server-side -f store.yaml   # reader sm-test-platform-reader
for n in sm-test sm-test-other; do kubectl apply --server-side -f - <<YAML
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: $n, namespace: sm-test}
spec:
  refreshInterval: 1h
  secretStoreRef: {kind: SecretStore, name: platform}
  target: {creationPolicy: Owner}
  dataFrom: [{extract: {key: $n}}]
YAML
done
kubectl -n sm-test get secretstore,externalsecret   # Valid; sm-test SecretSynced, sm-test-other SecretSyncedError
kubectl -n sm-test describe externalsecret sm-test-other | grep -i forbidden
kubectl delete -f store.yaml   # its Role and RoleBinding in seabank-prj-platform, by name
kubectl delete ns sm-test
```

#### Secrets Manager RBAC

From 0.22.0 the Secrets Manager moves its access control from its own share
annotations to Kubernetes RBAC, in three authorization modes
(holos-run/secrets-manager `docs/authorization-modes.md`,
`docs/controller.md`, `docs/migration.md`). `SecretsManager.rbac` is the pin
gate for it, as `PlatformAuthenticator.oidcNames` is for the
authenticator's names: `released` where the cluster pins
`secretsManager` 0.22.0 or later. Everywhere else nothing below renders,
and the component is as above.

- **What is vendored.** The release's kustomize bases, unmodified, in
  `components/secrets-manager/vendor/<version>/`, with the commit they come
  from and each file's checksum in the component: `config/crd/bases` as
  `crd/`, the `ScheduledGrant` CRD (`secrets.holos.run/v1alpha1`), which
  carries `Prune=false,Delete=false`, as every CRD the platform owns does;
  `config/rbac` as `rbac/`, the `holos-org-*`, `holos-project-*` and creator
  ClusterRoles; and `config/policy` as `policy/`, the
  `ValidatingAdmissionPolicies` and their bindings, without `params.yaml`,
  whose param the component writes. `config/deploy` is not vendored: the
  console and the controller are written in CUE, with the distribution's
  names, as the console always was. The policies' bindings select
  organizations and projects by labels in `holos.run`, which the
  distribution keeps as the metadata domain (Brand, above). The rendered
  objects are the vendored ones but for the CRD's sync options and the
  white space kustomize adds inside three policies' folded CEL expressions,
  a blank line that changes no expression. `TestSecretsManagerVendor`
  (`holos/rendertest`) holds each vendored file to its checksum in the
  component, and `TestSecretsManagerRBACRender` renders the gated objects in
  each mode, which no cluster pins yet. 0.22.0's files are from commit `c4a8e49`, before its tag: diff
  `vendor/0.22.0/` against the `v0.22.0` tag, and vendor the tag's files
  with their checksums if they differ, before any cluster pins 0.22.0.
- **The param.** `ConfigMap` `secrets-manager-policy` in `secrets-manager`,
  the param of every policy, from the console's own values:
  `namespacePrefix: seabank-`, `organizationPrefix: org-`,
  `projectPrefix: prj-`, `metadataDomain: holos.run`,
  `subjectPrefix: oidc:`, the authenticator's prefix for people and groups
  (`PlatformAuthenticator.#User` and `#Group`), and the two ServiceAccounts
  the policies exempt, `system:serviceaccount:secrets-manager:secrets-manager`,
  the console's, and `...:secrets-manager-controller`, the controller's,
  whose name the controller fence policy fixes. `platformServiceAccounts`
  is `system:serviceaccount:argocd:argocd-application-controller`, Argo
  CD's application controller (`ArgoCD.applicationController`), and
  `platformNamespaces` the Namespaces of `SecretsManager.git`,
  `seabank-org-platform,seabank-prj-platform`, derived, so an organization
  or project git adds there is in it (The management namespaces under the
  policies, below). Its annotation `holos.run/authorization-mode` is the
  mode marker. Every binding with a
  param refuses what it matches while the param is missing; Argo CD applies
  a `ConfigMap` before the policies. The param guard lets only cluster
  administrators and holders of `policyparams.secrets.holos.run` write it,
  and Argo CD's application controller holds every verb.
- **The controller.** `Deployment` `secrets-manager-controller`, `secrets-manager
  controller` from the console's image and digest, two replicas that elect
  a leader with a `Lease` in `secrets-manager` (one on tidepool,
  `#Cluster.sizing`), spread over nodes, restricted as the console is, with
  the release's resources. Its ServiceAccount, ClusterRole, Role and
  bindings are the release's `config/deploy/controller`: it watches
  organization and project Namespaces, Secrets' metadata, Roles,
  RoleBindings and ScheduledGrants, and holds `bind` and `escalate`, which
  the policy `holos-secrets-manager-controller-rbac` fences to organization
  and project Namespaces and holos roles. Its pods are labelled
  `app.kubernetes.io/name: secrets-manager-controller`, so neither the
  console's `Service` nor the `NetworkPolicy` on the authenticator's
  listener for the console selects them. Metrics are HTTPS on 8443, behind
  `Service` `secrets-manager-controller`, to a token allowed `get` on
  `/metrics` (`secrets-manager-controller-metrics-reader`, bound to no one:
  the platform has no Prometheus). In the annotations mode it writes
  nothing, but still deletes a `RoleBinding` past its `holos.run/expires`.
- **The console.** Beside its flags above, `--organization-prefix`,
  `--project-prefix` and `--metadata-domain`, set as the param has them;
  `--authorization-mode`, the ceiling; `--policy-namespace` and
  `--policy-param`; `--subject-prefix=oidc:`; and, where the authenticator
  has the console's `Backend` (The Secrets Manager's Backend, above),
  `--kubernetes-backend-url=https://k8s-secrets-manager.seabank-authenticator.svc`,
  `--kubernetes-backend-ca-file`, the private root it already trusts with
  `--ca-cert`, which issues the `Backend`'s certificate, and
  `--require-email-verified=true`, as the `Backend` requires. A `Role` and
  `RoleBinding` `secrets-manager` let it read the param. Its other rights
  are the release's console overlay, `config/deploy/console/<mode>`, of
  `SecretsManager.rbac.consoleRights`, which is the mode but during a move
  between shadow and kubernetes (Moving the mode, below): annotations' and
  shadow's are the two ClusterRoles of Its RBAC, above, with `patch` added
  for `migrate --reverse`; kubernetes' are `list namespaces` alone, and no
  `secrets-manager-secrets` ClusterRole or `RoleBinding`.
- **Org creators.** `ClusterRoleBinding`s `holos-org-creator` and
  `holos-namespace-creator` bind those ClusterRoles to the groups of
  `SecretsManager.orgCreators`, as the authenticator names them: the list
  `--org-creator-roles` is joined from, `/platform/owners` alone (Q55),
  `oidc:/platform/owners` from holos-authenticator 0.25.0. With an empty list
  nothing is bound and no one creates an organization; never
  `system:authenticated`. A project's creator needs `create namespaces` as
  well as ownership of its organization, so in the kubernetes mode only
  these groups create projects, until `holos-namespace-creator` is bound
  more widely.
- **Namespaces that are not the Secrets Manager's.** The policy
  `holos-secrets-manager-namespace-unmanaged`, which has no param, refuses
  any other Namespace from a user who is neither a ServiceAccount nor the
  control plane and does not hold
  `create unmanagednamespaces.secrets.holos.run`. ServiceAccounts are left
  to RBAC: Argo CD, KRO, whose children include a claim's app Namespaces,
  and Kargo, which creates a Project's Namespace, need nothing more than
  their `create namespaces`. The site's owners hold the permission as
  `cluster-admin`. The vendored ClusterRole
  `holos-unmanaged-namespace-creator` carries it and is bound to no one: bind
  it to a person or a client certificate's user who creates Namespaces and
  is not `cluster-admin`.
- **admin and edit.** The distribution binds `admin` and `edit` only in a
  claim's own namespace, to its owners and editors (Adding a project), and a
  claim's name, its namespace, may not start with `seabank-`
  (`Projects.#Unreserved`), so no such binding lands in an organization or
  project Namespace, `seabank-org-*` or `seabank-prj-*`. Neither do the
  `admin` and `edit` `RoleBinding`s of an App's own Namespace, which the
  `Claim` of the `app-definition` component
  (`resourcegraphdefinition-claim`) makes through KRO: that Namespace is the
  App's name, which may not start with `seabank-` either
  (`AppAdmission.prefixes`), and carries no `holos.run` resource type. The
  site's owners are `cluster-admin` everywhere (holos-authenticator, above),
  so they hold every Secret of every project whatever its grants; that is
  by design, and the Secrets Manager's grants decide for everyone else.
- **The management namespaces under the policies.** Argo CD writes
  `seabank-org-platform` and `seabank-prj-platform` (The management
  namespaces, above) as the param's platform ServiceAccount in its
  `platformNamespaces`. There, and nowhere else, the policies let it write
  the share and default sharing annotations, create the Namespace with no
  creator annotation, so the controller binds no owner of it, set its owners
  and finalizers and change its labels and annotations outside `holos.run`,
  such as its tracking annotation and Pod Security labels, and set the owners
  and finalizers of its Secrets. In all else it is a person to them: the
  `holos.run` labels and the creator never change, and a holos
  `RoleBinding` is held to the subject prefix and never changed in place. So
  git's grants sync, and a grant changed in the console in the annotations
  and shadow modes, which the console's ServiceAccount may still write, is
  put back by self-heal, as before 0.22.0. A person, a site owner with
  `cluster-admin` among them, may not write those annotations or labels, nor
  share an organization or project from outside the console. Everyone who
  can act as Argo CD's application controller is a grant authority over the
  two Namespaces: its pods, whoever may impersonate it or mint its tokens,
  and every AppProject that may sync a Namespace, which is the platform's
  alone, since a claim's syncs only into the claim's namespace and no
  cluster-scoped kind (Adding a project). holos-controller, which writes
  Quay's robot tokens into `seabank-prj-platform` (`Promotion.tokens`) as
  `seabank-controller/seabank-controller-manager`, is not a platform
  ServiceAccount: it marks its Secrets with `quay.holos.run/*` annotations
  and sets no owners or finalizers on them, which the policies allow anyone,
  and deletes them with a precondition and no propagation policy, which
  `holos-secrets-manager-secret-delete` allows.
- **Git's grants in the kubernetes mode.** The share annotations of a
  Namespace decide nothing there, so on a cluster in the kubernetes mode
  `management-namespaces` also renders each grant of the share annotations
  of `SecretsManager.git` as a `RoleBinding` in its Namespace (`#GitGrant`):
  of `holos-org-<role>` or `holos-project-<role>` to one `Group` or `User`
  as the authenticator names it, `oidc:/platform/owners` for the platform
  owners, named `platform-<org|project>-<role>-<group|user>-<subject>-<hash>`,
  a name none of the console's, the controller's or the migration's starts
  with, the hash being of everything else the binding renders. They carry
  neither `app.kubernetes.io/managed-by` nor `holos.run/source`, so the
  console shows them read-only and never deletes them, and the migration
  never adopts them. Argo CD's wildcard rules pass the escalation check.
  Argo CD never changes one in place, since
  `holos-secrets-manager-rolebinding-update` lets no one but the console and
  the controller change the subjects, labels or annotations of a holos
  binding: any change to what one renders, its role, its subject or a label
  or annotation added in `#GitGrant`, changes its name, so Argo CD creates
  the new binding and prunes the old one. `Replace=true` would not help, a
  `PUT` the policy refuses as it does an apply, and `Force=true` with it
  would delete and create the binding on every sync, with the grant gone in
  between. Argo CD's own tracking annotation is written when it creates a
  binding and stays while `management-namespaces` keeps its name. The share
  annotations stay in the kubernetes mode, so the render of a Namespace is
  the same in every mode: moving down to shadow finds git's grants already
  in the annotations that decide there, and Argo CD prunes the bindings once
  the pin says shadow, after the conversion has written the `migration-`
  bindings of those annotations. The default sharing annotations still
  decide in the kubernetes mode, through the controller. A cluster that came
  through shadow also holds the controller's `migration-` bindings of git's
  grants, which it never deletes in the kubernetes mode, so a grant taken out
  of git there loses its `platform-` binding and keeps its `migration-` one:
  the move to kubernetes deletes those once (Moving the mode, step 2), and
  until it has, taking a grant out of git takes deleting its `migration-`
  binding too.
- **Secrets and Argo CD's prune.** `holos-secrets-manager-secret-delete`
  refuses a Secret's delete in an organization or project Namespace unless
  it is in the background, and Argo CD prunes in the foreground unless an
  Application says `PrunePropagationPolicy=background`. No component renders
  a Secret into `seabank-org-platform` or `seabank-prj-platform`, so Argo CD
  prunes none there; one that ever does needs that sync option, and an
  Application with a cascading-delete finalizer the
  `resources-finalizer.argocd.argoproj.io/background` one, which none has.

**Moving the mode.** The mode is the cluster's pin
`secretsManager.authorizationMode` in `pins/<cluster>.cue`, `annotations`
where it is unset: the marker on the param and the console's
`--authorization-mode` move with it. The console's ServiceAccount holds the
rights of the release's console overlay of `secretsManager.consoleRights`,
the mode where it is unset (`SecretsManager.rbac.consoleRights`):
annotations' and shadow's are the same, to read and write Namespaces and
Secrets; kubernetes' are `list namespaces` alone. `consoleRights` moves only
those rights, never the flag or the marker, and is set only during a move
between shadow and kubernetes, to `shadow` while the mode is `kubernetes`, so
the ServiceAccount keeps its rights, or has them back, while the mode moves
without them. cue vet refuses any other `consoleRights` but the mode's, any
mode but `annotations` before 0.22.0, and `shadow` or `kubernetes` before
holos-authenticator 0.25.0, whose `Backend` the console calls through. Move
one step at a time, each in a change of its own:

1. **`annotations` to `shadow`.** The share annotations still decide; the
   console asks RBAC beside each decision and counts the disagreements
   (`secrets_manager_authz_disagreements_total`), and the controller
   converts every share annotation into `RoleBinding`s and
   `ScheduledGrant`s. **The shadow mode is not a dry run**: those bindings
   are in force at once for anyone who calls the Kubernetes API, with
   `kubectl` or Headlamp. Run `secrets-manager migrate --dry-run` against
   the cluster first, and read what it would write.
2. **`shadow` to `kubernetes`**, once the disagreements are only the
   expected ones (the release's `docs/authorization-modes.md`, Expected
   disagreements), in two changes and a cleanup:
   1. `authorizationMode: "kubernetes"` with `consoleRights: "shadow"`. The
      API server decides, the console calls it as the person, and
      `management-namespaces` renders git's grants as `platform-` bindings.
      Argo CD applies the param's new marker before the console's
      `Deployment`, which refuses to start in `kubernetes` without it. The
      old console pods, whose ceiling is `shadow`, keep deciding from the
      annotations with the ServiceAccount's rights until the rollout
      replaces them. Without `consoleRights` the same sync would take those
      rights from them, and the `secrets-manager-secrets` `RoleBinding`s are
      in another `Application`, `management-namespaces`, which no sync wave
      orders against the console's rollout. Wait for
      `kubectl -n secrets-manager rollout status deploy/secrets-manager`.
   2. `consoleRights` unset. The ServiceAccount keeps `list namespaces`
      alone, and Argo CD prunes `secrets-manager-secrets` and its
      `RoleBinding`s.
   3. Delete the controller's `migration-` bindings of git's grants, which
      the shadow mode wrote and the kubernetes mode never deletes, in
      `SecretsManager.git`'s Namespaces alone, the param's
      `platformNamespaces`, and only those with a `platform-` binding of the
      same role and subject beside them. A `migration-` binding there with
      none is a grant made in the console, such as one to a person, which
      git renders no `share-users` for: it stays, as RBAC is what decides
      now. After this, taking a grant out of git revokes it.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
for ns in $(kubectl -n secrets-manager get configmap secrets-manager-policy \
    -o jsonpath='{.data.platformNamespaces}' | tr ',' ' '); do
  kubectl -n "$ns" get rolebindings -o json | jq -r '
    [.items[] | select(.metadata.name | startswith("platform-"))
      | [.roleRef.name, (.subjects | map({kind, name}))]] as $git
    | .items[] | select(.metadata.annotations["holos.run/source"] == "migration")
    | select([.roleRef.name, (.subjects | map({kind, name}))] as $b | any($git[]; . == $b))
    | .metadata.name' |
    while read -r name; do kubectl -n "$ns" delete rolebinding "$name"; done
done
```

Going back down from `kubernetes` is the release's `migrate --reverse`
(`docs/migration.md`, migrate --reverse): it rebuilds the share annotations
of every organization, project and Secret from the RBAC in force, and only
then sets the marker to `shadow` itself; it refuses unless the marker says
`kubernetes`. **Lowering the pin from `kubernetes` without `--reverse`
brings revoked grants back**: the marker goes to `shadow`, the conversion
makes RBAC follow the share annotations as they were at the move up, every
grant revoked since is in force again and every grant made since is gone.
Never set the marker by hand either. The way down, a step at a time:

1. **Put the console's grants on git's Namespaces in git.** `--reverse`
   writes every grant RBAC holds in `SecretsManager.git`'s Namespaces into
   their share annotations, and `management-namespaces`' self-heal puts
   git's back over each annotation git renders, so a grant made there in the
   console since the move up, to a group or wherever git renders the
   annotation, is lost unless it is in `SecretsManager.git`: put it there,
   and let it sync.
2. **The console's rights back.** `consoleRights: "shadow"`, the mode still
   `kubernetes`, and let it sync. The ServiceAccount gets `patch` on
   Namespaces and Secrets, which `--reverse` writes the share annotations
   with, impersonating it, and `secrets-manager-secrets` and its
   `RoleBinding`s, which the console calls the API with once it follows the
   marker down. The console still runs in `kubernetes`.
3. **Pause Argo CD, and stop the console.** The marker is in git, so
   `secrets-manager`'s self-heal would put `kubernetes` back over the
   `shadow` `--reverse` writes, and the console, whose ceiling is still
   `kubernetes`, would follow it back up within 10 seconds. On a cluster
   that promotes, turn auto-promotion off first
   ([docs/bootstrap-and-break-glass.md](../docs/bootstrap-and-break-glass.md),
   Freeze), since a promotion syncs the root. Then turn automation off on
   the root, `argocd-apps`, which renders its children's `syncPolicy` and
   would put theirs back, and on `secrets-manager`, and scale the console to
   0, so no one shares while `--reverse` reads RBAC. Keep this window short:
   nothing syncs `secrets-manager` while it is open.
4. **`migrate --reverse`**, as a cluster administrator, which holds the
   impersonation and the param it needs, from the release the cluster pins.
   Read the dry run first; if a concurrent change fails the run, run it
   again. Then `migrate --dry-run` should delete nothing it should keep and
   create nothing revoked.
5. **`authorizationMode: "shadow"`**, `consoleRights` unset, which is the
   marker `--reverse` wrote. Once it is merged, sync the root, which turns
   automation back on. On a cluster that promotes, promote its `Freight` by
   hand first, and sync the root only once it is on it, then turn
   auto-promotion back on: a root that heals itself on the older `Freight`
   would put `kubernetes` back. The console comes back at one replica with
   `--authorization-mode=shadow`, and Argo CD prunes the `platform-`
   bindings, whose grants the conversion has written as `migration-`
   bindings from the annotations.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl auth can-i patch secrets -n seabank-prj-platform \
  --as=system:serviceaccount:secrets-manager:secrets-manager   # yes, after step 2
for a in argocd-apps secrets-manager; do
  kubectl -n argocd patch application $a --type merge -p '{"spec":{"syncPolicy":{"automated":null}}}'
done
kubectl -n secrets-manager scale deploy/secrets-manager --replicas=0
# The binary from the release image: go run of the module does not build,
# since the binary embeds the console's web UI, which only the image holds.
id=$(docker create ghcr.io/holos-run/secrets-manager:v$version)   # $version: the cluster's secretsManager.version
docker cp "$id":/bin/secrets-manager ./secrets-manager
docker rm "$id"
sm=./secrets-manager
$sm migrate --reverse --dry-run
$sm migrate --reverse
$sm migrate --dry-run
kubectl -n secrets-manager get configmap secrets-manager-policy \
  -o jsonpath='{.metadata.annotations.holos\.run/authorization-mode}{"\n"}'   # shadow
# step 5: the pin, merged (and its Freight promoted), then
argocd app sync argocd-apps   # automation back on; secrets-manager syncs
```

**The audit fragment.** `components/secrets-manager/audit-policy.yaml` holds
the audit rules the move wants: Secrets at `Metadata` first, so no rule
logs their data; `authorization.k8s.io` reviews at `Request`, which name
the user, the groups and the permission asked about; and writes of RBAC
objects and of `ScheduledGrant`s at `Request`. Nothing renders or applies
it. The distribution sets no audit policy of its own, so the API server
runs Talos's default, `Metadata` for every request
(`providers/talos/docs/control-plane-memory.md` on the audit log): put the
fragment's rules in front of it in the control plane's machine
configuration (`cluster.apiServer.auditPolicy`), and they take effect when
that configuration is next applied to the control plane. The review rule
logs every `SelfSubjectAccessReview` at `Request`: in the shadow mode one
beside each of the console's decisions, and in the kubernetes mode one for
each membership and role the console asks about, each answer kept 30
seconds. The audit log already charges the API server's cgroup about 1 GiB
of page cache (`providers/talos/docs/control-plane-memory.md`), so watch its
rate after the move to shadow.

Check the controller and the policies, on a cluster that pins 0.22.0:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n secrets-manager get deploy,lease   # both Deployments ready; the controller's Lease held
kubectl -n secrets-manager get configmap secrets-manager-policy
kubectl -n secrets-manager get configmap secrets-manager-policy \
  -o jsonpath='{.metadata.annotations.holos\.run/authorization-mode}{"\n"}'   # annotations
kubectl -n secrets-manager get configmap secrets-manager-policy \
  -o jsonpath='{.data.platformServiceAccounts}{"\n"}{.data.platformNamespaces}{"\n"}'   # Argo CD's application controller; seabank-org-platform,seabank-prj-platform
kubectl get rolebindings -n seabank-org-platform; kubectl get rolebindings -n seabank-prj-platform   # platform-* in the kubernetes mode alone
kubectl get crd scheduledgrants.secrets.holos.run
kubectl get validatingadmissionpolicybindings | grep holos-secrets-manager    # eleven
kubectl -n secrets-manager logs deploy/secrets-manager-controller | grep -i 'leader\|error'
kubectl get clusterrolebinding holos-org-creator holos-namespace-creator \
  -o jsonpath='{range .items[*]}{.metadata.name} {.subjects[*].name}{"\n"}{end}'   # oidc:/platform/owners from holos-authenticator 0.25.0
kubectl auth can-i create organizations.secrets.holos.run --as=oidc:someone@example.com   # no
```

### Headlamp

Headlamp (kubernetes-sigs/headlamp) is the cluster's web UI, at
`https://headlamp.treasury.bank.internal`, a link on the start page.
`Headlamp` (`components/headlamp.cue`) holds the release, the names and the
URL; the `headlamp` component renders the rest. It holds no credential of its
own for the cluster: every request goes, as the person signed in, through
holos-authenticator, so Kubernetes RBAC is the only authorization.

- **The server.** One Deployment in the ambient namespace `headlamp`, the
  release's image pinned by digest, restricted: non-root, a read-only root,
  all capabilities dropped. It serves plain HTTP on 4466 behind the gateway.
  Its ServiceAccount has no RBAC and its token is not mounted.
- **Its API server.** Either way it is the authenticator, and
  `Headlamp.inCluster` picks the way. Where the pinned authenticator routes
  a Host with the default port, 0.24.4 and later, Headlamp runs in
  in-cluster mode with `KUBERNETES_SERVICE_HOST` set to
  `k8s.treasury.bank.internal`, and the private root and an empty token
  mounted where client-go's in-cluster configuration reads them. A visit
  with no session gets 401, and the page goes to Keycloak at once
  (`-oidc-auto-login`). Elsewhere it runs out of cluster mode with
  `-kubeconfig` naming one context, the authenticator's host and an `oidc`
  auth-provider; a visit with no session gets 502 and Headlamp's sign-in
  button. The in-cluster API server itself does not accept Keycloak tokens.
- **Sign-in.** The platform controller `Client` `headlamp` is public, with
  the standard flow to `/oidc-callback` alone; Headlamp's server makes the
  exchange with PKCE (`-oidc-use-pkce`) and keeps the tokens in an HTTP-only
  cookie in either mode. The `Client` sets `ownAudience` and
  `audiences: [kubectl]`, which Keycloak writes into the access token alone,
  so Headlamp sends the access token (`-oidc-use-access-token`): its `aud`
  holds `headlamp`, which Headlamp checks, and `kubectl`, which the
  authenticator's `Backend` requires.
- **Who may use it.** Whoever may use kubectl: the users and groups
  `PlatformAuthenticator` lets the impersonator impersonate. A site owner is
  cluster-admin through `/platform/owners`; a claim's owner or editor sees
  what the claim's RoleBindings grant. Anyone else signs in and is refused
  by the API server.

Checking it, as a site owner: open the start page's Headlamp link, sign in
through Keycloak, and see the cluster's namespaces. The API server's audit
log, and `kubectl auth whoami` beside it, name the same `oidc:<username>`
(`oidc:<email>` from holos-authenticator 0.25.0).

### Substrate

`substrate` is Agent Substrate's control plane, from the holos-run fork
(interview Q23, Q26 and Q27; [docs/forks.md](../docs/forks.md)). Each
cluster pins a commit of the fork, and the files of it the platform reads are
committed in `vendor/substrate/<commit>`, one tree for each commit a cluster
pins: upstream's install tree, the credential provider, the role SQL, the
three Go files the platform reads, `go.mod` and the license, with
`vendor/substrate/<commit>/VENDOR.json` recording the commit and each file's
sha256. Each cluster renders from the tree of its own pin, so a change to one
cluster's pin moves that cluster alone. The component renders
upstream's own install tree from it, the files `go run ./cmd/ate-setup deploy ate-system`
would apply. The commit and every image's digest on
`ghcr.io/holos-run/substrate` are the cluster's `pins.substrate`
(`pins/<cluster>.cue`), which `Substrate` reads (`components/substrate.cue`);
`Substrate` also holds the names other components dial (`substrate.cue`), and
`Kagent` (`kagent.cue`) holds the kagent controller's identity, which
Substrate trusts before kagent is installed. ate-setup needs a cluster to
render, so it is read, not run: `components/substrate/ATE-SETUP.md` maps
every step of its `deploy ate-system` to a stage here or to a step by hand
below, and is re-read on every bump.

`go generate ./...`, from the repository's root, writes the trees
(`generate.go`, `cmd/vendor-substrate`): it reads every cluster's
`pins.substrate.commit` with `cue export`, and for each commit they name
downloads GitHub's archive of holos-run/substrate at the commit and writes
exactly the vendored files, removing anything else. It removes the tree of a
commit no cluster pins, and fails when a pinned commit has no input,
`components/substrate/upstream/<commit>/kustomization.yaml`, or an input is
of a commit no cluster pins. `go mod download` cannot fetch the fork, whose
module path, `go.ate.dev/substrate`, resolves to upstream. The platform fails
before any component compiles when a cluster's pin has no tree
(`platform/platform.cue`), with a message that says to run `go generate
./...`, and CI's Render job runs it and fails when the committed trees
differ. The render reads nothing from the network.

A clone from before the tree was committed keeps the old Substrate
submodules after the pull, `holos/vendor/substrate-<commit>`, which nothing
reads now: `rm -rf holos/vendor/substrate-*`, from the repository's root.
Before the submodules were named by their commit, the checkout was
`holos/vendor/substrate` itself, which a pull cannot write the tree over
while it is there: in such a clone, `rm -rf holos/vendor/substrate` before
pulling. If it was removed after a pull that left the tree out, `git
checkout -- holos/vendor/substrate` puts the committed trees back. Before
there was one tree per commit, the tree's files were in
`holos/vendor/substrate` itself: a pull removes them, and `go generate ./...`
removes any it left.

The component is a pipeline, one artifact of four stages:

1. **Input.** A `Command` generator runs `kubectl kustomize
   --load-restrictor LoadRestrictionsNone` on
   `components/substrate/upstream/<commit>/kustomization.yaml`, the input of
   the cluster's pin, whose paths name that commit's tree. There is one input
   per pinned commit, so a commit that adds or drops a file changes no
   cluster on another commit. It lists
   `manifests/ate-install/base` and the files ate-setup applies on their
   own: the three CRDs and the controller's RBAC, the pod certificate
   controller, the SandboxConfig admission policy and `gvisor-default`, the
   egress gateway, and the Kubernetes Secrets credential provider and its
   namespace policy. It also makes ConfigMap `substrate-db-setup` from
   `pkg/postgressetup/setup.sql`. Upstream's bundled PostgreSQL is not
   listed.
2. **CUE.** A `Resources` generator makes what ate-setup creates
   imperatively, and the platform's additions (below), and on a cluster that
   runs the microVM class its SandboxConfig, from upstream's template at the
   pin, and its pool (The microVM class, below).
3. **Patches.** A `Kustomize` transformer reproduces ate-setup's render: the
   router's allowed SPIFFE IDs, the IdP's issuer, the API server's bootstrap
   owners and config hash, the egress gateway's credential provider flags,
   which ate-setup splices over a YAML comment kustomize drops, the Envoy
   image in place of `${ENVOY_DATAPLANE_IMAGE}`, the GKE image credential
   provider removed from atelet, the private root added to its trust, the
   GKE PodMonitoring, the bundled database's NetworkPolicy and the
   credential provider's cluster-wide Secret reader binding dropped, the
   object store plugin on S3, `ate-system` privileged, and both namespaces
   `Delete=false`. Every container
   patch tests the container's name at its index first, so a reordered
   upstream manifest fails the render rather than patching the wrong
   container. Its `images` field rewrites every
   `ko://go.ate.dev/substrate/cmd/<path>` to
   `ghcr.io/holos-run/substrate/<name>@<digest>`.
4. **Slice.** `holos kubectl-slice` writes one file per resource.

Two validators fail the render if the vendored tree's recorded commit is not
`Substrate.commit`, or if a `ko://` image, a `${...}` image placeholder, the GKE
collector address, a PodMonitoring or a `gcs` storage backend survives.

What it runs, in `ate-system` unless named:

- **The control plane.** The API server (two replicas), the IdP (two), the
  controller, the Envoy router, the egress gateway, the credential
  provider, and atelet on every worker; the pod certificate controller in
  `podcertificate-controller-system`, which publishes the three
  ClusterTrustBundles every Substrate pod projects. Every image is pulled
  anonymously from `ghcr.io/holos-run/substrate` by digest; no
  ServiceAccount has a pull secret. Substrate registers no admission
  webhook, only the CEL ValidatingAdmissionPolicy `sandboxconfig-assets`.
- **The namespace.** `ate-system` is privileged, since atelet mounts host
  paths under `/var` and `/dev`, and stays out of the mesh: Substrate runs
  its own mutual TLS on pod certificates, and upstream's default-deny
  NetworkPolicies hold at the application ports. It and
  `podcertificate-controller-system` carry
  `argocd.argoproj.io/sync-options: Delete=false`: they hold the key pools,
  which are not in git, and the database, so deleting the Application or
  pruning the namespace never takes them.
- **Its configuration.** `ate-api-authentication` trusts the cluster's
  ServiceAccount tokens for audience `api.ate-system.svc`, with the issuer
  from `Cluster.serviceAccountIssuer` (`https://<control plane address>:6443` on
  treasury, the control plane endpoint, as the discovery document gives
  it) and the pod's own CA and token files, since Talos answers anonymous
  discovery with a 401. `ate-api-config` sets the log level `info`.
  `ate-api-server-envvars` has the roles, the actor JWT issuer
  `https://idp.ate-system.svc` and the snapshot location `s3://substrate/`.
  `ate-otel-config` sets every exporter to `none` and logs to `console`:
  there is no collector. Each workload's pod template carries
  `holos.run/config-hash`, a short digest of what it reads of these: the API
  server's of its four ConfigMaps, the connection strings' template and the
  OpenTelemetry settings; ate-controller's, atelet's, the router's and the
  egress gateway's of the OpenTelemetry settings; the credential provider's
  of its namespace policy and the OpenTelemetry settings. A change in git to any
  of them rolls its readers.
  It does not cover the generated passwords, nor the router's and the egress
  gateway's Envoy ConfigMaps, which come from upstream's tree (Bumping the
  pin, below).
- **The database.** CloudNativePG `Cluster` `substrate-db`, which kagent
  shares with roles and a schema of its own: one instance, 10Gi on
  `ceph-rbd`, PostgreSQL 18.6 pinned by image, `enablePDB: false`,
  `Prune=false,Delete=false`, superuser access on with the generated
  `substrate-db-superuser` (username `postgres`), and `initdb` making
  database `substrate` owned by `substrate`, a login nothing uses. Its
  serving certificate is `Certificate` `substrate-db-server` from the
  `private-ca` ClusterIssuer, so clients verify it against the private root
  every namespace has, which lasts as long as the cluster; CloudNativePG's
  own CA would be renewed every three months under clients that load it
  once. The API server mounts the `private-ca` ConfigMap where upstream
  mounts Secret `postgres-server-ca`.
- **Its roles.** Job `substrate-db-setup` runs upstream's `setup.sql` with
  psql as the superuser, in one transaction, with the role names, schema
  and passwords as psql variables, as ate-setup does for its bundled
  database: roles `substrate_owner` and `substrate_readwrite`, login users
  `substrate_owner_user` and `substrate_readwrite_user` with the passwords
  in the generated `substrate-db-users`, and schema `substrate`. Every
  statement converges, so it is an Argo CD `Sync` hook, run on every sync
  and deleted once it succeeds; not `PostSync`, which waits for the API
  server to be Healthy, which it cannot be without its roles. It waits for
  the database itself. The API server runs its migrations through the
  owner's connection.
- **The connection strings.** `ExternalSecret`
  `ate-api-server-secret-envvars` templates both DSNs and the schema from
  `substrate-db-users`, through `SecretStore` `substrate-db-users`
  (`#ScopedSecretStore` with `source: "ate-system"`), `sslmode=verify-full`
  against the private root. It follows its source within the hour.
- **Snapshots.** In RustFS's bucket `substrate`, at
  `rustfs-svc.rustfs.svc:9000`, path-style, region `us-east-1`, plain HTTP:
  `rustfs` is in the mesh and `ate-system` is not, so ztunnel takes the
  connection in plaintext. Both object store plugin sidecars, the API
  server's and atelet's, read the keys from `rustfs-substrate`, copied from
  `rustfs` by `SecretStore` `rustfs`. On a cluster that runs the microVM
  class, atelet reads its assets with the same key from a bucket of their
  own, `substrate-assets`, which that key may read and not write (The microVM
  class, below).
- **The router.** Mutual TLS on 8443 (Service `atenet-router:443`), which
  accepts a client certificate from the pod identity signer whose SPIFFE ID
  is on `--ingress-allowed-spiffe-ids`, exactly: the Substrate shim's
  gateway's, `AteGateway.spiffeID`
  (`spiffe://cluster.local/ns/substrate-shim/sa/ate-gateway`), kagent's
  controller's, `Kagent.controller.spiffeID`, `kubectl ate proxy`'s,
  `Substrate.proxyClient.spiffeID`
  (`spiffe://cluster.local/ns/ate-system/sa/atenet-client`), and, on a
  cluster that puts it on the apps' request path, machines-api's. The shared
  `ingress` gateway is not on the list. A client with no
  certificate, or one not on the list, fails the handshake. The router
  strips `ate-target-actor` before the actor sees the request.
- **`kubectl ate proxy`.** `kubectl ate proxy actor <name> -a <atespace>`
  forwards a local port to an actor through the router. It presents a pod
  certificate for ServiceAccount `atenet-client` of `ate-system`, which no
  pod runs as: the client creates a `PodCertificateRequest` in `ate-system`
  for it, and the podidentity signer takes the identity from the request
  alone. Whoever may create `PodCertificateRequests` in `ate-system` may so
  mint any identity there, ate-api-server's and atelet's included, and only
  cluster admins and Argo CD's application controller, that is, whatever
  merges to main, may: so the identity admits no one the router should not
  trust, and it is on every cluster's list. The ServiceAccount is read from
  `internal/ateclient/router.go` at the cluster's pin. A bump that renames it
  renders the new identity on the list, and `TestRouterAdmitsProxyClient`
  then fails until its `proxyClientID` is updated by hand (Bumping the pin,
  below).
- **Owners.** The API server's bootstrap owners are the `ate-client` ksa,
  the Kubernetes service account `ate-system/ate-client`
  (`system:serviceaccount:ate-system:ate-client`), and kagent's controller.
  The ate-client ksa token is a standard Kubernetes service account token
  for that ksa, with the audience `api.ate-system.svc`; it is what `kubectl
  ate` authenticates with when it is given no `--token-file`. Anyone who can
  mint an ate-client ksa token, which takes `create` on
  `serviceaccounts/token` in `ate-system`, is a global owner of Substrate:
  only cluster admins, from the laptop. To mint one for `--token-file`:

  ```sh
  export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
  kubectl -n ate-system create token ate-client --duration=1h --audience=api.ate-system.svc > ate-client.token
  ```

  A token with any other audience is refused with `invalid bearer token`.
  The [glossary](../docs/glossary.md) defines these terms.
- **Egress.** The egress gateway's ext-proc names the bundled provider,
  `k8s.io` at `k8s-credential-provider.ate-system.svc:50051`, whose
  namespace policy, in git, lets atespace `kagent` resolve Secrets in
  namespace `kagent`, and no other atespace any. Upstream binds the
  provider's Secret reader ClusterRole cluster wide, so it could read every
  Secret in the cluster; the component drops that ClusterRoleBinding and
  keeps the ClusterRole. Each namespace in the policy's `allowedNamespaces`
  gets a RoleBinding of that ClusterRole to ServiceAccount
  `ate-system/k8s-credential-provider`, rendered by the component that owns
  the namespace (`kagent` for `kagent`), so the provider reads Secrets only
  where an atespace may resolve them.
- **The worker pool.** `WorkerPool` `gvisor` in the privileged namespace
  `ate-workers`: three workers of `ateworker-gvisor` by digest, on the
  nodes labeled `holos.run/nodepool: general`, with the class default
  `gvisor-default`, whose gVisor build atelet fetches from `gs://gvisor`
  anonymously. It carries `kagent.dev/worker-pool-namespace: kagent` and
  `kagent.dev/worker-pool-name: gvisor`, which kagent's generated
  ActorTemplates select on. ate-controller creates its ServiceAccount,
  `ateworker`. On a cluster that runs the microVM class, `WorkerPool`
  `microvm` is beside it (The microVM class, below).

#### Bringing Substrate up

Three things have no declarative form and are done by hand, in this order. A
cluster that does not name `substrate` skips all three (Adding a cluster,
above).

**The key pools**, once per cluster, after Argo CD has synced the
namespaces. They are the root of every pod identity, actor token and MITM
certificate: ate-setup creates them as Secrets that Argo CD does not track,
so it never prunes them, and that never pass through the Secrets Manager.
Until they exist the pods that project them wait in ContainerCreating and
the Application is Progressing, and `Degraded` once its Deployments pass
their ten-minute progress deadline; the kubelet retries within about two
minutes of their creation. Each command creates only what is missing, so a
second run changes nothing. ate-setup uses `KUBECONFIG`'s current context
(`--context` to choose), and `go run` builds it, about a minute the first
time. It builds from the fork's whole source at the pin, which
`holos/vendor/substrate/<commit>` does not hold: `go run
./cmd/vendor-substrate -source -cluster $cluster`, from the repository's
root, extracts GitHub's archive of the commit the cluster pins into the
cache directory `tidepool.sh up` uses too, `holos/substrate/<commit>` in the
user's cache directory, once, and prints the directory. Without `-cluster`
it takes the commit every cluster pins, and fails when they pin more than
one. Fetch it before the ten minutes start.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl get ns ate-system podcertificate-controller-system   # synced
src=$(go run ./cmd/vendor-substrate -source -cluster $cluster)   # from the repository's root: the fork at the pin
cd "$src"
go run ./cmd/ate-setup create podcertificate-controller-cas  # service-dns-, pod-identity-, postgres-ca-pool
go run ./cmd/ate-setup create jwt-authority-pool             # actor-id-jwt-pool
go run ./cmd/ate-setup create actor-id-ca-pool
go run ./cmd/ate-setup create actor-id-ca-certs              # from actor-id-ca-pool, so after it
go run ./cmd/ate-setup create egress-mitm-ca-pool
kubectl get clustertrustbundles -l podcert.ate.dev/canarying=live   # podidentity, postgres, servicedns
kubectl -n ate-system rollout status deploy/ate-api-server
```

**The demo atespace** and **its actors**, through the API with `kubectl
ate`, built from the same commit. Atespaces, actor templates and actors are
API objects in Substrate's database, not Kubernetes resources. `kubectl
ate` port-forwards to Service `api` and, without `--token-file`, mints an
ate-client ksa token itself (Owners, above). The demo has two templates, `echo` and `other`,
which differ only in `WHOAMI_NAME`, and an actor of each: the router strips
`ate-target-actor` and an actor has no variable naming it, so each answers
with its template's name, as `Name:`, above the request headers it
received. Templates are immutable; to change one, delete and re-create it.

The image is `traefik/whoami` v1.12.0, copied by digest into the public
`demo/echo` repository in Quay, which keeps the digest, so a rebuilt Quay
is refilled with the same pin. atelet pulls actor images itself, with
go-containerregistry, not through containerd, so the workers' Talos trust
store does not reach it: the component mounts the namespace's `private-ca`
ConfigMap into atelet at `/etc/ssl/private-ca` and sets `SSL_CERT_DIR` to
`/etc/ssl/certs:/etc/ssl/private-ca`, as argocd-server and the platform controller
do, which keeps the image's public roots. Go reads them once, at start, so
after a rebuild with a new root, restart atelet
(`kubectl -n ate-system rollout restart ds/atelet`). On a cluster whose
registry is plain, on `localhost`, as tidepool's is, the demo's image is
pushed to the plain registry as `localhost:5001/demo/echo`, and atelet reaches
it by the rewrite The plain registry, above, describes. `docker pull` then
`docker push` sends only the host's platform, under a digest of its own
(`sha256:80f8bb74…` for whoami v1.12.0 on amd64, where the index is
`sha256:c4717a8d…`), so the template names the digest the push printed, or the
image is copied whole with a tool that keeps the index.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
go build -o ~/bin/kubectl-ate ./cmd/kubectl-ate   # in $src, the fork at the pin; ~/bin on PATH
kubectl ate create atespace demo

# Into Quay, with the controller's token. buildx copies from the client, so
# neither the daemon nor docker login is involved: the credential goes
# straight into a throwaway config, and the cluster's root is trusted through
# SSL_CERT_DIR.
digest=sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44
export DOCKER_CONFIG=$(mktemp -d)
kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' > $DOCKER_CONFIG/root.pem
tok=$(kubectl -n seabank-prj-platform get secret quay-controller-token -o jsonpath='{.data.token}' | base64 -d)
printf '{"auths":{"%s":{"auth":"%s"}}}' "quay.$domain" \
  "$(printf '%s' "\$oauthtoken:$tok" | base64 -w0)" > $DOCKER_CONFIG/config.json
unset tok
SSL_CERT_DIR=$DOCKER_CONFIG docker buildx imagetools create \
  -t quay.$domain/demo/echo:v1.12.0 docker.io/traefik/whoami:v1.12.0@$digest
rm -rf $DOCKER_CONFIG; unset DOCKER_CONFIG

image=quay.$domain/demo/echo@$digest
for a in echo other; do
  kubectl ate create actor-template -f - <<EOF
metadata: {atespace: demo, name: $a}
workerSelector:
  matchLabels: {kagent.dev/worker-pool-name: gvisor}
containers:
- name: whoami
  image: $image
  env: [{name: WHOAMI_NAME, value: $a}]
  wakeupProbe: {httpGet: {path: /health, port: 80}}
resources:
  limits: {cpuMillicores: 250, memoryBytes: 134217728}
EOF
done
kubectl ate get actor-templates -a demo   # a GOLDEN TAG for each, within a minute
for a in echo other; do kubectl ate create actor $a -a demo --template $a; done
kubectl ate get actors -a demo            # both SUSPENDED until a request wakes them
```

#### The microVM class

A cluster whose `sandboxClasses` (`clusters.cue`) name `microvm` beside
`gvisor`, marina and shipyard, runs Substrate's second sandbox class, a Kata guest on
Cloud Hypervisor, on nodes with `/dev/kvm` kept for it: the `microvm` pool of
its `talosvm.json`, tainted `ate.dev/sandboxClass=microvm:NoSchedule` and
carrying the admin label `node-restriction.kubernetes.io/sandbox-class=microvm`
that `talosvm labels` sets ([A pool for one kind of
workload](../providers/talos/README.md#a-pool-for-one-kind-of-workload)).
`Substrate.microvm` (`substrate.cue`) names what the class takes. A cluster
that does not name it renders none of this. A claim asks for the class with
`runtime.sandboxClass: "microvm"`, on a cluster that runs it, and its binding
then puts its agent and its board on a pool of the class, `microvm-<claim>`
(A claim's runtime, under Projects, below).

- **The SandboxConfig.** `microvm`, cluster-scoped, the class default:
  upstream's `manifests/ate-install/sandboxconfig-microvm.yaml.tmpl` at the
  pin, which `substrate.cue` embeds, with `${BUCKET_SCHEME}` as `s3` and
  `${ASSET_BUCKET_NAME}` as `substrate-assets`, as ate-setup applies it
  (ATE-SETUP.md, rows 4a and 21). It names four files per architecture,
  Cloud Hypervisor, virtiofsd, the Kata kernel and the Kata root image, each
  at `s3://substrate-assets/microvm-assets/<arch>/<sha256>`. atelet fetches
  them through its object store plugin with the `rustfs-substrate` key and
  checks each digest before a worker of the class reports Ready.
- **The bucket.** `substrate-assets` in RustFS, its own, so that only the
  operator can change what a guest boots: atelet and ate-api-server hold the
  `substrate` bucket's read-write key for snapshots, and assets in that bucket
  would be theirs to overwrite. (The object store plugin refuses only an
  object named like a snapshot or a tag, `.../atespaces/<a>/actors/<uid>/snapshots/<n>`
  or `.../atespaces/<a>/tags/<uid>`, `pkg/assetfetch/assetfetch.go`, so the
  same bucket would have worked.) `rustfs` registers it with a key of its own,
  `rustfs/rustfs-substrate-assets`, which only the operator uses, and lets
  the `rustfs-substrate` key read it and not write it (RustFS, above).
- **The pool.** `WorkerPool` `microvm` in `ate-workers`: two workers of
  `ateworker-microvm` by digest, class `microvm`, labeled
  `holos.run/worker-pool: microvm` for a template's `workerSelector`, on the
  admin label alone, not `holos.run/nodepool`. ate-controller places a
  microVM worker by the `ate.dev/kvm` resource, which atelet advertises on
  the general workers too, and adds the toleration of the taint itself, so
  the selector is what keeps the workers on the microvm nodes;
  `holos/rendertest` fails `go test` if a pool of the class selects anything
  else. It is a pool to test the class on. Each worker reports its whole node
  as its capacity, as the gVisor pool's do, so another pool on the same nodes
  overcommits them: once a claim's own pool takes the nodes, this one goes
  to zero. A template that selects no pool may have its golden snapshot cut
  here, and then crashes on every restore (the CRNG, below), so the demo and
  project templates select the gVisor pool by the label kagent reads it by,
  `kagent.dev/worker-pool-name: gvisor`; an actor that has a snapshot keeps
  its class.

**The assets** are staged by hand, from a checkout, once per cluster, again
after a rebuild that lost the bucket, and after a bump whose template names
new digests, before it is applied. Nothing in the cluster reaches GitHub or
holds the key that writes the bucket. The script downloads Kata's two
static archives and Cloud Hypervisor's static binary at the versions ate-setup's
`steps/microvm.go` names at the cluster's commit, takes the four files out as
ate-setup does, checks each sha256 against the template, uploads what the
bucket lacks through a port-forward to RustFS with `rustfs-substrate-assets`'s
key, and reads each back. It downloads about 1.8 GB for both architectures;
`-w <dir>` keeps them for another run. It needs curl 8, zstd, GNU tar, jq, cue
and kubectl.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
components/substrate/stage-microvm-assets.sh $cluster    # from holos/; amd64 and arm64
kubectl -n ate-workers get workerpool microvm            # READY 2, RESOLVED True
kubectl -n ate-workers get pods -l ate.dev/worker-pool=microvm -o wide   # the microvm nodes only
```

**Checking it** takes an actor of the class in an atespace of its own,
`microvm-test`, whose image answers with the guest's kernel, since nobody can
exec into an actor: busybox's `httpd`, with a CGI script the container
writes at start. The template selects the pool by its label. It reads one
byte of `/dev/random` before it serves, which waits for the guest's CRNG
(below), and counts the requests it has served in its root file system, which
a MEMORY snapshot keeps, so a restore shows where it was:

```sh
kubectl ate create atespace microvm-test
kubectl ate create actor-template -f - <<'EOF'
metadata: {atespace: microvm-test, name: uname-seeded}
workerSelector:
  matchLabels: {holos.run/worker-pool: microvm}
containers:
- name: uname
  image: docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
  command:
  - /bin/sh
  - -c
  - |
    set -e
    head -c 1 /dev/random >/dev/null
    mkdir -p /www/cgi-bin
    cut -d" " -f1 /proc/uptime >/www/seeded-at
    date -u +%Y-%m-%dT%H:%M:%SZ >/www/started
    cat >/www/cgi-bin/info <<'CGI'
    #!/bin/sh
    printf 'Content-Type: text/plain\r\n\r\n'
    echo "uname -a: $(uname -a)"
    echo "/proc/version: $(cat /proc/version)"
    echo "started: $(cat /www/started)"
    echo "uptime: $(cut -d' ' -f1 /proc/uptime)s"
    echo "crng ready at uptime: $(cat /www/seeded-at)s"
    n=$(($(cat /www/count 2>/dev/null || echo 0) + 1))
    echo "$n" >/www/count
    echo "requests served: $n"
    CGI
    chmod 755 /www/cgi-bin/info
    exec httpd -f -p 80 -h /www
  wakeupProbe:
    httpGet: {path: /cgi-bin/info, port: 80}
    timeoutSeconds: 120
resources:
  limits: {cpuMillicores: 1000, memoryBytes: 536870912}
snapshotConfig:
  preferredFidelity: SNAPSHOT_FIDELITY_MEMORY
EOF
kubectl ate get actor-templates -a microvm-test   # a GOLDEN TAG within seconds
kubectl ate create actor uname-seeded -a microvm-test --template uname-seeded
```

Then, from the `router-test` pod of Checking Substrate, below, with `$c` and
`$id` as there, each request wakes the actor if it is suspended:

```sh
get() { kubectl -n substrate-shim exec router-test -- sh -c \
  "curl -sS $c $id -H 'ate-target-actor: microvm-test/$1' https://atenet-router.ate-system.svc/cgi-bin/info"; }
get uname-seeded                     # Linux actor 6.18.62, Kata's kernel, not the node's 6.18.65-talos
kubectl ate suspend actor uname-seeded -a microvm-test --mode sync
kubectl ate resume actor uname-seeded -a microvm-test
get uname-seeded                     # requests served: one more than before, and one for the probe
kubectl ate suspend actor uname-seeded -a microvm-test --mode sync
kubectl ate create tag t1 --actor uname-seeded -a microvm-test
get uname-seeded; get uname-seeded   # the count moves on
kubectl ate revert actor uname-seeded -a microvm-test
get uname-seeded                     # the count of the first request after the tag again
kubectl ate create actor from-t1 -a microvm-test --template uname-seeded --tag t1
get from-t1                          # the same count, from the tag
```

On the garage's Xeon E5-2670s, which have no RDRAND or RDSEED, Kata 4.3.1's
guest kernel, which has no virtio-rng driver, has not made its CRNG ready by
the time the template's golden snapshot is cut, about 1.5 s after boot,
unless the workload waits for it. Every restore of such a snapshot then fails
and the actor is `ACTOR_STATE_CRASHED`: the worker reseeds the guest's CRNG
after a restore, and the kernel refuses `RNDRESEEDCRNG` with `ENODATA` while
it is not ready (`while reseeding guest CRNG: agent ReseedRandomDev: ...
ENODATA: No data available`, in `kubectl ate get actor <name> -a <atespace> -o
yaml`). The same template without its first line does this on the first
request. The read of `/dev/random` blocks until the kernel's jitter entropy
has made the CRNG ready, about 2 s after boot here. Whether the platform
relies on that, or on a guest kernel or hardware that seeds itself, is
milestone-a-machine-boots-on-marina's to decide (Self_Hosted_Machines).

The actors run until suspended: Substrate suspends nothing on its own.
Suspend them when done, or delete them, their templates, `t1` and the
atespace.

#### Bumping the pin

A new pin is a fork commit whose images `publish-images.yaml` has published to ghcr.io
([docs/forks.md](../docs/forks.md)). Each cluster renders from the tree of its
own pin, `vendor/substrate/<commit>`, so a bump is one pull request per
cluster, in rollout order: marina, treasury, shipyard, then ate1, and then
any cluster still on the old commit, each healthy before the next pull
request. The first copies the component's input to the new commit, and each
changes one cluster's pins, runs `go generate ./...`, and renders. From
`holos/`, with `$old` the old pin, `$new` the new one and `$cluster` the
cluster to move:

```sh
old=                                              # the old pin, a full commit
new=                                              # the new pin, a full commit
cluster=                                          # the cluster to move
# the first cluster only: the input of the new commit, with every path on its tree
mkdir components/substrate/upstream/$new
sed "s|vendor/substrate/$old/|vendor/substrate/$new/|" components/substrate/upstream/$old/kustomization.yaml >components/substrate/upstream/$new/kustomization.yaml
# pins/$cluster.cue: substrate's commit, version, and every digest from the publish
# run's references, and the comment above them
(cd .. && go generate ./...)                      # writes vendor/substrate/$new
git diff --stat --no-index vendor/substrate/$old vendor/substrate/$new   # what moved in the fork's files
# components/substrate/ATE-SETUP.md: walk steps/deploy.go at $new again, change what
# moved, in upstream/$new/kustomization.yaml or in the component, then the line numbers
# and the pin at its top
./render.sh
git status --short deploy                         # only deploy/clusters/$cluster
git diff deploy/clusters/$cluster/components/substrate
git add pins/$cluster.cue vendor/substrate components/substrate deploy
```

In the pull request that moves the last cluster off `$old`, `go generate
./...` removes `vendor/substrate/$old`, and it fails until the old input goes
too: `git rm -r components/substrate/upstream/$old`. It also fails when a
pinned commit has no input, and the render refuses a pin with no tree, each
with a message that says what to do (`cmd/vendor-substrate`,
`platform/platform.cue`). The component's CUE, its patches among it, is the
same for every commit, so a change the new commit needs has to render the
clusters still on the old one too: make it depend on `Substrate.commit` until
the last cluster moves.

If the new tree renames `routerClientServiceAccount` in
`internal/ateclient/router.go`, the ServiceAccount `kubectl ate proxy`
presents a certificate for, the render puts the new identity on the router's
allowed list by itself, and `holos/rendertest`'s `TestRouterAdmitsProxyClient`
fails. That is deliberate: update `proxyClientID` in
`holos/rendertest/router_test.go` by hand, so that a person reviews the
identity every cluster's router newly admits.

On a cluster that runs the microVM class, the SandboxConfig `microvm` is the
new tree's template. If the bump's diff changes its digests, stage the new
files with the new tree (The microVM class, above) before the bump is
applied: until they are in the bucket, no worker of the class reports Ready.

The component's patches name containers of the tree by index and name, and
fail the render when the new tree moves one. If a change cannot render for a
cluster that is to be destroyed, that cluster is taken out of the render
instead, its committed tree under `deploy/clusters/` stays as it is, and the
render check in CI is told to skip it.

A kagent bump goes with it, since kagent's replace names the Substrate
pin ([docs/forks.md](../docs/forks.md), Rebasing on upstream). `$version` is
the new `Kagent.version` and `$kagent` a checkout of the fork at its commit:

```sh
# pins/$cluster.cue: kagent's commit, version, the two chart digests and the two image
# digests, and upstream.release with the harness and guest digests, from that release's
# chart
mkdir -p components/kagent/vendor/$version
cp $kagent/go/core/pkg/postgressetup/setup.sql components/kagent/vendor/$version/
./render.sh   # pulls both charts at the version
git status --short deploy                                          # only deploy/clusters/$cluster
git diff deploy/clusters/$cluster/components/kagent deploy/clusters/$cluster/components/kagent-crds
git add pins/$cluster.cue components/kagent components/kagent-crds deploy
# Once no cluster pins the old version, with $old its value:
git rm -r components/kagent/vendor/$old components/kagent-crds/vendor/$old
```

kagent's harness images move with it, so a claim's agent image is rebuilt on the
new `claude-harness` and pushed to its cluster's Quay before the bump is applied
or merged (Building the Planboard images, below). Without it, the claim's new
`Harness` revision cannot cut its golden and its Agents read not Ready.

If the bump's diff changes ConfigMap `atenet-router-envoy-config` or
`atenet-egress`, the Envoy bootstrap upstream ships, as the 2026-11-25 bump
does to both, restart their readers once Argo CD has synced it, since no hash
covers them:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n ate-system rollout restart deploy/atenet-router deploy/atenet-egress
```

Test the bump on `$cluster` before it merges with automation paused on the
root `argocd-apps` **and** on `substrate`, `kagent-crds`, `kagent` and each
claim's `product-planboard-<claim>`, whose render has the claim's pools, and
keep the root paused until the merge: the root renders the children's
`syncPolicy`, so restoring it alone re-applies `automated` to them and
`selfHeal` puts the old pins back within a poll. A merge of a kagent
bump reaches `$cluster` alone, whose tree is the only one it changes (Versions,
above), so the others need no pausing. A Substrate bump changes every cluster's
tree, so pause them all before the merge and roll them one at a time. If `$cluster` is not paused, it
gets the whole bump in one unordered sync. The same goes for merging a revert.
An edit of the component beside the pins reaches every cluster that takes it,
so `git status deploy/` names the cluster alone, or each cluster it names is
rolled as this one is. Apply the renders
server-side as `argocd-controller` with Argo CD's tracking-id annotations,
then restore all of them after the merge. Substrate's skew policy
(`docs/reference/version-skew-policy.md`) fixes the order within its render,
which one Argo CD sync does not keep: the pod certificate controller, then
`ds/atelet` and its rollout, then every `WorkerPool` and its workers, then
ate-api-server and ate-idp-server, then the CRDs and ate-controller, then
everything else, and `kagent-crds` and `kagent` after that. A move back is the
same list reversed, except that the schemas stay as they are, and the pools roll
at ate-controller first and then on the image. A worker must not be newer than its node's atelet, and
ate-api-server not newer than any worker. The 2026-11-25 bump adds a reason: the
new ate-api-server sends an execution UID with every run and restore (upstream
#3735), which upstream says to move atelet and the workers first for. The policy
has an older one refuse a field it does not know; the code at `94e0a26a` ignores
it. A CRD gets no tracking id: Argo CD leaves every CRD without one, and one
added by hand reads `OutOfSync` until the first sync takes it off, as
`workerpools`, `sandboxconfigs` and `csidriverconfigs` did on the 2026-11-06
bump. For the same reason a CRD that a bump drops, as the 2026-12-09 bump drops
`csidriverconfigs`, stays on the cluster until someone deletes it. The role Jobs, and `product-planboard-<claim>`'s Job, are Sync hooks, so a
hand apply leaves them out and they run at the first sync after the merge. While it is paused,
each Application reads `OutOfSync`. One whose last sync operation failed reads
`Degraded` as well, and the root with it, however long ago that failure was:
`kagent`'s stale one did this on the 2026-11-06 bump, from the moment the
placeholder `WorkerPool` moved. It clears with that Application's next
successful sync.

The workers roll twice when a bump changes their pod template: once on the
image, and again when ate-controller is upgraded, since ate-controller renders
the template. The 2026-11-06 bump did, with new capability sets (upstream
#2428), and the 2026-11-25 bump does, with `IPC_LOCK` added (#3983) and no
ServiceAccount token (#3466), in both directions, so the pools, `kagent/gvisor`
and each claim's included, move to the new image before ate-controller. A
worker reads Ready only once ate-api-server has accepted its sandbox runtimes
(#3414), which waits for its node's atelet. Anything that checks a worker or
touches an actor waits for the second roll. `rollout status` says done until
ate-controller reaches the pool, so read the pods. A gVisor worker then lists 10
capabilities, `IPC_LOCK` among them, with no `MKNOD`, `SETPCAP`, `SYS_CHROOT` or `SYS_PTRACE`, and `false` for
the token:

```sh
kubectl -n ate-workers get pod <worker> \
  -o jsonpath='{.spec.containers[0].securityContext.capabilities.add}{"\n"}{.spec.automountServiceAccountToken}{"\n"}'
```

A Substrate bump rolls every worker, and an actor whose worker goes away is
`ACTOR_STATE_CRASHED`, which the router does not resume. Substrate does not
suspend it. The worker gives an actor 30 minutes, and only one that handles
`SIGTERM` without exiting gets them: Planboard's board exits at once. So suspend
every running actor first, the board included, and check that it is suspended. On a
bump that keeps
old snapshots restorable, `kubectl ate revert actor <name> -a <atespace>` puts
it back to its latest snapshot, suspended, and the next request resumes it, so
suspend what matters first.

The 2026-12-09 bump, to v1.1.0-rc.1, keeps gVisor's: `v7` stays Enabled, and
on shipyard the demo actors, suspended before the workers rolled, resumed after
it. It drops the microVM SandboxConfig's `v2` for `v3` (Kata 4.4.0, Cloud
Hypervisor v53.1), so an actor suspended on `v2` resumes without its memory: it
starts again, with its files. Tell the owners first. Only the microVM pools roll
a second time on it, since `MKNOD` leaves their template. ate-api-server adds
three migrations, which a move back leaves, so dump the database before that
step:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n ate-system exec substrate-db-1 -c postgres -- pg_dump -Fc -d substrate > $cluster.dump
```

The 2026-12-10 bump, to v1.1.0-rc.2, changes only images: no SandboxConfig,
CRD, migration or template changes, so it stages no microVM assets and every
pool rolls once. Suspend the running actors first, as for any bump. The new
images do change behavior: the actor DNS relay answers FORMERR to a query with
a compressed name, trailing bytes or more than one additional record, and
podcertcontroller takes optional client flags whose defaults keep what it did.

On a cluster that Kargo promotes to, pausing the root is not enough: Kargo
starts the root's syncs itself. Turn auto-promotion off as well
([docs/bootstrap-and-break-glass.md](../docs/bootstrap-and-break-glass.md),
Freeze), before the root, and back on last. A bump now reaches every cluster at
the merge, so pause each one that syncs by itself before it.

The 2026-11-25 bump keeps them, as far as the source says: no gVisor version,
OCI spec, snapshot manifest or image cache layout changes, and no gVisor change
is marked breaking. Nobody has restored one across it, so prove it before relying on it: on a demo
actor suspended before the workers roll and resumed after the second roll, on a
new actor from an old template, which restores the old golden, and on a
VOLUMES snapshot such as a kagent session's. Recut as below if one crashes.

A bump can break that, which its upstream `Breaking change` notes say. The
2026-11-06 bump did: upstream #3533 and #3457 change a gVisor sandbox's mounts,
so a MEMORY snapshot taken before them, a golden included, does not restore.
`runsc restore` fails, the actor goes `CRASHED`, and no API restores such a
snapshot without its memory. So `revert actor` only returns to the same
snapshot, suspending first only writes another, and a new actor from an old
template restores the old golden and crashes. Recut instead, after the last
worker roll: delete the actors and their templates, re-create the templates,
wait for each one's golden, and re-create the actors. Whatever an actor held
is lost. Moving back past it, to `holos-2026-10-30`, needs the same recut, since
a snapshot taken on the new workers does not restore on the old ones. For the
demo actors, which Substrate, above, then re-creates:

```sh
for a in echo other; do
  kubectl ate delete actor $a -a demo
  kubectl ate delete actor-template $a -a demo
done
```

atelet keeps an image cache under `/var/lib/ate/image-cache` on each node
with a layout version, and refuses to start on an older layout ("image
cache ... has layout version "2" and this atelet supports "3", so delete it
once no actor runs on this node"). The 2026-10-30 bump moved it from 2 to
3 (upstream #2392), and the 2026-11-06 and 2026-11-25 bumps left it there. When
it moves, the
DaemonSet stalls, one node at a time, on a crash-looping atelet. On each such
node, with no actor running there,
delete the directory from a privileged pod with the host path mounted and
delete the atelet pod; atelet re-creates the cache and pulls what it needs:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n ate-system apply -f - <<'EOF'
apiVersion: v1
kind: Pod
metadata: {name: cache-reset, namespace: ate-system}
spec:
  nodeName: <node>
  restartPolicy: Never
  containers:
  - name: rm
    image: curlimages/curl:8.14.1
    securityContext: {privileged: true, runAsUser: 0}
    command: [sh, -c, 'cat /host/image-cache/version; rm -rf /host/image-cache && echo deleted']
    volumeMounts: [{name: ate, mountPath: /host}]
  volumes: [{name: ate, hostPath: {path: /var/lib/ate, type: Directory}}]
EOF
kubectl -n ate-system wait pod/cache-reset --for=jsonpath='{.status.phase}'=Succeeded
kubectl -n ate-system logs cache-reset && kubectl -n ate-system delete pod cache-reset
kubectl -n ate-system delete pod -l app=atelet --field-selector spec.nodeName=<node>
```

The render refuses a `Substrate.commit` that is not the vendored tree's, and a
`ko://` image the `images` field does not know, which is what a new
component in upstream's tree looks like. Add its name to `KoImages`
(`components/substrate/substrate.cue`), its digest as an optional field of
`#Pins` (`pins/pins.cue`), which becomes required once every cluster has it, and
the digest itself to the cluster's file. An image a new tree drops turns optional
the same way. A new
flag ate-setup appends, a new file it applies on its own or a new
ConfigMap key does not fail the render; only the re-read finds it. A
schema change is migrated by ate-api-server on start, through the owner's
connection.

kagent's schema is not always. A new file under
`go/core/pkg/migrations/core/` is migrated by the controller on start, as
`000002_runtime_bootstrap.sql` is on the 2026-11-06 bump and
`000003_session_revert_operation.sql` on the 2026-11-25 bump, but kagent has also
changed `000001_initial.sql` in place: the 2026-10-30 bump added four columns
to `runtime_revision` there (`actor_template_spec_digest`, `golden_retries`,
`golden_failure_uid`, `golden_failed_at`). A schema migrated by the old
controller is at version 1 already, so the new controller runs nothing and
the columns stay missing. Compare the fork's `000001_initial.sql` with the old
pin's on every kagent bump; when it changed, drop and re-create the
`kagent` schema and sync `kagent`: the `kagent-db-setup` Job, a Sync hook,
re-creates the roles and the schema (every statement converges), and the
controller migrates on start. Every session, memory and revision kagent
holds in the schema is lost; the `Agent`, `Harness` and `ModelConfig`
objects in `kagent` are not, and the controller reconciles them again.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n ate-system exec substrate-db-1 -c postgres -- psql -d substrate \
  -c 'drop schema kagent cascade'
argocd app sync kagent
```

The old controller keeps running until the sync rolls it; a pod of it
started between the drop and the sync fails on the missing schema and is
restarted.

A move back does not undo a migration, so the old controllers start on the new
schemas. From the 2026-11-25 bump they can. Substrate's schema does not change
between the two pins, and its server drops a stored field it does not know.
kagent's controller at `3af6ae59` finds nothing to migrate on a schema at
version 3, which only allows one more value in
`runtime_instance.operation`. It cannot read a session left in that value, so
first check there is none, and delete any that is:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n ate-system exec substrate-db-1 -c postgres -- psql -d substrate -At \
  -c "select id from kagent.runtime_instance where operation = 'RUNTIME_OPERATION_REVERT'"
```

#### Rotation

- **The database passwords**, `substrate-db-users`. Rotate the Secret as
  any generated one (External Secrets, above); only the role Job's pods
  name it, and they are gone once it succeeds. Then sync `substrate`
  (`argocd app sync substrate`): the ExternalSecret Argo CD re-creates
  generates new passwords, and the role Job, a Sync hook, sets them with
  `ALTER ROLE`; until then the API server keeps the connections it has.
  Force the connection strings to follow with `kubectl -n ate-system
  annotate externalsecret ate-api-server-secret-envvars
  force-sync=$(date +%s) --overwrite`, then roll the API server, which
  reads them at start: `kubectl -n ate-system rollout restart
  deploy/ate-api-server`. New connections fail between the sync and the
  restart.
- **The superuser and the initdb owner**, `substrate-db-superuser` and
  `substrate-db`: as `keycloak-db` (Keycloak, above). The instance manager
  sets the new password when the Secret changes. Only the role Job uses the
  superuser, and nothing uses the owner.
- **The key pools**: not yet; their rotation is
  Holos_Distro/substrate-bank-hardening. Deleting one makes every
  certificate or token it issued unverifiable.

None of these has been exercised on a cluster yet.

#### Checking Substrate

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# 1. Running, migrated, its database and secrets in place.
kubectl -n ate-system get pods,cluster.postgresql.cnpg.io   # every pod Running; substrate-db healthy
kubectl -n ate-system get externalsecret,secretstore        # every one SecretSynced, every store Valid
kubectl -n podcertificate-controller-system get pods
kubectl get clustertrustbundles -l podcert.ate.dev/canarying=live
    # podidentity, postgres and servicedns from the pod certificate controller,
    # and egress-mitm from ate-controller once the MITM pool exists
kubectl -n ate-system logs deploy/ate-api-server -c ate-api-server | grep -m1 'migrations ready'
kubectl -n ate-workers get workerpool,pods                  # gvisor 3/3, RESOLVED True

# 2. The router: refused without a certificate, and each actor answering an
#    allowed client by name. The client is a pod with the shim gateway's
#    identity and a pod certificate of its own, deleted afterwards.
kubectl -n substrate-shim apply -f - <<'EOF'
apiVersion: v1
kind: Pod
metadata: {name: router-test}
spec:
  serviceAccountName: ate-gateway
  automountServiceAccountToken: false
  securityContext: {runAsNonRoot: true, runAsUser: 100, runAsGroup: 101, seccompProfile: {type: RuntimeDefault}}
  containers:
  - name: curl
    image: docker.io/curlimages/curl:8.11.1
    command: [sleep, "600"]
    securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
    volumeMounts: [{name: router-client, mountPath: /run/router-client, readOnly: true}]
  volumes:
  - name: router-client
    projected:
      sources:
      - podCertificate: {signerName: podidentity.podcert.ate.dev/identity, keyType: ECDSAP256, credentialBundlePath: credential-bundle.pem}
      - clusterTrustBundle:
          signerName: servicedns.podcert.ate.dev/identity
          labelSelector: {matchLabels: {podcert.ate.dev/canarying: live}}
          path: router-ca.pem
EOF
kubectl -n substrate-shim wait --for=condition=Ready pod/router-test
c='--cacert /run/router-client/router-ca.pem'
id='--cert /run/router-client/credential-bundle.pem --key /run/router-client/credential-bundle.pem'
kubectl -n substrate-shim exec router-test -- sh -c "curl -sS $c https://atenet-router.ate-system.svc/"
                                                   # alert certificate required
for a in echo other; do
  kubectl -n substrate-shim exec router-test -- sh -c \
    "curl -sS $c $id -H 'ate-target-actor: demo/$a' https://atenet-router.ate-system.svc/" | head -1
done                                               # Name: echo, then Name: other
kubectl ate get actors -a demo                     # both RUNNING
kubectl -n substrate-shim delete pod router-test

# 3. A durable snapshot in RustFS.
kubectl ate suspend actor echo -a demo --mode sync
kubectl ate get actor echo -a demo -o yaml | grep -A1 'snapshotUri: s3://substrate/atespaces/demo/actors'
                                                   # state: SNAPSHOT_STORAGE_STATE_COMPLETED

# 4. A clean render reproduces deploy/ (Render, below).
```

The same pod under ServiceAccount `default` fails the handshake with
`alert certificate unknown`. On a new cluster Argo CD reports the
`substrate` Application Progressing until the key pools exist, and
`Degraded` if they still do not after ten minutes.

### The Substrate shim

`substrate-shim` is how a person reaches an actor: at
`https://<actor>.<atespace>.ate.treasury.bank.internal`, with a Keycloak ID
token (interview Q7 to Q9). It is plain Istio, with no controller of its own.
`AteGateway` (`components/substrate-shim.cue`) names it, and the substrate
component reads the same definition for the router's allowed list.

- **Its own Gateway.** A `RequestAuthentication` applies to every request
  its gateway sees, and refuses a bearer JWT from an issuer it does not know
  with 401 `Jwt issuer is not configured`. On `ingress` that would break
  `docker pull` from Quay, whose registry tokens are Quay's JWTs, and the
  argocd CLI. So the shim is the `Gateway` `substrate-shim/ate`, class
  `istio`, annotated `networking.istio.io/service-type: ClusterIP`: istiod
  gives it the Service `ate-istio` and no address. `ingress`'s `ate`
  listener passes every `*.ate.treasury.bank.internal` connection through to
  that Service, by SNI, with the `TLSRoute` `substrate-shim/ate` (The ingress
  gateway, above). There is no new address and no DNS change: the private
  zone's `*.treasury.bank.internal` already resolves the hosts to <gateway address>.
  Two replicas, preferably on two nodes, as `ingress` has.
- **Listeners.** One per atespace, named after it, for
  `*.<atespace>.ate.treasury.bank.internal`, terminating TLS with the
  `Certificate` `<atespace>-wildcard` from the `private-ca` ClusterIssuer:
  `demo` and `kagent` today. Each admits only `HTTPRoute`s from `ate-system`,
  where `ate-<atespace>` routes to the router's Service on 443. Being in the
  router's namespace, those routes need no `ReferenceGrant`, and no
  `ReferenceGrant` into `ate-system` exists, so no other route can reach the
  router through the gateway. A host under an atespace with no listener,
  such as `foo.nope.ate.treasury.bank.internal`, matches no filter chain and the
  connection is reset during the TLS handshake (curl exits 35). The Gateway
  sets `allowedListeners` to its own namespace, so a `ListenerSet` there can
  add an atespace, as each ProjectClaim does (Adding an atespace, below).
- **Authentication.** `RequestAuthentication` `keycloak` accepts an ID token
  from the realm's issuer for the `kubectl` client (ADR 0002), the token
  `kubectl oidc-login get-token` prints, or, on a cluster with a board, for
  a bound board's client (The board's login, below); any other bearer token
  gets 401.
  `forwardOriginalToken` is false, so Envoy removes the `Authorization`
  header once the token is verified and the actor never holds it. A request
  with no token passes this step.
- **Authorization.** `AuthorizationPolicy` `ate` allows a request only if
  the host is under an atespace with a rule, a token from the realm was
  verified, and the token's `groups` claim holds one of the atespace's
  `groups` (`AteGateway.atespaces`), `/platform/owners` for both today
  (`Keycloak.groups.owners`). A claimed atespace has an `AuthorizationPolicy`
  `project-<name>` of its own, with the same rule, and a request is allowed
  if any `ALLOW` policy on the Gateway allows it. Istio matches `hosts` as a
  plain suffix of `:authority`, so each rule lists the host with and without
  `:443`, for a client that puts the port in `Host`. Everything else, a
  request with no token included, gets 403 `RBAC: access denied`.
- **The actor.** `TrafficExtension` `ate-target-actor` is a few lines of
  Lua. It splits the host, `<actor>.<atespace>.ate.treasury.bank.internal`, and
  replaces `ate-target-actor` with `<atespace>/<actor>`, which drops any
  value the client sent. It has no phase, so istiod puts it after
  `jwt_authn` and `rbac` in the filter chain, and a refused request never
  gets the header. A host of any other shape, such as
  `a.echo.demo.ate.treasury.bank.internal`, gets 400. The router strips the
  header before the actor sees the request, so the proof of routing is which
  actor answers.
- **Mutual TLS to the router.** `DestinationRule` `atenet-router` in
  `substrate-shim`, exported to that namespace only, originates mutual TLS
  to `atenet-router.ate-system.svc.cluster.local`. The client certificate is
  a pod certificate from `podidentity.podcert.ate.dev/identity`, which the
  `ate-gateway` ConfigMap (the Gateway's `parametersRef`) projects into the
  `istio-proxy` container with `keyPath` and `certificateChainPath`, since
  the DestinationRule takes the key and the chain as two files. The router's
  serving certificate is checked against the servicedns signer's live
  ClusterTrustBundles, projected beside it, for the name
  `atenet-router.ate-system.svc`, which is also the SNI. The certificate
  carries `spiffe://cluster.local/ns/substrate-shim/sa/ate-gateway`, the
  `AteGateway.spiffeID` the router's allowed list is rendered from, for the
  ServiceAccount the Gateway's `gateway.istio.io/service-account` annotation
  names. Every replica gets its own key and certificate. The gateway's pods
  start only once the pod identity signer issues, so on a new cluster they
  wait for Substrate's key pools (Bringing Substrate up, above).
- **The namespace.** `substrate-shim` is not in ambient: the gateway is its
  own proxy, and the router is outside the mesh.
- **Client addresses.** `ingress` passes the connection through, so the
  shim, and the actor in `X-Forwarded-For`, see the `ingress` pod's address,
  not the client's.

#### Reaching an actor

From a machine that trusts the private root (The private CA, above), as a
member of `/platform/owners`. kubelogin prints the `kubectl` client's ID
token, which lasts five minutes:

```sh
TOKEN=$(kubectl oidc-login get-token --oidc-issuer-url=https://keycloak.$domain/realms/default \
  --oidc-client-id=kubectl --grant-type=device-code | jq -r .status.token)
curl https://echo.demo.ate.$domain/                                       # 403 RBAC: access denied
curl -H "Authorization: Bearer $TOKEN" https://echo.demo.ate.$domain/     # Name: echo
curl -H "Authorization: Bearer $TOKEN" https://other.demo.ate.$domain/    # Name: other
```

The actor wakes on the request, if it was suspended, before it answers.

#### Adding an atespace

1. Create the atespace in Substrate with `kubectl ate create atespace
   <name>`, as for `demo` (Substrate, above). Its name is a DNS label, the
   hosts' second label and the listener's name.
2. Add it to `AteGateway.atespaces` in `components/substrate-shim.cue`, with
   the groups, by full path, that may reach its actors:
   `<name>: groups: ["/<group path>"]`.
3. Render and commit. The sync adds its `Certificate`, its listener, its
   `HTTPRoute` and its `AuthorizationPolicy` rule. Neither the router's
   allowed list nor DNS changes.

A project's atespace takes none of these steps: its claim makes the atespace
and brings the shim's half with it, in the claim's own `Application` (Projects,
below). Between `Application`s that already exist, a broken claim holds back
only its own. A root sync, as at a bootstrap, walks the waves, and waits on a
broken claim as on any component, so it holds back the ones after it. In
`substrate-shim` that half is the `ListenerSet` `project-<name>`, which the
Gateway's `allowedListeners` admits, the `Certificate` `<name>-wildcard` and
the `AuthorizationPolicy` `project-<name>`; in `ate-system`, the `HTTPRoute`
`ate-<name>`, whose parent is the `ListenerSet`. The certificate has its own
`CertificateRequestPolicy` `project-<name>` (Approval, in The private CA,
above). The listener, the certificate and the rule are the same as a listed
atespace's, from `AteGateway.#Atespace`, and `AteGateway.claimed` lists them.
A claim may not take the name of an atespace listed in `AteGateway.atespaces`
(`Projects.reserved`).

#### Rotation

- **The gateway's client certificate** is a pod certificate, valid for 24
  hours, the signer's default, since `maxExpirationSeconds` is unset. The
  kubelet renews it before it expires and rewrites the two files; Istio's
  agent watches the files a DestinationRule names and hands Envoy the new
  pair. This has not been observed yet. To observe it, set
  `maxExpirationSeconds: 3600`, the minimum, on the `podCertificate` in the
  `ate-gateway` ConfigMap, which rolls the gateway, and repeat a request
  after an hour.
- **The router's trust bundle** is the servicedns signer's live
  ClusterTrustBundles, which the kubelet keeps current in the projected
  file. Rotating the key pools themselves is
  Holos_Distro/substrate-bank-hardening.
- **The wildcards** are renewed by cert-manager, and istiod hands them to the
  gateway as they change.
- **Keycloak's signing keys**: istiod fetches the realm's JWKS itself, with
  the private root (Istio, above), and refreshes it periodically, so a new
  realm key is picked up without a restart; a new private root needs an
  istiod restart.

#### Checking the shim

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n substrate-shim get gateway,listenerset,certificate,pods -o wide
    # ate PROGRAMMED True; a ListenerSet per claim, ACCEPTED and PROGRAMMED True;
    # every wildcard Ready; two ate-istio pods on two nodes
kubectl -n istio-ingress get gateway ingress \
  -o jsonpath='{range .status.listeners[*]}{.name} {.attachedRoutes}{"\n"}{end}'   # ate 1
# With $TOKEN as above:
curl -H "Authorization: Bearer $TOKEN" -H 'ate-target-actor: demo/other' \
  https://echo.demo.ate.$domain/ | head -1                     # still Name: echo
curl https://foo.nope.ate.$domain/                             # exit 35, no listener
# A token for a user outside the atespace's groups, such as
# svc-quay-controller, gets 403. The router refuses any other identity:
# Checking Substrate, above, step 2, under ServiceAccount default.
docker pull quay.$domain/demo/echo@sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44
    # ingress still passes Quay's own bearer tokens
```

A 401 with `Jwt verification fails` for a token that `k8s.$domain`
accepts means istiod holds no signing key for the realm. istiod fetches the
JWKS when it starts, and if Keycloak does not answer then, it keeps a key
that matches nothing until its next refresh, 20 minutes later by default
(`PILOT_JWT_PUB_KEY_REFRESH_INTERVAL`). Its log says `JWKS fetch failed for
issuer`. A bootstrap meets this when `talosvm restart` moves istiod while
Keycloak is down. On treasury's rebuild of 2026-11-02 the shim answered
again 20 minutes after the failed fetch, with no restart. To skip the wait,
restart istiod once Keycloak answers:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n istio-system logs deploy/istiod | grep 'JWKS fetch failed' | tail -1
kubectl -n istio-system rollout restart deploy/istiod
```

### kagent

kagent runs agents as Substrate actors (interview Q26), from the holos-run
fork ([docs/forks.md](../docs/forks.md)), at
`https://kagent.treasury.bank.internal` behind a Keycloak login. `Kagent`
(`kagent.cue`, and `components/kagent.cue` for the names that need the Gateway
or Keycloak) holds the names, and reads the pins from the cluster's
`pins.kagent`, and the substrate component reads the same definition for the router's allowed list, the bootstrap owners and
the credential provider's namespace policy. Two components: `kagent-crds`, the
CRD chart, and `kagent`, the main chart with the CUE-made objects beside it.

- **Pins.** The charts and the controller and UI images are the fork's, on
  `ghcr.io/holos-run/kagent`, by digest. The fork builds nothing else, so
  `config.harnessImages` (`kagent`, `claude`, `codex`) and
  `config.sandboxes.guestImage` are upstream kagent-dev's
  `v1.0.1`, the release the fork's `holos-2026-11-25` is cut from: the
  harnesses by the index digests that release's chart lists in
  `files/builtin-harness-images.json`, and the guest, which that file does
  not list, by the index digest of its `sandbox-guest:1.0.1` tag. marina's
  pin, on `holos-2026-12-16`, is cut from v1.0.2, whose backports change no
  Go harness, so it keeps v1.0.1's images, and with them the Planboard agent
  image built on the Claude harness (docs/forks.md).
  The catalog's fourth key, `release`, stays unset: the controller refuses to
  start when it is set and differs from its own version, which is the
  fork's tag. The tool server and oauth2-proxy images are the subcharts'
  defaults, by digest; oauth2-proxy's pin, the cluster's `pins.oauth2Proxy`, is
  read as `OAuth2Proxy` (`components/oauth2-proxy.cue`), which each board's login
  reads too.
- **Substrate.** `controller.substrateClientCertificate` mounts the pod
  identity certificate and the servicedns trust bundle; the controller dials
  `api.ate-system.svc:443` and `https://atenet-router.ate-system.svc:443`
  with them, and the router admits it by
  `spiffe://cluster.local/ns/kagent/sa/kagent-controller`. The namespace
  carries `ate.dev/api-access: "true"`, which the API server's NetworkPolicy
  admits. An agent's actors are in the atespace of the agent's namespace.
  kagent creates its own, `kagent`, itself, on its first agent or sandbox; a
  bound claim's is the claim's, which `project-<claim>` makes, and kagent uses
  it as it is, being among the API server's bootstrap owners (The agent,
  below). It writes each actor's egress policy itself, through the API, from
  the agent's model and `EgressPolicy` references: the model's origin with
  its key as an `ate-secret://k8s.io/default/<namespace>/<secret>/<key>`
  reference, and the controller's URL with an actor JWT. The platform writes
  no egress policy. The credential provider resolves the reference through
  the `Role` `k8s-credential-provider-model-keys` here, which lets it get
  `kagent-anthropic` by name and no other Secret: a ModelConfig names its
  key Secret and may name its own base URL, so with the whole namespace an
  agent's author could have the egress gateway send the OIDC client secret
  or a database password to a server of theirs. A model key added through
  the UI, or any other, must be added to `modelKeys` in
  `components/kagent/kagent.cue` before an agent can use it.
- **The database.** kagent shares `substrate-db`, with its own schema
  `kagent`, roles `kagent_owner` and `kagent_readwrite` and logins
  `kagent_owner_user` and `kagent_readwrite_user`. The `kagent-db-setup`
  Job, a Sync hook in `ate-system` beside Substrate's own, runs kagent's
  `setup.sql`, copied from the fork into `components/kagent/vendor/<version>/`, as the
  superuser. The two passwords are generated once in `ate-system`, as
  `kagent-db-users`, the one copy the Job reads; the connection strings in
  `kagent`, `kagent-postgres-owner` and `kagent-postgres-readwrite`, are
  templated from it through a store that may read that Secret alone, with
  `sslmode=verify-full` against the private root. The `kagent-db`
  NetworkPolicy in `ate-system` admits the controller and the Job on 5432.
  The controller runs its migrations as the owner at start; a bump that
  changes kagent's one migration in place needs the schema dropped first
  (Substrate, Bumping the pin, above).
- **Login.** The chart's oauth2-proxy, with the confidential client
  `kagent`, which a platform controller `Client` creates, and a generated
  cookie secret, combined into `kagent-oidc` by an `ExternalSecret`. A
  visitor with no session gets kagent's sign-in page, whose button goes to
  `/oauth2/start` and from there to Keycloak. oauth2-proxy forwards the ID
  token to the UI, whose nginx proxies `/api/`, `/a2a/` and `/mcp` to the
  controller, which runs in `trusted-proxy` mode and takes the user from the
  token's `email` claim without verifying it. `skip-jwt-bearer-tokens`
  admits a bearer ID token for the `kagent` client from the realm, which
  oauth2-proxy verifies itself; a `kubectl` token is refused for its
  audience, a forged one for its signature. The ID token lasts five minutes
  and the controller refuses an expired one, so `cookie-refresh` is `1m`:
  on a request to a session older than that, oauth2-proxy redeems the
  session's refresh token for a new ID token, for as long as the realm's
  SSO session lasts. `reverse-proxy` is off. The ingress Gateway passes a
  client's `X-Forwarded-*` headers through, and with `reverse-proxy`
  oauth2-proxy matches its skip-auth rules against `X-Forwarded-Uri`, so a
  request claiming `/login` would skip the login. On a cluster where a
  binding runs an agent (`Kagent.claims` in `components/kagent.cue`),
  `--allowed-group` admits `/platform/owners` and those claims' owner and
  editor groups alone, so a claim's viewer, or a user of the realm in no
  group, is refused at the login (The agent, below); elsewhere any user of
  the realm may log in.
- **Isolation.** The controller accepts any well-formed token it is handed,
  so the network keeps everyone but the proxy out. The namespace is not in
  the mesh, and each pod's NetworkPolicy admits only the hop before it: the
  controller, the UI and Substrate's egress gateway; the UI, oauth2-proxy;
  oauth2-proxy, the ingress Gateway's pods; the tool server, the controller
  and the egress gateway. Anyone who may port-forward or exec into `kagent`
  bypasses this.
- **The controller's RBAC** is `Role`s in `kagent` and in the namespace of
  each claim a binding runs an agent for (the chart's `rbac.namespaces`,
  `Kagent.claims`), and it watches those alone: whoever reaches it acts
  with its rights, so the chart's `ClusterRole`s, which read and write
  Secrets and ConfigMaps in every namespace, would be theirs. The platform's
  Agents, Harnesses, ModelConfigs, Secrets and placeholder pool are in
  `kagent`, and a claim's in the claim's namespace; on a cluster with no such
  binding the list is `kagent` alone. The tool server's subchart is not scoped: its
  read-only role covers the cluster, so agents can read it. Where a binding
  runs an agent, `kagent` is closed (The agent, below).
- **Exposure.** `kagent.treasury.bank.internal` is under the Gateway's
  wildcard. The `HTTPRoute` `kagent` sends every path to oauth2-proxy on 4180,
  never to the UI or the controller; the chart's own route is off.
- **The tool server** runs with `--read-only`, which leaves out every tool
  that writes, and binds a read-only `ClusterRole`, get, list and watch
  without Secrets, in place of `cluster-admin`.

#### Adding the Anthropic key

A cluster that does not name `kagent` skips this (Adding a cluster, above), and
so does a rebuild whose `state restore` put the key back, which happens before
`kagent` exists (Rebuilding a cluster, under Bootstrap Argo CD, below). A
rebuild that skipped the key enters it here. Where a binding runs an agent,
`kagent` copies no key and is `Healthy` without it (The agent, below), but the
platform secret is still entered: `state save` requires it on every cluster
that names `kagent`, and the copy comes back if the binding goes. The model key is the platform
secret `anthropic-api-key`, key
`ANTHROPIC_API_KEY` (Adding a platform secret, under Secrets Manager,
above). The `ExternalSecret` `kagent/kagent-anthropic` copies it within the
hour, or at once with:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n kagent annotate externalsecret kagent-anthropic force-sync=$(date +%s) --overwrite
kubectl -n kagent get externalsecret kagent-anthropic   # SecretSynced
```

Until then that `ExternalSecret`, and so the `kagent` Application, is
`Degraded`, and an agent's `ResolvedRefs` is False with `secret
kagent-anthropic not found`. Only the bindings (Products and bindings, below)
come between kagent and `argocd-apps` (`registry.cue`), so on a new cluster they
are all that waits on the key, beside the root Application's own sync, which
waits as it does on Quay's step.

#### Agents and the worker pool

A Harness's `workerPoolRef` names a `WorkerPool` in the Harness's own
namespace, and the controller reads the pool's sandbox class from it, but
places the actors only by the two `kagent.dev/worker-pool-*` labels, which
Substrate matches against every worker in the cluster. The platform's pool,
`ate-workers/gvisor`, carries those labels, so a Harness in `kagent` naming
`gvisor` gets its actors on that pool's workers. The kagent component renders
a placeholder `WorkerPool` `kagent/gvisor` for the controller to find: the
same name and sandbox class, `replicas: 0`, and no `kagent.dev` labels.
`kagent` enforces baseline Pod Security, which refuses a worker pod, so the
placeholder cannot run one even if scaled up. ate-controller still makes its
worker `Deployment`, at 0, and an unused `ateworker` ServiceAccount.

A label has one value, so the platform's pool serves the `kagent` namespace
alone. A claim with an agent gets a pool of its own beside it,
`ate-workers/<class>-<claim>`, labeled for the claim's namespace, and a
placeholder `<class>` in that namespace, both from its binding (The agent,
below), `<class>` the claim's `runtime.sandboxClass`, `gvisor` by default. Every
gVisor pool reads one spec, `Substrate.workerPool.spec` (`substrate.cue`, with
the worker image from the cluster's pins), and every microVM pool
`Substrate.microvm.workerPool.spec`.

A Harness for the platform pool, with snapshots in RustFS's `substrate`
bucket:

```yaml
apiVersion: api.kagent.dev/v1alpha3
kind: Harness
metadata: {name: kagent, namespace: kagent}
spec:
  kagent: {}
  substrate:
    workerPoolRef: {name: gvisor}
    snapshotPolicy: {location: "s3://substrate/kagent/"}
```

`snapshotPolicy.location` is required by the CRD. The controller passes it
to Substrate as the ActorTemplate's `snapshotConfig.storageLocation`, which
ate-api-server accepts only with its `PerTemplateSnapshotLocation` preview
gate; the substrate component enables it (`PreviewGates` in
`components/substrate/substrate.cue`), and an agent's snapshots then go
under this location instead of the cluster's `s3://substrate/`.

The controller keeps an agent's configuration in a bootstrap bundle in its
database, and every ActorTemplate names that bundle. A golden actor fetches
it from the controller over the egress gateway and saves it under `/data`,
so a session and a restart never fetch it again. The template carries a
`golden_egress_policy` that allows the controller alone, which
ate-api-server accepts only with its `GoldenEgressPolicy` preview gate, which
the substrate component enables too. There is no fallback: a harness image
older than v1.0.0-rc3 cannot start, so `Kagent.upstream.release` follows
the fork's base.

#### Checking kagent

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n kagent get pods,client,externalsecret   # four pods 1/1 (three, no tool server, where kagent is closed); Client READY True; all SecretSynced but kagent-anthropic
kubectl -n ate-system exec substrate-db-1 -c postgres -- psql -d substrate -At \
  -c "select version_id from kagent.schema_migrations" \
  -c "select usename, ssl from pg_stat_activity join pg_stat_ssl using (pid) where usename like 'kagent%'"
    # the migrations; kagent_readwrite_user connections with ssl t
curl -s --cacert root.pem -o /dev/null -w '%{http_code} %{redirect_url}\n' https://kagent.$domain/oauth2/start
    # 302 to https://keycloak.$domain/realms/default/protocol/openid-connect/auth?...client_id=kagent...
curl -s --cacert root.pem -o /dev/null -w '%{http_code}\n' https://kagent.$domain/api/   # 403 without a session
curl -s --cacert root.pem -o /dev/null -w '%{http_code}\n' -H 'X-Forwarded-Uri: /login' https://kagent.$domain/api/   # 403 too
kubectl auth can-i get secrets -n keycloak --as=system:serviceaccount:kagent:kagent-controller   # no
# From a pod outside kagent, every kagent port times out:
kubectl -n default run np-test --image=curlimages/curl:8.11.1 --restart=Never --command -- sleep 600
kubectl -n default exec np-test -- curl -s -m 5 http://kagent-controller.kagent.svc:8083/health   # exit 28
kubectl -n default delete pod np-test
```

### ToolHive

ToolHive is Stacklok's MCP server operator (interview Q3, last and best
effort), with one MCP server at `https://toolhive.treasury.bank.internal/mcp`
behind a Keycloak ID token and Cedar. `ToolHive` (`components/toolhive.cue`)
holds the pins and the names. Three components, in registry order:
`toolhive-crds`, the CRD chart, which Argo CD neither prunes nor deletes;
`toolhive-operator`, the operator chart in `toolhive-system`, with the
`toolhive` namespace it manages; and `toolhive`, the MCP server and its
policies.

- **Pins.** Release 0.63.0: both charts from `oci://ghcr.io/stacklok/toolhive`,
  and the operator, proxy runner, vMCP and registry API images by index
  digest. The MCP server is the MCP reference server `everything`, as
  Stacklok's dockyard packages it for the ToolHive catalog
  (`ghcr.io/stacklok/dockyard/npx/server-everything:2026.8.31`, by digest).
  It needs no network, and its `streamableHttp` argument serves MCP over
  HTTP on port 3001.
- **The operator** watches `toolhive` alone (`operator.rbac.scope:
  namespace`): RoleBindings there to its ClusterRole, no ClusterRoleBinding.
  So the storage version migrator, which needs the whole cluster, is off: a
  CRD version bump that drops a stored version must re-store the objects by
  hand. Update checks are off too. A new operator rolls the proxy runner
  itself some seconds after it starts, so `rollout status deploy/everything`
  straight after the chart reports the old pod: read the Deployment's image.
- **The MCP server** is two workloads. The operator runs a proxy runner,
  Deployment `everything` and Service `mcp-everything-proxy:8080`, and the
  proxy runner creates the MCP server, StatefulSet `everything` and Service
  `mcp-everything:3001`. Over HTTP, not stdio, so the proxy never attaches to
  a pod through the API server and its Role has no `pods/attach`.
- **Tokens.** `MCPOIDCConfig keycloak` is the realm, by its discovery
  document and keys, fetched through the ingress Gateway trusting the
  `private-ca` bundle alone, with `jwksAllowPrivateIP`, since
  `keycloak.treasury.bank.internal` is a private address. The MCPServer sets the
  audience: `kubectl`, ID tokens of the client every platform service behind
  a person's token checks (ADR 0002, interview Q61). No Keycloak client is
  made. The proxy answers a request without a valid token with 401 and a
  `WWW-Authenticate` naming its protected resource metadata, at
  `/.well-known/oauth-protected-resource`. That metadata sends an MCP
  client to Keycloak's OAuth flow, whose access tokens carry no `kubectl`
  audience and are refused, so today a client must be given an ID token.
  The proxy forwards the `Authorization` header to the MCP server
  unchanged, so the server holds the caller's `kubectl` ID token, which
  the platform authenticator and the Substrate shim also accept, for the token's
  life. That is safe only because the server may send nothing (Isolation,
  below); a server that needs egress must not be given this audience.
- **Cedar.** `MCPAuthzConfig everything`: `/platform/owners` may call every
  tool, get every prompt and read every resource, but nobody may call
  `get-env`, which returns the server's environment. Anyone else with a
  valid token can open a session, but is denied every tool, prompt and
  resource. The proxy filters `tools/list` to what the caller may call, so
  `get-env` is not listed. The principal is `Client::"<sub>"` with a parent
  `THVGroup::"<path>"` for each entry of the `groups` claim. The audit log,
  every MCP request's outcome and caller, is in the proxy runner's log.
- **Isolation.** The operator creates no route and no NetworkPolicy
  (stacklok/toolhive issue 1129), so both are CUE. The HTTPRoute sends every
  path to the proxy. The MCP server checks no token, so it admits only the
  proxy, at 3001, and may send nothing. The proxy admits only the ingress
  Gateway's pods, and may send only to the cluster's DNS, the MCP server,
  the ingress Gateway's pods at 443 (Keycloak) and the API server, which it
  reaches by address (`Cluster.apiServer`), because the API server is a
  host-network static pod; Cilium's `policyCIDRMatchMode: nodes` lets the
  `ipBlock` match the control plane's node address. Both namespaces are
  outside the mesh, so the policies hold at the application ports, and Pod
  Security restricted.
- **Health.** Argo CD's check for `MCPServer` (components/argocd) is Healthy
  once the operator reports the current generation Ready, so the root
  waits for the proxy runner, not for the object.

#### Checking ToolHive

From a machine that trusts the private root, `$TOKEN` a member of
`/platform/owners`'s `kubectl` ID token, as under Reaching an actor, above.
`mcp` makes one call in a fresh session: `initialize`, then
`notifications/initialized`, then the method.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n toolhive get mcpserver,mcpoidcconfig,mcpauthzconfig,pods
    # everything Ready; keycloak and everything VALID True; two pods 1/1
U=https://toolhive.$domain/mcp
function mcp {
  local t=$1 m=$2 p=$3 h s
  h=$(mktemp)
  curl -s -D "$h" -o /dev/null "$U" -H "Authorization: Bearer $t" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"0"}}}'
  s=$(awk 'tolower($1)=="mcp-session-id:" {print $2}' "$h" | tr -d '\r')
  curl -s -o /dev/null "$U" -H "Authorization: Bearer $t" -H "Mcp-Session-Id: $s" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d '{"jsonrpc":"2.0","method":"notifications/initialized"}'
  curl -s -w '\nHTTP %{http_code}\n' "$U" -H "Authorization: Bearer $t" -H "Mcp-Session-Id: $s" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":2,\"method\":\"$m\",\"params\":$p}"
  rm -f "$h"
}
mcp "$TOKEN" tools/list '{}' | sed -n 's/^data: //p' | jq -r '.result.tools[].name'
    # twelve tools, echo and get-sum among them, and no get-env
mcp "$TOKEN" tools/call '{"name":"echo","arguments":{"message":"hello"}}'
    # data: ... "Echo: hello" ... HTTP 200
mcp "$TOKEN" tools/call '{"name":"get-env","arguments":{}}'
    # {"jsonrpc":"2.0","id":2,"error":{"code":403,"message":"Unauthorized"}} HTTP 403
curl -s -o /dev/null -w '%{http_code}\n' "$U" -d '{}'                                 # 401
curl -s -o /dev/null -w '%{http_code}\n' "$U" -H 'Authorization: Bearer x.y.z' -d '{}' # 401
# A token of another audience, such as kagent's oauth2-proxy client's, gets
# 401 too. A user outside /platform/owners, such as alice, gets an empty
# tools/list and 403 for every call. The proxy's log has an AUDIT line for
# each request, its outcome denied for the refused calls:
kubectl -n toolhive logs deploy/everything | grep '"outcome":"denied"' | tail -1
# From a pod other than the proxy and the ingress Gateway, in toolhive or
# out of it, both ports time out; from the MCP server, every address does.
kubectl -n default run np-test --image=curlimages/curl:8.14.1 --restart=Never --command -- sleep 600
kubectl -n default exec np-test -- curl -s -m 5 http://mcp-everything.toolhive.svc:3001/mcp         # exit 28
kubectl -n default exec np-test -- curl -s -m 5 http://mcp-everything-proxy.toolhive.svc:8080/mcp   # exit 28
kubectl -n default delete pod np-test
kubectl -n toolhive exec everything-0 -c mcp -- node -e \
  'fetch("https://registry.npmjs.org/",{signal:AbortSignal.timeout(5000)}).then(r=>console.log(r.status),e=>console.log(e.name))'
    # TimeoutError
```

### Quay

Quay is the platform's registry (interview Q13, Q56, Q57 and Q59), at
`https://quay.treasury.bank.internal`: the demo actor's image, public. The
Substrate and kagent images and charts are on `ghcr.io/holos-run`, pulled
anonymously ([docs/forks.md](../docs/forks.md)). `Quay`
(`components/quay.cue`) holds the release, the names and the URL; the `quay`
component renders the rest. It is plain manifests rather than the Quay
Operator, which off OpenShift still expects OLM and adds nothing once the
database is CloudNativePG.

- **The server.** One Deployment, `quay`, in the ambient namespace `quay`,
  one replica, `strategy: Recreate`, `quay.io/projectquay/quay:3.17.6`
  pinned by index digest (the tag has no leading `v`). No Clair, no mirror
  worker, no config editor. The gunicorn pools are pinned with
  `WORKER_COUNT_WEB=2`, `WORKER_COUNT_REGISTRY=2`, `WORKER_COUNT_SECSCAN=1`
  and `WORKER_COUNT_UNSUPPORTED_MINIMUM=1`; without the last, upstream's
  minimum of eight registry workers overrides the pins. Memory is
  requested at 4Gi with a 6Gi limit: with the pools pinned, treasury
  measured Quay at 3.6Gi idle, as an earlier deployment had, and 3.8Gi
  after the check's push; that deployment saw 2Gi and 4Gi limits
  OOMKilled. The
  first start runs the schema migrations, so the startup probe on
  `/health/instance` allows ten minutes. The ServiceAccount token stays
  mounted, because Quay's `KubernetesConfigProvider` will not start without
  one (it is bound to no role), and the root stays writable, because the
  entrypoint writes supervisord's state and the trust store.
- **Its config.** Quay reads `/conf/stack/config.yaml` and substitutes no
  environment, so ConfigMap `quay-config-template` holds the config with
  placeholders, and the init container `config`, from the same image,
  writes the real one into an `emptyDir` at `/conf/stack` from the Secrets
  below. The pod template carries `holos.run/config-hash`, a hash of the
  template, so a config change rolls the pod.
- **The database.** CloudNativePG `Cluster` `quay-db`, as `keycloak-db`: one
  instance, 10Gi on `ceph-rbd`, PostgreSQL 18.6 pinned by image,
  `enablePDB: false`, `Prune=false,Delete=false`, and `initdb` creating
  database `quay` owned by `quay` with the password from the generated
  `quay-db`. Quay needs `pg_trgm`, which `postInitApplicationSQL` creates
  once, as the superuser, when the database is made.
- **Its keys.** `quay-secret-keys`, `SECRET_KEY` and `DATABASE_SECRET_KEY`,
  generated (Generated secrets, above). `DATABASE_SECRET_KEY` encrypts
  fields in the database, so it must never change while the database
  lives, which the immutable Secret gives; a rebuilt cluster makes both
  anew with the database.
- **Blobs.** In RustFS's bucket `quay` (RustFS, above), through Quay's
  `RadosGWStorage` driver to `rustfs-svc.rustfs.svc.cluster.local:9000`,
  plain HTTP over HBONE, region `us-east-1`, SigV4, under `/registry`. The
  keys are `rustfs-quay`, copied from `rustfs` by `SecretStore` `rustfs`
  (`#ScopedSecretStore` with `source: "rustfs"`, reader
  `quay-rustfs-reader`). `FEATURE_PROXY_STORAGE` is on: without it Quay
  answers a blob pull with a redirect to a presigned URL on `rustfs-svc`,
  which neither the laptop nor a worker's containerd can resolve. With it
  the redirect is to `/_storage_proxy/` on Quay's own host, and Quay's
  nginx fetches the blob. nginx resolves through the pod's dnsmasq without
  the search path, hence the fully qualified name.
- **Redis.** `quay-redis`, Redis 8.6.8 pinned by digest, which Quay
  requires for build logs and user events even with builds off: no
  persistence (`--save "" --appendonly no`), no password, and an
  `AuthorizationPolicy` admitting only Quay's ServiceAccount by its mesh
  identity, which ztunnel enforces.
- **Login.** OIDC against the realm `default`, Keycloak being Quay's only
  identity store (`AUTHENTICATION_TYPE: OIDC`, `FEATURE_DIRECT_LOGIN:
  false`), through the confidential client `quay`, which a platform
  controller `Client` in `quay` creates, with `ReferenceGrant` `quay-clients` in
  `keycloak`. The controller generates the secret and delivers it to Secret
  `quay-oidc`, key `client-secret`; the realm needs no re-import. Redirects:
  `/oauth2/keycloak/callback`, `/callback/attach` and `/callback/cli`.
  `OIDC_SERVER` is the issuer with a trailing slash, which Quay requires.
  The login scopes are `openid profile email groups`, so teams sync from
  full paths such as `/platform/owners`. PKCE stays off: Quay 3.17 keeps its
  state in the CSRF cookie and does not clear it on logout, so the next login
  fails with a 400 on the code exchange. Quay checks the
  ID token at login (ADR 0002). It trusts the private root from the
  namespace's `private-ca` ConfigMap, mounted at
  `/conf/stack/extra_ca_certs/private-ca.crt`; it has no option to skip
  verification. `SUPER_USERS` is `svc-quay-controller` and the site's owners
  (`Quay.superUsers`), in the garage `jeff`, with
  `FEATURE_SUPERUSERS_FULL_ACCESS`, so they administer organizations they
  did not make. `FEATURE_REFERRERS_API` and `CREATE_PRIVATE_REPO_ON_PUSH`,
  both Quay 3.17's defaults, are stated: cosign stores an attestation as an
  OCI referrer, and a repository a push makes is private. A user's Quay name is their `preferred_username`.
- **The route.** `HTTPRoute` `quay`, every path to `quay:8080`, plain HTTP
  behind the gateway, as Keycloak. Pods resolve `quay.treasury.bank.internal`
  to the gateway already, so no ServiceEntry is needed.
- **Organizations.** One platform controller `Organization` in `quay`, `demo`,
  on a cluster that names `substrate`, which holds the public `Repository`
  `echo` for the demo actor. The name is reserved on every cluster. It syncs
  team `platformowners` from `/platform/owners` as admin, not `owners`, the
  team Quay makes in every new organization, which the controller would
  report as a conflict. Both are `deletionPolicy: Orphan`, so a deleted or
  pruned resource leaves the organization and its images, which are not in
  git. Neither carries a `caBundle`: the controller trusts the
  private root through `SSL_CERT_DIR`, as argocd-server does, from the
  `private-ca` ConfigMap mounted at `/etc/ssl/private-ca`; Go reads it at
  start, so a new root needs `kubectl -n seabank-controller rollout restart
  deploy/seabank-controller-manager`.
- **The promotion organizations.** On a cluster that names `kargo`, marina
  alone, two more: `candidates` and `trusted`, for attested promotion
  (`Promotion`, `components/promotion.cue`), each with its robots, whose
  tokens go to `seabank-prj-platform`, and, for `trusted+sync`, to `argocd`
  and `kargo-shared-resources`, and the private `Repository` records
  `components` and `apps` in each, since a robot cannot make a repository
  by pushing. The names are reserved on every cluster that runs Quay.
  [docs/promotion-registry.md](../docs/promotion-registry.md) is their
  runbook: the robots, who can push to `trusted`, whether
  `FEATURE_SUPERUSERS_FULL_ACCESS` can be turned off, and how the worker's
  tokens are copied to shipyard and rotated.
- **The platform controller's credential.** The controller reads its Quay
  token from `seabank-controller/seabank-controller-quay-creds`
  (`url`, `token`, `username`), which each `Organization` and `Repository`
  names in `credentialsSecretRef`, since the CRDs' default is the release's
  name, `holos-controller-quay-creds`, and which `ExternalSecret`
  `seabank-controller-quay-creds`, in this component, copies from the platform secret `quay-controller-token`
  through `SecretStore` `platform` there (reader
  `seabank-controller-platform-reader`). It is here rather than in
  `seabank-controller`, which syncs long before Quay exists: its Application
  would stay `Degraded` and the root would never reach Quay.

#### Bringing Quay up

The irreducible part, which no CRD models, is `cmd/quay-bootstrap`, a Go
program run by hand from the repository's root after Quay is up, at
bootstrap and after a rebuild.

`quay-bootstrap token` logs in to Quay as `svc-quay-controller` through
Keycloak's login form, with the password from Secret
`keycloak/svc-quay-controller`, makes the organization `platform-automation`
and its OAuth Application `seabank-controller` if they are missing, mints a
token through the implicit grant the UI's Generate Token drives, and writes
Secret `quay-controller-token` (`url`, `token`, `username`) in
`seabank-prj-platform`. A stored token is probed first, on endpoints that need
its `super:user` and `org:admin` scopes, and replaced only when Quay refuses
it with a 401 or 403: a token stays live until it is revoked, so minting on
any other fault would leave another live superuser token behind.

The Secret is a platform secret, with `app.kubernetes.io/managed-by=holos.run`
and the platform owners' grant, so it shows under Platform in the Secrets
Manager. The command converges: a second run prints `no change` and writes
nothing. It uses `kubectl`'s current context (or `-context`) and trusts the
private root from the cluster's `private-ca` ConfigMap (or `-ca-file`)
beside the system's; `-h` lists the rest. Every run passes `-quay-url`, which
says which cluster's Quay it logs in to and is the `url` the controller gets.
Its default is treasury's, compiled into the program, so a run on another
cluster without the flag goes to treasury's Quay.

On a new cluster the root reaches `quay` ahead of the projects and kagent
and waits there: the credential's `ExternalSecret` reports
`SecretSyncedError`, and the Application `Degraded`, until the steps below,
so the root's sync fails at `quay` and retries (Bootstrap Argo CD,
below). Quay itself comes up once the `Client` has delivered `quay-oidc`,
`quay-db` is healthy and `rustfs-quay` is copied.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n quay rollout status deploy/quay --timeout=15m
kubectl -n quay get client quay                     # READY True

# 1. The user quay-bootstrap logs in as, which keycloak-realm's User makes,
#    or adopts on a realm that has it, with the generated password.
kubectl -n keycloak get users.keycloak.holos.run svc-quay-controller   # READY True

# 2. The controller's token, then its copy.
cd ..   # the repository's root
go run ./cmd/quay-bootstrap token -quay-url https://quay.$domain -email-domain bank.internal
kubectl -n seabank-controller annotate externalsecret seabank-controller-quay-creds force-sync=$(date +%s) --overwrite

# 3. Only on a cluster with substrate: nothing else renders an organization or
#    repository in quay, and a wait on none is an error, not a pass. A claim's
#    organization is in its own namespace, once the root reaches its
#    Application: Checking a project, below.
kubectl -n quay wait --for=condition=Ready organization --all --timeout=5m
kubectl -n quay wait --for=condition=Ready repository --all --timeout=5m
```

#### Trusting the root on the workers

The kubelet pulls through containerd, which checks Quay's certificate
against the node's trust store. The root is minted in the cluster (Q52), so
Talos gets it after bootstrap, as a `TrustedRootsConfig` document, and again
after a rebuild (Q59). `talosvm trust` reads the root from the cluster's
`private-ca` ConfigMap, writes it to `trusted-roots.yaml` in the cluster's
Talos state directory, patches it onto every node that does not trust it yet,
the control plane included, and reads each node's trust store back ([The
cluster's private root](../providers/talos/README.md#the-clusters-private-root)).
Talos 1.14 rewrites `/etc/ssl/certs/ca-certificates.crt` with it, under a
header of the document's name, without a reboot. `gen` then puts the file in
every node's saved config, so a later `talosvm apply`, or `up`, keeps the
root rather than taking it off:

```sh
# From the repository's root, with the cluster's talosctl (Adding a cluster, step 7).
set -a; . ~/.config/holos/proxmox.env; set +a
export HOLOS_SITE_DIR=<site directory>   # holds clusters/<cluster>/talosvm.json
export TALOSCTL=talosctl-$(jq -r .talosVersion "$HOLOS_SITE_DIR/clusters/$cluster/talosvm.json")
go run ./providers/talos/cmd/talosvm trust -cluster "${cluster:?set cluster first}"   # <node>: patching, then: trusts the root
go run ./providers/talos/cmd/talosvm gen -cluster "$cluster"     # every node takes the private root in .../trusted-roots.yaml
grep -c 'kind: TrustedRootsConfig' ~/.config/holos/talos/$cluster/nodes/*.yaml   # 1 in each
```

A second `trust` patches nothing. After a rebuild run it again, even with a
restored root, since the new nodes do not have it; where the rebuild makes a
new root, remove `trusted-roots.yaml` before `talosvm up` (Rebuilding a
cluster, below). Treasury, cartography and marina were given the root by a
hand `talosctl patch` loop before `trust` was used on the garage, and `trust`
and `gen` were run once for each of them, as for shipyard, on 2026-12-01. So
every garage cluster's state directory has `trusted-roots.yaml`, and every
node's saved config has the root. On 2026-12-02 the root in each
`trusted-roots.yaml` had the same SHA-256 fingerprint as the cluster's
`private-ca`. An `apply` keeps the workers' trust of the root on all four
clusters. On shipyard, when it was run, `trust` found every worker already
trusting the root and patched only the control plane, without a reboot, and
`apply-config --dry-run` of the new saved configs showed no change on any
node but the order of its documents.

containerd reads the trust store once, when it starts, so the
patch alone does not reach it: restart the workers with `talosvm restart`,
after the first `trust` and after every rebuild's. It reboots them one at a
time, each cordoned while it goes down, and moves to the next only once the
last is back `Ready` with its Cilium and ztunnel pods, its ztunnel holds
every pod of the mesh on it, and every Deployment and StatefulSet that ran on
it, Keycloak and Quay among them, is available again; it deletes the Failed
pods a reboot leaves behind, those the kubelet's node shutdown `Terminated`
and those it refused with `NodeShutdown`, and it evicts the pods it finds
outside the mesh whose controller makes them again. A
reboot inside the guest is enough for the trust store, so the default
`-mode reboot`
([Restarting nodes](../providers/talos/README.md#restarting-nodes) has the
rest):

```sh
# From the repository's root.
set -a; . ~/.config/holos/proxmox.env; set +a
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
export TALOSCONFIG=~/.config/holos/talos/$cluster/talosconfig
go run ./providers/talos/cmd/talosvm restart -cluster "${cluster:?set cluster first}" -dry-run     # the steps of each worker
go run ./providers/talos/cmd/talosvm restart -cluster "${cluster:?set cluster first}"
kubectl -n argocd get applications                                          # every one Synced and Healthy
```

A pod that outlives its worker's reboot can come back outside the mesh. Its
sandbox can be made before `istio-cni-node` starts and chains itself into the
node's CNI configuration, so the pod gets its network from Cilium alone and is
never added to the mesh. Its traffic then carries no identity, and a workload
with an `AuthorizationPolicy` refuses it. Quay met this on marina on
2026-11-25: `quay-redis` admits only Quay, so Quay crash-looped on `Could not
connect to Redis`. On shipyard on 2026-12-01 it was `keycloak-db-1`, after the
reboot of shipyard-general-2: Keycloak could not reach its database and
crash-looped, and Quay, which logs in to Keycloak at start, crash-looped too.
In both, deleting the pod outside the mesh, which its controller made again
within a minute, brought the rest back.

Quay is only the pod that shows it. Any pod can be left out, and most stay
`Running` and `Ready` with nothing reporting them: on treasury and
cartography, after their nodes restarted together on 2026-11-11, six were,
and an authenticator replica outside the mesh answered a request its
`AuthorizationPolicy` should have refused.

A pod the node's ztunnel holds is in the mesh. So `talosvm restart`, after
each worker is back, compares the pods there that `istio-cni` enrols with the
pods the worker's ztunnel holds. It evicts each pod outside the mesh whose
controller makes it again, one at a time and at most three on a worker, and
waits for its workload to be back where it was before the next; the
controller makes it again in the mesh. While it waits it names the pods it
waits on. A pod it does not repair is named, the restart goes on, and
`restart` exits 1 at its end: one no controller owns, a Job's, one past the
cap, one whose eviction failed or was refused for five minutes, or the pods
of a worker whose ztunnel holds none, or not half of them, which is more
likely the ztunnel's fault. Look at those by hand. `talosvm mesh` is the same check on every node, for
a reboot `restart` did not drive, such as the hosts' power coming back
([The mesh check](../providers/talos/README.md#the-mesh-check) says how it
judges a pod):

```sh
# From the repository's root. It reads ~/.config/holos/talos/$cluster/kubeconfig.
go run ./providers/talos/cmd/talosvm mesh -cluster "${cluster:?set cluster first}"   # names each pod outside the mesh; exit 1 if any
go run ./providers/talos/cmd/talosvm mesh -cluster "$cluster" -repair              # evicts each one its controller makes again, three at most
```

A run that cannot read a ztunnel, or finds a ztunnel or `istio-cni-node`
pod that is not `Running`, or has been `Ready` for less than 30 seconds,
names the node and exits 1: run it again. A pod outside the mesh that is not `Ready`, as Keycloak's was
while its database was cut off, is named too.

The mesh repair timer, `mesh-repair@$cluster.timer`, runs `mesh -repair` from
the claude VM ten minutes after the VM starts and every ten minutes after. It
is installed by hand for each cluster ([The mesh repair
timer](../providers/talos/README.md#the-mesh-repair-timer)), and is the repair
for a reboot that no one drives. Istio's own repair controller covers only
pods with a sidecar. Istio 1.31.5 adds `AMBIENT_RECONCILE_ENROLLMENT_INTERVAL`,
the fix in `istio-cni-node` itself. Every cluster runs 1.31.5 with it set
to `1m` (Istio, above). On marina, on 2026-12-03, it re-enrolled a pod that a
worker's reboot had left outside the mesh, a second after the failure, with
nothing done by hand. So the check and the timer are now a second line of
defence ([The fix in Istio](../providers/talos/README.md#the-fix-in-istio)).

#### Rotation

- **The controller's token.** Delete `quay-controller-token` in
  `seabank-prj-platform` and run `quay-bootstrap token -quay-url
  https://quay.$domain -email-domain bank.internal`; the copy follows within the hour, or at once with the `force-sync` above. The old token stays live
  in Quay until the Application is deleted (organization
  `platform-automation`, Applications), which deletes every token it issued;
  the next `token` run makes a new one.
- **`quay-db`.** As `keycloak-db` (Keycloak, above), with `deploy/quay`
  scaled to 0 and the `quay` Application paused: the init container builds
  the database URL from the Secret at each start.
- **`quay-secret-keys`.** Never while the database lives: a new
  `DATABASE_SECRET_KEY` makes the encrypted fields unreadable. A rebuilt
  cluster makes both with its new database.
- **`svc-quay-controller`'s password.** Its `User` sets it from the Secret.
  Rotate the Secret (Generated secrets, above); the `User` sets the new
  password at its next resync, within the hour. Then run `quay-bootstrap token
  -quay-url https://quay.$domain -email-domain bank.internal` only if the
  token must be replaced too.

None of these has been exercised on a cluster yet.

#### Checking Quay

What Quay uses, once it has run a while (no metrics server here), to check
its memory request against:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n quay exec deploy/quay -c quay -- cat /sys/fs/cgroup/memory.current   # bytes
```

From the repository's root on the claude VM, with `root.pem` as above,
docker trusting the root
(`sudo install -D root.pem
/etc/docker/certs.d/quay.$domain/ca.crt`). A machine set up
before the rename to cluster-qualified names also drops the old directory, the
old root in it and the old login: `sudo rm -rf
/etc/docker/certs.d/quay.bank.internal; docker logout quay.bank.internal`.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# 1. Running, migrated, Synced and Healthy.
kubectl -n quay get cluster,deploy,pods                 # quay-db healthy; quay and quay-redis 1/1
kubectl -n argocd get application quay -o jsonpath='{.status.sync.status} {.status.health.status}{"\n"}'   # Synced Healthy
kubectl -n quay logs deploy/quay -c quay | grep -i -m3 'migrat'

# 2. By hand, in a browser: log in at https://quay.$domain as jeff
#    through Keycloak, log out, and log in again (no 400 on the code exchange).

# 3. The command converges, and the secret is listed under Platform.
go run ./cmd/quay-bootstrap token -quay-url https://quay.$domain -email-domain bank.internal | tail -1   # ... no change
kubectl -n seabank-prj-platform get secret -l app.kubernetes.io/managed-by=holos.run
  # ceph-client-$ceph_user, quay-controller-token

# 4. The organization and the repository are Ready, and jeff is in the platformowners team.
kubectl -n quay get organization,repository             # READY True
tok=$(kubectl -n seabank-prj-platform get secret quay-controller-token -o jsonpath='{.data.token}' | base64 -d)
curl -s --cacert root.pem -H "Authorization: Bearer $tok" \
  https://quay.$domain/api/v1/organization/demo/team/platformowners/members | jq -c '[.members[].name]'
                                                        # lists jeff, once jeff has logged in

# 5. A multi-layer image, one layer large, pushed to the public repository
#    with the controller's token, which docker login takes as $oauthtoken,
#    and its blobs in RustFS.
printf %s "$tok" | docker login quay.$domain -u '$oauthtoken' --password-stdin
d=$(mktemp -d)
printf 'FROM docker.io/library/busybox:1.37.0\nRUN head -c 300000000 /dev/urandom > /big\nRUN echo one > /one\nRUN echo two > /two\n' > $d/Dockerfile
docker build -t quay.$domain/demo/echo:check $d
docker push quay.$domain/demo/echo:check
docker logout quay.$domain
kubectl -n quay run s3-test --image=docker.io/rustfs/rc:v0.1.36 --restart=Never \
  --overrides='{"spec":{"containers":[{"name":"s3-test","image":"docker.io/rustfs/rc:v0.1.36",
    "command":["sleep","600"],"env":[
      {"name":"AK","valueFrom":{"secretKeyRef":{"name":"rustfs-quay","key":"access-key"}}},
      {"name":"SK","valueFrom":{"secretKeyRef":{"name":"rustfs-quay","key":"secret-key"}}},
      {"name":"RC_HOST_s","value":"http://$(AK):$(SK)@rustfs-svc.rustfs.svc:9000"}]}]}}'
kubectl -n quay wait --for=condition=Ready pod/s3-test
kubectl -n quay exec s3-test -- rc ls -r s/quay/registry/ | tail -5   # the blobs, the large one ~300MB
kubectl -n quay delete pod s3-test
unset tok

# 6. An anonymous pull of the public image, by a worker and from the laptop.
kubectl create ns quay-test
kubectl -n quay-test run anonymous --image=quay.$domain/demo/echo:check --image-pull-policy=Always \
  --restart=Never --command -- sleep 600
kubectl -n quay-test get pods                           # anonymous Running, with no pull secret
kubectl delete ns quay-test
#   on the laptop, logged out: docker pull quay.$domain/demo/echo:check

# 7. A clean render reproduces deploy/ (Render, below).
```

Step 6 is what the Talos patch is for, and a pull that fails with a
certificate error points there. The check's tag, `demo/echo:check`, is
deleted in the UI afterwards.

The `demo` organization and repository in steps 4 to 6 render with
`substrate`. A cluster that does not take it has neither, so those steps do
not run there as written, and this check leaves its workers' trust unproved.

### holos-api

holos-api (the private holos-run/holos-api) is the Holos API server: ConnectRPC,
gRPC, gRPC-Web and MCP at `https://holos-api.<ingress domain>` (the Holos_API
planning project). It is a deployment provider of its own, `holosAPI`
(`components/providers.cue`), beside machines-api and sharing nothing with
it: its own namespace `holos-api`, its zone `*.stacks.<ingress domain>` on
the ingress Gateway's listener `stacks` with its own wildcard certificate,
its SPIFFE ID on the Substrate router's allowed list, its login audience
`holos-api` and its own Keycloak clients. `HolosAPI`
(`components/holos-api.cue`) holds the names; the `holos-api` component
renders the server, the `api.holos.run` CRDs, the writers' admission policy
and the server's RBAC, vendored from holos-api's `config/` by
`components/holos-api/vendor.sh`, the API's viewer, editor and admin
ClusterRoles, and the clients `holos-api-login` (device grant) and
`holos-api-mcp` (authorization code to a loopback redirect), each adding the
audience `holos-api` to its tokens. Where it runs, every claim's owners,
editors and viewers get the API role of the same rank in the claim's
namespace, capped at the claim's ownerAccess, and a claim that sets
`holosAPI: true` makes holos-api editor of its atespace.

It is behind the cluster's pin, `holosAPI` (`pins/marina.cue`). A pin with
`enabled: false` renders only the private Quay organization `holos-api`,
its repository and its push robot, whose credential is the Secret
`holos-api-push` in the management project. To turn it on:

1. Push the image from a clean checkout of holos-run/holos-api with the push
   robot's credential: `REGISTRY=<quay host>/holos-api make image-push`,
   which prints the tag and the index digest. The Docker daemon must trust
   the cluster's private root.
2. If holos-api's `config/` changed, vendor the commit:
   `components/holos-api/vendor.sh <holos-api clone> <commit>`, and set
   `holosAPI.config` to it.
3. Set `holosAPI.version` and `holosAPI.digest` to the push's tag and
   digest, and `enabled: true`, and render. The cluster then names
   `holos-api` (`clusters.cue`), and Quay's Organization adds the pull
   robot, whose Secret `holos-api-pull` in `holos-api` is the server's
   imagePullSecret. The Organization reports not Ready until the
   `holos-api` Application has synced the grant for it.

Buckets (`HolosAPI.buckets`) are on where the pin enables holos-api, the
cluster runs Substrate and the pin sets `holosAPI.rustfs`, the tag and index
digest of `docker.io/rustfs/rustfs`, whose tag must be the platform's own
RustFS release (`rustfs.version`). Each project's buckets are in a RustFS
actor of its own in the project's atespace, which the server makes through
Substrate's Control API, with a projected token of the API's audience, and
reaches through Substrate's router, with its pod certificate. A claim that
sets `holosAPI: true` binds the ClusterRole `holos-api-project-secrets` to
the server in its namespace, where it writes each bucket's connection
Secret. The endpoint that Secret names is
`https://s3-<project>.stacks.<ingress domain>`, in the provider's zone, so a
stack may not be named `s3` or start with `s3-`. The actor plane answers
it, below; without it nothing does.

The actor plane, the actors' egress and the credential provider
(`HolosAPI.actors`) are on where buckets are and the pin sets
`holosAPI.actorPlane: true`, which says the image serves them:

- **In-project names.** The server keeps a Service in `holos-api` for each
  actor that serves others in its project, `<actor>-<project>`, selecting
  its own pods on the actor plane's port, 8081, so an actor reaches it at
  `http://<actor>-<project>.holos-api.svc.<cluster domain>`. The plane
  forwards a request on that name through Substrate's router only when it
  carries the sender's actor JWT, which the egress gateway sets on the
  name's own egress rule, and the sender is of the same project. The
  Services are the server's, not the render's.
- **The bucket endpoint.** An HTTPRoute on the stacks zone's listener for
  `s3-<claim>` of each claim that sets `holosAPI: true`, to the plane's
  Service `holos-api-actors`, which forwards it to the claim's RustFS; RustFS
  checks the S3 signature. It is for people and pods outside Substrate;
  actors use the in-project name, `rustfs-<project>`.
- **Egress.** The server writes each actor's Substrate egress policy from
  its kind: passthrough for the allow list, an intercepted https rule for
  each credential's host, and a rule for each in-project name it reaches.
  An actor with a credential mounts the egress gateway's trust bundle,
  with `SSL_CERT_FILE`, `REQUESTS_CA_BUNDLE` and their kin set.
- **Credentials.** The server is a credential provider of the egress
  gateway, `holos-api`, at `holos-api-credentials.holos-api.svc:8443`, gRPC
  over mutual TLS with a servicedns certificate, beside the bundled one and
  machines-api's (`components/substrate`). It gives each credential to the
  gateway alone, for an actor of the credential URI's project whose egress
  policy sends it to the credential's one host and header and has held
  that version for 30 seconds, and only to the projects the cluster lists
  for it. Each credential is a platform secret the cluster lists in
  `providers.holosAPI.credentials` (`clusters.cue`) with those projects,
  copied into `holos-api` as `credential-<name>` by an ExternalSecret.
- **Who reaches the ports.** Ports 8081 and 8443 are reachable from
  anywhere in the cluster: no policy narrows them, since the egress
  gateway is shared with machines-api and is not put in the mesh for
  holos-api. The protection is the actor JWT check on 8081 and the exact
  mutual TLS identity of the egress gateway on 8443.

Layers that stacks share (`HolosAPI.layers`) are on where the actor plane is
and the pin sets `holosAPI.layers: true`, which says the image serves them:

- **The server.** `--serve-layers`, and `--layer-image-registry` with the
  prefixes a layer's images may come from, `ghcr.io/holos-run/` and
  `docker.io/opensearchproject/`. Each layer runs its kind's containers in
  one Substrate actor, `layer-<layer>`, in the project's atespace, beside
  its data services, and gets an in-project name and egress through the
  actor plane.
- **The platform's layer kinds.** `onyx-data` and `onyx-workers`, Kinds in
  `holos-api` that Argo CD syncs (`components/holos-api/onyx.cue`). Each is
  the onyx-foss fork's `deployment/holos/kinds/<kind>.yaml` on its `holos`
  branch, field for field in spec, with its images pinned by digest there;
  a change to one goes to both. `onyx-workers` names the credential
  `anthropic-api-key`, which the server gives only to the projects
  `providers.holosAPI.credentials` lists for it.
- **The workers' logs.** A layer whose readiness is a log match, such as
  `onyx-workers`, is read from the log of Substrate's worker pod that runs
  its actor. A RoleBinding in `ate-workers` binds holos-api's ClusterRole
  `holos-api-worker-logs` to the server there alone, which lets it read
  every tenant's actors' output on those pods, as machines-api's grant does.
  The worker pods have one container, so the server takes no
  `--worker-log-container`.

Stacks (`HolosAPI.stacks`) are on where layers are and the pin sets
`holosAPI.stacks: true`, which says the image serves them:

- **The server.** `--serve-stacks` and `--stack-domain`, the stacks zone, so
  a stack's URI is `https://<stack>-<project>.stacks.<ingress domain>`. Each
  stack runs its kind's containers in one Substrate actor, `stack-<stack>`,
  in the project's atespace, on the layers it lists; its images come from
  the same `--layer-image-registry` prefixes, which take
  `docker.io/onyxdotapp/` for the Onyx web server too. The server claims
  each host with a Lease, `host-<stack>-<project>`, in `holos-api`, and
  keeps its finalizer on the Stack records, which the vendored RBAC grants.
- **The zone's route.** One HTTPRoute, `holos-api-stacks`, takes the zone's
  wildcard on the listener `stacks` to the plane's Service
  `holos-api-actors`. A bucket endpoint's own route names its exact host,
  which the Gateway prefers over the wildcard. Where the gate is off
  (below), the plane answers a stack's host 404.
- **The platform's stack kind.** `onyx-app`, a Kind in `holos-api` that Argo
  CD syncs (`components/holos-api/onyx.cue`), the onyx-foss fork's
  `deployment/holos/kinds/onyx-app.yaml` field for field in spec. Its `api`
  and `mcp` containers take the stack's own image; `web` is one a stack may
  replace. It takes the data layer's secret `onyx-member`, the members'
  connection, which `onyx-data` gives to the role `stack`; the owner's
  secret `onyx` goes to the workers alone. The workers' setup makes the
  members, a Postgres role that the owner's `CREATEROLE` allows.

The stacks' request path (`HolosAPI.gate`) is on where stacks are and the
pin sets `holosAPI.gate: true`, which says the image serves it. The server
is then the only way from outside Substrate to a stack's actor:

- **Sign-in.** A confidential Keycloak client of its own, `holos-api-gate`,
  which holos-controller makes, with the authorization code flow (and
  PKCE, which the server sends), full scope off and its own ID as its
  tokens' audience, so a gate token is no credential for the API. Its one
  redirect URI is `https://signin.stacks.<ingress domain>/oauth2/callback`,
  since Keycloak takes no wildcard in a redirect URI's host; `signin` has
  no dash, so no stack's `<stack>-<project>` takes it, and the zone's
  wildcard route already sends it to the plane. holos-controller writes the
  client's secret into the Secret `holos-api-gate-client`, which the pod
  mounts read-only and optional, so the pod starts first; the server
  answers sign-ins 503 until the key is there. Its session cookies are
  sealed with keys of their own, `current` and `previous` in the Secret
  `holos-api-gate-session-keys`, which the platform generates once
  (External Secrets); a rotation writes the old `current` as `previous`.
  Each stack's host gets a session cookie of its own.
- **The shim.** Substrate's per-actor names,
  `<actor>.<project>.ate.<ingress domain>`, would pass the gate. A DENY on
  the shim's Gateway, `holos-api-actors-deny`, refuses every `stack-*` and
  `layer-*` host there, and the rule of each claim that opts in to the API
  names both as `notHosts`.
- **Who gets in.** A person with a verified email and a role in the
  stack's project: `get` on `stacks/api`, which the API's viewer role and
  up grant. The server strips every client copy of the identity headers
  and sets `X-Auth-Request-Email`, `-User` and `-Preferred-Username`,
  which `onyx-app` reads. A refused request wakes nothing.
- **Sleep and wake.** `--idle-timeout=5m`: a stack with no request for
  five minutes is suspended, and a layer's actor once no awake stack has
  listed it for as long. `--wake-timeout=2m`: a request to a sleeping
  stack is held while its layers and then the stack wake.

### machines-api

machines-api (holos-run/machines-api) answers a stock fly CLI on the cluster
(the Machines_Service_On_Marina planning project), at
`https://machines-api.marina.bank.internal`, the one host every plane the CLI
calls points at: the Machines API under `/v1`, uiex under `/api/v1`, GraphQL
at `/graphql` and the registry under `/v2`. Only marina and shipyard take it,
and shipyard runs a release only after marina has run it (`pins/shipyard.cue`).
`MachinesAPI` (`components/machines-api.cue`) holds the release, the names,
the host, the issuer and the audience; the `machines-api` component renders
the rest, in the Secrets Manager's shape.

- **The server.** One replica with strategy `Recreate` in the ambient
  namespace `machines-api`, the release's distroless nonroot image pinned by
  digest (`pins/marina.cue`, `machinesAPI`), restricted as the Secrets
  Manager is. It serves plain HTTP on 8080 behind the gateway, which
  terminates TLS, and the kubelet probes `/healthz`. It acts as its own
  ServiceAccount, `machines-api`, impersonating no one, and holds no grant
  of its own: a claim that opts in grants it what it needs in the claim's
  namespace and atespace (A claim opts in to the Machines API, below). The
  namespace carries `ate.dev/api-access`, which
  Substrate's API server admits a namespace's pods by.
- **Its configuration.** The environment, not flags, so a release older
  than the one reading a setting still starts: `MACHINES_API_ISSUER`,
  `MACHINES_API_ISSUER_CA_FILE`, `MACHINES_API_ISSUER_TOKEN_FILE`,
  `MACHINES_API_AUDIENCE`, `MACHINES_API_SERVICE_ACCOUNT`,
  `MACHINES_API_ORGANIZATION` and `MACHINES_API_RULES_FILE`.
- **The token.** Every call carries a Kubernetes ServiceAccount token, the
  bearer on the API planes and the password of registry user `x`. The server
  verifies it as Substrate's API server does: signed by the cluster's issuer,
  `https://api.marina.bank.internal:6443` (`Cluster.serviceAccountIssuer`);
  with the audience `machines-api`; and not expired. It fetches the issuer's
  discovery document and JWKS with the pod's own ServiceAccount mount,
  `ca.crt` to trust the API server and the token as the bearer, since Talos
  has anonymous auth off. The token goes only to the issuer's host, never to
  another, so the JWKS must be served there too. It accepts a token only for
  the ServiceAccount `machines-api-app`, which a claim that opts in renders,
  and the token's namespace is the one app it may act on. The API server's
  default `system:service-account-issuer-discovery` binding lets any
  ServiceAccount read the discovery document, so the server needs no grant
  for it.
- **The route.** `HTTPRoute` `machines-api` on the gateway's HTTPS listener,
  every path to the server.
- **The guard rails.** `MachinesAPI.rules` holds the limits every deploy is
  held to, a Machine's CPUs and memory (2 and 2048 MB) and an app's Machine
  count (4, never less than the two of a first deploy), the repository an
  app's image must come from, `<Quay>/<app>/<app>`, and the landing zone's
  switch, `Cluster.production`, true unless a cluster says otherwise.
  marina sets it false. On a landing zone that is not production `admit`
  defaults to the two caps, which machines-api then lets through and writes
  as findings on the Release; the image rule and the unsupported config are
  refused everywhere. They render as JSON to ConfigMap `machines-api-rules`,
  mounted read-only at `/etc/machines-api`, with
  `MACHINES_API_RULES_FILE` naming `rules.json`. The server reads it once at
  startup, so the pod template carries the rules' hash and a change replaces
  the pod. A release before the one that reads the file ignores both. No
  admission policy stands behind the rules.
- **The registry front.** `fly deploy --local-only` has the laptop's Docker
  daemon push `machines-api.<ingress domain>/<app>:deployment-<ULID>` as user
  `x` with the app's token. From the release that fronts the registry
  (0.10.0), with `machinesAPI.registryFront` in the cluster's pins and
  holos-controller 0.24.1 or later, the server passes the push to the app's
  repository, `<Quay>/<app>/<app>`, with a Quay robot of the claim's
  organization (A claim opts in to the Machines API, below). It reads the
  robot from the Secret `robot-<app>` in its own namespace, which
  holos-controller writes, through Role `machines-api-robots`: `get` on those
  Secrets by name and no other, rendered only while a claim opts in. The
  environment gains `MACHINES_API_ROBOT_NAMESPACE` and
  `MACHINES_API_ROBOT_SECRET` (`robot-{app}`). The route needs nothing more
  for a large layer: on marina istiod renders it with its timeout off and the
  listener's stream idle timeout off, and nothing buffers a body. cue vet
  refuses the pin on an older release or controller.
- **People reach an app by their project role.** From the release that
  serves each app's name on an app plane of its own (0.11.0), with
  `machinesAPI.appRoles` beside `requestPath` in the cluster's pins, a
  person signs in to reach `<app>.app.<ingress domain>`, and their role in the
  app's claim decides: viewers `GET`, `HEAD` and `OPTIONS`, editors and
  owners every method, anyone else 403 `RBAC: access denied` with a request
  ID; `/platform/owners` opens no app by itself. The wildcard route
  `machines-api-apps` is replaced by one route per opted-in claim,
  `signin-<app>`, for the app's host alone, which removes a client's
  identity headers and goes to that app's own oauth2-proxy, `signin-<app>`.
  It signs in with the app's own public PKCE client `machines-api-<app>`,
  whose one redirect URI is the app's `/oauth2/callback`, admits any realm
  user, and sends the ID token and the `X-Forwarded-User`, `-Email`,
  `-Preferred-Username` and `-Groups` headers to the second Service
  `machines-api-apps` on 8082, which has the waypoint `machines-api-waypoint`.
  A client per app, since an app's owner can run script on the app's name
  and catch the code a person's single sign-on returns to its callback: the
  token that redeems is for that app alone. The waypoint takes on each
  app's host only a realm ID token for that app's client or for `kubectl`,
  which a person sends as a bearer with curl, from that app's proxy alone,
  with two rules per claim; an EnvoyFilter puts the request ID in every
  refusal's body and in `x-request-id`, and logs every answer of 400 and
  above with its request ID, host, method and status but no path, so
  `kubectl logs -n machines-api deploy/machines-api-waypoint | grep <id>`
  finds it. ztunnel admits 8082 from the waypoint alone and the proxies'
  4180 from the ingress gateway alone. The server refuses an app's name on
  8080 with 421, takes the token and the `_oauth2_proxy` cookies off before
  the app, refuses a cross-origin change, since every app on the domain is
  same-site to every other, and drops an app's `Set-Cookie` with a `Domain`.
  cue vet refuses the pin before 0.11.0 or without `requestPath`, and
  requires it from 0.11.0 with `requestPath`. A person gets a role by the
  claim's `owners`, `editors` and `viewers`.
- **Each app's objects of its own.** From the release that finds its apps
  by watching the Namespaces labelled `machines.holos.run/app: "true"`
  (0.12.0, `MachinesAPI.claimObjects`), this component renders the
  `ClusterRole` and `ClusterRoleBinding` `machines-api-app-namespaces`,
  `list` and `watch` on namespaces, and each opted-in claim labels its
  Namespace and renders, in its `project-<claim>` Application and in this
  namespace: its sign-in, moved from this component unchanged in name and
  content (the `Client` `machines-api-<claim>`, and `signin-<claim>`'s
  ServiceAccount, Deployment, Service, HTTPRoute, cookie ExternalSecret and
  Password); an `AuthorizationPolicy` and a `RequestAuthentication`
  `app-<claim>` on the waypoint with that host's two rules and that app's
  audiences; and, with `registryFront`, a `Role` and `RoleBinding`
  `machines-api-robots-<claim>` for `robot-<claim>` alone. The shared Role,
  the shared policy's rules, the shared audiences and `MACHINES_API_APPS`
  keep each claim's entries until `machinesAPI.claimObjectsOnly: true` in
  the cluster's pins, in a change of its own once the claims' objects are
  verified there, takes them out: the Role `machines-api-robots` and its
  binding go, the waypoint's shared `AuthorizationPolicy` stays with no
  rules, which matches nothing and so still refuses what no claim's policy
  admits, the shared `RequestAuthentication` keeps `kubectl` alone, and the
  server finds its apps by the watch alone (marina, from 2026-11-30). From
  0.13.0 the server reads no list at all, so `MACHINES_API_APPS` is never
  rendered, and cue vet refuses a cluster that runs machines-api 0.13.0 or
  later without `claimObjectsOnly`: run 0.12.0 first and verify the claims'
  objects, since the labels and the watch's grant come with it. The
  sign-in objects carry `argocd.argoproj.io/sync-options: Prune=false`
  while this component renders them, so the sync that moves them cannot
  delete them first: Argo CD reads a prune's options from the live object,
  this Application skips the prune, and `project-<claim>`'s apply takes the
  objects over and, under the same field manager, drops the annotation.
  Merge that guard and let it sync before the pin moves. istiod joins every
  RequestAuthentication on the waypoint into one filter that passes a token
  any rule verifies, so one app's token is kept off another app's host by
  the AuthorizationPolicy's `request.auth.audiences` condition
  (`rbac_access_denied_matched_policy[none]` in the waypoint's log), not by
  the RequestAuthentication. A token for an audience no rule names is
  refused by the RequestAuthentication with 403, not 401
  (`jwt_authn_access_denied{Audiences_in_Jwt_are_not_allowed}`).

- **Apps a person creates** (`MachinesAPI.appRecords`). From machines-api
  0.18.0, a member's `fly apps create` and the create step of `fly launch`
  write an `App` (the App kind, `app-definition`), which KRO expands; the
  create is held until the app's namespace, the server's Role there, its
  ServiceAccount, its atespace and its robot Secret are ready. The rules
  gain `maxAppsPerMember` and `maxApps`, 3 and 25, defaults in
  `MachinesAPI.appRecords` for every cluster with no field of a cluster's
  own, which an older release would refuse, so they render only from
  0.18.0. On a cluster that names `app-definition` the component renders
  the `ClusterRole` and `ClusterRoleBinding` `machines-api-apps`: `create`,
  `get` and `list` on `apps` of `machines.holos.run`, and
  `get` on `organizations` of `quay.holos.run`, by which the server names a
  registry organization of the app's name the platform did not make. A
  Namespace of the name is checked with the `list` on namespaces of
  `machines-api-app-namespaces`, the rest of the deploy path under the
  Roles the App's children grant, and the atespace through Substrate.
  Only the creator reaches the app, and `fly apps list` lists the caller's
  own apps. From machines-api 0.20.0 the `ClusterRole` also grants `delete`
  on `apps`: the creator's `fly apps destroy` deletes the `App`, the
  platform's admission lets the server do so (`app-writers`), and KRO
  removes all it expanded, the Quay organization and its images among
  them, and frees the name.

- **Images copied into the app's organization** (`MachinesAPI.imageCopy`).
  From machines-api 0.27.0, with the registry front, an app's image may be
  any repository in its own Quay organization, `<quay>/<app>/<anything>`,
  and a compose container's image from a registry on
  `providers.machinesAPI.apps.imageCopy.from` in `clusters.cue`, by default
  `ghcr.io/holos-run` and `docker.io/onyxdotapp`, or on the app's AppKind's
  `registries`, is copied at `Launch` and `Update` into
  `<quay>/<app>/<name>`, pinned by digest, with the organization's robot;
  any other is refused with a sentence. The rules gain `copyFrom`,
  `copyMaxMB` (4096) and `copyTimeoutSeconds` (600), which an older release
  would refuse, so they render only from 0.27.0, and each opted-in claim's
  Role `machines-api` gains `get` and `create` on `repositories` of
  `quay.holos.run` in its namespace, where the server makes the copy's
  repository public before it pushes, as a `Repository` like the claim's
  own. The admission policy `machines-api-copied-repositories`, with its
  binding, holds what the server may write there to a copy's shape: a
  create alone, with no adoption, webhook or CA bundle, the platform's Quay
  credentials as the claim's own Repository names them, public, in the
  claim's own organization, labelled `machines.holos.run/copied-image`,
  never the claim's own repository's name, and named for its Quay
  repository with each `_` and `.` a `-`. A copy source is a dotted DNS
  host (`#CopySource`), never an IP address or a name of the cluster's own
  network. The server reads the sources anonymously over the pod network,
  at public addresses alone; no policy here restricts its egress.
  `TestMachinesAPIImageCopyEnabled` renders this path with the gate open,
  with `RENDERTEST_TOOLS=1`.

- **An app's data services** (`MachinesAPI.dataServices`). Substrate's
  egress gateway carries no plain TCP, so a Machine reaches its app's
  PostgreSQL and Valkey over TLS that the gateway passes through unread:
  from machines-api 0.28.0, with secrets on, the server gets
  `MACHINES_API_DATA_SERVICES` and `MACHINES_API_DATA_SERVICE_PORTS`, and at
  each deploy writes a `tls_passthrough` rule into the app's actors' egress
  policies for each Service in the app's namespace labelled
  `machines.holos.run/tls-passthrough: "true"`: its full name,
  `<service>.<app>.svc.cluster.local`, and the Service ports whose target
  port is a data port, `MachinesAPI.dataServices.ports`, by default 5432,
  6379 and 6432. Only those ports are reachable through the passthrough,
  and they are the ports the namespace fences, below. The server passes
  over an ExternalName Service, one with `externalIPs`, one with no
  selector, and one with an EndpointSlice the endpointslice controller did
  not write. Marking, unmarking or deleting a Service reaches a Machine at
  its next deploy. Each opted-in claim's Role `machines-api` gains `get`
  and `list` on `services` and `list` on `endpointslices` in its namespace.
  A data service serves TLS from its first byte, with a certificate for
  that name: PostgreSQL 17 or later from CNPG, whose server certificate
  names its `-rw`, `-ro` and `-r` Services' full names already, dialed with
  `sslnegotiation=direct` and the ALPN protocol `postgresql`; Valkey with
  `--tls-port` and `--port 0`. The gateway, in the mesh with secrets on,
  reaches them over HBONE as `cluster.local/ns/ate-system/sa/atenet-egress`,
  and each opted-in claim's namespace, an App record's among them through
  the Claim definition, gets the AuthorizationPolicy `data-services`: a
  DENY on the data ports of every caller that is neither that identity nor
  a workload of the namespace itself. It stops the pods of other
  namespaces and plaintext callers. It does not stop actors: that one
  identity carries the egress of every actor of every atespace on the
  cluster, and an atespace's owner writes its own actors' egress policies
  through Substrate's API (with the `ate-client` token, as
  product-buildkit and product-planboard make theirs). So an actor of any
  atespace whose policy names `pg-rw.<app>.svc.cluster.local` passes the
  gateway and this DENY, and only the data service's own TLS and
  credentials stand in its way. Confining a data service to its own app's
  actors needs Substrate to give each atespace an identity of its own
  toward the mesh. The proof on marina is the Preview_Environments item
  actors-reach-postgresql-and-valkey-through-tls-passthrough.
  `TestMachinesAPIDataServicesEnabled` renders this path with the gate
  open, with `RENDERTEST_TOOLS=1`.

- **The kinds' credentials** (`MachinesAPI.credentials`). From
  machines-api 0.29.0, with secrets on, an AppKind may list credentials,
  such as the Anthropic key, which the egress gateway puts into its
  Machines' requests to one host in place of a placeholder header, so no
  Machine and no app database holds them. The server writes the https rule
  and is the gateway's second credential provider, `machines.holos.run`,
  on `machines-api-credentials.machines-api.svc:8083`, gRPC over mutual
  TLS; atenet-egress gets its flags beside the bundled `k8s.io` provider.
  Its values are `MachinesAPI.credentials.platformSecrets`, copied into
  this namespace from the platform secrets of the same names in
  `seabank-prj-platform` (today `anthropic-api-key`, key
  `ANTHROPIC_API_KEY`), which the server may `get` by name and nothing
  else. It gives a value only to an actor of an app of the kind whose
  policy uses the provider's URIs in exactly its own rules, and only after
  that policy has held one version for
  `MachinesAPI.credentials.settleSeconds` (`MACHINES_API_CREDENTIAL_SETTLE`,
  30s). That must exceed the gateway's policy cache TTL (10s, never set
  here) and its 4s policy fetch timeout. The render fails otherwise, and
  `TestMachinesAPICredentials` fails if atenet-egress ever sets
  `--egress-policy-cache-ttl`. Each deploy therefore gives up to 30s of
  retryable 503s to a Machine's requests that carry the credential's
  header. The port's DENY admits only the gateway's mesh identity, which
  keeps the pods of other namespaces out but not actors, who reach it
  through the gateway. The server's check of the caller's pod certificate
  for the gateway's SPIFFE ID is the only gate against an actor. Rollout:
  the server's serving certificate names the Services that select its pod
  when the pod asks for it, so the Service `machines-api-credentials` must
  exist before the pod; Argo CD applies a Service before the Deployment of
  the same sync, and a pod made before it needs a restart.
  `TestMachinesAPICredentialsEnabled` renders this path with the gate open,
  with `RENDERTEST_TOOLS=1`.

- **Sets of related claims** (`MachinesAPI.sets`, the pin
  `machinesAPI.sets`). From machines-api 0.33.0, with secrets, appRoles,
  requestPath and login, a member record names its root in `spec.root`,
  and the root's UID in the annotation `machines.holos.run/root-uid`, both
  of which `app-record-root` keeps as they were created on every cluster
  with App records, so a member belongs only to the root it joined, never
  to one made again under the name. Whoever joins needs the owner or
  editor role on the root's project at the create alone: one who later
  loses the role keeps the member, and the member its reach into the root,
  until the member is destroyed. There is no revocation. When the server admits a member it writes in its own
  namespace, and only there, the Service `set-<root>`, the app plane's
  Service again under the root's name, on the waypoint and owned by the
  root's record, and the AuthorizationPolicy `member-<member>` on the
  waypoint, owned by the member's record: one rule admits the egress
  gateway's mesh identity to `set-<root>.machines-api.svc.cluster.local`
  with an `X-Holos-Actor` header, and the rest are the member's own
  sign-in rules with the root's project groups, so a person with a role on
  the root opens its members. The member's actors reach the root with an
  http egress rule for that host on 8082 that sets their actor JWT, which
  the server checks on the app plane and takes off; the waypoint takes no
  token of Substrate's issuer, since istiod cannot fetch its keys (its
  IdP serves with the servicedns signer's certificate). The Role
  `machines-api-sets` grants Services and AuthorizationPolicies in
  `machines-api`, and the admission policy `machines-api-sets` holds every
  such write of the server's to those two shapes, a member's sign-in rules
  to the root's role groups alone. Its bound on the egress rule is a shape:
  the set's hosts come from the policy's own root label, so the server's
  check of the actor JWT against the live set is what decides who reaches
  a root. A member kind, an AppKind
  that joins a root, needs 0.33.0's AppKind CRD too, whose rule no longer
  refuses a kind that joins and sets no `root`. No cluster pins it yet.
  `TestMachinesAPISetsEnabled` and `TestMachinesAPISetsAdmission` render
  and load this path with `RENDERTEST_TOOLS=1`.

- **The onyx-standalone-v2 kind** (`OnyxStandalone`,
  `components/onyx-standalone.cue`). An Onyx preview that holds its own
  data, from the holos-run/onyx-foss fork's `compose.standalone.yaml`
  (`docs/forks.md`), on a Managed Postgres. Its record, an
  `OnyxStandaloneV2`, is a root beside `App` (`KRO.app.others`): its
  definition, `onyx-standalone-v2`, nests the same Claim and MachinesAPI as
  an App's, with the kind's quota, and adds resources of its own
  (`AppRootExtras`, `components/project/onyx_standalone.cue`) in the
  namespace the Claim made. It makes no database. A person launches it as a
  Fly.io customer gets a database, from `backend/` of the onyx-foss fork:
  `fly launch --kind onyx-standalone-v2 --db=mpg --ha=false --config
  ../deployment/fly/fly.standalone.toml`. Launch's stock Managed Postgres
  path makes a `ManagedPostgres` on the basic plan, waits for it, reads
  `fly-user`'s password and sets `DATABASE_URL`; at the deploy,
  machines-api attaches the service, whose host the URL names, and sets
  `DATABASE_CA_PEM`. The definition merges the two fly secrets that are no
  database's into the app's one Secret, `machines-api-secrets`, by an
  `ExternalSecret`: `USER_AUTH_SECRET` from a Password generator's Secret
  `onyx-user-auth`, and `WEB_DOMAIN`, the app's URL, read through a
  SecretStore whose ServiceAccount may get `onyx-user-auth` in the app's
  namespace and no other. A person's own `fly secrets set` keys stay.
  External Secrets adds its managed label and data-hash annotation to the
  Secret and watches it, so one of these two that a person changes or
  removes is put back at once. kro-app-guard holds KRO's writes of these to
  exactly the definition's, by the `OnyxStandaloneV2` kind, and admits a
  root's own child only in a namespace whose Claim is of a root of the same
  kind: a Claim's Namespace carries `machines.holos.run/root-kind` from the
  instance kind label KRO stamps on the Claim, its root's kind, which no
  definition can set. So an `App` and an `OnyxStandaloneV2` of one name
  never write into each other's namespace. app-writers and app-record hold
  an `OnyxStandaloneV2` as they hold an App, and name the record's kind in
  their refusals. The AppKind caps a Machine at 3 CPUs and 6144 MB
  (marina's gVisor workers have 3950m each, and Substrate refuses an actor
  larger than every worker), one record on the cluster (one 3-CPU actor
  fits on marina's general workers today), the registries
  `ghcr.io/holos-run` and `docker.io/onyxdotapp`, and the Anthropic
  credential. Its Machine count cap is two, the least a kind may have, but
  a preview runs one Machine, deployed with `--ha=false`: two would both
  run `alembic upgrade head` on the one database. gutenberg-mcp, which the
  plan named, and its egress to `gutendex.com` and `www.gutenberg.org` are
  deferred: no image of it is in an allowed registry (an AppKind lists
  plain egress from machines-api 0.35.0, `egress`, so the hosts can follow
  it). The kind's first version, `onyx-standalone`, ran a CloudNativePG
  `Cluster` of its own in the app's namespace; the item
  remove-the-old-onyx-graph-versions removed it once no app of it was left.
  The second keeps its name, since machines-api names a kind's credentials
  by the kind's name. It renders only where all of that can run: App
  records, image copy, credentials, the managed data services and the
  cluster holding `anthropic-api-key`; today that is marina and treasury.
  `TestOnyxStandaloneRendered`, `TestOnyxStandaloneKind`,
  `TestOnyxStandaloneDefinition`, `TestOnyxStandaloneGuards` and
  `TestOnyxStandaloneGuardCEL` check it.

- **The onyx-root-v2, onyx-data, onyx-app and onyx-live kinds**
  (`PersistenceLayer`, `components/persistence-layer.cue`), whose records
  are `PersistenceLayerV2`, `LayerApp`, `OnyxPreview` and `OnyxLive`. The
  shared model of Onyx previews: a set of related claims whose root is a
  persistence layer, one for each alembic revision, its `schema`
  parameter. `onyx-root-v2` and `onyx-data` are made by the creator client
  `previews-worker` alone and count toward no person's cap; `onyx-app` is
  made by people with `fly launch --kind onyx-app --root <layer>`.
  `onyx-live` is the layer's live app, `<layer>-live`: onyx-app's Machine,
  quota, set, registries and credential, made by `previews-worker` alone,
  which deploys it at the head of the fork's default branch
  (holos-run/previews, `DeployLive`), so the demo shows the version the
  previews come from. It is a kind of its own since machines-api lets a
  kind be made by people or by the clients its AppKind names, never both;
  its `records.max` is 2, one for each of two layers, and it writes its own
  `WEB_DOMAIN` as a preview does. As a member of a kind that does not serve,
  it keeps its layer's background running.

  The root, `onyx-root-v2`, whose definition is `persistence-layer-v2`,
  makes no database, no Valkey and no CA. The `previews-worker` makes a
  `ManagedPostgres` and a `ManagedValkey` through the Fly API, waits for
  both, and makes the layer with the parameters `schema`, `postgres` (the
  Postgres id) and `valkey` (the Valkey name), each held to a pattern by
  the record's schema. The definition
  (`components/project/persistence_layer.cue`) reads each service's
  record, once KRO reports it Ready, and, in the namespace named for the
  record, its credentials and CA Secrets as KRO external references
  (`AppRootRefs`), only when the record says the layer's creator made it.
  KRO types a Secret's data as bytes and writes no bytes into a template,
  so each copied key is `dyn(base64.encode(...))` of the reference's: the
  base64 string the API takes for a value of `data`. It copies `fly-user`'s
  URL, the Valkey URL and both CAs into `layer-managed-services` in the
  layer's namespace, generates the S3, OpenSearch and `USER_AUTH_SECRET`
  credentials, and writes the set's secrets, `machines-api-set-secrets` and
  `machines-api-set-owner-secrets`, each by an `ExternalSecret` through a
  store that reads exactly the Secrets they come from. machines-api,
  granted `get` on those two Secrets in the layer's namespace by a Role the
  definition writes, gives their keys to every live member's Machines at
  boot beside the member's own (`MachinesAPI.setApps`, machines-api
  0.35.0). Every app of the layer, the members and `onyx-data`'s apps
  alike, gets `fly-user`'s `DATABASE_URL`, as one `fly mpg attach` gives a
  Fly customer's app, with `REDIS_URL`, `DATABASE_CA_PEM` and
  `REDIS_CA_PEM`, and the layer apps' set names (`S3_ENDPOINT_URL`,
  `OPENSEARCH_HOST`); least privilege in Onyx's database is out of the
  demo's scope. The members' set secrets hold RustFS and OpenSearch
  credentials scoped to the layer's data; the owner set secrets, which
  `onyx-data`'s apps alone get, the owner's, and the members' passwords as
  `HOLOS_MEMBER_*`, from which the background makes those users, and no
  `HOLOS_MEMBER_POSTGRES_*`. Only the External Secrets controller may write
  either set secret, in any namespace (`machines-api-set-secret-writers`),
  since machines-api attaches a member to a root-less service the set
  secret names. A member never reads the layer's other Secrets. The
  layer's first version, `onyx-root`, ran a CloudNativePG `Cluster`, a
  Valkey `StatefulSet` and a CA of its own in the layer's namespace; the
  item remove-the-old-onyx-graph-versions removed it, with its
  CertificateRequestPolicies, once no layer of it was left.

  `onyx-data` is the layer's apps, `<layer>-rustfs`, `<layer>-opensearch`
  and `<layer>-background`, deployed from the fork's
  `deployment/fly/layer-*` files; its AppKind sets `sets.serves`, so each
  answers the layer's other members on its own set name,
  `set-<layer>-<app>.machines-api.svc.cluster.local:8082`, where
  machines-api checks the member's actor JWT, and `egress: [holos.run]`, a
  TLS passthrough rule on 443 for the docs the background indexes. Only the
  platform writes an AppKind, so only it sets `egress`; the refusal of the
  cluster's own names (`.svc`, `.cluster.local`, `.internal`, `.local`) is a
  guard against a mistaken name, not a network check, and a public name that
  resolves to a private address is not refused. With
  `pins.machinesAPI.memberWorkers` (`MachinesAPI.memberWorkers`,
  machines-api 0.36.0) the AppKind also sets `sets.runsWithMembers:
  [background]`, so machines-api runs `<layer>-background`, which answers no
  request, exactly while the layer has members of a kind that does not
  serve, its previews: it starts it again when it stops or crashes, keeps
  it out of idle suspend, and suspends it once the last preview is gone,
  which frees its 3 CPUs.
  `machines-api-sets` admits a serving member's Service, labelled
  `machines.holos.run/set-app` with its own name `<root>-<suffix>`, and a
  member's actor rule to the hosts of its root's serving members. An
  `onyx-app` writes its own `WEB_DOMAIN`. gutenberg-mcp and its egress
  to `gutendex.com` and `www.gutenberg.org` are deferred for `onyx-app`
  as for onyx-standalone-v2: no image of it is in an allowed registry. The
  caps: 3 CPUs on each Machine, not the plan's 4 for a preview, since a
  Machine runs on one of marina's general workers, which have 3950m each;
  6144 MB for a layer app and 8192 MB for a preview or a live app; two
  layers, six layer apps, four previews and two live apps on the cluster.
  It renders only where onyx-standalone-v2 can, with sets, the creator
  client, `setApps` and the owner set secrets
  (`MachinesAPI.ownerSetSecrets`); today that is marina and treasury.
  `TestPersistenceLayerRendered`, `TestPersistenceLayerKinds`,
  `TestPersistenceLayerDefinition`, `TestPersistenceLayerGuardCEL`,
  `TestPersistenceLayerV2Rendered`, `TestPersistenceLayerV2Kind`,
  `TestPersistenceLayerV2Definition`, `TestPersistenceLayerV2GuardCEL` and
  `TestSetsPolicyServingMembers` check them.

The host is one of `IngressGateway.hosts`, and every key there, with `k8s`
and the label of a cluster's named API endpoint under its ingress domain,
`api` on marina, is a name no claim may take (Adding a project, below). An
app answers in a zone of its own, `<app>.app.<ingress domain>`
(`MachinesAPI.domain`), on the ingress Gateway's `apps` listener, so `app`
is reserved too, as every deployment provider's zone label and namespace
are, read from its `#Platform` (`Projects.reserved`).

#### The AppKinds' namespace

Up to machines-api 0.43.0 an `AppKind` is cluster-scoped. From 0.44.0 it is
namespaced, and every one is in the server's own namespace, `machines-api`
(`MachinesAPI.appKinds.namespaced`, from the release in the cluster's pins):

- Each `AppKind` names the namespace, and the server gets it as
  `MACHINES_API_KINDS_NAMESPACE` and reads no other.
- The server's `get`, `list` and `watch` on `appkinds`, and the write of
  `appkinds/status`, are in the Role `machines-api-app-kinds` there. The
  ClusterRole of the same name keeps the KRO definitions and the records of
  the kinds, which are cluster-scoped still.
- With the variable set the server takes a cluster that serves no `AppKind`,
  or a namespace that holds none, for a fault: it refuses the calls that need
  a kind until they are back, and changes nothing in the background. A server
  before 0.44.0 takes the same for a cluster that registers no kinds, does
  not find the apps of any kind but `app`, and refuses their credentials.
- `app-kind-writers` holds an `AppKind` in any namespace to Argo CD, as it
  held the cluster-scoped one.

Kubernetes refuses a change of a CRD's scope, so moving a cluster's pin
across 0.44.0, in either direction, is not a sync. Argo CD compares
server-side (`controller.diff.server.side`), and the API server refuses that
comparison's dry run of the new CRD over the old one. `machines-api` then has
a `ComparisonError`, its sync status is `Unknown`, and it does not sync: the
old server goes on over the old CRD and the old kinds. But the root's sync
waits at `machines-api`'s wave, so no later wave moves, and the `Promotion`
times out, for this commit and each one after it. `machines-api` does not heal
itself either. So hold the cluster and replace the CRD by hand. Vendor the
release's CRDs beside the old ones
(`components/machines-api/vendor/<version>/`) and move one cluster in a pull
request of its own, shipyard before marina this once, since it has one kind
and no app. On that cluster:

1. Before the merge, turn auto-promotion off
   ([docs/bootstrap-and-break-glass.md](../docs/bootstrap-and-break-glass.md),
   Freeze), then stop the automated sync of the root, `argocd-apps`, and of
   `machines-api`, in that order, since the root puts its child's back. On
   marina also pause whatever reads its apps, such as the previews worker's
   Schedule `poll-schema`, which an editor of its claim does. From the merge
   on, the newest `Freight` has the new CRD. To give up before step 3, keep
   the hold, revert the pin, and go to step 5 with the revert's `Freight`.
2. Save the `AppKind`s and the CRD, and the UIDs of the records. No record or
   `ResourceGraphDefinition` may have an owner reference to an `AppKind`,
   which the garbage collector would follow.
3. Scale the server to zero, and wait for its pod to go. Then delete the CRD,
   which deletes every `AppKind`: the API server removes them itself, past
   `app-kind-writers`.
4. Set `machines-api`'s `targetRevision` to the new components digest, which
   the new `Freight` names in its annotation `run.holos.distro.components`,
   and sync the CRD alone. Then delete the pod
   `argocd-application-controller-0` and wait for the new one. The controller
   keeps what it learned of the API, each kind's scope too, for up to six
   hours on the pod's own disk (`KUBECACHEDIR`), and a sync of the `AppKind`s
   with the old scope fails. Then sync the whole `Application`, which brings
   the kinds, the Role and the new server.
5. When every `AppKind` is Ready, promote the `Freight` by hand, and only once
   the root is on it put back the root's automated sync: a root that heals
   itself on the old digest would put back the old release. Turn
   auto-promotion on last.

The way back is the same with the releases exchanged, but sync the `AppKind`s
before the rest, since a server before 0.44.0 must never start without them.
Only Argo CD writes an `AppKind`, so put saved ones back through a sync. The
admin can also write them as Argo CD's account (`--as`), which goes around
`app-kind-writers`: it is break-glass, for when Argo CD cannot sync, and a
platform owner decides it each time. `TestAppKindScopeReplaced`
(`holos/rendertest`) runs the replacement, both ways, under the committed
policy.

#### Managed data services

From machines-api 0.45.0 the platform registers managed Postgres, for stock
`fly mpg`, and managed Valkey, for stock `fly redis`, as two
`DataServiceKind`s (`DataServices`, `components/data-services.cue`), in the
server's own namespace beside the `AppKind`s. Marina pins 0.49.1 and renders
them; shipyard stays on 0.44.0, which has no `DataServiceKind` CRD.
0.48.0 creates records from `fly mpg create` and `fly redis create`,
attaches them to apps (its README, Attachments), and manages a managed
Postgres's users and databases (its README, Users and databases). A person
names a Valkey with `fly redis create --name`, and the name becomes its
namespace, so the server refuses the prefixes and names no app may take: it
reads them from the policy `app-record`, its binding and the ConfigMap
`kro/app-admission`, by name (`machines-api-platform-names`). From 0.49.0 a set member
attaches the managed services, with no root, that its root's set secret
names when the root's creator made them, as the members of `onyx-root-v2`
do.

| Kind | Record | Definition | Plans |
| --- | --- | --- | --- |
| `postgres` | `ManagedPostgres` (`managedpostgreses`) | `managed-postgres` | `dev-256` (250m, 256 MiB, 1 GiB), `basic` (500m, 1 GiB, 10 GiB, the default), `starter` (1 CPU, 2 GiB, 20 GiB) |
| `valkey` | `ManagedValkey` (`managedvalkeys`) | `managed-valkey` | `ekQ85Yjkw155ohQ5ALYq0M`, "Valkey on Holos, 256 MB" (100m, 384 MiB, 1 GiB, the default), `valkey-1gb`, "Valkey on Holos, 1 GB" (250m, 1536 MiB, 4 GiB) |

A postgres plan id is a key of flyctl's `MPGPlans`, and `basic`, which
`fly mpg create` sends with no `--plan`, is one of them; the valkey default
is the id `fly redis create` sends with no `--plan`. The sizes are marina's:
the services run on its general nodes beside the gVisor workers, so there is
no `launch`, `scale` or `Performance`. Each kind caps its records at 4 on the
cluster and 2 a creator, and names the creator client `previews-worker`
beside people. A record's namespace has a ResourceQuota of the kind's
`quota` (postgres 2 CPUs, 4Gi, 25Gi of volumes; valkey 1 CPU, 2Gi, 5Gi) and
the claims' LimitRange.

A record is what machines-api writes for a service: cluster-scoped, named
for the service's id, labelled `machines.holos.run/creator`,
`machines.holos.run/creator-client` and `machines.holos.run/data-service-kind`,
with `spec.creator` (`issuer`, `subject`, `username`, `email`), `spec.org`,
`spec.name` (the name the creator gave it), `spec.product`, `spec.plan`,
`spec.resources` (`cpu`, `memoryMB`, `diskGB`, the plan's), the kind's
defaults, `spec.postgres.majorVersion` (18, the pinned image's) or
`spec.valkey.maxmemoryPolicy` (`noeviction`), and `spec.root` for a service of
a set. A `ManagedPostgres` also takes `spec.postgres.users[]`, each
`{name, role, passwordGeneration}` with `role` one of `schema_admin`,
`writer` and `reader` and `passwordGeneration` an integer from 0, and
`spec.postgres.databases[]`, each `{name}`, which machines-api 0.47.0
writes for `fly mpg users` and `fly mpg databases`, and raises a user's
`passwordGeneration` for `fly mpg users rotate-password`.

KRO expands a record, as it expands an `App`, but with no `Claim` and no
`MachinesAPI`: the definition (`components/project/data_services.cue`) makes
the Namespace of the record's name itself, the service's own project,
labelled `holos.run/project`, `machines.holos.run/managed-service: <product>`
and `istio.io/dataplane-mode: ambient`, never `machines.holos.run/app`, and
in it:

- the data-port DENY `data-services`, as an opted-in claim's namespace has;
- machines-api's Role and RoleBinding `machines-api-data-service`: `get` and
  `list` on Services, `get` on the AuthorizationPolicy `data-services`, and
  `get` on the Secrets `<product>-credentials` and `<product>-server-ca`, and
  for postgres on `postgres-user-<name>` of each user of the spec, by an
  expression, so KRO keeps the names in step with the spec;
- a CA of the service's own: a self-signed Issuer `<product>-selfsigned`
  makes the CA `<product>-signing-ca`, whose name constraints permit the data
  Service's full name alone and no IP address, and the CA Issuer
  `<product>-ca-issuer` signs the server certificate `<product>-tls` for that
  one name. The platform's CertificateRequestPolicies
  `managed-<product>-ca` and `managed-<product>-server` (`components/private-ca`)
  approve exactly those two requests, only from those Issuers, and only in a
  namespace labelled with the product and with the instance kind KRO stamps
  on a Namespace the record made;
- the credentials, from a Password generator `<product>-password`, each
  written once (`refreshPolicy: CreatedOnce`), so none rotates under an
  attached app. A user's password is written by an ExternalSecret of its
  generation, `postgres-user-<name>-<passwordGeneration>`, once, into the
  Secret `postgres-user-<name>`, which it does not own
  (`creationPolicy: Orphan`, `deletionPolicy: Retain`), annotated
  `machines.holos.run/password-generation` and labelled `cnpg.io/reload`. A
  raise of the generation makes a new ExternalSecret, which writes a new
  password over the Secret, and KRO prunes the old one; CloudNativePG puts
  the new password in force at once. Nothing else rotates it: External
  Secrets makes a new password at every refresh, and `refreshPolicy:
  OnChange` would refresh at any change of the ExternalSecret's labels and
  annotations, among them KRO's version at an upgrade and a collection
  item's index and size when another user is added. The Secret of a user
  stays until the namespace goes. External Secrets takes a Secret it does not
  own as valid, so it does not write one deleted by hand again: `fly mpg
  users rotate-password` makes a new one;
- for postgres, a CloudNativePG `Cluster` `postgres`, one instance of the
  plan's size, `enableSuperuserAccess: false`, TLS with the service's
  certificate, and `postgres-rw` the one Service, labelled for passthrough.
  It bootstraps `fly-db` owned by `fly-user`, which is in `schema_admin`, as
  flyctl's URL names them, makes the group roles `schema_admin`, `writer` and
  `reader`, and gives `writer` DML and `reader` `SELECT` on what `fly-user`
  makes in `fly-db` by `fly-user`'s default privileges. The group roles,
  `fly-user` and each user of the spec are managed roles, and each database
  of the spec a CloudNativePG `Database` `postgres-db-<name>` owned by
  `fly-user`, so KRO keeps them as the record says. A known limit: the
  grants and default privileges are in `fly-db` alone. `schema_admin` may
  create in `fly-db`'s `public` schema, and `writer` and `reader` reach only
  the tables and sequences `fly-user` makes there. Another database's
  `public` schema belongs to `fly-user`, its owner, and the three roles get
  nothing in it until a later item grants them. The Cluster names the
  service's certificate as its server CA and no client CA, so CloudNativePG
  makes its own client CA, with its key, as `postgres-ca`: the copy of the
  service's CA is `postgres-server-ca` for that reason, and machines-api's
  Role never names `postgres-ca`. CloudNativePG reloads the server
  certificate when cert-manager renews it.
- for valkey, a StatefulSet `valkey` of one replica, TLS alone on 6379, its
  `maxmemory` two thirds of the plan's memory, the persistence layer's
  restricted ACL on `default`, `appendonly yes` on a volume of the plan's size
  that a destroy deletes (`whenDeleted: Delete`), and its Service `valkey`,
  labelled for passthrough. Valkey 8.1, the pinned image, reads its
  certificate only at its start; `tls-auto-reload-interval` came in Valkey
  9.1. So the pod template carries `machines.holos.run/tls-revision`, the
  server certificate's `status.revision`, which cert-manager raises at each
  renewal, a month before the certificate's year ends: KRO's next reconcile
  changes the template and the StatefulSet rolls the pod onto the renewed
  certificate, with its data on the volume, and no one has to restart it.

The data-port DENY is there before the data: the CloudNativePG `Cluster`,
the Valkey StatefulSet and its Service each wait for it
(`machines.holos.run/after-authorizationPolicyDataServices`).

The Secrets a later item reads, in the service's namespace, the same names
for every service of the product:

| Secret | Keys |
| --- | --- |
| `postgres-credentials` | `username` (`fly-user`), `password`, `host` (`postgres-rw.<id>.svc.cluster.local`), `port` (5432), `database` (`fly-db`), `uri` (`postgresql://fly-user:<password>@<host>/fly-db`) |
| `postgres-user-<name>` | the same keys for each user of `spec.postgres.users`, annotated `machines.holos.run/password-generation` with the generation of its password |
| `valkey-credentials` | `username` (`default`), `password`, `host` (`valkey.<id>.svc.cluster.local`), `port` (6379), `uri` (`rediss://default:<password>@<host>:6379`) |
| `postgres-server-ca`, `valkey-server-ca` | `ca.crt`, the service's CA, for `DATABASE_CA_PEM` or `REDIS_CA_PEM`; never `postgres-ca`, CloudNativePG's own client CA |

A `ManagedPostgres`'s status says what machines-api waits for, each list
sorted: `status.postgres.rolePasswords`, each role whose password
CloudNativePG has put in force as `<role>=<the resourceVersion of the Secret
it applied>`, from the Cluster's `status.managedRolesStatus.passwordStatus`,
and `status.postgres.databases`, the names of the `Database`s whose
`status.applied` is true.

Only machines-api writes a record, and KRO its children, as for an app
record: `app-writers`, `app-record`, `app-record-root` and `app-record-ready`
hold the record kinds as they hold the roots, `app-record-ready` letting
machines-api change, beside its annotations, a `ManagedPostgres`'s
`spec.postgres.users` and `spec.postgres.databases` and no other key of its
spec or of `spec.postgres`, `data-service-record` holds a
record to its kind's label, product, plans and their sizes, the pinned major
version and the user and database names the definition keeps, and
`app-kind-writers` holds a `DataServiceKind` to Argo CD and its status to
machines-api. kro-app-guard admits a service's child only in the Namespace
the record of the same kind and name made, a child of a collection by its
prefix and a DNS label, and machines-api's Role with, beside its fixed
names, only `postgres-user-<DNS label>` in its rule on Secrets. The server's grant is `get`, `list` and `watch` on
`dataservicekinds` and the write of their status in the Role
`machines-api-app-kinds`, and `create`, `get`, `list`, `watch` and `delete` on
the records in the ClusterRole `machines-api-data-services`.
`TestDataServicesRendered`, `TestDataServiceKinds`,
`TestDataServiceDefinitions`, `TestDataServiceGuardCEL`,
`TestDataServiceRecordCEL`, `TestDataServicePostgresUsers` and
`TestDataServiceUsersCEL` check them, and `TestAdmissionPolicies` in a real
API server.

At rollout, Argo CD applies the `DataServiceKind` CRD before the kinds in
machines-api's sync, and the two definitions in app-definition's wave 1,
after the App's, as the other roots' definitions (`argocd.argoproj.io/sync-wave: "1"`);
machines-api reports a kind Ready once KRO reports its definition Active.
Check that both ResourceGraphDefinitions are Active
(`kubectl get rgd managed-postgres managed-valkey`) before a record is made.

#### A person's sign-in

This is `MachinesAPI.login`. With `machinesAPI.login: true` in the
cluster's pins, from machines-api 0.16.0
with holos-controller 0.26.0, a member of the organization who has no app
signs in with `kubectl machines login --server https://machines-api.<ingress domain>`,
the device flow against the realm, and `eval "$(kubectl machines env)"`
points flyctl at the service with their own token. The component renders
the public `Client` `machines-api`, the service's own, so the service never
receives a token the Kubernetes API accepts: the device grant alone, PKCE,
full scope off and the audience mapper, so the access token's `aud` is
`machines-api` alone, and an access token lifespan of one hour, enough for
a `fly launch`, since flyctl reads `FLY_API_TOKEN` once. It renders, in
`keycloak`, the `Group` `/platform/members` and its `GroupMembership`,
whose members are the cluster's `providers.machinesAPI.organizationMembers` in `clusters.cue`,
each a person with a login on the cluster, so adding a member is a commit.
The server gets `MACHINES_API_OIDC_ISSUER` (the realm),
`MACHINES_API_OIDC_ISSUER_CA_FILE` (the private root),
`MACHINES_API_OIDC_AUDIENCE` and `MACHINES_API_OIDC_AUTHORIZED_PARTY`
(`machines-api`), and `MACHINES_API_OIDC_MEMBER`, which tests the groups
claim for `/platform/members`. On marina the members are
`jeff@bank.internal` and `ri.pienaar@bank.internal`.

#### The creator client previews-worker

This is `MachinesAPI.creatorClient`, an adapted exception to ADR 0002
(Amendment, 2026-12-05), beside Temporal's, and to app-writers' create by a
person alone (Preview_Environments, the-previews-worker-creator). With
`machinesAPI.creatorClient: true` in the cluster's pins, from machines-api
0.34.0 with `login`, the server also takes the access token of one named
platform client, `previews-worker`, from the client credentials grant, as
a creator: `MACHINES_API_CREATOR_CLIENT` (`previews-worker`),
`MACHINES_API_CREATOR_CLIENT_ISSUER` (shipyard's realm, by
`Keycloak.#IssuerOf`, the formula of every cluster's issuer),
`MACHINES_API_CREATOR_CLIENT_ISSUER_CA_FILE`,
`MACHINES_API_CREATOR_CLIENT_AUDIENCE` (`machines-api`),
`MACHINES_API_CREATOR_CLIENT_PROJECT` (`previews-team`) and
`MACHINES_API_CREATOR_CLIENT_TITLE` (`the layer workflow`).

- **The token.** An access token, `typ` Bearer, whose `aud` is
  `machines-api` alone and whose `azp` is `previews-worker`; a person's has
  `azp` `machines-api`, the login client, so the server tells them apart by
  `azp`, and refuses an ID token issued to the client.
- **What it creates.** Only the records of a kind whose `AppKind` names it
  in `creators` (`AppKinds`, `components/app-kinds.cue`), and a person none
  of those. `onyx-root-v2`, `onyx-data` and `onyx-live` name it. A kind
  with creators is never the default, sets `records.max`, and names only
  the cluster's creator client; the render fails otherwise. Its records
  carry the label `machines.holos.run/creator-client`, name its service
  account user, `service-account-previews-worker`, with the email
  `service-account-previews-worker@clients.invalid`, and count toward no
  member's cap, only toward their kind's `records.max` and the
  organization's. They are its own by issuer and label, not by subject, so
  a client made again in the realm keeps them.
- **What it owns.** It deploys to its apps, sets their secrets and destroys
  them; a person is refused each, `<app> is deployed by the layer
  workflow.`, but for the view a role on `previews-team` gives of a member
  of its root. The owners and editors of `previews-team` join the roots it
  makes, and every role there sees their members.
- **What a client-made record's Claim makes.** The Claim composition names
  the creator in three children: the owner group's `GroupMembership`, by
  email; the impersonator `ClusterRole`, `oidc:<username>`, or
  `oidc:<email>` from holos-authenticator 0.25.0 (`#AppCreator`); and the
  `project` ConfigMap's `owners`. For a record of the client the
  `GroupMembership` is left out (`includeWhen` on the creator's username,
  `CreatorClientOwners`, `components/project/app.cue`), since no user of
  the realm has the client's email and holos-controller would never make it
  Ready; the owner group of the record's project has no member, and the
  client's people reach it through `previews-team`. The `ClusterRole` names
  a user no person signs in as, and the ConfigMap is information. The
  MachinesAPI composition reads no creator. So a kind the client creates,
  such as `onyx-root-v2`, gets every child Ready, an empty owner group,
  and no person with a role in its namespace through the record.
- **Where it is.** The project component renders the confidential `Client`
  `previews-worker` in the namespace of the workflows' static claim
  `previews` on shipyard, the one cluster that runs Temporal
  (`components/project/claim.cue`): a service account, no standard flow,
  full scope off, the audience `machines-api` and a 15 minute access
  token. holos-controller's `Client` has no fields for the direct access
  grant, the implicit flow or token exchange, so Keycloak's defaults for a
  client made through its admin API apply; none of them gives anyone a
  token without the client's secret: the direct access grant also needs a
  user's password, the implicit flow a redirect URI, which the client has
  none of, and token exchange is off unless a client enables it. The
  controller delivers the secret to `previews-worker-oidc`, key
  `client-secret`, beside it. The claim `previews` must give `ownerAccess:
  view`, which the render checks, so its owners and editors read no Secret
  of its namespace, this one and every other of the workers', and run no
  command in a worker: only the platform's controllers and the claim's own
  workloads, which Argo CD syncs from its manifests, read the secret. No
  claim `previews` exists yet, so nothing is rendered until the workflows'
  item adds it.
- **Two claims.** `previews` opts in to Temporal, which runs on shipyard
  alone, so it cannot also land on marina, where machines-api reads a
  person's groups from marina's realm. The people who join and see layers
  are the claim `previews-team` on marina (`projects/previews-team.cue`),
  `ownerAccess: view`, since it runs nothing. Both names are kept from
  App records (`AppAdmission.reserved`); they are not in `Projects.reserved`,
  which would refuse the two claims themselves.
- **Trust across clusters.** The layers are on marina, so marina's
  machines-api trusts shipyard's realm for this client alone, with
  shipyard's private root, `ClusterRoots.shipyard` (`cluster-roots.cue`), in
  the ConfigMap `machines-api-creator-client-ca`, and marina's `app-record`
  admission takes a record whose creator is of shipyard's realm only for a
  kind whose creators name the client, with the client's service account
  user and label. A rebuild of shipyard makes a new root: copy it into
  `cluster-roots.cue`.

### KRO

KRO (registry.k8s.io/kro/kro) expands a `ResourceGraphDefinition`'s kind
into the objects each of its instances stands for, its children, which it
server-side applies (the Claim_Records_On_KRO planning project). Only marina
and shipyard take it: a cluster names `kro` and pins `kro`, a platform pin
of its own (`pins/marina.cue`, `pins/shipyard.cue`), and cue vet refuses the
name without the pin and a version other than 0.10. KRO is the platform's,
not a provider's: a cluster takes it with or without machines-api (the
Deployment_Provider_Interface planning project). `KRO`
(`components/kro.cue`) holds the release, the names, the kinds of the
children and the namespaces they may be in; the `kro` component renders the
rest.

The write guard serves every enabled deployment provider. `AllProviders`
(`components/providers.cue`) are the providers the distro defines, each a
closed definition that embeds the provider interface's core
(`providers/apps`); machines-api is the only one, `machinesAPI`, whose
struct is `MachinesAPI`, the closed `#MachinesAPI`
(`components/machines-api.cue`), with its `platform` and its `labels`.
`Providers` holds the enabled ones, machines-api on a cluster that names
it, and their app kinds to `apps.#Check`, and `ProviderPlatforms` is each
enabled provider's `#Platform`, which the platform reads rather than
machines-api's fields by name: the ingress Gateway's listener and wildcard
certificate for each provider's zone, the Substrate router's allowed list,
and KRO's guard. The reserved claim names read every defined provider's
zone label and namespace, enabled or not. A cluster's settings of a
provider are under `providers.<name>` in `clusters.cue`, machines-api's
organization members and app caps under `providers.machinesAPI`.

Each app kind (`AppKinds`, `components/app-kinds.cue`) is a neutral
`apps.#AppKind` that names its provider, with the provider's own part under
`providers.<name>`: for machines-api, the Machine caps, records, quota,
parameter fields, sets, registries, credentials and egress, which the
machines-api component renders with the core into the same AppKind spec as
before. Each AppKind carries its capability labels, such as
`capability.holos.run/sets`, and its provider label,
`provider.holos.run/name: machinesAPI`, on its metadata; `TestAppKindLabels`
(`holos/rendertest`) holds each one's keys. KRO's platform
namespaces and the Namespace labels it may not write take each enabled
provider's own namespace and app namespace label, and each provider whose
compositions KRO expands has its own entry in `KRO.app.guard`, the policies
that hold its compositions' children to what their definitions render. The
`kro` component renders nothing but a sentence that fails the render where
the providers break a rule of `apps.#Check`.

- **RBAC.** The chart's `aggregation` mode, not its default, which gives
  the controller every verb on every resource. The ClusterRole
  `kro:controller` aggregates the chart's own for KRO's kinds and two of the
  component's: `kro:children`, the verbs a child needs on each kind of
  `KRO.children`, and `kro:children:rbac`, `escalate` on Roles and
  ClusterRoles and `bind` on the ClusterRole `admin` alone. An aggregated
  role is cluster-wide, so KRO lists and watches every object of those
  kinds, every Secret in the cluster among them. KRO holds nothing on the
  kind a definition generates: each definition comes with a ClusterRole
  labelled `rbac.kro.run/aggregate-to-controller` that grants get, list,
  watch, patch and update on its kind and its status, as the probe's
  `spike/kro-probe/rbac.yaml` does.
- **The write guard.** Three policies with no webhook, which sync, with
  their bindings, in the wave before the controller. `kro-child-guard`
  matches the kinds of `KRO.children` written by KRO's ServiceAccount, and
  refuses:
  - a write of an object that carries no `applyset.kubernetes.io/part-of`
    label;
  - an update of one that did not carry the same label before, which is
    KRO 0.10 adopting an object of a child's name
    (kubernetes-sigs/kro#957). An update that takes the label off an object
    that carried it passes: it is KRO releasing an orphan when an instance
    is deleted with the Orphan policy (`ApplySet.ReleaseOrphan`), which
    otherwise never finishes;
  - a write in a namespace that is neither the instance's own nor a
    platform namespace, and in a platform namespace, of any resource but
    the one it takes: ConfigMaps in each enabled provider's own namespace,
    `machines-api`, ReferenceGrants in `keycloak` (`KRO.platformNamespaces`),
    so never a Role, RoleBinding or Secret there. The instance's own is the one a namespaced instance is
    in, one it made, and, with the app-definition component, the one its
    ancestors made: the Namespace that the `Claim` of its own name made, for
    a cluster-scoped instance of a kind in `machines.holos.run` (`#ClaimMade`,
    `components/kro.cue`), so that a kind's own resources live in the
    namespace its Claim made. Each is decided by who made the namespace,
    from labels only KRO writes, never by a namespace a field names (the
    Preview_Environments planning project, interview Q24);
  - a write of an object Argo CD tracks;
  - a ClusterRole that aggregates or is aggregated;
  - a Namespace that carries a `pod-security.kubernetes.io/` label,
    `ate.dev/api-access` or an enabled provider's app namespace label,
    `machines.holos.run/app` (`KRO.namespaceLabels`).

  On a cluster that names `coder`, `KRO.ownedChildren` adds pods,
  PersistentVolumeClaims and NetworkPolicies, the children of a Coder
  workspace, an `OnyxWorkspace`: `kro-child-guard` matches them whatever
  instance labels they carry, refuses them for any other kind of instance,
  an App's included, and holds them to the workspace's own namespace; and `KRO.platformCRDs` adds its CRD to the ones
  `kro-crd-guard` admits beside the App's ([docs/coder.md](../docs/coder.md)).

  `kro-crd-guard` holds KRO's writes of CRDs, which the chart's own role
  allows on every CRD, to the ones it labels `kro.run/owned`, and
  `kro-lease-guard` its writes of Leases, which the chart's role allows in
  every namespace, to `kro`. The instance whose child is refused reports the
  refusal.

  Known limits: a create or a delete passes with the label of any instance,
  since a delete carries no new object to tie to the instance that makes
  it; and with `escalate`, KRO can write a ClusterRole with any rules, which
  binds to nothing unless KRO already holds what it grants, or it is
  `admin`.
- **Removing a definition.** Delete its instances first: KRO stops serving
  an instance's finalizer once its definition is gone.

#### The App definition

The `app-definition` component, on a cluster that names it with `kro`,
`machines-api` and holos-controller 0.28.0 or later (cue vet refuses it
otherwise; marina names it once it pins that release), renders three
`ResourceGraphDefinition`s from the claim's own CUE
(`components/project/app.cue`), compositions rather than one record (the
Preview_Environments planning project, interview Q10 and Q14):

- `claim`, the kind `Claim`: the Namespace, its ResourceQuota and
  LimitRange, the Keycloak groups and the owner's membership, the bindings,
  the atespace with its route and certificate, the impersonator role and
  the Istio AuthorizationPolicy of the atespace's hosts. Its status is the
  `namespace` it made.
- `machinesapi`, the kind `MachinesAPI`: the sign-in `signin-<name>` and
  its Keycloak client, its route, the waypoint's RequestAuthentication and
  AuthorizationPolicy, the Machines service's roles in the namespace and
  the Quay organization with its repository and robot. Its spec names the
  namespace, which the App reads from its Claim's status.
- `app`, the kind `App`, whose children are one Claim and one MachinesAPI,
  each of the App's name: KRO makes the MachinesAPI once the Claim is Ready
  and deletes it, with what it made, before the Claim. The App's status
  `namespace` is the Claim's.

`AppCompositions` lists the MachinesAPI's objects: those a claim renders
only when it opts in to the Machines API, and the Organization, which it
moves; `TestAppDefinition` renders a claim both ways and checks the list. A
Claim or a MachinesAPI is written by KRO alone, as the child of an App of
its own name (`app-writers`, below). The App's kind is `App` in
`machines.holos.run/v1alpha1`, cluster-scoped and named for the app, 2 to 54
characters in a claim's shape. The `app-record` policy alone checks the
name, not the kind's schema: the API server checks a schema before admission
policies, so the schema's text would reach the person in place of the
policy's sentence, which the Machines service passes on. Its spec is `creator` (`issuer`, `subject`,
`username`, `email`) and `org`, the cluster's organization, all required and
immutable. `kubectl get apps.machines.holos.run` shows the creator's
username, the state and the age. Like `Release` and `Machine`, no role
aggregates it to admin or edit, so an owner cannot write one, and only the
Machines service's ServiceAccount may create or change one (The App's
admission policies, below).

The children of the App's Claim and MachinesAPI, 43 in all, are the placeholder claim's objects
(`#ClaimPlaceholderRender`, with `machinesAPI` and marina's pins, and the
creator as a person the platform knows), with the placeholder's name as
`${schema.metadata.name}` and its owner as the creator, less and changed by
`AppDifferences`, the list of intended differences that the definition and
`TestAppDefinition` both read: no AppProject or Application, no zone on the
ingress Gateway, no Keycloak `User`, no Argo CD annotations, `deletionPolicy:
Delete` on the Organization, Repository and Atespace, the sign-in's
cookie Secret owned by its ExternalSecret, and no `spec.adopt` on the
Atespace, left out rather than set to `false`, since holos-controller adds
its finalizer with a typed Update that drops a `false` adopt. From holos-controller 0.28.0 an Atespace refuses an existing
atespace it did not make unless `spec.adopt` is set: a claim sets it, since
it takes over the atespace the hook Job made, and an App does not, so an App
named for another's atespace, such as the platform's `demo`, is a Conflict
and its `deletionPolicy: Delete` cannot delete it. What KRO needs: every child refers
to the Namespace child, `namespaceApp` (the id `namespace` is KRO's), by its
`metadata.namespace` or an annotation `machines.holos.run/after-<id>`; the
Keycloak kinds refer to the `keycloak` ReferenceGrant, the Repository to the
Organization, the Organization to the robot's grant and the atespace's
Certificate to its approval; bindings, the GroupMembership and the
Repository name the child they refer to by an expression; and the
controllers' kinds are ready when their `Ready` condition is true for their
generation. The Claim's children refer to its Namespace child; the
MachinesAPI's are in the namespace its spec names, and a reference of one
of them to a Claim's child, such as a Keycloak Client's to the `keycloak`
ReferenceGrant, is kept by the App, which orders the MachinesAPI after the
Claim.

KRO's access: `kro:app` (the `App`, the `Claim` and the `MachinesAPI` and
their status), `kro:app:children` (the verbs a child needs on exactly the
children's kinds, the Claim and the MachinesAPI among them, cluster-wide)
and `kro:app:bind` (`bind` on every Role and ClusterRole, since the roles a
Claim or a MachinesAPI binds are named for it). Two more policies hold what
that allows:

- `kro-app-guard`, machines-api's entry in `KRO.app.guard`, matches KRO's
  writes of a child of an App, a Claim or a MachinesAPI, by the `kro.run/instance-kind` and `kro.run/instance-group`
  labels KRO sets and a definition cannot, and refuses one that carries no
  applyset label, an adoption, any object whose group, resource, namespace
  and name, with the App's name for `%s`, is not one the definition of the
  kind that writes it renders, a binding whose `roleRef` or subjects are not
  the rendered ones, an object Argo CD tracks, a ClusterRole that
  aggregates, and a Namespace with a Pod Security label. A delete is held to
  the applyset label alone, not to what a definition renders or where, so
  KRO can always remove what an instance made, such as an App's children
  from before the split. A Claim's Namespace
  may carry `ate.dev/api-access` and `machines.holos.run/app`, as a claim's
  does. `kro-child-guard` leaves these children to it, and with this
  component holds a child RoleBinding of any other instance to
  `KRO.bindable`.
- `kro-app-kinds-guard` refuses a child of any other instance of a kind only
  their children may be, such as a Deployment or a Claim.

`kro-app-guard` also compares each Role's and ClusterRole's rules with the
rendered ones, the App's name for `%s` in their `resourceNames` and, in the
impersonator role, `oidc:` and a username of a creator's shape, or from
holos-authenticator 0.25.0 an email of a creator's shape
(`#AppCreatorPattern`), and holds a
namespaced child to, by an anchored pattern, one of `ate-system`,
`keycloak`, `machines-api`, the authenticator's and `substrate-shim`, or to
the App's own namespace, and that only if the Namespace was made by the
App's Claim (`#ClaimMade`): the MachinesAPI's namespace is a field of its
spec, and is admitted for who made it alone, and only for a cluster-scoped
writer. With this component
`kro-crd-guard` lets KRO write the CRDs `apps`, `claims` and `machinesapis`
of `machines.holos.run` and no other.

##### The App's admission policies

The same component renders seven more ValidatingAdmissionPolicies
(`components/project/app_admission.cue`), each with a binding that denies,
`failurePolicy: Fail` and no webhook, whose messages are sentences the
Machines service passes on:

| Policy | Matches | Refuses |
| --- | --- | --- |
| `app-writers` | `apps`, `claims`, `machinesapis`, and their status | a create or change of an App by anyone but the Machines service's ServiceAccount; KRO changing more than its finalizers, its status and the `kro.run/`, `internal.kro.run/`, `applyset.kubernetes.io/` and `app.kubernetes.io/managed-by` keys it stamps; the garbage collector changing more than finalizers; a status write by anyone but KRO; a delete by anyone but the service, `/platform/owners` and `system:masters`. A create or change of a Claim or a MachinesAPI by anyone but KRO, and by KRO of one that is not an App's child of its own name, by the applyset and instance labels; the garbage collector changing more than its finalizers; a delete by anyone but KRO, `/platform/owners` and `system:masters` |
| `app-record` | `apps` | an App with no spec; on create, a name not of `#Name`'s shape, outside 2 to 54 characters, beginning `kube-`, `seabank-` or `project-`, or a key of the ConfigMap `app-admission` in `kro`, its parameter object, which holds every name `Projects.reserved` holds, every claim and person of the collections and every product, each with the reason the refusal gives; a creator's username or email of the wrong shape, or an issuer other than the cluster's realm; another organization |
| `app-atespaces`, `app-groupgrants` | `atespaces`, `groupgrants`, and their status | a write by anyone but Argo CD and KRO, but for the reconciler (holos-controller, holos-authenticator) and the garbage collector changing finalizers alone (an Atespace's `adopt: false` or `editors: []` that holos-controller's typed client drops counts as unchanged), and the reconciler's status; an Atespace whose owners are not ServiceAccounts of the namespace of its name, or whose editors are neither those nor the Machines service; one KRO writes with `spec.adopt`; a GroupGrant not named `project-<name>`, naming a Backend other than `kubernetes`, or granting a group outside `/projects/<name>/` |
| `app-backend-impersonation` | `backends` | a Backend with `spec.impersonation`, as each App's impersonator role names its creator |
| `app-argocd-guard` | the kinds of the App's children, as `kro-app-guard` matches them, written by Argo CD's application controller | a create, change or delete of an object that carries the `kro.run/instance-kind` label of an App, a Claim or a MachinesAPI and `kro.run/instance-group: machines.holos.run`, before or after the write, with a message that names the App; and of one that carries another KRO instance's `kro.run/instance-kind` with `applyset.kubernetes.io/part-of`. An ApplySet of another tool, such as kubectl's, has no `kro.run/` label and is admitted |
| `app-argocd-namespace-guard` | every namespaced resource, written by Argo CD's application controller | a create, change or delete of any object in a Namespace that carries an App's instance labels, with a message that names the App. It reads only the Namespace's labels, so it refuses nothing outside an App's Namespace. With `app-argocd-guard`, a CUE claim of an App's name never syncs (A claim's name and an App's, under Projects) |

On every cluster that runs KRO, the kro component renders two more:

| Policy | Matches | Refuses |
| --- | --- | --- |
| `kro-definition-guard` | `resourcegraphdefinitions`, `graphrevisions` | a definition written by anyone but Argo CD, but for KRO changing its finalizers and its own keys and the garbage collector its finalizers: whoever writes one is in effect cluster-admin, as KRO holds `escalate` and `bind`; a GraphRevision written by anyone but KRO and, deleting one with its definition, the garbage collector |
| `kro-cluster-binding-guard` | `clusterrolebindings` | a binding of the ClusterRole `admin` or `edit`, by anyone |

A platform owner who writes an App by hand acts as the service:
`kubectl --as=system:serviceaccount:machines-api:machines-api create -f app.yaml`.
A finalizer whose controller is gone, which no one but the writers may
take off, comes off as the writer, by impersonation, with a credential that may
impersonate (the admin kubeconfig):

```sh
# a ResourceGraphDefinition, an Atespace or a GroupGrant: Argo CD
kubectl --as=system:serviceaccount:argocd:argocd-application-controller \
  patch resourcegraphdefinition app --type=json \
  -p '[{"op":"remove","path":"/metadata/finalizers"}]'
kubectl --as=system:serviceaccount:argocd:argocd-application-controller \
  -n ate-system patch atespace <name> --type=json \
  -p '[{"op":"remove","path":"/metadata/finalizers"}]'
# an App: the Machines service
kubectl --as=system:serviceaccount:machines-api:machines-api \
  patch apps.machines.holos.run <name> --type=json -p '[{"op":"remove","path":"/metadata/finalizers"}]'
```

A storage version migration rewrites each object unchanged, as the
migrator's own identity, which none of these policies names: on a cluster that
runs kube-storage-version-migrator, add it as a writer of finalizers alone
(`KRO.admission.users`, `components/kro.cue`) before migrating these kinds.
No cluster runs one.

`TestAdmissionPolicies` (`holos/rendertest`) runs the policies of marina's
render, and the kro component's, in a real `kube-apiserver` from setup-envtest, with an admitted and a
refused write for each, and every Atespace, GroupGrant, Backend,
ClusterRoleBinding, definition and Namespace of the render admitted as Argo
CD writes it; `ADMISSION_EXTRA_OBJECTS=<dir>` adds objects exported from a cluster.
`TestAppReservedNames` checks that the parameter object holds every
namespace, claim and host label marina's render has.

With creationPolicy Owner,
External Secrets takes ownership of an existing Secret
`signin-<name>-cookie` in `machines-api` that no other object controls, such
as one a removed CUE claim of the same name left, and deletes it with the
App.

##### Changing the App definition

What follows holds for the three definitions alike, the App's and those of
the Claim and the MachinesAPI it nests: the gate compares each with main's
of its name, and a child that moves from one to another counts as removed.
The split into the three (Preview_Environments, the item
claim-and-machinesapi-compositions) moved every child, so live Apps are
deleted before it syncs and created again after (interview Q22a): an App
whose definition changes under it this way never becomes Ready again, as
its Claim may not adopt the App's own Namespace, but deleting it still
removes every child of either definition (`kro-app-guard` admits KRO's
delete of any object that carries an applyset label), and it may then be
created again.

Argo CD syncs a change to the definition to every App that exists: KRO
issues a new revision, updates the kind's CRD, applies the new children to
each App and prunes the children that left. Two tests in `holos/rendertest`
gate every pull request, in CI's Render job (`.github/workflows/ci.yaml`,
App definition gate and upgrade), against the definition in force, main's
(`APP_DEFINITION_BASE`, a revision; `origin/main` by default):

- **No child leaves by accident.** `TestAppDefinitionGate` compares the
  children of the new definition with main's, by id and by the group, kind,
  namespace and name each writes, and fails on a child removed or renamed,
  which KRO deletes from every App, with what it holds, such as an
  Atespace's sandboxes or an Organization's images. A removal on purpose
  names main's id, with the reason, in
  `components/project/app_removals.yaml`, which the reviewer reads. A
  definition removed whole, once no record of its kind is left, is named
  there by its name (`definition:`) in place of each child's id. The list
  counts only the entries a change adds to main's: each must be a removal
  the change makes, and an entry an earlier change left is ignored, so the
  list may be emptied at any time.
- **A schema change.** The same test fails on a field of the spec removed,
  retyped or newly required, a field of the status removed, and another
  group, kind, version, scope or plural. KRO refuses such a change to the
  generated CRD as breaking, but only once it has issued the new revision,
  with the kind left on the old schema. There is no list for these: add a
  field beside the old one, or a new version.
- **Compile and apply.** `TestAppDefinitionUpgrade` runs KRO's controller,
  from the image the kro component runs, by its digest, against a
  `kube-apiserver` from setup-envtest with marina's CRDs of the children's
  kinds, the kro and app-definition components' RBAC and admission
  policies, and KRO as its ServiceAccount (its aggregated roles bound
  directly, as the API server alone does not aggregate). It applies main's
  world and definition, creates an App as the Machines service and waits
  for it to be `ACTIVE`; applies this change's world over it, starts this
  change's KRO if the pin moved, applies the change's definition, and waits
  for the definition and its GraphRevision to be Ready at its generation and
  the App `ACTIVE` with exactly the new children, each holding what the new
  definition's template sets; rolls out a further revision of its own, to see a revision reach
  an App that exists; and deletes the App. It applies the Claim's and the
  MachinesAPI's definitions before the App's, each once the one before is
  Ready, and, against a main from before the split, deletes the App before
  the change's world and creates it again after, as the rollout of the
  split does. A stand-in sets the `Ready`
  condition of the controllers' kinds that `readyWhen` reads and finalizes a
  deleted Namespace. It takes about a minute; `APP_UPGRADE_ENVTEST=1` makes
  a missing API server, revision or image a failure rather than a skip. The
  controller is read with each response's size bounded and its digest
  checked, and cached by digest, with its SHA-256 beside it, which a cached
  binary must still match (CI caches it too, keyed by the pinned digest).

Against a revision from before the definition, both tests skip and say so,
even with `APP_UPGRADE_ENVTEST=1`: no App can exist there.

`TestAppDefinitionGateCatches` checks the first two on changed copies of the
definition: a child removed, renamed, moved or given another id, a removal
listed without a reason or not made, a field removed, retyped or newly
required, a status field removed and another kind each fail; a listed
removal, a new optional field and an entry already on main's list pass.

Upgrades of what an App rests on:

1. **KRO.** Apply KRO's CRDs (`kro.run`, `internal.kro.run`) before its
   controller. The kro component's CRDs and its Deployment are in the same
   sync wave, the default, and Argo CD applies a wave's
   CustomResourceDefinitions before its Deployments by its ordering of kinds,
   so a sync by Argo CD does this; by hand, `kubectl apply` the
   `customresourcedefinition-*.yaml` of `deploy/clusters/<cluster>/components/kro`
   first. A pull request that moves `kro` in a cluster's pins runs
   `TestAppDefinitionUpgrade` with main's KRO for the App, then this
   change's CRDs, then the new KRO, then the change's definition.
2. **holos-controller, or any component that owns a child's kind.** An
   upgrade that changes a CRD of a child's kind (Group, GroupMembership,
   Client, Organization, Repository, Atespace, GroupGrant, or a kind of
   Istio, Gateway API, cert-manager, approver-policy or External Secrets) is
   followed by the same apply test: CI runs it on every pull request, with
   the new CRDs over main's, and by hand:

   ```sh
   git fetch origin main
   KUBEBUILDER_ASSETS="$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest@v0.0.0-20261123162629-4fe44a3d3877 use 1.37.0 -p path)" \
     APP_UPGRADE_ENVTEST=1 go test -count=1 -v -run 'TestAppDefinitionGate|TestAppDefinitionUpgrade' ./holos/rendertest
   ```
3. **Never take `kro` off a cluster, or its `kro` pin, while an
   App exists.** KRO stops serving an App's finalizer once the definition
   or the controller is gone, so a delete of the App hangs and its children
   are orphaned, still running, with no one to delete them. `pins.cue` cannot
   see the cluster, so cue vet does not refuse it; before such a change,
   list the Apps and delete each, as the Machines service, until the list is
   empty:

   ```sh
   kubectl get apps.machines.holos.run -A
   kubectl --as=system:serviceaccount:machines-api:machines-api delete apps.machines.holos.run <name>
   ```

### A member's first app

This page is for a member of the Machines service's organization on marina,
a person in `providers.machinesAPI.organizationMembers` (A person's sign-in, above), who has no app yet. It uses the pinned flyctl the service is tested
with, v0.5.19 (holos-run/machines-api, README; that repository is private).

**What you need.**

- `kubectl-machines` on your `PATH`, from the holos-run/machines-api-release
  release that marina's pins name (`pins/marina.cue`, `machinesAPI`). Its
  source, holos-run/machines-api, is private; its releases are published in
  holos-run/machines-api-release. Download your platform's archive with
  `checksums` and `checksums.asc`, and check them before you install it, as
  that repository's README says (Install kubectl-machines, and Verify):
  `gpg --verify checksums.asc checksums` must report a good signature from
  the Holos project co-signing key, fingerprint
  `5C235A1955F5A79138F0AE634D7888A3F2FEFFD2`, and
  `sha256sum -c checksums --ignore-missing` must report the archive `OK`.
- kubelogin, as `kubectl-oidc_login` on your `PATH` (int128/kubelogin), for
  the kubectl sign-in that the app's own token needs.
- flyctl. A stock flyctl works. The holos-run fork's, built as
  `docs/forks.md` says, also prints the app's real URL, since it reads
  `FLY_APP_DOMAIN`, which `kubectl machines env` sets.
- A Docker daemon on your machine. Every build is local.
- marina's private root, trusted by the system and by Docker. See
  holos-run/machines-api, `docs/kubectl-machines.md`, Trusting the cluster's
  private root, which also covers Docker's `certs.d`. That repository is
  private: ask a site's owner for the steps if you cannot read it.
- The laptop's network set to refuse LaunchDarkly and Sentry with a reset,
  not a drop. See the same document, The laptop's network.

**The two tokens.** Your own token, from `kubectl machines login`, creates,
lists, deploys and destroys your own apps, and lasts an hour. An app's token,
from `kubectl machines token <app>` or `kubectl machines env <app>`, deploys
that one app, lasts a working day, and is the one for CI. The app's token
needs a kubectl sign-in to marina, since the plugin reads the app's
namespace as its owner (steps 4 and 5).

Never run a bare flyctl with your token. Run flyctl only in a shell where
you ran `eval "$(kubectl machines env)"`. Without the variables it sets,
flyctl sends the token to Fly.io's own hosts.

**The first run.**

1. Sign in. `login` runs the device flow. It prints a URL and a code. Open
   the URL and sign in. It remembers the server, so later runs need no
   `--server`.

   ```sh
   kubectl machines login --server https://machines-api.marina.bank.internal
   eval "$(kubectl machines env)"
   ```

   With no app, `env` gives your own token. It sets `FLY_ORG` to `marina`
   and unsets `FLY_APP`. It reuses the token while it has 30 minutes left.
   After that, it says to run `login` again. flyctl reads the token once, at
   its start, so run `eval` again before each launch and each deploy.

2. Write a `fly.toml` beside your `Dockerfile`. The service refuses an
   `internal_port` other than 80, and the one region is `mar`:

   ```toml
   primary_region = 'mar'

   [http_service]
     internal_port = 80
   ```

3. Launch. The `grep` line stops before `fly launch` when `fly.toml` is
   missing or its `internal_port` is not 80:

   ```sh
   grep -Eqs '^ *internal_port *= *80 *$' fly.toml \
     || { echo "STOP: fly.toml missing or not port 80"; false; } \
     && fly launch --copy-config --local-only --depot=false --builder-pool=false \
       --deploy-retries 0 --yes --name <name>
   ```

   - `--copy-config` starts from your `fly.toml`, so its port and region
     stay. Without it, `fly launch` makes one of its own, with a port the
     service refuses.
   - `--local-only`, `--depot=false` and `--builder-pool=false` build with
     your Docker daemon. Without them, flyctl can pick Fly.io's Depot
     builder or its builder pool. The service refuses Depot with a sentence
     that opens "Do not retry".
   - `--deploy-retries 0` stops a failed deploy at once.
   - `--name` is the app's name and its namespace: 2 to 54 characters, in a
     claim's shape. The service refuses a taken or reserved name, with the
     reason.

   The service can refuse the port only at the last call of `fly launch`.
   No call before it carries `fly.toml`, so by then `fly launch` has made
   the app, written `fly.toml`, and built and pushed the image. A refusal
   there leaves the app with no Machine. Fix the port in `fly.toml` and run
   `fly deploy` with the same build flags (add `--ha=false` for one
   Machine), or run `fly apps destroy <name>` to start again. Do not run
   `fly launch` again: it finds the name taken and makes up another, a
   second app.

   `fly launch` writes your `fly.toml` again: it adds `app = '<name>'`, an
   empty `[build]` and a `[[vm]]` of `memory = '1gb'`. Keep the file it
   writes. It starts two Machines; add `--ha=false` for one.

   A stock flyctl prints a `fly.dev` hostname and "Visit" URL; ignore them,
   and the `fly.io` admin URL, which every flyctl prints. The fork's flyctl
   prints the app's URL, `https://<name>.app.marina.bank.internal`, in both.

4. Sign in to kubectl on marina, after the create. Run the block of Logging
   in with kubectl, above, with marina's values, then make the context
   current:

   ```sh
   cluster=marina
   domain=marina.bank.internal
   root_ca=$HOME/marina-root-ca.pem
   # ... the block of Logging in with kubectl ...
   kubectl config use-context marina-oidc
   ```

   The groups claim is written when a token is minted. If you signed in to
   kubectl before the create, clear kubelogin's cache first:
   `kubectl oidc-login clean`. On a machine with no keyring, kubelogin warns
   that `org.freedesktop.secrets was not provided`. The warning is harmless.

   ```sh
   kubectl auth whoami   # lists /projects/<name>/roles/owner
   ```

5. Get the app's own token, and deploy with it:

   ```sh
   eval "$(kubectl machines env <name>)"
   fly status
   fly deploy --local-only --depot=false --builder-pool=false --deploy-retries 0
   ```

   Without a current context, give `--context marina-oidc` to
   `kubectl machines env`. Without either, it fails with `no configuration
   has been provided`. `kubectl machines token <name> --print` prints the
   token alone, for CI. See holos-run/machines-api (private),
   `docs/kubectl-machines.md`, Deploying.

**What you have after the create.**

- **The app's URL**, `https://<name>.app.marina.bank.internal`, behind sign-in.
  You are its owner. Anyone else who signs in gets 403.
- **The registry.** flyctl pushes to `machines-api.marina.bank.internal/<name>`.
  The service passes the push to the app's repository in Quay,
  `quay.marina.bank.internal/<name>/<name>`.
- **kubectl access to the namespace `<name>`**, as its owner, once you
  sign in to kubectl after the create (step 4).
- **A ResourceQuota and a LimitRange** in the namespace, the garage's default
  (A claim's quota, below). Machines run in `ate-workers`, not in the
  namespace, so the quota does not count them.

**Limits.**

- `fly apps list` shows only the apps you created.
- 3 apps per member and 25 in the organization. An app counts until it is
  gone.
- `fly apps destroy <name>` is for the creator alone. It stops the app's
  Machines first. Then the platform deletes all the app had, the Quay
  organization and its images among them. The name is then free.
- Your token lasts an hour. The service refuses an expired token with a
  sentence that says to run `kubectl machines login` again. Your apps still
  exist.
- If a platform owner removes you from the organization, your apps keep
  running, and each app's own token still works. Your token can no longer
  create, deploy or destroy an app. A platform owner removes your apps.

### The platform owner's Apps runbook

The tasks below act on the Apps of the Machines service (The App definition,
above) with the admin kubeconfig, `~/.config/holos/talos/marina/kubeconfig`.
Always write the kind in full, `apps.machines.holos.run`: on marina `app`
and `apps` are the short names of Argo CD's `Application`.

**Who made which app.**

```sh
kubectl get apps.machines.holos.run
# NAME   CREATOR   STATE    AGE
```

`CREATOR` is the creator's username (`spec.creator.username`), `STATE` is
KRO's state of the App, such as `ACTIVE`, `IN_PROGRESS`, `DELETING` or
`ERROR`, and `AGE` is the time since the create. An App is cluster-scoped and
named for the app and its namespace. `spec.creator` also holds the issuer,
the subject and the email.

**Why an App is stuck.** KRO v0.10 writes four conditions on an App:
`InstanceManaged`, `GraphResolved`, `ResourcesReady` and `Ready`. An App
that is not `ACTIVE` names in them the child KRO waits for, or the refusal.
`GraphResolved=False` means the definition is the problem, not the App
(Changing the App definition, above).

```sh
kubectl get apps.machines.holos.run <name> -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
kubectl -n kro logs deploy/kro | grep <name>
```

Then read the conditions of the child it names, in that child's namespace:

| Namespace | The App's children there |
| --- | --- |
| `<name>` | the Organization, the Repository, the Keycloak Groups and GroupMembership, the roles and bindings, the ServiceAccounts, the quota |
| `ate-system` | the Atespace `<name>`, the HTTPRoute `ate-<name>` |
| `machines-api` | the Client `machines-api-<name>`, the sign-in's `signin-<name>` objects, the policies `app-<name>`, the robot's Role and RoleBinding `machines-api-robots-<name>`, the ReferenceGrant `robot-<name>` |
| `substrate-shim` | the ListenerSet and AuthorizationPolicy `project-<name>`, the Certificate `<name>-wildcard` |
| `seabank-authenticator` | the GroupGrant `project-<name>` |
| `keycloak` | the ReferenceGrant `project-<name>` |

```sh
kubectl -n <name> get organization.quay.holos.run <name> -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
kubectl -n ate-system get atespace <name> -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
```

The usual causes:

- **A name a removed claim held.** KRO's apply of the Namespace, or another
  child, is refused as an adoption (A name held by a removed claim, under
  Projects).
- **A Quay organization or an atespace left from before.** The App's
  `Organization` or `Atespace` is `Ready=False` with reason `Conflict`. One
  of that name exists that the platform did not make, and an App's Atespace
  never adopts. Delete it in Quay, or in Substrate. The controller then
  makes the App's on its next reconcile (the same section).
- **A guard's refusal.** `kro-app-guard` or another policy refused KRO's
  write of a child. The message names the policy, and KRO's log shows it
  (The App definition, above).

**Adding a member.**

1. Add the person's email to `providers.machinesAPI.organizationMembers` of the cluster in
   `clusters.cue`. The person must already have a login on the cluster: a
   site's owner, or a person of the people collection the cluster has.
2. Render and commit.
3. Once the sync adds them to `/platform/members`, the person signs in with
   `kubectl machines login`. If they signed in before the sync, they sign in
   again: their old token has no such group.

Removing a member is the same commit the other way. Their apps stay
(Removing an app for someone else, below).

**Raising a cap.**

- The caps are `maxAppsPerMember` (3) and `maxApps` (25) in
  `MachinesAPI.appRecords` (`components/machines-api.cue`).
- They are defaults for every cluster that runs machines-api 0.18.0 or
  later: marina today, and shipyard once it runs that release. No cluster
  has a field of its own for them.
- They render into the ConfigMap `machines-api-rules`.
- The service reads the rules once, at start. A change replaces the pod.
- The Deployment is `Recreate`. The old pod stops before the new one
  starts, which cuts each launch, deploy and destroy in flight. Merge such a
  change when no one is deploying.
- There is no cap for one member. Every member has the same.

**Removing an app for someone else**, such as one whose creator has left the
organization. Delete the App with the admin kubeconfig:

```sh
kubectl delete apps.machines.holos.run <name>
```

`app-writers` lets `/platform/owners` and `system:masters` delete an App. A
create or any change is the Machines service's alone, by impersonation (The
App's admission policies, above). KRO then deletes all the App made, the
Quay organization and its images among them. The App's Atespace has
`deletionPolicy: Delete`, so holos-controller deletes the atespace's actor
templates, actors and tags, then the atespace. A running actor is stopped
when it is deleted. The name is then free.

The creator's `fly apps destroy` is gentler: it stops the Machines first.

If the App stays, read the Atespace's conditions, as above. Reason
`Deleting` means the controller is still deleting what the atespace holds.

**A removed claim's leftovers block a name.** See A name held by a removed
claim, under Projects.

**Upgrading KRO, and turning its pin off.** See Changing the App definition,
above. Apply KRO's CRDs before its controller. Never take `kro` or the
`kro` pin off a cluster while an App exists. Delete every App
first, as above.

**What changed for the owners of CUE claims.**

- Nothing they type: `kubectl machines env <app>` and `fly deploy` are the
  same.
- Their namespace has a `ResourceQuota` and a `LimitRange` (A claim's quota,
  below).
- Each change of the `machinesAPI` pin restarts the service. It cuts their
  deploys in flight, as a raised cap does.

**An App is not in Git.** The service writes it in the cluster, and nothing
in `holos/` renders it. So a rebuild of the cluster (Rebuilding a cluster,
below) loses every App until the planned extraction of Apps to Git exists.
`kubectl get apps.machines.holos.run -o yaml` lists what a rebuild would
lose.

### Temporal

Temporal (temporalio/server) runs durable workflows for the software the
build cluster makes (the Temporal planning project). Only shipyard takes it:
a cluster names `temporal` and pins `temporal` (`pins/shipyard.cue`), and cue
vet refuses the name without the pin or with a holos-controller older than
0.29.0, whose `GroupAttribute` the component renders. `Temporal`
(`components/temporal.cue`) holds the chart, the images, the names, the
clients and what a token is checked against; the `temporal` component
renders the rest. The server is the distro's build of upstream's 1.32.2,
`ghcr.io/holos-run/temporal-server`, for its member authorizer (below); the
admin tools 1.32.2 and the web UI, `temporalio/ui` 2.56.1, the tag chart
1.8.0's `web.image` names, are upstream's; each is pinned by index digest.

A claim's owner or editor who wants to use Temporal follows
[docs/temporal.md](../docs/temporal.md), the tenant's guide. It cites this
section, Temporal's worker controller, A claim opts in to Temporal, Editors
and viewers, Adding a project, A claim's own manifests, A claim's quota, The
private CA, The realm and Logging in with kubectl.

- **Tokens.** Keycloak issues every token the server accepts. Temporal's
  default Authorizer and ClaimMapper check a bearer token's signature
  against the realm's JWKS,
  `https://keycloak.$domain/realms/default/protocol/openid-connect/certs`,
  and its `aud` against `temporal` (`global.authorization.audience`), and
  read its `permissions` claim, a list of `<namespace>:<role>` entries. The
  ClaimMapper does not check `iss`: the realm's keys and the audience bound
  what it accepts. The server fetches the keys through the ingress gateway,
  and trusts the private root from the `private-ca` ConfigMap, which it
  mounts and names in `SSL_CERT_DIR` beside the image's own roots.
- **Members and the member authorizer.** The default Authorizer checks a
  cluster-scoped API against the system role alone (`common/api/metadata.go`
  and `common/authorization/default_authorizer.go` at v1.32.2), and the web
  UI starts with two of them, in `routes/(app)/+layout.ts` of 2.56.1:
  `ListNamespaces` and `GetClusterInfo`. So a person who holds only
  namespace roles, such as `temporal-smoke:read`, is refused both, and cannot
  open the UI at all. The distro's server image,
  `ghcr.io/holos-run/temporal-server` (`images/temporal-server`), is
  upstream's 1.32.2 with two changes in
  `images/temporal-server/authorizer.go`. The first is the member authorizer,
  which wraps the configured one:
  every call the default allows stays allowed, and of those it refuses, it
  allows `WorkflowService/ListNamespaces` and `WorkflowService/GetClusterInfo`,
  by exact name, to a token whose claims hold the read role, or more, in at
  least one namespace, with the principal the default sets. Nothing else
  changes: `GetSystemInfo`, the UI's third call, is a health check the
  default already allows anyone; a worker role alone, no token, or a token
  with no namespace role is still refused; the configuration is upstream's. What it gives away: `ListNamespaces` returns
  every namespace, so any member sees the name, description, owner email and
  settings of every claim's Temporal namespace, `temporal-system` included,
  though none of their workflows; and `GetClusterInfo` returns the cluster's
  name, ID, server version, shard count and the kinds of its stores.
- **The signal-only client.** The second change wraps the configured
  ClaimMapper: once upstream's JWT mapper has checked a token, the wrapper
  reads its `azp`, the client it was issued to, into the claims. The
  authorizer then denies a client whose ID begins `temporal-hook-`, the
  render worker's push webhook (`RenderWorker.hook`), every call but the
  health checks and `WorkflowService/SignalWithStartWorkflowExecution`,
  which still needs its write role on the namespace. Upstream's write role
  includes everything the worker role does, so without this the hook's token
  could poll the worker's queue and complete its tasks, terminate or reset
  its workflows, and change or delete its schedules. How it is built and
  published, and its tag `<upstream>-holos.<n>`, are in
  [docs/forks.md](../docs/forks.md), Images. shipyard runs it:
  `pins.temporal.server` is its tag, `1.32.2-holos.2`, and
  `digests.server` its index digest, and `images.server` in
  `components/temporal.cue` names `ghcr.io/holos-run/temporal-server`.
  `version` stays upstream's, which the admin tools and the chart's
  appVersion still use.
- **The owners' role.** The `GroupAttribute` `platform-owners-system-read`
  in `temporal` adds `temporal-system:read` to the `temporal-permissions`
  attribute of `/platform/owners`, with a `ReferenceGrant` in `keycloak`
  that lets it name the group and the Instance. The realm maps the
  attribute into the `permissions` claim through the Temporal clients.
- **The clients.** Two platform controller `Client`s in `temporal`, with the
  `ReferenceGrant` `temporal-clients` in `keycloak` that lets them name the
  Instance. Each has `audiences: [temporal]` and one `userAttributeClaims`
  entry, `temporal-permissions` into `permissions`, aggregated over the
  person's groups and always a list, and `fullScopeAllowed: false`, so the
  access token's `aud` is `temporal` alone. Both are in the access token
  only: an ID token, the `kubectl` client's among them, names its own client
  in `aud`, and the frontend refuses it. `temporal` is the CLI's, public,
  with the standard flow to kubelogin's local redirects (`localhost` and
  `127.0.0.1`, ports 8000 and 18000) and the device grant. The controller
  makes Keycloak require PKCE (S256) of every public client, and Keycloak
  applies it to the device grant too: kubelogin 1.36's `device-code` mode
  sends no `code_challenge`, and Keycloak refuses it with `Missing parameter:
  code_challenge_method`, so the CLI's token comes from kubelogin's
  authorization code flow, which sends PKCE. `temporal-ui` is the UI's,
  confidential, to `https://temporal.$domain/auth/sso/callback`; the
  controller delivers its secret to the Secret `temporal-ui-oidc` in
  `temporal`, which the UI's pod reads.
- **The web UI.** The chart's `temporal-web`, as `temporal-web`'s
  ServiceAccount, at `https://temporal.$domain` through an `HTTPRoute` on
  the gateway's shared listener. Its settings are environment variables
  (its `config/docker.yaml` template): `TEMPORAL_AUTH_ENABLED`, the realm as
  `TEMPORAL_AUTH_PROVIDER_URL`, `temporal-ui` and its secret, the callback,
  the scopes `openid,profile,email`, and `TEMPORAL_AUTH_USE_ID_TOKEN_AS_BEARER`
  false. The UI server does the code exchange and gives the browser both
  tokens; the browser sends the access token in `Authorization` and the ID
  token in `Authorization-Extras` with every API call
  (`src/lib/utilities/oss-provider.svelte.ts`), the UI server checks the ID
  token against the realm and `temporal-ui`, and grpc-gateway forwards
  `Authorization` to the frontend (`server/server/server.go`), which checks
  the access token. It calls the frontend in the cluster,
  `temporal-frontend.temporal.svc:7233`, and trusts the private root for
  the realm as the server does. It shows `temporal-system`, the one
  namespace until a claim has its own, and opens on it.
- **The frontend's gRPC.** A `GRPCRoute`, the distro's first, sends
  `temporal-grpc.$domain` on the gateway's shared listener, which admits any
  route kind from a namespace labelled `holos.run/ingress: platform`, as
  `temporal` now is, to the frontend's 7233. The gateway terminates TLS and
  speaks HTTP/2 to the frontend, whose port, on its Service and its
  headless Service, is `appProtocol: grpc`, not the chart's `tcp`. Nothing
  checks a token at the gateway: there is no `RequestAuthentication`, and
  the frontend checks every call's itself.
- **The database.** `temporal-db`, one instance on `ceph-rbd`, as
  Keycloak's: initdb creates the default store's database `temporal`, and a
  CloudNativePG `Database` the visibility store's, `temporal_visibility`,
  with `btree_gin`, both owned by `temporal`, whose password is generated in
  the cluster. Argo CD neither prunes nor deletes either. Its
  `max_connections` is 250, above the 200 the five services' pools may hold
  (20 to each of the two stores).
- **The schema Job.** The chart's Job, without Helm hooks, named
  `temporal-schema-<hash>` for a hash of the chart's version and everything
  the Job runs from, with no TTL: a change gives a new Job, which Argo CD
  runs once, and a finished Job stays and never reruns. Sync waves order the
  namespace, the password, the database, the Job, then the Deployments.
- **The mesh.** Each server service's pods carry an ALLOW
  `AuthorizationPolicy`, which ztunnel enforces at L4: the five services'
  ServiceAccounts on every port, for gRPC and the membership ring; anyone
  on the frontend's 7233 and 7243, where every call needs a token, which is
  how the UI and the gateway reach it; and on
  the internal frontend's 7236, which gives admin with no Authorizer, the
  admin tools and the namespace Job's `temporal-namespaces` alone. The
  metrics port, 9090, admits no one: no scraper runs. The UI's pods admit
  the ingress gateway's identity on 8080 alone.
- **A claim's namespace.** A claim that opts in (`temporal: true`, A claim
  opts in to Temporal, below) has a Temporal namespace of its own name. The
  chart's namespace Job makes them, without Helm hooks, as the schema Job
  is rendered: `temporal-namespaces-<hash>`, for a hash of the chart's
  version, the image, the list of namespaces with their retention and the
  Job's identity, with no TTL, as `temporal-namespaces`, the identity the
  internal frontend's policy admits, in wave 2, after the Deployments. The
  list is every claim on the cluster that opts in, sorted
  (`Temporal.claims`), so a claim that opts in or out gives a new Job, which
  Argo CD runs once. Each namespace is an init container,
  `create-<claim>-namespace`, which runs `temporal operator namespace
  describe -n <claim> || temporal operator namespace create -n <claim>
  --retention 3d` against `temporal-internal-frontend:7236`: a namespace
  that exists is left as it is, and the Job succeeds. Retention is 3 days,
  Temporal's default, set only when the namespace is created. Opting out
  deletes nothing: the Job only creates, so the namespace and its history
  stay until a platform owner deletes them with the admin tools. With no
  claim opted in there is no Job.

  The claim's owners hold `<claim>:admin`, and in v1.32.2 the calls that
  need admin on a namespace (`common/api/metadata.go`) are theirs too:
  `UpdateNamespace`, which changes its retention among other settings,
  `AddSearchAttributes` and `RemoveSearchAttributes`, and
  `OperatorService/DeleteNamespace`. So an owner can delete the claim's
  namespace, with its workflows. Nothing makes it again on its own: the
  Job ran once and stays `Complete`. A platform owner runs it again by
  deleting it, once Temporal has finished deleting the namespace;
  the `temporal` Application's self-heal makes the same Job, which runs once
  more and creates the namespaces that are missing:

  ```sh
  kubectl -n temporal get jobs -o name | grep temporal-namespaces-
  kubectl -n temporal delete job temporal-namespaces-<hash>
  kubectl -n argocd get application temporal   # Synced, Healthy once the Job completes
  ```
- **Worker versioning.** Dynamic config turns on
  `system.enableDeploymentVersions` and
  `frontend.workerVersioningWorkflowAPIs`, which temporal-worker-controller
  needs: the two its own Makefile's `start-temporal-server` sets, at
  v1.15.0 (Temporal's worker controller, below).

#### Checking Temporal

```sh
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
kubectl -n temporal get pods,job,cluster.postgresql.cnpg.io,database.postgresql.cnpg.io
kubectl -n temporal exec deploy/temporal-admintools -- temporal operator cluster health
# SERVING
kubectl -n temporal get groupattribute
# platform-owners-system-read ... True
kubectl -n temporal get client,secret/temporal-ui-oidc,httproute,grpcroute
# temporal and temporal-ui Ready True; both routes Accepted
```

The UI: open `https://temporal.$domain` as a member of `/platform/owners`,
sign in through Keycloak, and it lists `temporal-system`.

The CLI, from a machine that trusts the private root, with kubelogin
(`kubectl oidc-login`, Logging in with kubectl) and the `temporal` CLI.
kubelogin opens the browser and listens on `localhost:8000`;
`--oidc-use-access-token` makes it print the access token, not the ID
token. Pass it to the CLI with `--api-key`, which sends it as
`Authorization: Bearer`:

```sh
TOKEN=$(kubectl oidc-login get-token \
  --oidc-issuer-url=https://keycloak.$domain/realms/default \
  --oidc-client-id=temporal --oidc-use-access-token \
  --certificate-authority="$root_ca" | jq -r .status.token)
jq -R 'split(".")[1] | gsub("-";"+") | gsub("_";"/") | @base64d | fromjson
  | {aud, permissions}' <<<"$TOKEN"
# {"aud": "temporal", "permissions": ["temporal-system:read"]}
temporal operator namespace list --address temporal-grpc.$domain:443 \
  --tls --tls-ca-path "$root_ca" --api-key "$TOKEN"
# temporal-system
temporal operator namespace create --namespace check --address temporal-grpc.$domain:443 \
  --tls --tls-ca-path "$root_ca" --api-key "$TOKEN"
# PermissionDenied: Request unauthorized (the system read role)
```

kubelogin's token cache keys on `--oidc-use-access-token`, so this token
does not mix with the `kubectl` client's. That client's ID token, and no
token at all, are refused:

```sh
KTOKEN=$(kubectl oidc-login get-token --oidc-issuer-url=https://keycloak.$domain/realms/default \
  --oidc-client-id=kubectl --certificate-authority="$root_ca" | jq -r .status.token)
temporal operator namespace list --address temporal-grpc.$domain:443 \
  --tls --tls-ca-path "$root_ca" --api-key "$KTOKEN"     # PermissionDenied: Request unauthorized
temporal operator namespace list --address temporal-grpc.$domain:443 \
  --tls --tls-ca-path "$root_ca"                         # PermissionDenied: Request unauthorized
```

From a pod in a claim's namespace, the internal frontend's 7236 is refused
(its policy admits the server, the admin tools and the namespace Job alone),
while the frontend's 7233 answers, and refuses a call without a token.

### Temporal's worker controller

temporalio's temporal-worker-controller rolls out a claim's Temporal workers
with worker versioning: a person writes a `WorkerDeployment`, and each change
of its pod template becomes a new version, a `Deployment` of its own, which
the controller registers with Temporal, ramps to and makes current by the
rollout strategy, and scales down and deletes once its pinned workflows have
drained. Only shipyard takes it: a cluster names
`temporal-worker-controller-crds` and `temporal-worker-controller` and pins
`temporalWorkerController` (`pins/shipyard.cue`), and cue vet refuses either
name without the other, the controller without `temporal`, either without
the pin, or the controller with a Temporal server older than 1.29.1, the
release the controller needs (`clusters.cue`). Release 1.15.0, image
`docker.io/temporalio/temporal-worker-controller:v1.15.0` by index digest,
from its two OCI charts, `oci://docker.io/temporalio/temporal-worker-controller-crds`
and `oci://docker.io/temporalio/temporal-worker-controller`, 0.34.0, whose
appVersion it is. `TemporalWorkerController`
(`components/temporal-worker-controller.cue`) holds the names.

- **The kinds.** `WorkerDeployment` and `WorkerResourceTemplate`, which a
  claim's people write; `Connection`, where a worker dials and with which
  credentials, which the platform renders for each claim that opts in to
  Temporal (A claim opts in to Temporal, below); `ClusterConnection`, which
  nothing renders; and the deprecated `TemporalWorkerDeployment` and
  `TemporalConnection`, which 1.15.0 still serves and nothing uses. All are
  `temporal.io/v1alpha1`. Argo CD neither prunes nor deletes the CRDs.
- **Who writes them.** The chart's end-user roles bind no one, and carry no
  aggregation label. The component adds `aggregate-to-admin` and
  `aggregate-to-edit` to the `WorkerDeployment` and `WorkerResourceTemplate`
  editor roles, and `aggregate-to-view` to their viewer roles and the
  `Connection`'s, so a claim's owners and editors write the two tenant kinds
  in its namespace, and every member reads them and the claim's
  `Connection`. No role that writes `Connection`, `ClusterConnection` or
  `TemporalConnection` is labelled, so no claim's person can point a worker
  elsewhere or change its token. A `WorkerDeployment` may name any
  `temporalNamespace`, but its Connection's token holds roles on the claim's
  own Temporal namespace alone, and the frontend refuses the rest.
- **The controller.** Two replicas with leader election, in
  `temporal-worker-controller`, restricted and outside the mesh, as the other
  webhooks are; no metrics, so no kube-rbac-proxy sidecar. Its `ClusterRole`
  is the chart's, cluster-wide: it gets, lists and watches every `Secret` and
  `ConfigMap`, and writes `Deployment`s, and `HorizontalPodAutoscaler`s
  through a `WorkerResourceTemplate`, in every namespace. It dials a
  Connection's `hostPort`, the frontend's public address
  `temporal-grpc.$domain:443`, through the ingress gateway, with TLS, the
  Connection's CA added to the system's, and the token as an API key
  (`internal/controller/clientpool/clientpool.go` at v1.15.0). The API key is
  read from the Secret again for every call (`NewAPIKeyDynamicCredentials`),
  so a refreshed token is used at once. The CA is read only when a client
  is first dialled, and the client is cached: after the private root is
  rotated, restart the controller
  (`kubectl -n temporal-worker-controller rollout restart deploy/temporal-worker-controller-manager`)
  so that it dials again with the new root.
- **Its finalizer.** The controller puts `temporal.io/delete-protection` on
  each `WorkerDeployment`, and on the `Connection` it names, and takes it off
  a `WorkerDeployment` only once it has cleaned up the deployment's
  versioning data in Temporal, which needs the claim's token Secret and the
  server; the Connection's goes once no `WorkerDeployment` names it
  (`internal/controller/worker_controller.go` at v1.15.0). With the
  controller, the token or Temporal gone, a `WorkerDeployment` being deleted,
  and its namespace, stay `Terminating`. So a claim's `WorkerDeployment`s are
  deleted, and gone, before the claim is removed or sets `temporal: false`
  (A claim opts in to Temporal, below).
- **What it calls.** `DescribeWorkerDeployment` and
  `DescribeWorkerDeploymentVersion`, `DescribeTaskQueue`, `CountWorkflowExecutions`
  and `DescribeWorkflowExecution`, which need read, and
  `SetWorkerDeploymentCurrentVersion`, `SetWorkerDeploymentRampingVersion`,
  `SetWorkerDeploymentManager`, `DeleteWorkerDeploymentVersion`,
  `UpdateWorkerDeploymentVersionMetadata` and `StartWorkflowExecution`, for
  its gate workflows, which need write (`common/api/metadata.go` at
  v1.32.2). The default authorizer compares the role bits as a number
  (`hasRole >= required`), and write is above read and worker, so the
  claim's token, `<claim>:worker` and `<claim>:write`, is enough.
  `GetSystemInfo`, which a dial calls, is a health check anyone may call.
- **The webhook.** The chart's `WorkerResourceTemplate` webhook, always on,
  `failurePolicy: Fail` on `CREATE`, `UPDATE` and `DELETE`, so while the
  controller is down no `WorkerResourceTemplate` can be written or deleted,
  a namespace holding one included; it allows a template of a
  `HorizontalPodAutoscaler` alone and checks with a `SubjectAccessReview`
  that the person may write that kind. The optional `WorkerDeployment`
  webhook stays off. Its serving certificate is the private CA's, the
  `Certificate` `temporal-worker-controller-serving-cert`, for
  `temporal-worker-controller-webhook-service.temporal-worker-controller.svc`
  from its entry in `PrivateCA.requesters`, and not the chart's self-signed
  `Issuer`, which approver-policy would deny; cert-manager's cainjector
  writes the root into the configuration's `caBundle`, by the
  `cert-manager.io/inject-ca-from` annotation the component adds. The API
  server reaches the pod's 9443 directly.

`holos/rendertest`'s `TestTemporalWorkerControllerRender` checks the
committed tree: the aggregated roles, the webhook's certificate and
namespace, and a `Connection` in each claim that opts in to Temporal on a
cluster with the controller, and none elsewhere.
`TestTemporalWorkerControllerGate` checks cue vet's refusals, on copies of
shipyard's files.

#### Checking the worker controller

```sh
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
kubectl -n temporal-worker-controller get pods,certificate
# two manager pods Running; the Certificate Ready True
kubectl get validatingwebhookconfiguration temporal-worker-controller-wrt-validating-webhook-configuration \
  -o jsonpath='{.webhooks[0].clientConfig.caBundle}' | base64 -d | openssl x509 -noout -subject
# the private root
kubectl auth can-i create workerdeployments.temporal.io -n <claim> --as <owner> --as-group <owner's groups>
# yes
kubectl auth can-i update connections.temporal.io -n <claim> --as <owner> --as-group <owner's groups>
# no
```

### Kargo

Akuity's Kargo promotes what a cluster's registry holds into the cluster's
own Argo CD: a `Warehouse` watches a repository and records each new
artifact it finds as `Freight`, and a `Stage` promotes `Freight` by running
its steps, such as `argocd-update`, which points an Argo CD `Application` at
the artifact's digest. One Kargo per cluster, which watches only that
cluster's Quay (the Attested_Promotion planning project, interview Q10).
Only marina takes it: a cluster names `kargo` and pins `kargo`
(`pins/marina.cue`), and cue vet refuses the name without the pin
(`clusters.cue`). Release 1.12.8, image `ghcr.io/akuity/kargo:v1.12.8` by
index digest, from the OCI chart `oci://ghcr.io/akuity/kargo-charts/kargo`
1.12.8. `Kargo` (`components/kargo.cue`) holds the names.

- **What runs.** The chart's controller, management controller, webhook
  server and hourly garbage collector, in `kargo`, restricted and outside
  the mesh, as the other webhooks are. Not its API server, its UI or its
  external webhooks server: nothing signs in to Kargo, and a `Warehouse`
  polls. Projects, Warehouses and Stages are written with `kubectl`, by a
  cluster admin. The chart's two namespaces of its own,
  `kargo-system-resources` and `kargo-shared-resources`, are reserved, so no
  claim can take them (`Projects.reserved`).
- **The kinds.** `Project`, `ProjectConfig`, `Warehouse`, `Freight`, `Stage`,
  `Promotion`, `PromotionTask`, `ClusterPromotionTask`, `PromotionRequest`,
  `ClusterConfig` and `Target`, all `kargo.akuity.io/v1alpha1`. Argo CD
  neither prunes nor deletes the CRDs. A `Project` is a namespace of its own
  name, which the management controller makes, with the roles that let the
  controller read the Secrets in it.
- **Argo CD.** The controller watches and patches `Application`s in `argocd`
  alone, through a `Role` there, not a `ClusterRole`. `argocd-update`
  changes an `Application` only when the `Application` carries the
  annotation `kargo.akuity.io/authorized-stage: <project>:<stage>`.
- **The registry.** The controller trusts the private CA, and so the
  cluster's Quay at `quay.$domain`, through the private-ca ConfigMap
  trust-manager keeps in its namespace, mounted in a directory of
  `SSL_CERT_DIR` beside the image's own bundle, as Argo CD's server does. Go
  reads both once, at start: after the private root is rotated, restart the
  controller (`kubectl -n kargo rollout restart deploy/kargo-controller`).
  The chart's own `cabundle` is not used, since its init container runs as
  root, which the namespace refuses. A `Warehouse` pulls with a credential
  `Secret` in its `Project`'s namespace, or in `kargo-shared-resources`,
  which every `Project` may use, labelled `kargo.akuity.io/cred-type: image`.
  The pull robot of Quay's `trusted` organization, `trusted+sync`, is there
  as `trusted-sync`, under the kargo component's `ReferenceGrant`
  ([docs/promotion-registry.md](../docs/promotion-registry.md)).
- **Argo CD's repo-server.** On a cluster that takes Kargo, the
  repo-server pulls OCI sources from the cluster's Quay, and trusts the
  private CA through the same `private-ca` mount and `SSL_CERT_DIR` as Argo
  CD's server. Its OCI client sets no roots of its own unless
  `argocd-tls-certs-cm` names the host, which would put the root into git.
  An OCI repository's pull credential is a `Secret` in `argocd` labelled
  `argocd.argoproj.io/secret-type: repository`, with `type: oci` and the
  `url` `oci://quay.$domain/<organization>/<repository>`. After the
  cluster is built (Bootstrap Argo CD) and after the root is rotated,
  restart the repo-server too: Go reads the trust pool once, at first use.
- **The webhook.** The chart's mutating and validating webhooks for its
  kinds, `failurePolicy: Fail`, so while the webhook server is down no
  `Freight`, `Stage`, `Promotion` or `Project` can be written. Its serving
  certificate is the private CA's, the `Certificate` `kargo-webhooks-server`
  for `kargo-webhooks-server.kargo.svc` from its entry in
  `PrivateCA.requesters`, by the name the chart's
  `cert-manager.io/inject-ca-from` annotation already names, and not the
  chart's self-signed `Issuer`, which approver-policy would deny. The API
  server reaches the pod's 9443 directly.
- **The cluster's own promotion.** On a cluster that promotes
  (`Promotion.kargo`, `components/promotion.cue`; marina), the kargo
  component also renders the `Project` `seabank-promotion`, its namespace,
  labelled as a `Project`'s and restricted, its `ProjectConfig`, the
  `Warehouse` `apps` on `quay.$domain/trusted/apps`, which selects tags
  lexically and only those that start with an 8-digit commit count, so not
  a `sha256-<digest>` tag a copy may leave, and the `Stage` named after the
  cluster, which auto-promotes each new `Freight` into the root
  `Application`, `argocd-apps`, with `argocd-update`, setting both
  `desiredRevision` and `updateTargetRevision`. They are in the components
  artifact, so a change to them reaches the cluster through the gates and
  Kargo, as any other. The kargo `Application` ignores the `ProjectConfig`'s
  `autoPromotionEnabled`, so a freeze made by hand holds against self-heal
  ([docs/bootstrap-and-break-glass.md](../docs/bootstrap-and-break-glass.md),
  Rollback). The root is not rendered: bootstrap applies it, with the
  annotation that authorizes the `Stage`.

#### Checking Kargo

```sh
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
kubectl -n kargo get pods,certificate
# kargo-controller, kargo-management-controller and kargo-webhooks-server Running;
# the Certificate Ready True
kubectl get mutatingwebhookconfiguration kargo \
  -o jsonpath='{.webhooks[0].clientConfig.caBundle}' | base64 -d | openssl x509 -noout -subject
# the private root
kubectl auth can-i patch applications.argoproj.io -n argocd --as system:serviceaccount:kargo:kargo-controller
# yes
kubectl auth can-i patch applications.argoproj.io -n default --as system:serviceaccount:kargo:kargo-controller
# no
```

### Kyverno

Kyverno runs the one admission webhook the platform writes for a rule CEL in
the API server cannot express: a check of an attestation's signature against
the registry. Only marina takes it: a cluster names `kyverno` and pins
`kyverno` (`pins/<cluster>.cue`), and cue vet refuses a cluster that
promotes, one that runs Quay and names `kargo`, without it
(`clusters.cue`). Release 1.20.0, images `ghcr.io/kyverno/kyverno` and
`ghcr.io/kyverno/kyvernopre` by index digest, from the OCI chart
`oci://ghcr.io/kyverno/charts/kyverno` 3.10.0. `Kyverno`
(`components/kyverno.cue`) holds the names.

- **What runs.** The admission controller alone, three replicas with a
  `PodDisruptionBudget`, in `kyverno`, restricted and outside the mesh. The
  background, cleanup and reports controllers are off, and so are the
  reports, `PolicyException`s of either kind, Kyverno's own generated
  `ValidatingAdmissionPolicy`s and the webhook that protects generated
  objects' labels.
- **The webhooks.** The chart renders none. Kyverno registers its own at
  runtime, in the `service:` form, with a `caBundle` from the CA it makes and
  renews itself in its namespace's Secrets `kyverno-svc.kyverno.svc.kyverno-tls-*`:
  `kyverno-resource-validating-webhook-cfg`, which holds one webhook per
  policy, with the policy's `matchConditions` and `failurePolicy`, and the
  ones for its own kinds, which fail closed. With no policy of a kind, no
  webhook for it matches anything else: on marina, Kyverno's webhooks
  reach `Application`s, Kyverno's own policy kinds, its exceptions and
  global context entries, and its own `Lease`s (`Ignore`), and nothing
  else. Kyverno 1.20.0 deletes all its webhook configurations as it stops
  when its `Deployment` asks for zero replicas or is being deleted, unless,
  as here, its ClusterRole leaves out `deletecollection` on them: then they
  stay, failing closed, and it writes them back when it starts. Not the
  private CA's certificate:
  Kyverno reads the CA it writes into `caBundle` from a Secret, and the
  private root is in the cluster only as trust-manager's `ConfigMap`.
- **The registry.** The admission controller trusts the private CA, and so
  the cluster's Quay, through the private-ca `ConfigMap` in a directory of
  `SSL_CERT_DIR`, as Kargo's controller does; restart it after the root is
  rotated. It pulls with `trusted-sync`, `trusted+sync`'s credential, which
  the trusted `Organization` writes into `kyverno` under the kyverno
  component's `ReferenceGrant`
  ([docs/promotion-registry.md](../docs/promotion-registry.md)).
- **The check before the sync.** On a cluster that promotes
  (`Promotion.policy`, `components/promotion.cue`), the kyverno component
  renders three policies. The `ValidatingAdmissionPolicy`
  `trusted-application-sources`, at wave -1, in the API server, on every
  `Application`: every source is `oci://quay.$domain/trusted/apps` or
  `.../trusted/components`, exactly, at a digest; no source hydrator; the
  cluster itself as destination; no Helm, Kustomize, plugin or Jsonnet; a
  sync operation that sets no manifests and names the spec's own source and
  revision; and only Kargo's controller (the root), Argo CD's application
  controller (every other platform `Application`) and `system:masters` may
  change a platform `Application`'s spec. The `ImageValidatingPolicy`
  `trusted-artifacts-attested`, at wave 1, in Kyverno's webhook, called
  only when an `Application` is created or its `spec` changes, and not in a
  dry run: each digest has an SLSA v1 provenance attestation from a key in
  `attestation-keys/` that names the cluster and the artifact. The
  `ValidatingAdmissionPolicy` `kyverno-guard`, at wave -1, keeps the check
  itself: Kyverno's `Deployment` at one replica or more, its `ConfigMap`, the
  `trusted-sync` `Secret`, every `policies.kyverno.io` object, the two CRDs,
  the `kyverno` and `argocd` namespaces and the `Application`s `argocd-apps`
  and `kyverno` change only through Argo CD's application controller (the
  `Secret` through the holos-controller) or `system:masters`. Kyverno's
  ClusterRole loses `deletecollection` on webhook configurations, which it
  used only to delete them all on its way down, and the argocd component
  narrows Argo CD's server to deleting and patching the groups the platform
  runs, not the admission objects no policy can guard.
  [docs/promotion-registry.md](../docs/promotion-registry.md), Who can push
  to trusted, says what they close;
  [docs/bootstrap-and-break-glass.md](../docs/bootstrap-and-break-glass.md)
  says how a platform owner lifts the webhook.

#### Checking Kyverno

```sh
export KUBECONFIG=$HOME/.config/holos/talos/$cluster/kubeconfig
kubectl -n kyverno get pods
# three kyverno-admission-controller pods Running
kubectl get imagevalidatingpolicy trusted-artifacts-attested \
  -o jsonpath='{.status.conditionStatus.ready}{"\n"}'
# true
kubectl get validatingwebhookconfiguration kyverno-resource-validating-webhook-cfg -o json |
  jq '.webhooks[] | {name, failurePolicy, matchConditions}'
# ivpol.validate.kyverno.svc-fail-finegrained-trusted-artifacts-attested, with the
# matchConditions spec-changed and not-dry-run
kubectl get validatingadmissionpolicybinding trusted-application-sources kyverno-guard \
  -o custom-columns='NAME:.metadata.name,ACTIONS:.spec.validationActions'
# both [Deny]
```

## Projects

A product engineer gets a project, a namespace they own, with a
ProjectClaim: one small CUE file in `projects/`, in a pull request with the
manifests it renders. The ProjectClaim collection is a pure CUE collection,
not a CRD (overview §4), following an earlier Project collection of the
same name. `projects/projects.cue` is its schema,
`collections.cue` binds it into the platform, and `components/project`
renders each claim.

The collection is the platform's, and each claim selects its clusters, by the
clusters' labels (Clusters, above), with a required `clusterSelector`. Every
cluster carries `holos.run/cluster-name` and `holos.run/site`, set from its
data, beside any labels of its own. The schema is Kubernetes' LabelSelector: `matchLabels` and `matchExpressions`, all
of whose requirements hold together, with the operators `In`, `NotIn`, `Exists`
and `DoesNotExist`. `NotIn` holds of a cluster without the key, and `{}`
selects every cluster, as in Kubernetes. One cluster takes a line:

```cue
clusterSelector: matchLabels: "holos.run/cluster-name": "treasury"
```

Several take `matchExpressions`, since `matchLabels` cannot list two values:

```cue
clusterSelector: matchExpressions: [{
	key:      "holos.run/cluster-name"
	operator: "In"
	values: ["treasury", "cartography"]
}]
```

The field has no default, because a forgotten one that defaulted to `{}` would
land the claim on every cluster. A claim without one, or whose selector
selects no cluster, fails `cue vet` with `claimClusters.<name>: incompatible
list lengths (0 and 1)`, and a misspelled operator or a bad label key fails it
at the claim's own field. `holos render platform` reports none of these and
exits 0: it drops a claim that selects nothing, and a malformed selector leaves
it rendering nothing at all, for any cluster, which is why `cue vet` goes first,
as CI runs it. A selector left incomplete, such as an expression with no
operator, fails both, and names every claim in that same error rather than its
cause. Selection is open to tenants: nothing yet lets a cluster refuse a claim
that selects it.

On each cluster it selects, a claim renders, as the component `project-<name>`
with an `Application` of its own in the `platform` `AppProject` (interview
Q66), and on any other cluster it renders nothing:

- **The namespace** `<name>`, in ambient, labeled `holos.run/project: <name>`,
  with the platform's `ResourceQuota` and `LimitRange` in it, from the
  cluster's `claimQuota` and the claim's `quota` (A claim's quota, below).
- **Keycloak**: the groups `/projects/<name>/roles/owner`, `editor` and
  `viewer`; a `User` for each owner, editor and viewer who is neither one of
  the platform's people (`Keycloak.users`, the site's owners, such as `jeff`)
  nor in the people collection on this cluster by their own selector (People,
  below), who have one already, with the person's name and their password,
  generated in `keycloak`; a `GroupMembership` `<name>-roles-<role>` for the
  owners and, when the claim names any, for its editors and for its viewers
  (Editors and viewers, below); and the `ReferenceGrant` `project-<name>` in
  `keycloak` that lets these resources name the `Instance` there and lets
  each of the claim's `User`s read its member's password Secret, by name. The controller makes the
  parent groups `/projects`, `/projects/<name>` and `/projects/<name>/roles`
  itself. No client for Quay (Q65): Quay syncs its teams from the groups claim.
- **Quay**: the `Organization` `<name>`, with the teams `projectowners`
  (admin), `projecteditors` (creator, write) and `projectviewers` (member,
  read), each synced from its group, and `platformowners`, as every
  organization has. The two lower teams are all a role gives an editor or a
  viewer (Editors and viewers, below).
- **RBAC**: the `RoleBinding` `<name>-owners` in `<name>`, the owner group
  bound to the `admin` `ClusterRole` (`ownerAccess`), and the `RoleBinding`
  `<name>-editors`, the editor group bound to `edit` (`view` on a claim whose
  `ownerAccess` is `view`), in that namespace and
  no other (`#ProjectBoundRoles` and `#ProjectRoleAccess`, in
  `collections.cue`; Editors and viewers, below). The editor group is bound
  whether or not the claim names an editor. Each subject is the group's full
  path, with the leading slash the groups claim carries: the bare path
  matches nothing. On a cluster with a
  binding `admin` also covers Istio's `AuthorizationPolicy` and
  `RequestAuthentication` (Istio, above).
- **Argo CD**: the `AppProject` `<name>`, which may sync only from its
  cluster's source repository, at commits signed by one of its keys when the
  cluster has any (Signed commits, under Argo CD), into `<name>`, no
  cluster-scoped kind, and only the kinds on its list,
  `namespaceResourceWhitelist` (A claim's own manifests, below); and the
  `Application` `<name>` in it, which syncs
  `deploy/clusters/<cluster>/projects/<name>/`. That directory holds what is
  rendered for the claim: one `ConfigMap`, `project`, describing it, the
  claim's own manifests, copied from `projects/<name>/`, and what a bound
  product puts in its `project` bucket (Products and bindings, below). A
  file added there by hand is in no render's manifest, so `render.sh` and
  CI's Render job fail on it (Render, below). On a cluster where a binding names the
  claim, the `AppProject` also has a role, `owner`, for the owner group
  (Owners in Argo CD, below).
- **The platform authenticator**: the owners' and editors' usernames and the
  owner and editor groups join `PlatformAuthenticator.users` and `.groups` on
  that cluster, or the claim's own `GroupGrant` and impersonator `ClusterRole`
  where the cluster pins `holosAuthenticator.groupGrantsOnly`
  (holos-authenticator, above), so the authenticator forwards the groups and
  may impersonate the members. Each `RoleBinding`'s subject and its allowlist
  entry are the same definition, `#ProjectRoleGroupPath`, so
  `grep -r /projects/<name>/roles/owner deploy/` finds both.
- **Substrate**, on a cluster that names `substrate` and `substrate-shim`, and
  nowhere else: the atespace `<name>`, reached at
  `https://<actor>.<name>.ate.treasury.bank.internal` by the project's owner
  and editor groups and `/platform/owners`. An atespace is an object in Substrate's API,
  not in Kubernetes, so a Job makes it: `atespace-<name>`, an Argo CD Sync
  hook, which calls `CreateAtespace`, then `CreateAtespaceAccessPolicy`
  binding `owner` to `system:serviceaccount:<name>:ate-client`, each with
  `grpcurl` over the server's gRPC reflection, since no published image has
  `kubectl ate`. Each treats `AlreadyExists` as success, so a sync changes
  nothing once they have been made, and a policy changed through the API
  stays as it was. It goes by name alone: a claim on the name of an atespace
  Substrate already has, one made by hand or left by a removed claim, inherits
  it, with its actors and any old policy, and `<name>/ate-client` may not be
  bound. `kubectl ate get access-policy -a <name>` shows which it got
  (Checking a project, below). The Job is in `ate-system`, as the
  `ate-client` ksa, with a projected token, never in `<name>`: only a global
  owner may create an
  atespace, and the claim's owner is `admin` in `<name>`, who could read any
  token kept there. `substrate`'s `NetworkPolicy` `atespace-setup` admits
  the Job to the API server. The claim also labels `<name>`
  `ate.dev/api-access: "true"`, so its pods may reach the API, and makes a
  ServiceAccount `ate-client` there, which owns this atespace and nothing else:
  an owner or an editor who mints its token, or runs a pod as it, gets what
  the claim gave them already, so the editors are the atespace's owners as
  much as the owners are (Editors and viewers, below). It is
  not the `ate-client` ksa (`docs/glossary.md`). The route through the shim,
  a `ListenerSet`, a `Certificate` with its own `CertificateRequestPolicy`,
  an `HTTPRoute` and an `AuthorizationPolicy`, is in Adding an atespace,
  above. No worker pool: an
  actor runs on the platform's `ate-workers/gvisor` with no pool named on its
  template, and a project cannot have a pool of its own, whose workers need
  the privileged Pod Security level.
- **Its zone on the ingress Gateway**: `*.<name>.<ingressDomain>`, where its
  route and the bound products have their hostnames, as the `ListenerSet`,
  `Certificate` and `CertificateRequestPolicy` `ingress-project-<name>` (The
  board's hostname, below).
- **Its route**, where it declares one: `<host>.<name>.<ingressDomain>`,
  behind a sign-in proxy of its own that admits the claim's owners, editors
  and viewers alone (A claim's route, below).
- **Temporal**, where it opts in, on a cluster that takes `temporal`: a
  Temporal namespace named for it, roles there for its owners, editors and
  viewers, a Keycloak client for its workers and a token for them, and on a
  cluster that takes `temporal-worker-controller`, the `Connection` its
  `WorkerDeployment`s name (A claim opts in to Temporal, below).

No Secrets Manager project (Q64), and no RBAC for the
viewer group, whose members have Quay, and what a binding opens to
them, and nothing else of the project. `projects/` holds ten claims:
`payments`, `ledger` and `checkout`, each selecting `treasury`, `splunk`,
selecting `cartography`, `choria`, `hello-app` and `hello-two`, selecting
`marina`, `holos-run`, selecting `shipyard`, and `sample`, selecting
`tidepool`. Two have manifests of their own
and a route, `sample`, in `projects/sample/`, and `hello-two`, in
`projects/hello-two/` (A claim's own manifests and A claim's route, below).

**Owners in Argo CD.** Where a binding names the claim, its owners log in to
Argo CD through Keycloak (Logging in, below) and work on the claim's own
`Application`, `<name>`, and on nothing else. The `AppProject` `<name>` has a
role, `owner`, whose `groups` is the owner group,
`/projects/<name>/roles/owner`, the full path the groups claim carries. Its
policies, each on `<name>/*`, let an owner:

- see the `Application` and what it manages, and its diff;
- sync it;
- change it, such as its sync policy or its source, by editing its YAML
  (the `Application`'s page, **Details**, **Edit**), `argocd app set` or
  `argocd app patch`. The **Parameters** panel, and the source panel that
  reads the repository, answer 403: they call `GetAppDetails`, which checks
  `repositories, get` on the repository, a global one that a project role
  cannot grant;
- run a resource action, such as restarting a `Deployment`;
- read its pods' logs.

Argo CD gives every project role `get` on its own `AppProject`, so an owner
can read `<name>`'s too. An owner cannot delete the `Application`, create one,
sync it from local manifests (`override`), open a terminal (`exec`), or change
a resource it manages from Argo CD: Argo CD 3 checks that as an `update` of
the resource itself, which no role here grants. The platform's
`Applications` for the claim, `project-<name>` and `product-<product>-<name>`,
are in the `platform` `AppProject`, where the owner has no role, so they do
not see them. The role is in the `AppProject` and not in `policy.csv`: Argo
CD loads a project role's policies only for that project's objects, so the
role grants nothing outside `<name>`, and it goes with the claim. Argo CD
checks the policy strings themselves only when a project is changed through
its API, not when the `AppProject` is synced, so the render is what keeps them
right.

`project-<name>`, which renders the `Application`, self-heals with a
server-side apply. That puts back, within minutes, every field the render
sets but one: on a bound claim it ignores `spec.syncPolicy.automated`, the
block Argo CD's Sync Policy panel writes, with `RespectIgnoreDifferences=true`,
so an owner's change to auto-sync, prune or self-heal lasts, through any sync
of `project-<name>`, until they change it back or the cluster is rebuilt,
which renders the `Application` afresh, enforced (Editing a bound claim's
policy live, below). It does not remove a field the owner adds that the render
does not set: the field belongs to the `argocd-server` field manager, and the
server-side diff does not see it. Three such fields matter:

- `spec.sources`, which Argo CD uses instead of `spec.source` when both are
  set, so an owner can repoint the `Application` for good;
- `spec.syncPolicy.automated.enabled: false`, which turns automated sync off
  while `selfHeal` stays `true`, and which on a bound claim is the owner's to
  set anyway;
- `metadata.finalizers`, such as `resources-finalizer.argocd.argoproj.io`, with
  which deleting the `Application` also deletes what it synced.

Such a change stays until someone removes it or the cluster is rebuilt. A
platform owner, with `kubectl` as `/platform/owners`, restores the
`Application` by removing the field with `kubectl -n argocd edit application
<name>`, or by deleting it, `kubectl -n argocd delete application <name>`,
and letting `project-<name>` sync it again from the render. The render's
`Application` has no finalizer, so deleting it leaves what it synced; check
`metadata.finalizers` first, since with the resources finalizer an owner added
the delete cascades to everything in `<name>` it synced.

`update` lets an owner point the `Application` at another path in the
cluster's repository, at another commit, with Helm parameters or Kustomize
patches of their own: a vendored chart, say, with only the objects they
choose. On a cluster that promotes, the check before the sync refuses Helm,
Kustomize, plugins and Jsonnet on every `Application`, a claim's included,
and every source but a trusted digest (Kyverno, below); no claim uses them,
and the choice can be undone in `components/kyverno/policy.cue`. So the
`AppProject` is what bounds it: the cluster's repository,
commits signed with the cluster's keys where it has any (Signed commits,
above), the namespace `<name>`, no cluster-scoped kind, and only the kinds on
its list: the same for every claim, but for the kinds a bound product's
`project` bucket adds (A claim's own manifests, below). Among the kinds off the list are every kind of the Gateway API and of
Istio's `networking.istio.io`, `extensions.istio.io` and `telemetry.istio.io`,
Substrate's `WorkerPool` and Argo CD's kinds, since their objects act beyond
the namespace or beyond what the owner's `admin` there allows:

- **The Gateway API.** The route in front of the claim's workload decides
  what is in front of it, so it is the platform's (A claim's route, below).
  The ingress Gateway's HTTPS listener, `*.<domain>`, admits routes only from
  the platform's namespaces, so an `HTTPRoute` in `<name>` that names it is
  refused there; on the claim's own zone it could still take any path of the
  claim's hosts, around the sign-in. A `Gateway` or `ListenerSet` there would
  be the owner's own proxy or listener.
- **Istio's `networking.istio.io`.** A `ServiceEntry`, `VirtualService` or
  `DestinationRule` is exported to every namespace unless it says otherwise,
  so it changes how the whole mesh reaches a host; a `Gateway`, `Sidecar`,
  `EnvoyFilter` or `WorkloadEntry` programs proxies or adds endpoints.
- **Istio's `extensions.istio.io`.** A `TrafficExtension` or `WasmPlugin` runs
  code in the proxies it selects, a binding's waypoint among them.
- **Istio's `telemetry.istio.io`.** A `Telemetry` changes what those proxies
  record and report.
- **Substrate's `ate.dev`.** Substrate's controller reconciles a `WorkerPool` in
  any namespace into a `Deployment` of workers that run as root with
  `SYS_ADMIN` and `NET_ADMIN`, seccomp `Unconfined` and a `hostPath`; only the
  cluster's default Pod Security level, `baseline`, stops those pods in
  `<name>`.
- **Argo CD's `argoproj.io`.** An `Application`, `ApplicationSet` or
  `AppProject` is the platform's to make.

A list, where this was a blacklist, so a kind a later release adds is refused
until someone adds it to the list. What a product needs of these groups, such
as its waypoint and its `HTTPRoute`, is the platform's, in the binding's
`product-<product>-<name>`, and a product's `project` bucket holds only the
listed kinds, checked at the render (Products and bindings, below).
`security.istio.io`'s `AuthorizationPolicy` and `RequestAuthentication` are on
a claim's list only where it is bound to Planboard: the two the product leaves in the claim's directory are what an
owner is meant to edit, live with `kubectl`, since on a cluster with a binding
`admin` covers both kinds (Istio, above), or through Argo CD. That reaches
further than those two. An owner can change any `AuthorizationPolicy` in
`<name>`, the platform's included, such as `planboard-waypoint` and
`planboard-oauth2-proxy` from `product-planboard-<name>`, by syncing an object
of the same name or by `kubectl`, or open what they refuse by adding an
`ALLOW` policy. `product-planboard-<name>`'s self-heal puts back what its
render sets, but `planboard-waypoint` renders no `rules`, so a rule an owner
patches into it is no difference to Argo CD and stays. The effect stays inside
the owner's own product: the Substrate shim's own rule for the board, in
`substrate-shim`, still admits only the claim's groups and `/platform/owners`.

On a cluster with a binding, Argo CD also refuses a Helm value file named by
URL: `argocd-cm` sets `helm.valuesFileSchemes` to `""`, which allows no scheme.
Otherwise an owner could point the `Application` at a vendored chart with a
value file at an `http://` address, and the repo server, which has no egress
rule, would fetch unsigned content from it, past the signed commits the
`AppProject` requires on a cluster with keys. On a cluster with none it still
keeps every value file in the source repository.

A claim with no binding has no role, so its owners see nothing in Argo CD.

### Adding a project

These are the steps of a claim with a workload of its own, on tidepool, from
a fork of the distro that `tidepool.sh up` brought up (One command, above),
synced from the fork, and what each one checks and renders. A newcomer
follows the getting-started guide's [Your own
workload](../docs/getting-started.md#your-own-workload), which walks them with
a claim of its own; these are the reference, for any claim's name. A garage
cluster differs in four places, listed after the steps.

1. **The claim.** Write `projects/<name>.cue`, with its `clusterSelector`
   (Projects, above) and one owner or more, keyed by email in lower case, and
   any editors and viewers (Editors and viewers, below). Each is a person in
   `people/`, joined by email, with their name, which you add in the same
   commit if they are not there yet (Adding a person, below), or one of the
   site's owners, which on tidepool is the sample admin, `admin@example.com`:

   ```cue
   package projects

   projects: "my-app": {
   	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
   	owners: "you@example.com": _
   }
   ```

   `<name>` is the project's one name: lower case letters, digits and single
   dashes, 2 to 54 characters. It may not be a name the platform uses: a
   component's, a platform namespace, Argo CD's `platform` or `default`, a
   Quay organization, a person's username, a Substrate atespace, a host label
   of the ingress Gateway such as `secrets` or `machines-api`, `k8s`, Temporal's
   `temporal-system`, the
   label of the cluster's API endpoint where it is under the ingress domain
   (`api` on marina), or anything starting `kube-`, `seabank-` or `project-` (`Projects.reserved`,
   `components/project.cue`). A claim that takes one fails the render, which
   holos/rendertest's `TestClaimReservedNames` checks. Name the claim for what
   it holds, not for yourself: your own username, the name a newcomer reaches
   for first, is a person's, and `cue vet` refuses it, before `render.sh`
   removes anything, with a sentence that says why (`claimNames`,
   `collections.cue`, which `TestClaimNamedAfterPerson` checks):

   ```
   claimNames.tidepool.rosa: conflicting values "claim rosa is named after a person: rosa is the username of rosa@example.com on cluster tidepool, and no claim may take a person's username on any cluster, since wherever a cluster runs Quay a claim's name is its Quay organization, which shares one namespace with Quay's users; name the claim for what it holds, such as rosa-app (projects/)" and "rosa"
   ```

   A member's Keycloak username, which their tokens carry as
   `preferred_username` and which the authenticator impersonates an owner as,
   `oidc:<username>`, before holos-authenticator 0.25.0, which impersonates
   `oidc:<email>` (holos-authenticator, above), is the email's local part,
   lower-cased, with each run
   of anything outside `[a-z0-9]` turned to a dash and any dash at either
   end trimmed: `alice.smith@` is `alice-smith`, `-alice-@` is `alice`. Set
   it when it is something else:
   `owners: "alice@bank.internal": username: "asmith"`; a username is runs
   of lower-case letters and digits joined by single dashes or dots. A
   member, whatever their role, who is one of the realm's people must have the
   username they have there, one username is one person on a cluster, and no
   member may be a platform service user (`svc-quay-controller`, or a client's
   `service-account-*`): each mistake fails the render of the clusters the
   claim selects, and so `holos render platform` as a whole, and CI for every
   cluster. Each cluster has its own Keycloak, so the same username on two
   clusters may be two people. `cue vet` reports a conflict over a person for
   marina alone, or for another cluster with `-t clusterName=<cluster>`, and
   a service user as a member not at all, so the render is what reports those.
   A malformed or upper-case key is the other way about: `cue vet` refuses it,
   and the render exits 0 having rendered nothing, which is why `cue vet` goes
   first. `cue vet` also refuses a member who is neither a person in
   `people/` nor one of the site's owners, with the claim, the role and the
   email in the message (`claimMembers`, `collections.cue`):

   ```
   claimMembers.tidepool."my-app"."eve@example.com": conflicting values "claim my-app names eve@example.com as owner, who is not in the people collection (people/) nor an owner of site laptop" and "eve@example.com"
   ```

   `ownerAccess: "edit"` or `"view"` gives the owners less than `admin`.
   `waypointClass` is the `GatewayClass` of the waypoint a binding puts in the
   claim's namespace, `istio-waypoint` unless the claim says otherwise (The
   board's login, below); a claim with no binding renders nothing for it.
   `runtime` is what runs the claim's actors (A claim's runtime, below);
   a claim that says nothing puts its pools and its agent's actors on gVisor.
   `temporal: true` gives the claim a Temporal namespace on a cluster that
   takes `temporal` (A claim opts in to Temporal, below).

   `route` gives the workload a hostname behind Keycloak sign-in, with three
   fields: `host`, a DNS label, which makes the hostname
   `<host>.<name>.<ingressDomain>`; `service`, a `Service` of the claim's own
   manifests (step 2); and `port`, one of that `Service`'s ports. Only the
   claim's owners, editors and viewers get through (A claim's route, below):

   ```cue
   projects: "my-app": {
   	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
   	owners: "you@example.com": _
   	route: {
   		host:    "web"
   		service: "my-app"
   		port:    80
   	}
   }
   ```

   The sample's `Service`, which step 2 copies, takes the claim's name, hence
   `service: "my-app"`.

2. **The workload.** Push its image to the plain registry beside tidepool,
   under the claim's name, and read its digest:

   ```sh
   docker tag my-app:dev localhost:5001/my-app/web:dev
   docker push localhost:5001/my-app/web:dev
   docker inspect --format '{{index .RepoDigests 0}}' localhost:5001/my-app/web:dev   # localhost:5001/my-app/web@sha256:...
   ```

   Then copy the sample's manifests into the claim's own directory, beside the
   claim's file, and change two things in `deployment.yaml`: the image, as
   `localhost:5001/my-app/web@sha256:<digest>`, and `containerPort`, the port
   the image listens on (A claim's own manifests, below):

   ```sh
   cp -r projects/sample projects/my-app
   sed -i 's/: sample$/: my-app/' projects/my-app/*.yaml
   $EDITOR projects/my-app/deployment.yaml
   ```

   The `sed` renames the copy's `Deployment`, `Service` and their
   `app.kubernetes.io/name` label, the lines that end in `: sample`, and
   leaves the comments, which describe the sample, as they are.

3. **Render**, from this directory, and check what changed. The changes below
   are each selected cluster's, and a cluster the claim does not select stays
   as it was, byte for byte:

   ```sh
   ./render.sh
   git status deploy/
     # new: components/project-<name>/, with the claim's zone, and with a
     #      route its sign-in proxy, client and policies, projects/<name>/
     #      with the ConfigMap project and your manifests, one file each, and
     #      components/argocd-apps/application-project-<name>.yaml, and in
     #      components/keycloak-realm/ a Password and an ExternalSecret
     #      seabank-user-<username> for each member new to the cluster
     # changed: seabank-authenticator's Backend and impersonator ClusterRole,
     #      and the sync wave, its index in the cluster's own list, of every
     #      Application after the new one: argocd-apps' always, kagent-crds'
     #      and kagent's on a cluster that takes them, and any other
     #      project-* Application that sorts after it
   ```

   A manifest of a kind a claim may not sync, of cluster scope, or naming
   another namespace fails `cue vet`, before anything is removed, with the
   file in the message (A claim's own manifests, below).

4. **Commit and push** the claim, its directory, any person you added in
   `people/` (Adding a person, below) and `deploy/` together to the
   branch of your fork that tidepool follows, the one `fork.cue` names.
   tidepool syncs a fork with no signature check (Signed commits, under Argo
   CD), so a plain `git commit` will do:

   ```sh
   git add people/ projects/ deploy/ && git commit -m "Add the claim my-app" && git push
   ```

5. **Argo CD syncs it** in two to three minutes, most of them spent waiting
   for the root `Application`, `argocd-apps`, to see the commit and create
   `project-<name>`; it took 135, 143 and 175 seconds from the push on three
   tidepools in a VM. The root
   creates `project-<name>`, which makes everything in Projects, above, and the
   project's `Application`, `<name>`, which syncs your manifests into the
   namespace `<name>`; `keycloak-realm` generates each new member's
   password, and `seabank-authenticator` syncs its allowlist. Each member's
   `User` carries their name, so Keycloak asks for nothing at their first
   login, and their password, which nobody sets: `keycloak-realm` generates
   it in the cluster, once, and the `User` reads it through the claim's
   `ReferenceGrant`. Nothing is in git, and no step sets a name or a
   password. With the kubeconfig `tidepool.sh up` printed, watch the two
   `Application`s appear and turn `Synced` and `Healthy`, `project-my-app`
   first, then `my-app`; until the root has seen the commit neither exists:

   ```sh
   kubectl -n argocd get application argocd-apps -o jsonpath='{.status.sync.revision}{"\n"}'   # your commit, once the root has seen it
   kubectl -n argocd get applications -w | grep -E '^NAME|my-app'   # project-my-app, then my-app; Ctrl-C once both are Synced Healthy
   kubectl -n argocd get application my-app       # Synced, Healthy
   kubectl -n my-app get deployment,service
   curl -s -o /dev/null -w '%{http_code}\n' https://web.my-app.$domain/   # 302, to Keycloak
   ```

   Open `https://web.my-app.$domain/` in the browser, sign in as a member of
   the claim, and the workload answers.

   Nothing routes to the workload from outside the cluster until the claim
   declares a route, which the platform renders behind sign-in (A claim's
   route, below); the claim's own manifests may hold none.

6. **Hand each new member their password.** Read it back on the cluster,
   with the admin kubeconfig and the clone's `kubectl`, as the ending of
   `tidepool.sh up` prints it for the site's owner, from anywhere in the
   clone, `<username>` being the member's username:

   ```sh
   PATH="$(git rev-parse --show-toplevel)/.tools/bin:$PATH" kubectl --kubeconfig ~/.config/holos/talos/tidepool/kubeconfig -n keycloak get secret seabank-user-<username> -o jsonpath='{.data.password}' | base64 -d; echo
   ```

   A rebuild of the cluster changes it, as it does every generated Secret, so
   hand it over again after one. A person may change their own password in
   Keycloak, but it lasts only until the Secret changes or a new `User` adopts
   them, as when another claim names them, since either sets the Secret's
   value again (The realm, above). A person who
   signs in through an upstream identity provider (People, below) has no
   password here.

7. **The owner logs in again.** The groups claim is written when a token is
   minted, so a token from before the sync has no
   `/projects/<name>/roles/owner`; kubelogin's cache must be cleared
   (`kubectl oidc-login clean`) or left to expire. Then, as in Logging in
   with kubectl:

   ```sh
   kubectl --context $cluster-oidc auth whoami       # oidc:you, [/projects/my-app/roles/owner system:authenticated]
       # from holos-authenticator 0.25.0: oidc:you@example.com, [oidc:/projects/my-app/roles/owner system:authenticated]
   kubectl --context $cluster-oidc auth can-i create deployments -n my-app   # yes
   kubectl --context $cluster-oidc auth can-i create deployments -n default  # no
   ```

On a garage cluster, `treasury`, `cartography`, `marina` or `shipyard`, the steps are the
same but for four things:

- **The image** goes to the claim's Quay organization,
  `quay.<cluster>.bank.internal/<name>/<image>`, which the claim makes, and
  which its owners reach as the team `projectowners`, once they have logged in
  to Quay since the sync. Quay team membership follows the groups claim at
  each Quay login.
- **The commit** is signed with a key the cluster trusts (Signed commits,
  under Argo CD), carries a DCO sign-off (`git commit -s -S` does both), and
  goes through a pull request on holos-run/distro: CI renders the platform
  again and fails if `deploy/` differs from what the claim renders. A merge in
  GitHub's UI is signed with GitHub's web-flow key, which the garage trusts.
- **The password** is read with the admin kubeconfig,
  `~/.config/holos/talos/$cluster/kubeconfig`, by a platform owner, who hands
  it over.
- **The kubectl context** is `$cluster-oidc` in the login's `~/.kube/config`
  (Logging in with kubectl).

### A claim's own manifests

A claim's workload is plain YAML in `projects/<name>/`, beside
`projects/<name>.cue`, in files named `<file>.yaml` or `<file>.yml`, each
holding one document or several. The render copies each object into the
claim's own directory, `deploy/clusters/<cluster>/projects/<name>/`, one file
per object, in the namespace `<name>` whether it names it or not, and the
claim's `Application` syncs them under the claim's `AppProject`. What the
platform renders for the claim stays in the platform's own `Application`,
`project-<name>`, out of the owner's reach. `manifests.cue`, at this
directory's root, holds the lists and the checks, and `projects/projects.cue`
reads the files with CUE's `@embed`, as `argocd.cue` reads the signing keys:
an embedded file's path is relative to the file that names it, which keeps the
files beside the claim rather than in a component's directory, and the
render reads them as data it can check, naming the file.

The sample, `projects/sample.cue` and `projects/sample/`, is a claim on
tidepool whose directory holds a `Deployment` and a `Service`: Traefik's
`whoami` on port 80, from the copy `tidepool.sh up` puts in the plain
registry for the demo atespace, by digest. For a workload of your own, copy
it and change the image and the port, as in Adding a project, above. Its
`Service` reaches the container's port by name, `http`, so the port is one
edit; its readiness probe is a TCP connect to that port, so it suits an
image that serves anything there. It has a security context that the Pod
Security level `baseline`, which Talos sets on every namespace, does not
need, but that keeps an image from gaining privileges.

**The kinds.** A claim's own manifests may hold these namespaced kinds and
nothing else (`#ProjectKinds` in `manifests.cue`):

| Kind | Group | Why |
| --- | --- | --- |
| `Deployment`, `StatefulSet` | `apps` | The workloads |
| `Job`, `CronJob` | `batch` | Workloads that run to completion |
| `Service` | core | The workload's address in the cluster: a `ClusterIP`, and nothing that reaches it from outside |
| `ConfigMap` | core | Its configuration |
| `ServiceAccount` | core | Its identity, in the mesh too |
| `PersistentVolumeClaim` | core | Its volume, from the default `StorageClass` |
| `HorizontalPodAutoscaler` | `autoscaling` | Scales a workload in the namespace |
| `NetworkPolicy` | `networking.k8s.io` | Narrows what reaches the claim's own pods |

The claim's `AppProject` allows a longer list (`namespaceResourceWhitelist`),
and the two lists differ on purpose:

- **`ReplicaSet` and `Pod`** (`#ProjectVisibleKinds`) are on every claim's
  `AppProject` and in no claim's manifests. Argo CD leaves out of an
  `Application`'s resource tree every child its project does not permit, so
  without them a `Deployment` would show no pods, and an owner could read no
  pod's logs in Argo CD. A manifest of either is refused: the controllers make
  them. The `AppProject` cannot tell a child from an object synced on its
  own, so an owner who points the `Application` elsewhere (Owners in Argo
  CD, above) could sync a bare `Pod`, which Pod Security's `baseline` holds as
  it holds a `Deployment`'s.
- **A bound product's kinds** (`projectKinds`, `products/`) are on the
  `AppProject` of a claim bound to the product on that cluster, and on no
  other: Planboard's `AuthorizationPolicy` and `RequestAuthentication`, which
  it leaves in the claim's directory for the owner to edit (Editing a bound
  claim's policy live, below). A claim's own manifests may not hold them: an
  `ALLOW` policy of the owner's would open the claim's workloads around the
  proxy in front of them, and a `RequestAuthentication`'s `jwksUri` makes
  istiod fetch any URL.

Off both lists, beside every cluster-scoped kind: `Secret`, since the
manifests are in a public repository, so a claim's secrets go to the
platform's Secrets Manager (Secrets Manager, above); `Role` and `RoleBinding`,
since the claim's RBAC is the platform's; every kind of the Gateway API, of
Istio's networking, extensions and telemetry groups, and `Ingress`, since the
platform renders a claim's route (Owners in Argo CD, above, says why each
group is refused); Substrate's `WorkerPool`; Argo CD's, holos-controller's and
machines-api's kinds, which are the platform's or the server's; `DaemonSet`,
whose size is the cluster's, not the claim's; `PodDisruptionBudget`, which
could hold up a node's drain; and `Endpoints` and `EndpointSlice`, which would
put any address behind a `Service`. A list rather than a blacklist, so a kind
a later release adds is refused until someone adds it. A bound product's
`project` bucket may hold the claim's kinds and its own `projectKinds`, each
of its own API group, and fails its render on any other (Products and
bindings, below). The Pod Security level `baseline` already refuses host
networking, host paths and privileged pods in any of them.

**What else the render refuses.** Of a listed kind:

- a `Service` whose `type` is anything but `ClusterIP`, or that sets
  `externalIPs` (CVE-2020-8554), `externalName`, `loadBalancerIP`,
  `loadBalancerSourceRanges`, `loadBalancerClass` or a port's `nodePort`: a
  `LoadBalancer` would take an address on the LAN from the cluster's pool,
  past the ingress Gateway and the sign-in in front of it;
- a pod template, of any workload, that leaves the ambient mesh or asks for
  a sidecar, whose pods ztunnel would not capture, so no policy in front of
  them, such as a route's (A claim's route, below), would hold: the label
  `istio.io/dataplane-mode` with any value but `ambient`, the label or
  annotation `sidecar.istio.io/inject`, the labels `istio-injection` and
  `istio.io/rev`, and the annotations
  `ambient.istio.io/bypass-inbound-capture` and
  `ambient.istio.io/redirection` (`#MeshOptOuts`);
- a name Kubernetes or the platform writes in every namespace: the
  `ConfigMap`s `project`, the claim's own, `kube-root-ca.crt`,
  `istio-ca-root-cert` and `private-ca`, trust-manager's copy of the private
  root, and the `ServiceAccount` `default` (`#ReservedManifestNames`);
- a namespace other than the claim's, `""` included;
- a document with no `apiVersion`, `kind` or `metadata.name`, or that is not
  an object, and two documents of one kind and name.

And by path: a file under `projects/<name>/` that is not a manifest, such as a
`README`, a `.json`, a `.YAML`, a dotfile, or a file in a directory below the
claim's, which nothing would read; a file that is not YAML; and a directory in
`projects/` whose name is no claim's. A glob has no recursive `**`, so the
paths are checked to three directories below a claim's, and dotfiles and
hidden directories to the first level below it.

Each of these fails `cue vet` and the render of the claim's component, on
every cluster the claim lands on, with the file in the message
(`claimManifests`, `manifests.cue`); a directory of no claim fails every
claim's:

```
claimManifests.my-app: conflicting values "claim my-app's manifests (projects/my-app/) hold what a claim may not sync: projects/my-app/secret.yaml: Secret (v1) is not a kind a claim may sync, since a claim's manifests are in a public repository, so keep a secret in the platform's Secrets Manager. A claim may sync Deployment, StatefulSet, Job, CronJob, Service, ConfigMap, ServiceAccount, PersistentVolumeClaim, HorizontalPodAutoscaler, NetworkPolicy (manifests.cue, #ProjectKinds)" and "my-app"
```

The render alone, which sees the platform's objects in the namespace and a
bound product's, also refuses:

- an object with the kind and name of one the platform renders into the
  namespace, such as the `ServiceAccount` `ate-client`, or a bound product
  does, such as Planboard's `ServiceAccount` `planboard-oauth2-proxy`, since
  two `Application`s, or two files of one name, would take turns at it;
- a workload whose pod template runs as one of their `ServiceAccount`s, such
  as `ate-client`, `machines-api-app`, `planboard-oauth2-proxy` or the route's
  sign-in proxy's `signin`, and so would hold its grants and its mesh
  identity; or whose pods carry the labels
  one of their `Service`s, workloads or policies selects by `matchLabels`, and
  so would join its endpoints or fall under its policy: a `Deployment`
  labelled `app.kubernetes.io/instance: planboard` and
  `app.kubernetes.io/name: oauth2-proxy` on a claim bound to Planboard would
  join the login's endpoints (`#ManifestImpersonation`). The message names
  the file and the object it would pass for;
- a field the kind does not have, where the render has the kind's schema
  (`resources.cue`).

holos/rendertest's `TestClaimManifests` checks each of these, and
`TestClaimAppProjectKinds` every claim's list in the committed render.

The `AppProject` is what enforces a list in the cluster; the render only
fails early, and what it checks of a listed kind, such as a `Service`'s type
or a pod's labels, only the render checks. A manifest of a kind off the
`AppProject`'s list that reaches the claim's `Application` past the render,
such as one an owner points it at with `update` (Owners in Argo CD, above) or
one written into `deploy/` by hand, is refused at the sync, and the
`Application` shows it, `resource :Secret is not permitted in project my-app`,
and syncs nothing of that revision. Its automated sync retries that revision
ten times, for about a quarter of an hour, and `project-<name>`, whose
`Application` it is, shows `Progressing` meanwhile; a later revision without
the manifest is `Synced` at once, and the retries end `Failed`.

### A claim's route

A claim that declares a `route` gets a hostname on the ingress Gateway, behind
Keycloak sign-in, to a `Service` of its own manifests:

```cue
projects: "sample": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
	owners: "admin@example.com": _
	route: {
		host:    "web"
		service: "sample"
		port:    80
	}
}
```

The hostname is `<host>.<claim>.<ingressDomain>`, one label under the claim's
zone, here `https://web.sample.tidepool.localhost`. The claim's own name,
`<claim>.<ingressDomain>`, is not offered: the zone's listener is a one-label
wildcard, and that name is on the shared listener beside the platform's hosts.
Nor is a product's name, such as
`planboard`, which a binding takes in the zone.

The platform renders the rest in the claim's platform `Application`,
`project-<claim>`, out of the owner's `Application`, and the claim's manifests
may hold none of it (A claim's own manifests, above). A request takes this
path:

```text
browser
  -> the ingress Gateway, the ListenerSet ingress-project-<claim>, the
     HTTPRoute signin in <claim>, which removes a client's identity headers
  -> the sign-in proxy, signin in <claim>, which ztunnel admits from the
     gateway's mesh identity alone (AuthorizationPolicy signin)
     - no session: a 302 to Keycloak, with the claim's public client
     - signed in, in none of the claim's three groups: 403
  -> the claim's Service, with X-Forwarded-User, -Email, -Preferred-Username
     and -Groups, whose pods ztunnel admits from the proxy's mesh identity
     alone (AuthorizationPolicy signin-upstream)
```

- **The zone.** Every claim has one: the `ListenerSet`, `Certificate` and
  `CertificateRequestPolicy` `ingress-project-<claim>` (The board's hostname,
  below), with a route or a binding or neither, so a claim that adds a route
  changes nothing on the Gateway.
- **The route**, `HTTPRoute` `signin` in the claim's namespace, on the zone's
  listener, for the one hostname, every path to the proxy but a cross-site
  sign-out, which it redirects to `/` (Signing out, below). It removes the
  identity headers an auth proxy uses, `X-Forwarded-User` and the rest, with
  the four the proxy sets also spelled with underscores
  (`OAuth2Proxy.identityHeaders`).
- **The proxy**, the `Deployment`, `ServiceAccount` and `Service` `signin`,
  oauth2-proxy at the image `OAuth2Proxy` pins, with a cookie secret
  generated in the cluster, `signin-cookie`. It signs a person in with
  `--allowed-group` set to the claim's three groups,
  `/projects/<claim>/roles/owner`, `editor` and `viewer`, so a realm user in
  none of them is refused by the proxy itself with a 403 and never reaches the
  workload; a board's proxy admits any realm user and leaves the decision to
  the shim, and this one has nothing behind it that would. It sends the
  workload the person's identity, `X-Forwarded-User` (the token's subject),
  `-Email`, `-Preferred-Username` and `-Groups`, replacing a client's, with the
  browser's `Host`, and no token of its own: not the ID token, not the access
  token, no `Authorization` header and no basic auth (`#ClaimRouteProxyArgs`,
  `components/project.cue`). Its session cookie is `__Host-signin`, `Secure`,
  host-only and on the path `/`, so no page on another host under the
  cluster's domain, another claim's app among them, can set one in its place.
  The browser's `Cookie` header goes to the workload as it came, and so does
  that cookie: oauth2-proxy has no option to drop its own cookie from the
  request it forwards, and a route filter that removed the header would take
  the workload's own cookies with it. The cookie is the session, encrypted
  with the cookie secret, which the workload does not hold, and inside it are
  the person's tokens for the claim's client. A workload must not log it or
  hand it on: whoever holds it is the person on this route until it expires.
- **The client**, `Client` `project-<claim>`: public, with PKCE, as a board's
  is, so no client secret sits in a namespace the owner administers, with the
  route's callback, `https://<host>.<claim>.<ingressDomain>/oauth2/callback`,
  as its one redirect URI. The claim's `ReferenceGrant` in `keycloak` lets
  `Client` in the claim's namespace reach the realm, on every claim. The
  prefix `project-` is reserved, so no claim's name is a client ID, and a
  board's are `planboard-<claim>`.
- **The mesh policy.** The claim's namespace is in ambient, so ztunnel holds
  both hops. `signin` admits the gateway's identity,
  `cluster.local/ns/istio-ingress/sa/ingress-gateway`, on the proxy's port
  alone. `signin-upstream` is a `DENY` of every caller but the proxy's
  identity, `cluster.local/ns/<claim>/sa/signin`, to the pods the claim's
  `Service` selects, by that `Service`'s selector, on any port, a plaintext
  caller among the refused: a pod in another claim's namespace that dials the
  `Service` or a pod's address gets a reset, not the workload. It admits the
  proxy by its `ServiceAccount`, not by a label an owner's pod could carry, and
  is a `DENY` so an `ALLOW` beside it, such as one a bound claim's owner may
  sync, cannot open it again. The kubelet's probes are not seen by either.
  It covers every pod the `Service`'s selector selects, and nothing else: a
  broad selector puts the claim's other pods that match it behind the proxy
  too, which fails closed, and the pods of the claim's other `Service`s, which
  the selector does not match, are not covered, so a workload that only the
  route should reach belongs behind the route's `Service`. It holds only while
  the pods are in the ambient mesh, so a claim's pods may not leave it (A
  claim's own manifests, above).

The render checks the route against the claim's own manifests
(`ClaimRoute.check`, `components/project.cue`), and fails the claim's
component, and so the render, with the claim and what is wrong in the
message, when the host is a product's name, the `Service` is not among the
claim's manifests, selects no pods by label or selects the proxy's own, or the
port is not one of the `Service`'s. holos/rendertest's `TestClaimRoute` checks
each, and `TestClaimRouteRender` the committed render of the two claims with a
route, `sample` on tidepool and `hello-two` on marina.

**The proxy's identity.** The workload admits the mesh identity of the
`ServiceAccount` `signin` in the claim's namespace, which no one else holds:

- another claim's owner has no grant in this namespace, and an identity is its
  namespace's, so nothing they run can hold it;
- the claim's own manifests may not run as `signin`, nor carry the proxy's
  labels, nor name an object `signin`: the render refuses each, naming the
  file (`#ManifestImpersonation`, A claim's own manifests, above);
- the claim's owner, `admin` in the namespace, can run a pod as `signin` with
  `kubectl`, or change the proxy, as they can delete it or the policies, and
  an editor, `edit` there, can do the same but for the policies, which `edit`
  does not write.

**What sign-in guards.** It keeps out everyone who is not the claim's owner,
editor or viewer. It does not keep out the owners, who administer the
namespace and could remove the proxy or the policies, nor the editors, whose
`edit` there could replace or remove the proxy: either could read the cookie
secret and so decrypt the session of another of the claim's people, whose
tokens are for the claim's client and open nothing else, or put a pod of
theirs behind the proxy's `Service`. A viewer's trust in the route is trust in
the claim's owners and editors.
`hello` and `start`, the start page, are platform components and stay open,
on purpose, to anyone who reaches the gateway.

**Checking it.** With the admin kubeconfig, as a platform owner, or as the
claim's owner in its namespace:

```sh
kubectl -n istio-ingress get listenerset ingress-project-$claim \
  -o jsonpath='{range .status.listeners[*]}{.name} {.attachedRoutes}{range .conditions[*]} {.type}={.status}{end}{"\n"}{end}'
    # <claim> 1 Accepted=True Programmed=True ResolvedRefs=True, among others
kubectl -n $claim get httproute signin \
  -o jsonpath='{range .status.parents[*].conditions[*]}{.type}={.status} {end}{"\n"}'
    # Accepted=True ResolvedRefs=True
kubectl -n $claim get deploy signin                     # 1/1
curl -s -o /dev/null -w '%{http_code} %{redirect_url}\n' https://web.$claim.$domain/
    # 302 https://keycloak.<domain>/realms/default/protocol/openid-connect/auth?...client_id=project-<claim>...
```

Then sign in in the browser as a member of the claim; on the sample, whoami
answers with the request it received, the identity headers among it. A realm
user in none of the claim's groups gets oauth2-proxy's 403 page instead.

**Signing out.** Open `https://web.$claim.$domain/oauth2/sign_out`. The proxy
calls Keycloak's end-session endpoint itself, with the session's ID token as
`id_token_hint`, which ends the person's Keycloak session, then clears its own
cookie and sends the browser to `/`, which goes to Keycloak and shows its
password form: the next visit signs in afresh, as anyone. Without the call,
clearing the proxy's cookie alone, Keycloak would sign the same person
straight back in from its own session. `?rd=/some/path` sends the browser
there instead; an absolute `rd` is followed only to the route's own hostname,
and anything else goes to `/`, so the link is no open redirect
(`#ClaimRouteProxyArgs`). The sign-out ends the person's whole Keycloak
session, so every other application they signed in to through Keycloak in that
browser, another claim's route or Argo CD, loses its session too at its next
token refresh.

Because it ends that much, the route lets only the person reach the sign-out:
a link or form on the route's own pages, or the URL typed or bookmarked, which
the browser marks `Sec-Fetch-Site: same-origin` or `none`. Every other request
for `/oauth2/sign_out`, such as an image or a link on another claim's app,
which is the same site under the cluster's domain, or on any other site, is
redirected to `/` by the route and never reaches the proxy, so no page can
sign a visitor out of the realm (`ClaimRoute.signOut`,
`components/project.cue`). So put the sign-out link on the workload's own
pages, or type the URL. A browser too old to send `Sec-Fetch-Site` cannot
sign out through the route. holos/rendertest's `TestClaimRouteRender` checks
the route's three rules.

If Keycloak refused the call the person is signed out of the
route alone, and the proxy's log says so:

```sh
kubectl -n $claim logs deploy/signin --since=10m | grep 'backend logout' |
  sed -E 's/id_token_hint=[^" &]*/id_token_hint=REDACTED/'   # nothing, when the call worked
```

A failed call's line can carry the whole URL the proxy called, the person's ID
token in it as `id_token_hint`, hence the `sed`. The claim's owner can read the
proxy's log unredacted; anyone who sees the token can read the person's name,
email and groups in it, and Keycloak takes it, expired or not, to end that
person's session. Do not share such a line.

In the browser: sign in, open `/oauth2/sign_out`, and the page is Keycloak's
sign-in form, asking for the password again.

### A claim's runtime

`runtime` names what runs a claim's actors, beside `waypointClass`, the seam
for the waypoint:

```cue
projects: "my-project": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "alice@bank.internal": _
	runtime: sandboxClass: "microvm"
}
```

`runtime.name` is the runtime, `substrate`, Agent Substrate, and the only
value it takes: it is where a vendor's runtime would be added, with fields of
its own, and nothing renders differently for it yet. `runtime.sandboxClass` is
Substrate's own term for what isolates an actor from its node: `gvisor`, a
gVisor sandbox, by default, or `microvm`, a Kata guest on Cloud Hypervisor
with a kernel of its own (The microVM class, under Substrate, above). A claim
that says nothing is `gvisor`, and renders as every claim did before the
field: `payments`, `ledger`, `checkout` and `splunk` say nothing. `choria`, on
marina, asks for `microvm`.

The default puts the claim's pools and its agent's actors on gVisor, and not
its board. A board on the default class has no `workerSelector`, as before the
field, so it may land on any pool's workers, and on a cluster that runs
`microvm` those include the class's test pool and every `microvm-<claim>`; an
actor keeps the class of its first snapshot for good, so a board that first
snapshots there stays a microVM. That was so before the field, with fewer
pools to land on, and the render does not change it: a selector on the default
class would rename every board's template (The agent, below).

In Substrate a class is a worker pool's, and an atespace has no default one,
so it is a binding's render that reads the field. Planboard's puts the claim's
pools, the agent's actors and, off the default class, the board on the class
(The agent, below). A claim with no binding renders nothing for it, though it
is still checked.

A claim may ask only for a class each cluster it lands on runs, the cluster's
`sandboxClasses` (`clusters.cue`): marina runs `gvisor` and `microvm`,
treasury and cartography `gvisor` alone. Anything else fails `cue vet` at
`claimSandboxClasses` (`collections.cue`), binding or no binding, with the
claim, the class and the cluster in the message:

```
claimSandboxClasses.treasury."my-project": conflicting values "claim my-project asks for sandbox class microvm, which cluster treasury does not run: its sandboxClasses are gvisor (clusters.cue)" and "my-project"
```

It fails `holos render platform` too, and not only the claim's own
`project-<name>`: every `project-*` on that cluster fails with the same
message, so one claim holds back the whole cluster's render, as a person's
conflict does. A binding's `product-planboard-<name>` fails with it as well,
also when rendered alone with `--selector component=product-planboard-<name>`,
which would otherwise write a `microvm-<name>` pool into a cluster with no
nodes for it.

`holos/rendertest`'s `TestClaimSandboxClass` puts such a claim and a binding
of it on treasury, in a copy of the module, and expects that failure from
`cue vet` and from both components' renders (Render, below).

Not covered: changing the class of a claim whose actors have snapshots. An
actor keeps the class of its first snapshot for good, so a new template and a
pool of the new class do not move it. The board's actor, and each agent
session's that has a snapshot, have to be deleted and made again, losing their
durable data, and nothing here does it. For the board, a platform operator
deletes the actor (`kubectl ate delete actor planboard -a <claim>`) and the
hook makes it again at the next sync of `product-planboard-<claim>` (The
board as an actor, below).

### Editors and viewers

`editors` and `viewers` name the rest of a project's members. They are written
as `owners` is, keyed by email in lower case, with the same username and the
same refusals (Adding a project, above). Either may be left out, unlike
`owners`, and one person may be in several:

```cue
projects: "my-project": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "treasury"
	owners: "alice@bank.internal": _
	editors: "carol@bank.internal": _
	viewers: "morgan@bank.internal": _
}
```

A role with anyone in it renders a `GroupMembership` `<name>-roles-<role>`
and a line in the `ConfigMap` `project`. A member who has no user yet, being
neither one of the platform's people nor in the people collection on this
cluster by their own selector, also renders a `User` in `<name>`, `adopt:
true` and `deletionPolicy: Orphan` as an owner's is, one however many roles
they are in, with their name and generated password as an owner's (Adding a
project, above). A member who has a user is adopted, and
renders no `User`. A claim that names neither role renders what it did without
them, and the role's `Group` and Quay team are there either way. Naming someone
changes only the claim's own files:

```sh
git status deploy/
  # new: components/project-<name>/groupmembership-<name>-roles-viewer.yaml,
  #      and user-<username>.yaml for a member with no user, and for a
  #      member new to the cluster their Password and ExternalSecret in
  #      components/keycloak-realm/
  # changed: projects/<name>/configmap-project.yaml, and the ReferenceGrant
  #      project-<name> for a member with a User here; for an editor, the
  #      users the impersonator may impersonate: the claim's own
  #      clusterrole-seabank-authenticator-impersonator-project-<name>.yaml,
  #      and, on a cluster without groupGrantsOnly, the shared ClusterRole
  #      seabank-authenticator-impersonator in components/seabank-authenticator/
  # not the RoleBinding <name>-editors or the allowlist's groups, which
  #      every claim renders whether or not it names an editor
```

A member's username takes part in `Projects.people`, as an owner's does, so it
is also reserved: no project on the cluster may take it as a name, since they
can log in to Quay, whose users and organizations share a namespace.

**What they get** is the role's team in the project's Quay organization, what
a product bound to the claim opens to them (The board as an actor, below), and,
for an editor, `edit` in the project's namespace (Editors in Kubernetes,
below). A viewer gets nothing else. A member joins it at their next web login to Quay, since a team
follows the groups claim at each such login, not before. `docker login` with a
saved credential does not count. Each team has a role and a default permission,
which are different grants:

- `projecteditors` has the role `creator`, so an editor may create repositories
  in the organization, by the API or by pushing to a new name, and the default
  permission `write`.
- `projectviewers` has the role `member`, which reads nothing by itself. Its
  default permission `read` is what lets a viewer read.

A default permission is a row Quay writes on a repository when it is created, so
a repository that existed before the organization's teams did has none, and a
repository's admin can remove one.

An editor who creates a repository is also its **admin**, whatever `write` says:
Quay gives the creator an admin permission on the repository, on top of the
defaults. They may delete it, make it public or take the viewers' read off it.
Owners who want write and nothing more create the repositories themselves and
have editors push to those.

**Editors in Kubernetes.** The `RoleBinding` `<name>-editors` binds the
editor group, `/projects/<name>/roles/editor`, to the built-in `ClusterRole`
`edit` in `<name>` and nowhere else (`view` where the claim's `ownerAccess` is
`view`, below), and the editors' usernames and the group
join holos-authenticator's allowlist as the owners' do (`#ProjectBoundRoles`,
`#ProjectBoundGroupClaims` and `#ProjectBoundMembers`, in `collections.cue`;
on a cluster that pins `holosAuthenticator.groupGrantsOnly`, the claim's own
`GroupGrant` and impersonator `ClusterRole`, holos-authenticator, above). So
an editor signs in to `kubectl` through `k8s.$domain` as an owner does
(Logging in with kubectl, above), and in `<name>` may:

- create, change and delete the namespace's workloads, `Deployment`s,
  `StatefulSet`s, `Job`s and their pods, `Service`s, `ConfigMap`s, `Secret`s,
  `ServiceAccount`s, `PersistentVolumeClaim`s, `NetworkPolicy`s and
  `PodDisruptionBudget`s, and `exec` into, attach to and port-forward to its
  pods;
- read every `Secret` there, impersonate any `ServiceAccount` there, mint its
  token and run a pod as it. So an editor can act as each of the namespace's
  ServiceAccounts as an owner can. So editors are, in effect, owners of the
  claim's atespace, since they act as `ate-client`, which owns it (Projects,
  above), and the shim admits the editor group to its actors; and, on a claim
  that opts in to the Machines API, they deploy its app, since they act as
  `machines-api-app`, whose token deploys it (A claim opts in to the Machines
  API, below). On a claim that opts in to Temporal it also reads the
  workers' client secret and token, and can rewrite the `SecretStore`,
  `Webhook` and `ExternalSecret`s that refresh them, all confined to `<name>`
  (A claim opts in to Temporal, below). It can change the claim's route's
  sign-in proxy and a bound product's pods in `<name>` until their
  `Application` self-heals;
- write the namespaced kinds that `edit` aggregates on the garage:
  cert-manager's `Certificate`, `CertificateRequest` and `Issuer`, External
  Secrets' `ExternalSecret`, `SecretStore`, `PushSecret` and its generators,
  such as `Password` and `Webhook`. A `SecretStore` or `PushSecret` can send
  the namespace's Secrets elsewhere, which an editor could read anyway, and
  no cluster has a `ClusterSecretStore` or `ClusterGenerator` a namespaced
  object could name. KRO's `edit` role names only the cluster-scoped
  `ResourceGraphDefinition`, which a `RoleBinding` does not grant.

`edit` does not reach the namespace's RBAC, its `ResourceQuota` and
`LimitRange`, the `Namespace` itself, holos-controller's, Quay's, Substrate's,
Istio's, the Gateway API's or Argo CD's kinds, or the Machines API's
`Release` and `Machine`. Where a binding gives `admin` Istio's
`AuthorizationPolicy` and `RequestAuthentication`, `edit` does not get them
(Istio, above). The editors' role follows the claim's `ownerAccess`, so an
editor never holds more than an owner (`#ProjectRoleAccess`, in
`collections.cue`): `edit` where the owners hold `admin` or `edit`, and
`view` where they hold `view`, which reads the namespace and its pods, and no
`Secret`, and runs nothing as its ServiceAccounts. On a claim whose
`ownerAccess` is `edit` the two roles are the same in Kubernetes.

**What they do not get:**

- **Kubernetes, for a viewer.** No `RoleBinding` names the viewer group, and
  neither the viewers' usernames nor their group join
  `PlatformAuthenticator.users` or `.groups` (`#ProjectBoundRoles`, in
  `collections.cue`, is owner and editor alone). So `kubectl` through
  `k8s.$domain` is refused with 403, as for a person nobody has named. Someone
  who owns or edits another project on the cluster is on the allowlist for
  that, and this project's viewer group is dropped from what is forwarded, so
  they have nothing in `<name>`. A change that binds the viewer group adds it
  to `#ProjectBoundRoles` too.
- **Kubernetes, for an editor, beyond `<name>`.** Nothing binds the editor
  group outside the namespace, and `edit` grants nothing cluster-scoped.
- **Argo CD.** `policy.csv` names `/platform/owners` alone, `policy.default` is
  empty, and the project's `AppProject` has one role at most, on a bound claim,
  whose group is the owner group (Owners in Argo CD, above), so they see
  nothing there.
- **Substrate, for a viewer.** The atespace's `AuthorizationPolicy` admits the
  owner and editor groups and `/platform/owners`, and its access policy binds
  `<name>/ate-client` alone. An editor is in it as an owner is: their `edit`
  runs pods as `ate-client`, which owns the atespace, so the shim admits the
  editor group to its actors too.

A member is still a realm user, so they reach the two places that admit any
realm user (People, below). The role neither gives them that nor takes it away.

**Removing someone** is taking their email out of the map, and the merge is
enough for Keycloak. holos-controller records whom it added to the group in
the `GroupMembership`'s `status.managedMembers`, and removes those and no one
else:

- An email gone from a `GroupMembership` that stays is taken out of the group
  when its `Application` syncs.
- An emptied map stops rendering the `GroupMembership`, and Argo CD prunes it.
  The kind's finalizer takes everyone it added out of the group, since the
  `deletionPolicy` is unset, which means `Delete`. The `Group` stays.
- Someone added to the group by hand in Keycloak and named by no claim is left
  alone in both cases, and appears in no file here. Naming them takes them over:
  from then on they are the controller's, and leaving the map removes them.
- Someone named in the map and taken out of the group by hand comes back at the
  controller's next pass, within the hour: the map is what decides.

Four things outlast the removal:

- **Their Quay team.** Quay cannot list an OIDC group's members, so it has
  nothing to resync from (`FEATURE_TEAM_SYNCING`, `components/quay.cue`): a
  removed member stays in the team, and keeps what it may read or write, until
  their next web login to Quay, however long that is. A saved `docker login`
  credential never triggers it, and neither can anyone once the realm's user is
  deleted. Quay's API refuses to take a person out of a synced team by hand.
- **Their admin on what they created.** Leaving the team removes only the team
  membership. An editor's admin permission on a repository they created has no
  expiry and is not synced from anything, so a Quay admin removes it from each
  repository, and checks those repositories' visibility and permissions.
- **Their token.** A token keeps its groups until it expires, so a removed
  editor keeps their role in `<name>` through `kubectl` until the ID token
  kubelogin holds expires, as a removed owner keeps `admin`. Nothing reads the
  viewer group from a token but Quay, at a login, and a login mints a new
  one.
- **Their user.** A `User` the claim made goes with the member, and `Orphan`
  leaves the realm's user and password. They can still log in, to what any realm
  user reaches, until the user is deleted in Keycloak's admin console.

### A claim's quota

Every claim's namespace has a `ResourceQuota` and a `LimitRange`, which the
claim's platform `Application`, `project-<name>`, renders and its owners,
`admin` there, may read and not change: neither kind is on a claim's list
(A claim's own manifests, above), and the `admin` `ClusterRole` reads both and
writes neither. Machines and a claim's actors run on a worker pool in
`ate-workers`, not in the claim's namespace, so the quota bounds what runs
there: the claim's own manifests, its route's sign-in proxy, a bound
product's pods, such as Planboard's waypoint and proxy, and what an owner runs
with `kubectl`.

The figures are the cluster's, `claimQuota` in `#Cluster` (`clusters.cue`),
keyed as the quota's `spec.hard` is:

| Figure | The garage's default | Its cap | tidepool's default | Its cap |
| --- | --- | --- | --- | --- |
| `requests.cpu` | 2 | 4 | 1 | 2 |
| `requests.memory` | 4Gi | 8Gi | 256Mi | 512Mi |
| `limits.memory` | 8Gi | 16Gi | 1Gi | 1536Mi |
| `pods` | 20 | 50 | 10 | 20 |

marina raises its cap on `requests.memory` to 16Gi and on `limits.memory` to
24Gi for the claim `tax-assistant`, in whose namespace a Coder workspace runs
([docs/coder.md](../docs/coder.md)). The cap is the cluster's, so every claim
on marina may now ask for that much; only `tax-assistant` does.

A claim asks for other figures with `quota`, any of the four, and gets the
default for the rest:

```cue
projects: "my-project": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "treasury"
	owners: "alice@bank.internal": _
	quota: {"limits.memory": "12Gi", pods: 30}
}
```

A figure above the cap of a cluster the claim lands on fails `cue vet` and the
render, with the claim, the figure, the cluster and whom to ask
(`claimQuotas`, `collections.cue`):

```
claimQuotas.treasury.my-project: conflicting values "claim my-project asks
for limits.memory 64Gi, above the 16Gi cluster treasury allows a claim
(claimQuota.max, clusters.cue): ask the owners of site garage,
jeff@bank.internal, to raise it" and "my-project"
```

So does a claim whose figures, its own with the default for the rest, would
allow more memory requested than limited, such as `"requests.memory": "8Gi"`
with `"limits.memory": "6Gi"`: a container's request is never above its
limit, so no pod could use the difference.

The `LimitRange` syncs in an earlier wave than the `ResourceQuota`, and both
after the namespace and before everything else `project-<name>` renders, so
no pod is admitted under the quota without the defaults.

The quota's name is what Kubernetes' refusal names, so it says whose quota it
is and whom to ask: `platform-quota-ask-site-owners`, the same whether or not
the claim asks for figures. Its annotation `holos.run/description` says
whether the figures are the platform's default or asked for in
`projects/<name>.cue`, and `holos.run/ask` names the cap and the site's
owners. A pod that would take the
namespace past it is refused at creation, and its Deployment's `ReplicaSet`
reports it:

```
pods "web-6cb9965649-x2v9k" is forbidden: exceeded quota:
platform-quota-ask-site-owners, requested: limits.memory=1Gi,
used: limits.memory=7680Mi, limited: limits.memory=8Gi
```

A quota on `requests.cpu`, `requests.memory` and `limits.memory` refuses a pod
whose containers do not state each, so the `LimitRange` `platform-default`
gives a container that states none the cluster's
`claimQuota.containerDefaults`: on the garage a request of 100m and 128Mi and
a memory limit of 512Mi, on tidepool 10m, 32Mi and 256Mi. It sets no CPU
limit. A container that states a memory request and no limit gets the default
limit, and one whose request is above it is refused, so state both. A
`LimitRange` acts at admission, so a pod running before it keeps its
resources until it is made again.

tidepool's figures are the gVisor spike's budget for a newcomer's first claim:
256 MiB requested, 128 MiB for a waypoint's request and 128 MiB for its other
pods, which `TestTidepoolWorkerMemoryRequests` allows for beside the platform
on the one worker. Its limit lets the claim's pods use four times that, and
its cap, 1536 MiB, is about what the 7 GiB worker has left once the platform
runs, so a claim cannot take the platform's memory. A waypoint does not fit
under either: istiod limits one to 1 GiB, so a bound product's waypoint and
proxy come to 1152 MiB of limits, and 2176 MiB while the waypoint rolls. No
product can be bound on tidepool today (Planboard's images are in Quay); one
that brings a waypoint takes tidepool's `max` `limits.memory` raised to
`2304Mi` or more and the claim asking for it, which lets the claim use more
than the worker has spare and leaves the platform to the kubelet's eviction
of the claim's pods, or a lower waypoint limit in istiod's values.

`holos/rendertest`'s `TestClaimPodsFitQuota` adds up, for every claim on every
cluster, what the render runs in its namespace, at the `LimitRange`'s defaults
where a container states none, with one surge pod for a rollout, and fails
when it is above the claim's quota; `TestClaimQuota` checks the cap.

### A claim opts in to the Machines API

A claim opts in to machines-api with one field, and its app is the claim, by
its name:

```cue
projects: "hello-app": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal": _
	machinesAPI: true
}
```

`hello-app` is the sample, for holos-run/machines-api's `examples/hello-app`.
Each Machine is an actor in the claim's atespace, on Substrate, the one
runtime a claim can name (A claim's runtime, above). A claim that opts in
needs `ownerAccess: admin`, the default, and each cluster it lands on must
take `substrate`, `substrate-shim` and `machines-api` and run Quay, which only
marina does. Anything else fails `cue vet` at `claimMachinesAPI`
(`collections.cue`), and the claim's render, with the claim and what is wrong
in the message:

```
claimMachinesAPI.treasury."my-project": conflicting values "claim my-project opts in to the Machines API, which needs ownerAccess admin and Substrate, the shim, machines-api and Quay on each of its clusters: cluster treasury does not take machines-api (clusters.cue, projects/)" and "my-project"
```

For a claim that opts in, `project-<name>` also renders:

- **The deploy account.** ServiceAccount `machines-api-app` in the claim's
  namespace, the one account the server takes a token for, and a Role and
  RoleBinding `machines-api-token` that let the owner group `create` its
  `serviceaccounts/token`. Editors can mint it too, through `edit`, which
  creates any ServiceAccount's token in the namespace and runs pods as any of
  them (Editors and viewers, above); viewers are bound to nothing in
  Kubernetes, so they cannot.
- **The app's Secret.** `machines-api-secrets`, type `Opaque`, with no data,
  so it exists before the server writes to it. machines-api writes the data;
  the claim's Application ignores `/data` and `/stringData` on it, with
  `RespectIgnoreDifferences=true` (`#ProjectRegistrations`,
  `collections.cue`), and server-side apply, with no data in the manifest,
  leaves the server's fields alone. `Prune=false,Delete=false`, so opting out
  or removing the claim leaves the app's secrets, to be deleted by hand.
- **Substrate access.** The server's ServiceAccount,
  `system:serviceaccount:machines-api:machines-api`, as `editor` in the
  atespace's access policy, beside the claim's `ate-client` as owner. On a
  cluster that takes machines-api the atespace Job reads the policy. It
  replaces it with the rendered one, with the uid and version the API
  returned, when the claim opts in and the policy does not have the server as
  `editor`, or the claim does not and the policy names the server in any
  binding. A policy that already agrees is left alone, so opting in replaces
  what an owner added to the policy through the API, and opting out removes
  the server again. On other clusters the Job is as before.
- **Kubernetes access.** Role and RoleBinding `machines-api` for the server in
  the claim's namespace: `Release` and `Machine` of `machines.holos.run` and
  their status, which the server's repository ships as CRDs, and `get`,
  `update` and `patch` of `machines-api-secrets` by name. No `create` of
  Secrets: a create cannot be confined to a name or a type, so with one the
  server could make that Secret a `kubernetes.io/service-account-token` for
  `ate-client` and read back a token that owns the atespace. A Secret's type
  is immutable, so `update` cannot do that to the rendered one.
- **A repository.** A public Quay `Repository` named for the app in the
  claim's organization, `<registry>/<name>/<name>`, since atelet pulls
  anonymously and a repository a push makes is private. `Orphan`, as the
  organization is.
- **A push robot**, where the cluster's pins set
  `machinesAPI.registryFront`. The claim's `Organization` declares
  `spec.robot`: `machines_api`, role `write`, its Secret `robot-<name>` in
  namespace `machines-api`. holos-controller makes the robot
  `<name>+machines_api` in Quay, grants it write on every repository of the
  organization, and writes its credential there as
  `kubernetes.io/dockerconfigjson` with the keys `registry`, `username` and
  `token`. It writes only because the claim also renders ReferenceGrant
  `robot-<name>` in `machines-api`, from `Organization` in the claim's
  namespace to that one Secret: one grant for each claim, so no claim's
  Organization can write another's Secret. Removing the claim withdraws the
  grant, and the controller deletes the Secret and regenerates the token.
- **No routes of its own.** The claim's AppProject refuses the Gateway API
  group and Istio's networking group, as a bound claim's does, and `Release`
  and `Machine`, so an owner can neither route a path of the server's host or
  of an app's name to their own workload nor write the server's objects.
- **Where the service is.** The claim's ConfigMap `project`, in its
  namespace, gains `machinesAPIURL` (`https://machines-api.<ingress
  domain>`), `machinesAPIOrganization` (the cluster's name, the slug of the
  server's one organization, as `MACHINES_API_ORGANIZATION` sets it),
  `machinesAPIAudience` (`machines-api`) and `machinesAPIServiceAccount`
  (`machines-api-app`). `kubectl machines token <app>` and `kubectl machines
  env <app>` read them, so an owner, who is admin in the namespace, types the
  app's name and nothing else. Nothing in it is secret.

A change to the Job alone is no difference to Argo CD, but opting in or out
also adds or removes the objects above, so the claim's Application syncs and
the Job runs. `holos/rendertest`'s `TestClaimMachinesAPIRender` checks every
claim in the committed tree has all of these or none, that the sample has
them, that only an opted-in claim's Application ignores the Secret's data,
and that only an opted-in claim's ConfigMap `project` names the service.
`TestClaimMachinesAPI` puts opted-in claims on treasury, on tidepool and with
`ownerAccess: edit`, in a copy of the module, and expects the failure above
(Render, below).

### A claim opts in to Temporal

A claim opts in to Temporal (Temporal, above) with one field:

```cue
projects: "my-project": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "jeff@bank.internal": _
	temporal: true
}
```

No claim may be named `temporal-system`, on any cluster: Temporal reads a
permission on that namespace as a role over the whole server
(`Projects.reserved`, `components/project.cue`). Each cluster it lands on
must take `temporal`, which only shipyard does, and
its name must be at most 46 characters, so that the namespace Job's
container, `create-<name>-namespace`, fits a container name's 63. Anything
else fails `cue vet` at `claimTemporal` (`collections.cue`), and the claim's
render, with the claim and what is wrong in the message:

```
claimTemporal.treasury."my-project": conflicting values "claim my-project opts in to Temporal, which needs temporal on each of its clusters and a name of at most 46 characters: cluster treasury does not take temporal (clusters.cue, projects/)" and "my-project"
```

The temporal component makes the Temporal namespace `<name>` (Temporal,
above, A claim's namespace), and `project-<name>` renders the rest, in the
claim's namespace, from `Temporal.#Claim` (`components/temporal.cue`):

- **The roles.** A `GroupAttribute` on each role group, the key
  `temporal-permissions`: `<name>:admin` on `/projects/<name>/roles/owner`,
  `<name>:write` on `editor` and `<name>:read` on `viewer`, named
  `<name>-temporal-<role>`. The `temporal` and `temporal-ui` clients
  aggregate the attribute of every group a person is in into the access
  token's `permissions` claim, so a member signs in to the UI and the CLI as
  before and sees the claim's namespace. Every claim's `ReferenceGrant`
  `project-<name>` in `keycloak` lets `GroupAttribute` name the Instance,
  opted in or not, so a claim that opts out keeps the grant while the
  controller's finalizer takes its values out of the realm. A token minted
  before the sync lacks the role: log in again.
- **The workers' identity.** The confidential `Client`
  `temporal-worker-<name>`, a client ID no other client's prefix can take
  (`project-`, `planboard-`, `machines-api-`),
  with a service account (`serviceAccounts: true`), no standard flow, full
  scope off, the audience `temporal`, the same `permissions` mapper, and an
  access token lifespan of 15 minutes (`accessTokenLifespan`, which
  holos-controller 0.29.0's Client has). The controller delivers its secret
  to the Secret `temporal-worker-<name>-oidc`, key `client-secret`, beside it. The
  `Group` `/projects/<name>/temporal/workers`, with a `GroupAttribute` each
  for `<name>:worker` and `<name>:write`, and the `GroupMembership`
  `<name>-temporal-workers`, whose one `serviceAccountMembers` entry is the
  client. One client a claim: every worker of the claim is the same
  identity to Temporal.
- **The token.** External Secrets' `Webhook` generator
  `<name>-temporal-token` POSTs the client credentials grant to the realm's
  token endpoint, `https://keycloak.$domain/realms/default/protocol/openid-connect/token`,
  through the ingress gateway, trusting the private root from the
  `private-ca` ConfigMap in the namespace (`caProvider`). The ExternalSecret
  `<name>-temporal-token` runs it every 5 minutes and keeps the answer's
  `access_token` alone in the Secret `<name>-temporal-token`, key `token`:
  a worker that reads the Secret again holds a token with at least 10
  minutes to live. The same Secret holds the private root under `ca.crt`,
  which the ExternalSecret's template copies from the `private-ca`
  ConfigMap with every refresh (`templateFrom`): a `Connection` takes its CA
  from a Secret's `ca.crt` alone (`tls.caCertSecretRef`). The first token may come before the GroupMembership and
  the GroupAttributes have reconciled, with an empty `permissions` claim,
  which the frontend refuses; the next refresh, within 5 minutes, heals it. The generator reads only a Secret labelled
  `external-secrets.io/type: webhook`, and the controller delivers the
  client's secret with no label, so a `SecretStore` `temporal-worker` of
  the kubernetes provider (`#ScopedSecretStore`, `components/secret-store.cue`),
  whose Role may get `temporal-worker-<name>-oidc` in the namespace and nothing else,
  copies it into `temporal-worker-<name>-webhook` with the label, through the
  ExternalSecret of that name.
- **Where the server is.** The ConfigMap `temporal`: `namespace`, the
  frontend's public `address`, `temporal-grpc.$domain:443`, the `ui` link,
  `https://temporal.$domain/namespaces/<name>/workflows`, `connection`,
  `temporal`, the name of the temporal-worker-controller `Connection` in the
  namespace, `audience`, `tokenSecret` and `tokenKey`, and
  `caConfigMap` and `caKey`, `private-ca` and `ca.crt`: the private root is
  made in the cluster, so the ConfigMap names trust-manager's, which every
  namespace has, and does not copy it. Nothing in it is secret.

- **The Connection**, on a cluster that takes `temporal-worker-controller`
  (Temporal's worker controller, above): `temporal`, the name in the
  ConfigMap, with `hostPort` the frontend's public address,
  `apiKeySecretRef` the token Secret's `token`, and `tls.caCertSecretRef`
  the same Secret, for its `ca.crt`. The claim's people read it and cannot
  write it; a `WorkerDeployment` names it with
  `workerOptions.connectionRef.name: temporal` and
  `workerOptions.temporalNamespace: <name>`.

Opting out, or removing the claim, on a cluster with the worker controller:
delete the claim's `WorkerDeployment`s first, and wait until they are gone,
while the controller, the token and Temporal are still there. The
controller's finalizer, `temporal.io/delete-protection`, holds each
`WorkerDeployment` and the `Connection` until it has cleaned up in Temporal
with the claim's token (Temporal's worker controller, above); removed after
the token, they, and the namespace, stay `Terminating`.

```sh
kubectl -n <name> delete workerdeployments.temporal.io --all --wait
kubectl -n <name> get workerdeployments.temporal.io,connections.temporal.io -o name
# nothing but connection.temporal.io/temporal, with no finalizer left
```

A worker under the controller. The claim's owners and editors write a
`WorkerDeployment` in the namespace with `kubectl`; the claim's own
manifests cannot hold one (`#ProjectKinds`, A claim's own manifests), since
its pod template would pass by the checks the platform makes of a
`Deployment`'s there. Into each container of each version's pods the
controller puts `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`,
`TEMPORAL_DEPLOYMENT_NAME` and `TEMPORAL_WORKER_BUILD_ID`, `TEMPORAL_TLS`
`true` and `TEMPORAL_TLS_SERVER_CA_CERT_PATH`
`/etc/temporal/tls-ca/ca.crt`, from the token Secret, which it mounts at
`/etc/temporal/tls-ca`, and `TEMPORAL_API_KEY` from the Secret's `token`
(`internal/k8s/deployments.go` at v1.15.0). The environment variable is read
once, when the pod starts, and the token lives 15 minutes, so a worker does
not use it: it reads `/etc/temporal/tls-ca/token`, which the kubelet keeps
current, again for every call, such as with the Go SDK's
`client.NewAPIKeyDynamicCredentials`. The worker must call itself by its deployment name and build
ID, with versioning on, as the controller's guide says. Its pods count
against the claim's quota (A claim's quota, above).

The claim's owners, admin in the namespace, can read the client's secret,
its copy and the token, which reach the claim's namespace in Temporal and
nothing more. A worker dials the address with TLS, trusting `ca.crt`, and
sends the token as `Authorization: Bearer` (the CLI's `--api-key`); the
frontend's 7233 admits any source, the gateway reaches it, and nothing
restricts a claim namespace's egress, so no policy is added. The internal
frontend's 7236 stays closed to the claim's pods.

```sh
kubectl -n <name> get groupattribute,client,group,groupmembership,externalsecret,webhook.generators.external-secrets.io,configmap/temporal
kubectl -n <name> get connection.temporal.io temporal   # on a cluster with the worker controller
TOKEN=$(kubectl -n <name> get secret <name>-temporal-token -o jsonpath='{.data.token}' | base64 -d)
jq -R 'split(".")[1] | gsub("-";"+") | gsub("_";"/") | @base64d | fromjson
  | {aud, permissions, exp}' <<<"$TOKEN"
# {"aud": "temporal", "permissions": ["<name>:worker", "<name>:write"], ...}
temporal workflow list --namespace <name> --address temporal-grpc.$domain:443 \
  --tls --tls-ca-path "$root_ca" --api-key "$TOKEN"
```

`holos/rendertest`'s `TestClaimTemporalRender` checks every claim in the
committed tree has all of these or none, and that the namespace Job makes
exactly the opted-in claims' namespaces, or that there is no Job.
`TestClaimTemporal` renders a claim that opts in, and one that does not, on
shipyard, where the one that opts in also has its `Connection`, and expects the failure above on treasury and for a name of 47
characters, in a copy of the module (Render, below).

### Checking a project

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n argocd get application project-my-project my-project   # Synced Healthy
kubectl -n my-project get groups.keycloak.holos.run,users.keycloak.holos.run,groupmemberships.keycloak.holos.run,organizations.quay.holos.run
    # every READY True
grep -r /projects/my-project/roles/owner deploy/   # the RoleBinding, the Backend, the impersonator, the Organization, the ConfigMap, and with the atespace the AuthorizationPolicy
kubectl -n argocd get application project-my-project -o jsonpath='{.status.operationState.phase}'   # Succeeded
kubectl -n ate-system get job atespace-my-project -o jsonpath='{.status.conditions[*].type}'         # Complete, not Failed
kubectl -n ate-system logs job/atespace-my-project   # CreateAtespace and CreateAtespaceAccessPolicy: created, or already exists
kubectl -n ate-system get atespace my-project       # READY True, where the controller's pin gate is on
kubectl get certificaterequestpolicy project-my-project        # READY True
kubectl -n substrate-shim get listenerset project-my-project   # ACCEPTED, PROGRAMMED True
kubectl -n substrate-shim get certificate my-project-wildcard  # READY True
kubectl ate get access-policy -a my-project        # owner user:system:serviceaccount:my-project:ate-client
kubectl -n my-project describe resourcequota,limitrange   # Used against Hard, and the container defaults
```

The lines from `ate-system` on are for a cluster with the atespace (Substrate,
above).

Read the first two lines, not the `Application`'s status: a hook is outside an
`Application`'s health and comparison. A failed Job fails the sync, Argo CD
retries it ten times, each with a new Job, and stops. The `Application` then
reads `Synced` and `Healthy` with `operationState.phase` `Failed`, the root's
health check passes it, and no automated sync runs the Job again, so the
atespace is missing with nothing saying so. A sync by hand runs it again, once
what failed it is fixed:

```sh
argocd app sync project-my-project
```

If `access-policy` shows another policy, or none, the atespace was there before
the claim (Projects, above), and is the operator's to fix with `kubectl ate`.

#### The Atespace beside the hook Job

Where the cluster pins holos-controller 0.25.0 or later and its claims get an
atespace (`PlatformController.atespaces`, `components/keycloak.cue`), each claim
also renders an `Atespace` named for it in `ate-system`, which the platform
controller reconciles: it creates the atespace or adopts the one the Job made,
and adds any owner or editor binding the claim names that is missing, leaving
whatever an owner added. The Job still runs beside it on every sync, and the
two agree on the policy, until `holosController.atespacesOnly: true` in the
cluster's pins, in a change of its own once every claim's `Atespace` is
Ready, takes the Job out of every claim's render (marina, from 2026-11-30).
From then on the lines above for the Job do not apply. Argo CD neither
compares nor prunes a finished hook Job, so the last `atespace-<name>` of each
claim stays in `ate-system`; delete them by hand once the change has synced:

```sh
# atespace-<name> alone: a product's hook, such as planboard-<claim>, has the same labels and stays.
kubectl -n ate-system get jobs -o name | grep '^job.batch/atespace-' | xargs -r kubectl -n ate-system delete
```

Without the Job nothing takes machines-api's `editor` binding out of the
policy of a claim that opts out of the Machines API after opting in: the
controller adds a binding that is missing and leaves the rest, so that is
`kubectl ate`'s, by hand. Unlike the Job, a failing `Atespace` shows:
Argo CD reads its `Ready` condition (`components/argocd`), so the claim's
`Application` turns `Degraded`, and the condition's message says why:

```sh
kubectl -n ate-system get atespace my-project -o jsonpath='{.status.conditions[?(@.type=="Ready")].message}'
kubectl -n seabank-controller logs deploy/seabank-controller-manager | grep -i atespace
```

`CredentialsNotFound` is the controller's token for the `ate-client` ksa
(the Role `seabank-controller-ate-client-token` in `ate-system`);
`SubstrateError` is a call to the API, which the `atespace-setup`
NetworkPolicy must admit, each bounded to 30 seconds.

Each `Atespace` carries the finalizer
`atespace.substrate.holos.run/finalizer`, which the controller removes when
the object is deleted, after its `deletionPolicy`. A claim's is `Orphan`, so
removing the finalizer deletes nothing in Substrate. If the controller is not
running its reconciler, because the pin was rolled back below 0.25.0 or the
`--atespace-namespace` flag is gone, a deleted `Atespace` stays
`Terminating`, and so does the sync that pruned it. Remove the finalizer by
hand:

```sh
kubectl -n ate-system patch atespace my-project --type=merge -p '{"metadata":{"finalizers":null}}'
```

Rolling the pin back below 0.25.0 also stops rendering the CRD, the
`Atespace` objects, the manager's flags and trust bundle, the Role and the
NetworkPolicy peer. Argo CD prunes the `Atespace` objects, which wait on
their finalizer as above, and leaves the CRD (`Prune=false`, as every
holos-controller CRD), which `kubectl delete crd
atespaces.substrate.holos.run` removes once no `Atespace` is left. The Job
still makes and keeps each atespace, so nothing is lost.

### An actor in a project's atespace

A platform operator puts an actor in a project's atespace with `kubectl ate`,
as in the demo atespace (Substrate, above). The claim's owners and editors can
reach the actor, but not the API from a laptop, since `kubectl ate`
port-forwards in `ate-system`; a pod in the project's namespace can use the
API as `<project>/ate-client`, whose token an owner or an editor may mint.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
project=my-project a=echo
image=quay.$domain/demo/echo@sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44
kubectl ate create actor-template -f - <<EOF
metadata: {atespace: $project, name: $a}
workerSelector:
  matchLabels: {kagent.dev/worker-pool-name: gvisor}
containers:
- name: whoami
  image: $image
  env: [{name: WHOAMI_NAME, value: $a}]
  wakeupProbe: {httpGet: {path: /health, port: 80}}
resources:
  limits: {cpuMillicores: 250, memoryBytes: 134217728}
EOF
kubectl ate get actor-templates -a $project   # a GOLDEN TAG, within a minute
kubectl ate create actor $a -a $project --template $a
```

The template selects the gVisor pool, so the actor runs on `ate-workers/gvisor`, which
`kubectl ate get actors -a $project` shows once it is awake. Then, with an ID
token (Reaching an actor, above), an owner or editor of the project or a
member of `/platform/owners` gets `Name: echo`, and anyone else 403:

```sh
curl -H "Authorization: Bearer $TOKEN" https://$a.$project.ate.$domain/
```

The project's own ServiceAccount can do the same in its atespace and is
denied everywhere else:

```sh
kubectl -n $project create token ate-client --audience=api.ate-system.svc --duration=1h > project.token
kubectl ate --token-file project.token get actors -a $project   # the actor
kubectl ate --token-file project.token get actors -a demo       # PermissionDenied
rm project.token
```

### Removing a project

Remove the claim, and in the same change remove from `people/` each of its
members whom no other claim names and who has no `clusterSelector`: such a
person is on no cluster once the claim goes, and `cue vet` refuses them
(`personClusters`, `collections.cue`), with their email in the error.

Removing the claim and rendering removes its files, and the root prunes
`project-<name>`'s `Application`; but no `Application` has the resources
finalizer (Argo CD, above), so everything it made stays. Narrowing a selector
is the same on the cluster it stops selecting. Remove it by hand, in this
order, after the merge, on each cluster it left. Everything down to
`approver-policy:project-<name>` is the atespace, so a cluster without one
(Substrate, above) starts at the `Application`:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# Where the claim had an Atespace (The Atespace beside the hook Job, above),
# delete it first, or the controller makes the atespace again. Its
# deletionPolicy is Orphan, so this deletes nothing in Substrate. Admission
# policy app-atespaces lets only Argo CD and KRO delete it, cluster admin
# included, so delete it as Argo CD's controller.
kubectl -n ate-system delete atespace <name> --ignore-not-found \
  --as=system:serviceaccount:argocd:argocd-application-controller
# The actors, templates and tags first: Substrate refuses to delete an atespace
# that holds any. A tag blocks it like the rest (tags_atespace_fk, RESTRICT).
kubectl ate get actors -a <name>
kubectl ate suspend actor <actor> -a <name> --mode sync
kubectl ate delete actor <actor> -a <name>
kubectl ate get actor-templates -a <name>
kubectl ate delete actor-template <template> -a <name>
kubectl ate get tags -a <name>
kubectl ate delete tag <tag> -a <name>
kubectl ate delete atespace <name>     # its access policy goes with it
kubectl -n ate-system delete httproute ate-<name>
kubectl -n ate-system delete job atespace-<name>
kubectl -n substrate-shim delete listenerset,authorizationpolicy project-<name>
kubectl -n substrate-shim delete certificate <name>-wildcard
kubectl -n substrate-shim delete secret <name>-wildcard-tls
kubectl delete certificaterequestpolicy project-<name> ingress-project-<name> --ignore-not-found
kubectl delete clusterrolebinding,clusterrole --ignore-not-found \
  approver-policy:project-<name> approver-policy:ingress-project-<name> \
  seabank-authenticator-impersonator-project-<name>
kubectl -n argocd delete application <name>
kubectl -n argocd delete appproject <name>
kubectl delete namespace <name>        # wait: the controller's finalizers delete the groups and the memberships
kubectl -n keycloak delete referencegrant.security.holos.run project-<name>
```

A member who left the cluster with the claim keeps their Keycloak user: the
namespace's `User` does not delete it. Their password stays
too (Generated secrets, above). Delete both when the person should go,
`<user>` being the person's name and `<email>` their email, with the master
admin's token `t` (The realm, above):

```sh
kubectl -n keycloak delete externalsecret,password.generators.external-secrets.io,secret seabank-user-<user>
id=$(curl -s --cacert root.pem -H "Authorization: Bearer $t" --get --data-urlencode "email=<email>" \
  --data exact=true https://keycloak.$domain/admin/realms/default/users | jq -r '.[0].id')
curl -s --cacert root.pem -X DELETE -H "Authorization: Bearer $t" \
  https://keycloak.$domain/admin/realms/default/users/$id -w '%{http_code}\n'   # 204
```

A claim that opted in to the Machines API, on a cluster whose machines-api
pin has turned on `MachinesAPI.claimObjects` (0.12.0), also left objects of
its own in `machines-api`, which `project-<name>` rendered there and which
stay for the same reason. Delete them too, after the `Application` and
before the namespace. Its Namespace carries `machines.holos.run/app: "true"`,
so the server counts the app until the namespace is `Terminating`; deleting
the namespace, above, is what ends that. The Client's finalizer deletes the
client in Keycloak through `machines-api-clients`, the machines-api
component's grant, which stays:

```sh
kubectl -n machines-api delete client.keycloak.holos.run machines-api-<name>
kubectl -n machines-api delete httproute,deployment,service,serviceaccount signin-<name>
kubectl -n machines-api delete authorizationpolicy,requestauthentication app-<name>
kubectl -n machines-api delete rolebinding,role machines-api-robots-<name> --ignore-not-found
# Prune=false,Delete=false (#GeneratedSecret), and the Secret is Orphan:
kubectl -n machines-api delete externalsecret,password.generators.external-secrets.io,secret signin-<name>-cookie
# holos-controller's robot Secret, with registryFront, if it is still there:
kubectl -n machines-api delete secret robot-<name> --ignore-not-found
```

Opting out without removing the claim needs only the last two lines:
`project-<name>` stays and prunes the rest, and drops the label. A render-side
fix, Argo CD deleting what a removed claim's `Application` made, is the
resources finalizer, which no `Application` has (Argo CD, above), and a larger
change than this one.

The `ReferenceGrant` goes last: without it the finalizers of the namespace's
`Group` and `GroupMembership` cannot reach the `Instance`, report
`ReferenceNotGranted` and hold the namespace in `Terminating` until the
grant is back. Three things stay, by design, and are removed in Keycloak's
admin console or Quay's API once nobody needs them:

- the parent groups `/projects/<name>` and `/projects/<name>/roles`, which
  the platform controller made and does not own, and `/projects` once no project
  is left;
- each member's user, `Orphan`, since a person may be in another project,
  and their password in `keycloak`: the `Password` generator, the
  `ExternalSecret` and the Secret `seabank-user-<user>`. keycloak-realm stops
  rendering the generator and the `ExternalSecret` once no claim on the
  cluster names the person, and leaves all three behind on purpose
  (`Prune=false,Delete=false`, Generated secrets, above), so a person who
  comes back keeps their password. They do not stall the sync:
  `IgnoreExtraneous` keeps keycloak-realm `Synced` without them, so the root
  goes on to prune `project-<name>`. Deleting them is optional. Delete them
  if the person should go: the user in the admin console, and the password
  with
  `kubectl -n keycloak delete externalsecret,password.generators.external-secrets.io,secret seabank-user-<user>`;
- the Quay organization and its images, `Orphan`, as `demo` is. Delete it
  before a claim of the same name is added again: the new `Organization`
  does not adopt, so the controller reports a `Conflict` on an
  organization it did not create, and the project's never becomes Ready.

### A claim's name and an App's

A CUE claim and an App of the Machines service (The App definition, above)
of one name render objects of the same names: the Namespace, its roles and
bindings, the Keycloak groups, the Quay organization, the Atespace, the
sign-in's objects in `machines-api`. On a cluster with the `app-definition`
component, marina, neither takes the other's.

- **An App on a claim's name.** `app-record` refuses an App named for any
  claim of the collection, whichever cluster it selects, with the reason
  `a project claim of the platform has it`. A removed claim is no longer in
  the collection, but what it made stays (Removing a project, above), and
  `kro-app-guard` refuses KRO's write to an object that exists without the
  App's `applyset.kubernetes.io/part-of` label, so the App's children cannot
  take over the claim's Namespace or anything else of the same name. From
  machines-api 0.18.0, the Machines service refuses to create an App when a
  Namespace of its name exists, whatever made it (machines-api, Apps a person
  creates, above).
- **A claim on an App's name.** Nothing in CUE knows the App, so the render
  and its tests pass. `app-argocd-guard` refuses Argo CD's write to an object
  that carries KRO's instance labels of an App, and
  `app-argocd-namespace-guard` its write of any object in an App's
  Namespace. Argo CD on marina diffs server-side, sending each object to
  the API server as a dry run when it compares, so the refusal comes while
  `project-<name>` is compared, not synced: the Application reports a
  `ComparisonError` and its sync status stays `Unknown`, it never syncs,
  and nothing is written, not even its first wave:

  ```sh
  kubectl -n argocd get application project-<name> \
    -o jsonpath='{.status.conditions[?(@.type=="ComparisonError")].message}'
  # ... ValidatingAdmissionPolicy 'app-argocd-guard' ... denied request:
  # Namespace <name> belongs to App <name>, which KRO manages; a CUE claim
  # of the same name cannot take it, and Argo CD may not update it. ...
  ```

  Rename the claim, or, if the App should go, have a platform owner delete
  it (`kubectl delete apps.machines.holos.run <name>`, as
  `/platform/owners`; plain `app` is also Argo CD's Application's short
  name); once KRO has deleted its children, the claim's next comparison
  passes and its sync makes its own.

#### A name held by a removed claim

An App whose name a removed claim held is admitted, and stays short of
`ACTIVE`: KRO's apply of its Claim's Namespace, or of another child whose
name the claim's object holds, is refused as an adoption, and the Claim, or
the MachinesAPI, reports it, while the App waits on it:

```sh
kubectl get apps.machines.holos.run <name>       # State is not ACTIVE
kubectl get claims.machines.holos.run,machinesapis.machines.holos.run <name>
kubectl get claims.machines.holos.run <name> -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.message}{"\n"}{end}'
# ... KRO may not adopt namespaces <name>: it exists and does not carry the
# applyset.kubernetes.io/part-of label of the instance that applies it ...
```

To free the name, a platform owner removes what the claim left, as Removing
a project, above, lists it, with the admin kubeconfig, after making sure the
claim is gone for good and no one needs its data:

- the Atespace, its actors, templates and tags, its route and Job, and the
  objects in `substrate-shim`; the atespace in Substrate too (`kubectl ate
  delete atespace <name>`), or the App's Atespace, which never adopts,
  reports a `Conflict` on it;
- the `Application` and `AppProject` `<name>` in `argocd`, if the root has
  not pruned them;
- the Namespace, whose deletion takes the Organization, Repository, Keycloak
  Groups and GroupMemberships, roles and bindings in it, and then the
  `ReferenceGrant` `project-<name>` in `keycloak`;
- for a claim that opted in to the Machines API, its objects in
  `machines-api`: the Client, the sign-in's route, Deployment, Service and
  ServiceAccount, its policies, the robot's Role and RoleBinding, and the
  cookie Secret with its ExternalSecret and generator;
- the Quay organization `<name>` and its images, which the claim's
  `Organization` left in Quay (`Orphan`), in Quay's API or console;
- the parent groups `/projects/<name>` and `/projects/<name>/roles` in
  Keycloak's admin console.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# What still carries the claim's name, and is not the App's:
kubectl get namespace <name> --show-labels
kubectl get clusterrole,clusterrolebinding,certificaterequestpolicy -o name | grep -e '-<name>$' -e ':project-<name>$'
kubectl -n machines-api get all,client.keycloak.holos.run,externalsecret,secret,role,rolebinding -o name | grep -e '-<name>$' -e '-<name>-' -e '/<name>$'
kubectl -n ate-system get atespace <name>
```

KRO retries, so the App becomes `ACTIVE` once nothing of its name is left.
Where only the Quay organization is left, every child is written but the
App's `Organization`, which holos-controller reports as a `Conflict` on an
organization it did not create, and the App stays short of `ACTIVE`:

```sh
kubectl -n <name> get organization.quay.holos.run <name> \
  -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
# Ready=False Conflict: ...
```

Delete the organization in Quay, and holos-controller creates the App's on its
next reconcile. The Atespace is the same: one left in Substrate is a
`Conflict` on the App's `Atespace`, until it is deleted there.

## People

Everyone who signs in to a realm as a person, but the site's owners
(`#Site.owners`, `clusters.cue`), is a small CUE file in `people/`, added in a
pull request with the manifests it renders: every owner, editor and viewer a
claim names, and anyone who needs a login and nothing more. Like the
ProjectClaim collection it is a pure CUE collection and not a CRD.
`people/people.cue` is its schema, `collections.cue` binds it into the platform
and says which people each cluster has by their own selector
(`clusterPeople`), and `keycloak-realm` and the claims render them.

A person carries their name, which every `User` for them sets, so Keycloak's
profile form never stops their first login, and on each cluster they are on
they sign in with a password generated there: a `Password` generator and an
`ExternalSecret`, `#GeneratedSecret` with `refreshPolicy: CreatedOnce`, write
the immutable `kubernetes.io/basic-auth` Secret `seabank-user-<username>` in
`keycloak`, with `username` and `password`, once per person per cluster,
whichever `User` reads it. Nothing of it is in git, `cmd/state` does not carry
it, and a rebuilt cluster generates a new one (The realm, above).

A person is on a cluster in one of two ways:

- **Named by a claim** that lands there, as any member is. The claim renders
  their `User` in its namespace, with their name and `passwordSecretRef` to
  their Secret in `keycloak`, which the claim's `ReferenceGrant` there names
  (Projects, above). This is what most people are: `alice`, `bob` and
  `carol` on treasury, `alex` on cartography, `ri-pienaar` and `sam-okafor`
  on marina. A claim may name nobody else but the site's owners, and `cue
  vet` refuses one that does (`claimMembers`, `collections.cue`).
- **By their own `clusterSelector`**, which selects clusters as a claim's
  does, for a login with no access. They render a `User` in `keycloak`, in
  `keycloak-realm`'s `Application`, `adopt: true` and `deletionPolicy:
  Orphan`, beside their Secret, so no grant. A claim on that cluster that
  names them adopts them and renders them no `User`, since theirs is the one
  in `keycloak` and a second resource would contend for it; it still puts
  them in the role's group and, as an owner or an editor, on the allowlist. `morgan` on
  cartography is one.

A person with neither, on no cluster, fails `cue vet` (`personClusters`,
`collections.cue`). On a cluster that neither selects they do not exist.

A person may name an upstream identity provider they sign in through,
`identityProvider: alias: "<alias>"`, with `userId` and `userName` at the
provider if known. Then no password is generated for them anywhere, and each
of their `User`s sets `identityProviderLink` instead of `passwordSecretRef`,
so their first login through the provider links to the user the platform
made. No provider exists in the realm yet, so nobody signs in this way: the
render is what is checked (`TestPeople`, `holos/rendertest`), and the realm's
first-broker-login flow, which has to trust the provider's email for the
link to be made, is left as the realm has it.

The collection feeds no group, no `RoleBinding` and not holos-authenticator's
allowlist, so a person with a selector and no claim can log in to their
cluster's realm and nothing grants them anything. Then:

- `kubectl` through `k8s.$domain` is refused with 403: their token is verified,
  and the impersonator may not impersonate a user off the allowlist.
- Argo CD lets them in and shows them nothing: `policy.default` is empty.
- The Substrate shim's rules admit groups, and they have none.

Two places admit any realm user, so a person reaches these without being named:

- Quay makes them an account in no organization, since team membership follows
  the groups claim and they have no group, but with a personal namespace they
  can push to, and they can create organizations (`FEATURE_USER_CREATION`).
- kagent's oauth2-proxy has `--email-domain=*` and no `allowed-groups`, and its
  controller has no authorizer for users, so a login that passes the proxy
  reaches kagent's UI and API.

The rest stays true until a claim or a group names them. As an editor or a
viewer they get the role's Quay team, and `kubectl`, Argo CD and the Substrate
shim stay closed to them, but for a bound product's own host there (Editors and
viewers, above). Giving someone in a claim a selector for the same cluster
moves their `User`: the claim's goes, and `Orphan` leaves the realm's user, and
the one in `keycloak` adopts them, which sets their password from their Secret
again, so a password they changed in Keycloak is replaced by the generated
one.

**A Secret made by hand before generated passwords** keeps its value. A
person who had a `seabank-user-<username>` made with `kubectl create` or
`kubectl apply` before `keycloak-realm` generated one, as on marina
(`ri-pienaar`, `sam-okafor`), treasury (`alice`, `bob`, `carol`) and
cartography (`alex`, `morgan`), keeps that value: External Secrets labels the
Secret and makes it immutable, but writes its template only into a Secret it
creates, so the data stays the hand-made one, and an applied one keeps its
`kubectl.kubernetes.io/last-applied-configuration` annotation. To have a
generated one, delete the Secret, then its `ExternalSecret`, since one that has
synced never writes again; Argo CD makes the `ExternalSecret` again and it
creates the Secret from the generator:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n keycloak delete secret seabank-user-<user>
kubectl -n keycloak delete externalsecret seabank-user-<user>
```

This changes that person's password: their `User` sets the new value at its
next resync, within the hour, and they need it handed over again (Adding a
project, above), as does the browser tool, in a new session.

**A person who switches to an identity provider** keeps their password in
Keycloak, and their Secret stays: neither the `User`, which stops naming it,
nor Argo CD, which does not prune it, removes either. Remove the password in
the admin console (realm `default`, Users, the person, Credentials, delete the
`password` credential), and delete the Secret and its `ExternalSecret`, on each
cluster they are on:

```sh
kubectl -n keycloak delete secret,externalsecret,password.generators.external-secrets.io seabank-user-<user>
```

### Adding a person

1. Write `people/<username>.cue`, keyed by email in lower case, with their
   name:

   ```cue
   package people

   people: "morgan@bank.internal": {
   	firstName: "Morgan"
   	lastName:  "Reyes"
   }
   ```

   and either name them in a claim, in the same pull request (Adding a
   project, above), or give them a selector of their own for a login with no
   access:

   ```cue
   	clusterSelector: matchLabels: "holos.run/cluster-name": "cartography"
   ```

   The username is derived from the email as a member's is (Adding a project,
   above), here `morgan`. Set `username` when it is something else, and a claim
   that names them must then set the same one, or its render fails.

   One username is one person on a cluster, and so is one email: a person who
   shares either with another person or a project's member there, but not both,
   fails the render. So does one of the platform's people with a selector, even
   exactly as the realm has them, since `Keycloak.users` are on every cluster
   and a claim can name them without this collection, and a platform service
   user (`svc-quay-controller`, or a client's `service-account-*`). Quay's users
   and organizations share a namespace, so no project on the cluster may take a
   person's username as its name (`Projects.reserved`), and no person may take
   the name of one of `Quay.organizations`.

   `cue vet` refuses a person with no name, or on no cluster, with no selector
   or one that selects none and in no claim, each of which `holos render
   platform` alone would let by. It reports a conflict between people for
   marina alone, or for another cluster with `-t clusterName=<cluster>`, and
   the render reports every conflict above for every cluster. A project that
   takes a person's username fails `cue vet` too, with the sentence in Adding
   a project, above.

2. Render, from this directory, and check what changed. A cluster the person
   is not on stays as it was, byte for byte, and no sync wave moves:

   ```sh
   ./render.sh
   git status deploy/
     # new: clusters/<cluster>/components/keycloak-realm/password-seabank-user-<username>.yaml
     #      and externalsecret-seabank-user-<username>.yaml, for each cluster
     #      they are on, and with a selector user-<username>.yaml beside them;
     #      for a claim's member, the claim's files (Adding a project, above)
   ```

3. Commit the file and `deploy/` together, signed and with a DCO sign-off
   (`git commit -s -S`), and open a pull request. Merge it in GitHub's UI.

4. Argo CD syncs `keycloak-realm`, which generates the password, and the
   controller makes the user, with their name and that password:

   ```sh
   export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
   kubectl get users.keycloak.holos.run -A   # READY True
   ```

5. **Hand them their password**, read back on each cluster they are on:

   ```sh
   kubectl -n keycloak get secret seabank-user-<user> -o jsonpath='{.data.password}' | base64 -d
   ```

   A rebuild of the cluster changes it, as it does every generated Secret.

   The tool that drives a browser from the agent VM reads every
   `seabank-user-<name>` Secret in `keycloak`, each cluster's, and types its
   `password` when given the name `KEYCLOAK_<CLUSTER>_<NAME>`, such as
   `KEYCLOAK_CARTOGRAPHY_MORGAN`, so a transcript never holds it. It reads them
   when it starts, so a Secret added or regenerated later needs a new session.

Taking them out of every claim on a cluster, and out of their selector, removes
their `User` resource there and stops rendering their generator and
`ExternalSecret`, and that is all: `Orphan` leaves the realm's user and their
password, and `Prune=false,Delete=false` leaves the Secret, the
`ExternalSecret` and the generator, on purpose. They do not hold up a sync:
both rendered objects carry `IgnoreExtraneous` (Generated secrets, above), so
keycloak-realm stays `Synced` without them. Delete them if they should go,
the user in the admin console and the password with
`kubectl -n keycloak delete externalsecret,password.generators.external-secrets.io,secret seabank-user-<user>`. A person a claim still
names cannot be removed from `people/`: `cue vet` refuses the claim. A person
on no cluster any more, named by no claim and with no selector, must leave
`people/` in the same change, or `cue vet` refuses them (`personClusters`,
`collections.cue`). A member
who was adopted, whose selector goes, gets a `User` from their claim again.

To change a person's `email` or `username`, change it in Keycloak's admin
console and delete the `User` before merging: both are immutable on the
resource, the API server refuses a change to either, and that refusal fails
the sync of the `Application` the `User` is in, which for `keycloak-realm`
holds back its PostSync Job and any root sync waiting on its wave. `Orphan`
leaves the realm's user, and the new resource adopts them by email. A new
username is a new Secret, and so a new password.

## Products and bindings

A claim says who has a project and where it lands. Two more collections say
what runs in it: a product is what a vendor delivers, and a binding is an
owner's decision to run it in their project. Like the ProjectClaim collection
they are pure CUE collections and not CRDs, shaped after a Kubernetes role and
RoleBinding. `collections.cue` binds all three into the platform.

| Collection | Whose | What it holds | Where | What renders it |
| --- | --- | --- | --- | --- |
| ProjectClaim | The platform's; a product engineer adds a claim | A project: its clusters, by label, and its owners, editors and viewers | `projects/<project>.cue` | `components/project`, as `project-<project>` |
| Product | The vendor's or the platform's | What it renders, the components a cluster must take for it, and the schema of its values with their defaults; each cluster pins its images | `products/<product>.cue` | `components/product-<product>`, once per binding |
| Binding | The claim's owner's | Which products a claim runs, and the values they leave to it | `bindings/<claim>-<product>.cue` | `components/product-<product>`, as `product-<product>-<claim>` |

A binding is shaped like a RoleBinding. `project` is its namespace,
`productRefs` is explicit as a `roleRef` is, and `values` is keyed by product
name and holds only what the claim and the product do not know:

```cue
// holos/bindings/my-project-planboard.cue
package bindings

bindings: "my-project-planboard": {
	project: "my-project"
	productRefs: [{name: "planboard"}]
	values: planboard: access: viewers: projects: ["roadmap"]
}
```

Planboard's values (`products/planboard.cue`) are `repo`, the planning
repository (The board as an actor, below), `access.viewers.projects`, what the
viewer group may open (The board's login, below), and `model`, the planning
agent's model (The agent, below), any of which a binding may leave out.

A `productSelector` could stand beside `productRefs` to bind what a label
selects. That door is left open, and nothing is built behind it. Each binding
and product is a registry entry `product-<product>-<claim>`, `optional`, with
the parameters `project` and `product`, which the platform passes as CUE tags.
The product's component renders once per entry and reads the whole claim,
product, binding and cluster from the module, so nothing is copied. The entries
come after every claim and after `kagent`, the last entry a product can name,
just before `argocd-apps`, so a binding needs its claim's namespace and its
product's components before it syncs, and moves no wave but `argocd-apps`'s.

A binding lands on a cluster that takes its claim and names every component of
every product in it (`clusterBindings`), and lands whole or not at all. On a
cluster its claim selects that lacks one of them it renders nothing, the claim's
other clusters render as they would, and the mistake is reported as a
`priority` left out of the registry is: `cue vet` says only that some instances
are incomplete and fails, CI's Render job with it, and `cue vet -c` names the
cluster, binding and component (`bindingGaps`).

`cue vet` also refuses, with the names in the error:

- a `project` that is no claim's, or a `productRefs` entry that is no product's
  or that repeats one (`bindingRefs`);
- a key of `values` that is not one of the binding's `productRefs`, which would
  otherwise do nothing (`bindingRefs`);
- a `values` body the product's schema refuses (`bindingValues`);
- two bindings that come to one registry name, whether the same claim and
  product twice or a name two pairs spell, as product `a-b` with claim `c` and
  product `a` with claim `b-c` both spell `product-a-b-c` (`productBindings`);
- a product's `components` entry that is not an optional registry entry
  (`productComponents`).

Run `cue vet` before a render, as Render, below, does, because a render reports
few of these. `holos render platform` exits 1 on a product with no component
directory, on a binding with no `project`, and on a `values` body a component
reads. Bindings that collide, or a binding of the wrong shape, leave it no
components at all and it exits 0, as with a malformed claim. The rest pass it
with exit 0 too, and render as though nothing were wrong.

Two rules are schema, not convention. A product's `#Values` is closed, so a
binding cannot set an atespace or an image: the atespace comes from the
binding's `project` and the images from the cluster's pins. Its fields carry patterns
too, because a value can reach a shell script or a policy match. And a product's
component fills two buckets of `#ProductComponent` (`components/product.cue`),
which are the only source of its artifacts:

| Bucket | What goes in it | Rendered to | Synced by |
| --- | --- | --- | --- |
| `platform` | Everything outside the claim's namespace, and what the owner may not change in it | `deploy/clusters/<cluster>/components/product-<product>-<claim>` | The Application `product-<product>-<claim>`, in AppProject `platform` |
| `project` | What the owner may change live, each object constrained to the claim's namespace, with the kinds the claim's `AppProject` refuses refused at the render | `deploy/clusters/<cluster>/projects/<claim>` | The claim's own Application, in AppProject `<claim>`, whose one destination is that namespace |

That split is what lets an owner hold `update` on their own Applications
without holding any other namespace.

Claims carry `metadata.labels` for selectors to come: `holos.run/project-name`
from the name, as a cluster has `holos.run/cluster-name`, and any of their own.
Nothing reads them yet, and they render nowhere.

The products are `planboard` (`products/planboard.cue`), `item-agent`, the
item agent (`products/item-agent.cue`, The item agent, below), and
`buildkit`, the builder (`products/buildkit.cue`, The builder, below). The
bindings are `bindings/splunk-planboard.cue`, on cartography,
`bindings/choria-planboard.cue` and `bindings/tax-assistant-item-agent.cue`,
on marina, and `bindings/holos-run-buildkit.cue`, on shipyard.

A cluster takes a second binding of a product that runs kagent, such as
`planboard`, only where its kagent pin carries the fork's authorizer,
`pins.kagent.authorizer` (The agent, below): without it kagent admits anyone
it lets in to every watched claim's Secrets, so a second bound claim on a
cluster makes that cross-tenant, the security tech debt
`security-a-kagent-user-can-send-a-bound-claims-secrets-to`. The rule is read
per cluster, and the render enforces it: the kagent component fails on a
cluster with agents for two claims and no `authorizer` in its pin
(`_secondClaim` in `components/kagent.cue`). marina's pin carries it, so marina
takes a second binding beside `choria`'s, `tax-assistant`'s item agent; `splunk` is cartography's one such
binding, and cartography's pin does not carry it, so cartography takes no
other. `choria` has no editor for the same reason, since an editor could
overwrite or take the owner's git credential: the authorizer keeps one claim's
users out of another claim's namespace, not an editor out of its own claim's
Secrets.

A product that
renders nothing leaves no directory in `deploy/`, and its `Application` would
point at a path that does not exist and report a `ComparisonError`; a claim
avoids that with its `ConfigMap` `project`, and a product with a binding has to
render something into `platform` for the same reason.

### The board as an actor

A binding of `planboard` runs the board in the claim's atespace, at
`https://planboard.<claim>.ate.<domain>`, over the claim's planning repository:
`https://github.com/holos-run/<claim>-planning` on `main`, with the planning
root at the top of the repository, unless `values.planboard.repo` says otherwise.
The repository is private and the owner's to create.

`product-planboard-<claim>` is everything in the table in Components, above,
and the substrate component adds the claim's atespace to the credential
provider's namespace policy, for its own namespace alone. The rest are objects
in Substrate's API, so its Sync hook `planboard-<claim>` makes them, as
`atespace-<name>` makes the atespace, on every sync:

| Object | Name | What the hook does |
| --- | --- | --- |
| `ActorTemplate` | `planboard-<digest12>-<spec8>`: the image's digest, and a hash of the whole template | Creates it. A template is immutable, so a new image or a new value in the binding is a new name |
| `Actor` | `planboard` | Creates it, suspended; or, if it is on another template, suspends it and moves it. Reverts it first if it is `CRASHED` |
| `EgressPolicy` | The actor's | Creates it or writes it again: `github.com:443`, `https`, with `authorization` replaced from `planboard-git` |
| Old templates | `planboard-<hex12>-<hex8>` | Deletes every one but the current, so that shape of name is the hook's alone: Substrate deletes a template an actor still uses. Nothing else in the atespace is touched |

A hook is outside an `Application`'s comparison, so a change that touched only
the hook would leave the `Application` `Synced` and the actor where it was. The
`ConfigMap` `planboard-<claim>` in `ate-system` is why that does not happen:
nothing reads it, but it is compared, and it holds the template's name and a hash
of the whole Job, so a merged change of image, `repo` value or hook reaches the
actor with no sync by hand, as long as the hook succeeds. A hook that fails leaves
the `ConfigMap` updated and the `Application` `Synced`, so the check below still
applies, and a sync by hand runs it again. `atespace-<name>` has no such object
and still has that limit: a change to its Job alone runs nothing until the next
sync of the claim.

The template has two containers from the `board` image, uid 65532, sharing a
durable directory at `/data`. `sync` clones the repository to `/data/repo` and
then fetches and resets to the branch's head every thirty seconds, in place,
because Planboard opens its root once. `board` waits for the checkout and serves
it on port 80, the port Substrate's router dials. The actor wakes on its first
request, and the probe's 120 seconds covers the first clone, though the router
answers 504 to a request still waiting after ten seconds, and the next one finds
it awake. A new template boots cold, keeping `/data`; a suspended actor does not
sync until something wakes it.

For the board the owner does one thing by hand, with the admin their claim gives
them, and the agent a second (The agent, below): make a
fine-grained personal access token on the planning repository, with contents
read and write, and put it in the claim's namespace. The credential never enters
the sandbox: both images send a placeholder `Authorization`, and the egress
gateway replaces it on requests to `github.com`. The value is the header's, so it
is the base64 of `x-access-token:<PAT>`, in a Secret that base64s it again:

```sh
kubectl -n $claim create secret generic planboard-git \
  --from-literal=authorization="$(printf 'x-access-token:%s' "$PAT" | base64 -w0)"
```

The Secret is not in git and `cmd/state` does not carry it, so it is entered again
after a rebuild, until the claim's Secrets are saved with the rest
(`bound-claims-secrets-in-cmd-state` in the planning board).

To check it, read the hook's phase, since the `Application` reads Synced and
Healthy whatever the hook did (Checking a project, above), then the actor:

```sh
kubectl -n argocd get application product-planboard-$claim \
  -o jsonpath='{.status.operationState.phase}{"\n"}'   # Succeeded
kubectl -n ate-system logs job/planboard-$claim
kubectl ate get actor-templates -a $claim
kubectl ate get actors -a $claim
kubectl ate get egress-policy planboard -a $claim
curl -H "Authorization: Bearer $TOKEN" https://planboard.$claim.ate.$domain/api/projects
```

`TOKEN` is an ID token (Reaching an actor, above). The hook's policy admits the
claim's owner, editor and viewer groups and `/platform/owners` to the board's host,
and only that host, so another actor in the atespace stays closed to editors and
viewers. Everyone else gets 403. That is every route for every project, for
anyone admitted with a token on the shim's hostname. The rule by route and
project for viewers is on the browser's path, at the waypoint in the claim's
namespace (The board's login, below).

An actor woken before `planboard-git` exists fails its clone. The first request
gets 504 from the router after ten seconds, the probe gives up after 120, and the
actor is `CRASHED`, which the router cannot wake. A sync of the `Application`
reverts it, or a platform operator can. The owner cannot do it from a laptop,
since `kubectl ate` port-forwards in `ate-system` (An actor in a project's
atespace, above):

```sh
kubectl ate revert actor planboard -a $claim
```

The next request wakes it from `/data`.

#### The board's hostname

The board has a second hostname, on the ingress Gateway, where a browser
reaches it through a login (The board's login, below). The actor's hostname
through the shim stays as it is, for a client with an ID token:

| Hostname | Gateway | Route | What answers |
| --- | --- | --- | --- |
| `https://planboard.<claim>.<cluster>.bank.internal` | `istio-ingress/ingress`, the `ListenerSet` `ingress-project-<claim>` | `HTTPRoute` `planboard` in `<claim>` | oauth2-proxy, the `Service` `planboard-oauth2-proxy` in `<claim>`, which logs the browser in and forwards to the actor's hostname below |
| `https://planboard.<claim>.ate.<cluster>.bank.internal` | `substrate-shim/ate`, through the ingress Gateway's `ate` listener | `HTTPRoute` `ate-<claim>` in `ate-system` | The actor, through Substrate's router, for a bearer ID token the claim's rules admit (above) |

The first is in the claim's zone, `*.<claim>.<cluster>.bank.internal`, which
every claim on the cluster gets (`IngressGateway.#Claim` in
`components/ingress.cue`). The Gateway's `https` listener would match the name,
since a Gateway API wildcard matches any number of labels, but its certificate
would not: an X.509 wildcard covers one label, so `*.<cluster>.bank.internal`
is no good for `planboard.<claim>.<cluster>.bank.internal`. The zone is a
listener and a certificate of the claim's own, rendered by `project-<claim>`,
since the claim's route and a second product bound to the claim share them:

- the `ListenerSet` `ingress-project-<claim>` in `istio-ingress`, an HTTPS
  listener named `<claim>` for `*.<claim>.<cluster>.bank.internal`, which takes
  `HTTPRoute`s from the claim's namespace and no other. The Gateway has
  `allowedListeners` `Same` on a cluster with a claim;
- the `Certificate` `ingress-project-<claim>` there, Secret
  `ingress-project-<claim>-tls`, for the zone's wildcard;
- the `CertificateRequestPolicy` `ingress-project-<claim>`, at wave -1, for that
  one name in `istio-ingress`, and the `ClusterRole` and `ClusterRoleBinding`
  `approver-policy:ingress-project-<claim>` that let cert-manager use it, as the
  atespace's wildcard has (Approval, in The private CA, above).

The names are not the atespace's `project-<claim>`: the project component
renders both sets in one map, where a name in two namespaces is one object, and
the policy is cluster-scoped, where `project-<claim>-ingress` would be the
atespace's policy of a claim named `<claim>-ingress`. A claim may not be named
`ate` or `app`, whose zone would be the `ate` or the `apps` listener's hostname
(`Projects.reserved`).

The route and the login are the product's, in `product-planboard-<claim>`.

Argo CD has no health check for a `ListenerSet`, so `project-<claim>` reads
`Healthy` whatever the gateway made of it. Read its status instead, listener by
listener:

```sh
kubectl get certificaterequestpolicy ingress-project-$claim          # READY True
kubectl -n istio-ingress get certificate ingress-project-$claim      # READY True
kubectl -n istio-ingress get listenerset ingress-project-$claim \
  -o jsonpath='{range .status.listeners[*]}{.name} {.attachedRoutes}{range .conditions[*]} {.type}={.status}{end}{"\n"}{end}'
    # <claim> 1 Accepted=True Programmed=True ResolvedRefs=True, among others
kubectl -n $claim get httproute planboard \
  -o jsonpath='{range .status.parents[*].conditions[*]}{.type}={.status} {end}{"\n"}'
    # Accepted=True ResolvedRefs=True
curl -s -o /dev/null -w '%{http_code}\n' https://planboard.$claim.$domain/   # 302, to Keycloak
```

The `curl` is the certificate's check too: it verifies the chain and the name
against the private root, which the laptop trusts (The private CA, above).

#### The board's login

A browser reaches the board through oauth2-proxy, which `product-planboard-<claim>`
renders in the claim's namespace in plain CUE, with the image kagent's chart runs
(`OAuth2Proxy` in `components/oauth2-proxy.cue`, which both read):

| Object | Name | What it is |
| --- | --- | --- |
| Keycloak `Client` | `planboard-<claim>`, in `<claim>` | A public client, so no client secret exists anywhere, with the one redirect URI `https://planboard.<claim>.<domain>/oauth2/callback`. The claim's `ReferenceGrant` `project-<claim>` in `keycloak` admits `Client` from the namespace where the claim has a binding, and nowhere else |
| `Deployment`, `ServiceAccount`, `Service` | `planboard-oauth2-proxy`, in `<claim>` | oauth2-proxy on 4180: PKCE (`--code-challenge-method=S256`, with `--client-secret-file=/dev/null` to get past its check for a secret), the ID token upstream as a bearer token and not to the browser, no identity header and not the client's `Host`, a session refreshed every minute, since an ID token lives five, and no provider button |
| `Password`, `ExternalSecret` | `planboard-oauth2-proxy-cookie`, in `<claim>` | The cookie secret, generated once (External Secrets, above) |
| Istio `AuthorizationPolicy` | `planboard-oauth2-proxy`, in `<claim>` | ztunnel admits the ingress Gateway's mesh identity to the proxy, on 4180, and nothing else. The namespace is in ambient, where a NetworkPolicy would see HBONE's 15008 |
| `Gateway`, `ConfigMap` | `planboard-waypoint`, in `<claim>` | The waypoint, of the claim's `waypointClass`, `istio-waypoint` by default, with one `HBONE` listener on 15008; istiod deploys it as a `Deployment` and `Service` of that name. The `ConfigMap` is its `infrastructure.parametersRef`, which mounts trust-manager's `private-ca` `ConfigMap` at `/etc/private-ca` |
| `ServiceEntry` | `planboard-shim`, in `<claim>` | `planboard.<claim>.ate.<domain>` on port 80, `HTTP`, behind the waypoint (`istio.io/use-waypoint`), to the shim Gateway's Service `ate-istio.substrate-shim.svc.cluster.local` on 443, exported to the claim's namespace alone |
| `DestinationRule` | `planboard-shim`, in `<claim>` | TLS from the waypoint to the shim, with the actor's hostname as SNI and as the name the shim's certificate must carry, checked against the private root at `/etc/private-ca/ca.crt` |
| `TrafficExtension` | `planboard-waypoint`, in `<claim>` | Lua on the waypoint at `phase: AUTHZ`, after the JWT filter and before the RBAC filter: `x-planboard-project` from the `project` query parameter, and the strip (below) |
| `RequestAuthentication`, `AuthorizationPolicy` | `planboard`, in `<claim>`, in the claim's own directory | On the waypoint: a bearer token must be an ID token for `planboard-<claim>`, forwarded to the shim, and the claim's groups reach the routes below |

The `HTTPRoute` `planboard` removes `X-Forwarded-User`, `-Email`, `-Groups` and
`-Preferred-Username`, and their `X-Auth-Request-` forms with
`X-Auth-Request-Access-Token`, and `X-Forwarded-Access-Token`, before the proxy:
with `--pass-user-headers`, `--pass-basic-auth` and `--pass-access-token` off,
oauth2-proxy sets none of them and leaves a client's copies in place.

The proxy's upstream is the actor's hostname, `http://planboard.<claim>.ate.<domain>`,
in plain HTTP to port 80, so the waypoint in the claim's namespace reads the
request and originates TLS to the shim. A logged-in request takes this path:

```text
browser
  -> the ingress Gateway, the ListenerSet ingress-project-<claim>, the HTTPRoute
     planboard, which removes the identity headers
  -> oauth2-proxy, which adds the session's ID token as a bearer token, to
     http://planboard.<claim>.ate.<domain>; ztunnel's DNS proxy answers the
     name with the ServiceEntry planboard-shim's address
  -> ztunnel, to the waypoint planboard-waypoint over HBONE
  -> RequestAuthentication planboard: a token for planboard-<claim>, or 401
  -> TrafficExtension planboard-waypoint: x-planboard-project, and the strip
  -> AuthorizationPolicy planboard: the claim's groups by route and project,
     or 403
  -> TLS to ate-istio in substrate-shim, for planboard.<claim>.ate.<domain>,
     against the private root (DestinationRule planboard-shim)
  -> the shim, which verifies the token again and removes it, and the router,
     to the actor
```

The ServiceEntry targets the shim Gateway's `ClusterIP` Service rather than the
public hostname, which resolves to the ingress Gateway's address. The private
root comes from a mounted `ConfigMap`, not a `DestinationRule` `credentialName`,
which would need the root copied into a `Secret`, and trust-manager writes
`ConfigMap`s alone here.

The policy is overview §6 of the planning project:

| Group | What it reaches |
| --- | --- |
| `/platform/owners`, `/projects/<claim>/roles/owner`, `/projects/<claim>/roles/editor` | Every route, every method. Editors read the board, since they drive the agent that writes it |
| `/projects/<claim>/roles/viewer` | `GET` and `HEAD` on everything outside `/api/`, `/files/` and `/present/`, which is the UI shell and the research library's `/research/<slug>/raw/<name>`, a library of no project; `/api/projects`, `/api/events`, `/api/catalog`, `/api/research` and `/api/research/*`, which name no project, and `/api/agent`, the agent's card; and for each project in `values.planboard.access.viewers.projects`, `/api/document` with `project=<P>`, `/files/<P>/*` and `/present/<P>/*`. Not `POST /api/agent/turn` or `/api/agent/render` |

Istio matches a policy's paths without the query and has no condition on a query
parameter, so the Lua removes any client copy of `x-planboard-project` and sets it
from the `project` parameter, read as Planboard reads it, with Go's
`url.Query().Get`: a pair holding `;` or a malformed escape is dropped, the first
pair named `project` wins, and its value becomes the header only if it has the
shape of a project's name (`#projectPattern` in `products/planboard.cue`, the pattern a
binding's project names are held to). Istio resolves `..` before the policy, and
Go's mux answers any other unclean path with a redirect to the clean one. The mesh
leaves `%2F` encoded, so `/files/<P>/..%2F<Q>/x` matches `<P>`'s prefix; Planboard
refuses it, since it checks each segment of a project's path and refuses `..` and
`/` in one. `/api/projects` returns
nearly every project's text whatever the policy says about `/api/document`, and the
UI cannot start without it: a viewer admitted to the board can read most of the
root, which is taken as Planboard has it, with feedback to its maintainer.

The `RequestAuthentication` and `AuthorizationPolicy` are in the claim's own
directory, `deploy/clusters/<cluster>/projects/<claim>`, synced by the claim's own
`Application`, because they are what the owner may come to edit live: with
self-heal off on that `Application` an edit stays, and with it on again Argo CD
returns the policy to the render (Editing a bound claim's policy live, below).
The waypoint's
`Gateway` and its parameters `ConfigMap`, the `ServiceEntry`, the
`DestinationRule` and the `TrafficExtension` decide where the board's traffic goes,
what it is checked against and what the policy reads, so they are the platform's,
in `product-planboard-<claim>`. So is the `AuthorizationPolicy`
`planboard-waypoint`, which has no rules and so admits nothing: the waypoint
refuses whatever the claim's policy does not admit, including everything before
the claim's `Application` has synced that policy, whichever of the two syncs
first.

What reaches Planboard is a plain request: the method, the path and query, the
actor's hostname as `Host`, the `planboard-theme` cookie and no other, the session
cookie `_oauth2_proxy` among those removed, `X-Planboard-Project` as the Lua set
it, an `X-Forwarded-For` holding the waypoint's address, which the shim appends
once the Lua has removed the client's, and Envoy's own `X-Envoy-*`,
`X-Forwarded-Proto` and `X-Request-Id`. No token: the shim removes `Authorization`
once it has verified it. No identity header: the Lua removes the ones the route
removes, again, for a pod in the claim's namespace that calls the `ServiceEntry`'s
address directly.

Two gaps are accepted:

- `https://planboard.<claim>.ate.<domain>` on 443 from a pod in the claim's
  namespace fails its TLS handshake (curl exit 35) once the `ServiceEntry` exists,
  since the name resolves to the `ServiceEntry`'s address there. A second, `TLS`
  port on the `ServiceEntry` did not fix it. The board's path is plain HTTP to
  port 80, so nothing of the board breaks; from outside the namespace the name
  works as before.
- oauth2-proxy's egress is still open. In an ambient namespace a NetworkPolicy
  sees ztunnel's HBONE on 15008, and the ingress Gateway's address for Keycloak,
  not the path through the waypoint, so narrowing it needs a spike of its own.

Removing a binding while its claim stays: delete the `Client` `planboard-<claim>`
first and wait for it to go, then merge. No Application has Argo CD's resources
finalizer, so the root drops `product-planboard-<claim>` and leaves its objects,
and the same render narrows `project-<claim>`'s `ReferenceGrant`, without
which the `Client`'s finalizer cannot reach the `Instance`, so a `Client` left
behind hangs in Terminating once deleted. The waypoint's objects are left too,
and the claim's `Application` prunes the board's policy, so the waypoint refuses
everything; delete them by hand: `kubectl -n <claim> delete serviceentry,destinationrule planboard-shim`
and `kubectl -n <claim> delete gateway,configmap,trafficextension,authorizationpolicy planboard-waypoint`.

The shim's `RequestAuthentication` takes `kubectl` and each bound board's
client (`Planboard.clients` in `components/planboard.cue`). On a cluster with a
binding every rule on the shim's `Gateway` pins the audiences its hosts take
(`AteGateway.#Rule`): the board's rule `product-planboard-<claim>` takes
`kubectl` and `planboard-<claim>`, and every other rule `kubectl` alone, so a
board's token is good for its board and nothing else.

The owner is admin in the namespace, so they can read the cookie secret, which
decrypts a viewer's session and the viewer's tokens for the board's client, and
can make a pod with the proxy's labels, which joins the `Service`. Both are
accepted: the tokens are good for the board alone, whose content the owner
already decides.

To check it, log in as a member of the claim, such as `alex` on cartography, at
`https://planboard.splunk.cartography.bank.internal/`: the browser goes straight
to Keycloak's login, and after it back to the board, which it shows on its own
hostname, with the session cookie `_oauth2_proxy` set; the first request may get
504 while the actor wakes. Then take a token of the board's client and try it on
the shim. The client has the standard flow alone, so the
token comes from the flow by hand: open the authorization URL in the browser,
log in, and copy `code` from the callback URL it lands on, which oauth2-proxy
refuses, since it did not start that flow:

```sh
kc=https://keycloak.$domain/realms/default/protocol/openid-connect
cb=https://planboard.$claim.$domain/oauth2/callback
verifier=$(openssl rand -hex 32)
challenge=$(printf %s "$verifier" | openssl dgst -sha256 -binary | basenc --base64url | tr -d =)
echo "$kc/auth?client_id=planboard-$claim&response_type=code&scope=openid%20groups&redirect_uri=$cb&code_challenge=$challenge&code_challenge_method=S256"
BOARD=$(curl -s "$kc/token" -d grant_type=authorization_code -d client_id=planboard-$claim \
  -d code_verifier="$verifier" --data-urlencode redirect_uri="$cb" -d code=<code> | jq -r .id_token)
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $BOARD" https://planboard.$claim.ate.$domain/  # 200, or 504 while it wakes
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $BOARD" https://echo.$claim.ate.$domain/      # 403
curl -s -o /dev/null -w '%{http_code}\n' -H "Authorization: Bearer $BOARD" https://echo.demo.ate.$domain/        # 403
```

A `kubectl` token still reaches the board's actor hostname, as before (The
board as an actor, above).

Then the waypoint, from a pod in the claim's namespace, which reaches the board's
hostname as oauth2-proxy does, on port 80. `$curl` is any image with `curl`, such
as `quay.io/curl/curl:8.11.1`; `$BOARD` is the token above, of a member of the owner
group, and `$OTHER` a token of the board's client for a user of the realm in none
of the claim's groups, such as `morgan` on cartography:

```sh
kubectl -n $claim get gateway planboard-waypoint                     # PROGRAMMED True
kubectl -n $claim get serviceentry planboard-shim \
  -o jsonpath='{range .status.conditions[*]}{.type}={.status} {end}{"\n"}'
    # istio.io/WaypointBound=True
kubectl -n $claim run waypoint-check --image=$curl --restart=Never --command -- sleep 3600
kubectl -n $claim wait --for=condition=Ready pod/waypoint-check
c() { kubectl -n $claim exec waypoint-check -- curl -s -o /dev/null -w '%{http_code}\n' "$@"; }
board=http://planboard.$claim.ate.$domain
c -H "Authorization: Bearer $BOARD" $board/api/projects              # 200, or 504 while it wakes
c $board/                                                            # 403: no token
c -H "Authorization: Bearer x.y.z" $board/                           # 401, from the waypoint
c -H "Authorization: Bearer $OTHER" $board/                          # 403: no group of the claim's
c -H "Authorization: Bearer $BOARD" https://planboard.$claim.ate.$domain/  # 000, curl exit 35: the first gap above
kubectl -n $claim delete pod waypoint-check
```

A viewer's token, where the claim has a viewer, gets 200 on `$board/` and
`$board/api/projects`, and 403 on `$board/api/document?project=<P>&kind=overview`
for a `<P>` the binding does not list, on the same with a listed `<P>` named only
in a client's own `x-planboard-project` header, and on
`-X POST $board/api/agent/turn`.

### The agent

A binding of `planboard` also runs the claim's planning agent, R.I. Pienaar's
Planboard agent on kagent's Claude harness, which people chat with in kagent's
UI at `https://kagent.<domain>`. It writes to the planning repository the board
serves. `product-planboard-<claim>` renders it in the claim's namespace, in the
`platform` bucket, which Argo CD renders and heals, so neither `kubectl` nor
Argo CD lets the owner point it at another image, model or pool; kagent's API
still lets anyone it admits create objects of their own there (below):

| Object | Name | What it is |
| --- | --- | --- |
| `Harness` | `claude` | The Claude harness, with the claim's `planboard-agent` image by digest: kagent's `claude-harness` with `planboard` copied in (Building the Planboard images, below). Its `env` is the agent's git and Planboard identity, `<claim> planning agent` and `planboard-agent@<emailDomain>`, the site's (Clusters, above), so `planboard-agent@bank.internal` in the garage, as `PLANBOARD_USER` and git's author and committer (two claims' agents on a site share the address and differ by name), and the binding's repository, as `REPO_URL`, `REPO_REF` and `PLANBOARD_ROOT=/data/workspace/repo<path>`. `workerPoolRef` `<class>`, the claim's `runtime.sandboxClass`, `gvisor` by default, and snapshots under `s3://substrate/<claim>/` |
| `ModelConfig` | `<claim>-planning`, `<claim>-planning-test` | Anthropic, the binding's `model`, `claude-sonnet-5-5` unless it says `claude-haiku-5-5`, and `claude-haiku-5-5`, the newest of each the API listed when pinned, with the key from the owner's `planboard-anthropic` |
| `AgentTemplate` | `<claim>-planning`, `<claim>-planning-test` | One per model, since the model is the template's. The `planboard` plugin from the claim's `planboard-plugin` image by digest, and the system prompt (`AgentPrompt` in `components/product-planboard/product-planboard.cue`) |
| `Agent` | `<claim>-planning`, `<claim>-planning-test` | Each template on `claude`, with the `EgressPolicy` `github`. The first is the agent people plan with, on Sonnet unless the binding says Haiku; the second is on Haiku, for every test |
| `EgressPolicy` | `github` | `https://github.com:443`, with `Authorization` replaced by `Basic ` and the owner's `planboard-git`, as the board's own egress does |
| `WorkerPool` | `<class>`, in `<claim>` | A placeholder, for the controller to read the sandbox class from: no workers and no `kagent.dev` labels, as `kagent/gvisor` is (Agents and the worker pool, under kagent, above). Under `microvm` it also selects the class's admin label, as every pool of the class must (The microVM class, above) |
| `WorkerPool` | `<class>-<claim>`, in `ate-workers` | The workers the agent's actors run on, and under `microvm` the board: the spec of the class's pool, the platform's `gvisor` or the class's test pool `microvm`, labeled `kagent.dev/worker-pool-name: <class>` and `kagent.dev/worker-pool-namespace: <claim>`, and none of the test pool's labels |

kagent runs an agent's actors in the atespace of the agent's namespace, here the
claim's, which `project-<claim>` makes; the controller only reads an atespace,
and may write in it as one of the API server's bootstrap owners. It places them
by two labels, the `Harness`'s pool name and its namespace, which Substrate
matches against every worker in the cluster. The platform's pool carries
`kagent`'s namespace, and a label has one value, so each claim gets a pool of
its own, `gvisor-<claim>`, which also keeps one claim's agent sessions off
another's workers; an actor whose template names no workers, such as a board on
gVisor, can still land on any pool's. It costs three more worker pods per claim
with an agent, on the same nodes as the platform's, each of which reports the
whole node as its capacity.

The pool's class is the claim's `runtime.sandboxClass` (A claim's runtime,
above). Under `microvm` the pool is `microvm-<claim>`: two workers of
`ateworker-microvm` on the microvm nodes, by the class's admin label, the
spec of the class's test pool `ate-workers/microvm`, whose nodes it shares and
overcommits as that pool does; the placeholder is `microvm`, and the
`Harness` names it. The board goes onto the same pool: its template gains a
`workerSelector` on the pool's two `kagent.dev` labels, which only that pool
carries, and not on `holos.run/project`, which the placeholder carries too and
a claim's owner could put on a worker of their own making, and its CPU limit
goes from 500 to 1000 millicores, since the class runs the virtual machine
monitor inside the actor's limit. Both change the template's name, so the hook
makes a new template and moves the board to it. On `gvisor` the template has no
selector, as before the field, since a selector there would rename every
board's template. The board's golden snapshot stays off under `microvm`: a
guest restores only if its CRNG was ready at its first snapshot, and the
board's first is a suspend's, after a clone over TLS, which waited for it.
kagent gives every agent actor the `runtimeDefaults` of its controller's
configuration, one CPU and 1 GiB, whatever the class, and its templates cut a
golden snapshot, which this render does not change; whether a golden snapshot
of an agent's guest restores on the garage's CPUs (the CRNG, The microVM class,
above) is not settled here.

The binding's `model` is the model of `<claim>-planning`, the agent people
plan with: `claude-sonnet-5-5` by default, or `claude-haiku-5-5`, which costs a
fraction of it, and nothing else (`#Values.#models`, `products/planboard.cue`).
`<claim>-planning-test` is on Haiku either way, so with

```cue
values: planboard: model: "claude-haiku-5-5"
```

both of the claim's agents are on Haiku. A binding that says nothing renders as
before the field.

Every session is a fresh actor, with `/data/workspace` its working directory.
The system prompt is kagent's one lever on the agent, which it passes to
Claude Code as `--append-system-prompt-file`. It has the agent clone the
repository into `/data/workspace/repo` on its first turn; pull with rebase
before every write, with `--autostash`, since a round makes several writes
before its commit; take any planning request as the `planboard` skill's,
without waiting for `/planboard`; commit and push after every interview round
and after the items are written, which overrides the skill's rule that the user
commits; put each question's number and name into the question's text, since
kagent's UI shows only the question and its options' labels; ask who it is
talking to and attribute quotes to that name, since `PLANBOARD_USER` names the
agent; and skip web fetches, since its egress is `github.com` alone, beside the
model and the controller. The harness runs Claude Code with permissions
skipped, and pauses only for `AskUserQuestion` and MCP servers marked
`requireApproval`, of which it has none, so the agent's writes are its
commits. git trusts the egress gateway through `GIT_SSL_CAINFO`, which kagent
itself sets on every actor to the bundle it mounts at
`/run/kagent/egress/trust-bundle.pem`, and refuses from a `Harness`.

The model key is the claim's own, in a second Secret the owner makes by hand,
`planboard-anthropic`, key `ANTHROPIC_API_KEY`. A key shared from the platform
was ruled out: the credential provider authorizes a reference by atespace and
namespace, never by destination, so the claim's owner could send it anywhere.
The credential provider's `Role` `k8s-credential-provider-planboard` already
names it. With the key in `$KEY`:

```sh
kubectl -n $claim create secret generic planboard-anthropic \
  --from-literal=ANTHROPIC_API_KEY="$KEY"
```

Like `planboard-git`, it is not in git and `cmd/state` does not carry it. Until
it exists each `ModelConfig`'s `ResolvedRefs` is False, and so is each
`Agent`'s `Ready`.

kagent's values follow the bindings (`Kagent.claims` and
`Kagent.allowedGroups` in `components/kagent.cue`): `rbac.namespaces` gains each
claim with an agent on the cluster, so the controller watches its namespace and
holds `Role`s there, and oauth2-proxy's `--allowed-group` becomes
`/platform/owners` and those claims' owner and editor groups, full paths, as
the ID token's `groups` claim carries them. oauth2-proxy checks them on its
callback and on every request with a session, the bearer ID tokens
`skip-jwt-bearer-tokens` admits included, so a viewer, or a user of the realm
in no group, is refused at kagent's login: editors drive the agent, viewers
only read the board. A claim with no agent on the cluster is in neither. On
a cluster with no binding nothing changes, and `treasury` renders as before.
Upstream kagent has no authorizer for users (`NoopAuthorizer`), so whoever is admitted
may chat with every agent in every watched namespace, and through its API, in
a watched claim's namespace: point a `ModelConfig` at that claim's Secrets with a
base URL of their own; overwrite any Secret there through a `ModelConfig`'s key,
since the chart's management Role lets the controller write Secrets; and create
`Harness`es and `EgressPolicy`s of their own. With one bound claim those are
people who already use both Secrets, and an editor gains write on the claim's
Secrets; a second bound claim makes it cross-tenant. It is high-priority
security tech debt in the planning board
(`security-a-kagent-user-can-send-a-bound-claims-secrets-to`), which
`a-group-to-namespace-authorizer-for-kagent` closes: the fork's authorizer
(docs/forks.md), from holos-2026-12-16 at `92142503`. A cluster turns it on with
`authorizer: true` in its kagent pin, on that commit or a later one, and only
such a cluster takes a second binding of a product that runs kagent (Products
and bindings, above). marina's pin carries it; the others stay on `c1dbae1b`,
where `splunk` is cartography's one such binding.

With the pin, the kagent component renders ConfigMap `kagent-authorization`
in `kagent`, whose `authorization.yaml` is `Kagent.authorization.policy`:
`adminGroups` `/platform/owners`, and under `namespaces` each of
`Kagent.claims` with its claim's owner and editor groups, full paths. kagent's
own namespace is in no entry, so only the platform's owners act there. It
sets the chart's `controller.authorization`: the ConfigMap, and `oidc` with
the realm's issuer (`Keycloak.issuer`), audience `kagent`, oauth2-proxy's
client, which is the only audience oauth2-proxy admits, and the private root's
`private-ca` ConfigMap, key `ca.crt`, to reach the realm through the ingress
Gateway. The controller then verifies the ID token oauth2-proxy forwards,
signature, issuer, audience and expiry, so a pod that reaches the controller
directly cannot claim a group, and grants a caller only the namespaces of its
claims: an editor of one claim cannot list, chat with or change another
claim's agents, `ModelConfig`s or Secrets. The policy reloads within ten
seconds of the kubelet updating the file, so a new binding needs no restart.
The controller fetches the realm's discovery document at start and fails to
start if it cannot.

To check it on marina, as an owner or editor of a claim with an agent, with a
second claim's agent present: list the agents in the UI and see only the
claim's own; and as `/platform/owners`, see every claim's.

The same holds in `kagent`'s own namespace, which the controller watches too,
so on a cluster where a binding runs an agent the kagent component closes it
(`Closed` in `components/kagent/kagent.cue`). The platform runs no agent there,
so it renders none of what a claim's user could use or change: no
`default-model-config` (`providers` is null); no tool server
(`kagent-tools.enabled: false`, which drops its `ClusterRole` and the
`kagent-tool-server` `RemoteMCPServer`), and no `kagent-api` `RemoteMCPServer`,
which the chart renders unconditionally and a Kustomize patch deletes; no
`kagent-anthropic`, its store or the credential provider's `Role` on it, so a
`ModelConfig` made there would have no key to name; and no management `Role`
there, deleted by a patch, so the controller cannot write kagent's objects,
Secrets or ConfigMaps in `kagent` for anyone. Only the API's writes for a user
need that `Role`; the controller's own state there is its leader election
`Lease`, under a `Role` of its own. Its reconciliation `Role` and its watch of
`kagent` stay: the chart refuses an `rbac.namespaces` without its own
namespace, and the API lists `ModelProviderConfig`s there. A claim's user sees
the claim's agents and `ModelConfig`s and no MCP server.

To check it, once the owner has made both Secrets:

```sh
kubectl -n $claim get agents                       # both READY True
kubectl -n $claim get modelconfig,harness,agenttemplate,egresspolicy,workerpool
kubectl -n ate-workers get workerpool gvisor-$claim   # 3 ready, RESOLVED True; microvm-$claim and 2 under microvm
kubectl ate get actor-templates -a $claim          # <claim>-planning-<12 hex> and <claim>-planning-test-<12 hex>, beside the board's
```

Then a session: log in to `https://kagent.<domain>` as a member of the claim's
owner or editor group, open `<claim>-planning-test`, and ask it to clone the
repository and run `planboard api version`. It answers with the version, and
`kubectl ate get actors -a $claim` shows its actor `RUNNING`, whose
`workerAssignment` in `-o yaml` names the pool `<class>-<claim>`. A viewer of the claim, such as `morgan` on cartography,
gets oauth2-proxy's 403 after Keycloak's login.

### Editing a bound claim's policy live

The policy a bound product leaves in the claim's own directory, the board's
`AuthorizationPolicy` and `RequestAuthentication` `planboard` (The board's
login, above), is the owner's to change, in one of two modes. Enforced is the
default, and every claim starts in it: the claim's `Application`, `<claim>`,
self-heals, so the policy is the render. Interactive is for working on the
policy: the owner turns self-heal off, edits the policy live with `kubectl`,
and turns self-heal on again when they are done, which returns the policy to
the render. A change meant to stay goes into the binding, by pull request.

Three things make it work, each only on a cluster with a binding, so a cluster
with no binding has none of them:

- the `AppProject` `<claim>`'s `owner` role, which lets the owner change the
  `Application` `<claim>` in Argo CD (Owners in Argo CD, above);
- `project-<claim>`, which renders that `Application`, ignores its
  `spec.syncPolicy.automated` and syncs with `RespectIgnoreDifferences=true`,
  so its own self-heal, and any sync of it, such as one a commit changing its
  render starts, leave the owner's choice in place (Argo CD, above). Only `automated`: the rest of the
  sync policy, `ServerSideApply=true` among it, stays the render's;
- `admin`, which the owner group holds in `<claim>`, covers
  `AuthorizationPolicy` and `RequestAuthentication` (Istio, above), so the
  owner can change them with `kubectl` through `k8s.$domain` (Logging in with
  kubectl, above). A claim whose `ownerAccess` is `edit` or `view` does not
  get them.

The claim's `AppProject` already refuses the rest of Istio and the Gateway API,
and more, on a bound claim (Owners in Argo CD, above). It leaves
`security.istio.io` whole, so an owner can sync three Istio kinds through Argo
CD, `AuthorizationPolicy`, `RequestAuthentication` and `PeerAuthentication`,
and change two of them with `kubectl`; `admin` does not cover
`PeerAuthentication`.

The example opens a Planboard project to the claim's viewers on cartography,
`claim=splunk` and `domain=cartography.bank.internal`, as an owner of the
claim, such as `alex`.

1. **Self-heal off.** Log in to Argo CD at `https://argocd.$domain` through
   Keycloak (Logging in, below), open the `Application` `<claim>`, then
   **Details**, and in the **Sync Policy** panel uncheck **Self Heal** and
   confirm. The panel writes `spec.syncPolicy.automated` as one block:
   unchecking **Self Heal** leaves `{prune: true, selfHeal: false}`, and the
   **Enable Auto-Sync** toggle writes `prune`, `selfHeal` and `enabled`. With the `argocd` CLI the same is
   `argocd app set $claim --self-heal=false`; the owner does not need it.

   Self-heal off holds an edit until the next commit on `main`, not longer.
   Auto-sync is still on, and the edit leaves the `Application` `OutOfSync`, so
   Argo CD syncs it to the next commit on `main` it sees, wherever in the
   repository the commit changed, and the policy goes back to the render. To
   hold an edit across merges, uncheck **Enable Auto-Sync** too: then nothing
   syncs `<claim>` until it is checked again, the claim's other objects
   included.

2. **Grant.** The binding lists no Planboard project for viewers
   (`bindings/splunk-planboard.cue`), so the policy has no project rules whose
   header values could be changed. One patch appends the two rules the render
   adds for a project in `values.planboard.access.viewers.projects`, character
   for character: `/api/document` with the project in `x-planboard-project`,
   and the project's `/files/` and `/present/`. It works the same where the
   binding lists projects already. `P` is the Planboard project's name, of the
   shape `^[A-Za-z0-9][A-Za-z0-9_-]*$`, since the waypoint's Lua sets the
   header only from a name of that shape:

   ```sh
   P=<project>
   kubectl -n $claim patch authorizationpolicy planboard --type=json -p '[
     {"op": "add", "path": "/spec/rules/-", "value": {
       "from": [{"source": {"requestPrincipals": ["https://keycloak.'$domain'/realms/default/*"]}}],
       "to": [{"operation": {"methods": ["GET", "HEAD"], "paths": ["/api/document"]}}],
       "when": [{"key": "request.auth.claims[groups]", "values": ["/projects/'$claim'/roles/viewer"]},
         {"key": "request.headers[x-planboard-project]", "values": ["'$P'"]}]}},
     {"op": "add", "path": "/spec/rules/-", "value": {
       "from": [{"source": {"requestPrincipals": ["https://keycloak.'$domain'/realms/default/*"]}}],
       "to": [{"operation": {"methods": ["GET", "HEAD"], "paths": ["/files/'$P'/*", "/present/'$P'/*"]}}],
       "when": [{"key": "request.auth.claims[groups]", "values": ["/projects/'$claim'/roles/viewer"]}]}}
   ]'
   ```

3. **Check.** The policy has the two rules more, the last two, and Argo CD
   shows `<claim>` `OutOfSync`, with the two rules as the policy's diff. The
   viewer's request runs from a pod in the claim's namespace, as in The
   board's login, above; `$VIEWER` is a token of the board's client for a
   member of the claim's viewer group:

   ```sh
   kubectl -n $claim get authorizationpolicy planboard \
     -o jsonpath='{range .spec.rules[*]}{.to[*].operation.paths}{" "}{.when[*].values}{"\n"}{end}'
   ```

   A viewer of the claim, where it has one, now gets 200 on the project's
   overview, and still 403 for any other project:

   ```sh
   kubectl -n $claim run waypoint-check --image=$curl --restart=Never --command -- sleep 3600
   kubectl -n $claim wait --for=condition=Ready pod/waypoint-check
   c() { kubectl -n $claim exec waypoint-check -- curl -s -o /dev/null -w '%{http_code}\n' "$@"; }
   board=http://planboard.$claim.ate.$domain
   c -H "Authorization: Bearer $VIEWER" "$board/api/document?project=$P&kind=overview"      # 200
   c -H "Authorization: Bearer $VIEWER" "$board/api/document?project=<other>&kind=overview" # 403
   kubectl -n $claim delete pod waypoint-check
   ```

4. **Self-heal on.** Check **Self Heal** again, and **Enable Auto-Sync** if it
   was unchecked. Argo CD sees the change to the `Application` at once and
   syncs the policy back to the render: within seconds, unless it has
   self-healed the same commit several times in the last few minutes: the
   first self-heal of a commit does not wait, and each after it waits 2
   seconds, tripled for each attempt, to at most 5 minutes, counted from the
   last sync's end (the application controller's defaults, which the platform
   leaves alone). Where a newer commit is on `main`, turning auto-sync on syncs that
   commit instead, and the policy is that commit's render. The `Application`
   reads `Synced`, and the command in step 3 lists the render's rules again.

5. **Keep it.** A grant meant to stay goes into the binding, by pull request,
   and the render then has the same two rules. Add the one `values` line to
   the binding's existing file, and change nothing else in it:

   ```cue
   // holos/bindings/splunk-planboard.cue
   package bindings

   bindings: "splunk-planboard": {
   	project: "splunk"
   	productRefs: [{name: "planboard"}]
   	values: planboard: access: viewers: projects: ["<project>"]
   }
   ```

   A file without its `package bindings` line still passes `cue vet` and
   renders, but drops the binding: every `product-planboard-<claim>` file goes.

   Render it (Render, below); the one file that changes is
   `deploy/clusters/cartography/projects/splunk/authorizationpolicy-planboard.yaml`.
   Once it is merged, the claim's `Application` syncs it at once, with
   auto-sync on as step 4 leaves it.

Turning self-heal on returns, of the objects the `Application` synced, every
field the render sets. That includes the policy's `rules`, whole: Istio's CRDs
leave a list atomic, so a rule added, changed or taken out is put back, and an
object deleted is created again. It does not return:

- a field the render does not set, such as a label or an annotation added to
  `planboard`: it belongs to the field manager that added it, `kubectl-patch`
  or `kubectl-edit`, and the server-side diff does not see it, as with the
  `Application`'s own fields (Owners in Argo CD, above). `kubectl -n $claim get
  authorizationpolicy planboard -o yaml --show-managed-fields` shows any manager
  besides `argocd-controller` and what it holds;
- an object made with `kubectl`, which has no tracking annotation and so is not
  the `Application`'s to heal or prune. Delete it. `kubectl -n $claim get
  authorizationpolicies,requestauthentications` lists the render's `planboard`,
  and `product-planboard-<claim>`'s `planboard-waypoint` and
  `planboard-oauth2-proxy`, and nothing else;
- a change to one of the platform's policies in the namespace, such as a rule
  added to `planboard-waypoint`, which renders no `rules`. Its own
  `Application`, `product-planboard-<claim>`, puts back what its render sets,
  within seconds, and leaves the rest (Owners in Argo CD, above);
- anything an owner adds to the `Application` `<claim>` itself, such as an
  `ignoreDifferences` on the policy's `rules`, after which self-heal never puts
  the rules back though the mode reads enforced. It is the same gap as the
  `Application`'s other added fields (Owners in Argo CD, above), and not a
  boundary, since the owner can make policies with `kubectl` anyway.

Nothing turns self-heal back on by itself: a claim left interactive stays so,
since `project-<claim>` ignores the block, until its owner, or a platform owner,
turns it on, or the cluster is rebuilt. A rebuild renders every claim's
`Application` afresh, enforced, and keeps no live edit: `cmd/state` does not
carry policies. A platform owner sees a claim's mode with
`kubectl -n argocd get application <claim> -o jsonpath='{.spec.syncPolicy.automated}{"\n"}{.spec.ignoreDifferences}{"\n"}'`:
enforced is `selfHeal: true` and no `ignoreDifferences`.

### Building the Planboard images

`components/product-planboard/Dockerfile` builds the product's three images
from a checkout of `holos-run/planboard`, the vendor's source, which never
enters this repository. Nothing in it pulls from Docker Hub: the anonymous limit
is per public IP, and the claude VM shares its address with the garage's
clusters, so a build could stop for an hour.

| Target | Base | What it adds | Quay repository |
| --- | --- | --- | --- |
| `board` | `quay.io/lib/alpine:3.22.1`, upgraded | `git`, `planboard`, the placeholder `/etc/gitconfig`, `HOME=/data`, uid 65532 | `<claim>/planboard` |
| `agent` | kagent's `claude-harness` from `ghcr.io`, the cluster's `pins.kagent.upstream.harnesses.claude` | `planboard` and the placeholder `/etc/gitconfig`, one layer, the entrypoint and user unchanged | `<claim>/planboard-agent` |
| `plugin` | `scratch` | The checkout's `plugins/planboard` at `/plugin`, so the `AgentTemplate` names it with `path: plugin` | `<claim>/planboard-plugin` |

`planboard` is built in `quay.io/projectquay/golang:1.27`, a Go 1.27.3 image on
RHEL 8, static so one binary serves both images. The placeholder is
`Authorization: Basic x` on `https://github.com/`: Substrate's egress gateway
replaces a header only when the request carries one, and git sends none until
challenged, so the real credential stays out of the image and the sandbox.

Build from `holos/`, on the claude VM. The context is an export of the tag and
not the checkout, so a working tree's stray files cannot reach an image.
`SOURCE_DATE_EPOCH` and `rewrite-timestamp` fix the timestamps, and the two
attestations are off because each carries the time of the build:

```sh
checkout=~/workspace/holos-run/planboard
tag=v0.0.1
ctx=$(mktemp -d)
git -C $checkout archive $tag | tar -x -C $ctx
export SOURCE_DATE_EPOCH=$(git -C $checkout log -1 --format=%ct $tag)

build() {
  target=$1 output=$2; shift 2
  docker buildx build --target $target --platform linux/amd64 \
    --provenance=false --sbom=false --build-arg VERSION=$tag \
    --output $output,rewrite-timestamp=true "$@" \
    -f components/product-planboard/Dockerfile $ctx
}

for t in board agent plugin; do build $t type=oci,dest=/tmp/$t.tar; done
for t in board agent plugin; do build $t type=oci,dest=/tmp/$t.tar --no-cache; done
```

Each build prints `exporting manifest sha256:...`. The two runs print the same
three digests, which are the cluster's `pins.planboard` (`pins/<cluster>.cue`), and
pushing gives the digest the export did. `v0.0.1` gave:

| Image | Digest |
| --- | --- |
| `board` | `sha256:b5a72ab690dd0a7e7eed6804765825a846ec04cc54680bdb54322892818dd069` |
| `agent` | `sha256:b9d207e18537098c064364a1012c5a10a7dd3d7a219a152058ee0a20ad73a2c5` |
| `plugin` | `sha256:f04a6b7f1680999d7eab2a97c4df14b988ead486fcc520db64e779c82a58e4bf` |

`agent` and `plugin` should reproduce at any time. `board` reproduces only while
Alpine's `v3.22` repositories hold the same packages, because the bases are
pinned and the packages `apk` installs are not, and Alpine keeps only the latest
of each. When it moves, the build is still sound: push the new digest and commit
it.

To push, once a claim's `Repository` objects exist, run this in the shell that
ran the build, since it uses `build`, `$ctx`, `$tag` and `SOURCE_DATE_EPOCH`. It
uses the controller's token as Bringing Substrate up, above, does. The daemon
pushes here, so it has to trust the cluster's root through
`/etc/docker/certs.d/quay.$domain/ca.crt`, as Checking Quay, above, sets up.
`docker push` honours that file, and BuildKit's own push does not: with
`push=true` it fails on Quay's token endpoint, `tls: failed to verify
certificate`. So `build` puts each image in the daemon, and `docker push` sends
it, with the same digest:

```sh
claim=splunk
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
export DOCKER_CONFIG=$(mktemp -d)
tok=$(kubectl -n seabank-prj-platform get secret quay-controller-token -o jsonpath='{.data.token}' | base64 -d)
printf '{"auths":{"%s":{"auth":"%s"}}}' "quay.$domain" \
  "$(printf '%s' "\$oauthtoken:$tok" | base64 -w0)" > $DOCKER_CONFIG/config.json
unset tok
for pair in board:planboard agent:planboard-agent plugin:planboard-plugin; do
  image=quay.$domain/$claim/${pair#*:}:$tag
  build ${pair%%:*} type=image,name=$image,push=false
  docker push $image
done
rm -rf $DOCKER_CONFIG $ctx; unset DOCKER_CONFIG
```

Each cluster pins its own images, in `pins.planboard`, and pulls them from its own
Quay, so a new image is built and pushed for the cluster that moves. The
Dockerfile's harness is the last one built for: to build for a cluster on another
`upstream.harnesses.claude`, set it to that cluster's.

For a new agent image on the same `planboard` tag, such as a kagent bump's, push
`agent` alone, under a tag of its own such as `v0.0.1-harness-1.0.1`. Pushing it
as `$tag` moves that tag off the image the last pin deployed, and Quay drops an
untagged one after its time machine window, so a revert or an old session on a
node without it cannot pull.

This is the interim: the push uses the platform controller's token from the VM,
until the workflow runner rebuilds the images in the cluster.

### The item agent

A binding of `item-agent` (`products/item-agent.cue`) runs Claude on kagent's
Claude harness, working the items of a Planboard project as pull requests on
one GitHub repository, for one developer of the claim. Given an item, it clones
the repository's base branch into `/data/workspace/repo`, makes the change on a
branch `agent/<item-slug>`, runs the unit tests of what it changed if they are
cheap, commits, pushes the branch and opens a pull request against the base
branch with `gh`. The body ends with two lines, which the preview controller
reads the first of onto the pull request's preview stack:

```text
Developer: <developer>
Opened by Claude in kagent, agent <claim>/<claim>-items, acting for <developer>
```

It never names a branch `holos-*`, which the forks keep for signed commits
(`docs/forks.md`), never pushes the base branch and never force-pushes. People
chat with it in kagent's UI at `https://kagent.<domain>`, as with Planboard's
agent. `bindings/tax-assistant-item-agent.cue` binds it to `tax-assistant` on
marina, against `holos-run/onyx-foss`, base `holos`, for `priya-raman`, with
the items of `Onyx_Demo_Changes` in the private `holos-run/onyx-demo-board`.
That board is plain markdown in Planboard's layout until the hosted board can
take an agent's sign-in, and its `README.md` says how an item moves. Its GitHub
App is on: the App's Secret is in place, and the fork's rulesets require a pull
request for `holos` and `holos-*` and protect every tag.

`product-item-agent-<claim>` renders it, all in the `platform` bucket. Its
kagent objects are `#ClaudeAgent`'s (`components/claude-agent.cue`), which
Planboard's agent renders too. Its Harness and pools have the same names for
both, so a claim binds at most one product that runs a Claude agent
(`claudeAgent: true` in the product), and `cue vet` and the render refuse a
second with a sentence (`claimClaudeAgents`, `collections.cue`). The render
also holds a `#ClaudeAgent`'s Harness to 20 environment variables
(`#MaxHarnessEnv`), since Substrate refuses an ActorTemplate with more than 32
and kagent adds at least nine of its own:

| Object | Name | What it is |
| --- | --- | --- |
| `Harness` | `claude` | The claim's `item-agent` image by digest, where the cluster pins one (`pins.itemAgent`), and otherwise kagent's stock `claude-harness`. Its `env` is the binding's values, `REPO`, `BASE_BRANCH`, `DEVELOPER` and `ITEM_RUN_MODE`, the agent's own name as `AGENT_NAME`, git's identity, `<claim> item agent` and `item-agent@<emailDomain>`, and, with `githubApp.enabled`, two placeholders: git's `Authorization: Basic x` on `https://github.com/`, through `GIT_CONFIG_*`, and `GH_TOKEN=x` for `gh` |
| `ModelConfig`, `AgentTemplate`, `Agent` | `<claim>-items` | The binding's `model`, Sonnet unless it says Haiku, with the key from the owner's `item-agent-anthropic`; the system prompt (`AgentPrompt` in `components/product-item-agent/product-item-agent.cue`); and the Agent on `claude` with both EgressPolicies |
| `EgressPolicy` | `github` | `https://github.com:443`; with `githubApp.enabled`, `Authorization` replaced by `Basic ` and `item-agent-github`'s `authorization`, which is `x-access-token:<token>` in base64 |
| `EgressPolicy` | `github-api` | `https://api.github.com:443`; with `githubApp.enabled`, `Authorization` replaced by `Bearer ` and `item-agent-github`'s `token` |
| `Role`, `RoleBinding` | `k8s-credential-provider-item-agent` | The credential provider may get `item-agent-github` and `item-agent-anthropic` in the claim's namespace, and nothing else |
| `WorkerPool` | `<class>`, `<class>-<claim>` | The placeholder and the claim's pool, as Planboard's agent has them (The agent, above) |
| `Repository` | `item-agent` | The claim's public Quay repository for the image |

`tax-assistant` asks for the `microvm` class (`runtime` in
`projects/tax-assistant.cue`): marina's render refuses a gVisor claim's pool,
since marina's gVisor workers each take more than half a node.

The binding's values, all optional but `developer`:

| Value | Default | What it is |
| --- | --- | --- |
| `repo` | `holos-run/onyx-foss` | The repository, `owner/name`, on github.com |
| `baseBranch` | `holos` | The branch the agent clones and opens pull requests against |
| `developer` | none | The Keycloak username of the developer the agent acts for, who must be one of the claim's owners or editors; the render fails with a sentence otherwise. A username is derived from the email (Projects): `priya.raman@bank.internal` is `priya-raman` |
| `mode` | `stop` | `stop`: the agent works one item, says it stopped for the developer to review the pull request, and takes no other in the session. `continue`: it may take the next item it is given, on a new branch |
| `model` | `claude-sonnet-5-5` | Or `claude-haiku-5-5` |
| `planboard` | unset | `{repo, ref, root, project}`: a planning root kept as plain markdown in git, on github.com, under the same owner as `repo`, so the one installation token covers both; its branch, `main` by default; the root's path in the repository, `.` for the top; and the `project` whose items the agent works. With it the agent clones the root into `/data/workspace/board` and moves the item by editing `<project>/items/<slug>.md`, as the root's `README.md` says, with no `planboard` command: `status: active`, `started` and `started_by` before it changes code; the pull request's number in `pr` and a `## Implementation` section after it opens one; in `stop` mode `status: blocked` and a `## Decision` section, `Stopped for <developer>: review pull request #<n>; set the status back to active to go on`; and, when told the change shows in the preview, `status: done`, `completed` and a `## Resolution` section. Each step is one commit, pushed to the branch, rebased when the push is refused. Without it the item comes from the run's prompt and no item moves. A private root cannot be cloned until `githubApp.enabled` |
| `githubApp.enabled` | `false` | Renders the GitHub App's token, below |

#### The GitHub App's token

The agent pushes and opens pull requests as a GitHub App installed on the
repository's owner, through an installation token External Secrets mints, with
no code of the platform's. With `githubApp.enabled` the render adds:

- in the platform's management namespace, `seabank-prj-platform`, a
  `GithubAccessToken` generator `item-agent-github-<claim>`, which reads the
  App's Secret `item-agent-github-app` there and asks for a token of the
  binding's repository, and the planning root's if it names one, with
  `contents: write`, `pull_requests: write`, `issues: write` and
  `metadata: read`, and nothing else; and an `ExternalSecret` of the same name,
  which mints a new token every 30 minutes, each good for an hour, into a
  Secret of that name with the keys `authorization` and `token`;
- in the claim's namespace, a store that may get that one Secret
  (`#ScopedSecretStore`) and an `ExternalSecret` `item-agent-github` that
  copies it every 5 minutes, so the copy is never more than 35 minutes old.

The generator is in the management namespace, not the claim's, and is not a
`ClusterGenerator`, because External Secrets reads a generator's Secrets from
the namespace of the ExternalSecret that runs it, a `ClusterGenerator`'s too
(v2.14.0), and the claim's owner is admin in the claim's namespace. So the
App's private key never enters it; what the claim's namespace holds is a token
of the binding's repositories, which lives an hour, and which the owner and
editors can read, as they can every Secret there.

Before the App is installed, the repository's rulesets must protect what the
token could otherwise change. It has `contents: write`, and GitHub signs the
commits an App makes through the API, so a ruleset that only requires signed
commits does not stop it. On `holos-run/onyx-foss` that means a ruleset that
requires a pull request for `holos` and `holos-*`, and one that protects every
tag from creation, update and deletion. Only then turn `githubApp.enabled` on.

The App and its Secret are the platform owner's. Make a GitHub App with
Contents, Pull requests and Issues read and write, install it on the owner of
the repository, for that repository, and make its Secret, with the App's ID in
`$APP_ID`, the installation's in `$INSTALLATION_ID` and the private key's file
in `$KEY_FILE`:

```sh
kubectl -n seabank-prj-platform create secret generic item-agent-github-app \
  --from-literal=appId="$APP_ID" \
  --from-literal=installationId="$INSTALLATION_ID" \
  --from-file=privateKey="$KEY_FILE"
```

Then set `githubApp: enabled: true` in the binding, render and merge. Until
then the EgressPolicies name github.com and api.github.com with no
authentication, and the Harness sends no placeholder: kagent fails an
EgressPolicy whose Secret does not exist, which would leave the actor no way to
github.com at all, and GitHub refuses a request with a bad credential even for
a public repository. So the agent can clone a public repository and read the
API, and GitHub refuses its push and its pull request, which it reports and
stops on. Turning it on before `item-agent-github-app` exists leaves both
EgressPolicies failed until the ExternalSecrets have synced.

#### The model key

As Planboard's, the model key is the claim's own, in a Secret the owner makes
by hand, `item-agent-anthropic`, key `ANTHROPIC_API_KEY`:

```sh
kubectl -n $claim create secret generic item-agent-anthropic \
  --from-literal=ANTHROPIC_API_KEY="$KEY"
```

It is a standing Secret the claim's owner and editors can read, and kagent's
credential provider serves it to the claim's actors whatever their
destination. The end state is holos-api's credential provider, which also
checks that an actor's policy sends a credential only to the credential's host
and header; a `ModelConfig` or an `EgressPolicy` cannot name one of its
`ate-secret://` references until the kagent fork takes a change for it.

#### The item agent's image

kagent's stock `claude-harness` has `git` and `wget` and not `gh`, so without a
pin the agent pushes its branch and gives the developer GitHub's link to open
the pull request instead. `components/product-item-agent/Dockerfile` builds
the harness with `gh`, a release checked against its published checksum, and
nothing else: the agent edits a planning root's markdown by hand, so it needs
no `planboard`. The build takes no context, and fixes the timestamps and turns
the attestations off as Building the Planboard images, above, does:

```sh
ctx=$(mktemp -d)
export SOURCE_DATE_EPOCH=0
docker buildx build --target agent --platform linux/amd64 \
  --provenance=false --sbom=false \
  --output type=oci,dest=/tmp/item-agent.tar,rewrite-timestamp=true \
  -f components/product-item-agent/Dockerfile $ctx
```

On kagent's harness 1.0.1 and gh 2.107.0 it gave
`sha256:47e7183478f31127155c762d478684ce119d25ff0df35406a4d0c1e1f0c4bab0`, the
same with `--no-cache`. Push it to `quay.$domain/<claim>/item-agent` as
Planboard's push does, with `--output type=image,name=$image,push=false` and
`docker push`, once the claim's `Repository` `item-agent` exists, and set the
digest as the cluster's `pins.itemAgent.agent`. The Dockerfile's harness moves
with the cluster's `kagent.upstream.harnesses.claude`, as Planboard's does.

#### A run

Start a run from kagent's UI, as a member of the claim's owner or editor
group: chat with `<claim>-items` and give it the item, its slug, title and
plan, or, with `planboard` set, the item's slug. Or schedule one under
Scheduled runs, with the item in the prompt and an execution timeout above the
15 minutes kagent gives a run by default, since an item's clone, change, tests
and pull request can take longer.

In `stop` mode the agent stops after the pull request; the developer reviews
it, and starts the next run for the next item. In `continue` mode one run may
work several items, one branch and pull request each.

To check it, once the owner has made `item-agent-anthropic`:

```sh
kubectl -n $claim get agents                       # <claim>-items READY True
kubectl -n $claim get modelconfig,harness,agenttemplate,egresspolicy,workerpool
kubectl -n $claim get externalsecret item-agent-github   # with githubApp.enabled, SecretSynced
```

### The builder

A binding of `buildkit` (`products/buildkit.cue`) gives a claim an image
builder: BuildKit's `buildkitd` as one actor, `buildkitd`, in the claim's
atespace, of the microVM class (The microVM class, under Substrate, above), a
Kata guest on Cloud Hypervisor with a kernel of its own. `holos-run` on
shipyard is bound to it (`bindings/holos-run-buildkit.cue`), and that is the
builder Temporal will drive once its items land; nothing calls it yet. It
replaces a privileged pod and a Kata RuntimeClass, neither of which the
platform has: an actor may not be privileged, and Pod Security `baseline`
refuses a privileged pod in a claim's namespace.

`product-buildkit-<claim>` (`components/product-buildkit`) renders the claim's
public Quay repository `buildkit`, the private `buildkit-check`, a Sync hook `buildkit-<claim>` in
`ate-system` that makes the template, the actor and its egress policy through
Substrate's API on every sync, as Planboard's does (The board as an actor,
above), and a ConfigMap of the hook's revision, so a change to the hook syncs.
The template is `buildkitd-<digest12>-<spec8>-<root8>`: the image's digest,
a hash of the spec, and a hash of the cluster's private root, which the hook
reads from the `private-ca` ConfigMap, since the root is not in git. The hook
deletes the other templates of that shape. A claim bound to it renders, in
`project-<claim>`, the Organization's robot `builder`, with write on its
repositories, whose credential holos-controller writes into the claim's
namespace as the Secret `quay-builder`, under a ReferenceGrant there
(`pushRobot`, `products/products.cue`). An Organization has one robot, so a
claim that opts in to the Machines API, whose registry front has it, cannot
also be bound to the builder; its render fails with a sentence.

The builder's image is `moby/buildkit` at the cluster's `pins.buildkit`,
copied by the index's digest into the claim's repository, as the demo's
image is (Bringing Substrate up, above). Once per cluster, and after a bump,
before the merge that moves the pin. Nothing orders the copy before the hook:
on a fresh cluster the hook makes the template and the actor at the first sync,
and `product-buildkit-<claim>` reads Synced and Healthy, since an actor is not a
Kubernetes object, while the actor cannot start until the image is in Quay. The
copy, then the first wake, is the order. The robot `builder` has write on every
repository of the organization, `buildkit` included, so whoever holds its
Secret can delete or move the version's tag; the template names the digest,
which a moved tag does not change, but a deleted image stops the next cold
boot until it is copied again.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig claim=holos-run
digest=$(cd holos && cue export . -e "clusters.$cluster.pins.buildkit.digest" --out text)
version=$(cd holos && cue export . -e "clusters.$cluster.pins.buildkit.version" --out text)
export DOCKER_CONFIG=$(mktemp -d)
kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' > $DOCKER_CONFIG/root.pem
tok=$(kubectl -n seabank-prj-platform get secret quay-controller-token -o jsonpath='{.data.token}' | base64 -d)
printf '{"auths":{"%s":{"auth":"%s"}}}' "quay.$domain" \
  "$(printf '%s' "\$oauthtoken:$tok" | base64 -w0)" > $DOCKER_CONFIG/config.json
unset tok
SSL_CERT_DIR=$DOCKER_CONFIG docker buildx imagetools create \
  -t quay.$domain/$claim/buildkit:$version docker.io/moby/buildkit:$version@$digest
rm -rf $DOCKER_CONFIG; unset DOCKER_CONFIG
```

**buildkitd in the guest.** The guest's container runs as root with the
default capabilities, `AUDIT_WRITE`, `KILL` and `NET_BIND_SERVICE`, and the
template adds `SETUID`, `SETGID` and `SETFCAP`, three of the twelve an
ActorTemplate may add. It is not privileged, and no template may add
`SYS_ADMIN` (`internal/resources/validate.go` in the fork). Root without
`SYS_ADMIN` cannot mount, so rootful `buildkitd` starts but fails at the first
build step: `failed to mount /tmp/buildkit-mount...: [{Type:bind ...}]: ...
operation not permitted`. So the container's root starts `buildkitd` in a user
namespace of its own, with a mount and a cgroup namespace, and writes its ID
maps, uid and gid 0 to 65535 to themselves: `buildkitd` is root in the guest,
uid 0, with every capability in its own namespaces. Because the map is the
identity, that root acts on the guest's files as their mapped owners, root
included: `DAC_OVERRIDE`, `CHOWN` and `FOWNER` hold, in effect, over any file of
the guest owned by uid or gid 0 to 65535, and it may write its cgroup
namespace's control files. None of that reaches past the guest's kernel, the
boundary interview Q17 accepts, and nothing beyond the template's capabilities
holds outside the user namespace. Mapping uid 0 takes `SETFCAP`; without it the kernel
refuses the write (`write error: Operation not permitted`). In its namespaces it
mounts `cgroup2` over `/sys/fs/cgroup`, which the guest's container lacks and
runc needs (`runc run failed: no cgroup mount found in mountinfo`). That is
BuildKit's OCI worker in its rootless mode, with
`--oci-worker-no-process-sandbox`, which BuildKit allows only there (`can't
enable NoProcessSandbox without Rootless`).

**Builds are not isolated from each other.** With
`--oci-worker-no-process-sandbox` every build step runs in `buildkitd`'s PID
namespace and its uid 0 user namespace, with BuildKit's default capabilities. A
step can kill `buildkitd`, and can likely reach a concurrent step's root file
system through `/proc/<pid>/root`, and the native snapshotter's directories
under `/var/lib/buildkit`, so it can tamper with another build and with the
shared cache that later builds reuse. `buildkitd`'s gRPC on 1234 has no
authentication, and atenet-router lets every principal on its allowed list
reach every actor: the shim's gateway, machines-api, kagent's controller and
`kubectl ate proxy`'s `atenet-client`. So the builder is for trusted builds
only. Before untrusted input runs on it, such as a pull request's build, a
decision is needed, for example `--no-cache` for release builds, or one builder
per trust level.

The builder's snapshotter is `native`, which copies: overlayfs does not mount on the
guest's virtio-fs root. Builds are amd64, the hosts' E5-2670s; arm64 is the Flox
builds item's.

**The cache.** It is in the guest's root file system, `/var/lib/buildkit`,
which is an overlay on the microvm node's disk served over virtio-fs, so it
costs the node's 200 GiB and not the guest's memory. `buildkitd`'s garbage
collection holds it to `maxUsedSpace` 40 GB, keeping 40 GB of that disk free
(`Builder.cache`). A snapshot of the actor's root file system would carry the
cache to RustFS, whose volume is 50 GiB and also holds Quay's images: a MEMORY
snapshot of a builder with a 1.2 GB cache was 942 MiB there, 592 MiB of root
file system and 351 MiB of memory. So the template's snapshots keep volumes
alone (`SNAPSHOT_FIDELITY_VOLUMES`), and its one volume, an empty durable
directory at `/var/lib/builder-state`, is there because Substrate crashes an
actor it is asked to snapshot that has none (`no durable-dir or CSI volumes
found for a VOLUMES snapshot`). The same builder with the same 1.2 GB cache
then suspended in under a second to a snapshot of 1,289 bytes, and woke in 6
seconds with an empty cache. The design is a builder that is not suspended:
Substrate suspends nothing on its own, and the router wakes a suspended one.
Only a move to a new template, which the hook makes after a bump or a new root,
or an operator suspends it, and then the next build starts cold. The hook
suspends a running builder to move it with no check for a build in flight, so a
merge that changes the template fails any build running at that sync. Its golden
snapshot is off, so no snapshot is cut before the CRNG is ready (The microVM
class, above).

**The client.** `buildkitd` serves gRPC, plain, on 1234 in the guest, and its
debug server on 8080, whose `/debug/vars` is the wakeup probe. An actor is
reached only through atenet-router, and `kubectl ate proxy` tunnels TCP to any
port of it through the router's CONNECT listener, waking it if it is suspended;
the router carries a request whose content type is gRPC to the actor as HTTP/2.
So `buildctl` speaks to it as to any `buildkitd`. `kubectl ate proxy` takes a
pod certificate in `ate-system`, so this is a platform operator's path, not the
claim owner's. A route's ceiling of five minutes holds every RPC (`defaultRouteTimeout`
in the fork's router), so a build that takes longer fails there.

The builder holds no registry credential. Its client does: `buildctl` reads the
robot from its Docker config, and BuildKit asks the client for each token, so the
client fetches a token from Quay scoped to the push and gives `buildkitd` that,
and never the robot's token (`[auth] holos-run/<repository>:pull,push token for
quay.<domain>` in the build's output; `sharing credentials`, BuildKit's other
path, never appears). The guest's egress policy lets it reach the cluster's
Quay on 443 and nothing else, by TLS passthrough, and the guest verifies Quay
with the private root, which the hook puts in the template's environment and
`buildkitd.toml` names for that registry. Base images come from Quay too, until
an item widens the policy.

Substrate's path for an actor's secrets, egress credential injection, does not
work for a push to Quay, for two reasons, both seen on shipyard. The egress
gateway re-originates TLS against the public roots in its image, which do not
hold the cluster's private root: a request through an `https` rule for Quay
fails with `CERTIFICATE_VERIFY_FAILED ... unable to get local issuer
certificate` in `atenet-egress`'s log. And the gateway replaces the header on
every request that carries it, while Quay's registry API takes nothing but its
own bearer tokens: `Authorization: Basic` with the robot's or the controller's
token on `/v2/` gets `401 {"error": "Invalid bearer token format"}`, so a
gateway that injected the credential into the token request would also
overwrite every push's bearer token with it. So the credential stays with the
client.

To build and push from the laptop, with the robot from the claim's namespace and
the root trusted for the client's token request:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig claim=holos-run
kubectl ate proxy actor buildkitd -a $claim 1234:1234 &
export DOCKER_CONFIG=$(mktemp -d)
kubectl -n $claim get secret quay-builder -o jsonpath='{.data.\.dockerconfigjson}' | base64 -d > $DOCKER_CONFIG/config.json
kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' > $DOCKER_CONFIG/root.pem
SSL_CERT_DIR=$DOCKER_CONFIG:/etc/ssl/certs buildctl --addr tcp://127.0.0.1:1234 build \
  --frontend dockerfile.v0 --local context=. --local dockerfile=. \
  --output type=image,name=quay.$domain/$claim/<repository>:<tag>,push=true
rm -rf $DOCKER_CONFIG; unset DOCKER_CONFIG; kill %1
```

The robot writes every repository of the organization, those made later
too, but cannot make one: a push to a repository that does not exist gets `401
Unauthorized` on its first `HEAD`. So whatever pushes through the builder has
its repository rendered first, as the binding renders the private
`buildkit-check`, which the check pushes to with `<repository>` as
`buildkit-check`. `buildctl` is in the builder's image: `docker create` it and
copy `/usr/bin/buildctl` out, at the pinned version.

To check it, read the hook's log, then the actor and its policy:

```sh
kubectl -n ate-system logs job/buildkit-$claim   # template, actor, egress policy
kubectl ate get actors -a $claim                 # buildkitd, on the template the hook's log names
kubectl ate get egress-policy buildkitd -a $claim -o yaml
kubectl -n $claim get secret quay-builder        # kubernetes.io/dockerconfigjson
buildctl --addr tcp://127.0.0.1:1234 debug workers -v   # through kubectl ate proxy, above
```

`buildctl debug workers -v` names the worker's `oci.process-mode` as
`no-sandbox` and its snapshotter as `native`. After the cluster's root is
renewed in place (The private CA, above), sync `product-buildkit-<claim>` by
hand: the new root is a new template, which nothing compared in git shows.

## Render

From this directory, in a clone or worktree. A fresh one does not have the
tools at the versions `deploy/` is rendered with. `tools.sh` gets them, and
is run again after a pull that moves a tool's pin. The Substrate files the
render reads are committed (Substrate, above):

```sh
./tools.sh
./render.sh
git status deploy/
```

`tools.sh` installs holos, cue, helm and kubectl into `.tools/bin` at the
repository's root, which git ignores, each checked against its SHA-256, on
Linux x86_64 and arm64 and macOS arm64. The versions and checksums are in the
script and nowhere else. Tools installed another way do as well, when they
are on `PATH` at the same versions.

`render.sh` is `cue vet ./...` and `holos render platform`, after
`tools.sh check`: a tool that is missing or at another version stops it
before anything is rendered, and so does
a failed `cue vet`. On 2026-12-05, on a 16-core Linux machine, the vet took
26 seconds, the render 25 and `render.sh` 53 in all.
The render writes `deploy/holos.manifest.json`, which lists every file it
wrote with its SHA-256, and `deploy/holos.manifest.json.sha256`. The next
render prunes each file that manifest lists and that it does not write again,
such as the Hubble certgen Job whose name changes with the Cilium values, so
nothing removes `deploy/clusters` first. It prunes only once every component
has rendered: a failed render prunes nothing and leaves the manifest as it
was. holos prunes only what a manifest lists, so `render.sh` then fails on a
file in `deploy/` that the manifest does not list, such as one added by hand,
and names it: delete it, or make a component render it. Commit the result,
the manifest and its `.sha256` included; `deploy/` must be clean after a
render. CI's Render job
(`.github/workflows/ci.yaml`) runs the same two scripts, and fails a
pull request whose committed tree differs from its render. Argo CD syncs
what is committed on `main`, so a change reaches a cluster only with its
render. Render one component with
`holos render platform --selector component=cilium`, with `.tools/bin` on
`PATH` (`PATH=$(./tools.sh bin):$PATH`).

**cmd/render.** From the repository's root, `go run ./cmd/render` does what
`render.sh` does, step for step, into `deploy/`; `render.sh` stays, and CI
runs it. With a site directory, whose values are not in the checkout, it
renders that site's clusters outside it:

```sh
go run ./cmd/render --site-dir <site> --out <dir>   # or HOLOS_SITE_DIR=<site>
```

The site's CUE is under `<site>/cue/`, laid out as this module is: files of
package holos at its root, a cluster's pins in `cue/pins/<cluster>.cue`.
cmd/render takes only the `*.cue` files under `cue/`, at any depth, and
leaves out any other file there, such as a `README.md`. A site's CUE files
add to the module and replace none. A site says which clusters it sets the
values of with `site: clusters: ["<cluster>"]` in a file of package holos.
cmd/render copies the module, all of it but `deploy/`, to a temporary
directory, adds the site's CUE files there and renders only those
clusters, with `--write-to <dir>`. The copy has no link into `holos/`, so nothing holos
writes, not even a chart it pulls for a version a site pins, reaches the
checkout. It refuses a site directory in the git checkout, and an `--out` in
it, holding it, holding a link, or holding anything but a previous render.
After the render it fails when a file of a site's cluster holds an example
value, an RFC 5737 or RFC 3849 address or an RFC 2606 name, with the file and
the line. The check depends on the module's defaults for a site's values
being example values, such as `*"192.0.2.10" | string`, so that a value the
site leaves out renders as the example; it cannot find a default that is
not one. It does not read a
CustomResourceDefinition, whose upstream descriptions name example.com, or
names under `.invalid`, an upstream sentinel, or `.localhost`, a laptop
site's own zone. A CUE error in a site's file names it in `<site>/cue/`. The
header of `cmd/render/main.go` has the details.

**Two artifacts.** On a cluster that promotes from its own Quay (`Promotion`,
`components/promotion.cue`; marina), `go run ./cmd/render --cluster <cluster>`
renders that cluster into two OCI artifacts and pushes them to its
`candidates` organization, for the promote step to gate and copy to
`trusted` (`docs/promotion-registry.md`):

```sh
DOCKER_CONFIG=<dir with the candidates-render config.json> SSL_CERT_FILE=$root_ca \
  go run ./cmd/render --cluster marina [--site-dir <site>]
```

The components artifact is every file of the cluster's render but its
Argo CD Applications and AppProjects, at its path below
`deploy/clusters/<cluster>/`. A second render, with
`-t componentsDigest=<its digest>` (`argocd.cue`), renders the Applications
and AppProjects, claims' included, to sync it from `trusted` by that digest,
with no root Application, which bootstrap applies, and they are the apps
artifact. Without the tag, as in `render.sh`, CI and the committed tree,
every cluster syncs from git as before. The packaging is reproducible, so a
render of the same commit gives the same two digests. Both are pushed only
once both renders pass their checks, the apps artifact tagged before the
components artifact, with one tag that sorts in commit order,
`<commit count>-<commit time>-<hash>`; a tag that already names another
digest is refused, never moved. The digests are printed as JSON for the
attestation. It refuses a shallow clone, a checkout with any uncommitted
change or with an ignored file in `holos/`, and a site directory that is
not such a clean git checkout. The header of `cmd/render/main.go` has the
details.

**What a promoting cluster syncs.** marina's Argo CD syncs only its
`trusted` organization, since its cutover on 2026-12-08: the root
`argocd-apps` syncs the apps artifact at a digest, which its Kargo `Stage`
moves (Kargo, above), and every other `Application` syncs the components
artifact at the digest the apps artifact names. The committed render of the
cluster stays the git render, with the git root: it is what CI's Render job
checks, what the promote step's `committed-render` gate compares both
artifacts with, and the way back to git
([docs/bootstrap-and-break-glass.md](../docs/bootstrap-and-break-glass.md),
Back to git). Nothing on the cluster syncs it.

**Merge conflicts on the manifest.** Two branches that both change
`deploy/` both change `deploy/holos.manifest.json`, and a merge or rebase
stops on it and its `.sha256`. Never edit the manifest by hand, and never
delete it: a manifest with conflict markers fails the render, and without
one the render prunes nothing. Each side lists files the other does not, so
render once with each side's, before the merge is done: resolve the CUE,
then `git checkout --ours deploy/holos.manifest.json
deploy/holos.manifest.json.sha256` and `./render.sh`, then the same with
`--theirs` and `./render.sh` again, then `git add deploy/` and finish the
merge. holos's
[upgrade guide](https://github.com/holos-run/holos/blob/v0.108.1/doc/hugo/v1beta1/upgrade.md),
Merge conflicts, says the same.

Then check the render against ADR 0003's Service contract, as CI's Render
job does next:

```sh
go run ../cmd/contract-check deploy
```

It reads each cluster's tree under `deploy/clusters` and fails a webhook
configuration, conversion webhook or APIService that reaches its webhook by
`url:`, names a Service the tree does not hold, or one without a selector or
headless, or one whose selector matches no pod template or a pod template on
`hostNetwork`. A configuration with the `holos.run/contract-exception`
annotation is listed as an exception instead; none has one.

`holos/rendertest` holds Go tests over the committed tree for what the CUE
alone does not hold to, which CI's Go job runs with the rest of `go test
./...`: that every `WorkerPool` of the `microvm` class selects its nodes by
the class's admin label alone (The microVM class, under Substrate, above), and
that every cluster's local-path keeps its volumes in the directory the
workers' machine config makes (Storage, above), that tidepool's pods fit
its worker (below), and that every route on the ingress Gateway's shared
listener is in a namespace labelled for it and no claim's namespace is
(`TestSharedListenerNamespaces`, The ingress gateway, above). Four more,
`TestClaimSandboxClass`, `TestSiteData`, `TestClusterVariants` and
`TestClusterSource`, need `cue` and `holos`, which the Go job lacks, so they run only with
`RENDERTEST_TOOLS=1`, which CI's Render job sets in a step of its own after
the render; with the variable set, a missing tool fails them, and without it
they are skipped.

`TestClaimSandboxClass` adds a claim and its Planboard binding to a copy of the
module and expects `microvm` on treasury to fail `cue vet` and the renders of
`project-<claim>` and `product-planboard-<claim>`, with the claim, the class
and the cluster in the message, and `microvm` on marina and the default on
treasury to pass (A claim's runtime, under Projects, above).

`TestSiteData` adds a second site to a copy of the module, with a zone of
`localhost`, another email domain, two owners and the `rewrite` DNS variant,
and a cluster, a claim on it and a binding of `planboard`, and renders that
cluster whole. It reads the garage's owner, zone, resolver and Ceph cluster
from `sites.garage`, and expects no file of the cluster's tree to hold any of
them. It expects each owner to be a realm user, a member of the owner
group, a `kubectl` user and a Quay superuser, the derived emails to be in the
site's `emailDomain`, the planning agent's among them and not in the claim's
zone, and the Corefile to rewrite the cluster's hostnames and forward no zone.
It then expects `cue vet` to refuse a site with no `emailDomain`, no owner, no
`dns` variant or both, and a cluster whose `storage` is `ceph` on a site with
no `ceph`, whose `ceph-csi-rbd` render fails with the same sentence (Clusters,
above).

`TestClusterVariants` adds a cluster on `localPath`, `plain` and `hostPort`
(Variants, above), with a claim, and renders it whole. It expects no
`ceph-csi-rbd` and no `quay`, neither rendered nor an `Application`; no file
naming `ceph-rbd`, ceph-csi, `svc-quay-controller`, a `quay.holos.run` object,
RustFS's `quay` key or the gateway's `quay` host; no LB IPAM pool and no L2
policy; `local-path` the default class, with RustFS's volume on it; the
Gateway with no address and a `NodePort` Service on 30443 and 30080; atelet
given `--localhost-registry-replacement` with its plain registry's address
and port, and the claim's ConfigMap `project` naming the registry; and the
tree to pass `contract-check`. It then expects `cue vet` to refuse the cluster
without each union or with both arms of one, with `storage: ceph` on its site,
which has no Ceph, with a binding of `planboard`, whose component's render
fails with the same sentence, with a `serviceAccountIssuer` under its
`ingressDomain`, which its site's `dns: rewrite` would send to the gateway,
and with a plain registry on `localhost` that states no address.

`TestClusterSource` gives that cluster another source: a `fork.cue` with
another repository's URL, which the cluster names as `fork.repoURL`, another
revision and no signing keys (Argo CD, above). It renders the cluster whole
and expects every `Application`, the platform's and the claim's, to sync that
URL at that revision, every `AppProject` to name that URL alone and require
no `signatureKeys`, Argo CD's keyring to be empty, and no file to name
holos-run/distro or either of its keys. It renders tidepool's `argocd-apps`
with that `fork.cue` and without it, and expects the fork's URL alone at
`main` with no `signatureKeys`, and holos-run/distro's alone at `main` with
`upstream`'s two keys. It then expects `cue vet` to refuse
the cluster with no `source`, and one that names `fork.repoURL` in a module
with no `fork.cue`. The garage's clusters render unchanged, which the Render
job's check of `deploy/` holds to.

```sh
RENDERTEST_TOOLS=1 go test -v ../holos/rendertest
```

`TestTidepoolWorkerMemoryRequests` reads tidepool's committed tree and adds
up the memory requests of every pod on its worker: each workload at its
replicas, a DaemonSet once, native sidecars and init containers as the
scheduler counts them; the pods operators make from the render, the
CloudNativePG and Keycloak instances, the realm import's Job, the gVisor
workers and each Gateway's proxies at istiod's request; and an allowance for
a claim's waypoint and pods. A pod pinned to the control plane is left out.
It fails when the total is above the worker's allocatable, its `talosvm.json`
memory less the kubelet reservations in its `worker.yaml` and the eviction
margin in [Patches](../providers/talos/README.md#patches), 5490 MiB. On a
failure, and with `-v`, it logs every workload, largest first. Lower the
largest with tidepool's `sizing` when it fails. It also fails when a Keycloak
or istiod's gateway and waypoint requests state no memory, and on a kind it
has not classified as making pods or not.

`TestTidepoolPlainRegistry` reads tidepool's committed atelet, its registry
mirror and its `talosvm.json`, and fails unless the mirror's name is
`localhost:<port>`, its one endpoint `http://<address>:<port>` with no
fallback, atelet's rewrite that same address and port, and the address a
container's on tidepool's subnet, not the gateway's or a machine's (The plain
registry, above).

## Bootstrap Argo CD

A cluster is built with its webhooks failing closed from the start
(Admission webhooks, above). To rebuild one, follow Rebuilding a cluster, below,
which saves its state, tears it down and restores the state in this section.
Argo CD needs pod networking, and DNS to
reach GitHub, before it can sync anything, so a new cluster gets four
components by hand: `cilium`, `coredns`, `argocd` and the root
`Application` with its `AppProject`. It also gets `management-namespaces`
and the Ceph key in it (Storage, above), which no component renders. The
root then creates the `Application` of every component the cluster takes,
in registry order, waiting for each to be `Synced` and `Healthy` before the
next, and takes over the hand-applied components as it goes. Apply from a
checkout of `main`, since that is what Argo CD will sync, and from this
directory.

`d` is the directory the hand applies read. A cluster on git applies the
committed tree, which is what its Argo CD syncs:

```sh
d=deploy/clusters/$cluster/components
```

A cluster whose values are in a site directory ([A site of your
own](../docs/sites.md); in the garage, a cluster that
holos-run/garage-site lists in `site: clusters` of its `cue/site.cue`,
marina today) applies a render with the site directory instead, at the
site commit its first promotion will name: its committed tree holds example
addresses, and applying it would point Cilium at an example API server
and the load balancer at example pools. Render into a directory outside
the checkout, and remove it when the bootstrap is done, since it holds the
site's values. `site` names a clone of the site. Leave `HOLOS_SITE_DIR`
unset: `cmd/render` reads it as `--site-dir`, and refuses a plain render or
`--cluster` of a cluster the site does not list when it is set:

```sh
out=$(mktemp -d)
(cd .. && go run ./cmd/render --site-dir "$site" --out "$out")
d=$out/clusters/$cluster/components
```

Such a cluster promotes from its own `trusted` organization, never from
git, so it follows this section only as far as
[`docs/bootstrap-and-break-glass.md`](../docs/bootstrap-and-break-glass.md),
Bootstrap, says, which also says how a laptop gets the site, at which
commit, and how its signature is checked (Where the site is, there). Then:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
export TALOSCONFIG=~/.config/holos/talos/$cluster/talosconfig

kubectl apply --server-side --field-manager=argocd-controller -f $d/cilium/
kubectl -n kube-system rollout status ds/cilium
kubectl -n kube-system rollout status deploy/cilium-operator

kubectl apply --server-side --field-manager=argocd-controller -f $d/coredns/
kubectl -n kube-system rollout status deploy/coredns

# The namespace first: kubectl applies a directory's files in name order.
kubectl apply --server-side --field-manager=argocd-controller -f $d/argocd/namespace-argocd.yaml
kubectl apply --server-side --field-manager=argocd-controller -f $d/argocd/
kubectl wait --for=condition=Established crd/applications.argoproj.io crd/appprojects.argoproj.io
kubectl -n argocd rollout status deploy/argocd-repo-server
kubectl -n argocd rollout status sts/argocd-application-controller

# The management namespaces, which need nothing before them, and the Ceph
# key in the project, which nothing renders (Storage, above). The namespace
# files sort before the RoleBinding. The Secret is made, not applied: it is
# not in git, so no field manager of Argo CD's should own it. The key is
# read into a variable first, so a failed ssh writes nothing rather than an
# empty key.
kubectl apply --server-side --field-manager=argocd-controller -f $d/management-namespaces/
key=$(ssh root@$CEPH_HOST ceph auth get-key client.$ceph_user) && [ -n "$key" ] &&
printf %s "$key" |
  kubectl -n seabank-prj-platform create secret generic ceph-client-$ceph_user \
    --from-literal=userID=$ceph_user --from-file=userKey=/dev/stdin --dry-run=client -o yaml |
  kubectl label --local -f - app.kubernetes.io/managed-by=holos.run -o yaml |
  kubectl annotate --local -f - \
    'holos.run/share-roles=[{"principal":"/platform/owners","role":"owner"}]' -o yaml |
  kubectl create -f -
unset key
```

On a rebuild, restore the cluster's state now (Rebuilding a cluster, below). A
new cluster has none and skips this block. The command takes the cluster's own
kubeconfig, and creates any namespace it needs, `cert-manager` among them. On
a cluster without `kagent`, add `-skip seabank-prj-platform/anthropic-api-key`.

```sh
go run ../cmd/state restore -cluster "${cluster:?set cluster first}"
```

**Do not go on until it has exited cleanly, printing `Restored`, or `Nothing
restored` if you skipped every resource on purpose. The next block starts
cert-manager's path to a new root, so a restore that comes after it finds a
different root on the cluster and refuses.** Once that has happened, see What
goes wrong, under Rebuilding a cluster, below.

```sh
# The AppProject and the root alone: the root creates the other
# Applications wave by wave. Applying the whole directory would create them
# all at once, and they would sync in parallel.
kubectl apply --server-side --field-manager=argocd-controller \
  -f $d/argocd-apps/appproject-platform.yaml -f $d/argocd-apps/application-argocd-apps.yaml
kubectl -n argocd get applications -w
```

The `Application`s appear one at a time in registry order, and each reaches
`Synced` and `Healthy` within a few minutes. Every node, the control plane
included, turns `Ready` once its Cilium agent is up. Once
`private-ca-bundle` is `Healthy`, restart the server so it reads the private
root, which it needs to log in through Keycloak (Logging in, below): its
`private-ca` mount is optional because the server starts before
trust-manager writes the ConfigMap, and Go reads the trust pool only at
start.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n argocd rollout restart deploy/argocd-server
```

On a cluster that takes Kargo, restart the repo-server too. It starts
before the ConfigMap exists as well, and without the private root it
cannot pull an OCI source from the cluster's Quay:

```sh
kubectl -n argocd rollout restart deploy/argocd-repo-server
```

On a cluster that takes `substrate`, the root then waits on it until its
key pools exist: once its namespaces are synced, run the key pool commands
under Bringing Substrate up (Substrate, above). Its pods that project the
pools wait in ContainerCreating until then, so the Application stays
Progressing, and the root holds there without spending a retry. Run them
within ten minutes: a Deployment that has not progressed by then passes its
progress deadline and reports `Degraded`, and once `substrate`'s own sync
has ended, that fails the root's sync and starts its retries (below).

The root then waits on `quay`, ahead of the projects and any kagent, whose
credential is a platform secret made by `cmd/quay-bootstrap` against the
running Quay: once Quay's pod is up, run the steps under Bringing Quay up,
and patch the workers' trust and restart them with `talosvm restart`
(Trusting the root on the workers), both under Quay, above. Until then the
credential's `ExternalSecret`, and so `quay`, is `Degraded`: the root's sync
fails at `quay` and retries, and creates nothing after it until `quay` is
`Healthy`.

Last, on a cluster that takes it, comes `kagent`, which stays `Degraded`
until the Anthropic key is in, unless a binding runs an agent there and
`kagent` copies no key (Adding the Anthropic key, under kagent,
above); the platform secret can be written before `kagent` exists. The
root's sync retries 10 times, backing off from 5 seconds to 3 minutes. That
is about 17 minutes for the whole bootstrap, shared by every hand step that
leaves an `Application` `Degraded`: Quay's, the workers' trust, then kagent's
key. The early waves can spend some too: on cartography `gateway-api` read
`Degraded` for a few seconds after its first sync, and the root's count was
already 2 at `cert-manager`. A step that leaves one `Progressing`, as the key pools do for their
first ten minutes, spends none. Quay takes minutes to come up before its
steps can start, so the retries often run out at `quay`. If they run out,
the root stays `OutOfSync` until the next commit to `main`, and the
`Application`s after the one it stopped at are not created. Once the hand
steps are done, kagent's key included on a cluster that takes it, sync the
root again with the automated policy's prune and retry. This needs no `argocd` CLI:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n argocd patch app argocd-apps --type merge -p '{"operation":{
  "initiatedBy":{"username":"bootstrap"},
  "sync":{"prune":true,"syncOptions":["ServerSideApply=true"]},
  "retry":{"limit":10,"backoff":{"duration":"5s","factor":2,"maxDuration":"3m"}}}}'
kubectl -n argocd get app argocd-apps   # Synced Healthy
```

The hand applies use Argo CD's own field manager, `argocd-controller`, so
Argo CD's first sync finds itself the objects' only manager. Under any other
name the hand applies would go on co-owning every field, and a field later
removed from a manifest would stay on the cluster. Applying another
component by hand, while Argo CD cannot sync, works the same way: its
namespace file first, then its directory, in registry order (`registry.cue`
says what each needs before it).

Argo CD manages itself, `cilium` and `coredns`, so a bad commit to any of the
three can cut its own path to GitHub; recover by applying them by hand as
above from a fixed checkout, rendered with the site directory for a cluster
whose values are in one.

A cluster that promotes, whose Argo CD syncs its own Quay's `trusted`
organization rather than git, bootstraps differently from the root on: it
applies what Quay needs by hand, promotes its first artifacts by
break-glass, and applies a root on the apps artifact.
[`docs/bootstrap-and-break-glass.md`](../docs/bootstrap-and-break-glass.md)
has those steps, and how a fix reaches such a cluster when shipyard, its
Temporal or the render worker is down: break-glass, a direct pin of the
root, and rollback.

A bootstrap that rendered with the site directory removes the render once
it is done, since it holds the site's values:

```sh
rm -rf "${out:?}"
```

### Rebuilding a cluster

Control plane lost, workers and Ceph intact, and the cluster has snapshots: [restore
etcd](../providers/talos/README.md#restoring-etcd-from-a-snapshot). Otherwise, rebuild.

A rebuild destroys a cluster's VMs and brings up a new cluster with the same
name. Git brings nearly everything back. What it cannot bring back is the
cluster's state, the things the cluster holds that a rebuild cannot make again
or read from somewhere else. Today that is two Secrets:

| State | Why it needs saving |
| --- | --- |
| `cert-manager/private-ca-root` | The private root is generated in the cluster and never enters git. A new one means trusting it again on the laptop and the claude VM. |
| `seabank-prj-platform/anthropic-api-key` | A person typed it into the Secrets Manager. |

The Ceph key is not state, since Ceph keeps it and the bootstrap reads it
again. Every other generated Secret, the Keycloak passwords among them, is
made anew, so `jeff`'s password changes (Logging in, below), and so does every
person's, `seabank-user-<username>` (People, below).

`cmd/state` carries the state across. `state save` writes it, encrypted, to
`~/$cluster-state.json.gpg`, and `state restore` puts it on the new cluster.
A rebuild is these steps, in this order, from the repository's root on the
claude VM unless a step says otherwise:

1. **Open an `attach-gpg` tmux pane, and set the variables.** Both verbs need
   the secret key unlocked: `state save` decrypts what it wrote before it
   installs the file, and `state restore` decrypts it. Set all five variables
   under Before you start. The file is encrypted to the key that signs your
   commits, `git config user.signingkey`, or to `-recipient`.
2. **Save, as the last step before destroying the cluster.** Tearing a cluster
   down, below, has the command at the point it belongs: after everything else
   that needs the cluster, right before `talosvm destroy -yes`. Anything that
   changes on the cluster after it is lost. Do not destroy anything until it
   has printed `Saved`.
3. **Destroy the cluster.** The rest of Tearing a cluster down, below.
4. **Bring the cluster up.** Adding a cluster, above, steps 8 and 9, in the
   order they are written.
5. **Restore, inside step 9.** Bootstrap Argo CD, above, has the command at the
   point it belongs: after the management namespaces and the Ceph key, and
   before the root `Application`. Do not apply the root until it has exited
   cleanly, printing `Restored`, or `Nothing restored` if you skipped every
   resource on purpose.
6. **Check the root came through.** Once `private-ca-bundle` is `Healthy`,
   compare the root the cluster serves with `$root_ca`, the copy exported the
   last time the root was new (The private CA, above). Neither verb writes that
   file, so the two agreeing means the cluster has the root your clients trust.

   ```sh
   export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
   kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' |
     openssl x509 -noout -subject -fingerprint -sha256
   openssl x509 -in "$root_ca" -noout -subject -fingerprint -sha256
   ```

   Different means cert-manager made a new root, or the state file held the
   wrong one (What goes wrong, below). Comparing with the fingerprint
   `state restore` printed proves less: that came from the file, so it shows
   the restore took effect, not that the file held the right root.

7. **Finish Adding a cluster, from step 10.** The restore changes three of its
   steps:

   | Step | With the state restored |
   | --- | --- |
   | 10, Trust the new root | Restart `argocd-server`. Export nothing: the laptop and the claude VM keep the root they trust. |
   | 13, The workers' trust | Still needed. The patch went with the old nodes. `talosvm trust -cluster $cluster` does it for every node (The cluster's private root, in the Talos README). |
   | 15, The Anthropic key | Skipped if `state restore` listed the key as created or left as is: `kagent/kagent-anthropic` copies it. If it skipped the key, enter it here, even where a binding runs an agent and `kagent` copies no key, since `state save` requires it. |

   `talosvm trust` leaves the root it patched on in `trusted-roots.yaml` in
   the cluster's Talos state directory, and `gen` puts that file on every
   node it generates a config for, printing the root's fingerprint. A state
   directory kept across the rebuild still holds it: with the root restored
   it is the right one, but where the rebuild makes a new root, remove the
   file before `talosvm up` and run `talosvm trust` once the new root is
   there, or the nodes carry the old root as well.

8. **Keep the file.** `~/$cluster-state.json.gpg` holds the cluster's root key.
   It stays on the claude VM beside the only secret key that opens it, so
   losing the VM loses both: a copy of the file and an export of the key
   somewhere else are yours to make.
9. **Start the snapshots again.** On a cluster whose timer Tearing a cluster
   down disabled, enable it with the install block under [Installing the
   timer](../providers/talos/README.md#installing-the-timer).

Every resource is required, and a missing one fails the verb and writes
nothing. `-skip <namespace>/<name>`, repeatable, on both verbs, is the only way
past that, and each verb prints what it skipped:

- A cluster without `kagent` has no Anthropic key, so it passes `-skip
  seabank-prj-platform/anthropic-api-key` to both verbs.
- A rebuild that changes the cluster's domain wants a new root, since the
  root's subject and name constraints come from it. Pass `-skip
  cert-manager/private-ca-root` to `state restore`, and do steps 10 and 13 of
  Adding a cluster as for a new cluster.
- A rebuild that changes the brand wants a new root for the same reason, and
  moves the platform namespace too, so the saved key belongs to a namespace
  nothing reads. Name the old namespace as saved, and skip both: `state restore
  -platform-namespace seabank-prj-platform -skip cert-manager/private-ca-root
  -skip seabank-prj-platform/anthropic-api-key`. It prints `Nothing restored`,
  which here is right. Do steps 10 and 13 as for a new cluster, and enter the
  key by hand at step 15.

After either, the file holds the old root, so the next `state save -force`
refuses: move the file aside yourself first.

#### What goes wrong

- **The save says the file exists.** On a cluster that was restored from that
  file, or saved to it before, pass `-force`. No save deletes a file: the old
  one stays as `~/$cluster-state.json.gpg.<UTC timestamp>`. `-force` refuses if
  the file cannot be decrypted, or if it holds a different root from the
  cluster's. That refusal means the cluster was rebuilt without a restore, and
  the file holds the root your clients trust: do not save, and follow the root
  recovery below. To take the cluster's new root on purpose, move the file
  aside yourself, then save.
- **The save cannot decrypt what it wrote.** The key is locked or the file is
  encrypted to a key that is not yours. It installs nothing. Run it in an
  `attach-gpg` pane, and check `-recipient`.
- **A resource is missing.** The save names it and writes nothing. Fix it, such
  as by entering the Anthropic key, or skip it by name if the cluster really
  does not have it.
- **The root was applied before the restore. Tear down WITHOUT saving.** The
  existing file holds the good root, and this cluster holds a new one, so there
  is nothing here to keep. cert-manager has signed certificates from the new
  root, and `state restore` refuses. Follow Tearing a cluster down, below, and
  leave out its save block. Then bring the cluster up from step 8 of Adding a
  cluster, and restore the existing file inside step 9. Do not reach for
  `state restore -force`: it swaps the root under certificates already signed
  by the other one, and cert-manager does not reissue them.
- **Someone entered the key before the restore.** `state restore` refuses a
  Secret with different data. Delete it to restore the saved one, or skip it to
  keep the one on the cluster. A rerun leaves identical Secrets alone.

### Tearing a cluster down

On a cluster that has [etcd
snapshots](../providers/talos/README.md#etcd-snapshots), stop its timer first,
and move its snapshots aside, since none of them fits a rebuilt cluster.
`<snapshot storage path>` is the mount the snapshots are written to,
`ETCD_SNAPSHOT_MOUNT` of `providers/talos/etcd-snapshot.sh`:

```sh
systemctl --user disable --now etcd-snapshot@${cluster:?set cluster first}.timer
mv <snapshot storage path>/backups/etcd/${cluster:?} <snapshot storage path>/backups/etcd/$cluster.old-$(date +%FT%H%M)
```

Destroying the VMs leaves two things behind. `talosvm gen` reuses a
`secrets.yaml` it finds, so the state directory must move aside for the new
cluster to get new secrets. Its RBD images also stay in the cluster's Ceph
pool, because nothing deletes the PersistentVolumes. Each image is named in
its PV, so list the images while the cluster still answers, then remove them
once the VMs are gone. From the repository's root:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
images=$(kubectl get pv -o jsonpath='{range .items[*]}{.spec.csi.volumeAttributes.imageName}{"\n"}{end}')
echo "$images"   # csi-vol-..., one per volume

set -a; . ~/.config/holos/proxmox.env; set +a
go run ./providers/talos/cmd/talosvm destroy -cluster "${cluster:?set cluster first}"   # prints the calls only
```

The cluster still answers here, and this is the last time it will. Save its
state now, as the last step before destroying it, in an `attach-gpg` pane
(Rebuilding a cluster, above). A cluster that is going for good, with nothing
to carry over, skips this block. On a cluster without `kagent`, add `-skip
seabank-prj-platform/anthropic-api-key`.

```sh
go run ./cmd/state save -cluster "${cluster:?set cluster first}"
```

**Do not go on until it has printed `Saved`. Anything it did not save is lost
with the VMs.**

```sh
go run ./providers/talos/cmd/talosvm destroy -cluster "${cluster:?set cluster first}" -yes
mv ~/.config/holos/talos/$cluster ~/.config/holos/talos/$cluster.old-$(date +%FT%H%M)

# printf, so zsh splits the list too.
for i in $(printf '%s\n' "$images"); do ssh root@$CEPH_HOST rbd rm --no-progress "${ceph_pool:?set ceph_pool first}/$i"; done
ssh root@$CEPH_HOST rbd ls "${ceph_pool:?set ceph_pool first}"   # empty: the pool is the cluster's alone
```

`rbd rm` refuses an image that still has a watcher. A destroyed VM's watch
expires within about 30 seconds, so retry once if it refuses. Keep the old
state directory until the new cluster is up, then delete it, since it holds
the old cluster's secrets. The new cluster comes up by Adding a cluster, above,
from step 8, with `state restore` inside step 9 (Rebuilding a cluster, above),
which brings the private root back. Without it the root is new (The private
CA, above). The pool and the Ceph user stay, so a rebuild keeps both, and the
key.

### Logging in

Through Keycloak, as a member of `/platform/owners`, which the `argocd-rbac-cm`
policy makes `role:admin`: in a browser at
`https://argocd.$domain`, **Log in via Keycloak**, or with the
CLI, `argocd login argocd.$domain --grpc-web --sso`, which
opens a browser and listens on `localhost:8085`. Argo CD's `oidc.config` names
the realm's issuer, the public client `argocd` with PKCE and the scopes
`openid profile email groups`, and no secret (The realm, above). The server
checks Keycloak's certificate against the private root without it being in
git: it mounts the namespace's `private-ca` ConfigMap and adds it to Go's
system trust with `SSL_CERT_DIR`, so `oidc.config` has no `rootCA`. Groups are
matched by full path, leading slash included. The one other role is a bound
claim's `owner`, in the claim's `AppProject`, which its owner group logs in to
the same way and which reaches the claim's own `Application` alone (Owners in
Argo CD, above). Nobody else from Keycloak gets a role.

That member is the garage's one owner (`sites.garage.owners`, `clusters.cue`),
`jeff` (`jeff@bank.internal`), a `User` in `keycloak` that the platform
controller makes and puts in `/platform/owners` (The realm,
above). Log in as `jeff`, with the generated password from the `keycloak`
namespace:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n keycloak get secret seabank-user-jeff -o jsonpath='{.data.password}' | base64 -d; echo
```

Argo CD's **User Info** page, or `argocd account get-user-info`, then shows
`/platform/owners` under Groups, with the leading slash.

Or as the local `admin`, kept until the milestone's login through Keycloak
has passed, once the laptop trusts the private root (The private CA,
above). The gateway serves HTTP/1.1 to the server, so the CLI needs
`--grpc-web`; without it the CLI warns and falls back to it.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
argocd login argocd.$domain --grpc-web --username admin --password \
  "$(kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d)"
argocd app list
```

Without the gateway, as during a bootstrap, a port-forward reaches the
server, which serves plain HTTP:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n argocd port-forward svc/argocd-server 8080:80 &
argocd login localhost:8080 --plaintext --username admin --password ...
```

### Syncing

From then on a cluster changes through `main`. Within 30 seconds of a merge
Argo CD sees the new head, checks its signature, and syncs every
`Application` whose directory changed; the root creates the `Application` of
a component new to the registry. A change made on the cluster by hand is
reverted. To sync at once, or to see why something did not:

```sh
argocd app sync argocd-apps    # the root: new and changed Applications
argocd app sync cert-manager   # one component
argocd app get cert-manager    # conditions, and the last sync's result
```

A manual sync checks the signature too.

### Taking objects over from the hand applies

A cluster built before Argo CD, as the first garage cluster was, had every
component applied by hand with field manager `holos`. A cluster built from
scratch with Argo CD, as `treasury` is, has nothing to take over. Argo CD
takes those objects over without a conflict: its server-side apply forces conflicts, and its manifests are
the hand applies' manifests, so the two managers share each field. The
exceptions are atomic fields the API server fills in, such as a
NetworkPolicy's `ingress` rules or a `fieldRef`, which pass to
`argocd-controller` alone. The only change Argo CD makes is its tracking
annotation, which bumps each Deployment's `generation` without a rollout.

`holos` would still co-own the rest, so once every `Application` is
`Synced`, remove `holos` from each object's managed fields. This changes
ownership only, never a value; the `test` refuses the patch if the entry
moved, and objects Argo CD has not applied are skipped:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
for f in $d/*/*.yaml; do
  i=$(kubectl get -f $f --show-managed-fields -o json 2>/dev/null | jq '
    if any(.metadata.managedFields[]; .manager == "argocd-controller")
    then .metadata.managedFields | map(.manager == "holos") | index(true)
    else null end')
  [ -n "$i" ] && [ "$i" != null ] || continue
  kubectl patch -f $f --type=json -p "[
    {\"op\": \"test\", \"path\": \"/metadata/managedFields/$i/manager\", \"value\": \"holos\"},
    {\"op\": \"remove\", \"path\": \"/metadata/managedFields/$i\"}]"
done
```

### Taking CoreDNS over from Talos

A cluster created before `KubeCoreDNSConfig` was disabled still has Talos's
CoreDNS, recorded in Talos's manifest inventory
(`kube-system/talos-bootstrap-manifests-inventory`). Applying this component
over it fails on the Deployment's immutable selector, and a later
`talosctl upgrade-k8s` would prune the platform's objects of the same names:
it deletes any object in its inventory that carries no inventory annotation.
Switch over once, before applying the `coredns` component, from the
repository root:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
export TALOSCONFIG=~/.config/holos/talos/$cluster/talosconfig
# 1. Disable Talos's CoreDNS (the patch is already in controlplane.yaml).
set -a; . ~/.config/holos/proxmox.env; set +a
go run ./providers/talos/cmd/talosvm gen -cluster $cluster
go run ./providers/talos/cmd/talosvm apply -cluster $cluster

# 2. Remove Talos's objects and their inventory entries. This is what
#    `talosctl upgrade-k8s` would do, without touching the control plane.
kubectl -n kube-system delete deployment/coredns configmap/coredns \
  serviceaccount/coredns service/kube-dns
kubectl delete clusterrole/system:coredns clusterrolebinding/system:coredns
kubectl -n kube-system patch configmap talos-bootstrap-manifests-inventory --type=json -p '[
  {"op":"remove","path":"/data/_system__coredns_rbac.authorization.k8s.io_ClusterRole"},
  {"op":"remove","path":"/data/_system__coredns_rbac.authorization.k8s.io_ClusterRoleBinding"},
  {"op":"remove","path":"/data/kube-system_coredns__ConfigMap"},
  {"op":"remove","path":"/data/kube-system_coredns__ServiceAccount"},
  {"op":"remove","path":"/data/kube-system_coredns_apps_Deployment"},
  {"op":"remove","path":"/data/kube-system_kube-dns__Service"}]'

# 3. Check that upgrade-k8s no longer touches CoreDNS.
talosctl upgrade-k8s --to 1.37.1 --dry-run 2>&1 | grep -iE 'coredns|kube-dns' || echo clean
```

Running `talosctl upgrade-k8s` for real in place of step 2 also works: it
prunes Talos's CoreDNS objects and their inventory entries itself, but it
also restarts the control plane components. A cluster created with the patch
in place never has Talos's CoreDNS and needs none of this.

## Check

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n argocd get applications   # every one Synced and Healthy
kubectl get nodes
kubectl -n kube-system exec ds/cilium -c cilium-agent -- cilium-dbg status
kubectl get ciliumloadbalancerippools

kubectl create ns $cluster-test
kubectl -n $cluster-test run dnstest --image=docker.io/nicolaka/netshoot:v0.14 \
  --restart=Never --command -- sleep 3600
kubectl -n $cluster-test exec dnstest -- dig +search kubernetes.default A
kubectl -n $cluster-test exec dnstest -- dig +short @10.96.0.10 test.$domain A   # the gateway's address, <gateway address>
kubectl -n $cluster-test exec dnstest -- dig @10.96.0.10 test.bank.internal A | grep status       # NXDOMAIN, in no cluster's subdomain
kubectl -n $cluster-test create deployment echo \
  --image=registry.k8s.io/e2e-test-images/agnhost:2.53 -- /agnhost netexec --http-port=8080
kubectl -n $cluster-test expose deployment echo --type=LoadBalancer --port=80 --target-port=8080
kubectl -n $cluster-test get svc echo   # EXTERNAL-IP from the range after the gateway's, never the gateway's own
curl http://<external-ip>/hostname   # from the garage network
kubectl delete ns $cluster-test
```

On a cluster that has [etcd
snapshots](../providers/talos/README.md#etcd-snapshots), which is marina alone,
the newest one's name and age, from the repository's root on the claude VM. It
fails past 48 hours, or when there is none, it is not whole or the export is
not mounted. The mount is the site's, set in the cluster's drop-in in the site
directory, which `HOLOS_SITE_DIR` names; the script has no default for it:

```sh
eval "$(grep -o 'ETCD_SNAPSHOT_MOUNT=.*' "$HOLOS_SITE_DIR/clusters/$cluster/systemd/etcd-snapshot@$cluster.service.d/cluster.conf")"
ETCD_SNAPSHOT_MOUNT=$ETCD_SNAPSHOT_MOUNT providers/talos/etcd-snapshot.sh check $cluster
```

CoreDNS's metrics show which upstream answered: a `bank.internal` query is
counted against `to="<LAN resolver>:53"`, anything else against host DNS,
`to="169.254.116.108:53"`:

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n $cluster-test exec dnstest -- curl -s http://<coredns pod IP>:9153/metrics |
  grep proxy_request_duration_seconds_count
```

The private CA: a `Certificate` in a namespace outside `PrivateCA.requesters`
is denied by `deny-all` (Approval, above), and a certificate the issuer did sign
chains to the root in the namespace's bundle, within its name constraints.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl create ns ca-test
kubectl -n ca-test get configmap private-ca   # trust-manager's copy of the root
kubectl -n ca-test apply -f - <<EOF
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: test}
spec:
  secretName: test-tls
  dnsNames: [test.ca-test.$domain]
  issuerRef: {group: cert-manager.io, kind: ClusterIssuer, name: private-ca}
EOF
until kubectl -n ca-test get certificaterequest test-1 >/dev/null 2>&1; do sleep 1; done
kubectl -n ca-test wait --for=condition=Denied certificaterequest/test-1 --timeout=30s
t=$(mktemp -d)
kubectl -n istio-ingress get secret wildcard-tls -o jsonpath='{.data.tls\.crt}' | base64 -d > $t/leaf.pem
kubectl -n ca-test get configmap private-ca -o jsonpath='{.data.ca\.crt}' > $t/root.pem
openssl verify -CAfile $t/root.pem $t/leaf.pem
kubectl delete ns ca-test
```

Storage: `ceph-rbd` the only default class, the driver's pods on the
workers only, and a volume written on the first worker read back on the last,
its image in the pool while the claim exists and gone once it is deleted.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl get sc                             # ceph-rbd (default), local-path
kubectl -n ceph-csi-rbd get pods -o wide   # a nodeplugin and a provisioner on each worker
kubectl create ns storage-test
kubectl -n storage-test apply -f - <<'EOF'
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: rbd}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 1Gi}}}
EOF
# pod <name> <node> <command>: a pod on that node with the claim at /data.
pod() {
  kubectl -n storage-test apply -f - <<EOF
apiVersion: v1
kind: Pod
metadata: {name: $1}
spec:
  nodeName: $2
  containers:
  - name: c
    image: docker.io/library/busybox:1.37.0
    command: [sh, -c, '$3; sleep 3600']
    volumeMounts: [{name: d, mountPath: /data}]
  volumes: [{name: d, persistentVolumeClaim: {claimName: rbd}}]
EOF
}
workers=$(kubectl get nodes -l '!node-role.kubernetes.io/control-plane' --no-headers -o custom-columns=:.metadata.name)
pod writer "$(echo "$workers" | head -1)" 'hostname > /data/x'
kubectl -n storage-test wait --for=condition=Ready --timeout=2m pod/writer
ssh root@$CEPH_HOST rbd ls $ceph_pool           # csi-vol-...
kubectl -n storage-test delete pod writer
pod reader "$(echo "$workers" | tail -1)" 'cat /data/x'
kubectl -n storage-test wait --for=condition=Ready --timeout=2m pod/reader
kubectl -n storage-test logs reader        # writer, the pod that wrote it on the first worker
PV=$(kubectl -n storage-test get pvc rbd -o jsonpath='{.spec.volumeName}')
kubectl delete ns storage-test
kubectl wait --for=delete --timeout=2m pv/$PV   # the image goes with the PV
ssh root@$CEPH_HOST rbd ls $ceph_pool           # the csi-vol-... above is gone; the platform's own volumes stay
```

LoadBalancer addresses answer TCP and UDP on the Service's ports only; they
do not answer ping, and a connection to any other port is dropped, not
refused.

Istio and the gateway: the node agents on the workers only, every webhook
failing closed by its Service, the gateway at its pinned address, and hello
answering through it with a certificate that chains to the root, from the
garage network and from a pod. Until the private zone has its wildcard,
`--resolve` stands in for it.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
kubectl -n istio-system get pods -o wide        # istiod, and istio-cni-node and ztunnel on each worker
kubectl get validatingwebhookconfiguration istio-validator-istio-system \
  -o jsonpath='{.webhooks[0].failurePolicy} {.webhooks[0].clientConfig.service.name}{"\n"}'   # Fail istiod
kubectl -n istio-ingress get gateway ingress     # ADDRESS <gateway address>, PROGRAMMED True
gw=$(kubectl -n istio-ingress get gateway ingress -o jsonpath='{.spec.addresses[0].value}')   # the pinned address
kubectl get ciliumloadbalancerippools            # $cluster: 0 available; $cluster-general: none CONFLICTING
kubectl get httproute -A                         # argocd, hello, https-redirect
kubectl get tlsroute -A                          # k8s, and ate with substrate-shim
kubectl get validatingwebhookconfiguration,mutatingwebhookconfiguration \
  -o custom-columns='NAME:.metadata.name,FP:.webhooks[*].failurePolicy,SVC:.webhooks[*].clientConfig.service.name'   # Fail everywhere, every one a Service

kubectl -n default get configmap private-ca -o jsonpath='{.data.ca\.crt}' > /tmp/root.pem
curl --resolve hello.$domain:443:$gw --cacert /tmp/root.pem https://hello.$domain/
curl -sI --resolve hello.$domain:80:$gw http://hello.$domain/   # 301 to https
curl -s --resolve argocd.$domain:443:$gw --cacert /tmp/root.pem https://argocd.$domain/api/version

kubectl create ns gw-test
kubectl label ns gw-test istio.io/dataplane-mode=ambient
kubectl -n gw-test run curl --image=docker.io/curlimages/curl:8.11.1 --restart=Never \
  --overrides='{"spec":{"containers":[{"name":"curl","image":"docker.io/curlimages/curl:8.11.1","command":["sleep","3600"],"volumeMounts":[{"name":"ca","mountPath":"/ca"}]}],"volumes":[{"name":"ca","configMap":{"name":"private-ca"}}]}}'
kubectl -n gw-test wait --for=condition=Ready pod/curl
kubectl -n gw-test exec curl -- curl -s --cacert /ca/ca.crt \
  --resolve hello.$domain:443:$gw https://hello.$domain/
kubectl -n gw-test exec curl -- curl -s http://hello.hello/   # pod to pod over HBONE
kubectl -n istio-system logs ds/ztunnel | grep 'connection complete'   # one ztunnel's; src.identity and dst.identity
kubectl delete ns gw-test
```

hello answers with the request it received: `X-Forwarded-Proto: https`, and
`RemoteAddr` the gateway pod's address, which ztunnel preserves.

The gateway's reserved address: another Service never gets it, even asking
for it, and the gateway's Service comes back at it after a delete, which
istiod answers by recreating it.

```sh
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
gw=$(kubectl -n istio-ingress get gateway ingress -o jsonpath='{.spec.addresses[0].value}')   # the pinned address
kubectl create ns lb-test
kubectl -n lb-test create service loadbalancer t1 --tcp=80:8080   # an address after the gateway's
kubectl -n lb-test create -f - <<EOF
{"apiVersion": "v1", "kind": "Service", "metadata": {"name": "t30"},
 "spec": {"type": "LoadBalancer", "loadBalancerIP": "$gw", "ports": [{"port": 80}]}}
EOF
kubectl -n lb-test get svc t30 -o jsonpath='{.status.conditions[0].reason}{"\n"}'   # pool_selector_mismatch
kubectl -n istio-ingress delete svc ingress-istio
kubectl -n istio-ingress get svc ingress-istio   # EXTERNAL-IP <gateway address> again
kubectl delete ns lb-test
```

On a fresh cluster, `cilium-dbg status` can report `Cluster health: 2/3`
for the first probe round, about two minutes: an agent probes a node's health
endpoint before that endpoint is up. Wait for the next round before reading
it as a fault.

## The control plane's mirror pods

While the control plane was `NotReady`, before its Cilium agent ran, the node
lifecycle controller treated it as a failed node once the workers were
`Ready`: it added the `node.kubernetes.io/not-ready:NoExecute` taint and,
after the default 300-second toleration, evicted the mirror pods of
kube-apiserver, kube-controller-manager and kube-scheduler, which the kubelet
recreated about every five minutes. With the agent on the control plane the
node is `Ready` and the mirror pods stay. If they cycle `Terminating` again,
the control plane has gone `NotReady`: check its `cilium` pod first.
