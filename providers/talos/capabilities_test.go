package talos

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"go.holos.run/distro/providers/infra"
)

// lacks checks that err is the refusal of a capability by name: an
// infra.LacksError for that capability, of the fake, with the message a
// person reads.
func lacks(t *testing.T, what string, err error, capability infra.Capability, needed string) {
	t.Helper()
	var le *infra.LacksError
	if !errors.As(err, &le) {
		t.Errorf("%s: err = %v, want a refusal naming %s", what, err, capability)
		return
	}
	if le.Capability != capability || le.Provider != "the fake" || le.For != needed {
		t.Errorf("%s: refusal = %+v, want %s for %s", what, le, capability, needed)
	}
	if want := needed + " needs " + string(capability) + ", which the fake lacks"; !strings.Contains(err.Error(), want) {
		t.Errorf("%s: err = %q, want %q", what, err, want)
	}
}

// The fake has each capability, and each variant lacks exactly the one it
// says, which is what the refusals below rest on.
func TestFakeCapabilities(t *testing.T) {
	f := newFakeCompute("treasury")
	has := func(c infra.Compute) [4]bool {
		_, disks := c.(infra.Disks)
		_, install := c.(infra.InstallableImage)
		_, resize := c.(infra.PowerCycleResizer)
		_, ports := c.(infra.PublishedPorts)
		return [4]bool{disks, install, resize, ports}
	}
	for _, tc := range []struct {
		name string
		c    infra.Compute
		want [4]bool
	}{
		{"the fake", f, [4]bool{true, true, true, true}},
		{"without disks", withoutDisks(f), [4]bool{false, true, true, true}},
		{"without an installable image", withoutInstall(f), [4]bool{true, false, true, true}},
		{"without resize", withoutResize(f), [4]bool{true, true, false, true}},
		{"without published ports", withoutPorts(f), [4]bool{true, true, true, false}},
		{"containers", containers(newFakeCompute("treasury")), [4]bool{false, false, true, true}},
	} {
		if got := has(tc.c); got != tc.want || tc.c.String() != "the fake" {
			t.Errorf("%s (%s): disks, installable image, resize, published ports = %v, want %v", tc.name, tc.c, got, tc.want)
		}
	}
}

// Disks: a config that gives a machine a disk needs a compute with disks,
// and a compute without them refuses it by name, before it is asked to plan
// anything. A config that asks for no disk is created there.
func TestLacksDisks(t *testing.T) {
	ctx := context.Background()
	f := newFakeCompute("treasury")
	// A compute without disks does not install to one either.
	r, out := newRunner(t, containers(f), treasury())
	err := r.Create(ctx)
	lacks(t, "create", err, infra.CapDisks, "controlPlane.diskGiB")
	if err == nil || !strings.Contains(err.Error(), "pools[0].diskGiB needs disks, which the fake lacks") {
		t.Errorf("create: err = %v, want the pool's disk refused too", err)
	}
	if f.specs != nil || len(f.log) != 0 {
		t.Errorf("compute was asked for %v, changed %v", f.specs, f.log)
	}
	// resize and gen read the same config, and refuse it the same way.
	lacks(t, "resize", r.Resize(ctx, ResizeOptions{}), infra.CapDisks, "controlPlane.diskGiB")
	l := newLab(t, labConfig(microvm))
	l.o.Installer = ""
	l.r.Compute = containers(l.f)
	lacks(t, "gen", l.r.Gen(ctx, l.o), infra.CapDisks, "controlPlane.diskGiB")
	if len(l.kc.calls) != 0 {
		t.Errorf("gen ran %v", l.kc.calls)
	}

	// Without a disk in the config, the machines are made, with no option.
	diskless := treasury()
	diskless.ControlPlane.DiskGiB, diskless.Pools[0].DiskGiB = 0, 0
	r.Config = diskless
	if err := r.Create(ctx); err != nil {
		t.Fatalf("Create: %v\n%s", err, out)
	}
	for _, s := range f.specs {
		if len(s.Options) != 0 {
			t.Errorf("spec %s: options %v", s.Name, s.Options)
		}
	}
	if len(f.log) != 4 {
		t.Errorf("created %v", f.log)
	}
}

// An installable image: machines that install Talos to their disk must be
// given one, and an installer image is refused, naming the capability, by a
// compute whose machines run from their image.
func TestLacksInstallableImage(t *testing.T) {
	ctx := context.Background()
	// A machine that installs needs a disk to install to.
	diskless := treasury()
	diskless.Pools[0].DiskGiB = 0
	f := newFakeCompute("treasury")
	r, _ := newRunner(t, f, diskless)
	if err := r.Create(ctx); err == nil || !strings.Contains(err.Error(), "pools[0].diskGiB 0: a machine of the fake installs Talos to its disk, which needs at least 10") {
		t.Errorf("create without a disk: %v", err)
	}
	if f.specs != nil {
		t.Errorf("compute was asked for %v", f.specs)
	}

	// An installer image, as INSTALLER gives gen, on machines that run
	// from their image.
	l := newLab(t, labConfig(microvm))
	l.f.kind = infra.ImageContainer
	l.r.Compute = withoutInstall(l.f)
	lacks(t, "gen", l.r.Gen(ctx, l.o), infra.CapInstallableImage, "INSTALLER")
	if l.read("secrets.yaml") != "" || l.read("nodes.json") != "" {
		t.Error("gen refused after writing")
	}
	for _, c := range l.kc.calls {
		if !strings.HasPrefix(c, "talosctl version --client") {
			t.Errorf("gen ran %s", c)
		}
	}
}

// Resize with a power cycle: resize, and restart in mode power-cycle, need it
// and are refused by name without it, before compute is asked anything.
// Restart in mode reboot, list and create do not need it.
func TestLacksResize(t *testing.T) {
	ctx := context.Background()
	r, out, f, kc := restartFixture(t)
	r.Compute = withoutResize(f)
	f.checkErr = errors.New("Check was called")

	lacks(t, "resize", r.Resize(ctx, ResizeOptions{}), infra.CapResize, "resize")
	lacks(t, "restart -mode power-cycle", r.Restart(ctx, restartOpts(kc, ModePowerCycle)), infra.CapResize, "restart -mode power-cycle")
	if len(kc.log) != 0 || len(f.log) != 0 {
		t.Errorf("ran %v, changed %v", kc.log, f.log)
	}

	// A reboot is Talos's own, and goes ahead.
	f.checkErr = nil
	if err := r.Restart(ctx, restartOpts(kc, ModeReboot)); err != nil {
		t.Fatalf("restart -mode reboot: %v\n%s", err, out)
	}
	// create says an existing machine is not at the config's size, and that
	// this compute cannot resize it, and reads no pending size.
	f = newFakeCompute("treasury")
	r, out = newRunner(t, withoutResize(f), treasury())
	if err := r.Create(ctx); err != nil {
		t.Fatalf("Create: %v\n%s", err, out)
	}
	r.Config.Pools[0].MemoryMiB = 32768
	f.sizingErr["treasury-general-1"] = errors.New("Sizing was called")
	var warnings strings.Builder
	r.Err = &warnings
	out.Reset()
	if err := r.Create(ctx); err != nil {
		t.Fatalf("Create: %v\n%s", err, out)
	}
	if want := "runs with 4 cores and 16384 MiB, the config asks for 4 and 32768, and the fake lacks resize with a power cycle\n"; strings.Count(out.String(), want) != 3 || warnings.Len() != 0 {
		t.Errorf("create:\n%s%s", out, warnings.String())
	}
}

// Published ports: a config that publishes a machine's port needs a compute
// that can, and one that cannot refuses it by name. One that can is handed
// the ports, with the defaults filled in.
func TestLacksPublishedPorts(t *testing.T) {
	ctx := context.Background()
	cfg := treasury()
	cfg.ControlPlane.PublishedPorts = []PublishedPort{{HostPort: 6443, Port: 6443}, {HostAddress: "198.51.100.10", HostPort: 5000, Port: 50000, Protocol: "udp"}}
	if err := cfg.Validate(check); err != nil {
		t.Fatal(err)
	}
	f := newFakeCompute("treasury")
	r, out := newRunner(t, withoutPorts(f), cfg)
	lacks(t, "create", r.Create(ctx), infra.CapPublishedPorts, "controlPlane.publishedPorts")
	if f.specs != nil || len(f.log) != 0 {
		t.Errorf("compute was asked for %v, changed %v", f.specs, f.log)
	}

	r.Compute = f
	if err := r.Create(ctx); err != nil {
		t.Fatalf("Create: %v\n%s", err, out)
	}
	want := fakePorts{
		{HostAddress: netip.MustParseAddr("127.0.0.1"), HostPort: 6443, Port: 6443, Protocol: "tcp"},
		{HostAddress: netip.MustParseAddr("198.51.100.10"), HostPort: 5000, Port: 50000, Protocol: "udp"},
	}
	cp := f.specs[0]
	if ports, ok := cp.Options[1].(fakePorts); len(cp.Options) != 2 || !ok || !slices.Equal(ports, want) {
		t.Errorf("control plane options = %v, want a disk and %v", cp.Options, want)
	}
	for _, s := range f.specs[1:] {
		if len(s.Options) != 1 {
			t.Errorf("spec %s: options %v, want a disk alone", s.Name, s.Options)
		}
	}
}

// A group's published ports are checked with the config: a host port goes to
// one machine.
func TestPublishedPortsValidate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ports []PublishedPort
		want  string
	}{
		{"a worker pool of three", []PublishedPort{{HostPort: 443, Port: 443}}, "pools[0].publishedPorts: a host port goes to one machine, and count is 3"},
	} {
		c := treasury()
		c.Pools[0].PublishedPorts = tc.ports
		if err := c.Validate(check); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	for _, tc := range []struct {
		name string
		port PublishedPort
		want string
	}{
		{"host address", PublishedPort{HostAddress: "localhost", HostPort: 443, Port: 443}, `controlPlane.publishedPorts[1]: hostAddress "localhost": want an IP address`},
		{"protocol", PublishedPort{HostPort: 443, Port: 443, Protocol: "sctp"}, `controlPlane.publishedPorts[1]: protocol "sctp": want tcp or udp`},
		{"host port", PublishedPort{Port: 443}, "controlPlane.publishedPorts[1]: hostPort 0: want a port from 1 to 65535"},
		{"port", PublishedPort{HostPort: 443, Port: 70000}, "controlPlane.publishedPorts[1]: port 70000: want a port from 1 to 65535"},
		{"twice", PublishedPort{HostAddress: "127.0.0.1", HostPort: 6443, Port: 8443, Protocol: "tcp"}, "controlPlane.publishedPorts[1]: tcp 127.0.0.1:6443 is published twice"},
	} {
		c := treasury()
		c.ControlPlane.PublishedPorts = []PublishedPort{{HostPort: 6443, Port: 6443}, tc.port}
		if err := c.Validate(check); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}

// A compute whose machines are containers is given Talos's container image,
// and Image Factory, which builds ISOs, is not asked for anything. A kind
// talosvm has no image of is refused.
func TestCreateContainerImage(t *testing.T) {
	ctx := context.Background()
	cfg := treasury()
	cfg.ControlPlane.DiskGiB, cfg.Pools[0].DiskGiB = 0, 0
	f := newFakeCompute("treasury")
	r, out := newRunner(t, containers(f), cfg)
	// Image Factory is not there to be asked.
	r.Factory = Factory{BaseURL: "http://127.0.0.1:1"}
	if err := r.Create(ctx); err != nil {
		t.Fatalf("Create: %v\n%s", err, out)
	}
	if want := "image ghcr.io/siderolabs/talos:v1.14.4\n"; out.String() != want {
		t.Errorf("output =\n%s\nwant\n%s", out, want)
	}
	for _, s := range f.specs {
		if s.Image != (infra.Image{Kind: infra.ImageContainer, Name: "ghcr.io/siderolabs/talos:v1.14.4"}) ||
			s.Description != "Created by talosvm (go.holos.run/distro/providers/talos/cmd/talosvm) for cluster treasury.\nTalos v1.14.4." {
			t.Errorf("spec %s: image %+v, description %q", s.Name, s.Image, s.Description)
		}
	}
	if want := "create treasury-cp-1 with ghcr.io/siderolabs/talos:v1.14.4 on pve-a"; len(f.log) != 4 || f.log[0] != want {
		t.Errorf("log = %v", f.log)
	}

	f = newFakeCompute("treasury")
	f.kind = "disk image"
	r, _ = newRunner(t, f, treasury())
	if err := r.Create(ctx); err == nil || !strings.Contains(err.Error(), "the fake starts its machines from a disk image, and talosvm has no Talos image of that kind") {
		t.Errorf("create with an unknown image kind: %v", err)
	}
}

// notDry is the fake as a compute that cannot say whether it is made for a
// dry run.
type notDry struct {
	infra.Compute
	infra.Disks
	infra.InstallableImage
	infra.PowerCycleResizer
}

// A dry run never reaches a compute that is not made for one too. The
// command line sets both together; should it not, create, resize and restart
// refuse before they ask compute, kubectl or talosctl anything, so a dry run
// cannot send a power cycle, a resize or a create.
func TestDryRunNeedsADryCompute(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		compute func(f *fakeCompute) infra.Compute
	}{
		{"its dry run is not set", func(f *fakeCompute) infra.Compute { return f }},
		{"it has no dry run", func(f *fakeCompute) infra.Compute { return notDry{f, f, f, f} }},
	} {
		r, out, f, kc := restartFixture(t)
		// The VMs are at an old size, so a resize has something to send.
		r.Config.Pools[0].MemoryMiB = 32768
		r.Compute, r.DryRun = tc.compute(f), true
		f.checkErr = errors.New("Check was called")
		for step, run := range map[string]func() error{
			"create":                    func() error { return r.Create(ctx) },
			"resize":                    func() error { return r.Resize(ctx, ResizeOptions{}) },
			"restart -mode power-cycle": func() error { return r.Restart(ctx, restartOpts(kc, ModePowerCycle)) },
			"restart -mode reboot":      func() error { return r.Restart(ctx, restartOpts(kc, ModeReboot)) },
		} {
			err := run()
			if err == nil || !strings.Contains(err.Error(), "dry run: the fake is not made for a dry run and would send its calls; nothing was asked of it") {
				t.Errorf("%s, %s: err = %v", tc.name, step, err)
			}
		}
		if len(f.log) != 0 || f.specs != nil || len(kc.log) != 0 || out.Len() != 0 {
			t.Errorf("%s: compute did %v, was asked for %v, tools ran %v, output %q", tc.name, f.log, f.specs, kc.log, out)
		}

		// The step of a power cycle checks again, on its own.
		x := &restarter{r: r, o: restartOpts(kc, ModePowerCycle), cycler: f}
		steps := x.steps(&restartNode{vm: *f.find("treasury-general-1"), role: RoleWorker, address: "192.0.2.51"})
		if steps[1].dry == nil || steps[1].dry(ctx) == nil || len(f.log) != 0 {
			t.Errorf("%s: the power-cycle step in a dry run did %v", tc.name, f.log)
		}
		for i, s := range steps {
			if (s.dry != nil) != (i == 1) {
				t.Errorf("%s: step %d (%s) runs in a dry run", tc.name, i+1, s.what)
			}
		}
	}

	// With both set, the power cycles are logged and none is made.
	r, _, f, kc := restartFixture(t)
	r.DryRun, f.dryRun = true, true
	if err := r.Restart(ctx, restartOpts(kc, ModePowerCycle)); err != nil {
		t.Fatal(err)
	}
	for _, l := range f.log {
		if !strings.HasPrefix(l, "would power-cycle ") {
			t.Errorf("a dry run did %s", l)
		}
	}
}
