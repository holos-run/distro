# 0001. Talos cluster profile

Status: accepted, 2026-10-23; amended 2026-10-26 (webhooks reach the
ingress Gateway's address, not an HAProxy load balancer); amended
2026-10-31 (the control plane joins the pod network); amended 2026-11-01
(the pod network label goes); amended 2026-11-01 (the Gateway webhook path
is retired); amended 2026-11-25 (a cluster may name its endpoint); amended
2026-11-25 (a pool may have taints and labels); amended 2026-11-28 (the
script's steps move into `talosvm`)

## Context

The distro's first site is a garage Proxmox VE cluster named `garage`. The
`talosvm` program (then `providers/proxmox`, now `providers/talos/cmd/talosvm`
with the Proxmox provider beneath it) creates the VMs and stops at Talos
maintenance mode: each VM has booted the Image Factory `nocloud` ISO with its
extensions, and has a static /32 address on the `k8s` vnet from its
cloud-init network snippet. Something has to turn those VMs into a
Kubernetes cluster, and the garage is rebuilt often enough that it must be
repeatable.

The first clusters are for research, development and rehearsal. They need to
come up in one pass, run the same machine configuration every time, and leave
networking to the platform layer above them, where Cilium replaces the
default CNI and kube-proxy.

## Decision

### Machine configuration is talosctl with committed patches

Machine configuration is plain `talosctl gen config` with the Talos strategic
merge patches committed in `providers/talos/patches`, driven by a
small script, `providers/talos/cluster.sh`. There is no program and
no state store: the patches are the whole policy, and anyone can read them
or run `talosctl` by hand with the same result.

The patches in `patches/` are cluster-agnostic. The per-cluster inputs are
the cluster name, the control plane address and the node inventory, which
come from `talosvm list -json`, and one patch rendered from the platform's
CUE for the cluster (the webhook host entries, below); the script turns the
inventory into one small patch per node.

### One profile: a single control plane

Every cluster has exactly one control plane node and at least one worker.
Bootstrap completes once the single etcd member is healthy; nothing waits
for members that will never join. The Kubernetes API endpoint is the control
plane's address, `https://<address>:6443`, with no virtual IP and no DNS
name, so it works before any resolver knows about the cluster.

Workloads never run on the control plane, which keeps the Talos default
`NoSchedule` taint. That is why a worker is required even in the smallest
cluster.

A high-availability profile, three control plane nodes behind a shared
endpoint, is a later decision. `talosvm` can already create three control
plane VMs; the script refuses anything but one until that decision is made.

### The control plane is not on the pod network

The control plane is built the way GKE and EKS build theirs: it is not a
member of the pod network. On both managed services the control plane is not
a node and runs no CNI agent. Here it is a node, since Talos runs the control
plane as static pods under a kubelet, so it carries the label
`holos.run/pod-network: none`, every CNI and pod network DaemonSet keeps off
nodes with that label, and the node stays `NotReady` by design.

The pod network is a VXLAN overlay, so the API server can reach neither Pod
IPs nor Service ClusterIPs. It reaches everything it calls the way a client
outside the cluster does: through the ingress Gateway's LoadBalancer address,
which a worker announces on the LAN the control plane is on, the role an NLB
plays in AWS:

- An admission webhook's `clientConfig` names a URL on a hostname that
  resolves to the Gateway's address. A Gateway listener in TLS passthrough
  mode routes the connection on its SNI, by a TLSRoute, to the webhook's
  Service, and the webhook's Pods terminate TLS with a serving certificate
  that carries the hostname. The control plane's machine config maps each
  hostname to the address, so the API server does not depend on the site's
  resolver.
- An aggregated API's APIService can only name a Service. The API server runs
  with `--enable-aggregator-routing`, so it dials the Service's endpoints
  rather than its ClusterIP, and the Service is selectorless with an
  EndpointSlice naming the Gateway's address and a passthrough port. The API
  server sends the SNI `<service>.<namespace>.svc` there, so that port needs
  a listener of its own: the webhook listener's hostnames are under the
  cluster's webhook domain. There is no aggregated API yet.

This replaces the first form of this decision (interview Q34), a URL on an
HAProxy layer 4 load balancer on the control plane passing TLS through to a
host-network Gateway. The Gateway's address is reserved for it in the
cluster's LoadBalancer block, so it is as stable as a load balancer's, and
the control plane reaches it directly: there is no listener on the control
plane, no host-network Gateway and no proxy between them. The Gateway is a
single point of failure for admission only as far as it is one for ingress.

### Provisioning is two steps: permissive, then enforcing

The Gateway is itself a component installed on the cluster, and it depends
on webhooks it would carry: its certificate comes from cert-manager, and
istiod, which deploys it, mounts trust-manager's copy of the private root. So
the webhooks cannot depend on the Gateway while the cluster is being built.
With every webhook enforcing from the start, cert-manager's webhook, reached
through a Gateway that does not exist yet, would refuse the private CA's
resources, and the build would never reach the Gateway. Provisioning
therefore runs in two steps:

1. **Bootstrap, permissive.** Every admission webhook is rendered in a
   permissive mode (`failurePolicy: Ignore`), so an API request goes through
   when the API server cannot reach the webhook. The cluster comes up, the
   platform is installed, and the Gateway comes online at its address
   (behind an NLB in AWS).
2. **Enforcing.** Once every webhook answers through the Gateway, checked
   with a request each must refuse, a single flag in the platform's CUE
   configuration is turned on and every webhook is rendered enforcing
   (`failurePolicy: Fail`). The change is synced like any other.

A cluster rebuilt from scratch goes through both steps again: its flag is
turned off before the rebuild and on after it.

The flag is per cluster and one value for every webhook, so no component
decides its own enforcement and a cluster is either still bootstrapping or
enforcing, never half of each.

A lab control plane that shares the pod network hides these constraints
until a component meets a managed control plane in production. Building
this way from the first cluster means every webhook and aggregated API in
the distro is designed for a managed control plane from its first commit.

### What the patches set

For every node (`patches/all.yaml`):

- **KubePrism** on, at `127.0.0.1:7445`. It is the Talos 1.14 default and is
  stated so Cilium's kube-proxy replacement can rely on it.
- **Sysctls** from upstream Substrate's GKE node pool settings, for
  sandbox density: `net.ipv4.neigh.default.gc_thresh1/2/3` = 4096, 16384,
  32768; `fs.inotify.max_user_instances` = 65536;
  `fs.inotify.max_user_watches` = 1048576.
- **User namespaces**: `user.max_user_namespaces` = 11255. Talos sets it to 0
  for hardening; gVisor and Kubernetes user namespaces need it.

For control plane nodes (`patches/controlplane.yaml`):

- **No CNI and no kube-proxy**: the `KubeFlannelCNIConfig` document is
  deleted and `KubeProxyConfig` is disabled. Nodes report `NotReady` until
  Cilium is installed; that is the expected hand-off, not a failure.
- **Off the pod network**: the `holos.run/pod-network: none` node label and
  `--enable-aggregator-routing`, as above.
- **Webhook host entries**: a `StaticHostConfig` mapping every webhook
  hostname to the Gateway's address. It is rendered from the platform's CUE
  (`holos/talos.cue`) into `providers/talos/clusters/<cluster>/`,
  committed, so it is the one per-cluster patch, and it applies without a
  reboot.
- **No Talos CoreDNS**: `KubeCoreDNSConfig` is disabled. Talos can set only
  CoreDNS's image, and `talosctl upgrade-k8s` re-applies its own Corefile, so
  the platform deploys CoreDNS with its own Corefile (`holos/components/coredns`).
- **`certificates.k8s.io/v1beta1`** served alongside v1
  (`--runtime-config=certificates.k8s.io/v1beta1=true`). Kubernetes 1.37
  serves PodCertificateRequest and ClusterTrustBundle as v1 by default, but
  Substrate's pod certificate controller and kagent's chart still ask for
  v1beta1.

For worker nodes (`patches/worker.yaml`):

- **local-path's volume directory**: a `UserVolumeConfig` of type
  `directory`, `local-path-provisioner`. Talos mounts it at
  `/var/mnt/local-path-provisioner` and propagates the mount into the kubelet,
  which runs in its own mount namespace and must see a volume's path. Talos
  1.14 has no kubelet `extraMounts` beside its `KubeletConfig` document. The
  control plane has no such volume, so it keeps none of local-path's.

Per node, written by the script:

- `topology.kubernetes.io/region`: the Proxmox cluster name, and
  `topology.kubernetes.io/zone`: the Proxmox node the VM was created on. They
  were set for the Proxmox CSI plugin, which Ceph RBD replaced; nothing reads
  them now, and they stay as the standard topology labels.
- `holos.run/nodepool`: the worker's pool, from its `talosvm-pool-<name>` tag.
  "Node pool" is the word GKE and Karpenter use for the same thing.

The node pool label is self-asserted. On a worker, Talos applies labels with
the node's own kubelet credentials, so the NodeRestriction admission plugin
refuses any `node-restriction.kubernetes.io/` label there (tested: "is not
allowed to modify labels"), and a compromised worker could rewrite
`holos.run/nodepool` on itself. The label steers scheduling; it is not an
isolation boundary. A pool that separates workloads by isolation level, such
as a microVM sandbox pool, needs a taint to keep other workloads off and a
`node-restriction.kubernetes.io/` label applied with admin credentials, not
from the machine config, before anything relies on it for isolation. A pool
now says both in its `talosvm.json` and `cluster.sh` sets them (the second
amendment of 2026-11-25).

The installer image is the Image Factory `nocloud-installer` for the same
schematic the VM booted, so the installed system keeps the extensions and
keeps reading its network from the cloud-init drive. The node network stays
where `talosvm` put it; the machine config has no network section.

### Pod Security Admission stays at the Talos default

Talos enforces the `baseline` level cluster-wide and exempts only
`kube-system`. That stays. Namespaces that need `privileged` (the CNI, the
mesh's node agents, storage node plugins, sandbox runtimes) are labeled by
the component that owns them, not exempted in the API server.

Talos's strategic merge patches append to lists, and Talos already lists
`kube-system` as an exemption. A patch that repeats it produces a duplicate,
which Talos accepts but kube-apiserver refuses to start with. Any future
PodSecurity patch must not repeat an exemption Talos already has.

### Secrets stay out of git

`talosctl gen secrets` output, the generated machine configs, `talosconfig`
and `kubeconfig` live in `~/.config/holos/talos/<cluster>/`, directories mode
0700 and files 0600, never in the repository. The secrets bundle is
generated once per cluster and reused, so regenerating configs keeps the
cluster's identity.

## Consequences

A cluster is `talosvm create`, then `cluster.sh up`, and both can be rerun.
Changing cluster policy is a reviewed change to a YAML patch. Losing
`~/.config/holos/talos/<cluster>/` loses the ability to administer that
cluster; it must be backed up, or the cluster recreated.

The control plane node never becomes `Ready`, so once a CNI is installed
`talosctl health` reports it as not ready; that is expected. Every component
that registers an admission webhook or an APIService must be reached through
the Gateway's address, render its `failurePolicy` from the cluster's
enforcement flag, and the CNI must honor the pod network label. Until the
flag is on, the cluster's webhooks fail open. Once it is on, the Gateway and
istiod, which programs it, are in the path of every request a webhook
matches.

The single control plane is a single point of failure, acceptable for the
garage and for rehearsals but not for production. Moving a VM to another
Proxmox node leaves its zone label stale until the configs are regenerated
and applied. Choosing high availability later means a shared endpoint, three
control plane VMs, and changes to the script; the patches themselves do not
change.

## Amendment, 2026-10-31: the control plane joins the pod network

ADR 0003 replaces the premise that the control plane is not on the pod
network (Control_Plane_Service_Contract Q3 and Q18). The premise lives in
these passages, each of which 0003 now governs:

- Context: that the first clusters "leave networking to the platform layer
  above them". The control plane now joins Cilium, the base's CNI, so the
  platform layer reaches down to the control plane node.
- Under "Machine configuration is talosctl with committed patches", the
  "one patch rendered from the platform's CUE for the cluster (the webhook
  host entries, below)". That patch goes with the host entries, so the
  per-cluster inputs are the cluster name, the control plane address and
  the node inventory alone.
- The section "The control plane is not on the pod network", whole. The
  control plane is a member of the pod network: the Cilium agent runs on
  it, and the API server reaches Services the way a stock cluster's does.
- Its webhook paragraph, the URL on a Gateway hostname with a passthrough
  listener, a TLSRoute and a host entry. A webhook names its Service by
  `service:` (0003, rule 1).
- Its aggregated API paragraph, which prescribes a selectorless Service
  with an EndpointSlice naming the Gateway's address. 0003 forbids exactly
  that form: the Service has a selector and the base may not depend on
  which address the resolver dials (rule 2).
- The section "Provisioning is two steps: permissive, then enforcing",
  whole. `failurePolicy` is the chart's, ordering is Argo CD's sync waves,
  and the per-cluster `enforcing` flag goes.
- Under "What the patches set", the bullets "Off the pod network", for the
  `holos.run/pod-network: none` label and `--enable-aggregator-routing`,
  and "Webhook host entries", for the `StaticHostConfig` rendered from
  `holos/talos.cue`. The label stays on the node and is read by each
  consumer on its own terms, with Cilium no longer among those that keep
  off it; the host entries go.
- Consequences: that the control plane node never becomes `Ready`, and that
  every component registering a webhook or an APIService must be reached
  through the Gateway's address and render its `failurePolicy` from the
  enforcement flag, and that "the CNI must honor the pod network label".
  The node becomes Ready, every webhook and APIService names its Service,
  and Cilium is the one consumer of the label that no longer keeps off the
  node.

What stands: the `NoSchedule` taint and no workload pods on the control
plane, no CNI and no kube-proxy from Talos, and `--enable-aggregator-routing`,
kept for a new reason, so that a Service that only works by ClusterIP fails
in the garage before it fails on GKE or EKS, which both dial endpoints
(Control_Plane_Service_Contract Q10).

The reason given for the old form, that a lab control plane on the pod
network "hides these constraints until a component meets a managed control
plane in production", is now answered by 0003's render check: the
constraint is that the base names a Service and nothing else, and
`contract-check` states it in CI rather than leaving the network to fail.

Treasury keeps the prior form until
Talos_Kubernetes_Layer/rebuild-treasury-on-the-new-layer rebuilds it on
the new layer. Until then, from the day 0003's render check lands, its
render carries the `holos.run/contract-exception` annotation on each of its
eleven webhook configurations, naming this record and that item.

## Amendment, 2026-11-01: the pod network label goes

This reverses the part of the 2026-10-31 amendment that keeps the label:
"The label stays on the node and is read by each consumer on its own terms".
`holos.run/pod-network: none` is deleted from `patches/controlplane.yaml` and
from treasury's node (Talos_Upstream_Control_Plane Q3). The consumers that
kept off the control plane still do, keyed on labels Talos sets itself:
`node-role.kubernetes.io/control-plane` for the Cilium operator, istio-cni,
ztunnel, local-path and ceph-csi-rbd, and
`node.kubernetes.io/exclude-from-external-load-balancers` for the L2
announcement policy. The Cilium agent and envoy run on the node. The
amendment's last paragraph, that treasury keeps the prior form until its
rebuild, is reversed too: treasury joins Cilium in place. ADR 0003's
amendment of the same date has both.

## Amendment, 2026-11-01: the Gateway webhook path is retired

Talos_Upstream_Control_Plane's retire-the-gateway-webhook-path item carries
out, on treasury, what the 2026-10-31 amendment says goes: every webhook
configuration names its Service with its chart's `failurePolicy`, the
per-cluster `enforcing` flag is gone, and the platform no longer renders
the `StaticHostConfig` of webhook host entries, so nothing under
`providers/talos/clusters/` is rendered and `cluster.sh gen` adds a
cluster's own patch only if one is committed there. The 2026-10-31
amendment's last paragraph, that treasury's render "carries the
`holos.run/contract-exception` annotation on each of its eleven webhook
configurations", no longer holds: none carries it, and `contract-check`
reports no exceptions (ADR 0003's amendment of the same date). A control
plane configured before this change keeps its host entries until its
machine config is regenerated or the document is deleted
(`providers/talos/README.md`, "Admission webhooks"); nothing uses them.

## Amendment, 2026-11-25: a cluster may name its endpoint

The control plane's address stays the default endpoint, and treasury and
cartography keep it. A cluster may instead name its endpoint, by `endpoint` in
its `talosvm.json` (Marina_Cluster Q9 and Q18): `cluster.sh gen` then generates
it with `https://<endpoint>:6443`, and the service account issuer is that URL.
This amends two passages:

- Under "One profile: a single control plane", that the endpoint is the control
  plane's address with "no DNS name, so it works before any resolver knows about
  the cluster". That is the default, and a cluster that sets `endpoint` gives it
  up.
- Under "Machine configuration is talosctl with committed patches", the
  per-cluster inputs, as the 2026-10-31 amendment lists them. The optional
  `endpoint` and `kubernetesVersion` of the cluster's `talosvm.json` join them.
  The second replaces the script's default Kubernetes version for that cluster
  (Marina_Cluster Q19).

What a name is for: the endpoint and the issuer are fixed when `talosctl gen
config` runs, so a cluster born on an address must be regenerated to gain a
second control plane node, and one born on a name need not be.

What it does not yet deliver: the name is necessary for more control plane nodes
and not sufficient. `cluster.sh` still refuses anything but one control plane,
the platform's `apiServer.address` is a single string, ToolHive's NetworkPolicy
is a single /32, and a dnsmasq record has no health check. Those are left for
when a second node is wanted.

What it costs is independence from DNS. The site's resolver, in the garage the
router's hand-edited dnsmasq, now steers `kubectl`, the nodes' path to the API,
and Substrate's check of service account tokens, which fetches discovery from
the issuer URL. A wrong record is an outage and not a capture, since the
kubeconfig and the nodes' configs pin the cluster's CA. Two things soften it.
`talosctl` stays on the address: the talosconfig's endpoint and node, and every
`talosctl` call the script and `talosvm restart` make, use it. Their `kubectl`
calls go through the kubeconfig, and so the name. And the API server's
certificate, whose names Talos computes on the node, carries the address, so the
API can be reached with the name unresolvable.

## Amendment, 2026-11-25: a pool may have taints and labels

The tooling now does what the note on a microVM pool asks for, under "What the
patches set". A pool in `talosvm.json` takes three optional lists
(Self_Hosted_Machines/pool-taints-and-labels-in-the-talos-tooling):

- `taints`, which `cluster.sh gen` writes as the kubelet's `registerWithTaints`,
  in the `config` of the node's `KubeletConfig` document. A worker may register
  with taints and may not change them afterwards, so a taint takes effect only
  when a node first registers. `KubeNodeConfig` also has `taints`, which Talos
  1.14 registers with too. It then keeps them up with the node's own
  credentials, and NodeRestriction refuses the whole update, labels included,
  once they differ from the Node's.
- `labels`, written beside `holos.run/nodepool` and as self-asserted as it is.
- `adminLabels`, which `cluster.sh labels`, the last step of `up`, sets with the
  admin kubeconfig once the nodes have joined. Only `node-restriction.kubernetes.io/`
  labels are accepted, since a node can set any other on itself.

This amends two passages, and a pool with none of the lists is as it was:

- Under "Per node, written by the script", the node pool label is no longer the
  only one that comes from the pool.
- Under "Machine configuration is talosctl with committed patches", the
  per-cluster inputs, which these lists join.

It does not make the pool a boundary. Anyone who may make a pod may tolerate the
taint, and the admin label only says which nodes an admin put in the pool: what
selects it does not land on a node that put itself there. A node that registers
again comes back without the label until `cluster.sh labels` runs, so what
selects it stays `Pending`, which fails closed.

## Amendment, 2026-11-28: the script's steps move into talosvm

`providers/talos/cluster.sh` is gone. Its steps are subcommands of `talosvm`:
`talosvm gen`, `apply`, `bootstrap`, `labels` and `up`, each with
`-cluster <name>`. Wherever this record says `cluster.sh <step>`, the command
is now `talosvm <step>`.

The reason is the compute contract, `infra.Compute`, which was reshaped around
machines so that a second provider, Docker, can implement it
(Newcomer_Onboarding/reshape-the-compute-contract-around-machines). What a
machine config says depends on the provider: where machines install Talos to a
disk, as Proxmox VMs do, it names the installer image and the install disk, and
where they run from their image, as containers do, it names neither. The
contract states each such difference as an optional Go interface, which the
Talos layer asserts where it needs one, and a shell script cannot assert a Go
interface. The script already ran `talosvm` for its inventory.

This amends two passages:

- Under "Machine configuration is talosctl with committed patches", "a small
  script" and "There is no program". There is a program now, and it is still a
  thin wrapper with no state store: it runs `talosctl gen config` with the
  committed patches, the patches are still the whole policy, and anyone can
  still run `talosctl` by hand with the same result. On Proxmox it generates
  the machine configs the script did, byte for byte, and takes the same steps
  in the same order with the same refusals.
- Under "Consequences", a cluster is `talosvm create`, then `talosvm up`.

One refusal went with the script and one widened. The script refused a config
key in another case than its own, such as `Endpoint`, because it and `talosvm`
read the file differently; one program reads it now, so there is nothing to
disagree with. And a config file that sets no `pools` is now checked against
the default pool, so a worker in any other pool is refused, where the script
checked nothing for such a file.
