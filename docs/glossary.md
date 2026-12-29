---
weight: 50
---

# Glossary

Terms the distro's documents use with a meaning of their own: the garage's names, the platform's,
and Agent Substrate's. A term used the ordinary Kubernetes, Istio or Talos way is not listed. The
details live in [holos/README.md](../holos/README.md), linked from each entry.

## Sites and clusters

**site**
: A place clusters run, `sites.<name>` in `holos/clusters.cue`: its private DNS zone, the domain of
  the emails the platform derives (`emailDomain`), the platform's people there (`owners`), how a
  pod resolves the zone (`dns`, forwarded to the site's resolvers or rewritten in the cluster) and
  its Ceph cluster, if it has one ([Clusters](../holos/README.md#clusters)). A site of your own
  keeps its real values in a private site directory ([A site of your own](sites.md)).

**variant**, **a cluster's variants**
: One of the three unions every cluster states in `holos/clusters.cue`, with no default: `storage`
  (`ceph`, the site's Ceph with the cluster's pool and user, or `localPath`, a node's own disk),
  `registry` (`quay`, the platform's own Quay, or `plain`, a registry at a host the platform does
  not run) and `ingress` (`loadBalancer`, a block of the site's address range, or `hostPort`, a
  NodePort on pinned ports, for a provider to publish on the host). The garage's clusters are on
  `ceph`, `quay` and `loadBalancer`; a laptop cluster, Talos in Docker, is on the other three,
  `localPath`, `plain` and `hostPort`. A cluster's variants decide which components it takes: a
  cluster on `plain` takes no Quay, and on `localPath` no Ceph CSI driver
  ([Variants](../holos/README.md#variants)).

**laptop**
: The site of the laptop clusters, tidepool and tidepool-large, `sites.laptop` in `holos/clusters.cue`. Its zone is
  `localhost`, which browsers and curl resolve to the loopback themselves, and its email domain
  `example.com`, both reserved names, so the committed render serves every newcomer unchanged. It
  has no resolver, so CoreDNS answers its names in the cluster (`dns: rewrite`), no Ceph, and one
  owner, the sample admin `admin@example.com`, whose password the cluster generates
  ([tidepool](../holos/README.md#tidepool)).

**coast**
: The site of the example cluster, estuary, `sites.coast` in `holos/clusters.cue`. Its zone is
  `example.internal`, and its resolver, Ceph and people are examples too.

**estuary**
: The example cluster, on the site `coast`, which nobody runs. It has every part of the
  foundation, and the tests of the foundation read its committed render
  ([The example cluster](../holos/README.md#the-example-cluster)).

**garage**
: The site the distro runs in: a few Proxmox hosts on a private network, with a router
  as its resolver. Its data, `sites.garage`, is in its site directory, with its clusters
  ([How the garage does it](sites.md#how-the-garage-does-it)).

**treasury**
: The garage's first Talos cluster, rebuilt on 2026-12-12 for the demos: one control plane node
  and three general workers of 32 GiB, whose disks are on SSD. It takes marina's demo stack,
  Substrate, kagent, ToolHive and KRO. Its API endpoint is a name,
  `api.treasury.bank.internal`. The garage's site directory holds its definition, its pins and its
  render, as it does ate1's ([A cluster the site owns](sites.md#a-cluster-the-site-owns)).

**ate1**
: The garage's fifth Talos cluster, for work on Substrate: one control plane node and three
  general workers of 32 GiB, with Substrate and its shim, and Kyverno and Kargo, through which it
  is promoted by hand. Its API endpoint is a name, `api.ate1.bank.internal`.
  The garage's site directory holds its definition, its pins and its render
  ([A cluster the site owns](sites.md#a-cluster-the-site-owns)).

**marina**
: The garage's third Talos cluster, independent of the others: one control plane node, three general
  workers and a `microvm` pool of two. Its API
  endpoint is a name, `api.marina.bank.internal`. The garage's site directory holds its definition,
  its pins and its render ([A cluster the site owns](sites.md#a-cluster-the-site-owns)).

**shipyard**
: The garage's fourth Talos cluster, where the Holos software is built and deployed apart from the
  KRO work on marina: one control plane node, three general workers and a `microvm` pool of two.
  The `microvm` pool is where builds run, in microVMs. Its API
  endpoint is a name, `api.shipyard.bank.internal`, and its versions follow marina's only after
  marina has run them. The garage's site directory holds its definition, its pins and its render.

**tidepool**
: The laptop cluster, on the site `laptop`: Talos in Docker on one machine, one control plane
  node and one worker on a Docker network, with local-path storage, a plain registry and its gateway on the host's loopback.
  `talosvm` builds it with the Docker provider (`providers/docker`), on a host whose kernel runs
  Talos v1.14 as a container. `./tidepool.sh up` brings it up from a clone, and its names are
  `<service>.tidepool.localhost` ([the getting-started guide](getting-started.md), Rung 2).

**tidepool-large**
: tidepool on a larger control plane and worker, with room for the packages, and with what they
  need of the platform. It installs no package itself. `./tidepool.sh up -cluster tidepool-large`
  brings it up in place of tidepool, on a machine with 24 GB of memory
  ([Packages](packages.md#on-a-laptop)).

**plain registry**
: An image registry beside a laptop cluster, which the platform does not run: tidepool's is a
  `registry:2` container at `localhost:5001` on the host's loopback, also reachable
  from the cluster's Docker network, plain HTTP with no authentication. It is the `plain` arm of the
  `registry` variant. A claim's images are `localhost:5001/<claim>/<image>`, and since anything on
  the machine can push a new image under a tag, a claim deploys by digest
  ([The plain registry](../holos/README.md#the-plain-registry)).

**bank.internal**
: The garage's private DNS zone. Each cluster has a subdomain of it, so every service is
  `<svc>.<cluster>.bank.internal`, such as `keycloak.treasury.bank.internal`, and answers on its
  cluster's ingress gateway. A named API endpoint, such as marina's, is
  under its cluster's subdomain too and answers on the control plane. It is also the garage's
  `emailDomain`, a field of its own, so the emails the platform derives are `<user>@bank.internal`
  on every garage cluster and never take a cluster's subdomain.

**talosvm**
: The program that makes, resizes and restarts the cluster's Proxmox VMs,
  `go run ./providers/talos/cmd/talosvm`. It wires the Proxmox provider
  (`providers/proxmox`) into the Talos layer (`providers/talos`).

**private root**, **private CA**
: The cluster's own certificate authority, `Bank of the Salish Sea treasury root CA`. The
  `private-ca` ClusterIssuer issues from it, and every namespace has it as ConfigMap `private-ca`,
  key `ca.crt`. A laptop trusts it to reach `*.treasury.bank.internal`
  ([The private CA](../holos/README.md#the-private-ca)).

## The platform

**Bank of the Salish Sea**
: The distribution's brand, `Brand` in `holos/brand.cue`, which every name it chooses for itself is
  built from: `seabank-controller`, `seabank-prj-platform`, the Secrets Manager's title. A
  vendor's distribution sets its own. The software it is built with keeps its own names: the
  `holos` CLI, the `*.holos.run` API groups and `holos.run/*` keys, holos-controller.

**component**
: A directory under `holos/components/` that renders one set of manifests, synced by Argo CD as one
  Application. `holos/registry.cue` lists them in sync order, by level: those at one level sync together
  ([Components](../holos/README.md#components)).

**stack**
: The platform's components as levels, by priority, with `required` at the bottom and `optional`
  at the top. A cluster takes the stack up to `standard`, plus the optional components it names in
  `components` and the ProjectClaims that select it, less the entries that require an arm of a
  [variant](#sites-and-clusters) it is not on (`requires`): `ceph-csi-rbd` only where `storage`
  is `ceph`, `quay` only where `registry` is `quay`. So not every cluster takes Quay and Ceph.
  `requires` is not a level of the stack. "Above" only ever means further up the stack,
  toward `optional`, never more important. Stack order is not sync order: the registry's sync levels
  are, and `secrets-manager`, `standard`, syncs before `kro`, `optional`
  ([The stack](../holos/README.md#the-stack)).

**priority**
: A registry entry's level in the stack, `priority` in `holos/registry.cue`, in Debian's
  vocabulary: `required`, `important`, `standard` or `optional`. Every entry states it, with no
  default ([The stack](../holos/README.md#the-stack)).

**layering violation**
: A component that depends on one above it in the stack, in the Kubernetes sense of the term.
  Nothing at the `standard` level may depend on the `optional` components above it in the stack
  ([The stack](../holos/README.md#the-stack)).

**render**
: `holos render platform`, which writes every component's manifests to `holos/deploy/`. The rendered
  tree is committed and never edited by hand ([Render](../holos/README.md#render)).

**platform secret**
: A Kubernetes Secret made through the Secrets Manager in project namespace `seabank-prj-platform`,
  such as the Ceph key. A consumer copies it into its own namespace through a `#ScopedSecretStore`
  ([Secrets Manager](../holos/README.md#secrets-manager)).

**`#ScopedSecretStore`**
: The CUE definition that renders a consumer's own SecretStore, allowed to read only the platform
  secrets it names.

**`#GeneratedSecret`**
: The CUE definition that renders an ExternalSecret whose generator makes a password once and keeps
  it in an immutable Secret ([External Secrets](../holos/README.md#external-secrets)).

**Secrets Manager**
: The Bank of the Salish Sea Secrets Manager, holos-run/secrets-manager, at
  `https://secrets.treasury.bank.internal`: the web UI where platform secrets are made.

**platform controller**, **holos-controller**
: The controller that manages Keycloak and Quay for the platform, such as each service's
  confidential client, from its own custom resources. The software is holos-controller; it runs as
  `seabank-controller` ([The realm](../holos/README.md#the-realm)).

**platform authenticator**, **holos-authenticator**
: The ext_authz server in front of the Kubernetes API at `k8s.treasury.bank.internal` that turns a
  verified Keycloak ID token into impersonation headers, so `kubectl` works with a Keycloak
  identity: `oidc:<username>`, or from holos-authenticator 0.25.0 `oidc:<email>`, with groups
  named `oidc:<full path>`. From 0.25.0 it serves the Secrets Manager on a second, in-cluster host.
  The software is holos-authenticator; it runs as `seabank-authenticator`
  ([holos-authenticator](../holos/README.md#holos-authenticator)).

**ProjectClaim**
: A CUE collection in which a team claims a project, and from which its namespace, RoleBinding,
  Keycloak groups, Quay organization and Argo CD project are rendered on the clusters its required
  `clusterSelector` selects, a Kubernetes LabelSelector over each cluster's `metadata.labels`, and
  its Substrate atespace on those that name `substrate` and `substrate-shim`
  ([Projects](../holos/README.md#projects)).

**foundation**
: What capabilities and controls stand on, such as identity or a zero-trust network, built from
  components. Its parts are listed in `holos/foundation/`, and no object in a cluster holds that
  list ([Foundation](foundation/README.md)). The distribution is the foundation together with the
  capability definitions that ship in it.

**control**
: Something that is true of the whole platform, such as deploying only signed changes. The platform
  team turns it on, and it holds for everyone. No project uses it, so it has no access rules.

**capability**
: Something a platform team offers to product teams who claim projects that host the capability, such
  as static sites. What the distribution itself does is the foundation, and never a capability. The
  platform team registers one in Git, `providers: holosAPI: capabilities` in `holos/clusters.cue`,
  or `capabilities: offered` for one that a project uses with an object of its own
  ([Capabilities that a project uses with an object](project-capabilities.md)),
  which renders a `Capability` object of `api.holos.run/v1alpha1`. The object says which projects
  it is available to and whether it is on by default, and the cluster enforces that.

**person**, **people collection**
: A CUE collection in `holos/people/`, keyed by email, each person with a required `clusterSelector`.
  A person is a Keycloak user on the clusters they select and nothing more: they can log in, and
  nothing grants them anything until a claim or a group names them. Only what admits any realm user
  lets them in ([People](../holos/README.md#people)).

## Identity and tokens

**ksa**
: A Kubernetes service account. "The `ate-client` ksa" is the ServiceAccount `ate-client` in
  namespace `ate-system`, and its principal is `system:serviceaccount:ate-system:ate-client`. A
  project with an atespace has a ServiceAccount of the same name in its namespace, which owns that
  atespace and nothing else; the documents call it `<project>/ate-client`, never the `ate-client`
  ksa.

**ksa token**
: A standard Kubernetes service account token: a short-lived JWT, signed by the cluster's API
  server, for one ksa and one or more audiences. It is minted with `kubectl create token`, which
  calls the TokenRequest API. A service checks it against the cluster's service account issuer, by
  signature and audience, as Substrate's API server does, and learns the ksa it names.

**ate-client ksa token**
: A ksa token for the `ate-client` ksa with the audience `api.ate-system.svc`, which is what
  Substrate's API server accepts. Older documents call it the `ate-client` token or the
  `ate-client` ServiceAccount token; they mean the same thing. The `ate-client` ksa is a
  [bootstrap owner](#substrate), so the token is the global admin credential for Substrate, and
  anyone who may `create` `serviceaccounts/token` in `ate-system` can mint it. Mint one from a
  laptop whose `KUBECONFIG` is the treasury kubeconfig:

  ```sh
  kubectl -n ate-system create token ate-client --duration=1h --audience=api.ate-system.svc > ate-client.token
  kubectl ate get actors -a demo --token-file ate-client.token
  rm ate-client.token
  ```

  A token with any other audience is refused with `Unauthenticated: invalid bearer token`. Without
  `--token-file`, `kubectl ate` mints the same token itself, for one hour.

**ID token**
: The OIDC ID token Keycloak issues, which is the only token the platform's services check, never the access
  token ([ADR 0002](adr/0002-oidc-id-tokens.md)). For the realm `default` and the client `kubectl`
  it has `aud` `kubectl`, carries the user's full-path `groups`, and lasts five minutes.

**kubelogin**
: The `kubectl oidc-login` plugin, which prints an ID token for the `kubectl` client, through a
  browser or the device-code grant.

**`/platform/owners`**
: The Keycloak group of the platform's operators, whose members are the site's `owners`
  (`holos/clusters.cue`). Members are Argo CD admins and may reach every atespace through the shim.

**SPIFFE ID**
: A workload identity URI, here `spiffe://cluster.local/ns/<namespace>/sa/<ksa>`, carried in a pod
  certificate.

**pod certificate**
: A certificate the kubelet obtains for a pod through a `podCertificate` projected volume (a
  PodCertificateRequest), renews before it expires, and writes into the pod's files. Substrate's
  signers issue them.

**pod identity signer**
: `podidentity.podcert.ate.dev/identity`, the signer whose pod certificates carry the pod's ksa as
  a SPIFFE ID. The router admits clients by it.

**servicedns signer**
: `servicedns.podcert.ate.dev/identity`, the signer of Substrate's serving certificates, such as
  the router's for `atenet-router.ate-system.svc`. Clients trust its ClusterTrustBundles labeled
  `podcert.ate.dev/canarying: live`.

## Substrate

**Agent Substrate**, **Substrate**
: The upstream project agent-substrate/substrate, Go module `go.ate.dev/substrate`, which runs
  agents as actors in gVisor sandboxes. The distro builds it from the fork holos-run/substrate, at
  the commit each cluster pins, whose files the platform reads are vendored at
  `holos/vendor/substrate/<commit>`, one tree per pinned commit, by `go generate ./...` ([the forks](forks.md), [Substrate](../holos/README.md#substrate)). Its names start with `ate`.

**atespace**
: Substrate's tenant: a named group of actor templates and actors, such as `demo` or `kagent`. It
  is an object in Substrate's database, not a Kubernetes namespace. A ProjectClaim makes one of the
  project's name, on a cluster that names `substrate` and `substrate-shim`
  ([Projects](../holos/README.md#projects)).

**actor template**
: The immutable recipe for an actor: its image, by digest, and its environment.

**actor**
: A sandboxed workload made from an actor template, named `<atespace>/<actor>`. It is suspended to
  a snapshot in RustFS and resumed when a request arrives.

**worker pool**
: A `WorkerPool`, the pods that actors run in. Treasury's is `ate-workers/gvisor`, three workers.

**atelet**
: The agent on each worker that runs its actors, and pulls their images itself.

**router**
: `atenet-router` in `ate-system`, the only way into an actor. It speaks mutual TLS and admits only
  clients whose pod certificate's SPIFFE ID is on its `--ingress-allowed-spiffe-ids`, then sends
  each request to the actor named in its `ate-target-actor` header.

**`ate-target-actor`**
: The request header the router routes on, `<atespace>/<actor>`. The shim sets it from the host
  name, replacing any value the client sent, and the router strips it before the actor sees the
  request.

**bootstrap owner**
: A principal given owner of Substrate's global scope by the API server's
  `--authz-bootstrap-owners`. Treasury's are the `ate-client` ksa and kagent's controller.

**`kubectl ate`**
: Substrate's kubectl plugin, built from `cmd/kubectl-ate` in the fork at the pinned commit. It
  port-forwards to Service `ate-system/api` through `KUBECONFIG`, and authenticates with an ate-client ksa token
  unless `--token-file` gives it another.

**ate-setup**
: Substrate's installer. The distro renders Substrate in CUE instead, and runs ate-setup only to create
  the key pools.

**key pools**
: The CA Secrets in `ate-system` that every pod certificate, actor token and egress MITM
  certificate chains to. ate-setup creates them once per cluster, by hand, and Argo CD does not
  track them ([Bringing Substrate up](../holos/README.md#bringing-substrate-up)).

**Substrate shim**, **shim**
: Component `substrate-shim`, the Istio Gateway `substrate-shim/ate` that is how a person reaches
  an actor, at `https://<actor>.<atespace>.ate.treasury.bank.internal`. It checks the caller's ID
  token and groups, sets `ate-target-actor`, and connects to the router with mutual TLS
  ([The Substrate shim](../holos/README.md#the-substrate-shim)).

**`ate-gateway`**, **`AteGateway`**
: `ate-gateway` is the ksa the shim's gateway pods run as, whose SPIFFE ID is on the router's
  allowed list. `AteGateway` is the CUE definition, in `holos/components/substrate-shim.cue`, that
  names it and the shim's atespaces, the platform's in `atespaces` and the claims' in `claimed`.

**kagent**
: The Kubernetes agent framework, built from the fork holos-run/kagent, that runs its agents as
  Substrate actors in atespace `kagent`.
