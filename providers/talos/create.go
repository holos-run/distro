package talos

import (
	"context"
	"errors"
	"fmt"
	"io"

	"go.holos.run/distro/providers/infra"
)

// Runner carries what the subcommands share. It reaches the machines only
// through Compute: its core, and each optional capability asserted where a
// command or the config needs it.
type Runner struct {
	Compute infra.Compute
	Factory Factory
	Config  Config
	Out     io.Writer
	// Err, when set, takes warnings that must stay out of Out.
	Err io.Writer
	// DryRun makes restart print every node's steps and take none. Compute
	// has a dry run of its own for the calls it makes, which the command
	// line sets with this one; create, resize and restart refuse, before
	// they ask compute anything, when this is set and compute's is not
	// (checkDryRun).
	DryRun bool
}

func (r *Runner) logf(format string, a ...any) {
	fmt.Fprintf(r.Out, format+"\n", a...)
}

func (r *Runner) warnf(format string, a ...any) {
	if r.Err != nil {
		fmt.Fprintf(r.Err, "talosvm: warning: "+format+"\n", a...)
	}
}

// checkDryRun refuses a dry run on a compute that is not made for one too.
// A dry run of create, resize and restart still calls compute, which logs the
// calls it would make and makes none; a compute that cannot say it is in a
// dry run, or says it is not, would make them, so it is not called at all.
// It runs before anything else does.
func (r *Runner) checkDryRun() error {
	if !r.DryRun {
		return nil
	}
	if d, ok := r.Compute.(infra.DryRunner); ok && d.InDryRun() {
		return nil
	}
	return fmt.Errorf("dry run: %s is not made for a dry run and would send its calls; nothing was asked of it", r.Compute)
}

// group is the control plane or a pool, as the config's capability checks
// and its placements see it.
type group struct {
	where string
	count int
	Size
	ports []PublishedPort
	zones []string
}

// groups is the control plane and each pool, in Specs order.
func (c Config) groups() []group {
	out := []group{{where: "controlPlane", count: c.ControlPlane.Count, Size: c.ControlPlane.Size, ports: c.ControlPlane.PublishedPorts, zones: c.ControlPlane.Zones}}
	for i, p := range c.Pools {
		out = append(out, group{where: fmt.Sprintf("pools[%d]", i), count: p.Count, Size: p.Size, ports: p.PublishedPorts, zones: p.Zones})
	}
	return out
}

// Placements is the zones of the control plane and of every pool that names
// any, a pool with a count of zero included: compute checks them all, so a
// pool pinned to zones compute cannot use is refused before it has a
// machine.
func (c Config) Placements() []infra.Placement {
	var out []infra.Placement
	for _, g := range c.groups() {
		if len(g.zones) > 0 {
			out = append(out, infra.Placement{For: g.where + ".nodes", Zones: g.zones})
		}
	}
	return out
}

// options asks compute for what the config needs beyond the contract's core,
// and returns each machine's options, in Specs order. It is where a config
// that needs a capability compute lacks is refused, naming the capability:
// a diskGiB needs disks, and publishedPorts need published ports. A machine
// that installs Talos to its disk must be given one. It reads nothing, and
// the config must be valid.
func (r *Runner) options() ([][]infra.Option, error) {
	var out [][]infra.Option
	var errs []error
	_, installs := r.Compute.(infra.InstallableImage)
	for _, g := range r.Config.groups() {
		var opts []infra.Option
		switch {
		case g.DiskGiB > 0:
			d, err := infra.Need[infra.Disks](r.Compute, infra.CapDisks, g.where+".diskGiB")
			if err != nil {
				errs = append(errs, err)
				break
			}
			opts = append(opts, d.WithDisks([]infra.Disk{{SizeGiB: g.DiskGiB}}))
		case installs:
			errs = append(errs, fmt.Errorf("%s.diskGiB 0: a machine of %s installs Talos to its disk, which needs at least 10", g.where, r.Compute))
		}
		if len(g.ports) > 0 {
			p, err := infra.Need[infra.PublishedPorts](r.Compute, infra.CapPublishedPorts, g.where+".publishedPorts")
			if err != nil {
				errs = append(errs, err)
			} else {
				var ports []infra.PublishedPort
				for _, port := range g.ports {
					q, err := port.infra()
					if err != nil {
						errs = append(errs, fmt.Errorf("%s.publishedPorts: %w", g.where, err))
						continue
					}
					ports = append(ports, q)
				}
				opts = append(opts, p.WithPublishedPorts(ports))
			}
		}
		for range g.count {
			out = append(out, opts)
		}
	}
	return out, errors.Join(errs...)
}

// Create makes every machine the config asks for that does not exist yet,
// and starts the cluster's existing machines that are stopped. It validates
// the config, asks compute for the capabilities the config needs, names the
// image of the kind compute's machines start from, and has compute plan the
// machines, which checks every address, gives each new machine its placement,
// checks the placement of every group, one with no machines included, and
// refuses any conflict before anything changes. It then has compute
// create them. How a machine learns its address is compute's business; it
// comes up in Talos maintenance mode, where gen and apply find it.
func (r *Runner) Create(ctx context.Context) error {
	c := r.Config
	if err := r.checkDryRun(); err != nil {
		return err
	}
	if err := c.Validate(r.Compute.CheckAddress); err != nil {
		return err
	}
	specs, err := c.Specs()
	if err != nil {
		return err
	}
	options, err := r.options()
	if err != nil {
		return err
	}
	// The image goes into every spec, so it is settled before the plan,
	// and printed after the machines that exist, as it always was.
	var image infra.Image
	var notes []string
	description := fmt.Sprintf("Created by talosvm (go.holos.run/distro/providers/talos/cmd/talosvm) for cluster %s.\nTalos %s", c.Cluster, c.TalosVersion)
	switch kind := r.Compute.ImageKind(); kind {
	case infra.ImageBootISO:
		// An ISO comes from Image Factory, which builds it for a
		// schematic.
		id, err := r.Factory.SchematicID(ctx)
		if err != nil {
			return err
		}
		img := Image{FactoryURL: r.Factory.BaseURL, SchematicID: id, TalosVersion: c.TalosVersion}
		image = img.Boot()
		description += fmt.Sprintf(", schematic %s.", id)
		notes = append(notes, "schematic "+id)
		if _, ok := r.Compute.(infra.InstallableImage); ok {
			notes = append(notes, "installer "+img.Installer())
		}
	case infra.ImageContainer:
		image = ContainerImage(c.TalosVersion)
		description += "."
		notes = append(notes, "image "+image.Name)
	default:
		return fmt.Errorf("%s starts its machines from a %s, and talosvm has no Talos image of that kind", r.Compute, kind)
	}
	for i := range specs {
		specs[i].Image = image
		specs[i].Description = description
		specs[i].Options = options[i]
	}
	plan, err := r.Compute.Plan(ctx, c.Cluster, specs, c.Placements())
	if err != nil {
		return err
	}
	for i, m := range plan.Machines() {
		if m.ID.Value == "" {
			continue
		}
		r.logf("exists   %-24s %s on %s", m.Name, m.ID, m.Zone)
		r.sizeHint(ctx, m, specs[i].Size)
	}
	for _, n := range notes {
		r.logf("%s", n)
	}
	return r.Compute.Create(ctx, plan)
}

// sizeHint points at what brings an existing machine to the config's size,
// since create never resizes one. Compute reports the size the machine runs
// with; only when that differs is its Sizing, the machine's own
// configuration, read, from a compute that can resize. A pending size equal
// to the config's needs only a power cycle; any other needs resize. A Sizing
// that could not be read is no reason to stop create, so the hint then
// assumes nothing is pending.
func (r *Runner) sizeHint(ctx context.Context, m infra.Machine, want infra.Size) {
	cores, mem := m.Size.Cores, m.Size.MemoryMiB
	if cores == want.Cores && mem == want.MemoryMiB {
		return
	}
	resizer, ok := r.Compute.(infra.PowerCycleResizer)
	if !ok {
		r.logf("         runs with %d cores and %d MiB, the config asks for %d and %d, and %s lacks %s",
			cores, mem, want.Cores, want.MemoryMiB, r.Compute, infra.CapResize)
		return
	}
	// The size compute's inventory reports can lag a power cycle by a few
	// seconds, so the machine's own configuration decides whether the
	// config's size is already set.
	g, err := resizer.Sizing(ctx, r.Config.Cluster, m)
	if err != nil {
		r.warnf("reading the pending size of %s: %v", m.Name, err)
	}
	pending := err == nil && g.Pending() && g.Next == want
	switch {
	case err == nil && !g.Pending() && g.Now == want:
		return
	case pending && m.Status == "running":
		r.logf("         runs with %d cores and %d MiB; the config's %d and %d are pending until a power cycle: talosvm restart -cluster %s -mode power-cycle -nodes %s",
			cores, mem, want.Cores, want.MemoryMiB, r.Config.Cluster, m.Name)
	case pending:
		r.logf("         has %d cores and %d MiB; the config's %d and %d are pending until it starts",
			cores, mem, want.Cores, want.MemoryMiB)
	default:
		r.logf("         runs with %d cores and %d MiB, the config asks for %d and %d: talosvm resize -cluster %s sets it",
			cores, mem, want.Cores, want.MemoryMiB, r.Config.Cluster)
	}
}
