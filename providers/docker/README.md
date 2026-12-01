# Docker provider

The Docker provider is the second implementation of the compute contract,
`infra.Compute` in [`providers/infra`](../infra/infra.go), beside the
[Proxmox provider](../proxmox/README.md). A machine here is a privileged Talos
container on one Linux machine's Docker, and a group, a cluster, is a Docker
network on a fixed subnet with the containers and volumes labelled with it.
It builds tidepool, the laptop cluster, by the same flow and with the same
Talos code, config and patches as the garage's clusters: `talosvm create`
makes containers that wait in Talos maintenance mode, and `talosvm up`
configures and bootstraps them ([Talos provider](../talos/README.md)).

It talks to the Docker Engine API, version 1.44 (Docker 25 and later), over
the local daemon's socket with `net/http`, and takes no Docker library. It
exposes no Kubernetes concept: a machine's role and pool are labels it records
without knowing what they mean, and it runs nothing but the Talos containers.

| Capability | Docker |
| --- | --- |
| disks | no: a container runs from its image, with its state on volumes |
| an installable image | no: a container takes no Image Factory schematic and is upgraded by being made again |
| resize with a power cycle | no: `talosvm resize` and `restart -mode power-cycle` refuse it by name |
| a reboot of one node | no: Talos refuses `talosctl reboot` in a container ("method is not supported in container mode"), and a node's boot ID is the host's, so `restart -mode reboot` refuses Docker by name; the cluster restarts whole: `docker stop` its containers and run `tidepool.sh up` |
| published ports | yes, each bound to a loopback address |
| a shared kernel | yes: the containers run on the host's kernel and see its memory |

## The host

`talosvm check -cluster tidepool` is the preflight. It checks that the Docker
daemon answers, that it runs Linux containers, that it is Docker Engine 28 or
later and not Docker Desktop, that it is rootful, and that it uses cgroup v2;
then that the host's kernel runs the cluster's Talos release as a container;
then everything `create` checks below, by planning the containers without
making them, and it says how many `create` would make. Talos v1.14 needs a kernel of 6.15 or later, 6.14.2
or later, or 6.13.11 or later ([The image](../talos/README.md#the-image)), so
Debian 13's stable 6.12 kernel is refused, and Debian 13 with the
trixie-backports kernel, after a reboot into it, is not; `create` and `gen`
refuse the 6.12 kernel too, before they make or configure anything. The
kernel is the one `docker info` reports, which is the Docker daemon's.

Rootful Docker is required: a Talos container is privileged, loads kernel
modules and sets the host's kernel parameters. On a daemon that remaps user
namespaces (`userns-remap`, listed as `name=userns` in `docker info`), each
container is made with `UsernsMode: host`, leaving the remapping as a
privileged Talos node must. Docker Desktop is refused: its containers run in a
VM of their own, whose addresses the host cannot reach, and the routes, ports
and kernel the provider would check are not that VM's. Docker before 28 is
refused because a port published on 127.0.0.1 was still reachable from a
neighbour on the LAN that routes the bridge's subnet to the host; Docker 28
drops such traffic, so the gateway's 443 and 80 stay on the host. The provider reaches the daemon
at `$DOCKER_HOST` when it is a `unix://` socket, and at
`/var/run/docker.sock` otherwise; a `tcp://` or `ssh://` daemon is refused,
because `create` checks the routes, ports and memory of the machine it runs
on, which must be the Docker host.

`create` checks the rest before it changes anything:

- **The subnet is free.** When the group's network does not exist yet, no
  Docker network and no route of the host may overlap its subnet. tidepool's
  is 10.213.17.0/24, chosen clear of home networks, Docker's own pools,
  Tailscale, `talosctl cluster create` and the pod and Service ranges
  (`holos/clusters.cue`).
- **The CPUs are there.** No container may ask for more CPUs than the host
  has, which Docker would refuse when it makes the container, halfway
  through.
- **The memory is there.** The containers' memory limits must add up to no
  more than the host's memory as Docker reports it: tidepool's 3.5 and 7 GiB
  need 10.5 GiB.
- **The ports are free.** No other container may publish a port a new
  container publishes, and no socket of the host may be bound to it, read
  from `/proc/net/tcp`, `tcp6`, `udp` and `udp6`. tidepool publishes the
  ingress gateway's node ports on the host's 443 and 80.
- **Nothing it would touch is another's.** A container, volume or network of
  the name it needs that does not carry the group's labels is refused, as is
  an address on the network another container holds, and a container of the
  group at another address than its spec asks for, which `create` never moves.
  Docker lists only a network's running containers, so a stopped container
  attached to the group's network by hand is not seen; whichever of it and
  the group's starts second fails to.

## What a container is

Each machine is a container set up as Talos's own Docker provisioner sets up
its nodes (`pkg/provision/providers/docker/node.go`, Talos release-1.14):

| Setting | Value | Why |
| --- | --- | --- |
| Image | `ghcr.io/siderolabs/talos:<talosVersion>` | the image the Talos layer names; pulled when the host does not have it, whole when it is named by digest |
| Name and hostname | the machine's name, such as `tidepool-cp-1` | |
| Environment | `PLATFORM=container`, `TALOSSKU=<cores>CPU-<MiB>RAM` | as Talos's provisioner; no `USERDATA` |
| Privileged, seccomp | privileged, `seccomp=unconfined` | as Talos's provisioner |
| Root file system | read-only, with tmpfs on `/run`, `/system` and `/tmp` | as Talos's provisioner |
| State | named volumes `<name>-var` on `/var`, `<name>-state` on `/system/state`, `<name>-opt` on `/opt` | the paths Talos's provisioner gives volumes; named, so they outlive the container and a Docker restart |
| CPU | `NanoCpus` of `cores` CPUs | the spec's size is enforced |
| Memory | `Memory` of `memoryMiB`, `MemorySwap` the same | swap off: talosctl's nodes have none either, and the kubelet expects none |
| cgroup namespace | private | as talosctl's nodes have it |
| Network | the group's network, at the spec's address | a fixed address, since the API server's is baked into the render |
| Ports | the spec's published ports, on loopback | nothing beyond the host reaches the cluster |
| Stop timeout | 30 seconds | machined's shutdown sequence, as Talos's provisioner gives it |

No config is injected, which is the one deliberate difference from
`talosctl cluster create docker`: a new container waits in maintenance mode at
its address, `talosvm apply` sends its config as it does on Proxmox, and the
cluster's secrets never sit in a container's environment. talosctl's own
nodes also publish the control plane's 50000 and 6443 on loopback; this
provider publishes only what the config asks for, since on Linux the host
reaches the containers' addresses on the bridge.

The memory limit is not enough on its own: a container's `/proc/meminfo` is
the host's, so its kubelet reads the host's memory as the node's capacity.
The provider reports the host's memory as a shared kernel's, and `talosvm gen`
sets each node's eviction threshold from it and the group's
`evictionMarginMiB` ([Patches](../talos/README.md#patches)).

A privileged container shares the host's kernel parameters. The patches every
cluster takes set `fs.inotify.max_user_instances` to 65536,
`fs.inotify.max_user_watches` to 1048576 and `user.max_user_namespaces` to
11255 on the host itself, lowering the last on most distributions, and Talos
sets `kernel.panic` to 10, `kernel.panic_on_oops` to 1,
`vm.overcommit_memory` to 1 and `fs.aio-max-nr` to 1048576. These seven are
every parameter outside `net` that differed on a Debian 13 host before and
after tidepool came up. They last until the host reboots; `destroy` does not
put them back, and `tidepool.sh down` prints the commands that do, from the
values `tidepool.sh up` recorded before the first container
([One command](../../holos/README.md#restarting-tearing-down-and-starting-over)). The three neighbor table
parameters of the shared patch do not exist in a container's network
namespace, so `gen` leaves them out for machines that share the host's
kernel.

### How the provider knows its own containers

Everything it makes carries two labels: `run.holos.distro.managed=true` and
`run.holos.distro.group=<cluster>`. A container also carries
`run.holos.distro.machine`, its description in
`run.holos.distro.description`, and each label of its spec as
`run.holos.distro.label.<key>`, such as `run.holos.distro.label.role`. A
volume carries `run.holos.distro.machine` too. `list` and `destroy` act on
what carries both group labels and nothing else.

`list` shows each container's short ID in the `CONTAINER` column (`id` in
`list -json`), `docker` as its region and the Docker host's name as its node;
the region and node become the node's `topology.kubernetes.io/region` and
`zone` labels.

## What talosvm sends

`create -dry-run` and `destroy` without `-yes` print every call in full and
send none. A first `create` of tidepool sends twelve:

```text
POST /v1.44/networks/create              the network, its subnet and gateway (.1), labelled
POST /v1.44/images/create?fromImage=...  only when the image is not on the host
POST /v1.44/volumes/create               three per container, labelled
POST /v1.44/containers/create?name=...   the container, as above
POST /v1.44/containers/<name>/start
```

A rerun sends nothing for what exists and starts a stopped container. A
container removed by hand is made again on its kept volumes, so it comes back
with its state.

`destroy -yes` stops each container, giving it 30 seconds, removes it, then
removes the group's volumes and its network, naming each container and the
network by the ID it listed, so a container made since under a name of the
group's is not touched. The host's kernel parameters stay
as the cluster left them.

The containers have no restart policy, so after the host reboots or Docker
restarts they are stopped, with their volumes, network and addresses kept.
A Talos container that kept its config boots from its volumes, and its node
comes back as it was, etcd and all. For tidepool, run `tidepool.sh up`
rather than `create` alone: it starts the containers and the registry, and
makes the mesh's pods that the kubelet started before istio-cni again, which
`create` does not ([One
command](../../holos/README.md#restarting-tearing-down-and-starting-over)).
It tells a restart by each container's start time against the end of the
last `up`, so a `create`, a `docker start` or Docker's live restore before
it are restarts too.

Docker refuses to remove a network a running
container is on, so a cluster with a plain registry beside it takes
`plain-registry down` first ([The plain registry](../plainregistry/README.md)):
the registry joins the group's network but carries labels of its own, so
`list` and `destroy` leave it alone.

```sh
go run ./providers/talos/cmd/talosvm check   -cluster tidepool
go run ./providers/talos/cmd/talosvm create  -cluster tidepool -dry-run
go run ./providers/talos/cmd/talosvm create  -cluster tidepool
go run ./providers/talos/cmd/talosvm list    -cluster tidepool
go run ./providers/talos/cmd/talosvm up      -cluster tidepool
go run ./providers/talos/cmd/talosvm destroy -cluster tidepool        # prints the calls only
go run ./providers/talos/cmd/talosvm destroy -cluster tidepool -yes   # sends them
```

## Config

The provider's half of `talosvm.json` is one key, `subnet`, the IPv4 subnet
of the group's network, written as its network address. It has no default.
Its gateway is the first address, which no machine may have, and the network
and broadcast addresses are refused too. The network's name is the file's
`bridge`, and the machines' addresses its `firstAddress` or the groups'
`addresses`, as on Proxmox. A file naming `provider: "docker"` may not set
Proxmox's keys, and a Proxmox file may not set `subnet`.
