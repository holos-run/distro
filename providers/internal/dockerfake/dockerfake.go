// Package dockerfake is just enough of the Docker Engine API, held in memory,
// for every call the Docker compute provider and the plain registry make: the
// daemon's info, and containers, networks, volumes and images. It behaves as
// the daemon does where they depend on it: a name is taken once, an address
// on a network is given once and must be in its subnet, a running container
// is not removed without force, and a network or volume in use is not
// removed. It records every call that is not a GET, so tests can tell what
// was sent.
//
// It is for the tests of providers/docker, providers/plainregistry and
// talosvm, which serve it over TCP and over a unix socket.
package dockerfake

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// Version is the API version the fake serves, the provider's.
const Version = "v1.44"

// Info is the daemon's info.
type Info struct {
	Name            string   `json:"Name"`
	OSType          string   `json:"OSType"`
	KernelVersion   string   `json:"KernelVersion"`
	MemTotal        int64    `json:"MemTotal"`
	NCPU            int      `json:"NCPU"`
	CgroupVersion   string   `json:"CgroupVersion"`
	SecurityOptions []string `json:"SecurityOptions"`
	ServerVersion   string   `json:"ServerVersion"`
	OperatingSystem string   `json:"OperatingSystem"`
}

// Port is a port a container publishes on the host.
type Port struct {
	HostIP   string
	HostPort int
	Port     int
	Protocol string
}

// Mount is one mount of a container.
type Mount struct {
	Type, Source, Target string
}

// Container is one container.
type Container struct {
	ID       string
	Name     string
	Image    string
	Labels   map[string]string
	State    string // created, running or exited
	Env      []string
	NanoCPUs int64
	Memory   int64
	Swap     int64
	// Privileged, ReadOnly and SecurityOpt are as created.
	Privileged  bool
	ReadOnly    bool
	SecurityOpt []string
	// UsernsMode is as created, "host" to leave a remapped daemon's user
	// namespace.
	UsernsMode string
	// Network and IP are the one network it is on and its address there,
	// and NetworkID that network's ID, which a network of the same name made
	// again does not have.
	Network   string
	NetworkID string
	IP        string
	Ports     []Port
	Mounts    []Mount
}

// onNetwork reports whether the container is on n, the network of its name
// and ID, or of its name alone for a container a test made without an ID.
func (c *Container) onNetwork(n *Network) bool {
	return c.Network == n.Name && (c.NetworkID == "" || c.NetworkID == n.ID)
}

// Network is one network.
type Network struct {
	ID      string
	Name    string
	Labels  map[string]string
	Subnet  string
	Gateway string
}

// Volume is one named volume.
type Volume struct {
	Name   string
	Labels map[string]string
}

// Fake is the daemon.
type Fake struct {
	mu         sync.Mutex
	Info       Info
	Containers []*Container
	Networks   []*Network
	Volumes    []*Volume
	Images     []string
	// Calls is every call that is not a GET, as "METHOD /path".
	Calls []string
	// Fail, when set, fails every call that is not a GET whose path ends
	// with it, with a 500.
	Fail string
	next int
}

// New returns a daemon on a 16 GiB Linux host, rootful, with cgroup v2 and
// a kernel Talos v1.14 runs on, holding Docker's default bridge network.
func New() *Fake {
	return &Fake{
		Info: Info{
			Name: "laptop", OSType: "linux", KernelVersion: "7.0.0-43-generic", MemTotal: 16 << 30, NCPU: 8,
			CgroupVersion: "2", SecurityOptions: []string{"name=apparmor", "name=seccomp,profile=builtin", "name=cgroupns"},
			ServerVersion: "29.1.3", OperatingSystem: "Ubuntu 26.04.1 LTS",
		},
		Networks: []*Network{{ID: "bridgeid", Name: "bridge", Subnet: "172.17.0.0/16", Gateway: "172.17.0.1"}},
	}
}

// Serve serves the fake over TCP and returns its URL and a client for it.
func (f *Fake) Serve(t testing.TB) (string, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv.URL, srv.Client()
}

// ServeUnix serves the fake on a unix socket in a new temporary directory
// and returns the socket's path.
func (f *Fake) ServeUnix(t testing.TB) string {
	t.Helper()
	// A socket path is limited to about 100 bytes, which t.TempDir can
	// exceed, so the directory is made under the system's.
	dir, err := mkdirTemp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeAll(dir) })
	path := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(f)
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return path
}

// Container returns the container of that name, or nil.
func (f *Fake) Container(name string) *Container {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.container(name)
}

func (f *Fake) container(ref string) *Container {
	for _, c := range f.Containers {
		if c.Name == ref || c.ID == ref || (len(ref) >= 12 && strings.HasPrefix(c.ID, ref)) {
			return c
		}
	}
	return nil
}

func (f *Fake) network(ref string) *Network {
	for _, n := range f.Networks {
		if n.Name == ref || n.ID == ref {
			return n
		}
	}
	return nil
}

func (f *Fake) volume(name string) *Volume {
	for _, v := range f.Volumes {
		if v.Name == name {
			return v
		}
	}
	return nil
}

func (f *Fake) id(kind string) string {
	f.next++
	return fmt.Sprintf("%s%059d", kind[:5], f.next)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, format string, a ...any) {
	writeJSON(w, status, map[string]string{"message": fmt.Sprintf(format, a...)})
}

// matches reports whether labels satisfy a filters query's label filters.
func matches(labels map[string]string, q url.Values) bool {
	raw := q.Get("filters")
	if raw == "" {
		return true
	}
	var filters map[string][]string
	if err := json.Unmarshal([]byte(raw), &filters); err != nil {
		return false
	}
	for _, l := range filters["label"] {
		k, v, hasValue := strings.Cut(l, "=")
		got, ok := labels[k]
		if !ok || (hasValue && got != v) {
			return false
		}
	}
	return true
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path, ok := strings.CutPrefix(r.URL.Path, "/"+Version)
	if !ok {
		fail(w, http.StatusBadRequest, "want API %s, got %s", Version, r.URL.Path)
		return
	}
	if r.Method != http.MethodGet {
		f.Calls = append(f.Calls, r.Method+" "+path)
		if f.Fail != "" && strings.HasSuffix(path, f.Fail) {
			fail(w, http.StatusInternalServerError, "failing %s as asked", path)
			return
		}
	}
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && path == "/info":
		writeJSON(w, http.StatusOK, f.Info)
	case strings.HasPrefix(path, "/containers"):
		f.containers(w, r, strings.TrimPrefix(path, "/containers"), q)
	case strings.HasPrefix(path, "/networks"):
		f.networks(w, r, strings.TrimPrefix(path, "/networks"), q)
	case strings.HasPrefix(path, "/volumes"):
		f.volumes(w, r, strings.TrimPrefix(path, "/volumes"), q)
	case r.Method == http.MethodPost && path == "/images/create":
		img := q.Get("fromImage")
		if tag := q.Get("tag"); tag != "" {
			img += ":" + tag
		}
		f.Images = append(f.Images, img)
		writeJSON(w, http.StatusOK, map[string]string{"status": "Pulled " + img})
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/images/") && strings.HasSuffix(path, "/json"):
		img := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/json")
		if !slices.Contains(f.Images, img) {
			fail(w, http.StatusNotFound, "No such image: %s", img)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"Id": "sha256:" + img})
	default:
		fail(w, http.StatusNotFound, "page not found: %s %s", r.Method, path)
	}
}

type summaryPort struct {
	IP          string `json:"IP"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort"`
	Type        string `json:"Type"`
}

func (f *Fake) containers(w http.ResponseWriter, r *http.Request, path string, q url.Values) {
	switch {
	case r.Method == http.MethodGet && path == "/json":
		out := []map[string]any{}
		for _, c := range f.Containers {
			if q.Get("all") == "" && c.State != "running" {
				continue
			}
			if !matches(c.Labels, q) {
				continue
			}
			ports := []summaryPort{}
			if c.State == "running" {
				for _, p := range c.Ports {
					ports = append(ports, summaryPort{IP: p.HostIP, PrivatePort: p.Port, PublicPort: p.HostPort, Type: p.Protocol})
				}
			}
			out = append(out, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "Labels": c.Labels, "State": c.State, "Image": c.Image, "Ports": ports})
		}
		writeJSON(w, http.StatusOK, out)
	case r.Method == http.MethodPost && path == "/create":
		f.create(w, r, q.Get("name"))
	default:
		ref, action, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
		c := f.container(ref)
		if c == nil {
			fail(w, http.StatusNotFound, "No such container: %s", ref)
			return
		}
		switch {
		case r.Method == http.MethodGet && action == "json":
			writeJSON(w, http.StatusOK, inspect(c))
		case r.Method == http.MethodPost && action == "start":
			if c.State == "running" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			if c.Network != "" && c.NetworkID != "" && f.network(c.NetworkID) == nil {
				fail(w, http.StatusNotFound, "failed to set up container networking: network %s not found", c.NetworkID)
				return
			}
			c.State = "running"
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && action == "stop":
			if c.State != "running" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			c.State = "exited"
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && action == "":
			if c.State == "running" && q.Get("force") == "" {
				fail(w, http.StatusConflict, "cannot remove container %s: container is running: stop the container before removing or force remove", c.Name)
				return
			}
			f.Containers = slices.DeleteFunc(f.Containers, func(o *Container) bool { return o == c })
			w.WriteHeader(http.StatusNoContent)
		default:
			fail(w, http.StatusNotFound, "page not found: %s /containers%s", r.Method, path)
		}
	}
}

func inspect(c *Container) map[string]any {
	bindings := map[string][]map[string]string{}
	for _, p := range c.Ports {
		k := fmt.Sprintf("%d/%s", p.Port, p.Protocol)
		bindings[k] = append(bindings[k], map[string]string{"HostIp": p.HostIP, "HostPort": fmt.Sprint(p.HostPort)})
	}
	ip := ""
	if c.State == "running" {
		ip = c.IP
	}
	nets := map[string]any{}
	if c.Network != "" {
		nets[c.Network] = map[string]any{"IPAddress": ip, "NetworkID": c.NetworkID, "IPAMConfig": map[string]string{"IPv4Address": c.IP}}
	}
	return map[string]any{
		"Id":              c.ID,
		"Name":            "/" + c.Name,
		"Config":          map[string]any{"Image": c.Image, "Labels": c.Labels, "Env": c.Env},
		"State":           map[string]any{"Status": c.State},
		"HostConfig":      map[string]any{"NanoCpus": c.NanoCPUs, "Memory": c.Memory, "MemorySwap": c.Swap, "PortBindings": bindings},
		"NetworkSettings": map[string]any{"Networks": nets},
	}
}

// createBody is the part of POST /containers/create the fake reads.
type createBody struct {
	Hostname     string              `json:"Hostname"`
	Image        string              `json:"Image"`
	Env          []string            `json:"Env"`
	Labels       map[string]string   `json:"Labels"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	HostConfig   struct {
		Privileged     bool     `json:"Privileged"`
		SecurityOpt    []string `json:"SecurityOpt"`
		NanoCpus       int64    `json:"NanoCpus"`
		Memory         int64    `json:"Memory"`
		MemorySwap     int64    `json:"MemorySwap"`
		ReadonlyRootfs bool     `json:"ReadonlyRootfs"`
		UsernsMode     string   `json:"UsernsMode"`
		Mounts         []struct {
			Type   string `json:"Type"`
			Source string `json:"Source"`
			Target string `json:"Target"`
		} `json:"Mounts"`
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
	} `json:"HostConfig"`
	NetworkingConfig struct {
		EndpointsConfig map[string]struct {
			IPAMConfig struct {
				IPv4Address string `json:"IPv4Address"`
			} `json:"IPAMConfig"`
		} `json:"EndpointsConfig"`
	} `json:"NetworkingConfig"`
}

func (f *Fake) create(w http.ResponseWriter, r *http.Request, name string) {
	var b createBody
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, "%v", err)
		return
	}
	if f.container(name) != nil {
		fail(w, http.StatusConflict, "Conflict. The container name %q is already in use", "/"+name)
		return
	}
	if !slices.Contains(f.Images, b.Image) {
		fail(w, http.StatusNotFound, "No such image: %s", b.Image)
		return
	}
	c := &Container{
		ID: f.id("container"), Name: name, Image: b.Image, Labels: b.Labels, State: "created", Env: b.Env,
		NanoCPUs: b.HostConfig.NanoCpus, Memory: b.HostConfig.Memory, Swap: b.HostConfig.MemorySwap,
		Privileged: b.HostConfig.Privileged, ReadOnly: b.HostConfig.ReadonlyRootfs, SecurityOpt: b.HostConfig.SecurityOpt,
		UsernsMode: b.HostConfig.UsernsMode,
	}
	for netName, ep := range b.NetworkingConfig.EndpointsConfig {
		n := f.network(netName)
		if n == nil {
			fail(w, http.StatusNotFound, "network %s not found", netName)
			return
		}
		ip, err := netip.ParseAddr(ep.IPAMConfig.IPv4Address)
		subnet := netip.MustParsePrefix(n.Subnet)
		if err != nil || !subnet.Contains(ip) {
			fail(w, http.StatusBadRequest, "invalid address %q for network %s", ep.IPAMConfig.IPv4Address, netName)
			return
		}
		for _, o := range f.Containers {
			if o.onNetwork(n) && o.IP == ip.String() {
				fail(w, http.StatusForbidden, "Address already in use")
				return
			}
		}
		c.Network, c.NetworkID, c.IP = n.Name, n.ID, ip.String()
	}
	for _, m := range b.HostConfig.Mounts {
		c.Mounts = append(c.Mounts, Mount{Type: m.Type, Source: m.Source, Target: m.Target})
		if m.Type == "volume" && m.Source != "" && f.volume(m.Source) == nil {
			// Docker makes a named volume a mount names, without labels.
			f.Volumes = append(f.Volumes, &Volume{Name: m.Source, Labels: map[string]string{}})
		}
	}
	for k, bs := range b.HostConfig.PortBindings {
		var port int
		var proto string
		fmt.Sscanf(strings.Replace(k, "/", " ", 1), "%d %s", &port, &proto)
		for _, hb := range bs {
			var hp int
			fmt.Sscanf(hb.HostPort, "%d", &hp)
			c.Ports = append(c.Ports, Port{HostIP: hb.HostIP, HostPort: hp, Port: port, Protocol: proto})
		}
	}
	slices.SortFunc(c.Ports, func(a, b Port) int { return a.HostPort - b.HostPort })
	f.Containers = append(f.Containers, c)
	writeJSON(w, http.StatusCreated, map[string]any{"Id": c.ID, "Warnings": []string{}})
}

func (f *Fake) networks(w http.ResponseWriter, r *http.Request, path string, q url.Values) {
	resource := func(n *Network) map[string]any {
		// Docker lists a network's running containers alone.
		eps := map[string]any{}
		for _, c := range f.Containers {
			if c.onNetwork(n) && c.State == "running" {
				eps[c.ID] = map[string]string{"Name": c.Name, "IPv4Address": c.IP + "/" + strings.SplitN(n.Subnet, "/", 2)[1]}
			}
		}
		return map[string]any{
			"Name": n.Name, "Id": n.ID, "Driver": "bridge", "Labels": n.Labels,
			"IPAM":       map[string]any{"Config": []map[string]string{{"Subnet": n.Subnet, "Gateway": n.Gateway}}},
			"Containers": eps,
		}
	}
	switch {
	case r.Method == http.MethodGet && path == "":
		out := []map[string]any{}
		for _, n := range f.Networks {
			if matches(n.Labels, q) {
				out = append(out, resource(n))
			}
		}
		writeJSON(w, http.StatusOK, out)
	case r.Method == http.MethodPost && path == "/create":
		var b struct {
			Name   string            `json:"Name"`
			Labels map[string]string `json:"Labels"`
			IPAM   struct {
				Config []struct{ Subnet, Gateway string } `json:"Config"`
			} `json:"IPAM"`
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil || len(b.IPAM.Config) != 1 {
			fail(w, http.StatusBadRequest, "bad network body: %v", err)
			return
		}
		if f.network(b.Name) != nil {
			fail(w, http.StatusConflict, "network with name %s already exists", b.Name)
			return
		}
		want := netip.MustParsePrefix(b.IPAM.Config[0].Subnet)
		for _, n := range f.Networks {
			if netip.MustParsePrefix(n.Subnet).Overlaps(want) {
				fail(w, http.StatusForbidden, "Pool overlaps with other one on this address space")
				return
			}
		}
		n := &Network{ID: f.id("network"), Name: b.Name, Labels: b.Labels, Subnet: b.IPAM.Config[0].Subnet, Gateway: b.IPAM.Config[0].Gateway}
		f.Networks = append(f.Networks, n)
		writeJSON(w, http.StatusCreated, map[string]string{"Id": n.ID})
	default:
		ref := strings.TrimPrefix(path, "/")
		n := f.network(ref)
		if n == nil {
			fail(w, http.StatusNotFound, "network %s not found", ref)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, resource(n))
		case http.MethodDelete:
			// Docker refuses only while a container on the network runs;
			// a stopped one keeps an endpoint on a network that is gone.
			for _, c := range f.Containers {
				if c.onNetwork(n) && (c.State == "running" || c.State == "paused" || c.State == "restarting") {
					fail(w, http.StatusForbidden, "error while removing network: network %s has active endpoints", n.Name)
					return
				}
			}
			f.Networks = slices.DeleteFunc(f.Networks, func(o *Network) bool { return o == n })
			w.WriteHeader(http.StatusNoContent)
		default:
			fail(w, http.StatusNotFound, "page not found")
		}
	}
}

func (f *Fake) volumes(w http.ResponseWriter, r *http.Request, path string, q url.Values) {
	switch {
	case r.Method == http.MethodGet && path == "":
		out := []Volume{}
		for _, v := range f.Volumes {
			if matches(v.Labels, q) {
				out = append(out, *v)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"Volumes": out})
	case r.Method == http.MethodPost && path == "/create":
		var b Volume
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			fail(w, http.StatusBadRequest, "%v", err)
			return
		}
		if v := f.volume(b.Name); v != nil {
			writeJSON(w, http.StatusCreated, v)
			return
		}
		f.Volumes = append(f.Volumes, &b)
		writeJSON(w, http.StatusCreated, b)
	default:
		name := strings.TrimPrefix(path, "/")
		v := f.volume(name)
		if v == nil {
			fail(w, http.StatusNotFound, "get %s: no such volume", name)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, v)
		case http.MethodDelete:
			for _, c := range f.Containers {
				for _, m := range c.Mounts {
					if m.Source == name {
						fail(w, http.StatusConflict, "remove %s: volume is in use - [%s]", name, c.ID)
						return
					}
				}
			}
			f.Volumes = slices.DeleteFunc(f.Volumes, func(o *Volume) bool { return o == v })
			w.WriteHeader(http.StatusNoContent)
		default:
			fail(w, http.StatusNotFound, "page not found")
		}
	}
}

func mkdirTemp() (string, error) { return os.MkdirTemp("", "dockerfake") }

func removeAll(dir string) { os.RemoveAll(dir) }
