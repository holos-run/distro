package docker

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/internal/dockerfake"
)

const talosImage = "ghcr.io/siderolabs/talos:v1.14.7"

// newCompute is a Compute against a fake daemon, with tidepool's subnet, a
// host with nothing bound and no route but its own LAN's, and its output in
// the returned buffer.
func newCompute(t *testing.T, f *dockerfake.Fake) (*Compute, *bytes.Buffer) {
	t.Helper()
	base, hc := f.Serve(t)
	c := NewHTTP(base, hc)
	var out bytes.Buffer
	c.Out = &out
	c.Config = Config{Subnet: "10.213.17.0/24"}
	c.Listeners = func() ([]Listener, error) { return nil, nil }
	c.Routes = func() ([]Route, error) {
		return []Route{{Interface: "wlan0", Prefix: netip.MustParsePrefix("192.168.1.0/24")}}, nil
	}
	return c, &out
}

// tidepool is the specs talosvm asks for tidepool: a control plane and a
// worker that publishes the gateway's node ports.
func tidepool(c *Compute) []infra.MachineSpec {
	image := infra.Image{Kind: infra.ImageContainer, Name: talosImage}
	return []infra.MachineSpec{
		{
			Name: "tidepool-cp-1", Labels: []infra.Label{{Key: "role", Value: "controlplane"}},
			Description: "Created by talosvm for cluster tidepool.\nTalos v1.14.7.", Image: image,
			Size: infra.Size{Cores: 2, MemoryMiB: 3584}, Network: "tidepool", Address: netip.MustParseAddr("10.213.17.10"),
		},
		{
			Name: "tidepool-general-1", Labels: []infra.Label{{Key: "role", Value: "worker"}, {Key: "pool", Value: "general"}},
			Description: "Created by talosvm for cluster tidepool.\nTalos v1.14.7.", Image: image,
			Size: infra.Size{Cores: 4, MemoryMiB: 7168}, Network: "tidepool", Address: netip.MustParseAddr("10.213.17.11"),
			Options: []infra.Option{c.WithPublishedPorts([]infra.PublishedPort{
				{HostAddress: netip.MustParseAddr("127.0.0.1"), HostPort: 443, Port: 30443, Protocol: "tcp"},
				{HostAddress: netip.MustParseAddr("127.0.0.1"), HostPort: 80, Port: 30080, Protocol: "tcp"},
			})},
		},
	}
}

func create(t *testing.T, c *Compute, specs []infra.MachineSpec) infra.Plan {
	t.Helper()
	ctx := context.Background()
	p, err := c.Plan(ctx, "tidepool", specs, nil)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if err := c.Create(ctx, p); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return p
}

// Create makes the network, pulls the image, makes each container's volumes
// and the container, and starts it, set up as Talos's own provisioner sets
// up a node, with no config, a CPU and memory limit, no swap, and the ports
// on loopback.
func TestCreate(t *testing.T) {
	f := dockerfake.New()
	c, out := newCompute(t, f)
	specs := tidepool(c)
	p := create(t, c, specs)

	wantCalls := []string{
		"POST /networks/create",
		"POST /images/create",
		"POST /volumes/create", "POST /volumes/create", "POST /volumes/create",
		"POST /volumes/create", "POST /volumes/create", "POST /volumes/create",
		"POST /containers/create", "POST /containers/tidepool-cp-1/start",
		"POST /containers/create", "POST /containers/tidepool-general-1/start",
	}
	if !slices.Equal(f.Calls, wantCalls) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(f.Calls, "\n"), strings.Join(wantCalls, "\n"))
	}
	for _, m := range p.Machines() {
		if m.ID.Value != "" || m.Region != "docker" || m.Zone != "laptop" || m.Network != "tidepool" || m.Subnet.String() != "10.213.17.0/24" {
			t.Errorf("planned machine %+v", m)
		}
	}

	n := f.Networks[len(f.Networks)-1]
	if n.Name != "tidepool" || n.Subnet != "10.213.17.0/24" || n.Gateway != "10.213.17.1" || !owned(n.Labels, "tidepool") {
		t.Errorf("network = %+v", n)
	}
	if len(f.Volumes) != 6 {
		t.Errorf("volumes = %d, want 6", len(f.Volumes))
	}
	for _, v := range f.Volumes {
		if !owned(v.Labels, "tidepool") || !strings.HasPrefix(v.Name, v.Labels[labelMachine]+"-") {
			t.Errorf("volume %s: labels %v", v.Name, v.Labels)
		}
	}

	cp := f.Container("tidepool-cp-1")
	if cp == nil {
		t.Fatal("no tidepool-cp-1")
	}
	if cp.State != "running" || cp.Image != talosImage || cp.Network != "tidepool" || cp.IP != "10.213.17.10" {
		t.Errorf("cp = %+v", cp)
	}
	if !cp.Privileged || !cp.ReadOnly || !slices.Equal(cp.SecurityOpt, []string{"seccomp=unconfined"}) {
		t.Errorf("cp: privileged %v, read-only %v, security %v", cp.Privileged, cp.ReadOnly, cp.SecurityOpt)
	}
	if cp.NanoCPUs != 2_000_000_000 || cp.Memory != 3584<<20 || cp.Swap != cp.Memory {
		t.Errorf("cp: %d nano CPUs, %d memory, %d memory and swap", cp.NanoCPUs, cp.Memory, cp.Swap)
	}
	if !slices.Equal(cp.Env, []string{"PLATFORM=container", "TALOSSKU=2CPU-3584RAM"}) {
		t.Errorf("cp env = %v, want no USERDATA, so Talos waits in maintenance mode", cp.Env)
	}
	wantMounts := []dockerfake.Mount{
		{Type: "tmpfs", Target: "/run"}, {Type: "tmpfs", Target: "/system"}, {Type: "tmpfs", Target: "/tmp"},
		{Type: "volume", Source: "tidepool-cp-1-var", Target: "/var"},
		{Type: "volume", Source: "tidepool-cp-1-state", Target: "/system/state"},
		{Type: "volume", Source: "tidepool-cp-1-opt", Target: "/opt"},
	}
	if !reflect.DeepEqual(cp.Mounts, wantMounts) {
		t.Errorf("cp mounts = %+v", cp.Mounts)
	}
	if len(cp.Ports) != 0 {
		t.Errorf("cp publishes %v, want nothing", cp.Ports)
	}
	if cp.Labels[labelPrefix+"role"] != "controlplane" || !owned(cp.Labels, "tidepool") || cp.Labels[labelDescription] == "" {
		t.Errorf("cp labels = %v", cp.Labels)
	}
	w := f.Container("tidepool-general-1")
	wantPorts := []dockerfake.Port{
		{HostIP: "127.0.0.1", HostPort: 80, Port: 30080, Protocol: "tcp"},
		{HostIP: "127.0.0.1", HostPort: 443, Port: 30443, Protocol: "tcp"},
	}
	if !reflect.DeepEqual(w.Ports, wantPorts) || w.Memory != 7168<<20 || w.NanoCPUs != 4_000_000_000 {
		t.Errorf("worker = %+v", w)
	}

	// Every call is printed before any is sent.
	text := out.String()
	if !strings.Contains(text, "# 1/12 create network tidepool\nPOST /v1.44/networks/create\n  {") ||
		!strings.Contains(text, "# 2/12 pull "+talosImage+"\nPOST /v1.44/images/create?fromImage=ghcr.io%2Fsiderolabs%2Ftalos&tag=v1.14.7\n") ||
		strings.Index(text, "# 12/12") > strings.Index(text, "done 1/12") {
		t.Errorf("output =\n%s", text)
	}

	// A rerun has nothing to do; a stopped container is started.
	f.Calls = nil
	out.Reset()
	create(t, c, specs)
	if len(f.Calls) != 0 || !strings.Contains(out.String(), "nothing to do") {
		t.Errorf("rerun: calls %v, output %s", f.Calls, out)
	}
	f.Container("tidepool-general-1").State = "exited"
	p = create(t, c, specs)
	if !slices.Equal(f.Calls, []string{"POST /containers/tidepool-general-1/start"}) {
		t.Errorf("rerun with a stopped container: calls %v", f.Calls)
	}
	if ms := p.Machines(); ms[0].ID.Kind != "container" || ms[0].Status != "running" || ms[1].Status != "stopped" {
		t.Errorf("plan of existing machines = %+v", ms)
	}
}

// A dry run reads what it needs, prints the calls and sends none.
func TestCreateDryRun(t *testing.T) {
	f := dockerfake.New()
	c, out := newCompute(t, f)
	c.DryRun = true
	create(t, c, tidepool(c))
	if len(f.Calls) != 0 || len(f.Containers) != 0 {
		t.Errorf("dry run sent %v", f.Calls)
	}
	if !strings.Contains(out.String(), "dry run: sent none of these 12 calls") {
		t.Errorf("output =\n%s", out)
	}
}

// A container whose state volumes outlive it, after it was removed by hand,
// finds them again: they are kept, not made anew.
func TestCreateKeepsVolumes(t *testing.T) {
	f := dockerfake.New()
	c, out := newCompute(t, f)
	specs := tidepool(c)
	create(t, c, specs)
	f.Containers = slices.DeleteFunc(f.Containers, func(o *dockerfake.Container) bool { return o.Name == "tidepool-cp-1" })
	f.Calls = nil
	create(t, c, specs)
	if !slices.Equal(f.Calls, []string{"POST /containers/create", "POST /containers/tidepool-cp-1/start"}) {
		t.Errorf("calls = %v", f.Calls)
	}
	if !strings.Contains(out.String(), "volume   tidepool-cp-1-state kept from an earlier container") {
		t.Errorf("output =\n%s", out)
	}
}

// List reports the group's containers with their addresses, labels, sizes
// and status, and no other container.
func TestList(t *testing.T) {
	f := dockerfake.New()
	c, _ := newCompute(t, f)
	create(t, c, tidepool(c))
	f.Images = append(f.Images, "nginx:1")
	f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("e", 64), Name: "other", Image: "nginx:1", State: "running", Labels: map[string]string{labelManaged: "true", labelGroup: "marina"}})
	f.Container("tidepool-general-1").State = "exited"
	ms, err := c.List(context.Background(), "tidepool")
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 {
		t.Fatalf("machines = %+v", ms)
	}
	cp, w := ms[0], ms[1]
	if cp.Name != "tidepool-cp-1" || cp.ID.Kind != "container" || len(cp.ID.Value) != 12 || cp.Status != "running" ||
		cp.Address.String() != "10.213.17.10" || cp.Network != "tidepool" || cp.Subnet.String() != "10.213.17.0/24" ||
		cp.Region != "docker" || cp.Zone != "laptop" || cp.Size != (infra.Size{Cores: 2, MemoryMiB: 3584}) || cp.Label("role") != "controlplane" {
		t.Errorf("cp = %+v", cp)
	}
	// A stopped container keeps the address it asked for.
	if w.Status != "stopped" || w.Address.String() != "10.213.17.11" || w.Label("pool") != "general" {
		t.Errorf("worker = %+v", w)
	}
	if ms, err := c.List(context.Background(), "nosuch"); err != nil || len(ms) != 0 {
		t.Errorf("another group: %v, %v", ms, err)
	}
}

// Destroy removes the group's containers, volumes and network, and nothing
// of another group's or nobody's. A dry run sends none of it.
func TestDestroy(t *testing.T) {
	f := dockerfake.New()
	c, out := newCompute(t, f)
	create(t, c, tidepool(c))
	f.Images = append(f.Images, "nginx:1")
	f.Containers = append(f.Containers,
		&dockerfake.Container{ID: strings.Repeat("e", 64), Name: "marina-cp-1", Image: "nginx:1", State: "running", Labels: map[string]string{labelManaged: "true", labelGroup: "marina"}},
		&dockerfake.Container{ID: strings.Repeat("f", 64), Name: "hand-made", Image: "nginx:1", State: "running", Labels: map[string]string{labelGroup: "tidepool"}})
	f.Volumes = append(f.Volumes, &dockerfake.Volume{Name: "keep", Labels: map[string]string{labelGroup: "tidepool"}})
	f.Calls = nil
	// Containers and the network are stopped and removed by ID.
	cpID, workerID := f.Container("tidepool-cp-1").ID, f.Container("tidepool-general-1").ID
	netID := f.Networks[len(f.Networks)-1].ID

	c.DryRun = true
	if err := c.Destroy(context.Background(), "tidepool"); err != nil {
		t.Fatal(err)
	}
	if len(f.Calls) != 0 || !strings.Contains(out.String(), "dry run: sent none of these 11 calls") {
		t.Errorf("dry run: calls %v, output\n%s", f.Calls, out)
	}

	c.DryRun = false
	if err := c.Destroy(context.Background(), "tidepool"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /containers/" + cpID + "/stop", "DELETE /containers/" + cpID,
		"POST /containers/" + workerID + "/stop", "DELETE /containers/" + workerID,
		"DELETE /volumes/tidepool-cp-1-opt", "DELETE /volumes/tidepool-cp-1-state", "DELETE /volumes/tidepool-cp-1-var",
		"DELETE /volumes/tidepool-general-1-opt", "DELETE /volumes/tidepool-general-1-state", "DELETE /volumes/tidepool-general-1-var",
		"DELETE /networks/" + netID,
	}
	if !slices.Equal(f.Calls, want) {
		t.Errorf("calls =\n%s", strings.Join(f.Calls, "\n"))
	}
	var left []string
	for _, k := range f.Containers {
		left = append(left, k.Name)
	}
	for _, v := range f.Volumes {
		left = append(left, v.Name)
	}
	for _, n := range f.Networks {
		left = append(left, n.Name)
	}
	if !slices.Equal(left, []string{"marina-cp-1", "hand-made", "keep", "bridge"}) {
		t.Errorf("left = %v", left)
	}
	out.Reset()
	if err := c.Destroy(context.Background(), "tidepool"); err != nil || !strings.Contains(out.String(), "no talosvm containers, volumes or network for cluster tidepool") {
		t.Errorf("second destroy: %v, %s", err, out)
	}
	if err := c.Destroy(context.Background(), ""); err == nil {
		t.Error("destroy of no group passed")
	}
}

// Check is the preflight: Docker answers, on Linux, rootful, with cgroup v2.
func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*dockerfake.Info)
		want string
	}{
		{"ok", func(*dockerfake.Info) {}, ""},
		{"rootless", func(i *dockerfake.Info) { i.SecurityOptions = append(i.SecurityOptions, "name=rootless") }, "Docker is rootless"},
		{"cgroup v1", func(i *dockerfake.Info) { i.CgroupVersion = "1" }, "Docker uses cgroup v1, want v2"},
		{"windows", func(i *dockerfake.Info) { i.OSType = "windows" }, `Docker runs "windows" containers, want linux`},
		{"Docker Desktop", func(i *dockerfake.Info) { i.OperatingSystem = "Docker Desktop" }, "Docker is Docker Desktop"},
		{"Docker 27", func(i *dockerfake.Info) { i.ServerVersion = "27.5.1" }, `Docker is version "27.5.1", want 28 or later`},
		{"no version", func(i *dockerfake.Info) { i.ServerVersion = "" }, `Docker is version "", want 28 or later`},
		{"userns-remap", func(i *dockerfake.Info) { i.SecurityOptions = append(i.SecurityOptions, "name=userns") }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := dockerfake.New()
			tc.edit(&f.Info)
			c, _ := newCompute(t, f)
			err := c.Check(context.Background())
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("Check = %v, want %q", err, tc.want)
			}
			// Plan checks first.
			if _, err := c.Plan(context.Background(), "tidepool", tidepool(c), nil); tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("Plan = %v, want %q", err, tc.want)
			}
		})
	}
	c := New("/nonexistent/docker.sock")
	if err := c.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "cannot reach Docker") {
		t.Errorf("Check of no daemon = %v", err)
	}
}

// Host is the kernel and memory the daemon reports.
func TestHost(t *testing.T) {
	f := dockerfake.New()
	c, _ := newCompute(t, f)
	h, err := c.Host(context.Background())
	if err != nil || h != (infra.Host{KernelRelease: "7.0.0-43-generic", MemoryMiB: 16384}) {
		t.Errorf("Host = %+v, %v", h, err)
	}
}

// Plan refuses, before anything changes, whatever would make Create fail
// halfway or touch what is not the group's.
func TestPlanRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(f *dockerfake.Fake, c *Compute, specs []infra.MachineSpec) []infra.MachineSpec
		want  string
	}{
		{"subnet overlaps a Docker network", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Networks = append(f.Networks, &dockerfake.Network{ID: "x", Name: "vpn", Subnet: "10.213.0.0/16"})
			return s
		}, "subnet 10.213.17.0/24 overlaps Docker network vpn's 10.213.0.0/16"},
		{"subnet overlaps a host route", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			c.Routes = func() ([]Route, error) {
				return []Route{{Interface: "tailscale0", Prefix: netip.MustParsePrefix("10.213.17.128/25")}}, nil
			}
			return s
		}, "subnet 10.213.17.0/24 overlaps the host's route to 10.213.17.128/25 on tailscale0"},
		{"network not the group's", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Networks = append(f.Networks, &dockerfake.Network{ID: "x", Name: "tidepool", Subnet: "10.213.17.0/24"})
			return s
		}, "Docker network tidepool is not group tidepool's"},
		{"network of another subnet", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Networks = append(f.Networks, &dockerfake.Network{ID: "x", Name: "tidepool", Subnet: "10.5.0.0/24", Labels: ownership("tidepool")})
			return s
		}, "Docker network tidepool has the subnet 10.5.0.0/24, the config asks for 10.213.17.0/24"},
		{"name taken", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("a", 64), Name: "tidepool-cp-1", State: "running"})
			return s
		}, "container tidepool-cp-1 exists and is not group tidepool's"},
		{"volume taken", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Volumes = append(f.Volumes, &dockerfake.Volume{Name: "tidepool-cp-1-var"})
			return s
		}, "container tidepool-cp-1: volume tidepool-cp-1-var exists and is not its"},
		{"too few CPUs", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Info.NCPU = 2
			return s
		}, "container tidepool-general-1 asks for 4 CPUs, more than the host's 2"},
		{"too little memory", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Info.MemTotal = 8 << 30
			return s
		}, "the containers' memory limits add up to 10752 MiB, more than the host's 8192 MiB"},
		{"port published by a container", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("b", 64), Name: "web", State: "running",
				Ports: []dockerfake.Port{{HostIP: "0.0.0.0", HostPort: 443, Port: 8443, Protocol: "tcp"}}})
			return s
		}, "container tidepool-general-1: host port 127.0.0.1:443/tcp is published by container web"},
		{"port bound on the host", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			c.Listeners = func() ([]Listener, error) {
				return []Listener{{Protocol: "tcp", AddrPort: netip.MustParseAddrPort("[::]:80")}}, nil
			}
			return s
		}, "container tidepool-general-1: host port 127.0.0.1:80/tcp is in use on the host, by a socket bound to [::]:80"},
		{"port beyond loopback", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[1].Options = []infra.Option{c.WithPublishedPorts([]infra.PublishedPort{{HostAddress: netip.MustParseAddr("0.0.0.0"), HostPort: 443, Port: 30443, Protocol: "tcp"}})}
			return s
		}, "port 443 is published on 0.0.0.0: Docker publishes ports on a loopback address alone"},
		{"port twice", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[0].Options = []infra.Option{c.WithPublishedPorts([]infra.PublishedPort{{HostAddress: netip.MustParseAddr("127.0.0.1"), HostPort: 443, Port: 6443, Protocol: "tcp"}})}
			return s
		}, "container tidepool-general-1: host port tcp/443 is also published for tidepool-cp-1"},
		{"address outside the subnet", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[0].Address = netip.MustParseAddr("10.5.0.2")
			return s
		}, "address 10.5.0.2 is not in the Docker network's subnet 10.213.17.0/24"},
		{"the gateway", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[0].Address = netip.MustParseAddr("10.213.17.1")
			return s
		}, "address 10.213.17.1 is the gateway of 10.213.17.0/24"},
		{"two networks", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[1].Network = "other"
			return s
		}, "a group's machines share one network, tidepool"},
		{"a boot ISO", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[0].Image = infra.Image{Kind: infra.ImageBootISO, Name: "talos.iso"}
			return s
		}, `image "talos.iso" is a boot ISO, want a container image`},
		{"a zone", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[0].Zones = []string{"pve-a"}
			return s
		}, "Docker runs every machine on one host and has no zones"},
		{"another provider's option", func(f *dockerfake.Fake, c *Compute, s []infra.MachineSpec) []infra.MachineSpec {
			s[0].Options = []infra.Option{diskOption{}}
			return s
		}, "an option for disks, which Docker lacks or did not make"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := dockerfake.New()
			c, _ := newCompute(t, f)
			specs := tc.setup(f, c, tidepool(c))
			_, err := c.Plan(context.Background(), "tidepool", specs, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Plan = %v, want %q", err, tc.want)
			}
			if len(f.Calls) != 0 {
				t.Errorf("Plan sent %v", f.Calls)
			}
		})
	}
	f := dockerfake.New()
	c, _ := newCompute(t, f)
	if _, err := c.Plan(context.Background(), "tidepool", tidepool(c), []infra.Placement{{For: "pools[0].nodes", Zones: []string{"pve-a"}}}); err == nil || !strings.Contains(err.Error(), "pools[0].nodes: Docker runs every machine on one host") {
		t.Errorf("Plan with a placement = %v", err)
	}
}

// diskOption is an option another provider made.
type diskOption struct{}

func (diskOption) Capability() infra.Capability { return infra.CapDisks }

// Plan refuses to start a stopped container whose host port another container
// has taken since, as one laptop cluster does of the other after a reboot.
func TestPlanRefusesStartOnTakenPort(t *testing.T) {
	f := dockerfake.New()
	c, _ := newCompute(t, f)
	specs := tidepool(c)
	create(t, c, specs)
	for _, k := range f.Containers {
		k.State = "exited"
	}
	if _, err := c.Plan(context.Background(), "tidepool", specs, nil); err != nil {
		t.Fatalf("Plan with the ports free = %v", err)
	}
	f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("b", 64), Name: "web", State: "running",
		Ports: []dockerfake.Port{{HostIP: "127.0.0.1", HostPort: 443, Port: 8443, Protocol: "tcp"}}})
	want := "container tidepool-general-1: host port 127.0.0.1:443/tcp is published by container web"
	if _, err := c.Plan(context.Background(), "tidepool", specs, nil); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("Plan = %v, want %q", err, want)
	}
}

// Plan refuses to move a container that exists, and an address another
// container on the network holds.
func TestPlanRefusesExisting(t *testing.T) {
	f := dockerfake.New()
	c, _ := newCompute(t, f)
	specs := tidepool(c)
	create(t, c, specs)
	moved := tidepool(c)
	moved[0].Address = netip.MustParseAddr("10.213.17.20")
	if _, err := c.Plan(context.Background(), "tidepool", moved, nil); err == nil || !strings.Contains(err.Error(), "container tidepool-cp-1 is at 10.213.17.10 on network \"tidepool\", its spec asks for 10.213.17.20") {
		t.Errorf("Plan of a moved container = %v", err)
	}
	f.Images = append(f.Images, "registry:2")
	f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("c", 64), Name: "registry", Image: "registry:2", State: "running", Network: "tidepool", IP: "10.213.17.12"})
	more := append(tidepool(c), infra.MachineSpec{
		Name: "tidepool-general-2", Image: specs[0].Image, Size: specs[0].Size, Network: "tidepool", Address: netip.MustParseAddr("10.213.17.12"),
	})
	if _, err := c.Plan(context.Background(), "tidepool", more, nil); err == nil || !strings.Contains(err.Error(), "container tidepool-general-2: address 10.213.17.12 is taken by container registry on network tidepool") {
		t.Errorf("Plan of a taken address = %v", err)
	}
}

// Docker lacks disks, an installable image and resize with a power cycle,
// and the layer above is told so by name.
func TestLacks(t *testing.T) {
	c := New(DefaultSocket)
	for _, tc := range []struct {
		capability infra.Capability
		need       func() error
	}{
		{infra.CapDisks, func() error { _, err := infra.Need[infra.Disks](c, infra.CapDisks, "diskGiB"); return err }},
		{infra.CapInstallableImage, func() error {
			_, err := infra.Need[infra.InstallableImage](c, infra.CapInstallableImage, "INSTALLER")
			return err
		}},
		{infra.CapResize, func() error {
			_, err := infra.Need[infra.PowerCycleResizer](c, infra.CapResize, "resize")
			return err
		}},
	} {
		var le *infra.LacksError
		if err := tc.need(); !errors.As(err, &le) || le.Capability != tc.capability || !strings.HasSuffix(err.Error(), "which Docker lacks") {
			t.Errorf("%s: %v", tc.capability, err)
		}
	}
}

func TestConfig(t *testing.T) {
	for subnet, want := range map[string]string{
		"10.213.17.0/24": "",
		"":               "subnet is required",
		"10.213.17.5/24": "want its network address, 10.213.17.0/24",
		"fd00::/64":      "want an IPv4 subnet",
		"10.0.0.0/30":    "want a /29 or larger",
	} {
		err := Config{Subnet: subnet}.Validate()
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("subnet %q: %v, want %q", subnet, err, want)
		}
	}
	p := netip.MustParsePrefix("10.213.17.0/24")
	for a, want := range map[string]string{
		"10.213.17.10":  "",
		"10.213.17.0":   "network address",
		"10.213.17.255": "broadcast address",
		"10.213.17.1":   "gateway",
		"10.213.18.1":   "not in the Docker network's subnet",
	} {
		err := CheckAddress(p, netip.MustParseAddr(a))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("address %s: %v, want %q", a, err, want)
		}
	}
}

func TestSocketHost(t *testing.T) {
	for in, want := range map[string]string{"": DefaultSocket, "unix:///run/user/1000/docker.sock": "/run/user/1000/docker.sock"} {
		if got, err := SocketHost(in); err != nil || got != want {
			t.Errorf("SocketHost(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"tcp://10.0.0.1:2375", "ssh://host", "unix://"} {
		if _, err := SocketHost(in); err == nil {
			t.Errorf("SocketHost(%q) passed", in)
		}
	}
}

func TestParseSockets(t *testing.T) {
	tcp := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:01BB 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1F90 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 2 1 0000000000000000 20 4 30 10 -1
`
	tcp6 := `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:0050 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 3 1 0000000000000000 100 0 0 10 0
   1: 00000000000000000000000001000000:1F91 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 4 1 0000000000000000 100 0 0 10 0
`
	udp := `   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops
  100: 3500007F:0035 00000000:0000 07 00000000:00000000 00:00000000 00000000   991        0 5 2 0000000000000000 0
`
	var got []string
	for _, in := range []struct{ text, proto string }{{tcp, "tcp"}, {tcp6, "tcp"}, {udp, "udp"}} {
		ls, err := parseSockets(in.text, in.proto)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range ls {
			got = append(got, l.Protocol+" "+l.AddrPort.String())
		}
	}
	want := []string{"tcp 127.0.0.1:443", "tcp [::]:80", "tcp [::1]:8081", "udp 127.0.0.53:53"}
	if !slices.Equal(got, want) {
		t.Errorf("sockets = %v, want %v", got, want)
	}
}

func TestParseRoutes(t *testing.T) {
	text := `Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
eth0	00000000	0102A8C0	0003	0	0	0	00000000	0	0	0
eth0	006433C6	00000000	0001	0	0	0	00FFFFFF	0	0	0
docker0	000011AC	00000000	0001	0	0	0	0000FFFF	0	0	0
`
	rs, err := parseRoutes(text)
	if err != nil {
		t.Fatal(err)
	}
	want := []Route{
		{Interface: "eth0", Prefix: netip.MustParsePrefix("198.51.100.0/24")},
		{Interface: "docker0", Prefix: netip.MustParsePrefix("172.17.0.0/16")},
	}
	if !reflect.DeepEqual(rs, want) {
		t.Errorf("routes = %v, want %v", rs, want)
	}
}

// On a daemon that remaps user namespaces a container is made in the host's,
// as a privileged Talos node must be; on any other it names none.
func TestUsernsRemap(t *testing.T) {
	f := dockerfake.New()
	c, _ := newCompute(t, f)
	create(t, c, tidepool(c))
	if m := f.Container("tidepool-cp-1").UsernsMode; m != "" {
		t.Errorf("UsernsMode = %q without remapping, want none", m)
	}
	f = dockerfake.New()
	f.Info.SecurityOptions = append(f.Info.SecurityOptions, "name=userns")
	c, _ = newCompute(t, f)
	create(t, c, tidepool(c))
	for _, name := range []string{"tidepool-cp-1", "tidepool-general-1"} {
		if m := f.Container(name).UsernsMode; m != "host" {
			t.Errorf("%s: UsernsMode = %q on a remapping daemon, want host", name, m)
		}
	}
}

// An image named by digest is pulled whole, not split at its last colon.
func TestPullByDigest(t *testing.T) {
	f := dockerfake.New()
	c, out := newCompute(t, f)
	const img = "ghcr.io/siderolabs/talos@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	specs := tidepool(c)
	for i := range specs {
		specs[i].Image.Name = img
	}
	create(t, c, specs)
	if !slices.Contains(f.Images, img) || f.Container("tidepool-cp-1").Image != img {
		t.Errorf("images = %v", f.Images)
	}
	if !strings.Contains(out.String(), "POST /v1.44/images/create?fromImage=ghcr.io%2Fsiderolabs%2Ftalos%40sha256%3A0123") || strings.Contains(out.String(), "tag=") {
		t.Errorf("output =\n%s", out)
	}
}
