package talos

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.holos.run/distro/providers/infra"
)

// fakeCompute is an infra.Compute held in memory, so the Talos layer's tests
// run without a Proxmox server, and show the layer needs nothing of one. It
// keeps one group's machines. It plans a new machine the way any provider
// must: the address its spec asks for, a zone of its own choosing, and no ID
// until Create. It records every change in log.
//
// It has every capability of the contract: disks, an installable image,
// resize with a power cycle and published ports. The types below it are the
// same fake lacking one of them, which is how the tests show that the Talos
// layer refuses, by name, a config or command that needs it.
type fakeCompute struct {
	mu     sync.Mutex
	group  string
	vms    []infra.Machine
	nextID int
	log    []string
	// specs is what the last Plan was given.
	specs []infra.MachineSpec
	// placements is what the last Plan was given beside them.
	placements []infra.Placement
	// offline are zones Plan refuses a placement in.
	offline []string
	// sizing is each machine's Sizing, by name, and sizingErr what reading
	// it fails with.
	sizing    map[string]infra.Sizing
	sizingErr map[string]error
	// kind is the image kind the fake states, a boot ISO unless set.
	kind infra.ImageKind
	// checkErr is what Check fails with.
	checkErr error
	// hook, when set, sees each half of a power cycle, "shutdown" or
	// "start", before it happens.
	hook func(half string, vm infra.Machine)
	// failHalf, when set, fails that half of every power cycle, after the
	// hook has seen it.
	failHalf string
	// dryRun makes Resize and PowerCycle log what they would do and do
	// nothing, as a provider made for a dry run does.
	dryRun bool
	// host is what the fake reports of its host as sharedKernel, and
	// hostErr what reading it fails with.
	host    infra.Host
	hostErr error
}

var (
	_ infra.Compute           = (*fakeCompute)(nil)
	_ infra.Disks             = (*fakeCompute)(nil)
	_ infra.InstallableImage  = (*fakeCompute)(nil)
	_ infra.PowerCycleResizer = (*fakeCompute)(nil)
	_ infra.PublishedPorts    = (*fakeCompute)(nil)
	_ infra.DryRunner         = (*fakeCompute)(nil)
)

// core is the contract's core alone, which each fake below embeds: a method
// of fakeCompute that core does not list is not promoted through it.
type core interface {
	infra.Compute
	infra.DryRunner
}

// The fake lacking one capability each. Each embeds the core and then names
// the capabilities it keeps.
type (
	// fakeWithoutDisks has no disks.
	fakeWithoutDisks struct {
		core
		infra.InstallableImage
		infra.PowerCycleResizer
		infra.PublishedPorts
	}
	// fakeWithoutInstall runs its machines from their image.
	fakeWithoutInstall struct {
		core
		infra.Disks
		infra.PowerCycleResizer
		infra.PublishedPorts
	}
	// fakeWithoutResize cannot resize or power-cycle a machine.
	fakeWithoutResize struct {
		core
		infra.Disks
		infra.InstallableImage
		infra.PublishedPorts
	}
	// fakeWithoutPorts publishes no ports.
	fakeWithoutPorts struct {
		core
		infra.Disks
		infra.InstallableImage
		infra.PowerCycleResizer
	}
	// fakeContainers is the fake as a provider of containers: no disks, and
	// so nothing to install to.
	fakeContainers struct {
		core
		infra.PowerCycleResizer
		infra.PublishedPorts
	}
)

// fakeSharedKernel is the fake as a provider like Docker: containers that
// share the host's kernel and publish ports, without disks, an installable
// image or resize.
type fakeSharedKernel struct {
	core
	infra.PublishedPorts
	f *fakeCompute
}

func (s fakeSharedKernel) Host(context.Context) (infra.Host, error) { return s.f.host, s.f.hostErr }

// sharedKernel is the fake as fakeSharedKernel, on a host whose kernel runs
// Talos v1.14 as a container and whose memory is the gVisor spike's 16 GiB
// machine's, unless the fake's host is set.
func sharedKernel(f *fakeCompute) infra.Compute {
	f.kind = infra.ImageContainer
	if f.host == (infra.Host{}) {
		f.host = infra.Host{KernelRelease: "7.0.0-43-generic", MemoryMiB: 15986}
	}
	return fakeSharedKernel{f, f, f}
}

func containers(f *fakeCompute) infra.Compute {
	f.kind = infra.ImageContainer
	return fakeContainers{f, f, f}
}

func withoutDisks(f *fakeCompute) infra.Compute   { return fakeWithoutDisks{f, f, f, f} }
func withoutInstall(f *fakeCompute) infra.Compute { return fakeWithoutInstall{f, f, f, f} }
func withoutResize(f *fakeCompute) infra.Compute  { return fakeWithoutResize{f, f, f, f} }
func withoutPorts(f *fakeCompute) infra.Compute   { return fakeWithoutPorts{f, f, f, f} }

var fakeSubnet = netip.MustParsePrefix("10.20.0.0/24")

func newFakeCompute(group string) *fakeCompute {
	return &fakeCompute{group: group, nextID: 104, sizing: map[string]infra.Sizing{}, sizingErr: map[string]error{}}
}

// The options the fake makes.
type (
	fakeDisks []infra.Disk
	fakePorts []infra.PublishedPort
)

func (fakeDisks) Capability() infra.Capability { return infra.CapDisks }
func (fakePorts) Capability() infra.Capability { return infra.CapPublishedPorts }

func (f *fakeCompute) WithDisks(disks []infra.Disk) infra.Option { return fakeDisks(disks) }

func (f *fakeCompute) WithPublishedPorts(ports []infra.PublishedPort) infra.Option {
	return fakePorts(ports)
}

func (f *fakeCompute) InstallDisk() string { return "/dev/fake" }

func (f *fakeCompute) InDryRun() bool { return f.dryRun }

func (f *fakeCompute) ImageKind() infra.ImageKind {
	if f.kind != "" {
		return f.kind
	}
	return infra.ImageBootISO
}

// add puts a running VM of the group in the fake, as if made earlier.
func (f *fakeCompute) add(name, zone string, addr string, size infra.Size, labels ...infra.Label) *infra.Machine {
	var a netip.Addr
	if addr != "" {
		a = netip.MustParseAddr(addr)
	}
	vm := infra.Machine{
		Name: name, ID: infra.ID{Kind: "id", Value: strconv.Itoa(f.nextID)}, Labels: labels, Region: "region-1", Zone: zone,
		Status: "running", Network: "k8s", Address: a, Subnet: fakeSubnet, Size: size,
	}
	f.sizing[name] = infra.Sizing{Now: size, Next: size}
	f.nextID++
	f.vms = append(f.vms, vm)
	slices.SortFunc(f.vms, func(a, b infra.Machine) int { return strings.Compare(a.Name, b.Name) })
	return f.find(name)
}

func (f *fakeCompute) find(name string) *infra.Machine {
	for i := range f.vms {
		if f.vms[i].Name == name {
			return &f.vms[i]
		}
	}
	return nil
}

func (f *fakeCompute) String() string { return "the fake" }

func (f *fakeCompute) Check(context.Context) error { return f.checkErr }

func (f *fakeCompute) CheckAddress(a netip.Addr) error {
	switch {
	case !fakeSubnet.Contains(a):
		return fmt.Errorf("address %s is outside %s", a, fakeSubnet)
	case a.As4()[3] >= 30 && a.As4()[3] < 50:
		return fmt.Errorf("address %s is reserved", a)
	}
	return nil
}

type fakePlan struct {
	specs []infra.MachineSpec
	vms   []infra.Machine
}

func (p *fakePlan) Machines() []infra.Machine { return slices.Clone(p.vms) }

func (f *fakeCompute) Plan(ctx context.Context, group string, specs []infra.MachineSpec, placements []infra.Placement) (infra.Plan, error) {
	if err := f.Check(ctx); err != nil {
		return nil, err
	}
	if group != f.group {
		return nil, fmt.Errorf("fake holds group %s, not %s", f.group, group)
	}
	f.specs, f.placements = specs, placements
	for _, pl := range placements {
		for _, z := range pl.Zones {
			if slices.Contains(f.offline, z) {
				return nil, fmt.Errorf("%s: zone %s is offline", pl.For, z)
			}
		}
	}
	zones := []string{"r620a", "r620b", "r620c"}
	p := &fakePlan{specs: specs}
	for i, s := range specs {
		if err := f.CheckAddress(s.Address); err != nil {
			return nil, err
		}
		if s.Image.Kind != f.ImageKind() {
			return nil, fmt.Errorf("machine %s: image %s is a %s, the fake starts a %s", s.Name, s.Image.Name, s.Image.Kind, f.ImageKind())
		}
		for _, o := range s.Options {
			switch o.(type) {
			case fakeDisks, fakePorts:
			default:
				return nil, fmt.Errorf("machine %s: an option for %s that the fake did not make", s.Name, o.Capability())
			}
		}
		if vm := f.find(s.Name); vm != nil {
			if vm.Address != s.Address {
				return nil, fmt.Errorf("VM %s has address %s, its spec asks for %s", s.Name, vm.Address, s.Address)
			}
			p.vms = append(p.vms, *vm)
			continue
		}
		zone := zones[i%len(zones)]
		if len(s.Zones) > 0 {
			zone = s.Zones[0]
		}
		p.vms = append(p.vms, infra.Machine{
			Name: s.Name, Labels: s.Labels, Region: "region-1", Zone: zone,
			Network: s.Network, Address: s.Address, Subnet: fakeSubnet,
		})
	}
	return p, nil
}

func (f *fakeCompute) Create(_ context.Context, plan infra.Plan) error {
	p := plan.(*fakePlan)
	for i, vm := range p.vms {
		if vm.ID.Value != "" {
			if v := f.find(vm.Name); v.Status == "stopped" {
				v.Status = "running"
				f.log = append(f.log, "start "+vm.Name)
			}
			continue
		}
		s := p.specs[i]
		f.log = append(f.log, fmt.Sprintf("create %s with %s on %s", vm.Name, s.Image.Name, vm.Zone))
		f.add(vm.Name, vm.Zone, s.Address.String(), s.Size, vm.Labels...)
	}
	return nil
}

func (f *fakeCompute) List(_ context.Context, group string) ([]infra.Machine, error) {
	if group != f.group {
		return []infra.Machine{}, nil
	}
	return slices.Clone(f.vms), nil
}

// own refuses a VM that is not one of the group's, as a provider must.
func (f *fakeCompute) own(group string, vm infra.Machine) (*infra.Machine, error) {
	v := f.find(vm.Name)
	if group != f.group || v == nil || v.ID != vm.ID {
		return nil, fmt.Errorf("VM %s (%s) is not a VM of group %s", vm.Name, vm.ID, group)
	}
	return v, nil
}

func (f *fakeCompute) Sizing(_ context.Context, group string, vm infra.Machine) (infra.Sizing, error) {
	if _, err := f.own(group, vm); err != nil {
		return infra.Sizing{}, err
	}
	if err := f.sizingErr[vm.Name]; err != nil {
		return infra.Sizing{}, err
	}
	return f.sizing[vm.Name], nil
}

// setNext gives a machine a pending size, as a resize of a running one does.
func (f *fakeCompute) setNext(name string, next infra.Size) {
	g := f.sizing[name]
	g.Next = next
	f.sizing[name] = g
}

func (f *fakeCompute) Resize(_ context.Context, group string, resizes []infra.Resize) error {
	for _, z := range resizes {
		if _, err := f.own(group, z.Machine); err != nil {
			return err
		}
	}
	for _, z := range resizes {
		vm := f.find(z.Machine.Name)
		if f.dryRun {
			f.log = append(f.log, fmt.Sprintf("would resize %s to %d cores and %d MiB", vm.Name, z.Size.Cores, z.Size.MemoryMiB))
			continue
		}
		f.log = append(f.log, fmt.Sprintf("resize %s to %d cores and %d MiB", vm.Name, z.Size.Cores, z.Size.MemoryMiB))
		g := f.sizing[vm.Name]
		g.Next = z.Size
		if vm.Status != "running" {
			g.Now, vm.Size = z.Size, z.Size
		}
		f.sizing[vm.Name] = g
	}
	return nil
}

func (f *fakeCompute) PowerCycle(_ context.Context, group string, vm infra.Machine, timeout time.Duration) error {
	if _, err := f.own(group, vm); err != nil {
		return err
	}
	f.mu.Lock()
	if f.dryRun {
		f.log = append(f.log, fmt.Sprintf("would power-cycle %s within %s", vm.Name, timeout))
		f.mu.Unlock()
		return nil
	}
	f.log = append(f.log, fmt.Sprintf("power-cycle %s within %s", vm.Name, timeout))
	f.mu.Unlock()
	for _, half := range []string{"shutdown", "start"} {
		if f.hook != nil {
			f.hook(half, vm)
		}
		if half == f.failHalf {
			return errors.New("the fake's " + half + " failed")
		}
	}
	if v := f.find(vm.Name); v != nil {
		g := f.sizing[vm.Name]
		g.Now, v.Size = g.Next, g.Next
		f.sizing[vm.Name] = g
	}
	return nil
}

func (f *fakeCompute) Destroy(_ context.Context, group string) error {
	if group == f.group {
		f.vms = nil
		f.log = append(f.log, "destroy "+group)
	}
	return nil
}
