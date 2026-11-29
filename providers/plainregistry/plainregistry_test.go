package plainregistry

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"go.holos.run/distro/providers/docker"
	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/internal/dockerfake"
)

// tidepool is tidepool's registry, as holos/clusters.cue names it.
var tidepool = Spec{Cluster: "tidepool", Host: "localhost:5001", Address: "10.213.17.5"}

// newRegistry is a Registry against the fake daemon, whose probe answers,
// and whose output is in the returned buffer. probed records the URLs the
// probe was asked.
func newRegistry(t *testing.T, f *dockerfake.Fake) (*Registry, *bytes.Buffer, *[]string) {
	t.Helper()
	base, hc := f.Serve(t)
	r := NewHTTP(base, hc)
	var out bytes.Buffer
	r.Out = &out
	var probed []string
	r.Probe = func(_ context.Context, u string) error {
		probed = append(probed, u)
		return nil
	}
	return r, &out, &probed
}

// withNetwork gives the fake tidepool's network, as talosvm create makes it,
// with its two machines on it.
func withNetwork(f *dockerfake.Fake) {
	group := map[string]string{"run.holos.distro.managed": "true", "run.holos.distro.group": "tidepool"}
	f.Networks = append(f.Networks, &dockerfake.Network{ID: "tidepoolnet", Name: "tidepool", Labels: group, Subnet: "10.213.17.0/24", Gateway: "10.213.17.1"})
	for i, name := range []string{"tidepool-cp-1", "tidepool-general-1"} {
		f.Containers = append(f.Containers, &dockerfake.Container{
			ID: strings.Repeat(string(rune('a'+i)), 64), Name: name, Image: "ghcr.io/siderolabs/talos:v1.14.7", State: "running",
			Labels: group, Network: "tidepool", IP: "10.213.17.1" + string(rune('0'+i)),
		})
	}
}

// Up makes the volume, pulls the image by digest, and makes and starts the
// container on the cluster's network at the address, listening on the name's
// port and published on 127.0.0.1 alone, then waits for its API on the host.
func TestUp(t *testing.T) {
	f := dockerfake.New()
	withNetwork(f)
	r, out, probed := newRegistry(t, f)
	if err := r.Up(context.Background(), tidepool); err != nil {
		t.Fatalf("Up: %v\n%s", err, out)
	}
	want := []string{"POST /volumes/create", "POST /images/create", "POST /containers/create", "POST /containers/" + f.Container("tidepool-registry").ID + "/start"}
	if !slices.Equal(f.Calls, want) {
		t.Errorf("calls =\n%s\nwant\n%s", strings.Join(f.Calls, "\n"), strings.Join(want, "\n"))
	}
	if !slices.Equal(f.Images, []string{DefaultImage}) {
		t.Errorf("pulled %q, want the digest whole", f.Images)
	}
	c := f.Container("tidepool-registry")
	labels := map[string]string{"run.holos.distro.managed": "true", "run.holos.distro.registry": "tidepool"}
	if c.State != "running" || c.Image != DefaultImage || c.Network != "tidepool" || c.IP != "10.213.17.5" ||
		!slices.Equal(c.Env, []string{"REGISTRY_HTTP_ADDR=0.0.0.0:5001"}) ||
		!slices.Equal(c.Ports, []dockerfake.Port{{HostIP: "127.0.0.1", HostPort: 5001, Port: 5001, Protocol: "tcp"}}) ||
		!slices.Equal(c.Mounts, []dockerfake.Mount{{Type: "volume", Source: "tidepool-registry", Target: "/var/lib/registry"}}) ||
		!equalLabels(c.Labels, labels) {
		t.Errorf("container = %+v", *c)
	}
	if len(f.Volumes) != 1 || f.Volumes[0].Name != "tidepool-registry" || !equalLabels(f.Volumes[0].Labels, labels) {
		t.Errorf("volumes = %+v", f.Volumes)
	}
	if !slices.Equal(*probed, []string{"http://127.0.0.1:5001/v2/"}) {
		t.Errorf("probed %q", *probed)
	}
	if !strings.Contains(out.String(), "push to localhost:5001/<repository>") {
		t.Errorf("output:\n%s", out)
	}

	// A second Up has nothing to do; one after the container stopped starts
	// it, and one after it was removed makes it again on the kept volume.
	f.Calls = nil
	if err := r.Up(context.Background(), tidepool); err != nil || len(f.Calls) != 0 {
		t.Errorf("second Up: %v, calls %q", err, f.Calls)
	}
	c.State = "exited"
	if err := r.Up(context.Background(), tidepool); err != nil || !slices.Equal(f.Calls, []string{"POST /containers/" + c.ID + "/start"}) {
		t.Errorf("Up of a stopped registry: %v, calls %q", err, f.Calls)
	}
	if err := r.Down(context.Background(), tidepool, false); err != nil {
		t.Fatal(err)
	}
	f.Calls = nil
	if err := r.Up(context.Background(), tidepool); err != nil || f.Calls[0] != "POST /containers/create" || len(f.Volumes) != 1 {
		t.Errorf("Up after down: %v, calls %q, volumes %+v", err, f.Calls, f.Volumes)
	}
}

func equalLabels(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// Up refuses, before it changes anything, what it cannot or must not do.
func TestUpRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(f *dockerfake.Fake)
		spec  Spec
		want  string
	}{
		{"no network", func(f *dockerfake.Fake) {}, tidepool, "cluster tidepool has 0 Docker networks of talosvm's, want one: make the cluster's machines first, with talosvm create -cluster tidepool"},
		{"address outside the subnet", withNetwork, Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "10.213.18.5"}, "registry address 10.213.18.5 is not a container's address on network tidepool, 10.213.17.0/24 (gateway 10.213.17.1)"},
		{"the gateway", withNetwork, Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "10.213.17.1"}, "is not a container's address"},
		{"the broadcast address", withNetwork, Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "10.213.17.255"}, "is not a container's address"},
		{"a machine's address", withNetwork, Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "10.213.17.11"}, "registry address 10.213.17.11 is taken by container tidepool-general-1 on network tidepool"},
		{"no port", withNetwork, Spec{Cluster: "tidepool", Host: "localhost", Address: "10.213.17.5"}, "want localhost:<port>"},
		{"not localhost", withNetwork, Spec{Cluster: "tidepool", Host: "registry.tidepool.localhost:5001", Address: "10.213.17.5"}, "want localhost:<port>"},
		{"an IPv6 address", withNetwork, Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "fd00::5"}, "want an IPv4 address"},
		{"a container of the name not its own", func(f *dockerfake.Fake) {
			withNetwork(f)
			f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("e", 64), Name: "tidepool-registry", Image: "nginx:1", State: "running", Labels: map[string]string{}})
		}, tidepool, "container tidepool-registry is not cluster tidepool's registry: plain-registry did not make it"},
		{"a volume of the name not its own", func(f *dockerfake.Fake) {
			withNetwork(f)
			f.Volumes = append(f.Volumes, &dockerfake.Volume{Name: "tidepool-registry", Labels: map[string]string{}})
		}, tidepool, "volume tidepool-registry is not cluster tidepool's registry's"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := dockerfake.New()
			tc.setup(f)
			r, _, _ := newRegistry(t, f)
			calls := len(f.Calls)
			if err := r.Up(context.Background(), tc.spec); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Up: %v, want %q", err, tc.want)
			}
			if len(f.Calls) != calls {
				t.Errorf("Up changed something: %q", f.Calls[calls:])
			}
		})
	}
}

// A registry made with another address, port or image is not changed in
// place: Up says to run down and up, which keeps the volume.
func TestUpRefusesAChangedRegistry(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec Spec
		want string
	}{
		{"address", Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "10.213.17.6"}, `address "10.213.17.5", not 10.213.17.6`},
		{"port", Spec{Cluster: "tidepool", Host: "localhost:5002", Address: "10.213.17.5"}, "not 127.0.0.1:5002"},
		{"image", Spec{Cluster: "tidepool", Host: tidepool.Host, Address: "10.213.17.5", Image: "registry:3"}, "image " + DefaultImage + ", not registry:3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := dockerfake.New()
			withNetwork(f)
			r, _, _ := newRegistry(t, f)
			if err := r.Up(context.Background(), tidepool); err != nil {
				t.Fatal(err)
			}
			f.Calls = nil
			err := r.Up(context.Background(), tc.spec)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "run plain-registry down, then up, which keeps its volume") {
				t.Errorf("Up: %v, want %q", err, tc.want)
			}
			if len(f.Calls) != 0 {
				t.Errorf("Up changed something: %q", f.Calls)
			}
		})
	}
}

// A registry that does not answer fails Up.
func TestUpProbeFails(t *testing.T) {
	f := dockerfake.New()
	withNetwork(f)
	r, _, _ := newRegistry(t, f)
	r.Probe = func(context.Context, string) error { return errors.New("connection refused") }
	if err := r.Up(context.Background(), tidepool); err == nil || err.Error() != "registry tidepool-registry does not answer at http://127.0.0.1:5001/v2/: connection refused" {
		t.Errorf("Up: %v", err)
	}
}

// Down removes the container and keeps the volume unless asked, and removes
// nothing it did not make.
func TestDown(t *testing.T) {
	f := dockerfake.New()
	withNetwork(f)
	r, out, _ := newRegistry(t, f)
	if err := r.Up(context.Background(), tidepool); err != nil {
		t.Fatal(err)
	}
	id := f.Container("tidepool-registry").ID
	f.Calls = nil
	if err := r.Down(context.Background(), tidepool, false); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /containers/" + id + "/stop", "DELETE /containers/" + id}; !slices.Equal(f.Calls, want) {
		t.Errorf("calls %q, want %q", f.Calls, want)
	}
	if f.Container("tidepool-registry") != nil || len(f.Volumes) != 1 || len(f.Containers) != 2 {
		t.Errorf("containers %d, volumes %+v", len(f.Containers), f.Volumes)
	}
	if !strings.Contains(out.String(), "keep volume tidepool-registry and the images in it; -volume removes it") {
		t.Errorf("output:\n%s", out)
	}
	// Again, with the volume: nothing to stop, and the volume goes.
	f.Calls = nil
	if err := r.Down(context.Background(), tidepool, true); err != nil || !slices.Equal(f.Calls, []string{"DELETE /volumes/tidepool-registry"}) || len(f.Volumes) != 0 {
		t.Errorf("Down -volume: %v, calls %q, volumes %+v", err, f.Calls, f.Volumes)
	}
	// And again, with nothing left.
	f.Calls = nil
	if err := r.Down(context.Background(), tidepool, true); err != nil || len(f.Calls) != 0 {
		t.Errorf("Down of nothing: %v, calls %q", err, f.Calls)
	}
	// Not another's container or volume.
	f.Containers = append(f.Containers, &dockerfake.Container{ID: strings.Repeat("e", 64), Name: "tidepool-registry", Image: "nginx:1", State: "running", Labels: map[string]string{}})
	if err := r.Down(context.Background(), tidepool, false); err == nil || !strings.Contains(err.Error(), "plain-registry did not make it") || len(f.Calls) != 0 {
		t.Errorf("Down of another's container: %v, calls %q", err, f.Calls)
	}
	f.Containers = f.Containers[:2]
	f.Volumes = append(f.Volumes, &dockerfake.Volume{Name: "tidepool-registry", Labels: map[string]string{}})
	if err := r.Down(context.Background(), tidepool, true); err == nil || !strings.Contains(err.Error(), "plain-registry did not make it") || len(f.Calls) != 0 {
		t.Errorf("Down of another's volume: %v, calls %q", err, f.Calls)
	}
}

// Status reports a registry that is not there, not the cluster's, made
// otherwise than the spec asks, or not running.
func TestStatus(t *testing.T) {
	f := dockerfake.New()
	withNetwork(f)
	r, out, _ := newRegistry(t, f)
	ctx := context.Background()
	if err := r.Status(ctx, tidepool); err == nil || err.Error() != "no registry tidepool-registry: run plain-registry up -cluster tidepool" {
		t.Errorf("before up: %v", err)
	}
	if err := r.Up(ctx, tidepool); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.Status(ctx, tidepool); err != nil || !strings.Contains(out.String(), "registry tidepool-registry is running at 10.213.17.5:5001 on network tidepool, published on 127.0.0.1:5001; push to localhost:5001/<repository>") {
		t.Errorf("after up: %v\n%s", err, out)
	}
	if err := r.Status(ctx, Spec{Cluster: "tidepool", Host: "localhost:5001", Address: "10.213.17.6"}); err == nil || !strings.Contains(err.Error(), `address "10.213.17.5", not 10.213.17.6`) {
		t.Errorf("another address: %v", err)
	}
	f.Container("tidepool-registry").State = "exited"
	if err := r.Status(ctx, tidepool); err == nil || err.Error() != "registry tidepool-registry is exited: run plain-registry up -cluster tidepool" {
		t.Errorf("stopped: %v", err)
	}
	f.Container("tidepool-registry").Labels = map[string]string{}
	if err := r.Status(ctx, tidepool); err == nil || !strings.Contains(err.Error(), "is not plain-registry's") {
		t.Errorf("another's: %v", err)
	}
}

// The registry lives beside the Docker provider's cluster, not in it:
// talosvm lists only the machines, its create is undisturbed by the registry
// at its address, and its destroy cannot remove the network while the
// registry is on it, so plain-registry down runs first.
func TestBesideTheProvider(t *testing.T) {
	f := dockerfake.New()
	base, hc := f.Serve(t)
	c := docker.NewHTTP(base, hc)
	c.Config = docker.Config{Subnet: "10.213.17.0/24"}
	c.Listeners = func() ([]docker.Listener, error) { return nil, nil }
	c.Routes = func() ([]docker.Route, error) { return nil, nil }
	image := infra.Image{Kind: infra.ImageContainer, Name: "ghcr.io/siderolabs/talos:v1.14.7"}
	specs := []infra.MachineSpec{
		{Name: "tidepool-cp-1", Image: image, Size: infra.Size{Cores: 2, MemoryMiB: 3584}, Network: "tidepool", Address: netip.MustParseAddr("10.213.17.10")},
		{Name: "tidepool-general-1", Image: image, Size: infra.Size{Cores: 4, MemoryMiB: 7168}, Network: "tidepool", Address: netip.MustParseAddr("10.213.17.11")},
	}
	ctx := context.Background()
	createAll := func() {
		t.Helper()
		p, err := c.Plan(ctx, "tidepool", specs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	createAll()
	r, _, _ := newRegistry(t, f)
	if err := r.Up(ctx, tidepool); err != nil {
		t.Fatal(err)
	}
	ms, err := c.List(ctx, "tidepool")
	if err != nil || len(ms) != 2 {
		t.Errorf("talosvm list: %v, %+v", err, ms)
	}
	createAll()
	if err := c.Destroy(ctx, "tidepool"); err == nil || !strings.Contains(err.Error(), "has active endpoints") {
		t.Errorf("destroy with the registry on the network: %v", err)
	}
	if f.Container("tidepool-registry") == nil {
		t.Error("talosvm destroy removed the registry")
	}
	if err := r.Down(ctx, tidepool, true); err != nil {
		t.Fatal(err)
	}
	if err := c.Destroy(ctx, "tidepool"); err != nil {
		t.Errorf("destroy after down: %v", err)
	}
	if len(f.Containers) != 0 || len(f.Volumes) != 0 || len(f.Networks) != 1 {
		t.Errorf("left containers %d, volumes %+v, networks %d", len(f.Containers), f.Volumes, len(f.Networks))
	}
}

// A registry stopped when talosvm destroyed the cluster is left on a network
// that is gone, since Docker removes a network a stopped container is on, and
// never starts there again. Status says to run up, and up makes it again on
// the network talosvm create made since, on the same volume.
func TestUpAfterTheNetworkWasMadeAgain(t *testing.T) {
	f := dockerfake.New()
	base, hc := f.Serve(t)
	c := docker.NewHTTP(base, hc)
	c.Config = docker.Config{Subnet: "10.213.17.0/24"}
	c.Listeners = func() ([]docker.Listener, error) { return nil, nil }
	c.Routes = func() ([]docker.Route, error) { return nil, nil }
	image := infra.Image{Kind: infra.ImageContainer, Name: "ghcr.io/siderolabs/talos:v1.14.7"}
	specs := []infra.MachineSpec{
		{Name: "tidepool-cp-1", Image: image, Size: infra.Size{Cores: 2, MemoryMiB: 3584}, Network: "tidepool", Address: netip.MustParseAddr("10.213.17.10")},
	}
	ctx := context.Background()
	createAll := func() {
		t.Helper()
		p, err := c.Plan(ctx, "tidepool", specs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	createAll()
	r, out, _ := newRegistry(t, f)
	if err := r.Up(ctx, tidepool); err != nil {
		t.Fatal(err)
	}
	old := f.Container("tidepool-registry").ID
	// docker stop, then talosvm destroy -yes and create.
	f.Container("tidepool-registry").State = "exited"
	if err := c.Destroy(ctx, "tidepool"); err != nil {
		t.Fatalf("destroy with the registry stopped: %v", err)
	}
	createAll()
	if err := r.Status(ctx, tidepool); err == nil || !strings.Contains(err.Error(), "is on a network that is gone: run plain-registry up") {
		t.Errorf("status: %v", err)
	}
	out.Reset()
	if err := r.Up(ctx, tidepool); err != nil {
		t.Fatalf("up: %v\n%s", err, out)
	}
	n := f.Container("tidepool-registry")
	kept := 0
	for _, v := range f.Volumes {
		if v.Name == "tidepool-registry" {
			kept++
		}
	}
	if n == nil || n.ID == old || n.State != "running" || n.NetworkID != f.Networks[len(f.Networks)-1].ID || kept != 1 {
		t.Errorf("registry %+v, %d registry volumes", n, kept)
	}
	if !strings.Contains(out.String(), "remove container tidepool-registry, which is on a network that is gone, and keep volume tidepool-registry") {
		t.Errorf("output:\n%s", out)
	}
	if err := r.Status(ctx, tidepool); err != nil {
		t.Errorf("status after up: %v", err)
	}
}

// An image with neither a tag nor a digest is pulled and run as latest, not
// every tag of its repository.
func TestUpUntaggedImage(t *testing.T) {
	f := dockerfake.New()
	withNetwork(f)
	r, _, _ := newRegistry(t, f)
	s := tidepool
	s.Image = "registry.example.com/mirror/registry"
	if err := r.Up(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	if want := []string{"registry.example.com/mirror/registry:latest"}; !slices.Equal(f.Images, want) || f.Container("tidepool-registry").Image != want[0] {
		t.Errorf("pulled %q, ran %q", f.Images, f.Container("tidepool-registry").Image)
	}
	if err := r.Up(context.Background(), s); err != nil {
		t.Errorf("second up: %v", err)
	}
}
