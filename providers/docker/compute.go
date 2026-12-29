package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/internal/dockerapi"
)

// Compute is the infra.Compute of one machine's Docker. A machine of the
// contract is a privileged Talos container here, and a group is a Docker
// network and the containers and volumes labelled with it.
type Compute struct {
	c      *dockerapi.Client
	Config Config
	Out    io.Writer
	// Err, when set, takes warnings.
	Err io.Writer
	// DryRun makes Create and Destroy print the calls they would send and
	// send none of them. Everything before that, reading Docker and the
	// host, still happens.
	DryRun bool
	// Listeners and Routes read the host's bound sockets and routes. Nil
	// means HostListeners and HostRoutes; tests set their own.
	Listeners func() ([]Listener, error)
	Routes    func() ([]Route, error)
}

// The contract's core, and the capabilities a container has. Disks, an
// installable image and resize with a power cycle are not among them.
var (
	_ infra.Compute        = (*Compute)(nil)
	_ infra.PublishedPorts = (*Compute)(nil)
	_ infra.SharedKernel   = (*Compute)(nil)
	_ infra.DryRunner      = (*Compute)(nil)
)

// New returns a Compute for the Docker daemon at the socket.
func New(socket string) *Compute {
	return &Compute{c: dockerapi.New(socket), Out: io.Discard}
}

// NewHTTP returns a Compute for the Docker Engine API at baseURL, through
// hc. It is for tests, which serve a fake API over TCP.
func NewHTTP(baseURL string, hc *http.Client) *Compute {
	return &Compute{c: dockerapi.NewHTTP(baseURL, hc), Out: io.Discard}
}

// InDryRun reports DryRun.
func (c *Compute) InDryRun() bool { return c.DryRun }

// String names the provider in the Kubernetes layer's messages.
func (c *Compute) String() string { return "Docker" }

func (c *Compute) logf(format string, a ...any) {
	fmt.Fprintf(c.Out, format+"\n", a...)
}

// Labels the provider records on what it makes. A container, a volume and a
// network are the group's when they carry labelManaged and the group's
// labelGroup; nothing else is ever stopped, changed or removed.
const (
	labelManaged     = "run.holos.distro.managed"
	labelGroup       = "run.holos.distro.group"
	labelMachine     = "run.holos.distro.machine"
	labelDescription = "run.holos.distro.description"
	// labelPrefix carries a spec's labels, one Docker label each.
	labelPrefix = "run.holos.distro.label."
)

// region is what the provider reports as every machine's region. A zone is
// the Docker host, by the name its daemon gives.
const region = "docker"

// owned reports whether labels mark something as the group's.
func owned(labels map[string]string, group string) bool {
	return labels[labelManaged] == "true" && labels[labelGroup] == group
}

// ownership is the labels that mark something as the group's.
func ownership(group string) map[string]string {
	return map[string]string{labelManaged: "true", labelGroup: group}
}

// ownedFilter is the filters query that lists what is the group's.
func ownedFilter(group string) url.Values {
	f, _ := json.Marshal(map[string][]string{"label": {labelManaged + "=true", labelGroup + "=" + group}})
	return url.Values{"filters": {string(f)}}
}

// label is a lowercase DNS label, which group and machine names must be: they
// name containers, volumes and networks.
var label = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// labelKey is the form infra.Label keys take.
var labelKey = regexp.MustCompile(`^[a-z0-9]+$`)

// Check fails unless Docker can run Talos containers: the daemon answers, on
// Linux, rootful, with cgroup v2. It runs before Plan and Destroy read
// anything else.
func (c *Compute) Check(ctx context.Context) error {
	in, err := c.info(ctx)
	if err != nil {
		return err
	}
	return checkInfo(in)
}

func (c *Compute) info(ctx context.Context) (info, error) {
	var in info
	if err := c.c.Do(ctx, http.MethodGet, "/info", nil, nil, &in); err != nil {
		return in, fmt.Errorf("cannot reach Docker (is it running, and may this user use its socket?): %w", err)
	}
	return in, nil
}

// minServerMajor is the oldest Docker release the provider runs on. Before
// Docker 28 a port published on 127.0.0.1 was still reachable from a
// neighbour on the LAN that routes the bridge's subnet to the host, so the
// cluster's gateway would not stay on the host alone.
const minServerMajor = 28

func checkInfo(in info) error {
	var errs []error
	if in.OSType != "linux" {
		errs = append(errs, fmt.Errorf("Docker runs %q containers, want linux", in.OSType))
	}
	if strings.Contains(in.OperatingSystem, "Docker Desktop") {
		errs = append(errs, errors.New("Docker is Docker Desktop, whose containers run in a VM of their own: the host cannot reach their addresses, and the provider would check the routes, ports and kernel of the wrong machine; use Docker Engine on Linux"))
	}
	if major, err := strconv.Atoi(strings.SplitN(in.ServerVersion, ".", 2)[0]); err != nil || major < minServerMajor {
		errs = append(errs, fmt.Errorf("Docker is version %q, want %d or later: before Docker 28, a port published on 127.0.0.1 is reachable from the LAN by a neighbour that routes the bridge's subnet to this host", in.ServerVersion, minServerMajor))
	}
	if in.securityOption("rootless") {
		errs = append(errs, errors.New("Docker is rootless: a Talos container is privileged, loads kernel modules and sets the host's kernel parameters, which needs rootful Docker"))
	}
	if in.CgroupVersion != "2" {
		errs = append(errs, fmt.Errorf("Docker uses cgroup v%s, want v2: Talos and the kubelet in a container need the unified hierarchy", in.CgroupVersion))
	}
	return errors.Join(errs...)
}

// Host reads the kernel release and memory the daemon reports, which are
// the host's: a container runs on the host's kernel and sees its memory.
func (c *Compute) Host(ctx context.Context) (infra.Host, error) {
	in, err := c.info(ctx)
	if err != nil {
		return infra.Host{}, err
	}
	return infra.Host{KernelRelease: in.KernelVersion, MemoryMiB: int(in.MemTotal >> 20)}, nil
}

// CheckAddress refuses an address a container may not have on the group's
// network.
func (c *Compute) CheckAddress(a netip.Addr) error {
	p, err := c.Config.prefix()
	if err != nil {
		return err
	}
	return CheckAddress(p, a)
}

// ImageKind is a container image: the Talos container image, which the
// provider runs as each machine.
func (c *Compute) ImageKind() infra.ImageKind { return infra.ImageContainer }

// portsOption is the option WithPublishedPorts makes.
type portsOption []infra.PublishedPort

func (portsOption) Capability() infra.Capability { return infra.CapPublishedPorts }

// WithPublishedPorts asks for a container with these ports published on the
// host. Each must be bound to a loopback address, which Plan checks.
func (c *Compute) WithPublishedPorts(ports []infra.PublishedPort) infra.Option {
	return portsOption(slices.Clone(ports))
}

// specPorts returns the ports a spec's options ask for, and refuses an
// option that is not this provider's.
func specPorts(s infra.MachineSpec) ([]infra.PublishedPort, error) {
	var ports []infra.PublishedPort
	for _, o := range s.Options {
		p, ok := o.(portsOption)
		if !ok {
			return nil, fmt.Errorf("container %s: an option for %s, which Docker lacks or did not make (%T)", s.Name, o.Capability(), o)
		}
		ports = append(ports, p...)
	}
	return ports, nil
}

// portKey is how Docker names a container port, such as 30443/tcp.
func portKey(p infra.PublishedPort) string { return fmt.Sprintf("%d/%s", p.Port, p.Protocol) }

// volumes are the paths of a Talos container that hold its state, each on a
// named volume of its own: the EPHEMERAL partition, the STATE partition and
// /opt, Talos v1.14's one overlay. They are the paths Talos's own Docker
// provisioner gives volumes (pkg/provision/providers/docker/node.go,
// constants.EphemeralMountPoint, StateMountPoint and Overlays). Named, not
// anonymous, so a container removed and made again, or Docker restarted,
// finds the node's state where it was.
var volumes = []struct{ suffix, target string }{
	{"var", "/var"},
	{"state", "/system/state"},
	{"opt", "/opt"},
}

// tmpfs are the paths a Talos container keeps in memory, as Talos's own
// provisioner does.
var tmpfs = []string{"/run", "/system", "/tmp"}

// volumeName is the name of a machine's volume.
func volumeName(machine, suffix string) string { return machine + "-" + suffix }

// stopTimeout is how long, in seconds, a container has to shut down when it
// is stopped, before Docker kills it: machined's shutdown sequence, as
// Talos's provisioner gives it.
const stopTimeout = 30

// containerBody is the create call of a new container: privileged, its root
// file system read-only, its state on named volumes and its run directories
// on tmpfs, set up as Talos's own Docker provisioner sets its nodes up,
// without a config, so Talos waits in maintenance mode. Its size is a CPU and
// a memory limit, and swap is off: MemorySwap equal to Memory gives it none.
// On a daemon that remaps user namespaces (userns-remap), usernsHost runs the
// container in the host's user namespace, as a privileged Talos node must be.
func containerBody(group string, s infra.MachineSpec, ports []infra.PublishedPort, usernsHost bool) containerCreate {
	labels := ownership(group)
	labels[labelMachine] = s.Name
	if s.Description != "" {
		labels[labelDescription] = s.Description
	}
	for _, l := range s.Labels {
		labels[labelPrefix+l.Key] = l.Value
	}
	body := containerCreate{
		Hostname:    s.Name,
		Image:       s.Image.Name,
		Env:         []string{"PLATFORM=container", fmt.Sprintf("TALOSSKU=%dCPU-%dRAM", s.Cores, s.MemoryMiB)},
		Labels:      labels,
		StopTimeout: stopTimeout,
		HostConfig: hostConfig{
			Privileged:     true,
			SecurityOpt:    []string{"seccomp=unconfined"},
			NanoCpus:       int64(s.Cores) * 1_000_000_000,
			Memory:         int64(s.MemoryMiB) << 20,
			MemorySwap:     int64(s.MemoryMiB) << 20,
			ReadonlyRootfs: true,
			CgroupnsMode:   "private",
			Sysctls:        map[string]string{"net.ipv6.conf.all.disable_ipv6": "0"},
		},
		NetworkingConfig: networkingConfig{EndpointsConfig: map[string]endpointSettings{}},
	}
	if usernsHost {
		body.HostConfig.UsernsMode = "host"
	}
	for _, t := range tmpfs {
		body.HostConfig.Mounts = append(body.HostConfig.Mounts, mount{Type: "tmpfs", Target: t})
	}
	for _, v := range volumes {
		body.HostConfig.Mounts = append(body.HostConfig.Mounts, mount{Type: "volume", Source: volumeName(s.Name, v.suffix), Target: v.target})
	}
	if len(ports) > 0 {
		body.ExposedPorts = map[string]struct{}{}
		body.HostConfig.PortBindings = map[string][]portBinding{}
		for _, p := range ports {
			k := portKey(p)
			body.ExposedPorts[k] = struct{}{}
			body.HostConfig.PortBindings[k] = append(body.HostConfig.PortBindings[k], portBinding{HostIP: p.HostAddress.String(), HostPort: strconv.Itoa(p.HostPort)})
		}
	}
	var ep endpointSettings
	ep.IPAMConfig.IPv4Address = s.Address.String()
	body.NetworkingConfig.EndpointsConfig[s.Network] = ep
	return body
}

// checkSpecs checks what can be checked of the specs without Docker.
func (c *Compute) checkSpecs(group string, specs []infra.MachineSpec, placements []infra.Placement) error {
	if group == "" || !label.MatchString(group) {
		return fmt.Errorf("group %q: want a lowercase DNS label", group)
	}
	subnet, err := c.Config.prefix()
	if err != nil {
		return err
	}
	var errs []error
	for _, p := range placements {
		if len(p.Zones) > 0 {
			errs = append(errs, fmt.Errorf("%s: Docker runs every machine on one host and has no zones to place them in", p.For))
		}
	}
	names := map[string]bool{}
	addrs := map[netip.Addr]string{}
	ports := map[string]string{}
	network := ""
	for _, s := range specs {
		switch {
		case !label.MatchString(s.Name) || len(s.Name) > 63:
			errs = append(errs, fmt.Errorf("container %q: want a lowercase DNS label", s.Name))
		case names[s.Name]:
			errs = append(errs, fmt.Errorf("container %s is asked for twice", s.Name))
		}
		names[s.Name] = true
		if s.Image.Kind != infra.ImageContainer || s.Image.Name == "" {
			errs = append(errs, fmt.Errorf("container %s: image %q is a %s, want a %s", s.Name, s.Image.Name, s.Image.Kind, infra.ImageContainer))
		}
		if len(s.Zones) > 0 {
			errs = append(errs, fmt.Errorf("container %s: Docker runs every machine on one host and has no zones to place it in", s.Name))
		}
		if s.Cores < 1 || s.MemoryMiB < 1 {
			errs = append(errs, fmt.Errorf("container %s: %d cores and %d MiB: want at least one of each", s.Name, s.Cores, s.MemoryMiB))
		}
		switch {
		case s.Network == "" || !label.MatchString(s.Network):
			errs = append(errs, fmt.Errorf("container %s: network %q: want a lowercase DNS label", s.Name, s.Network))
		case network == "":
			network = s.Network
		case s.Network != network:
			errs = append(errs, fmt.Errorf("container %s: network %s: a group's machines share one network, %s", s.Name, s.Network, network))
		}
		if err := CheckAddress(subnet, s.Address); err != nil {
			errs = append(errs, fmt.Errorf("container %s: %w", s.Name, err))
		} else if other, dup := addrs[s.Address]; dup {
			errs = append(errs, fmt.Errorf("container %s: address %s is also %s's", s.Name, s.Address, other))
		}
		addrs[s.Address] = s.Name
		for _, l := range s.Labels {
			if !labelKey.MatchString(l.Key) {
				errs = append(errs, fmt.Errorf("container %s: label key %q: want lowercase letters and digits", s.Name, l.Key))
			}
		}
		ps, err := specPorts(s)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, p := range ps {
			key := fmt.Sprintf("%s %d", p.Protocol, p.HostPort)
			switch {
			case !p.HostAddress.IsLoopback():
				errs = append(errs, fmt.Errorf("container %s: port %d is published on %s: Docker publishes ports on a loopback address alone, such as 127.0.0.1, so nothing beyond the host reaches the cluster", s.Name, p.HostPort, p.HostAddress))
			case p.Protocol != "tcp" && p.Protocol != "udp":
				errs = append(errs, fmt.Errorf("container %s: port %d: protocol %q, want tcp or udp", s.Name, p.HostPort, p.Protocol))
			case ports[key] != "":
				errs = append(errs, fmt.Errorf("container %s: host port %s/%d is also published for %s", s.Name, p.Protocol, p.HostPort, ports[key]))
			}
			ports[key] = s.Name
		}
	}
	return errors.Join(errs...)
}

// createPlan is what Plan worked out.
type createPlan struct {
	group    string
	specs    []infra.MachineSpec
	machines []infra.Machine
	// create and start are the specs, by index, of containers to make and
	// of stopped ones to start.
	create, start []int
	ports         [][]infra.PublishedPort
	// network is the network to make, or "" when it exists.
	network string
	subnet  netip.Prefix
	// volumes are the volumes to make, each with its machine; one that
	// exists, the group's, is kept with what it holds.
	volumes []machineVolume
	// pull is the images to pull, which are not on the host.
	pull []string
	// usernsHost is set when the daemon remaps user namespaces, and a
	// container must opt out of it to be privileged as the host's root.
	usernsHost bool
}

func (p *createPlan) Machines() []infra.Machine { return slices.Clone(p.machines) }

// machineVolume is one volume of a machine.
type machineVolume struct{ name, machine string }

// Plan reads Docker and the host and works out what Create does with specs.
// It checks everything it can before anything changes: the specs, the
// daemon (Check), that no container, volume or network of another owner has
// a name it needs, that the group's network has the configured subnet or,
// when it does not exist yet, that no Docker network and no route of the
// host overlaps the subnet, that no other container has an address it
// gives, that no existing container would change address, that the host has
// the memory every spec's limit adds up to, and that no other container and
// no socket of the host holds a port it publishes.
func (c *Compute) Plan(ctx context.Context, group string, specs []infra.MachineSpec, placements []infra.Placement) (infra.Plan, error) {
	if err := c.checkSpecs(group, specs, placements); err != nil {
		return nil, err
	}
	in, err := c.info(ctx)
	if err != nil {
		return nil, err
	}
	if err := checkInfo(in); err != nil {
		return nil, err
	}
	subnet, _ := c.Config.prefix()
	p := &createPlan{group: group, specs: specs, machines: make([]infra.Machine, len(specs)), ports: make([][]infra.PublishedPort, len(specs)), subnet: subnet,
		usernsHost: in.securityOption("userns")}
	if len(specs) == 0 {
		return p, nil
	}
	network := specs[0].Network

	var all []containerSummary
	if err := c.c.Do(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &all); err != nil {
		return nil, err
	}
	byName := map[string]containerSummary{}
	for _, s := range all {
		byName[s.name()] = s
	}

	// The network.
	var errs []error
	var net networkResource
	switch err := c.c.Do(ctx, http.MethodGet, "/networks/"+url.PathEscape(network), nil, nil, &net); {
	case notFound(err):
		p.network = network
		if err := c.subnetFree(ctx, subnet); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case !owned(net.Labels, group) || net.Name != network:
		return nil, fmt.Errorf("Docker network %s is not group %s's: talosvm did not make it, so it is left alone; remove it or name another network", network, group)
	case !networkHas(net, subnet):
		return nil, fmt.Errorf("Docker network %s has the subnet %s, the config asks for %s: destroy the group to make it again", network, networkSubnets(net), subnet)
	default:
		// Docker lists only a network's running containers, so a stopped
		// container of another owner holding an address here is not seen:
		// whichever of it and ours starts second fails to. Beside the
		// provider's machines, the plain registry joins the group's network
		// (providers/plainregistry), at an address no machine has, and a
		// container may be attached to it by hand; either is refused here
		// when it holds a machine's address.
		for _, ep := range net.Containers {
			a, err := netip.ParsePrefix(ep.IPv4Address)
			if err != nil {
				continue
			}
			for _, s := range specs {
				if s.Address == a.Addr() && ep.Name != s.Name {
					errs = append(errs, fmt.Errorf("container %s: address %s is taken by container %s on network %s", s.Name, s.Address, ep.Name, network))
				}
			}
		}
	}

	total := 0
	for i, s := range specs {
		total += s.MemoryMiB
		if in.NCPU > 0 && s.Cores > in.NCPU {
			errs = append(errs, fmt.Errorf("container %s asks for %d CPUs, more than the host's %d: Docker refuses a CPU limit above the host's CPUs; lower cores", s.Name, s.Cores, in.NCPU))
		}
		ports, _ := specPorts(s)
		p.ports[i] = ports
		have, exists := byName[s.Name]
		if exists {
			if !owned(have.Labels, group) {
				errs = append(errs, fmt.Errorf("container %s exists and is not group %s's: talosvm did not make it, so it is left alone", s.Name, group))
				continue
			}
			var ci containerInspect
			if err := c.c.Do(ctx, http.MethodGet, "/containers/"+url.PathEscape(have.ID)+"/json", nil, nil, &ci); err != nil {
				return nil, err
			}
			m := c.report(ci, in.Name, map[string]netip.Prefix{network: subnet})
			if m.Network != network || m.Address != s.Address {
				errs = append(errs, fmt.Errorf("container %s is at %s on network %q, its spec asks for %s on %s: create never moves a container; destroy the group to make it again", s.Name, m.Address, m.Network, s.Address, network))
				continue
			}
			p.machines[i] = m
			if m.Status != "running" {
				p.start = append(p.start, i)
			}
			continue
		}
		p.create = append(p.create, i)
		p.machines[i] = infra.Machine{
			Name: s.Name, Labels: slices.Clone(s.Labels), Region: region, Zone: in.Name,
			Network: network, Address: s.Address, Subnet: subnet,
		}
		for _, v := range volumes {
			name := volumeName(s.Name, v.suffix)
			var vol volume
			switch err := c.c.Do(ctx, http.MethodGet, "/volumes/"+url.PathEscape(name), nil, nil, &vol); {
			case notFound(err):
				p.volumes = append(p.volumes, machineVolume{name, s.Name})
			case err != nil:
				return nil, err
			case !owned(vol.Labels, group) || vol.Labels[labelMachine] != s.Name:
				errs = append(errs, fmt.Errorf("container %s: volume %s exists and is not its: talosvm did not make it for %s, so it is left alone", s.Name, name, s.Name))
			default:
				c.logf("volume   %s kept from an earlier container, with what it holds", name)
			}
		}
		if img := s.Image.Name; !slices.Contains(p.pull, img) {
			switch err := c.c.Do(ctx, http.MethodGet, "/images/"+img+"/json", nil, nil, nil); {
			case notFound(err):
				p.pull = append(p.pull, img)
			case err != nil:
				return nil, err
			}
		}
	}
	if host := int(in.MemTotal >> 20); total > host {
		errs = append(errs, fmt.Errorf("the containers' memory limits add up to %d MiB, more than the host's %d MiB: lower memoryMiB, or run on a machine with more memory", total, host))
	}
	if err := c.portsFree(p, all); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return p, nil
}

// networkHas reports whether the network's one IPAM subnet is subnet.
func networkHas(n networkResource, subnet netip.Prefix) bool {
	return len(n.IPAM.Config) == 1 && n.IPAM.Config[0].Subnet == subnet.String()
}

func networkSubnets(n networkResource) string {
	var out []string
	for _, c := range n.IPAM.Config {
		out = append(out, c.Subnet)
	}
	if len(out) == 0 {
		return "none"
	}
	return strings.Join(out, " ")
}

// subnetFree refuses a subnet that overlaps a Docker network or a route of
// the host, before the group's network is made with it.
func (c *Compute) subnetFree(ctx context.Context, subnet netip.Prefix) error {
	var nets []networkResource
	if err := c.c.Do(ctx, http.MethodGet, "/networks", nil, nil, &nets); err != nil {
		return err
	}
	var errs []error
	for _, n := range nets {
		for _, cfg := range n.IPAM.Config {
			q, err := netip.ParsePrefix(cfg.Subnet)
			if err == nil && q.Overlaps(subnet) {
				errs = append(errs, fmt.Errorf("subnet %s overlaps Docker network %s's %s", subnet, n.Name, q))
			}
		}
	}
	routes := c.Routes
	if routes == nil {
		routes = HostRoutes
	}
	rs, err := routes()
	if err != nil {
		return fmt.Errorf("reading the host's routes to check subnet %s: %w", subnet, err)
	}
	for _, r := range rs {
		if r.Overlaps(subnet) {
			errs = append(errs, fmt.Errorf("subnet %s overlaps the host's route to %s on %s", subnet, r.Prefix, r.Interface))
		}
	}
	if len(errs) > 0 {
		errs = append(errs, fmt.Errorf("pick another subnet for the cluster, or take down what holds it"))
	}
	return errors.Join(errs...)
}

// portsFree refuses a port that a container to make or to start publishes and another
// container publishes, or a socket of the host is bound to.
func (c *Compute) portsFree(p *createPlan, all []containerSummary) error {
	var want []struct {
		machine string
		infra.PublishedPort
	}
	for _, i := range slices.Concat(p.create, p.start) {
		for _, q := range p.ports[i] {
			want = append(want, struct {
				machine string
				infra.PublishedPort
			}{p.specs[i].Name, q})
		}
	}
	if len(want) == 0 {
		return nil
	}
	clash := func(a, b netip.Addr) bool { return a == b || a.IsUnspecified() || b.IsUnspecified() }
	var errs []error
	for _, w := range want {
		for _, s := range all {
			for _, sp := range s.Ports {
				a, err := netip.ParseAddr(sp.IP)
				if err != nil || sp.PublicPort != w.HostPort || sp.Type != w.Protocol {
					continue
				}
				if clash(a.Unmap(), w.HostAddress) {
					errs = append(errs, fmt.Errorf("container %s: host port %s:%d/%s is published by container %s", w.machine, w.HostAddress, w.HostPort, w.Protocol, s.name()))
				}
			}
		}
	}
	listeners := c.Listeners
	if listeners == nil {
		listeners = HostListeners
	}
	ls, err := listeners()
	if err != nil {
		return fmt.Errorf("reading the host's sockets to check its ports: %w", err)
	}
	for _, w := range want {
		for _, l := range ls {
			if l.Protocol == w.Protocol && int(l.Port()) == w.HostPort && clash(l.Addr(), w.HostAddress) {
				errs = append(errs, fmt.Errorf("container %s: host port %s:%d/%s is in use on the host, by a socket bound to %s", w.machine, w.HostAddress, w.HostPort, w.Protocol, l.AddrPort))
				break
			}
		}
	}
	return errors.Join(errs...)
}

// call is one call to the Engine API that changes something.
type call struct {
	What   string
	Method string
	Path   string
	Query  url.Values
	Body   any
	// Stream is set for a call whose answer is a stream of progress
	// messages, an image pull.
	Stream bool
}

// String prints the call in full, as it is sent, with its body as one
// line of JSON.
func (k call) String() string {
	s := k.Method + " /" + APIVersion + k.Path
	if len(k.Query) > 0 {
		s += "?" + k.Query.Encode()
	}
	if k.Body != nil {
		data, _ := json.Marshal(k.Body)
		s += "\n  " + string(data)
	}
	return s
}

// Create carries out a plan Plan made: it makes the group's network if it
// does not exist, pulls the image if it is not on the host, makes each new
// container's volumes and the container, and starts it, and starts the
// group's stopped containers. It prints every call, then sends them in
// order unless this is a dry run. A new container has no config, so Talos
// waits in maintenance mode at its address.
func (c *Compute) Create(ctx context.Context, plan infra.Plan) error {
	p, ok := plan.(*createPlan)
	if !ok {
		return fmt.Errorf("docker: create was given a plan it did not make (%T)", plan)
	}
	var calls []call
	if p.network != "" {
		body := networkCreate{Name: p.network, Driver: "bridge", Labels: ownership(p.group)}
		body.IPAM.Config = []ipamConfig{{Subnet: p.subnet.String(), Gateway: Gateway(p.subnet).String()}}
		calls = append(calls, call{What: "create network " + p.network, Method: http.MethodPost, Path: "/networks/create", Body: body})
	}
	for _, img := range p.pull {
		// A reference by digest, repo@sha256:..., is pulled whole; a tag
		// follows the last colon after the last slash.
		repo, tag := img, "latest"
		if strings.Contains(img, "@") {
			tag = ""
		} else if i := strings.LastIndexByte(img, ':'); i > strings.LastIndexByte(img, '/') {
			repo, tag = img[:i], img[i+1:]
		}
		q := url.Values{"fromImage": {repo}}
		if tag != "" {
			q.Set("tag", tag)
		}
		calls = append(calls, call{What: "pull " + img, Method: http.MethodPost, Path: "/images/create", Query: q, Stream: true})
	}
	for _, v := range p.volumes {
		labels := ownership(p.group)
		labels[labelMachine] = v.machine
		calls = append(calls, call{What: "create volume " + v.name, Method: http.MethodPost, Path: "/volumes/create", Body: volumeCreate{Name: v.name, Labels: labels}})
	}
	for _, i := range p.create {
		s := p.specs[i]
		calls = append(calls,
			call{What: "create container " + s.Name, Method: http.MethodPost, Path: "/containers/create", Query: url.Values{"name": {s.Name}}, Body: containerBody(p.group, s, p.ports[i], p.usernsHost)},
			call{What: "start container " + s.Name, Method: http.MethodPost, Path: "/containers/" + s.Name + "/start"})
	}
	for _, i := range p.start {
		s := p.specs[i]
		calls = append(calls, call{What: "start container " + s.Name, Method: http.MethodPost, Path: "/containers/" + s.Name + "/start"})
	}
	if len(calls) == 0 {
		c.logf("nothing to do")
		return nil
	}
	return c.send(ctx, calls)
}

// send prints every call, then sends them in order unless this is a dry
// run, so a failure halfway leaves a record of what was meant to follow.
func (c *Compute) send(ctx context.Context, calls []call) error {
	for i, k := range calls {
		c.logf("# %d/%d %s", i+1, len(calls), k.What)
		c.logf("%s", k)
	}
	if c.DryRun {
		c.logf("dry run: sent none of these %d calls", len(calls))
		return nil
	}
	for i, k := range calls {
		var err error
		if k.Stream {
			err = c.c.Stream(ctx, k.Method, k.Path, k.Query)
		} else {
			err = c.c.Do(ctx, k.Method, k.Path, k.Query, k.Body, nil)
		}
		if err != nil {
			return fmt.Errorf("call %d/%d, %s: %w", i+1, len(calls), k.What, err)
		}
		c.logf("done %d/%d %s", i+1, len(calls), k.What)
	}
	return nil
}

// report is a container as the contract reports it. subnets are the
// subnets of the networks it may be on, by name.
func (c *Compute) report(ci containerInspect, zone string, subnets map[string]netip.Prefix) infra.Machine {
	m := infra.Machine{
		Name:   strings.TrimPrefix(ci.Name, "/"),
		ID:     infra.ID{Kind: "container", Value: shortID(ci.ID)},
		Region: region, Zone: zone,
		Status: status(ci.State.Status),
		Size:   infra.Size{Cores: int(ci.HostConfig.NanoCpus / 1_000_000_000), MemoryMiB: int(ci.HostConfig.Memory >> 20)},
	}
	var keys []string
	for k := range ci.Config.Labels {
		if strings.HasPrefix(k, labelPrefix) {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		m.Labels = append(m.Labels, infra.Label{Key: strings.TrimPrefix(k, labelPrefix), Value: ci.Config.Labels[k]})
	}
	var nets []string
	for n := range ci.NetworkSettings.Networks {
		nets = append(nets, n)
	}
	slices.Sort(nets)
	// The group's network, which is the one the provider attached, or else
	// the first by name.
	for _, n := range nets {
		if _, ok := subnets[n]; ok {
			nets = []string{n}
			break
		}
	}
	if len(nets) > 0 {
		n := nets[0]
		ep := ci.NetworkSettings.Networks[n]
		m.Network, m.Subnet = n, subnets[n]
		a := ep.IPAddress
		if a == "" && ep.IPAMConfig != nil {
			a = ep.IPAMConfig.IPv4Address
		}
		if addr, err := netip.ParseAddr(a); err == nil {
			m.Address = addr
		}
	}
	return m
}

// shortID is a container ID as docker ps prints it.
func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

// status is a container's state as the contract's power state: running, or
// stopped for one that is made and not started, or exited.
func status(s string) string {
	switch s {
	case "created", "exited", "dead":
		return "stopped"
	}
	return s
}

// List returns the group's containers, by name. Region is docker and Zone
// the Docker host's name.
func (c *Compute) List(ctx context.Context, group string) ([]infra.Machine, error) {
	if group == "" {
		return nil, errors.New("cluster is required: name the cluster with -cluster or in the config")
	}
	in, err := c.info(ctx)
	if err != nil {
		return nil, err
	}
	var cs []containerSummary
	q := ownedFilter(group)
	q.Set("all", "1")
	if err := c.c.Do(ctx, http.MethodGet, "/containers/json", q, nil, &cs); err != nil {
		return nil, err
	}
	var nets []networkResource
	if err := c.c.Do(ctx, http.MethodGet, "/networks", ownedFilter(group), nil, &nets); err != nil {
		return nil, err
	}
	subnets := map[string]netip.Prefix{}
	for _, n := range nets {
		if len(n.IPAM.Config) > 0 {
			if p, err := netip.ParsePrefix(n.IPAM.Config[0].Subnet); err == nil {
				subnets[n.Name] = p
			}
		}
	}
	out := []infra.Machine{}
	for _, s := range cs {
		if !owned(s.Labels, group) {
			continue
		}
		var ci containerInspect
		if err := c.c.Do(ctx, http.MethodGet, "/containers/"+url.PathEscape(s.ID)+"/json", nil, nil, &ci); err != nil {
			if notFound(err) {
				// Removed since the list.
				continue
			}
			return nil, err
		}
		out = append(out, c.report(ci, in.Name, subnets))
	}
	slices.SortFunc(out, func(a, b infra.Machine) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Destroy stops and removes the group's containers, then removes their
// volumes and the group's network: everything carrying the group's labels,
// and nothing else. A container has stopTimeout seconds to shut down before
// Docker kills it. A dry run prints the calls and sends none.
func (c *Compute) Destroy(ctx context.Context, group string) error {
	if group == "" || !label.MatchString(group) {
		return fmt.Errorf("cluster %q: name the cluster to destroy with -cluster", group)
	}
	if err := c.Check(ctx); err != nil {
		return err
	}
	var cs []containerSummary
	q := ownedFilter(group)
	q.Set("all", "1")
	if err := c.c.Do(ctx, http.MethodGet, "/containers/json", q, nil, &cs); err != nil {
		return err
	}
	var vols struct {
		Volumes []volume `json:"Volumes"`
	}
	if err := c.c.Do(ctx, http.MethodGet, "/volumes", ownedFilter(group), nil, &vols); err != nil {
		return err
	}
	var nets []networkResource
	if err := c.c.Do(ctx, http.MethodGet, "/networks", ownedFilter(group), nil, &nets); err != nil {
		return err
	}
	slices.SortFunc(cs, func(a, b containerSummary) int { return strings.Compare(a.name(), b.name()) })
	slices.SortFunc(vols.Volumes, func(a, b volume) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(nets, func(a, b networkResource) int { return strings.Compare(a.Name, b.Name) })
	var calls []call
	for _, s := range cs {
		if !owned(s.Labels, group) {
			continue
		}
		if s.State == "running" || s.State == "paused" || s.State == "restarting" {
			calls = append(calls, call{What: "stop container " + s.name(), Method: http.MethodPost, Path: "/containers/" + s.ID + "/stop", Query: url.Values{"t": {strconv.Itoa(stopTimeout)}}})
		}
		calls = append(calls, call{What: "remove container " + s.name(), Method: http.MethodDelete, Path: "/containers/" + s.ID, Query: url.Values{"force": {"1"}, "v": {"1"}}})
	}
	for _, v := range vols.Volumes {
		if owned(v.Labels, group) {
			calls = append(calls, call{What: "remove volume " + v.Name, Method: http.MethodDelete, Path: "/volumes/" + v.Name})
		}
	}
	for _, n := range nets {
		if owned(n.Labels, group) {
			calls = append(calls, call{What: "remove network " + n.Name, Method: http.MethodDelete, Path: "/networks/" + n.ID})
		}
	}
	if len(calls) == 0 {
		c.logf("no talosvm containers, volumes or network for cluster %s", group)
		return nil
	}
	return c.send(ctx, calls)
}
