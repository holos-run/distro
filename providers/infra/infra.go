// Package infra holds the contracts of the infrastructure layer: what a
// provider such as Proxmox, Docker, GCE or EC2 must offer the Kubernetes layer
// above it, and nothing more. There are three, compute, block and bucket, and
// they are Go interfaces over plain types, so the layer above is written once
// and runs on any provider that implements them.
//
// Nothing here names a hypervisor, a container runtime or a Kubernetes
// concept. A provider assigns placement, keeps track of which machines are its
// own, checks its own credentials, and gets each machine onto its network at
// the address its spec asks for, by whatever means it has; the layer above
// names machines, groups them, labels them and sizes them. A Kubernetes node
// name, a StorageClass or a node label never crosses into a provider.
//
// This file is the core of compute, which every provider implements, and the
// block and bucket contracts. What only some providers can do is in
// capabilities.go: each is an optional interface, which the layer above
// asserts where it needs one.
//
// Compute has two implementations: providers/proxmox, whose machines are VMs,
// and providers/docker, whose machines are containers on one host. Block and Bucket are
// contracts only: on Proxmox, block storage is the Ceph cluster the hosts
// already run, which ceph-csi uses directly, and the bucket is RustFS inside
// the cluster.
package infra

import (
	"context"
	"fmt"
	"net/netip"
)

// Compute creates, lists and destroys machines.
//
// Every machine belongs to a group, such as a cluster, and a provider acts
// only on the machines it made for that group: List and Destroy never touch a
// machine another group or another tenant of the same hosts owns, whatever
// its name.
//
// Plan, then Create, make the machines a group asks for. They are two calls
// so that a caller sees, and can refuse, what Create will do before anything
// changes. A rerun never renumbers or recreates a machine: one that exists
// keeps its address and placement, and is only started if it is stopped.
//
// Create and Destroy log every call they make, in full, before making any, so
// a provider made for a dry run reads what it needs, logs the same calls, and
// makes none. The same holds for every call of an optional interface that
// changes something.
type Compute interface {
	// String names the provider, such as Proxmox, for messages.
	fmt.Stringer

	// Check fails unless the provider's credentials allow everything this
	// contract does. Plan and Destroy check first themselves; a caller that
	// reads before it changes anything calls it first, so a missing
	// privilege stops it before any change.
	Check(ctx context.Context) error

	// CheckAddress refuses an address the network does not let a machine
	// have, such as its gateway or a reserved range. It reads nothing, so a
	// caller can check its addresses before it has credentials.
	CheckAddress(a netip.Addr) error

	// ImageKind states the kind of image the provider's machines start
	// from, so a caller knows which image to name in a spec. It reads
	// nothing.
	ImageKind() ImageKind

	// Plan reads the group's machines and works out what Create would do
	// with specs, in order, and changes nothing. It refuses when a spec's
	// name is taken by a machine that is not the group's, when a spec's
	// address is in use or not allowed, when a machine that exists has
	// another address than its spec asks for, when a spec's image is not of
	// the provider's kind, or when a spec carries an option that is not the
	// provider's own.
	//
	// Placements are where the caller intends to place the group's
	// machines, for every part of the group it pins to zones, whether or
	// not specs has a machine of that part yet. Plan refuses a zone it
	// could not place a machine in now, so a part with no machines stops
	// the caller as early as one with machines does. A spec's own Zones are
	// checked the same way.
	Plan(ctx context.Context, group string, specs []MachineSpec, placements []Placement) (Plan, error)

	// Create carries out plan: it starts the group's machines that exist and
	// are stopped, and makes and starts the rest, each at its spec's size
	// and address. How a machine learns its address, and anything else it
	// must know before it can be reached, is the provider's business.
	Create(ctx context.Context, plan Plan) error

	// List returns the group's machines, by name.
	List(ctx context.Context, group string) ([]Machine, error)

	// Destroy stops and deletes the group's machines with everything the
	// provider made for them.
	Destroy(ctx context.Context, group string) error
}

// A Plan is what Create will do, worked out by Plan before anything
// changes. Only the provider that made it can carry it out.
type Plan interface {
	// Machines is each spec, in order, as the machine it is or will be: a
	// machine that exists as it is, and a new one with the address and
	// placement Create will give it, and no ID yet.
	Machines() []Machine
}

// MachineSpec is one machine a caller asks for.
type MachineSpec struct {
	// Name is unique within the group and is a DNS label.
	Name string
	// Labels are recorded on the machine and reported back by List, whose
	// order is the provider's. Keys are lowercase letters and digits;
	// Machine.Label looks one up.
	Labels []Label
	// Description is free text the provider keeps with the machine.
	Description string
	// Image is what the machine starts from, of the provider's ImageKind.
	Image Image
	// Size is the machine's processors and memory, which the provider
	// enforces: a machine never has more than its spec gives it.
	Size
	// Network names the network the machine attaches to.
	Network string
	// Address is the address the machine asks for on that network. The
	// provider gives it if the network allows it and no other machine has
	// it, and keeps giving it to the machine for its lifetime.
	Address netip.Addr
	// Zones, when set, are the zones the machine may be placed in. Empty
	// means any the provider spreads machines across.
	Zones []string
	// Options ask for what only some providers offer. Each is made by one
	// of the provider's optional interfaces, so a caller can only ask for
	// what the provider has.
	Options []Option
}

// Placement is the zones a caller intends to place some of a group's
// machines in, such as those of one pool of workers. It asks for no machine:
// a caller hands Plan one for each part of the group it pins to zones, a part
// with no machines included, so the provider can refuse zones it cannot use
// before any machine is asked for there.
type Placement struct {
	// For is what the zones are for, such as a field of a config, and names
	// them in a refusal.
	For string
	// Zones are the zones the machines may be placed in. A Placement with
	// none asks for nothing to be checked.
	Zones []string
}

// Label is one key and value recorded on a machine.
type Label struct {
	Key, Value string
}

// ImageKind is a kind of image a machine starts from. The kinds are listed
// with the capabilities, since each is some providers' and not others'.
type ImageKind string

// Image is what a machine starts from. A provider that does not have it yet
// fetches it.
type Image struct {
	// Kind is the image's kind, which must be the provider's.
	Kind ImageKind
	// Name is the image's name where the provider keeps or finds it. An
	// image already there by this name is taken to be this one, so the name
	// must change when the image does.
	Name string
	// URL, when set, is where the provider fetches an image it keeps a
	// copy of.
	URL string
}

// Size is a machine's processors and memory.
type Size struct {
	Cores     int
	MemoryMiB int
}

// Machine is one machine as the provider reports it.
type Machine struct {
	Name string
	// ID is the provider's own identifier, empty for a machine a Plan has
	// not created yet.
	ID     ID
	Labels []Label
	// Region and Zone are where the machine runs, as the provider divides
	// its hosts.
	Region, Zone string
	// Status is the machine's power state, such as running or stopped,
	// empty for a machine that does not exist yet.
	Status string
	// Network is the network the machine is attached to.
	Network string
	// Address is the machine's address on that network. It is invalid when
	// the provider cannot tell.
	Address netip.Addr
	// Subnet is the network's subnet, which holds every machine address on
	// it.
	Subnet netip.Prefix
	// Size is what the machine runs with, as the provider's inventory
	// reports it. It can lag a restart by a few seconds.
	Size Size
}

// Label returns the value of the machine's label key, or "".
func (m Machine) Label(key string) string {
	for _, l := range m.Labels {
		if l.Key == key {
			return l.Value
		}
	}
	return ""
}

// ID is a provider's identifier for a machine: Kind is what the provider
// calls that identifier, and Value is the identifier.
type ID struct {
	Kind, Value string
}

// String prints the ID as the provider's own tools do, the kind and then
// the value.
func (id ID) String() string {
	if id.Value == "" {
		return ""
	}
	return id.Kind + " " + id.Value
}

// Block is block storage in the RBD model: volumes in a named pool, each of
// which outlives the pod or machine that mounts it and is replicated below
// the node, so losing a node loses no data. A storage class provisions,
// attaches and deletes them, the calls of a CSI controller.
//
// On Proxmox this is the Ceph cluster the hosts already run, whose pool
// ceph-csi uses directly; nothing in this repository implements it yet.
type Block interface {
	// CreateVolume makes a volume of sizeGiB in pool.
	CreateVolume(ctx context.Context, pool, name string, sizeGiB int) error
	// AttachVolume makes a volume a block device of machine.
	AttachVolume(ctx context.Context, pool, name string, machine Machine) error
	// DetachVolume takes it away again.
	DetachVolume(ctx context.Context, pool, name string, machine Machine) error
	// DeleteVolume deletes a detached volume and its data.
	DeleteVolume(ctx context.Context, pool, name string) error
}

// Bucket is S3-compatible object storage.
//
// Where its Proxmox implementation runs is not decided: the base's one object
// store is RustFS inside the cluster, on Ceph RBD, and it would have to run
// outside the cluster to be the infrastructure layer's. Nothing in this
// repository implements it yet.
type Bucket interface {
	// CreateBucket makes a bucket.
	CreateBucket(ctx context.Context, name string) error
	// CreateCredential makes a credential that can read and write one
	// bucket and nothing else.
	CreateCredential(ctx context.Context, bucket string) (Credential, error)
	// Endpoint reports where the buckets are served.
	Endpoint(ctx context.Context) (Endpoint, error)
}

// Endpoint is where an S3-compatible API is served.
type Endpoint struct {
	URL    string
	Region string
	// PathStyle is set when buckets are addressed as URL/bucket rather than
	// as bucket.host.
	PathStyle bool
}

// Credential is an S3 access key.
type Credential struct {
	AccessKeyID     string
	SecretAccessKey string
}
