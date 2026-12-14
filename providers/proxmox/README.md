# Proxmox provider

The Proxmox provider is the infrastructure layer on the garage's Proxmox VE
9.2 hosts: the compute contract, `infra.Compute` in
[`providers/infra`](../infra/infra.go), whose machines here are Proxmox VMs.
Beside the contract's core it has three of its optional capabilities
([`capabilities.go`](../infra/capabilities.go)): disks, an installable image,
since a VM boots an ISO, installs to its disk and upgrades in place, and
resize with a power cycle. It lacks published ports: a VM has an address of
its own, which the LAN routes to. It owns
everything about Proxmox: the API client, the ownership tags, placement
across the nodes, VMIDs, the node network's facts and reserved ranges, each
VM's MAC, the cloud-init snippets and their `cicustom` attachment, the ISO
download, and the API token with its privilege list.

It knows nothing of Talos or Kubernetes. The Kubernetes layer,
[`providers/talos`](../talos/README.md), says what VMs it wants: their names,
sizes, addresses, the ISO they boot, their disk, and their role and pool as
labels. How a VM learns its address is this provider's business: it renders
each VM's cloud-init network config from the NIC it gives the VM, writes it
into a snippet and attaches it. The one thing it reads back from its own
snippets is the node address it gave the VM, since Proxmox keeps no other
record of it. The program that wires the two together, `talosvm`, lives
with the Kubernetes layer; its usage, the image, resizing, restarting and
the config file are in [its README](../talos/README.md#talosvm).

Block storage, the infrastructure layer's second contract, is the Ceph cluster
the hosts already run, which ceph-csi uses directly, and the bucket is RustFS
inside the cluster; this provider implements neither. Each cluster's pool and
user are made by hand ([Ceph pool and user](#ceph-pool-and-user)).

A new cluster's steps here, its addresses, its Ceph pool and user and its
router lines, are in order in [Adding a
cluster](../../holos/README.md#adding-a-cluster).

## What the VMs are

Every VM boots the ISO its spec names, the Talos `nocloud` ISO from Image
Factory ([The image](../talos/README.md#the-image)). The VM settings follow
the
[Talos Proxmox guide](https://docs.siderolabs.com/talos/v1.12/platform-specific-installations/virtualized-platforms/proxmox):

| Setting | Value | Why |
| --- | --- | --- |
| SCSI controller | VirtIO SCSI (`virtio-scsi-pci`) | VirtIO SCSI single, the Proxmox default, can hang Talos at bootstrap. |
| CPU | `host`, 1 socket | Passes the host's `vmx` flag through, so Kata gets `/dev/kvm`, and meets Talos's x86-64-v2 requirement. |
| Memory | fixed, ballooning off; 8 GiB for a control plane, 16 GiB for a worker | The guide disables ballooning; memory a balloon takes back is memory the kubelet has promised to pods. Because nothing reports the guest's use to Proxmox, it shows these VMs at 99% used; [Control plane memory](../talos/docs/control-plane-memory.md) explains why that is not a problem and how the control plane's size was chosen. Workers were 8 GiB, which left about 7.2 GiB to the kubelet; Quay alone uses 3.6 to 3.8 GiB, and its node reached 98% of its memory requests before Substrate and kagent. 16 GiB also leaves two workers room for a third's pods while it restarts. |
| Firmware | OVMF on q35, 4m EFI disk without pre-enrolled keys | The guide's recommendation. Enrolled keys would turn on Secure Boot, which the plain ISO is not signed for. |
| Disk | `scsi0` on `diskStorage`, by default `local-zfs`, `discard=on`, `ssd=1` | A cluster's `talosvm.json` can name another storage. treasury names each host's single-SSD pool, which is faster than the spinning disks under `local-zfs` and has no redundancy: a lost disk loses that host's node, which `talosvm` rebuilds. Volumes are on Ceph either way. A group's own `diskStorage` puts its VMs' disks elsewhere: treasury keeps its control plane on `local-zfs`, since etcd's syncs on the single SSD took up to 20 s while its worker wrote to the same disk. |
| CD-ROM | `ide0`, the Talos ISO from the shared `garage` storage | |
| Cloud-init | `ide2` on `local-zfs`, `citype=nocloud`, `cicustom=network=garage:snippets/talosvm_<cluster>_<vm>-net.yaml` | The drive where the garage's other VMs keep it; the network config is the VM's snippet. |
| Address | a /32 from the node network, on-link default route via its gateway, the site's nameserver, search `lan`, all in the snippet | See [Node network](#node-network). |
| Network | `net0` VirtIO on the `k8s` vnet, a fixed MAC, `mtu=1` | The snippet matches the NIC by MAC. `mtu=1` makes the NIC take the bridge's MTU, 8950, and the snippet sets 8950 too. |
| Serial | `serial0` socket | A console that survives a hung display, as on the garage's Talos templates. |
| Boot order | `scsi0`, then `ide0` | The disk is empty until `talosctl` installs Talos, so the first boot falls through to the ISO and later boots come from the disk. |
| Guest agent | enabled | Only works because the extension is in the image. |
| Start | by a separate start call, and on host boot | Proxmox only warns when start-after-create fails, so `create` starts each VM with its own call, whose failure is an error. |

VMs are spread round robin over the online nodes, or the config's `nodes`, in
the order the Kubernetes layer asks for them, so one control plane and three
workers on three hosts put the control plane on the first host and the
workers one per host after it. A group of VMs can be pinned to nodes of its
own. The Kubernetes layer hands `Plan` the nodes of every group it pins, as
placements, whether or not the group has a VM yet, and all of them must be
online.

### How the provider knows its own VMs

Each VM carries Proxmox tags. They are named after `talosvm`, the program that
first made them, since the VMs that exist carry them:

| Tag | Meaning |
| --- | --- |
| `talosvm` | Created by this provider. |
| `talosvm-cluster-<name>` | The cluster the VM belongs to, the group the compute contract names. |
| `talosvm-<key>-<value>` | One of the VM's labels: `talosvm-role-controlplane` or `talosvm-role-worker`, and on workers `talosvm-pool-<name>`, which a Talos patch turns into a node label. Proxmox keeps a VM's tags sorted, so labels are looked up by key, never by position. |

VM names are `<cluster>-cp-<n>` and `<cluster>-<pool>-<n>`, but a name is
never ownership. `list` and `destroy` consider only VMs with both the
`talosvm` tag and this cluster's tag, so the other tenants of the garage
(VMs 100 to 103 and 200, the templates 9101 to 9302), and every other cluster
made by `talosvm`, are never touched. `create` leaves a VM that already exists
under its name with those tags as it is, except to start it if it is stopped,
and refuses to run at all, before changing anything, if any of its names is
taken by some other VM. It never moves or readdresses an existing VM:
if the config now gives an existing VM another address, for example because
the cluster's `firstAddress` changed, `create` refuses with
"VM X has address P, config says Q". Nor does it resize one. When a VM runs
with another size than the config's it points at `resize`, or, when the
config's size is already pending on a running VM, at the power-cycle
`restart` that applies it; a stopped VM takes a pending size when `create`
starts it ([Resizing a pool](../talos/README.md#resizing-a-pool)). To change anything else
about a VM, destroy and create the cluster again.
Lowering a pool's count does not remove the extra VMs either; `destroy`
removes the whole cluster.

## Node network

VMs do not go on `vmbr0`. They attach to the SDN EVPN vnet `k8s` (zone
`cloud`): a private subnet, an anycast gateway on every node, MTU
8950, routed to the LAN through the exit nodes without NAT, and no DHCP.

Every node address is a /32, and all of a node's traffic goes to the anycast
gateway on its own hypervisor. Proxmox's `ipconfig0` cannot say that: it
writes nocloud network-config version 1, whose gateway Talos turns into a
plain default route, which the kernel refuses for a gateway outside a /32. So
each VM gets a network-config version 2 snippet, the shape the garage's
maintenance-mode Talos VMs already boot with. The provider writes the first
line; the rest is the network config it renders (`NetworkConfig` in
[`netconfig.go`](netconfig.go)) from the VM's NIC: the address its spec asks
for, the MAC the provider gives it, and the vnet's gateway, MTU, nameserver
and search domain:

```yaml
# Written by talosvm for cluster treasury, VM treasury-cp-1.
version: 2
ethernets:
  net0:
    match:
      macaddress: "BC:24:11:xx:xx:xx"
    addresses:
      - <control plane address>/32
    mtu: 8950
    routes:
      - to: 0.0.0.0/0
        via: <node network gateway>
        on-link: true
    nameservers:
      addresses: [<LAN resolver>]
      search: [lan]
```

Talos v1.14.4's nocloud platform turns `on-link: true` on a version 2 route
into a link-scope route to the gateway before the default route, which is
what makes the /32 work. It applies the nameservers and ignores `search`.

The snippet matches the NIC by MAC, so the MAC must be known before the VM
exists, which is why the compute contract plans the VMs before it creates
them. The provider picks each new VM's MAC itself: the Proxmox OUI `BC:24:11`
and three bytes of a hash of the cluster and VM name. Three bytes can
collide, so if another guest, or another VM of the same run, already has
that MAC, it hashes again with an attempt number (`talosvm/<cluster>/<vm>/1`,
`/2`, ...) and takes the first free one. It writes the snippet, creates the
VM with that MAC in `net0`, and then starts it. An existing VM keeps the MAC
on its `net0`.

### Snippets

The Proxmox API cannot upload snippets (upload accepts only `iso`, `vztmpl`
and `import` on 9.2.21), so `talosvm` writes them as plain files into the
`garage` NFS export, mounted on the machine that runs it, and the Proxmox
nodes read them from their own mount of the same export. `-snippets-dir`
names the mount's `snippets` directory and defaults to
`/mnt/pve/<snippetStorage>/snippets`, the path Proxmox uses on the nodes.

Setting up the talosvm host (done on 2026-10-23):

1. On the storage host, export the dataset to the talosvm host as well as the
   LAN. `no_root_squash` keeps root on the Proxmox nodes able to manage the
   storage as before:

   ```sh
   zfs set sharenfs="no_root_squash,async,rw=<LAN subnet>:<talosvm host>/32" data/pve/garage
   ```

2. Make `snippets/` writable by the unprivileged user that runs talosvm
   (uid 1001 on the talosvm host) without opening it to everyone: group 1001, mode
   2775. The setgid bit keeps new files in that group.

   ```sh
   chown root:1001 /data/pve/garage/snippets
   chmod 2775 /data/pve/garage/snippets
   ```

3. On the talosvm host, mount the export where Proxmox mounts it on the
   nodes:

   ```sh
   storage=garage   # the config's snippetStorage
   sudo mkdir -p /mnt/pve/$storage
   echo "<storage host>:/data/pve/$storage /mnt/pve/$storage nfs4 vers=4.2,hard,_netdev,nofail 0 0" | sudo tee -a /etc/fstab
   sudo mount /mnt/pve/$storage
   ```

`talosvm` runs as the unprivileged user, so its files belong to that user
and group 1001. It sets mode 0644 explicitly, whatever the umask, so the
Proxmox nodes can read every snippet when they build a VM's cloud-init drive.

`create` and `destroy` check that the directory exists and is writable before
any change; a dry run checks only that it exists, and writes nothing.

- Each VM's snippet is `talosvm_<cluster>_<vm>-net.yaml`. The underscores
  are separators that cluster, pool and VM names (DNS labels) cannot
  contain, so a file name belongs to exactly one cluster and VM.
- The first line of every snippet is
  `# Written by talosvm for cluster <cluster>, VM <vm>.` `talosvm` overwrites
  or removes a file only if it is a regular file whose first line is exactly
  that for the cluster and VM its name says. It checks once when planning and
  again just before the change, and refuses anything else.
- Snippets are written atomically (a temporary file in the same directory,
  then a rename) with mode 0644. A dry run prints every path and its full
  content.
- An existing VM's snippet is never rewritten. A rerun of `create` only
  writes it again if it is missing, after the same address check a new VM
  gets. If it is there, its address must match the config.
- `destroy` removes the snippet of each VM it deletes: the one file named
  after that VM. It never globs, so other files in the directory, such as
  `tenant-k8s1-api1-net.yaml`, and a file that merely has the cluster's
  prefix but belongs to no deleted VM, are left alone.
- Other tenants' snippets are read for the address check only if they are
  regular files (not symlinks, FIFOs or devices) of at most 1 MiB.

#### The backups directory

The same export has `backups/`, where the operator's machine, the talosvm host,
writes the [etcd snapshots](../talos/README.md#etcd-snapshots) beneath
`backups/etcd/<cluster>/`. It is apart from `snippets/`, which `talosvm` reads,
and is made once, as root, on the storage host. The mode is 2770 rather than
`snippets/`'s 2775, since no Proxmox node reads it:

```sh
install -d -o root -g 1001 -m 2770 /data/pve/garage/backups
```

On 2026-11-25 it was made through the mount instead, as root on the talosvm host, which
`no_root_squash` allows, with the same owner, group and mode. Either way it is
made by hand: the snapshot script never makes it, so without the mount there is
nothing to write to.

### Addresses

The node network is the site's, not the provider's: its subnet, gateway, nameserver and
reserved ranges are in `network.json` in the site directory, which `talosvm -site-dir`, or
`HOLOS_SITE_DIR`, names ([The site's node network](../talos/README.md#the-sites-node-network)).
`talosvm` refuses a node address outside the node subnet, the network, broadcast or gateway
address, or inside a reserved range, and refuses to build or restart a Proxmox cluster without
the file. The garage's address plan, with its reserved ranges and cluster slots, is in its site
directory, a private repository.

## Before the first run

### Nested virtualization on each host

The microVM sandbox class runs Kata inside the Talos VMs, so each Proxmox host
kernel must allow nested virtualization; CPU type `host`, which `talosvm`
sets, is the VM half. The garage's three hosts already have it
(`kvm_intel nested=Y`). On a rebuilt host, check:

```sh
cat /sys/module/kvm_intel/parameters/nested   # Intel: want Y
cat /sys/module/kvm_amd/parameters/nested     # AMD: want 1
```

If not, on an Intel host:

```sh
echo 'options kvm_intel nested=Y' > /etc/modprobe.d/kvm-nested.conf
```

or on an AMD host:

```sh
echo 'options kvm_amd nested=1' > /etc/modprobe.d/kvm-nested.conf
```

then reboot the host, or with every VM on it stopped, reload the module
(`modprobe -r kvm_intel && modprobe kvm_intel`, or the `kvm_amd` pair).
`preflight.sh` below checks every node. Inside a running Talos worker,
`/dev/kvm` existing is the end-to-end check.

### API access: preflight.sh

`talosvm` authenticates as the token `holos@pve!distro`, whose user holds the
role `HolosProvisioner` on `/`. [`preflight/privileges.txt`](preflight/privileges.txt)
is the authoritative list of that role's privileges, one per line with the API
calls that need it. [`preflight/preflight.sh`](preflight/preflight.sh) sets the
cluster to exactly that list, and `talosvm` embeds the same file and checks
the token against it before `create`, `resize`, `restart` and `destroy` change
anything, so the role and the program cannot drift apart. **Whenever `talosvm` calls a new
Proxmox API endpoint, or sends a new parameter, add what it needs to
`privileges.txt` in the same change**, and run the script again.

Run the script as root on any one node. It needs `privileges.txt` next to it,
so copy the directory:

```sh
scp -r providers/proxmox/preflight root@$PVE_HOST:/root/talosvm-preflight
ssh root@$PVE_HOST sh /root/talosvm-preflight/preflight.sh --check   # report only; exit 1 on drift
ssh root@$PVE_HOST sh /root/talosvm-preflight/preflight.sh           # converge
```

It is idempotent, prints every change it makes, and converges on:

- the user `holos@pve`;
- the role `HolosProvisioner` holding exactly the listed privileges. An
  existing role is set with `pveum role modify` without `-append`, which
  removes privileges the list no longer has;
- `holos@pve` holding that role on `/` with propagation, and no other ACL
  entry for the user or its tokens. A group the user is in that holds ACLs is
  reported (and fails `--check`) but not changed, since that grant is someone
  else's; so is the role being granted to anyone else, whom setting the role
  narrows too. A disabled or expired user is reported as a problem;
- the token `holos@pve!distro` with privilege separation off, so it has the
  user's privileges. The secret is printed once, raw, the moment the token is
  created, before anything that could fail;
  an existing token's secret is never shown or rotated.

It also reports, without changing them, the prerequisites `talosvm` depends
on: nested virtualization on every node (reached over the cluster's root
ssh), the `k8s` vnet in zone `cloud`, `local-zfs` and the shared `garage`
storage active on every node, `garage` allowing ISO and snippets content,
the `cloud` zone's MTU being 8950 (the MTU every snippet sets), and a datacenter tag policy that lets a user
without `Sys.Modify` set `talosvm`'s tags (the default, `user-allow=free`).

The ACL is on `/` because the program reads every guest's config to find
addresses in use, and because one path keeps the check simple. `VM.Allocate`
on `/` lets the token delete any VM through the API; the ownership tags are
what keep `talosvm` from doing so.

The role `HolosProvisioner` was first made by hand. Compared with that role,
the list adds `VM.Config.Cloudinit` (Proxmox requires it for `cicustom` and
`citype`; the `cicustom` snippet volume also needs `Datastore.AllocateSpace`
on `garage`, already in the list) and `Sys.AccessNetwork` (the narrower privilege that allows
`download-url`), and drops `Sys.Modify`, `VM.Console`, `VM.GuestAgent.Audit`,
`VM.Config.CDROM`, `Datastore.Allocate` and `Pool.Audit`, which no call
`talosvm` makes needs. `Sys.Modify` was the broadest of them: with
`Sys.AccessNetwork` the ISO download no longer needs it.

### Credentials and the CA

The token lives in `~/.config/holos/proxmox.env`, outside the repository:

```sh
PROXMOX_URL=https://<proxmox host>:8006
PROXMOX_TOKEN_ID=holos@pve!distro
PROXMOX_TOKEN_SECRET=...
```

The program reads exactly those three variables and never takes the secret
from a flag or the config file. Load them into the shell with:

```sh
set -a; . ~/.config/holos/proxmox.env; set +a
```

Proxmox signs its hosts' certificates with the cluster's own CA. Copy it once;
`talosvm` uses `~/.config/holos/pve-root-ca.pem` when it exists, or the file
named by `-ca-file`:

```sh
scp root@$PVE_HOST:/etc/pve/pve-root-ca.pem ~/.config/holos/pve-root-ca.pem
```

`-insecure` skips verification instead. It is never the default.

## Ceph pool and user

Each cluster has an RBD pool and a Ceph user of its own, `storage.ceph.pool`
and `storage.ceph.user` in [`holos/clusters.cue`](../../holos/clusters.cue), so a cluster's
key reaches its own volumes and no other's. ceph-csi creates no pool and no
user, so these commands make them, once per cluster, before its bootstrap reads
the key. They run as root on any one host, with `ceph_pool` and
`ceph_user` set as in [Before you
start](../../holos/README.md#before-you-start). The names are `<cluster>-rbd`
and `<cluster>`.

```sh
ssh root@$CEPH_HOST ceph osd pool create $ceph_pool
ssh root@$CEPH_HOST ceph osd pool set $ceph_pool crush_rule replicated_ssd
ssh root@$CEPH_HOST rbd pool init $ceph_pool
# The quotes are the remote shell's. get-or-create prints the key, which stays
# off the terminal; bootstrap reads it with ceph auth get-key.
ssh root@$CEPH_HOST "ceph auth get-or-create client.$ceph_user mon 'profile rbd' osd 'profile rbd pool=$ceph_pool' mgr 'profile rbd pool=$ceph_pool'" > /dev/null
```

A new pool takes `replicated_rule` unless told otherwise, and every other pool
on the garage uses `replicated_ssd`. The two rules' roots overlap, and the
autoscaler skips pools whose roots overlap, so `autoscale-status` prints nothing
and a pool left on one PG stays there. Hence the `crush_rule` line.

The user's OSD and manager caps are limited to that pool; a monitor cap cannot
be limited to a pool. Check the pool's replication and rule, that the autoscaler
sees it, and the caps, where `grep` keeps the key off the terminal:

```sh
ssh root@$CEPH_HOST ceph osd pool get $ceph_pool size        # size: 3
ssh root@$CEPH_HOST ceph osd pool get $ceph_pool crush_rule  # crush_rule: replicated_ssd
ssh root@$CEPH_HOST ceph osd pool autoscale-status           # lists every pool
ssh root@$CEPH_HOST ceph auth get client.$ceph_user | grep caps
```

```text
	caps mgr = "profile rbd pool=cartography-rbd"
	caps mon = "profile rbd"
	caps osd = "profile rbd pool=cartography-rbd"
```

Every cluster's pool and user since cartography's were made with these commands,
treasury's again when it was rebuilt on 2026-12-12.

## What talosvm sends

`talosvm` ([Usage](../talos/README.md#usage)) is how this provider runs. These
are the Proxmox side of its commands.

`create -dry-run`, `resize -dry-run` and `destroy` without `-yes` print the exact Proxmox API
calls, method, path and every parameter, and send none of them, so the first
real run can be checked by eye. Everything before that still happens: they
read Proxmox, and `create` posts the schematic to Image Factory, which only
returns its ID. A real run prints the same calls, then sends them in order and
waits for each task.

`create` first checks the config and posts the schematic to Image Factory,
which names the ISO and changes nothing on Proxmox. Then, before any call,
the provider checks the snippets directory, the token's privileges, that the
nodes are online (the config's `nodes` and those every group is pinned to, a
group with no VMs included), that no name is taken by a VM it does not own,
that no address or MAC is in use and that no existing VM's address would
change, and that `local-zfs` and `garage` (with ISO and snippets content) are on every
target node. It then downloads the ISO into `garage` through one node with Proxmox's own
`download-url`, unless a file of the same name is already there; the name
carries the Talos version and a schematic ID prefix, so an upgrade is a new
file. VMIDs start at `/cluster/nextid` and skip IDs in use.

`list` reports each VM's VMID, the Proxmox cluster as its region and the node
it runs on as its zone, its labels from its tags, and its address from its
snippet, which it leaves blank when the snippets mount is not there to read.

`destroy` stops each running VM hard and deletes it with its disks, with
`purge` so it also leaves backup jobs, replication and HA. It does not send
`destroy-unreferenced-disks`, which would scan every storage, including other
tenants', for disks carrying the same VMID.

A cluster's state goes with its VMs. To rebuild one, follow [Rebuilding a
cluster](../../holos/README.md#rebuilding-a-cluster), which runs `cmd/state
save` as the last step before `destroy -yes`.

`resize` reads each VM's cores and memory, now and pending, from
`GET /nodes/{node}/qemu/{vmid}/pending`, and for each VM to change sends
`PUT /nodes/{node}/qemu/{vmid}/config` with `memory`, `cores` or both,
whichever differ from what the VM will run with after its next start, and
nothing else: `balloon` stays `0`, and the disk is never resized. The VMs
have no CPU or memory hotplug, so Proxmox holds the change to a running VM as
pending until it is stopped and started.

`restart -mode power-cycle` shuts the VM down and starts it again through the
API: `status/shutdown` with `forceStop=1` and `timeout` the
`-shutdown-timeout`, then `status/start`. The provider prints both calls
before it sends them, and with `-dry-run` prints them and sends none. A power
cycle that fails in the
shutdown can leave the VM still shutting down, and one that fails in the
start leaves it stopped; the error says to start it in Proxmox.

## Inventory

The garage's hosts, storage, network and DNS are kept in a private repository, with the router's
DNS runbook. A site of your own keeps the same facts in a private site directory of its own, with
example values in the public CUE: [A site of your own](../../docs/sites.md).
