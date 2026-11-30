# The plain registry

A cluster whose registry is `plain` (`#Cluster.registry`,
[`holos/clusters.cue`](../../holos/clusters.cue)) pulls its claims' images from
a registry the platform does not run. On tidepool that registry is a
`registry:2` container beside the cluster, which `plain-registry` runs. It
takes the place of Quay, which requests 4 GiB and is left off a 16 GB laptop.

It is a step beside the [Docker provider](../docker/README.md), not part of
it: the provider makes machines and nothing else. `plain-registry` joins the
Docker network the provider made for the cluster, which it finds by the
provider's group labels, and labels what it makes with labels of its own, so
`talosvm list` never shows the registry and `talosvm destroy` never removes it.

```sh
go run ./providers/talos/cmd/talosvm create -cluster tidepool        # the network first
go run ./providers/plainregistry/cmd/plain-registry up     -cluster tidepool
docker push localhost:5001/<repository>:<tag>
go run ./providers/plainregistry/cmd/plain-registry status -cluster tidepool
go run ./providers/plainregistry/cmd/plain-registry down   -cluster tidepool   # before talosvm destroy
```

## One name from three places

An image pushed from the host as `localhost:5001/<repository>` runs under that
same name as a pod and as a Substrate actor. The registry serves plain HTTP
with no authentication, and the three clients reach it three ways:

| Client | How it reaches `localhost:5001` over plain HTTP |
| --- | --- |
| `docker push` on the host | Docker uses plain HTTP for `localhost` with no configuration, and the registry is published on 127.0.0.1:5001 |
| containerd on a node | the Talos registry mirror, [`providers/talos/clusters/tidepool/all.yaml`](../talos/clusters/tidepool/all.yaml), sends the name to `http://10.213.17.5:5001`, with no fallback to the node's own loopback |
| atelet in a pod | the `substrate` component gives atelet `--localhost-registry-replacement=10.213.17.5:5001`, which rewrites a reference on `localhost` to that address and pulls it over plain HTTP |

atelet pulls actor images itself, with go-containerregistry, and reads no
containerd configuration, so the nodes' mirror does not reach it, and in a pod
`localhost` is the pod's own loopback. The flag is upstream's, which its kind
install sets for the same reason; the platform sets it where the cluster's
plain registry is on `localhost` (`PlainRegistry.localhostReplacement`,
`holos/components/plain-registry.cue`).

The name, `registry.plain.host`, and the address, `registry.plain.address`,
are tidepool's in `holos/clusters.cue`. The address is clear of the network's
gateway at .1 and the machines from .10. It is not clear of Docker's own
choice: a container attached to the network without an address is given the
next free one from .2 up, so one attached by hand can take .5 while the
registry is not on the network, and `up` then refuses, naming it. The port is
5001, not
`registry:2`'s 5000, which macOS's AirPlay receiver holds.
`holos/rendertest`'s `TestTidepoolPlainRegistry` holds atelet's flag in the
committed render, the mirror and `talosvm.json` to one name and one address.

A name under `tidepool.localhost`, such as `registry.tidepool.localhost:5000`,
needs no flag on atelet, which uses plain HTTP for a name ending in
`.localhost`, but fails from the host: Docker 29's default containerd image
store asks it for HTTPS, though it resolves to 127.0.0.1 and 127.0.0.0/8 is an
insecure registry, so every newcomer would add it to `insecure-registries` in
`/etc/docker/daemon.json` and restart Docker before the cluster exists. A host
without systemd-resolved would need an `/etc/hosts` line for it as well, and in
a pod CoreDNS answers every name under `tidepool.localhost` with the ingress
gateway.

Anything that reaches the registry, a container on the Docker network or a
process on the host, can overwrite a tag the cluster then runs. That is
acceptable on one person's machine, and it is why the variant is named `plain`
and why no shared cluster takes it. Deploy by digest: a claim's manifests name
`localhost:5001/<claim>/<image>@sha256:<digest>`, and the claim's ConfigMap
`project` names the registry its images are under (`registry`).

## What up does

`up` reads where to run the registry from the cluster's registry mirror,
`providers/talos/clusters/<cluster>/all.yaml`: its name is the host, with the
port, and its one endpoint, `http://<address>:<port>`, the address. So the
registry runs where the nodes are told it is, and running it needs neither
`cue` nor the Substrate submodule. `-host` and `-address`, given both, stand
in for the mirror. It reaches the Docker daemon at `$DOCKER_HOST`, which must
be a `unix://` socket of this machine, or at `/var/run/docker.sock`. Then:

1. It finds the cluster's network, the one carrying the Docker provider's
   labels `run.holos.distro.managed=true` and `run.holos.distro.group=<cluster>`,
   and refuses when there is none: run `talosvm create` first. The address
   must be a container's address in its subnet, not the gateway's, and not
   held by a running container.
2. It makes the volume `<cluster>-registry` if it is not there, and keeps it
   and the images in it if it is.
3. It pulls `registry:2`, the Distribution project's 2.8.3, by the digest of
   its index, if the host does not have it.
4. It makes and starts the container `<cluster>-registry`:

   | Setting | Value |
   | --- | --- |
   | Image | `docker.io/library/registry@sha256:a3d8aaa6…` |
   | Network | the cluster's, at the address |
   | Listens on | the name's port, `REGISTRY_HTTP_ADDR=0.0.0.0:5001`, so a node and a pod reach it at the address and the port the host pushes to |
   | Published | `127.0.0.1:5001`, so nothing beyond the host reaches it through the host |
   | Data | the volume, on `/var/lib/registry` |
   | Labels | `run.holos.distro.managed=true`, `run.holos.distro.registry=<cluster>` |

5. It waits up to a minute for `http://127.0.0.1:5001/v2/` to answer 200.

A second `up` does nothing, and one after the container stopped starts it.
The container has no restart policy, as the Docker provider's machines have
none, so after the host reboots, or Docker restarts, run `up` again, after
`talosvm create` has started the machines; `tidepool.sh up` does both, and
`tidepool.sh down` runs `down -volume` before `talosvm destroy`. A registry that was stopped when
`talosvm destroy` removed the cluster's network is left on a network that is
gone, since Docker removes a network only a stopped container is on, and
cannot start there; `up` removes that container and makes it again on the
network `talosvm create` made since, keeping its volume and the images in it.
A container or volume of the registry's name that `plain-registry` did not
make is refused, and so is its own container when it was made with another
image, address or port: `down`, then `up`, makes it again on the same volume.

`status` reports whether the registry runs as the cluster asks and exits 1
when it does not. The nodes' mirror is in their machine config and atelet's
rewrite in the cluster's render, which `status` does not check.

`down` stops and removes the container, and keeps the volume unless given
`-volume`, which removes every image in it. It removes only what carries its
labels. Docker refuses to remove a network a running container is on, so
`talosvm destroy` fails on the network while the registry runs: run `down`
first.
