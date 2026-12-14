package infra

import (
	"context"
	"fmt"
	"net/netip"
	"time"
)

// What only some providers can do. Each capability is an optional interface
// beside Compute: a provider that has it implements the interface, and the
// layer above asserts it, with Need, at the point it needs it. A config that
// needs a capability the provider lacks is refused there, naming the
// capability, before anything changes.

// Capability names an optional interface in a refusal.
type Capability string

// The capabilities.
const (
	// CapDisks is Disks.
	CapDisks Capability = "disks"
	// CapInstallableImage is InstallableImage.
	CapInstallableImage Capability = "an installable image"
	// CapResize is PowerCycleResizer.
	CapResize Capability = "resize with a power cycle"
	// CapPublishedPorts is PublishedPorts.
	CapPublishedPorts Capability = "published ports"
	// CapSharedKernel is SharedKernel.
	CapSharedKernel Capability = "a shared kernel"
)

// The image kinds a provider's Compute.ImageKind states.
const (
	// ImageBootISO is an ISO a machine boots from while its own disk holds
	// no system. A provider of this kind hands each machine its network
	// settings as cloud-init NoCloud data, which the image must read, and
	// fetches the image from its URL.
	ImageBootISO ImageKind = "boot ISO"
	// ImageContainer is a container image, named by its reference, which
	// the provider runs as the machine.
	ImageContainer ImageKind = "container image"
)

// DryRunner is a provider that can be made for a dry run, in which it reads
// what it needs, logs the calls it would make, and makes none. A caller that
// is itself in a dry run asks before it calls anything that changes
// something, and does not call a provider that cannot say it is in one.
type DryRunner interface {
	// InDryRun reports whether the provider makes no changes.
	InDryRun() bool
}

// LacksError is the refusal of something that needs a capability the
// provider does not have.
type LacksError struct {
	// Provider is the provider's name.
	Provider string
	// Capability is what it lacks.
	Capability Capability
	// For is what needs it, such as a field of a config or a command.
	For string
}

func (e *LacksError) Error() string {
	return fmt.Sprintf("%s needs %s, which %s lacks", e.For, e.Capability, e.Provider)
}

// Need asserts that c has the capability whose interface is T, and returns c
// as it. When c lacks it, the error is a LacksError naming the capability and
// what it is needed for.
func Need[T any](c Compute, capability Capability, needed string) (T, error) {
	t, ok := c.(T)
	if !ok {
		return t, &LacksError{Provider: c.String(), Capability: capability, For: needed}
	}
	return t, nil
}

// Option is one thing a MachineSpec asks for beyond the core. Only the
// provider that made an option takes it.
type Option interface {
	// Capability names the capability the option asks for, so a provider
	// handed another's option can refuse it by name.
	Capability() Capability
}

// Disks is a provider whose machines have disks of their own, which outlive
// a restart of the machine and go when it is destroyed.
type Disks interface {
	// WithDisks returns the option that asks for a machine with these
	// disks, the system disk first.
	WithDisks(disks []Disk) Option
}

// Disk is one disk of a machine.
type Disk struct {
	SizeGiB int
	// Storage is where the provider keeps the disk, in the provider's own
	// terms, such as a Proxmox storage. Empty is the provider's default.
	Storage string
}

// InstallableImage is a provider whose machines install their system to a
// disk and upgrade it in place: the image a machine starts from is only how
// it first comes up, and what it runs afterwards is what was installed. A
// provider without it runs every machine from its image, and replaces the
// machine to change the system.
type InstallableImage interface {
	// InstallDisk is the system disk as a machine's own system names it,
	// such as /dev/sda, which is where it installs.
	InstallDisk() string
}

// PowerCycleResizer is a provider that can change the processors and memory
// of a machine that exists, where a running machine keeps its old size until
// it is stopped and started.
type PowerCycleResizer interface {
	// Sizing reads the size one of the group's machines has now and the
	// size it has after its next start.
	Sizing(ctx context.Context, group string, machine Machine) (Sizing, error)

	// Resize gives each of the group's machines its new size, for its next
	// start. It refuses a machine that is not the group's, even when a
	// caller hands it in, and logs its calls before it makes any.
	Resize(ctx context.Context, group string, resizes []Resize) error

	// PowerCycle shuts one of the group's machines down and starts it
	// again, which is what applies a resize. The machine has timeout to
	// shut down cleanly before the provider stops it hard, so it always
	// ends up stopped, and then started. It refuses a machine that is not
	// the group's, and logs its calls before it makes any.
	PowerCycle(ctx context.Context, group string, machine Machine, timeout time.Duration) error
}

// Sizing is a machine's size as its configuration holds it: Now, what it
// runs with, and Next, what it runs with after its next start. They differ
// while a resize waits for a power cycle.
type Sizing struct {
	Now, Next Size
}

// Pending reports whether a new size waits for the machine's next start.
func (s Sizing) Pending() bool { return s.Now != s.Next }

// Resize is one machine's new size, for PowerCycleResizer.Resize. Machine is
// as List reported it; the provider reads it again before it changes
// anything.
type Resize struct {
	Machine Machine
	Size    Size
}

// PublishedPorts is a provider that can map an address and port of the host
// its machines run on to a port of one machine, for machines whose own
// addresses nothing outside the host can reach.
type PublishedPorts interface {
	// WithPublishedPorts returns the option that asks for a machine with
	// these ports published.
	WithPublishedPorts(ports []PublishedPort) Option
}

// PublishedPort is one port of a machine reachable at an address and port
// of its host.
type PublishedPort struct {
	// HostAddress is the host's address the port is bound to, such as
	// 127.0.0.1 to keep it to the host itself.
	HostAddress netip.Addr
	// HostPort is the port on the host, and Port the machine's.
	HostPort, Port int
	// Protocol is tcp or udp.
	Protocol string
}

// SharedKernel is a provider whose machines share the kernel of the host they
// run on, as containers do. A machine's own system then runs on the host's
// kernel release, not one of its image, and reports the host's memory as its
// total, whatever its Size: the provider enforces the size as a limit the
// machine's system cannot see. The layer above reads the host to check its
// kernel and to work out what the machine's system must be told of its
// limit.
type SharedKernel interface {
	// Host reads the host the group's machines run on.
	Host(ctx context.Context) (Host, error)
}

// Host is what a SharedKernel provider's machines see of the host they run
// on.
type Host struct {
	// KernelRelease is the kernel's release, as uname -r prints it.
	KernelRelease string
	// MemoryMiB is the host's memory as a machine's system reports its
	// total.
	MemoryMiB int
}
