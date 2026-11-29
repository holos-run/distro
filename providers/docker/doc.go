// Package docker is the Docker implementation of the infrastructure layer's
// compute contract, infra.Compute, for one machine: a newcomer's Linux
// laptop, where tidepool runs. A machine of the contract is a privileged
// Talos container here, and a group is a Docker network on a fixed subnet
// with the containers and volumes labelled with it. Beside the core it has
// published ports, each bound to a loopback address, and a shared kernel:
// the containers run on the host's kernel and see the host's memory. It
// lacks disks, an installable image and resize with a power cycle: a
// container runs from its image, takes no Image Factory schematic, and is
// changed by being made again.
//
// It talks to the Docker Engine API over the local daemon's socket with
// net/http alone. Check is its preflight: the daemon answers, on Linux,
// rootful, with cgroup v2. Plan checks the rest before anything changes:
// that the subnet is free of the host's routes and Docker's networks, that
// the host has the memory the containers' limits add up to, and that no
// other container or socket holds a port it publishes.
//
// A container is set up as Talos's own Docker provisioner sets up its nodes
// (pkg/provision/providers/docker/node.go in Talos's release-1.14 branch):
// PLATFORM=container, privileged, seccomp unconfined, a read-only root,
// tmpfs on /run, /system and /tmp, its state on volumes. It differs in four
// ways: it injects no config, so Talos waits in maintenance mode and the
// cluster's secrets never sit in the container's environment; its volumes
// are named and kept until the group is destroyed, so its state outlives
// the container and a Docker restart; it has a CPU and a memory limit with
// no swap; and it publishes only the ports the spec asks for.
//
// It exposes no Kubernetes or Talos concept beyond running the Talos
// container image it is handed: a machine's role and pool are labels it
// records without knowing what they mean. README.md in this directory covers
// the host it needs, the calls it sends and how it knows its own containers.
package docker
