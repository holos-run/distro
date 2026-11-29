// Package plainregistry runs a cluster's plain registry beside a Docker
// cluster: a registry:2 container on the cluster's Docker network at a fixed
// address, with its data in a named volume and its port published on the
// host's 127.0.0.1 alone. It has no authentication and no TLS, which is why the
// variant is named plain (holos/clusters.cue, #Cluster.registry).
//
// It is a step beside the Docker compute provider (providers/docker), not part
// of it: the provider makes machines and nothing else. It joins the network
// the provider made for the cluster, which it finds by the provider's group
// labels, and labels what it makes with labels of its own, so talosvm list
// and destroy never take the registry for a machine. Docker refuses to remove
// a network a running container is on, so Down runs before talosvm destroy;
// a stopped registry does not stop the removal, and Up makes it again on the
// network talosvm create makes next.
//
// The registry's name is localhost:<port>, and one image name,
// localhost:<port>/<repository>, works from three places, each of which
// reaches a plain HTTP registry its own way (README.md in this directory):
//
//   - docker push on the host, to the published port, since Docker uses plain
//     HTTP for localhost with no configuration;
//   - containerd on a node, through the cluster's Talos registry mirror,
//     which sends the name to http://<address>:<port>;
//   - atelet in a pod, which rewrites a localhost reference to
//     <address>:<port> and pulls it over plain HTTP, by its
//     --localhost-registry-replacement flag.
package plainregistry

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.holos.run/distro/providers/internal/dockerapi"
)

// DefaultImage is the registry the step runs: the Distribution project's
// registry 2.8.3, the image registry:2 names, by the digest of its index, so
// every host runs the same build.
const DefaultImage = "docker.io/library/registry@sha256:a3d8aaa63ed8681a604f1dea0aa03f100d5895b6a58ace528858a7b332415373"

// Labels the step records on what it makes. They are not the Docker
// provider's group labels, so talosvm never lists, stops or removes the
// registry, and the step never touches a machine.
const (
	labelManaged  = "run.holos.distro.managed"
	labelRegistry = "run.holos.distro.registry"
)

// stopTimeout is how long the registry has to stop before Docker kills it.
const stopTimeout = 10

// dataDir is where registry:2 keeps its repositories, on the volume.
const dataDir = "/var/lib/registry"

// Spec is one cluster's plain registry.
type Spec struct {
	// Cluster is the Docker provider's group, the cluster's name: the
	// registry joins the network carrying its group labels, and is named
	// <cluster>-registry, as is its volume.
	Cluster string
	// Host is the registry's name and port, as an image names it,
	// localhost:<port>, such as tidepool's localhost:5001
	// (#Cluster.registry.plain.host). The registry listens on the port at
	// its address, and Docker publishes it on the host's 127.0.0.1 at the
	// same port, so the host pushes to the name.
	Host string
	// Address is its IPv4 address on the cluster's network
	// (#Cluster.registry.plain.address).
	Address string
	// Image is the registry image, DefaultImage when empty.
	Image string
}

// Name is the registry's container and volume name.
func (s Spec) Name() string { return s.Cluster + "-registry" }

// image is the image the registry runs: DefaultImage, or Image with the tag
// latest where it names neither a tag nor a digest, as docker pull takes it,
// since a pull of a repository with no tag pulls every tag it has.
func (s Spec) image() string {
	switch {
	case s.Image == "":
		return DefaultImage
	case strings.Contains(s.Image, "@"), strings.LastIndexByte(s.Image, ':') > strings.LastIndexByte(s.Image, '/'):
		return s.Image
	}
	return s.Image + ":latest"
}

// Port is Host's port.
func (s Spec) Port() int {
	_, p, _ := strings.Cut(s.Host, ":")
	n, _ := strconv.Atoi(p)
	return n
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// Validate refuses a spec the step cannot run: a cluster that is no DNS
// label, a host that is not localhost:<port>, which the step publishes on the
// host's loopback, and an address that is not IPv4.
func (s Spec) Validate() error {
	if !dnsLabel.MatchString(s.Cluster) {
		return fmt.Errorf("cluster %q: name the cluster with -cluster", s.Cluster)
	}
	h, p, ok := strings.Cut(s.Host, ":")
	if n, err := strconv.Atoi(p); !ok || h != "localhost" || err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("registry host %q: want localhost:<port>, the port the registry is published on on this host's loopback", s.Host)
	}
	if a, err := netip.ParseAddr(s.Address); err != nil || !a.Is4() {
		return fmt.Errorf("registry address %q: want an IPv4 address on cluster %s's Docker network", s.Address, s.Cluster)
	}
	return nil
}

// Registry runs plain registries on one Docker daemon.
type Registry struct {
	c *dockerapi.Client
	// Out is where it says what it does.
	Out io.Writer
	// Probe asks the registry's API, at http://127.0.0.1:<port>/v2/, until it
	// answers or ctx ends. Nil is the real one.
	Probe func(ctx context.Context, url string) error
}

// New returns a Registry for the Docker daemon at the socket.
func New(socket string) *Registry {
	return &Registry{c: dockerapi.New(socket), Out: io.Discard}
}

// NewHTTP returns a Registry for the Docker Engine API at baseURL, through
// hc. It is for tests, which serve a fake API over TCP.
func NewHTTP(baseURL string, hc *http.Client) *Registry {
	return &Registry{c: dockerapi.NewHTTP(baseURL, hc), Out: io.Discard}
}

func (r *Registry) logf(format string, a ...any) {
	fmt.Fprintf(r.Out, format+"\n", a...)
}

func ownership(cluster string) map[string]string {
	return map[string]string{labelManaged: "true", labelRegistry: cluster}
}

func owned(labels map[string]string, cluster string) bool {
	return labels[labelManaged] == "true" && labels[labelRegistry] == cluster
}

// The parts of the Engine API's types the step reads and writes.

type networkResource struct {
	Name string `json:"Name"`
	ID   string `json:"Id"`
	IPAM struct {
		Config []struct {
			Subnet  string `json:"Subnet"`
			Gateway string `json:"Gateway"`
		} `json:"Config"`
	} `json:"IPAM"`
	Containers map[string]struct {
		Name        string `json:"Name"`
		IPv4Address string `json:"IPv4Address"`
	} `json:"Containers"`
}

type containerInspect struct {
	ID     string `json:"Id"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	State struct {
		Status string `json:"Status"`
	} `json:"State"`
	HostConfig struct {
		PortBindings map[string][]portBinding `json:"PortBindings"`
	} `json:"HostConfig"`
	NetworkSettings struct {
		Networks map[string]struct {
			NetworkID  string `json:"NetworkID"`
			IPAMConfig *struct {
				IPv4Address string `json:"IPv4Address"`
			} `json:"IPAMConfig"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

type portBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

type volume struct {
	Name   string            `json:"Name"`
	Labels map[string]string `json:"Labels"`
}

type mount struct {
	Type   string `json:"Type"`
	Source string `json:"Source"`
	Target string `json:"Target"`
}

type endpointSettings struct {
	IPAMConfig struct {
		IPv4Address string `json:"IPv4Address"`
	} `json:"IPAMConfig"`
}

// containerCreate is the body of POST /containers/create.
type containerCreate struct {
	Hostname     string              `json:"Hostname"`
	Image        string              `json:"Image"`
	Env          []string            `json:"Env"`
	Labels       map[string]string   `json:"Labels"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	StopTimeout  int                 `json:"StopTimeout"`
	HostConfig   struct {
		Mounts       []mount                  `json:"Mounts"`
		PortBindings map[string][]portBinding `json:"PortBindings"`
	} `json:"HostConfig"`
	NetworkingConfig struct {
		EndpointsConfig map[string]endpointSettings `json:"EndpointsConfig"`
	} `json:"NetworkingConfig"`
}

// network returns the cluster's Docker network, the one the Docker provider
// made for its group, and its subnet.
func (r *Registry) network(ctx context.Context, cluster string) (networkResource, netip.Prefix, error) {
	f := fmt.Sprintf(`{"label":["run.holos.distro.managed=true","run.holos.distro.group=%s"]}`, cluster)
	var nets []networkResource
	if err := r.c.Do(ctx, http.MethodGet, "/networks", url.Values{"filters": {f}}, nil, &nets); err != nil {
		return networkResource{}, netip.Prefix{}, err
	}
	if len(nets) != 1 {
		return networkResource{}, netip.Prefix{}, fmt.Errorf("cluster %s has %d Docker networks of talosvm's, want one: make the cluster's machines first, with talosvm create -cluster %s", cluster, len(nets), cluster)
	}
	n := nets[0]
	// The network's own record, which lists its containers.
	if err := r.c.Do(ctx, http.MethodGet, "/networks/"+url.PathEscape(n.ID), nil, nil, &n); err != nil {
		return networkResource{}, netip.Prefix{}, err
	}
	for _, c := range n.IPAM.Config {
		if p, err := netip.ParsePrefix(c.Subnet); err == nil && p.Addr().Is4() {
			return n, p.Masked(), nil
		}
	}
	return networkResource{}, netip.Prefix{}, fmt.Errorf("Docker network %s has no IPv4 subnet", n.Name)
}

// inspect returns the container of that name, or nil when there is none.
func (r *Registry) inspect(ctx context.Context, name string) (*containerInspect, error) {
	var ci containerInspect
	switch err := r.c.Do(ctx, http.MethodGet, "/containers/"+url.PathEscape(name)+"/json", nil, nil, &ci); {
	case dockerapi.NotFound(err):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &ci, nil
}

// staleNetwork reports whether a container of the registry's is on no
// network of the cluster's ID: one made on a network talosvm destroyed and
// made again since. Docker removes a network a stopped container is on, and
// such a container never starts again, since its endpoint names the network
// that is gone.
func staleNetwork(ci *containerInspect, net networkResource) bool {
	for _, ep := range ci.NetworkSettings.Networks {
		if ep.NetworkID == net.ID {
			return false
		}
	}
	return true
}

// differs says how a container of the registry's differs from the spec, or
// nothing when it matches: the image, the address and the published port.
// It is on the network of its name with the network's ID, which staleNetwork
// checks first.
func differs(ci *containerInspect, s Spec, net networkResource) []string {
	var d []string
	if ci.Config.Image != s.image() {
		d = append(d, fmt.Sprintf("image %s, not %s", ci.Config.Image, s.image()))
	}
	ep, ok := ci.NetworkSettings.Networks[net.Name]
	switch {
	case !ok || ep.NetworkID != net.ID:
		d = append(d, "not on network "+net.Name)
	case ep.IPAMConfig == nil || ep.IPAMConfig.IPv4Address != s.Address:
		have := ""
		if ep.IPAMConfig != nil {
			have = ep.IPAMConfig.IPv4Address
		}
		d = append(d, fmt.Sprintf("address %q, not %s", have, s.Address))
	}
	port := fmt.Sprintf("%d/tcp", s.Port())
	want := []portBinding{{HostIP: "127.0.0.1", HostPort: strconv.Itoa(s.Port())}}
	if !slices.Equal(ci.HostConfig.PortBindings[port], want) || len(ci.HostConfig.PortBindings) != 1 {
		d = append(d, fmt.Sprintf("published ports %v, not 127.0.0.1:%d", ci.HostConfig.PortBindings, s.Port()))
	}
	return d
}

// Up makes the registry if it is not there, starts it if it is stopped, and
// waits until its API answers on the host. It runs after talosvm create, on
// the network that made. A container or volume of the registry's name that
// the step did not make is refused, as is a registry made with another image,
// address or port, which Up never changes: Down, then Up, makes it again on
// the same volume, so the images it holds are kept. Its own container on a
// network that is gone, which talosvm destroy and create leave behind when
// the registry was stopped, is removed and made again on the same volume.
// Docker sets no restart policy on it, so after the host reboots Up starts it
// again.
func (r *Registry) Up(ctx context.Context, s Spec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	net, subnet, err := r.network(ctx, s.Cluster)
	if err != nil {
		return err
	}
	addr := netip.MustParseAddr(s.Address)
	gateway := subnet.Addr().Next()
	for _, c := range net.IPAM.Config {
		if g, err := netip.ParseAddr(c.Gateway); err == nil && subnet.Contains(g) {
			gateway = g
		}
	}
	if !subnet.Contains(addr) || addr == subnet.Addr() || addr == gateway || addr == broadcast(subnet) {
		return fmt.Errorf("registry address %s is not a container's address on network %s, %s (gateway %s)", addr, net.Name, subnet, gateway)
	}

	ci, err := r.inspect(ctx, s.Name())
	if err != nil {
		return err
	}
	switch {
	case ci != nil && !owned(ci.Config.Labels, s.Cluster):
		return fmt.Errorf("container %s is not cluster %s's registry: plain-registry did not make it, so it is left alone; remove it", s.Name(), s.Cluster)
	case ci != nil && ci.State.Status != "running" && staleNetwork(ci, net):
		r.logf("remove container %s, which is on a network that is gone, and keep volume %s", s.Name(), s.Name())
		if err := r.c.Do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ci.ID), url.Values{"force": {"1"}}, nil, nil); err != nil {
			return err
		}
		if err := r.makeNew(ctx, s, net, addr); err != nil {
			return err
		}
	case ci != nil:
		if d := differs(ci, s, net); len(d) > 0 {
			return fmt.Errorf("registry %s was made with %s: run plain-registry down, then up, which keeps its volume and the images in it", s.Name(), strings.Join(d, "; "))
		}
		if ci.State.Status == "running" {
			r.logf("registry %s is running at %s on network %s", s.Name(), s.Address, net.Name)
		} else {
			r.logf("start container %s", s.Name())
			if err := r.c.Do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ci.ID)+"/start", nil, nil, nil); err != nil {
				return err
			}
		}
	default:
		if err := r.makeNew(ctx, s, net, addr); err != nil {
			return err
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	probe := r.Probe
	if probe == nil {
		probe = httpProbe
	}
	u := fmt.Sprintf("http://127.0.0.1:%d/v2/", s.Port())
	if err := probe(ctx, u); err != nil {
		return fmt.Errorf("registry %s does not answer at %s: %w", s.Name(), u, err)
	}
	r.logf("registry %s answers at %s; push to %s/<repository>", s.Name(), u, s.Host)
	return nil
}

// makeNew makes the registry on the network, when no other container holds
// its address. Docker lists only a network's running containers, and refuses
// the address at create when a stopped one holds it.
func (r *Registry) makeNew(ctx context.Context, s Spec, net networkResource, addr netip.Addr) error {
	for _, ep := range net.Containers {
		if p, err := netip.ParsePrefix(ep.IPv4Address); err == nil && p.Addr() == addr {
			return fmt.Errorf("registry address %s is taken by container %s on network %s", addr, ep.Name, net.Name)
		}
	}
	return r.create(ctx, s, net.Name)
}

// broadcast is the last address of an IPv4 subnet.
func broadcast(p netip.Prefix) netip.Addr {
	a := p.Addr().As4()
	host := 32 - p.Bits()
	for i := 3; i >= 0 && host > 0; i-- {
		n := min(host, 8)
		a[i] |= byte(1<<n - 1)
		host -= n
	}
	return netip.AddrFrom4(a)
}

// create makes the volume if it is not there, pulls the image if the host
// does not have it, and makes and starts the container.
func (r *Registry) create(ctx context.Context, s Spec, network string) error {
	var vol volume
	switch err := r.c.Do(ctx, http.MethodGet, "/volumes/"+url.PathEscape(s.Name()), nil, nil, &vol); {
	case dockerapi.NotFound(err):
		r.logf("create volume %s", s.Name())
		if err := r.c.Do(ctx, http.MethodPost, "/volumes/create", nil, volume{Name: s.Name(), Labels: ownership(s.Cluster)}, nil); err != nil {
			return err
		}
	case err != nil:
		return err
	case !owned(vol.Labels, s.Cluster):
		return fmt.Errorf("volume %s is not cluster %s's registry's: plain-registry did not make it, so it is left alone; remove it", s.Name(), s.Cluster)
	default:
		r.logf("keep volume %s and the images in it", s.Name())
	}

	img := s.image()
	switch err := r.c.Do(ctx, http.MethodGet, "/images/"+img+"/json", nil, nil, nil); {
	case dockerapi.NotFound(err):
		// A reference by digest is pulled whole; a tag follows the last
		// colon after the last slash.
		q := url.Values{"fromImage": {img}}
		if !strings.Contains(img, "@") {
			if i := strings.LastIndexByte(img, ':'); i > strings.LastIndexByte(img, '/') {
				q = url.Values{"fromImage": {img[:i]}, "tag": {img[i+1:]}}
			}
		}
		r.logf("pull %s", img)
		if err := r.c.Stream(ctx, http.MethodPost, "/images/create", q); err != nil {
			return err
		}
	case err != nil:
		return err
	}

	port := fmt.Sprintf("%d/tcp", s.Port())
	var body containerCreate
	body.Hostname = s.Name()
	body.Image = img
	// registry:2 listens on 5000 unless told otherwise; it listens on the
	// port the name has, so a node and a pod reach it at the address and the
	// port the host pushes to.
	body.Env = []string{fmt.Sprintf("REGISTRY_HTTP_ADDR=0.0.0.0:%d", s.Port())}
	body.Labels = ownership(s.Cluster)
	body.ExposedPorts = map[string]struct{}{port: {}}
	body.StopTimeout = stopTimeout
	body.HostConfig.Mounts = []mount{{Type: "volume", Source: s.Name(), Target: dataDir}}
	body.HostConfig.PortBindings = map[string][]portBinding{port: {{HostIP: "127.0.0.1", HostPort: strconv.Itoa(s.Port())}}}
	var ep endpointSettings
	ep.IPAMConfig.IPv4Address = s.Address
	body.NetworkingConfig.EndpointsConfig = map[string]endpointSettings{network: ep}
	r.logf("create container %s at %s on network %s, published on 127.0.0.1:%d", s.Name(), s.Address, network, s.Port())
	var created struct {
		ID string `json:"Id"`
	}
	if err := r.c.Do(ctx, http.MethodPost, "/containers/create", url.Values{"name": {s.Name()}}, body, &created); err != nil {
		return err
	}
	r.logf("start container %s", s.Name())
	return r.c.Do(ctx, http.MethodPost, "/containers/"+url.PathEscape(created.ID)+"/start", nil, nil, nil)
}

// httpProbe asks the registry's API until it answers 200 or ctx ends.
func httpProbe(ctx context.Context, u string) error {
	var last error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			err = fmt.Errorf("status %s", resp.Status)
		}
		last = err
		select {
		case <-ctx.Done():
			return last
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Down stops and removes the registry's container, and its volume too when
// volume is set, which deletes every image in it. It removes only what the
// step made, and is done when there is nothing to remove. talosvm destroy
// cannot remove the cluster's network while the registry runs on it, so Down
// runs first.
func (r *Registry) Down(ctx context.Context, s Spec, volume bool) error {
	if !dnsLabel.MatchString(s.Cluster) {
		return fmt.Errorf("cluster %q: name the cluster with -cluster", s.Cluster)
	}
	ci, err := r.inspect(ctx, s.Name())
	if err != nil {
		return err
	}
	switch {
	case ci == nil:
		r.logf("no container %s", s.Name())
	case !owned(ci.Config.Labels, s.Cluster):
		return fmt.Errorf("container %s is not cluster %s's registry: plain-registry did not make it, so it is left alone", s.Name(), s.Cluster)
	default:
		if ci.State.Status == "running" || ci.State.Status == "paused" || ci.State.Status == "restarting" {
			r.logf("stop container %s", s.Name())
			if err := r.c.Do(ctx, http.MethodPost, "/containers/"+url.PathEscape(ci.ID)+"/stop", url.Values{"t": {strconv.Itoa(stopTimeout)}}, nil, nil); err != nil {
				return err
			}
		}
		r.logf("remove container %s", s.Name())
		if err := r.c.Do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ci.ID), url.Values{"force": {"1"}}, nil, nil); err != nil {
			return err
		}
	}
	if !volume {
		r.logf("keep volume %s and the images in it; -volume removes it", s.Name())
		return nil
	}
	var vol struct {
		Labels map[string]string `json:"Labels"`
	}
	switch err := r.c.Do(ctx, http.MethodGet, "/volumes/"+url.PathEscape(s.Name()), nil, nil, &vol); {
	case dockerapi.NotFound(err):
		r.logf("no volume %s", s.Name())
		return nil
	case err != nil:
		return err
	case !owned(vol.Labels, s.Cluster):
		return fmt.Errorf("volume %s is not cluster %s's registry's: plain-registry did not make it, so it is left alone", s.Name(), s.Cluster)
	}
	r.logf("remove volume %s", s.Name())
	return r.c.Do(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(s.Name()), nil, nil, nil)
}

// Status reports whether the registry runs as the spec asks, and returns
// what is wrong when it does not: not there, made with another image, address
// or port, or not running. The nodes and the pods are the cluster's to check:
// the mirror is in its machine config, and atelet's rewrite in its render.
func (r *Registry) Status(ctx context.Context, s Spec) error {
	if err := s.Validate(); err != nil {
		return err
	}
	ci, err := r.inspect(ctx, s.Name())
	if err != nil {
		return err
	}
	switch {
	case ci == nil:
		return fmt.Errorf("no registry %s: run plain-registry up -cluster %s", s.Name(), s.Cluster)
	case !owned(ci.Config.Labels, s.Cluster):
		return fmt.Errorf("container %s is not plain-registry's: remove it, then run plain-registry up -cluster %s", s.Name(), s.Cluster)
	}
	net, _, err := r.network(ctx, s.Cluster)
	if err != nil {
		return err
	}
	if ci.State.Status != "running" && staleNetwork(ci, net) {
		return fmt.Errorf("registry %s is on a network that is gone: run plain-registry up -cluster %s, which makes it again on its volume", s.Name(), s.Cluster)
	}
	if d := differs(ci, s, net); len(d) > 0 {
		return fmt.Errorf("registry %s was made with %s: run plain-registry down, then up", s.Name(), strings.Join(d, "; "))
	}
	if ci.State.Status != "running" {
		return fmt.Errorf("registry %s is %s: run plain-registry up -cluster %s", s.Name(), ci.State.Status, s.Cluster)
	}
	r.logf("registry %s is running at %s:%d on network %s, published on 127.0.0.1:%d; push to %s/<repository>", s.Name(), s.Address, s.Port(), net.Name, s.Port(), s.Host)
	return nil
}
