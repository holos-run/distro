// Package talos is the Kubernetes layer of the distro: Talos Linux on
// machines an infrastructure provider makes. It takes compute, through the
// infra.Compute contract and nothing else, and hands over a Kubernetes API
// with its nodes registered.
//
// It owns the Talos side of the machines: the image of the kind compute's
// machines start from, an Image Factory nocloud ISO with its schematic or
// Talos's container image; the cluster's shape (its control plane and pools,
// their sizes and addresses); the role and pool labels; the cluster steps,
// which generate each node's machine config with talosctl and the patches in
// patches/, apply it to the machines in maintenance mode, bootstrap etcd and
// set the admin labels; and restart, which cordons a node, reboots Talos or
// has compute power-cycle the machine, and waits until the node and its
// workloads are back. It does not create machines, disks or provider
// credentials, does not say how a machine learns its address, and knows no
// hypervisor or container runtime: the same code runs on any provider that
// implements the contract, and its tests run against a fake one.
//
// The flow is one for every provider: create the machines, find them in
// maintenance mode, generate, apply, bootstrap. What differs between
// providers is asked of the contract's optional interfaces, each asserted
// where it is needed: disks, for a config's diskGiB; an installable image,
// for the installer image and install disk a machine config names; resize
// with a power cycle, for resize and restart -mode power-cycle; published
// ports, for a config's publishedPorts; and a shared kernel, whose machines
// run on their host's kernel and see its memory, for the host kernel check
// and the eviction threshold gen sets from a config's evictionMarginMiB. A
// config or command that needs one compute lacks is refused, naming it.
//
// The program talosvm, under cmd/talosvm, is the one place that wires the
// providers in: Proxmox, and Docker for a config naming it. README.md covers the program, the patches and the
// cluster's bring-up, and docs/ the control plane's memory.
package talos
