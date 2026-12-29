# Talos provider

The Talos provider is the Kubernetes layer: Talos Linux on the machines an
infrastructure provider makes, the way GKE is Kubernetes on GCE. It reaches
the machines only through the compute contract, `infra.Compute` in
[`providers/infra`](../infra/infra.go), so the same code runs on Proxmox,
Docker, GCE or EC2, and its tests run against a fake compute.

It owns the Talos side: the image of the kind compute's machines start from,
which on Proxmox is an Image Factory ISO with its schematic, the cluster's
shape (the control plane and pools, their sizes and addresses), the role and
pool labels, `restart`, the mesh check, and the cluster steps, `gen`, `apply`, `bootstrap` and
`labels`, with the machine configuration patches. It does not create machines,
disks, buckets or provider credentials, does not say how a machine learns its
address, and installs no CNI, storage class or platform component: the cluster
it hands over has its API and registered nodes, which are not Ready until the
platform installs Cilium.

The flow is one on every provider: create the machines, find them in
maintenance mode, generate, apply, bootstrap. What a provider may or may not
have is an optional interface of the contract
([`capabilities.go`](../infra/capabilities.go)), which this layer asserts
where it needs it, and a config or command that needs one the provider lacks
is refused, naming it:

| Capability | What needs it | Proxmox | Docker |
| --- | --- | --- | --- |
| disks | a `diskGiB` in the config | yes | no |
| an installable image | the installer image and install disk in a machine config; an `INSTALLER` given to `gen` | yes | no |
| resize with a power cycle | `resize`, `restart -mode power-cycle`, the pending sizes `list` and `create` show | yes | no |
| published ports | `publishedPorts` in the config | no | yes |
| a shared kernel | `evictionMarginMiB` in the config, which such a provider requires; the host kernel check in `create`, `gen` and `check` | no | yes |

The garage's compute is the [Proxmox provider](../proxmox/README.md), which
covers the API token, the snippets mount, the node network and its address
plan, the VM settings and the calls each command sends. tidepool's is the
[Docker provider](../docker/README.md), whose machines are Talos containers on
one Linux machine, which covers the host it needs, the containers' settings
and the calls it sends.

## talosvm

`talosvm` is the one program that wires a compute provider into this layer:
the Proxmox provider, or the Docker provider for a cluster whose config names
`provider: "docker"`. The garage is rebuilt more than once, so the VMs come
from a program rather than from hand-made VMs, and the program is small:
`talosvm create`, `list`, `resize`, `restart`, `mesh` and `destroy`, plus `check` for
the API token, or with `-cluster` for the cluster's provider, the cluster
steps `gen`, `apply`, `bootstrap`, `labels` and `up`, and, once the platform
has minted the cluster's private root, `trust` and `root`
([The cluster's private root](#the-clusters-private-root)).

`talosvm create` stops at VMs booted into Talos maintenance mode with a
working static network. Applying Talos machine configuration is the next
step, `talosvm up`, which drives `talosctl` with the patches below ([Machine
configuration](#machine-configuration)).

### The image

Every VM boots the Talos `nocloud` ISO from
[Image Factory](https://factory.talos.dev) with three system extensions:

| Extension | Why it is there |
| --- | --- |
| `siderolabs/qemu-guest-agent` | Proxmox sees the VM's addresses and can shut it down cleanly. |
| `siderolabs/gvisor` | Present from day one so a later sandbox item never rebuilds the nodes. Substrate brings its own `runsc` inside its worker pods and does not use it. |
| `siderolabs/kata-containers` | Present from day one so a later sandbox item never rebuilds the nodes. The microVM class (`holos/README.md`, The microVM class) boots its own Kata kernel, root image and Cloud Hypervisor from the asset bucket and does not use it. |

The schematic is fixed in the program, so its ID is stable: Image Factory
derives the ID from the content. `create` prints the schematic ID and the
installer image, `factory.talos.dev/nocloud-installer/<id>:<version>`, which
the Talos machine config must name so the installed system keeps the
extensions and the platform.

The platform is `nocloud`, not the `metal` of the Talos Proxmox guide, because
the `k8s` vnet has no DHCP. The nocloud platform reads the address, route,
resolver and hostname (the VM name) from the cloud-init drive Proxmox
attaches, whose network-config is the VM's snippet, so a VM is reachable in maintenance mode without anyone typing
kernel arguments at its console.

A provider whose machines are containers, such as the Docker provider
tidepool uses, starts each machine from the Talos container image, `ghcr.io/siderolabs/talos:<version>`,
with no extensions. Talos v1.14 and later run as a container only on a host
kernel of 6.15 or later, 6.14.2 or later on the 6.14 line, or 6.13.11 or later
on the 6.13 line, because they pass overlayfs layers to the kernel as file
descriptors; below that a node fails with `FSCONFIG_SET_FD failed: bad file
descriptor`. `CheckContainerKernel` in [`kernel.go`](kernel.go) refuses such a
host with an error that names the floor; `create`, `gen` and `check -cluster`
call it with the kernel a provider with a shared kernel reports, before
anything is made or configured. It goes by the kernel's version
number alone, so a distribution kernel numbered below the floor that carries
the backport, such as an Ubuntu 6.14.0 HWE build, is refused too. Debian 13
with the trixie-backports kernel, Ubuntu 24.04 with its current HWE kernel
(7.0, `linux-generic-hwe-24.04`), Ubuntu
26.04 and a current Fedora qualify; Debian 13's stable 6.12 kernel and Ubuntu
24.04's first 6.8 kernel do not.

### Usage

`destroy -yes` takes the cluster's private root and the Anthropic key with it.
To rebuild a cluster, do not run it on its own: follow [Rebuilding a
cluster](../../holos/README.md#rebuilding-a-cluster), which runs `cmd/state
save` as the last step before it.

```sh
set -a; . ~/.config/holos/proxmox.env; set +a
site=<site directory>

go run ./providers/talos/cmd/talosvm check
go run ./providers/talos/cmd/talosvm create  -cluster treasury -site-dir "$site" -dry-run
go run ./providers/talos/cmd/talosvm create  -cluster treasury -site-dir "$site"
go run ./providers/talos/cmd/talosvm list    -cluster treasury -site-dir "$site"
go run ./providers/talos/cmd/talosvm resize  -cluster treasury -site-dir "$site" -dry-run
go run ./providers/talos/cmd/talosvm restart -cluster treasury -site-dir "$site" -dry-run
go run ./providers/talos/cmd/talosvm destroy -cluster treasury
go run ./providers/talos/cmd/talosvm destroy -cluster treasury -yes
```

`destroy` without `-yes` prints the calls only, and with it sends them.
`HOLOS_SITE_DIR` names the site directory for a command without
`-site-dir`, but do not export it in a shell that also renders: `cmd/render`
reads it too, and then refuses a plain render, and `--cluster` of a cluster
the site does not list. The bootstrap and break-glass runbook
([`docs/bootstrap-and-break-glass.md`](../../docs/bootstrap-and-break-glass.md))
passes `-site-dir` on every command for that reason.

The Proxmox credentials, the CA and the snippets mount are set up once
([Before the first run](../proxmox/README.md#before-the-first-run)).
`create -dry-run`, `resize -dry-run` and `destroy` without `-yes` print the
exact Proxmox API calls and send none of them
([What talosvm sends](../proxmox/README.md#what-talosvm-sends)).
`-cluster` also picks the cluster's config, from the site directory
`HOLOS_SITE_DIR` or `-site-dir` names, which also holds the site's node
network ([Config](#config)).

`create` checks the config, asks compute for the capabilities the config
needs, and names the image of the kind compute states: for Proxmox, a boot
ISO, so it posts the schematic to Image Factory, which names the ISO the VMs
boot. Then it asks compute to plan the VMs: compute checks every address,
gives each new VM its node, and refuses any conflict before anything changes.
With the VMs it hands compute the `nodes` of the control plane and of every
pool, a pool with `count: 0` included, so a pool pinned to a host compute
cannot use is refused before it has a VM.
Then it has compute make them. How a VM learns its address is compute's
business: Proxmox renders each VM's network config and attaches it as a
snippet ([Node network](../proxmox/README.md#node-network)). A VM that exists
keeps its address and node; `create` only starts it if it is stopped, and
points at `resize` when it runs with another size than the config's.

`list` prints each VM's name, VMID, Proxmox cluster (region) and node (zone),
role, pool, address, status, cores and memory, and under `PENDING` a new
size `resize` gave a running VM that waits for its next start. The cluster and node become the worker's
`topology.kubernetes.io/region` and `zone` labels in the Talos patches, and
`list -json` prints the same rows for scripts.

### Resizing a pool

`create` makes VMs at the config's sizes and never changes one that exists,
so a new size for a pool, or for the control plane, reaches a running
cluster in three steps: change the size, `resize`, and power-cycle the VMs
one at a time.

```sh
set -a; . ~/.config/holos/proxmox.env; set +a

go run ./providers/talos/cmd/talosvm resize -cluster treasury -site-dir "$site" -dry-run
go run ./providers/talos/cmd/talosvm resize -cluster treasury -site-dir "$site"
go run ./providers/talos/cmd/talosvm restart -cluster treasury -site-dir "$site" -mode power-cycle \
  -nodes treasury-general-1,treasury-general-2,treasury-general-3
```

First change `memoryMiB` or `cores` in the cluster's file,
`clusters/treasury/talosvm.json` in the site directory `site` names. Then
see what changes, and change it: pass the `-workers` that `create` was
given, if any, and the `-config`, if it was given another file. Last,
apply it one node at a time, with the command `resize` prints at the end.

A size the platform sizes pods by follows the resize, never leads it. marina's
gVisor workers request `sizing.gvisorWorkerMemory`, 16448Mi, which only its
32 GiB general nodes hold (`holos/clusters.cue`). Suspend the running gVisor
actors, since a power-cycle crashes them as a worker roll does
(`holos/README.md`, on Substrate's worker rolls), resize and power-cycle the
nodes, check each node's allocatable memory with `kubectl get nodes -o
custom-columns=N:.metadata.name,M:.status.allocatable.memory`, and only then
merge a render that raises the workers' memory. Merged first, the roll leaves a
worker Pending.

`resize` reads each of the cluster's VMs' cores and memory, now and pending,
from `GET /nodes/{node}/qemu/{vmid}/pending`, and prints one line per VM:
`at size`, `resize` with what changes, `pending` for a VM an earlier resize
changed that has not been restarted since, `skip` for a VM of the cluster the
config does not ask for, and `missing` for one `create` has not made. For each
VM to change it sends `PUT /nodes/{node}/qemu/{vmid}/config` with `memory`,
`cores` or both, whichever differ, and nothing else: `balloon` stays `0`, and
the disk is never resized. Like every command it looks only at VMs with the
`talosvm` tag and this cluster's tag, whatever their names. `-nodes a,b`
limits it to the VMs named; without it every VM the config asks for is
resized. `-workers` overrides the first pool's count exactly as on `create`,
so a cluster made with `create -workers 5` is resized with `-workers 5`;
without it, workers beyond the config's count are skipped as VMs the config
does not ask for.

It refuses the whole run, dry run included, before any change, when:

- it would give a VM fewer cores or less memory than it runs with, unless
  `-shrink` is given, so a config that has fallen behind the VMs cannot
  shrink them; the refusal names each VM, current and new size;
- a VM's role or pool tag is not the one the config gives its name, such as
  a worker renamed by hand to `treasury-cp-1`;
- two of the cluster's VMs share a name, or `-nodes` names one that is not
  the cluster's.

The VMs have no CPU or memory hotplug, so Proxmox holds the change to a
running VM as pending, and the VM keeps its old size until it is stopped and
started; a reboot inside the guest keeps the running QEMU process and does
not apply it. A stopped VM takes the change at once. `resize` ends with the
`restart -mode power-cycle -nodes ...` command for every running VM whose new
size waits, including those an earlier run changed, so a rerun after an
interrupted restart prints what is still to do. `list` shows those VMs'
pending size until they are restarted; a VM whose pending size cannot be
read shows `?` there (and no pending fields in `-json`), with a warning on
stderr, and the rest of the list is printed as usual.

### Restarting nodes

`restart` restarts the cluster's workers one at a time, in name order, or
the VMs `-nodes` names, in that order. It is for a change a node only picks
up when it starts, such as containerd reading a new trust store or the VM
getting new memory. It refuses a cluster on Docker by name in either mode:
Talos refuses `talosctl reboot` in a container, its kubelet reports the
host's boot ID, and Docker has no power cycle; tidepool restarts whole, its
containers stopped and `tidepool.sh up` run again
([Docker provider](../docker/README.md)):

```sh
set -a; . ~/.config/holos/proxmox.env; set +a
export KUBECONFIG=~/.config/holos/talos/treasury/kubeconfig
export TALOSCONFIG=~/.config/holos/talos/treasury/talosconfig

go run ./providers/talos/cmd/talosvm restart -cluster treasury -dry-run          # the steps of every node
go run ./providers/talos/cmd/talosvm restart -cluster treasury                   # talosctl reboot
go run ./providers/talos/cmd/talosvm restart -cluster treasury -mode power-cycle # Proxmox shutdown and start
go run ./providers/talos/cmd/talosvm restart -cluster treasury -nodes treasury-general-2
```

`-mode reboot`, the default, runs `talosctl reboot`, which is enough for
anything inside the guest. `-mode power-cycle` shuts the VM down and starts
it again through the Proxmox API (`status/shutdown`, then `status/start`). A
changed VM config, such as new memory, applies only this way, because a
guest reboot keeps the running QEMU process. The shutdown is a clean one,
through the guest agent, so Talos stops its kubelet and unmounts its volumes
as on a reboot; `forceStop` makes Proxmox stop the VM hard if it has not shut
down within `-shutdown-timeout` (5m), so the VM always ends up stopped and is
then started.

For each node in turn it:

1. cordons it, so nothing new is scheduled there while it goes down, and
   marks the cordon its own with the annotation `talosvm.holos.run/cordoned`.
   A node that still reads `Ready` otherwise keeps being sent replacement
   pods, which its shutting-down kubelet refuses to admit with
   `NodeShutdown`: this is what left a hundred Failed `cilium-operator` pods
   on the treasury workers after a hand-run reboot loop;
2. restarts it in the chosen mode;
3. waits until it has booted again, which it tells by the node's boot ID
   changing, so a node that has not gone down yet is never taken for one that
   is back; then until it is `Ready`; then until every DaemonSet that had a
   Ready pod on it, Cilium and ztunnel among them, has a Ready pod again
   that is another pod, or the same pod with new container IDs, since right
   after a quick reboot the API can still show the old containers Ready;
4. uncordons it and removes the annotation;
5. deletes the Failed pods left on it, and prints how many of each kind:
   those with reason `Terminated` that the kubelet's graceful node shutdown
   killed (message "Pod was terminated in response to imminent node
   shutdown.", or a `DisruptionTarget` condition with reason
   `TerminationByKubelet`), those it refused with `NodeShutdown`, `Evicted`
   ones, and those whose container status is `ContainerStatusUnknown`. A
   Failed pod with any other reason or message, such as a Job's pod that
   exited with `Error`, and every pod that is not Failed, stay;
6. checks that the node's ztunnel holds every pod of the mesh on it, and
   repairs the pods outside it, as `mesh -repair` does (The mesh check,
   below): it evicts them one at a time, at most three on one node, and
   waits for each to be gone and its workload to be back where it was. An
   eviction a PodDisruptionBudget refuses is tried again for up to five
   minutes; an eviction that fails otherwise is not tried again. A pod it
   does not repair is named once and not waited for, the restart goes on,
   and the run fails at its end, naming it. While it waits it names the pods it waits on: one
   outside the mesh, or one too new to judge;
7. waits until every Deployment and StatefulSet that had a pod on it, and was
   available before the restart, is available again. This, not the node
   alone, is what catches a dependency coming back late, as Keycloak did for
   Quay. One that was not available before is named and not waited for.
   Step 6 comes first, so a workload whose pod was outside the mesh, and
   refused by its peer, as Quay was by `quay-redis`, is waited for once its
   pod is made again.

Only then does it move to the next node.

It does not drain. A drain would not keep pods in place either: the
kubelet's graceful node shutdown stops the node's pods, and their
controllers recreate Deployment and StatefulSet pods on the other workers,
which are not cordoned, so pods and their RBD volumes can move, and a
StatefulSet's new pod can wait in `Multi-Attach` until the old node reports
the volume unmounted. Step 7 is what waits for those moved and recreated
workloads. What a drain would add is evicting them first, through
PodDisruptionBudgets, which the shutdown does not honor; whether to add
`-drain` is left for later.

It drives `kubectl` and `talosctl` (`-kubectl`, `-talosctl`), which act with
the kubeconfig and talosconfig `KUBECONFIG` and `TALOSCONFIG` name, and
reaches Talos at the VM's own address, from its config or its network
snippet, or the node's `InternalIP` when the snippets mount is not there.
`-talosctl` defaults to plain `talosctl`, so a cluster whose
`talosVersion` differs from that binary, or a machine that has only
`talosctl-<version>`, passes `-talosctl talosctl-<version>`.
Before it changes anything it checks the token's privileges and refuses
unless:

- every node is `Ready`, the control plane included, since it runs the
  Cilium agent like every node. The check runs again before each node;
- every target is a running VM of the cluster with a Kubernetes node of the
  same name, and the VM's address and the node's `InternalIP` agree, which
  also catches a `KUBECONFIG` of another cluster;
- every target worker has a Ready pod of each `-require-daemonsets`
  (default `kube-system/cilium,istio-system/ztunnel`).

The control plane is restarted only when `-nodes` names it. With one control
plane the Kubernetes API is down while it restarts; `restart` waits through
that for its new boot ID, then for `Ready` and its Cilium agent and envoy.

`-timeout` (15m) bounds one node, from cordon to its workloads being
available. A failure or a timeout stops the run at that node and does not go
on to the next. A node that fails before it is uncordoned is left cordoned,
so nothing is scheduled onto a node that did not come back; the error says
so, and names the nodes not restarted and the `-nodes` to rerun them with.
A rerun uncordons a node a failed run left cordoned, which it knows by the
annotation; a node someone else cordoned, without it, stays cordoned after
its restart.

A power cycle that fails or times out in the shutdown can leave the VM still
shutting down, and one that fails in the start leaves it stopped; a rerun
refuses a stopped VM, so the error says to start it in Proxmox.

`-dry-run` does the same reads and checks and prints every node's steps,
with the exact `kubectl` and `talosctl` commands, and changes nothing. In
`-mode power-cycle` Proxmox prints the calls of each power cycle under its
step, as it does before it sends them in a real run.

### The mesh check

A pod that outlives its node's reboot can come back outside Istio's ambient
mesh. The kubelet makes the pod's sandbox again before `istio-cni-node` is
chained into the node's CNI configuration, so the pod gets its network from
Cilium alone. When `istio-cni-node` starts, it cannot find the pod's new
network namespace, and logs `failed to reconcile inpod rules for pod ...
can't find netns for pod`. The pod keeps its annotation
`ambient.istio.io/redirection: enabled`, but the node's ztunnel does not hold
it. Its traffic carries no identity, and the pod does not enforce its own
`AuthorizationPolicy`. Istio's repair controller does not cover ambient pods
([The fix in Istio](#the-fix-in-istio), below).

`talosvm mesh` finds such pods. It needs `kubectl` and the cluster's
kubeconfig alone, and no Proxmox credentials:

```sh
go run ./providers/talos/cmd/talosvm mesh -cluster treasury           # names each pod outside the mesh; changes nothing
go run ./providers/talos/cmd/talosvm mesh -cluster treasury -repair   # evicts each one its controller makes again
```

For each node that runs a ztunnel, it reads the ztunnel's `config_dump`
through `kubectl port-forward` to port 15000. The API server's pod proxy
cannot reach that port: ztunnel serves it on the pod's loopback alone, and
the proxy's connection is refused. The keys of `workloadState` in the dump are
the UIDs of the pods the ztunnel holds. A pod is in the mesh when the node's
ztunnel holds it. The pods it must hold are the `Running` pods that
`istio-cni` enrols:

- a pod with the annotation `ambient.istio.io/redirection: enabled`;
- else a pod labelled `istio.io/dataplane-mode: ambient`, or a pod in a
  namespace with that label, unless the pod is labelled
  `istio.io/dataplane-mode: none`, has a sidecar or the annotation set to
  anything else.

A pod on the host's network, or in `kube-system`, which the chart excludes,
is never one. Only an entry of `workloadState` in state `Up` counts as held;
one in another state, such as `Pending`, does not. A pod is judged only when
its sandbox (`PodReadyToStartContainers`) is older than `-grace` (30s):
`istio-cni` adds a pod while it makes the sandbox, so a younger pod may not
be held yet. A node is judged only when its ztunnel and `istio-cni-node` pods
are `Running`, not being deleted, and have been `Ready` for longer than
`-grace`, so a ztunnel that has just started and holds nothing yet does not
make every pod look outside the mesh. A node with no ztunnel pod in any
phase, as the control plane, is not a node of the mesh. A dump without
`workloadState` is a failed read, and never a ztunnel that holds nothing.
Each node's pods are read again just before its ztunnel.

Without `-repair` it changes nothing, names each pod outside the mesh, and
exits 1 if there is one. With `-repair` it repairs them, one at a time:

1. It evicts the pod through the Eviction API, so its
   PodDisruptionBudgets hold, with the pod's UID as a precondition, so a pod
   made since under the same name is never evicted in its place. A pod that
   is gone, or was made again, already is said to be already gone. An
   eviction that is refused or fails is named, and the repair goes on to the
   next pod.
2. It waits for the pod to be gone, then for its workload to be back where
   it was: the Deployment of its ReplicaSet, or its StatefulSet, DaemonSet or
   CloudNativePG Cluster, with as many replicas available as before the
   eviction. A workload that was short of its replicas before is not waited
   for past that. Only then does it evict the next, so two replicas of one
   workload are never down together. `-timeout` (5m) bounds the repair of
   one pod. A repair that does not finish stops the evictions for the rest
   of the run.

Its controller makes the pod again, with a new sandbox, which `istio-cni`
adds to the mesh. It evicts only a pod whose controller is a ReplicaSet,
StatefulSet, DaemonSet or CloudNativePG Cluster (`postgresql.cnpg.io`), the
owners it knows make a pod again. It names every other pod outside the
mesh, one with no controller among them, for you to delete and recreate by
hand. A Job's pod is named too: an eviction counts against the Job's
`backoffLimit` and can fail it.

Two limits keep a fault of the mesh from becoming an outage. On a node whose
ztunnel holds no pod, or where more than half of the node's pods of the mesh
look outside it, the ztunnel is more likely wrong than the pods, so it evicts
nothing there and names the node and its pods. So a node where most of its
pods of the mesh, or its only pod of the mesh, look outside it is named, not
repaired. A run evicts at most `-max-repairs` (3) pods, and names the rest:
more than that is for a person to look at. A run exits 1 when it leaves a
pod outside the mesh, when a node's ztunnel cannot be read, or when a node
cannot be judged yet: run it again.

On 2026-12-02 its first run, without `-repair`, found four pods outside the
mesh, two on marina-general-2 (`hello-two/web`, `secrets-manager`) and two on
treasury-general-2 (`seabank-controller-manager`, `secrets-manager`). Each
had its sandbox made again at a reboot, and `istio-cni-node` had logged
`can't find netns for pod` for the marina pods. A port-forward and `jq` by
hand showed the same for marina-general-2. Shipyard and cartography had none.

`restart` runs the same check and repair on each node as its step 6
(Restarting nodes, above), with a cap of three evictions on each node. A reboot that `restart` does not drive, such as the hosts' power
coming back, needs the timer below.

#### The mesh repair timer

A systemd user timer on the operator's machine, the claude VM,
`mesh-repair@<cluster>.timer`, runs `talosvm mesh -cluster <cluster> -repair`
ten minutes after the machine starts and every ten minutes after. The units
are in [`systemd/`](systemd/). A run that leaves a pod outside the mesh, or
cannot judge a node, fails, and `systemctl --user --failed` lists the unit
until a run passes. The claude VM runs on the garage too, so it starts again
when the hosts' power comes back, and its first run comes ten minutes later.

The service runs an installed `talosvm`, so it depends on no checkout. Build
and install it again after a change to the program or the units. From the
repository's root, with `cluster` set:

```sh
go build -o ~/.local/libexec/holos/talosvm ./providers/talos/cmd/talosvm
install -D -m 0644 -t ~/.config/systemd/user providers/talos/systemd/mesh-repair@.service providers/talos/systemd/mesh-repair@.timer
loginctl show-user "$USER" -p Linger   # yes, or: sudo loginctl enable-linger "$USER"
systemctl --user daemon-reload
~/.local/libexec/holos/talosvm mesh -cluster $cluster   # what the first run will evict
systemctl --user enable --now mesh-repair@$cluster.timer

systemctl --user start mesh-repair@$cluster.service     # one run now; returns when it is done
journalctl --user -u mesh-repair@$cluster -n 20 -o cat
systemctl --user list-timers
```

What this leaves open:

- The timer uses the cluster's admin kubeconfig. It needs less: `get` and
  `list` on pods and namespaces, `create` on `pods/portforward` in
  `istio-system`, `create` on `pods/eviction`, and `get` on ReplicaSets,
  Deployments, StatefulSets, DaemonSets and CloudNativePG Clusters. RBAC
  cannot limit an eviction to pods outside the mesh.
- It evicts a pod up to ten minutes after the node is back. Until then the
  pod is outside the mesh.
- It is not installed on any cluster yet.

#### The fix in Istio

Checked on 2026-12-02 against Istio's source and release notes. The
istio-cni repair controller (`repair.enabled`, `repairPods`, `deletePods`,
`labelPods` in the chart's values) flags only pods with a sidecar whose
`istio-validation` init container failed, so it does nothing for an ambient
pod. The chart's `ambient.reconcileIptablesOnStartup`, already `true`, is the
reconcile that fails with `can't find netns for pod`. Upstream the bug is
istio/istio#60882 (open) and #55968 (closed by the stale bot, not fixed).

Istio 1.31.5, released on 2026-12-02, carries istio/istio#61183 (the
cherry-pick #62923), which adds re-enrolment for a pod whose network namespace
was replaced, and the setting `AMBIENT_RECONCILE_ENROLLMENT_INTERVAL`,
off by default. With it set, `istio-cni-node` checks every pod with the
annotation at that interval, and adds again a pod whose network namespace it
does not have. The variable is a Go duration, read by the node agent in
`cni/pkg/nodeagent/options.go`; 0, the default, turns the check off. 1.31.5
also re-enrols such a pod, with no setting, when its IPs change. This reads
as the fix for this bug.

Every cluster runs 1.31.5 or later with the interval at `1m`, set as the istio-cni
chart's `env` (`holos/components/istio-cni`). Marina took it first. On
2026-12-03 three of its workers were rebooted with `talosctl reboot`, with no
cordon and no `talosvm restart`. After marina-general-1's reboot, istio-cni's
startup reconcile failed for `ate-system/atenet-egress` with `can't find
netns for pod`. A second later it logged `pod is no longer in the network
namespace it was enrolled in, re-enrolling it` and added the pod to the mesh
again. `talosvm mesh` found every pod held after each reboot, and nothing was
deleted by hand.

Two other settings do not help: `istioOwnedCNIConfig` (Istio 1.27 and later) stops Cilium from
overwriting Istio's entry at boot, but the reporters of #60882 say a race
remains. The node taint that istiod removes once `istio-cni` is ready
(`pilot.taint.enabled`) is `NoSchedule`, which does not stop a pod already
on the node from starting again after a reboot.

So istio-cni now repairs this itself. `talosvm restart` keeps its mesh step,
and `talosvm mesh` and the timer stay as a second check, for a case the fix
does not cover.

### Config

A cluster's config is its `talosvm.json`. It records the Talos version,
addresses and sizes the cluster was made with, with the endpoint name and
Kubernetes version of one that states its own, and nothing in it is secret.

A site's clusters live in its site directory, outside the distro, which
`-site-dir` names, or else `HOLOS_SITE_DIR`:

```
<site directory>/
  network.json                 the site's node network (below)
  clusters/<cluster>/
    talosvm.json               the cluster's config
    systemd/...                drop-ins, such as etcd-snapshot@<cluster>.service.d
```

`-cluster` finds the file there, and otherwise at
`providers/talos/clusters/<cluster>/talosvm.json` from the repository root,
the nearest directory at or above the working directory whose `go.mod`
declares `go.holos.run/distro`, so the commands run from anywhere in the
repository. That is where the distro's own clusters are: tidepool, whose
file carries its network, a Docker subnet, and needs no site directory. The
garage's clusters are in its site directory, which is private, and
[`examples/site/`](../../examples/site/) is an example of one to copy.
`-config` names another file instead.

`create` and `resize` refuse a cluster with no file, naming the path, and
refuse to run outside the repository without `-config` or a site directory
that has the cluster: falling back would let a mistyped name build from the
defaults. `list`, `restart` and `destroy` use the file when it is there and go
on without it, finding the cluster's machines by name, but first print a
warning that names the paths they looked at and `-site-dir`: a site's
cluster has no file in the distro, so a run that forgot the site directory
lands there, and these commands act on real machines all the same. A file that is there but cannot be read or decoded is an error
for every command, and so is a `-config` that does not exist.

#### The site's node network

A Proxmox cluster's node network is its site's, in the site directory's
`network.json`: the node subnet, its gateway, the nameserver the nodes use,
and the reserved ranges no node may take, such as the ingress Gateways'
LoadBalancer addresses. One file holds them for every cluster of the site,
so the reservations have one copy and a cluster's own file cannot move it into
one. The values here are examples (RFC 5737); a site's are its own.

```json
{
  "nodeSubnet": "192.0.2.0/24",
  "gateway": "192.0.2.1",
  "nameserver": "198.51.100.1",
  "reservations": [
    { "name": "manual", "first": "192.0.2.20", "last": "192.0.2.29", "reason": "hand-made VMs for manual testing" },
    { "name": "ingress", "first": "192.0.2.30", "last": "192.0.2.49", "reason": "ingress Gateway LoadBalancer addresses, one block of four per cluster" }
  ]
}
```

`talosvm` refuses a `network.json` with an unknown key, a gateway or a
reservation outside `nodeSubnet`, a reservation whose `first` is after its
`last`, or two reservations that overlap. `create`, `resize`, `restart` and
`gen`, `apply` and `up` refuse a Proxmox cluster without a site directory,
naming `-site-dir`, or with one that has no valid `network.json`; `list` reads
the file for the addresses it shows when it is there, and says on standard
error that they are blank when it is not, and `destroy`, `check`,
`bootstrap`, `labels`, `trust` and `root` need none: those four steps check
what the cluster's file says, without its addresses against the network,
when there is no site directory. Before `create`, `resize`, `gen`, `apply` and
`up`, and the other steps when there is a site network, every cluster's node
addresses are checked: the
cluster's own, and those of every other Proxmox cluster in the site
directory, must be inside the subnet, outside every reservation and the
gateway, and no two VMs of the site may share one. A cluster's file that
leaves out `firstAddress` starts at the first address after the gateway and
every reservation.

```sh
go run ./providers/talos/cmd/talosvm list -cluster <cluster> -site-dir <site directory>
HOLOS_SITE_DIR=<site directory> go run ./providers/talos/cmd/talosvm create -cluster <cluster> -dry-run
```

The file sits over the built-in defaults below. It overrides only the fields
it names, except that `pools` replaces the default pools as a whole; unknown
fields are an error. `-cluster`, `-first-address` and `-workers` (the first
pool's count, on `create` and `resize`) override the file.

The file holds both layers' settings, with flat keys as before the split:
`nodes`, the storages, `diskSSD` and `searchDomain` are the Proxmox
provider's (`proxmox.Config`), and the rest is the cluster's
(`talos.Config`), whose `bridge` default is the provider's vnet and whose
`firstAddress` default is the site's first node address. The nameserver is
the site's, in `network.json`. The example's address is RFC 5737's.

```json
{
  "cluster": "treasury",
  "talosVersion": "v1.14.4",
  "nodes": [],
  "diskStorage": "local-zfs",
  "isoStorage": "garage",
  "snippetStorage": "garage",
  "diskSSD": true,
  "bridge": "k8s",
  "searchDomain": "lan",
  "firstAddress": "192.0.2.50",
  "controlPlane": { "count": 1, "cores": 2, "memoryMiB": 8192, "diskGiB": 32 },
  "pools": [
    { "name": "general", "count": 3, "cores": 4, "memoryMiB": 16384, "diskGiB": 64 }
  ]
}
```

- `cluster` has no default: every command names the cluster it acts on. A
  cluster's file's `cluster` is the name of its directory.
- `talosVersion` picks the Image Factory ISO, and the cluster steps the
  `talosctl`, the machine configs and the installer tag by it, so one cluster
  can lead another on a patch. The cluster steps take it from the file alone,
  never from the default.
- `endpoint`, not set by default, is a DNS name for the cluster's Kubernetes
  endpoint: a lowercase name of at least two labels, the last starting with a
  letter, with no scheme, port or trailing dot, such as `api.example.internal`.
  `talosvm gen` generates the cluster with `https://<endpoint>:6443` in place of
  `https://<control plane address>:6443`, so the kubeconfig, the nodes' machine
  configs and the service account issuer carry the name. Set it before the first
  `gen`: the endpoint and the issuer are fixed when the configs are generated.
  The name must resolve to the control plane's address for `kubectl`, for the
  nodes and in pods; what that costs is in [ADR
  0001](../../docs/adr/0001-talos-cluster-profile.md). `talosctl` stays on the
  address. Every node's patch also carries a `StaticHostConfig` that maps the
  name to the control plane's address, so a node that boots while the router's
  resolver is down can still reach the API server. It is a second place that
  knows the control plane's address, which has to change with the router's line
  if control plane nodes are ever added. A cluster generated before this has no
  such document until its next `gen` and `apply`. Whether pods see the entry
  through CoreDNS has not been checked.
  `gen` resolves the name against the nodes' nameserver, the `nameserver` of
  the site's `network.json`, and the local resolver before it generates
  anything, and stops unless both answer the control plane's address, naming the `address=/<endpoint>/<address>`
  dnsmasq line to add (the DNS section of
  [`providers/proxmox/README.md`](../proxmox/README.md)): a name with no line
  of its own would answer with the cluster's wildcard, the Gateway address,
  where nothing listens on 6443.
- `kubernetesVersion` is the Kubernetes release `gen` generates the cluster with,
  such as `1.37.2`, without a leading `v`. Its default is
  `DefaultKubernetesVersion` in [`cluster.go`](cluster.go).
- Every command that builds from the file, `create`, `resize` and the cluster
  steps, refuses an `endpoint` or `kubernetesVersion` that is not of the form
  above, an empty string included. `null` is the same as leaving the field out.
  One program reads the file, so a key is matched in any case, as Go's JSON
  does, and a key it does not know is refused.
- `nodes` is the Proxmox nodes to spread VMs across, round robin, starting
  with the control plane. Empty means every online node, sorted by name;
  naming them keeps placement stable when a host is down, and `create` refuses
  the whole run while a named node is offline. `controlPlane` and each pool
  take their own `nodes` to pin a group, and `create` refuses the whole run
  while one of those is offline too, even for a pool with `count: 0`.
- `firstAddress` is the cluster's first node address. VMs take consecutive
  addresses in the order `cp-1`, then each pool's workers. `controlPlane` and
  each pool take an `addresses` list instead, one per VM.
- The control plane count must be odd, for etcd; sizes must meet the Talos
  minimums of 2 cores, 2048 MiB and 10 GiB. `diskGiB` asks compute for a disk,
  which needs a provider with disks; `0` asks for none, which a provider whose
  machines install Talos to their disk, as Proxmox's do, refuses.
- `controlPlane` and each pool take `diskStorage`, where compute keeps that
  group's disk in place of its default, such as a Proxmox storage, beside a
  `diskGiB`. It keeps a control plane's etcd off a pool that is fast for
  workers but slow to sync, such as one consumer SSD without power-loss
  protection.
- `controlPlane` and each pool take `publishedPorts`, a list of
  `{"hostAddress", "hostPort", "port", "protocol"}` that maps a port of the
  host the machines run on to a port of the group's one machine, for a
  provider whose machines nothing outside the host can reach. `hostAddress`
  defaults to `127.0.0.1` and `protocol` to `tcp`. It needs a provider with
  published ports, which Proxmox is not: a VM has an address of its own.
  Docker publishes each on a loopback address alone.
- `controlPlane` and each pool take `evictionMarginMiB`, how far below its
  memory limit a node's kubelet evicts pods, from 1 to half of `memoryMiB`. It
  needs a provider with a shared kernel, whose machines see the host's memory,
  and such a provider requires it: `gen` sets the node's hard eviction
  threshold from it ([Patches](#patches)).
- `provider` names the compute provider that makes the machines: `proxmox`,
  which a file that leaves it out means, or `docker`, Talos containers on the
  Docker of the machine `talosvm` runs on. A name `talosvm` does not know is
  refused, and so is a file that sets the other provider's keys. A Docker
  file's one key of its own is `subnet`, its network's IPv4 subnet
  ([Docker provider](../docker/README.md#config)). tidepool's file,
  [`clusters/tidepool/talosvm.json`](clusters/tidepool/talosvm.json), names
  `docker`: Talos v1.14.7 and Kubernetes 1.37.2, `tidepool-cp-1` at
  10.213.17.10 with a 3.5 GiB memory limit, 2 CPUs and a 398 MiB eviction
  margin, and `tidepool-general-1` at .11 with 7 GiB, 4 CPUs and 654 MiB, no
  disks, on the Docker network `tidepool` (its `bridge`) with the subnet
  10.213.17.0/24, which `holos/clusters.cue` records too, and the worker
  publishing the ingress gateway's node ports on the host's loopback, 443 to
  30443 and 80 to 30080. `cores` is a CPU limit on Docker.
  [`clusters/tidepool-large/talosvm.json`](clusters/tidepool-large/talosvm.json) is the
  same with 5 GiB and 9 GiB, on the network `tidepool-large`, 10.213.18.0/24.
- A pool takes `taints`, `labels` and `adminLabels` for its nodes, all optional
  ([A pool for one kind of workload](#a-pool-for-one-kind-of-workload)).
  The cluster steps check them as `create` and `resize` do, and refuse a
  cluster with a worker whose pool the file does not have, which would register
  untainted.

### A pool for one kind of workload

A microVM pool is a second pool entry:

```json
{
  "name": "microvm", "count": 2, "cores": 8, "memoryMiB": 16384, "diskGiB": 100, "nodes": ["<host-a>", "<host-c>"],
  "taints": ["ate.dev/sandboxClass=microvm:NoSchedule"],
  "labels": ["node.kubernetes.io/exclude-from-external-load-balancers="],
  "adminLabels": ["node-restriction.kubernetes.io/sandbox-class=microvm"]
}
```

| List | Form | Set by | Accepts |
| --- | --- | --- | --- |
| `taints` | `key=value:Effect` | the kubelet, as the node registers | one taint of a key and effect |
| `labels` | `key=value` | Talos, with the node's own credentials | any label but `holos.run/nodepool` and Kubernetes's own; of those only `node.kubernetes.io/` and `kubelet.kubernetes.io/` |
| `adminLabels` | `key=value` | `talosvm labels`, with the admin kubeconfig | `node-restriction.kubernetes.io/` labels alone |

The value may be empty, and then its `=` may be left out. `gen` writes the first
two into each node's config; `labels` sets the third once the nodes have joined.

- **A taint takes effect only when a node first registers.** It is the kubelet's
  `registerWithTaints`, which the kubelet reads as it makes its Node. A taint
  added to or taken from a pool whose nodes have joined changes nothing on them,
  and nothing reports it: set it with `kubectl taint` too, or delete the Node
  and restart its kubelet. `talosctl validate` does not look inside the kubelet's
  configuration either, so only this repository's checks see a wrong taint.
- **A node that registers again loses its admin labels**, as one that was reset,
  or whose Node was deleted, does. It fails closed: workers that select the label
  find no node and stay `Pending`. `talosvm labels` sets them again.
- **A label taken out of `adminLabels` stays on its nodes.** `labels` removes
  none; take it off with `kubectl label`.
- **None of this is access control** beyond what [ADR
  0001](../../docs/adr/0001-talos-cluster-profile.md) says. The taint keeps off
  pods that do not tolerate it, and anyone who can make a pod can write the
  toleration. The admin label keeps a node from placing itself in the pool, so
  what selects it lands on a node an admin chose. It does not keep anything else
  off that node. The labels in `labels` are the node's own word.

### Adding a pool to a running cluster

`gen` and `apply` apply config to every node again, not to the new ones alone.
A node whose config `gen` has not changed takes it without a change, but any
other difference goes with it: a patch edited since the last `apply`, and what
was patched in live and is not in the saved configs. The private root is
not such a patch once `talosvm trust` has written `trusted-roots.yaml`: `gen`
puts it in every node's config, the new ones' included, and `apply` keeps it
([The cluster's private root](#the-clusters-private-root)). A cluster whose
state directory lacks the file runs `trust` and `gen` first, or `apply` takes
the root off its workers. The new nodes still need a restart, since
containerd reads the trust store when it starts; it comes after `labels`,
which waits for them to join.

Add the pool to the cluster's `talosvm.json`, after the pools that are there:
VMs take their addresses in order, and `create` refuses a pool that would move
another's. Then, from the repository root, with `cluster` set, the Proxmox
credentials loaded, `new` the new VMs' addresses and `names` their names, each
on one line with a space between, and `talosctl` the one of the cluster's
version:

```sh
go run ./providers/talos/cmd/talosvm create -cluster "$cluster" -dry-run   # the new VMs alone
go run ./providers/talos/cmd/talosvm create -cluster "$cluster"
for a in $(echo "$new"); do
  until talosctl get machinestatus -n "$a" --insecure >/dev/null 2>&1; do sleep 5; done
done

go run ./providers/talos/cmd/talosvm gen -cluster "$cluster"

# What apply would change on each node that is already configured.
export TALOSCONFIG=~/.config/holos/talos/$cluster/talosconfig
jq -r '.[] | "\(.name) \(.address)"' ~/.config/holos/talos/$cluster/nodes.json | while read -r n a; do
  case " $new " in *" $a "*) continue ;; esac
  # Stop if one would reboot, or shows more than the order of its documents.
  talosctl apply-config -n "$a" -e "$a" --dry-run --file ~/.config/holos/talos/$cluster/nodes/$n.yaml </dev/null
done

go run ./providers/talos/cmd/talosvm apply -cluster "$cluster"
go run ./providers/talos/cmd/talosvm labels -cluster "$cluster"
kubectl --kubeconfig ~/.config/holos/talos/$cluster/kubeconfig get nodes \
  -o custom-columns='NAME:.metadata.name,TAINTS:.spec.taints[*].key'

# containerd on the new nodes reads the root from their next start:
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
# restart refuses a node that is not Ready or has no Ready Cilium and ztunnel pod.
kubectl wait --for=condition=Ready node --all --timeout=10m
kubectl -n kube-system rollout status ds/cilium --timeout=10m
kubectl -n istio-system rollout status ds/ztunnel --timeout=10m
go run ./providers/talos/cmd/talosvm restart -cluster "$cluster" -nodes "$(echo "$names" | tr ' ' ,)"
```

`labels` waits up to ten minutes for the nodes to join, and fails, naming it,
when one has not or is without a label. It can be run again. A node has joined
once it has an address, before it is `Ready`, so `labels` can return while the
new nodes are still `NotReady`: on marina, `restart` run then refused them.
`apply` does not wait between nodes, and a change that needs a reboot reboots
them all, which is what the dry run is for.

## Machine configuration

`talosvm create` stops at VMs in Talos maintenance mode. The cluster steps,
`talosvm gen`, `apply`, `bootstrap` and `labels`, or `up` for all four, turn
them into a Kubernetes cluster with `talosctl` and the patches committed here,
as [ADR 0001](../../docs/adr/0001-talos-cluster-profile.md) decided. They are
a thin wrapper: they read the node inventory from compute, as `talosvm list`
does, and run `talosctl` and `kubectl`. They were a shell script,
`cluster.sh`, until the compute contract was reshaped around machines; they
moved into `talosvm` so that what depends on the provider, the installer image
and install disk and the mode `talosctl validate` checks a config in, is asked
of the contract's optional interfaces. On Proxmox they generated the configs
the script did, byte for byte, when they moved, and take the same steps in the
same order.

The result is one control plane node and the workers, bootstrapped, with no
CNI and no kube-proxy. Every node stays `NotReady` until Cilium is installed,
the control plane included: the Cilium agent and envoy run there, as upstream
Talos runs its CNI, so the API server reaches Services in the cluster, and
Talos's default `node-role.kubernetes.io/control-plane:NoSchedule` taint
keeps every other pod off it (ADR 0003). The API server reaches every
admission webhook by the Service its configuration names (Admission
webhooks, below).

### Patches

| File | Applies to | Sets |
| --- | --- | --- |
| [`patches/all.yaml`](patches/all.yaml) | every node | KubePrism on `127.0.0.1:7445`; sysctls for sandbox density and user namespaces |
| [`patches/controlplane.yaml`](patches/controlplane.yaml) | control plane | Flannel deleted, kube-proxy disabled, Talos's CoreDNS disabled; API server `runtime-config=certificates.k8s.io/v1beta1=true` and `enable-aggregator-routing=true` |
| [`patches/worker.yaml`](patches/worker.yaml) | workers | the user volume `local-path-provisioner`: the directory `/var/mnt/local-path-provisioner`, which the kubelet sees and local-path keeps its volumes in |
| `clusters/<cluster>/all.yaml` (optional, committed; the laptop clusters' alone) | every node of the cluster | whatever that one cluster needs on every node; a laptop cluster's, the registry mirror for its plain registry |
| `clusters/<cluster>/controlplane.yaml` (optional, committed; the laptop clusters' alone) | the cluster's control plane | whatever that one cluster needs; a laptop cluster's, its kubelet reservations |
| `clusters/<cluster>/worker.yaml` (optional, committed; the laptop clusters' alone) | the cluster's workers | the same for the workers; a laptop cluster's, its kubelet reservations |
| `nodes/<vm>.patch.yaml` (generated) | one node | `topology.kubernetes.io/region` and `zone`, and on workers `holos.run/nodepool` and the pool's `labels` and `taints`; on a shared kernel, the node's hard eviction threshold |

The sysctls:

| Sysctl | Value | Source |
| --- | --- | --- |
| `net.ipv4.neigh.default.gc_thresh1` | 4096 | Substrate's GKE node pool (`tools/setup-gcp/cmd/cluster.go`) |
| `net.ipv4.neigh.default.gc_thresh2` | 16384 | same |
| `net.ipv4.neigh.default.gc_thresh3` | 32768 | same |
| `fs.inotify.max_user_instances` | 65536 | same |
| `fs.inotify.max_user_watches` | 1048576 | same |
| `user.max_user_namespaces` | 11255 | Talos's user namespace test patch; Talos defaults it to 0 |

tidepool's patches hold its kubelet reservations and no eviction threshold. A
Talos container's kubelet reads the host's MemTotal as its capacity whatever
the container's memory limit, and measures `memory.available` against its own
cgroup, so the hard threshold that evicts at a margin below the limit is

```text
memory.available = MemTotal - (limit - margin)
```

which `gen` works out for each node of a provider with a shared kernel, from
the host's memory as the provider reports it, the node's `memoryMiB` and its
group's `evictionMarginMiB`, and writes into the node's patch as
`evictionHard`, with the kubelet's other default signals restated
(`imagefs.available` 15%, `imagefs.inodesFree` 5%, `nodefs.available` 10%,
`nodefs.inodesFree` 5%), since a kubelet given any `evictionHard` sets the
signals it leaves out to zero. `gen` prints each node's threshold, and refuses
a host with less memory than a node evicts at. On
a 16 GiB host whose MemTotal reads 15986 MiB, the worker, with a 7168 MiB
limit and a 654 MiB margin, gets 15986 - (7168 - 654) = 9472Mi and evicts at
6514 MiB; the control plane, 3584 MiB and 398 MiB, gets 12800Mi. Allocatable
is then limit - margin - reservations on any host: 5490 MiB on the worker and
2418 MiB on the control plane. A static value would be wrong on every other
host: on one reading 15.0 GiB, 9472Mi evicts below the worker's expected
working set and the node never leaves MemoryPressure, and on a larger one it
evicts above the limit, after the OOM killer. `holos/rendertest`'s
`TestTidepoolWorkerMemoryRequests` reads the worker's margin from
`talosvm.json`. tidepool-large's margins and reservations are the same, so its
allocatable is 7538 MiB on the worker and 3954 MiB on the control plane.

tidepool's nodes are Talos containers, whose network namespace has no
neighbor table files, so Talos fails on the three `gc_thresh` sysctls in a
loop. They are in `patches/all.yaml`, which every cluster takes, so `gen`
leaves them out of the shared patch for a provider with a shared kernel, and
fails if the shared patch stops setting any of them once. The other sysctls
of the shared patch are set on such a host itself, and stay set after the
cluster is gone ([Docker provider](../docker/README.md#what-a-container-is)).

The node labels come from `talosvm list`: region is the Proxmox cluster
(`garage`), zone is the Proxmox node the VM was created on, and the pool is
the worker's pool label, which Proxmox keeps as its `talosvm-pool-<name>` tag. A VM moved to another Proxmox node
keeps its old zone until `gen` and `apply` run again.

The patches in `patches/` name no cluster, node or address. `gen` adds the
rest:

- the cluster's own patches, `clusters/<cluster>/all.yaml` on every node,
  `clusters/<cluster>/controlplane.yaml` on the control plane and
  `clusters/<cluster>/worker.yaml` on the workers, if the files exist;
- the cluster name and the endpoint, `https://<control plane address>:6443`, or
  `https://<endpoint>:6443` when the cluster's config sets `endpoint`, with no
  VIP;
- the installer image `factory.talos.dev/nocloud-installer/<schematic>:<talosVersion>`,
  where the schematic is read from the control plane node itself
  (`talosctl get extensions`), or taken from `INSTALLER` when set. It must
  be the schematic `talosvm create` printed, so the installed system keeps
  the extensions and the `nocloud` platform;
- the Talos config of the minor release of the cluster's `talosVersion`, such
  as `v1.14`, and Kubernetes `1.37.1`, the default in the script, or the
  config's `kubernetesVersion`.

The machine config has no network section. The installed system is still the
`nocloud` platform, so it keeps reading the /32 address, the on-link default
route and MTU 8950 from the VM's cloud-init snippet on every boot, exactly as
in maintenance mode.

### Secrets and state

Everything the cluster steps write lives outside the repository, in
`~/.config/holos/talos/<cluster>/` (or `$HOLOS_TALOS_DIR/<cluster>/`). They
run with a umask of 077, so directories are 0700 and files 0600:

| File | What it is |
| --- | --- |
| `secrets.yaml` | `talosctl gen secrets`: the cluster CAs, tokens and keys. Generated once and reused, so regenerating configs keeps the cluster's identity. |
| `nodes.json` | The inventory `gen` used: each machine's name, region, zone, role, pool and address, as compute listed it. |
| `nodes/<vm>.yaml` | Each node's full machine config, which embeds secrets. |
| `nodes/<vm>.patch.yaml` | Each node's patch, its labels and taints. |
| `talosconfig` | Talos API client config, endpoint and node set to the control plane's address, also when the config sets `endpoint`. |
| `kubeconfig` | Cluster admin kubeconfig. Its server is the endpoint: the config's `endpoint`, or else the control plane's address. |
| `trusted-roots.yaml` | The cluster's private root as a Talos `TrustedRootsConfig`, which `trust` wrote and patched onto the nodes and `gen` applies to every node from then on ([The cluster's private root](#the-clusters-private-root)). |
| `root-ca.pem` | The private root alone, 0644, which `root` wrote for this machine to trust. |

Back the directory up: without `secrets.yaml` and `talosconfig` the cluster
can no longer be administered, and no snapshot of its etcd can be restored.
[etcd snapshots](#etcd-snapshots) writes an encrypted copy every day, for a
cluster that has them.

### Bringing a cluster up

This section is steps 7 and 8 of [Adding a
cluster](../../holos/README.md#adding-a-cluster), the whole procedure for a
new cluster. A rebuild is [Rebuilding a
cluster](../../holos/README.md#rebuilding-a-cluster), which saves the cluster's
state with `cmd/state` before tearing it down, then uses that procedure from
step 8 and restores the state inside step 9.

`kubectl`, Go and the `talosctl` of the cluster's `talosVersion` are needed,
and `jq` for the commands run by hand below. `gen` and `apply` read the
inventory from Proxmox, which needs the Proxmox credentials and the snippets
mount described in the [Proxmox provider README](../proxmox/README.md#snippets);
without the mount Proxmox cannot tell a VM's address and `gen` refuses.
`bootstrap` and `labels` read the inventory `gen` saved, and need neither.

The cluster steps take `talosVersion` from the cluster's `talosvm.json`. They
run `TALOSCTL` when that is set, else `talosctl-<version>` on `PATH`, else plain
`talosctl`, and refuse any of them that is not that version, printing the
steps below for it. Install `talosctl` from the Talos release, checking its
checksum, starting from the repository root with `cluster` set to the cluster's
name:

```sh
# The site directory's file, or the distro's own for tidepool.
file=$HOLOS_SITE_DIR/clusters/$cluster/talosvm.json
[ -f "$file" ] || file=providers/talos/clusters/$cluster/talosvm.json
version=$(jq -r .talosVersion "$file")
asset=talosctl-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
cd "$(mktemp -d)"
gh release download "$version" -R siderolabs/talos -p "$asset" -p sha256sum.txt
grep " $asset\$" sha256sum.txt | shasum -a 256 -c -
mkdir -p ~/.local/bin
install -m 0755 "$asset" ~/.local/bin/"talosctl-$version"
```

The `talosctl` commands run by hand below mean that binary, under its own name
or a link named `talosctl`.

Then, from the repository root, with `cluster` set, the Proxmox
credentials loaded, and, for a Proxmox cluster, `HOLOS_SITE_DIR` naming the
site directory, or `-site-dir` on each `talosvm` command in a shell that
also renders (Usage, above):

```sh
set -a; . ~/.config/holos/proxmox.env; set +a

go run ./providers/talos/cmd/talosvm create -cluster "$cluster"

# create returns once Proxmox has started the VMs, before Talos is up. Wait
# until every node answers in maintenance mode (under a minute on the garage).
# Only for new VMs: a configured node never answers --insecure, so the loop
# would wait forever on a cluster that is already up.
for a in $(go run ./providers/talos/cmd/talosvm list -cluster "$cluster" -json | jq -r '.[].address'); do
  until talosctl get machinestatus -n "$a" --insecure >/dev/null 2>&1; do sleep 5; done
done

go run ./providers/talos/cmd/talosvm up -cluster "$cluster"

export TALOSCONFIG=~/.config/holos/talos/$cluster/talosconfig
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
talosctl health
kubectl get nodes -o wide --show-labels
```

`up` is `gen`, `apply`, `bootstrap` and `labels`, which also run alone:

- `gen` reads the inventory, generates `secrets.yaml` if it is missing, and
  writes every node's config. It refuses a cluster without exactly one
  control plane VM.
- `apply` sends each node its config: with `--insecure` to a node in
  maintenance mode, which installs Talos to `/dev/sda` and reboots, and over
  the authenticated API to a node that is already configured. A node that
  has not booted yet does not answer the insecure probe, so `apply` takes it
  for a configured node and the authenticated call fails, which is why the
  usage above waits for maintenance mode first; `gen` also reads the schematic from the control
  plane node over the same insecure API, unless `INSTALLER` is set.
- `bootstrap` waits for the control plane, bootstraps etcd (an etcd that is
  already bootstrapped is fine), and writes the kubeconfig once the API
  server answers.
- `labels` sets each pool's `adminLabels` on the nodes `gen` found, with the
  cluster's own kubeconfig whatever `KUBECONFIG` says. It waits up to ten
  minutes for them to join, labels those that have, and fails when one has not
  or is without its label. It labels nothing when a node is at another address
  than `gen` found, as another cluster's node of that name would be, or when
  `gen` found fewer nodes than a pool asks for. It needs no Proxmox credentials,
  and with no `adminLabels` it does nothing.

All four can be rerun. To change the patches on a running cluster, edit
them, then `gen` and `apply`.

`apply` sends every node its whole config, so it also takes off what was
patched in live ([Adding a pool to a running
cluster](#adding-a-pool-to-a-running-cluster)). The private root is not
among them once `talosvm trust` has written `trusted-roots.yaml`, since `gen`
puts it in every saved config ([The cluster's private
root](#the-clusters-private-root)); a cluster whose state directory lacks the
file runs `trust` and `gen` before an `apply`. Treasury's, cartography's and
marina's lacked it until 2026-12-01; every garage cluster has it now. To give a running
cluster one patch alone, patch it onto the nodes it is for. A cluster generated before
`patches/worker.yaml` existed takes the workers' volume this way, before the
platform's `local-path` with the path under `/var/mnt` is synced: on a node
without the volume the kubelet cannot make the directory, `/var/mnt` being
read-only to it, and local-path's helper pod fails with `read-only file
system`.

```sh
# From the repository's root.
export KUBECONFIG=~/.config/holos/talos/$cluster/kubeconfig
export TALOSCONFIG=~/.config/holos/talos/$cluster/talosconfig
for n in $(kubectl get nodes -l '!node-role.kubernetes.io/control-plane' \
    -o jsonpath='{.items[*].status.addresses[?(@.type=="InternalIP")].address}'); do
  talosctl -n $n patch mc --mode no-reboot -p @providers/talos/patches/worker.yaml --dry-run   # the diff: one UserVolumeConfig
  talosctl -n $n patch mc --mode no-reboot -p @providers/talos/patches/worker.yaml
  talosctl -n $n get volumestatus u-local-path-provisioner                                    # ready
done
```

Adding this document needs no reboot, as the dry run says. On marina, Talos
1.14.7, the volume was ready within seconds and the running kubelet saw it at
once. Run `gen` next: it writes the same document into the saved configs, and
until it has, an `apply` of them takes the volume off again. A volume
local-path made before keeps the path its PersistentVolume names, under
`/var/local-path-provisioner`.

#### tidepool, on Docker

tidepool comes up the same way, on a Linux machine with rootful Docker and a
kernel that runs Talos v1.14 as a container, with no Proxmox credentials. The
machines are containers on that machine's Docker
([Docker provider](../docker/README.md)), which `create` makes in seconds and
which reach maintenance mode a few seconds later. `tidepool.sh up`, at the
repository's root, runs every command below, and the rest of the bring-up,
in one command ([One command](../../holos/README.md#one-command)); they are
here for a step run alone.

```sh
go run ./providers/talos/cmd/talosvm check  -cluster tidepool
go run ./providers/talos/cmd/talosvm create -cluster tidepool
go run ./providers/plainregistry/cmd/plain-registry up -cluster tidepool
for a in $(go run ./providers/talos/cmd/talosvm list -cluster tidepool -json | jq -r '.[].address'); do
  until talosctl get machinestatus -n "$a" --insecure >/dev/null 2>&1; do sleep 2; done
done
go run ./providers/talos/cmd/talosvm up -cluster tidepool
```

`plain-registry up` runs tidepool's registry beside it, on the network
`create` made, at the address its registry mirror names
([The plain registry](../plainregistry/README.md)); every node takes the
mirror, `clusters/tidepool/all.yaml`, which sends an image named
`localhost:5001/<repository>` to it. Tearing down goes the other way:
`plain-registry down` before `talosvm destroy`, which cannot remove the
network while the registry runs on it. Neither the machines nor the registry
have a restart policy: after the host reboots, `talosvm create` starts the
machines and `plain-registry up` the registry, and the machines, which kept
their config, bring the cluster back themselves, with no `talosvm up`.
Run `tidepool.sh up` rather than those two: it also makes the mesh's pods
that started before istio-cni again. `tidepool.sh down` is the tear down,
which also takes the state directory
([One command](../../holos/README.md#restarting-tearing-down-and-starting-over)).

The worker publishes the ingress gateway's node ports on the host's
127.0.0.1:443 and :80 (`publishedPorts` in its `talosvm.json`), which is how a
browser and `kubectl` on the host reach `<service>.tidepool.localhost`. Once
the platform has synced `private-ca-bundle`, `talosvm trust` gives the nodes
the cluster's private root and `talosvm root` prints how to trust it on the
host ([The cluster's private root](#the-clusters-private-root)).

`check -cluster tidepool` is the whole preflight: the Docker daemon, the
kernel, and everything `create` checks, the memory, CPUs, subnet and ports
among them, without making anything. `gen` prints each node's eviction
threshold for this host. The machine
configs apply without a reboot, since nothing is installed, and `bootstrap`
returns once the API server answers; the nodes stay `NotReady` until the
platform installs Cilium. On a Ubuntu 26.04 VM with kernel 7.0, Docker 29.1.3
and 19994 MiB of memory, `create` took 9 seconds with the image pull and `up`
34 seconds, and the kubelets reported 5490 MiB allocatable on the worker and
2418 MiB on the control plane, as [Patches](#patches) works out.

### The cluster's private root

The platform mints each cluster's private root in the cluster, and neither
the root nor its key is in git ([The private
CA](../../holos/README.md#the-private-ca)), so the root can be read only from
a running cluster: trust-manager writes it to the ConfigMap `private-ca`,
key `ca.crt`, in every namespace once `private-ca-bundle` is synced. Two
commands take it from there, as the cluster's admin, with the kubeconfig in
the state directory. Both refuse a root that is anything but one self-signed
CA certificate, valid now, carrying critical name constraints that permit DNS
names alone and exclude every IP address: the constraint is what makes
trusting the root reasonable.

```sh
go run ./providers/talos/cmd/talosvm trust -cluster tidepool   # the nodes
go run ./providers/talos/cmd/talosvm root  -cluster tidepool   # this machine: prints, runs nothing
```

`trust` gives every node the root, as the garage does too, followed there by
`gen` and a restart of the workers ([Trusting the root on the
workers](../../holos/README.md#trusting-the-root-on-the-workers)). It writes
the root as a `TrustedRootsConfig` named `private-ca` to `trusted-roots.yaml`
in the state directory, patches it onto each node that does not yet trust it
with `talosctl patch machineconfig --mode no-reboot`, and reads each node's
`/etc/ssl/certs/ca-certificates.crt` back until the root is in it. A node
that already trusts the root is left alone, so a second run patches nothing,
and a node that fails is named and the run exits 1. From then on `gen`
generates every node's config with `trusted-roots.yaml`, after the cluster's
own patches, so an `apply` keeps the root rather than taking it off, and
prints the root's fingerprint as it does. After a rebuild with a new root,
remove the file before `up` and run `trust` again
([Rebuilding a cluster](../../holos/README.md#rebuilding-a-cluster)). On
tidepool, Talos v1.14.7 in a container, the two patches applied without a
reboot and the run took about a second. containerd reads the trust store
when it starts, and Talos refuses `talosctl service cri restart`, so a node's
pulls trust the root from its next start; tidepool pulls nothing through the
root, its registry being plain HTTP, so nothing waits for that.

`root` writes the root to `root-ca.pem` in the state directory, or to `-out`,
readable by all, and prints its subject, SHA-256 fingerprint, expiry and the
names it may sign, then, without running any of them:

- the commands that trust it in the system store, for Debian and Ubuntu
  (`update-ca-certificates`) and for Fedora (`update-ca-trust`), which curl
  and Go programs such as `kubectl` read;
- the commands that trust it in the NSS stores Chromium, Chrome and Firefox
  read, `~/.pki/nssdb` and every Firefox profile under
  `~/.config/mozilla/firefox`, where Firefox makes new profiles since it moved
  to the XDG directories, `~/.mozilla/firefox`, the snap's
  `~/snap/firefox/common/.mozilla/firefox` and the Flatpak's, found with
  `find` so a missing directory is no error in sh, bash or zsh, with what
  they miss: a profile made later, a snap or Flatpak Chromium, and
  programs that bundle their own roots;
- for a cluster whose names are under `.localhost`, the `/etc/hosts` line
  for the platform names Go programs ask DNS for, `k8s`, `keycloak` and
  `argocd` under the cluster's domain, ending in `# holos <cluster>`, after a
  `sed` that removes any such line from before, so running it twice leaves
  one line, and one that ends the file's last line if it is not ended;
- the commands that undo each of those, removing every certificate of the
  root's nickname from each NSS store, an older one under it included.

The domain is read from the root's own constraints, so the lines match the
root being trusted. Before it writes anything, `root` reads this machine's
stores, and while one of them holds an older root of the cluster, a CA whose
name constraints permit the cluster's domain with another fingerprint, it
refuses and names the `untrust` command that removes it: every rebuild mints
a new root with the same subject, and each one left trusted could still
vouch for the cluster's names.

```sh
go run ./providers/talos/cmd/talosvm untrust -cluster tidepool -sha256 <fingerprint>[,<fingerprint>...]
```

`untrust` takes each root by its SHA-256 fingerprint, as `root` and `openssl
x509 -noout -fingerprint -sha256` print it, with or without colons. It
reads, without changing them, the Debian and Fedora system stores, the
anchor `root` installs and the bundle each system builds, and, with
`certutil`, `~/.pki/nssdb` and every Firefox profile's store `root` adds the
root to, and prints, running nothing, the commands that remove the roots
from where they are: the anchor and a rebuild of the bundle, with sudo, and
in each NSS store a `certutil -D` loop for each nickname a root is under, as
yourself. NSS keeps every certificate of one subject together and `certutil
-D` removes one a run, so where another certificate of that subject, such as
the cluster's current root, shares the store, the commands remove them all
and add the other back with its trust, from a here-document. A root found
in none of the stores is said to be, with no command, and a store it could
not read, such as an NSS store with no `certutil`, is named. Trusting a root is the person's decision, made once with
sudo by them or their agent, so nothing changes a trust store or
`/etc/hosts` behind their back. What it prints for tidepool, and what was
shown with it, is in [tidepool's names and
trust](../../holos/README.md#names-and-trust-on-tidepool).

### etcd snapshots

Marina has one control plane node, so its etcd is snapshotted every day from
the operator's machine: the claude VM, host `claude`, which ran
the cluster steps for marina and holds `~/.config/holos/talos/marina/`. Treasury
and cartography have no snapshots. A systemd user timer there,
`etcd-snapshot@marina.timer`, runs [`etcd-snapshot.sh`](etcd-snapshot.sh),
which writes two files with one UTC timestamp to the site's NFS export,
mounted at the path the cluster's drop-in sets as `ETCD_SNAPSHOT_MOUNT` ([The
backups directory](../proxmox/README.md#the-backups-directory)). The unit and
the script have no default for it: the mount is the site's. The commands
below take it as `$ETCD_SNAPSHOT_MOUNT`:

```sh
eval "$(grep -o 'ETCD_SNAPSHOT_MOUNT=.*' "$HOLOS_SITE_DIR/clusters/$cluster/systemd/etcd-snapshot@$cluster.service.d/cluster.conf")"
```

| File in `$ETCD_SNAPSHOT_MOUNT/backups/etcd/marina/` | What it is |
| --- | --- |
| `marina-<timestamp>.snapshot` | `talosctl etcd snapshot`, not encrypted. |
| `marina-<timestamp>.secrets.tar.gpg` | `~/.config/holos/talos/marina/`, encrypted to the key the unit names. |

The timestamp is in the form `20261125T101700Z`, so the last in a listing is
the newest. A run writes both under hidden names and puts them in place only
once both are whole, the archive first, so a snapshot that is there has its
archive. It refuses a name that exists. Only after a run that worked does it
delete the old ones: it keeps the newest 30 snapshots, a month of daily runs,
and their archives, and touches no other file.

The units are in [`systemd/`](systemd/). The timer runs at 03:17 local time,
give or take, and at the next start of a machine that was off
(`Persistent=true`). The service fails, and leaves the unit failed, when the
export is not mounted: the mount is `nofail`, and a snapshot must not land on
the local disk in its place. The mount belongs to the system manager, so the
unit tests for it with `mountpoint` rather than `RequiresMountsFor=`, which
does nothing in a user unit, and the script tests again. A failed run is tried
again every 10 minutes, four times in all, for a boot that reaches the timer
before the mount. The export is mounted `hard`, so a run that blocks on it is
ended after 15 minutes.

Encrypting needs only the public key, so a run needs no unlocked key.

#### Installing the timer

The service runs an installed copy of the script, so it depends on no checkout.
Install again after a change to the script or the units. **Install the script,
the units and the cluster's drop-in from the site directory together**, every
time: the unit and the script have no mount of their own, so the new unit
without a drop-in that sets `ETCD_SNAPSHOT_MOUNT` fails at its `ExecStartPre`,
and the new script without it refuses to run. A drop-in from before the site
directory, with no `ETCD_SNAPSHOT_MOUNT`, fails the same way: replace it with
the site's. From the repository's
root on the operator's machine, with `cluster` set and `HOLOS_SITE_DIR` naming
the site directory, which holds the cluster's drop-in:

```sh
install -D -m 0755 providers/talos/etcd-snapshot.sh ~/.local/libexec/holos/etcd-snapshot.sh
install -D -m 0644 -t ~/.config/systemd/user providers/talos/systemd/etcd-snapshot@.service providers/talos/systemd/etcd-snapshot@.timer
install -D -m 0644 -t ~/.config/systemd/user/etcd-snapshot@$cluster.service.d "$HOLOS_SITE_DIR/clusters/$cluster/systemd/etcd-snapshot@$cluster.service.d/cluster.conf"
loginctl show-user "$USER" -p Linger   # yes, or: sudo loginctl enable-linger "$USER"
systemctl --user daemon-reload
systemctl --user enable --now etcd-snapshot@$cluster.timer

systemctl --user start etcd-snapshot@$cluster.service   # one run now; returns when it is done
journalctl --user -u etcd-snapshot@$cluster -n 10 -o cat
systemctl --user list-timers
ETCD_SNAPSHOT_MOUNT=$ETCD_SNAPSHOT_MOUNT providers/talos/etcd-snapshot.sh check $cluster
```

The last command is the one that tells whether snapshots still work, and is in
[Check](../../holos/README.md#check): it prints the newest snapshot's name and
age, and fails when that is more than 48 hours old, not whole or without its
archive, when there is none, or when the export is not mounted. The age is the
name's, the time the run began, since a file's mtime changes when it is copied.

Decrypt one archive by hand when the timer is installed, to show that the key
opens it, listing the names alone (done on 2026-11-25 for marina):

```sh
gpg -d "$(ls "$ETCD_SNAPSHOT_MOUNT"/backups/etcd/$cluster/*.secrets.tar.gpg | tail -n 1)" | tar -t
```

The cluster's own settings are in its drop-in, in the site directory beside
its config,
`clusters/<cluster>/systemd/etcd-snapshot@<cluster>.service.d/cluster.conf`:
the control plane's address, the `talosctl` of the cluster's Talos version,
by its full path, since a user unit's `PATH` has no `~/.local/bin`, and the
mount, `ETCD_SNAPSHOT_MOUNT`. The directory on it is `backups/etcd` unless the
drop-in sets `ETCD_SNAPSHOT_DIR`. A fixture of it is in
[`testdata/clusters/lab/`](testdata/clusters/lab/).
**An upgrade of the cluster's Talos must change the version there too**, and
install it again; `go test ./providers/talos/` with `HOLOS_SITE_DIR` naming
the site directory fails while the two disagree. Another cluster is a drop-in
of its own and the block above.

Stop the timer before a restore, or before tearing the cluster down, so that
what it takes next is not taken for the newest good snapshot.

#### What this leaves open

- The snapshots are not encrypted. Talos encrypts Secret values in etcd with a
  key that is in the encrypted archive, but every other object is in clear, and
  any host on the LAN can mount the export and, as root, read, write and delete
  what is on it.
- The GPG secret key is on the same VM as the secrets it protects, and that VM
  runs on the garage. Losing the VM loses the secrets and the key that opens
  their copy.
- A stopped timer is seen only by someone who looks. The admin client
  certificate in the talosconfig expires after a year, for marina on
  2027-11-25, and that will stop it.
- The timer uses the admin talosconfig. A narrower Talos role may be enough.
- A run that is killed outright leaves a hidden `.partial` file of some 50 MB,
  which nothing removes or takes for a snapshot.

### Restoring etcd from a snapshot

> **Unrehearsed.** Nobody has run this procedure. It was written on 2026-11-25
> against Talos v1.14.7, from `talosctl`'s own help, Talos's [disaster
> recovery
> guide](https://docs.siderolabs.com/talos/v1.14/build-and-extend-talos/cluster-operations-and-maintenance/disaster-recovery)
> and the code here. Read it to the end before you start.

Use it when the control plane is lost and the workers and Ceph are intact.
Otherwise [rebuild](../../holos/README.md#rebuilding-a-cluster). It brings the
cluster's objects back as they were when the snapshot was taken, with the same
cluster identity, so the workers rejoin as they are. What was made since is
gone from the API: a volume made since is left in Ceph with no PersistentVolume,
and one deleted since comes back with none.

What not to do:

- **Do not run `talosvm up` or `talosvm bootstrap`.** Both run a plain
  `talosctl bootstrap`, which makes an empty etcd, and `--recover-from` is then
  refused until the node is wiped.
- **Do not run any cluster step before the secrets directory is back.**
  With no `secrets.yaml`, `talosvm gen` makes new secrets without asking: a
  new cluster identity, which no snapshot fits.
- **Do not run `talosvm destroy`.** It takes the whole cluster, and the private
  root with it. A dead control plane VM is removed by hand in Proxmox.
- **Do not remove the VM, or wipe its disk, while it might still start.** Its
  disk has an etcd newer than any snapshot. Power-cycle it in Proxmox first.

Which block: if the VM runs and Talos answers (the `talosctl version` in the
second block), it is the second. If the VM is gone, its disk is lost, or Talos
never answers, it is the first.

Both are for marina, from the repository's root on the operator's machine, and
need its GPG key unlocked (an `attach-gpg` pane) if the secrets directory is
gone. Run them a few lines at a time, reading what each prints. The version in
`talosctl` is the cluster's `talosVersion`, in its `talosvm.json` in the site
directory, and [Bringing a cluster
up](#bringing-a-cluster-up) installs it.

#### The control plane VM is gone

`talosvm create` makes the VMs the config asks for that do not exist, so here
the control plane alone, at the same size and address and on the first online
Proxmox node by name. It changes none of the VMs that exist, beyond starting a
stopped one and writing a snippet that is missing. Two things stand in its way:

- The dead VM, while Proxmox still lists it. It counts as existing, so `create`
  only tries to start it. Remove it by hand first. Its snippet can stay.
- An offline host. `create` refuses the whole run while one of the Proxmox hosts that marina's workers
  are pinned to is offline, though it
  makes no worker here. It also fails while any other host with a guest on it
  is, since it reads every guest's config to check addresses.

A control plane lost with its host therefore waits for the host. The case where
the host never comes back is not written here.

```sh
setopt interactivecomments 2>/dev/null || true
cluster=marina cp=<control plane address>
talosctl=~/.local/bin/talosctl-v1.14.7
"$talosctl" version --client --short
state=~/.config/holos/talos/$cluster
export TALOSCONFIG=$state/talosconfig KUBECONFIG=$state/kubeconfig
systemctl --user disable --now etcd-snapshot@$cluster.timer
systemctl --user stop etcd-snapshot@$cluster.service

# The newest snapshot, the last in the listing. Check that its size is like the
# rest and that it is older than the failure, or else set snap by hand.
ls -l "$ETCD_SNAPSHOT_MOUNT"/backups/etcd/$cluster/
snap=$(ls "$ETCD_SNAPSHOT_MOUNT"/backups/etcd/$cluster/$cluster-*.snapshot | tail -n 1)
ls -l "${snap:?}"

# Only if the secrets directory is gone. If it is there and a file below is
# missing, or it may hold new secrets, move it aside and run this again.
[ -e "$state" ] || (umask 077 && mkdir -p ~/.config/holos/talos &&
  gpg -d "${snap%.snapshot}.secrets.tar.gpg" | tar -x -C ~/.config/holos/talos)
ls -l $state/secrets.yaml $state/talosconfig $state/nodes/$cluster-cp-1.yaml

# Remove the dead VM by hand, in Proxmox: marina-cp-1, and no other VM.
set -a; . ~/.config/holos/proxmox.env; set +a

# The list must show the workers alone, and the dry run make marina-cp-1 alone.
go run ./providers/talos/cmd/talosvm list -cluster $cluster
go run ./providers/talos/cmd/talosvm create -cluster $cluster -dry-run
go run ./providers/talos/cmd/talosvm create -cluster $cluster

# Maintenance mode, then the saved config, which installs Talos and reboots.
until "$talosctl" get machinestatus -n $cp --insecure >/dev/null 2>&1; do sleep 5; done
"$talosctl" apply-config -n $cp --insecure --file $state/nodes/$cluster-cp-1.yaml

# etcd waits in Preparing for a bootstrap, a few minutes later. If it says
# Running instead, stop here, since something has bootstrapped it. If the
# bootstrap says it is not available yet, wait and run that line again.
until "$talosctl" -n $cp service etcd 2>/dev/null | grep -E '^STATE +(Preparing|Running)'; do sleep 5; done
[ -s "${snap:?}" ] && "$talosctl" -n $cp bootstrap --recover-from="$snap"

# Running and OK, marina-cp-1 the only member, and in a few minutes every node
# Ready.
"$talosctl" -n $cp service etcd
"$talosctl" -n $cp etcd members
until kubectl get --raw /readyz; do sleep 5; done
kubectl get nodes
```

If `create` put the VM on another Proxmox node than before, its zone label is
the old one. Once the node is back, `talosvm gen` writes the new one to its
config, and this applies it to that node alone:

```sh
"$talosctl" -n $cp apply-config --file $state/nodes/$cluster-cp-1.yaml
```

Not `talosvm apply`, which sends every node its saved config. The workers'
saved configs have no [trust of the
root](../../holos/README.md#trusting-the-root-on-the-workers), which is patched
in live, so it would go.

#### The VM is alive and etcd is broken

Here Talos answers and etcd does not work. Wiping the node's `EPHEMERAL`
partition takes the broken etcd away, and the node then waits for a bootstrap
as a new one does. Its machine config is on `STATE`, which stays, so the node
comes back configured and no config is applied.

`EPHEMERAL` is all of `/var`: besides etcd's data, the containers and their
images, the kubelet's state and certificates, the CNI's, and the node's logs,
which is the evidence of what broke. All of it but etcd is made again when the
node starts. Nothing but the control plane's own pods and the DaemonSets runs
there, so no workload's data is on it.

```sh
setopt interactivecomments 2>/dev/null || true
cluster=marina cp=<control plane address>
talosctl=~/.local/bin/talosctl-v1.14.7
"$talosctl" version --client --short
state=~/.config/holos/talos/$cluster
export TALOSCONFIG=$state/talosconfig KUBECONFIG=$state/kubeconfig
systemctl --user disable --now etcd-snapshot@$cluster.timer
systemctl --user stop etcd-snapshot@$cluster.service

# The newest snapshot, the last in the listing. Check that its size is like the
# rest and that it is older than the failure, or else set snap by hand.
ls -l "$ETCD_SNAPSHOT_MOUNT"/backups/etcd/$cluster/
snap=$(ls "$ETCD_SNAPSHOT_MOUNT"/backups/etcd/$cluster/$cluster-*.snapshot | tail -n 1)
ls -l "${snap:?}"

# Only if the secrets directory is gone. If it is there and a file below is
# missing, or it may hold new secrets, move it aside and run this again.
[ -e "$state" ] || (umask 077 && mkdir -p ~/.config/holos/talos &&
  gpg -d "${snap%.snapshot}.secrets.tar.gpg" | tar -x -C ~/.config/holos/talos)
ls -l $state/secrets.yaml $state/talosconfig

# See that it is really broken. A reboot is the cheapest repair.
"$talosctl" -n $cp version --short
"$talosctl" -n $cp service etcd
"$talosctl" -n $cp etcd members
"$talosctl" -n $cp logs etcd | tail -n 50

# Keep what the node has. It stays out of the restore unless you choose it
# below.
keep=$HOME/$cluster-etcd-$(date -u +%Y%m%dT%H%M%SZ); (umask 077 && mkdir "$keep")
"$talosctl" -n $cp etcd snapshot "$keep/etcd.snapshot"
"$talosctl" -n $cp cp /var/lib/etcd/member/snap/db "$keep"
"$talosctl" -n $cp logs etcd >"$keep/etcd.log"
ls -lR "$keep"

# Wipe etcd, with all of EPHEMERAL, and reboot, only with a snapshot in hand.
[ -s "${snap:?}" ] && "$talosctl" -n $cp reset --graceful=false --reboot --system-labels-to-wipe=EPHEMERAL

# etcd waits in Preparing for a bootstrap. If it says Running, stop here. If
# the bootstrap says it is not available yet, wait and run that line again.
until "$talosctl" -n $cp service etcd 2>/dev/null | grep -E '^STATE +(Preparing|Running)'; do sleep 5; done
[ -s "${snap:?}" ] && "$talosctl" -n $cp bootstrap --recover-from="$snap"

# Running and OK, marina-cp-1 the only member, and in a few minutes every node
# Ready.
"$talosctl" -n $cp service etcd
"$talosctl" -n $cp etcd members
until kubectl get --raw /readyz; do sleep 5; done
kubectl get nodes
```

`--graceful=false` skips leaving etcd, which a broken one cannot do.
`--recover-skip-hash-check` is not for a snapshot that `talosctl etcd snapshot`
made, here or by the timer, since it ends with its hash. The copied `db` has
none: to restore that instead, because the snapshot is too old, set
`snap=$keep/db` and add the flag, and expect that the file may not be
consistent.

`$keep/etcd.snapshot`, when etcd still answered, is newer than the timer's.
Restore it, with `snap=$keep/etcd.snapshot`, only when what it holds is good: a
size and number of keys like the timer's, and no mistake in the data itself. An
etcd that a plain `bootstrap` made empty answers too, and its snapshot restores
the emptiness.

#### After either

The controllers on the workers remember versions of objects newer than the
restored ones. Once every node is Ready, restart the workers, one at a time, which also restarts their
kubelets ([Restarting nodes](#restarting-nodes)). A worker that registered again
since the snapshot, as one added after it does, came back without its pool's
admin labels, and what selects them stays `Pending`, so `labels` sets them
again. Then run [Check](../../holos/README.md#check) and start the timer again:

```sh
set -a; . ~/.config/holos/proxmox.env; set +a
go run ./providers/talos/cmd/talosvm restart -cluster $cluster -talosctl "$talosctl"
TALOSCTL="$talosctl" go run ./providers/talos/cmd/talosvm labels -cluster $cluster
systemctl --user enable --now etcd-snapshot@$cluster.timer
systemctl --user start etcd-snapshot@$cluster.service
providers/talos/etcd-snapshot.sh check $cluster
```

Delete `$keep` once the cluster is well.

### Admission webhooks

The API server reaches every admission webhook by the `service:` reference
its configuration names, as ADR 0003 requires: the control plane runs a
Cilium agent, so the API server, a host-network static pod, reaches pods on
the overlay, and `--enable-aggregator-routing` makes it dial the Service's
endpoints, as GKE and EKS do. Nothing in the machine config names a webhook,
so a webhook added to the platform needs no change here.

A control plane configured before ADR 0001's Gateway webhook path was
retired still has its `StaticHostConfig`, which pointed every webhook
hostname at the ingress Gateway's address. Nothing uses the entries. A
`gen` and `apply` drops them; without the Proxmox credentials `gen` needs,
delete the document in place, which needs no reboot, and bring the saved
config in step so that a later `apply` without `gen` does not restore it:

```sh
export TALOSCONFIG=~/.config/holos/talos/treasury/talosconfig
del=$'apiVersion: v1alpha1\nkind: StaticHostConfig\nname: <gateway address>\n$patch: delete'
talosctl -n <control plane address> patch mc -p "$del" --dry-run   # "without a reboot", and the diff
talosctl -n <control plane address> patch mc -p "$del" --mode no-reboot
talosctl -n <control plane address> get statichosts                # treasury-cp-1 alone, the node's own name
c=~/.config/holos/talos/treasury/nodes/treasury-cp-1.yaml
talosctl machineconfig patch $c -p "$del" --output $c
```

`talosctl health` passes without a CNI: it skips the node-ready, kube-proxy
and CoreDNS checks. Talos's own CoreDNS is disabled by the control plane
patch, so the cluster has no DNS until the platform's `cilium`,
`cilium-resources` and `coredns` components are applied; see
[holos/README.md](../../holos/README.md).
