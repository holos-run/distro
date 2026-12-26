package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.holos.run/distro/providers/docker"
	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/internal/dockerfake"
	"go.holos.run/distro/providers/proxmox"
	"go.holos.run/distro/providers/talos"
)

// testSite is the tests' site directory, testdata/site: a network.json and
// four Proxmox clusters, treasury, cartography, marina and shipyard, in the
// shape of a site of three Proxmox nodes, in RFC 5737 addresses. It is an
// absolute path, since tests change the working directory.
var testSite = func() string {
	p, err := filepath.Abs(filepath.Join("testdata", "site"))
	if err != nil {
		panic(err)
	}
	return p
}()

// testNetwork is the test site's network.json.
var testNetwork = func() proxmox.Network {
	n, err := proxmox.LoadNetwork(filepath.Join(testSite, proxmox.NetworkFile))
	if err != nil {
		panic(err)
	}
	return n
}()

// env is an environment of m's variables, with HOLOS_SITE_DIR the test site
// unless m sets it, to "" for none.
func env(m map[string]string) func(string) string {
	return func(k string) string {
		if v, ok := m[k]; ok || k != "HOLOS_SITE_DIR" {
			return v
		}
		return testSite
	}
}

// The checks below all fail before any request is sent, so they need no
// Proxmox to talk to. Those that name treasury read the test site's config.
func TestRunRejects(t *testing.T) {
	full := map[string]string{
		"PROXMOX_URL":          "https://pve.example.org:8006",
		"PROXMOX_TOKEN_ID":     "holos@pve!distro",
		"PROXMOX_TOKEN_SECRET": "x",
	}
	without := func(k string) map[string]string {
		m := map[string]string{}
		for kk, v := range full {
			if kk != k {
				m[kk] = v
			}
		}
		return m
	}
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"no command", nil, full, "no command"},
		{"unknown command", []string{"frobnicate"}, full, "unknown command"},
		{"stray argument", []string{"list", "extra"}, full, "takes no arguments"},
		{"no endpoint", []string{"list", "-cluster", "treasury"}, without("PROXMOX_URL"), "PROXMOX_URL"},
		{"http endpoint", []string{"list", "-cluster", "treasury"}, map[string]string{"PROXMOX_URL": "http://pve-a:8006", "PROXMOX_TOKEN_ID": "a@pve!b", "PROXMOX_TOKEN_SECRET": "x"}, "want https"},
		{"no secret", []string{"list", "-cluster", "treasury"}, without("PROXMOX_TOKEN_SECRET"), "PROXMOX_TOKEN_SECRET"},
		{"ca and insecure", []string{"list", "-ca-file", "x.pem", "-insecure"}, full, "mutually exclusive"},
		{"missing config", []string{"create", "-config", "/nonexistent/talosvm.json"}, full, "no such file"},
		{"no cluster", []string{"create"}, full, "cluster is required"},
		{"ingress address", []string{"create", "-cluster", "treasury", "-first-address", "192.0.2.45"}, full, "reserved (ingress)"},
		{"manual address", []string{"create", "-cluster", "treasury", "-first-address", "192.0.2.22"}, full, "reserved (manual)"},
		{"secret in token ID", []string{"list", "-cluster", "treasury"}, map[string]string{"PROXMOX_URL": "https://pve-a:8006", "PROXMOX_TOKEN_ID": "0b1c2d3e-secret", "PROXMOX_TOKEN_SECRET": "holos@pve!distro"}, "want USER@REALM!TOKENID"},
		{"credentials in URL", []string{"list", "-cluster", "treasury"}, map[string]string{"PROXMOX_URL": "https://u:0b1c2d3e-secret@pve-a:8006", "PROXMOX_TOKEN_ID": "a@pve!b", "PROXMOX_TOKEN_SECRET": "x"}, "without credentials"},
		{"restart mode", []string{"restart", "-cluster", "treasury", "-mode", "halt"}, full, `mode "halt"`},
		{"restart no cluster", []string{"restart", "-kubectl", "/bin/true"}, full, "cluster is required"},
		{"restart node twice", []string{"restart", "-cluster", "treasury", "-nodes", "treasury-general-1,treasury-general-1"}, full, "named twice"},
		{"restart daemonset", []string{"restart", "-cluster", "treasury", "-require-daemonsets", "cilium"}, full, "want namespace/name"},
		{"restart shutdown timeout", []string{"restart", "-cluster", "treasury", "-mode", "power-cycle", "-timeout", "1m", "-shutdown-timeout", "5m"}, full, "less than the timeout"},
		{"restart no kubectl", []string{"restart", "-cluster", "treasury", "-kubectl", "/nonexistent/kubectl"}, full, "-kubectl"},
		{"restart no talosctl", []string{"restart", "-cluster", "treasury", "-kubectl", "/bin/true", "-talosctl", "/nonexistent/talosctl"}, full, "-talosctl"},
		{"off subnet", []string{"create", "-cluster", "treasury", "-first-address", "198.51.100.50"}, full, "outside the node subnet"},
		{"resize no cluster", []string{"resize"}, full, "cluster is required"},
		{"resize missing config", []string{"resize", "-config", "/nonexistent/talosvm.json"}, full, "no such file"},
		{"resize takes no -yes", []string{"resize", "-cluster", "treasury", "-yes"}, full, "flag provided but not defined"},
		{"resize node twice", []string{"resize", "-cluster", "treasury", "-nodes", "treasury-cp-1,treasury-cp-1"}, full, "named twice"},
		{"resize bad node", []string{"resize", "-cluster", "treasury", "-nodes", "Treasury-cp-1"}, full, "not a VM name"},
		{"resize no endpoint", []string{"resize", "-cluster", "treasury", "-dry-run"}, without("PROXMOX_URL"), "PROXMOX_URL"},
		{"untrust no fingerprint", []string{"untrust", "-cluster", "tidepool"}, full, "-sha256 is required"},
		{"untrust bad fingerprint", []string{"untrust", "-cluster", "tidepool", "-sha256", "AB:CD"}, full, "not a SHA-256 fingerprint"},
		{"untrust no cluster", []string{"untrust", "-sha256", strings.Repeat("ab", 32)}, full, "name the cluster"},
		{"mesh no cluster", []string{"mesh"}, nil, "name the cluster to check"},
		{"mesh cluster path", []string{"mesh", "-cluster", "../treasury"}, nil, "name the cluster to check"},
		{"mesh no kubeconfig", []string{"mesh", "-cluster", "treasury"}, map[string]string{"HOLOS_TALOS_DIR": "/nonexistent"}, "/nonexistent/treasury/kubeconfig"},
		{"mesh no kubectl", []string{"mesh", "-cluster", "treasury", "-kubeconfig", "/dev/null", "-kubectl", "/nonexistent/kubectl"}, nil, "-kubectl"},
		{"mesh grace", []string{"mesh", "-cluster", "treasury", "-grace", "0s"}, nil, "positive durations"},
		{"mesh max repairs", []string{"mesh", "-cluster", "treasury", "-max-repairs", "0"}, nil, "-max-repairs: want at least 1"},
		{"mesh takes no -nodes", []string{"mesh", "-cluster", "treasury", "-nodes", "a"}, nil, "flag provided but not defined"},
	} {
		err := run(context.Background(), tc.args, io.Discard, io.Discard, env(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
		if err != nil && strings.Contains(err.Error(), "0b1c2d3e") {
			t.Errorf("%s: error echoes a secret: %v", tc.name, err)
		}
	}
}

// untrust reads the stores and says so of a root that is in none of them,
// printing no command.
func TestUntrustCommand(t *testing.T) {
	var out strings.Builder
	fp := strings.Repeat("ab", 32)
	err := run(context.Background(), []string{"untrust", "-cluster", "tidepool", "-sha256", fp}, &out, io.Discard, env(map[string]string{"HOME": t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "The root with sha256 AB:AB:") || !strings.Contains(out.String(), "is in none of the trust stores read here") || strings.Contains(out.String(), "sudo") {
		t.Errorf("output:\n%s", out.String())
	}
}

// resize takes -workers as create does, through the same override, so a
// cluster made with -workers is resized with the same pool. Each case fails
// before any request is sent: on the config, or, once the config is valid,
// on the missing endpoint.
func TestWorkersFlag(t *testing.T) {
	noPools := filepath.Join(t.TempDir(), "nopools.json")
	if err := os.WriteFile(noPools, []byte(`{"pools":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"create", "resize"} {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"-workers", "5"}, "PROXMOX_URL"},
			{[]string{"-workers", "250"}, "pools[0] VM"},
			{[]string{"-config", noPools, "-workers", "2"}, "-workers: the config has no pools"},
		} {
			args := append([]string{cmd, "-cluster", "treasury"}, tc.args...)
			err := run(context.Background(), args, io.Discard, io.Discard, env(nil))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v: err = %v, want it to mention %q", args, err, tc.want)
			}
		}
	}
}

// The config file keeps the flat keys it had before the split, half of them
// the Talos layer's and half the Proxmox provider's: the file README.md shows
// is the defaults with a cluster and the site's first address.
func TestConfigFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "talosvm.json")
	if err := os.WriteFile(file, []byte(`{
  "cluster": "treasury",
  "talosVersion": "v1.14.4",
  "nodes": [],
  "diskStorage": "local-zfs",
  "isoStorage": "garage",
  "snippetStorage": "garage",
  "diskSSD": true,
  "bridge": "k8s",
  "searchDomain": "lan",
  "firstAddress": "192.0.2.50",
  "controlPlane": { "count": 1, "cores": 2, "memoryMiB": 8192, "diskGiB": 32 },
  "pools": [
    { "name": "general", "count": 3, "cores": 4, "memoryMiB": 16384, "diskGiB": 64 }
  ]
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := defaultConfig()
	if err := talos.Decode(file, &got); err != nil {
		t.Fatal(err)
	}
	want := defaultConfig()
	want.siteDefaults(testNetwork)
	want.Cluster = "treasury"
	want.Nodes = []string{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("config =\n%+v\nwant\n%+v", got, want)
	}
	if err := errors.Join(got.TalosConfig.Validate(testNetwork.CheckNodeAddress), got.ProxmoxConfig.Validate()); err != nil {
		t.Errorf("the README's config is invalid: %v", err)
	}
}

// committedCluster reads a cluster's config over the defaults, as run does:
// the test site's, or the distro's own, such as tidepool's.
func committedCluster(t *testing.T, name string) config {
	t.Helper()
	path, err := clusterConfigPath(name, testSite)
	if err != nil {
		t.Fatal(err)
	}
	cfg := defaultConfig()
	if err := talos.Decode(path, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.siteDefaults(testNetwork)
	return cfg
}

// Every cluster's config is valid for both layers and names the directory it
// is in, since -cluster finds it by that name and overrides what it says. Each
// states its own version and first address, since the cluster steps take the
// version from the file alone and a file without an address would land on the
// site's first, and no two clusters of a site share an address. The clusters
// are the distro's own, tidepool, and the test site's; with HOLOS_SITE_DIR
// set, the named site's are checked against its network.json too, which is
// how a site directory such as the garage's checks its files.
func TestCommittedClusters(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root, ok := repoRoot(dir)
	if !ok {
		t.Fatalf("no repository root above %s", dir)
	}
	type site struct {
		name, dir string
		network   proxmox.Network
		want      []string
	}
	sites := []site{
		{"the distro", filepath.Join(root, clusterConfigDir), proxmox.Network{}, []string{"tidepool"}},
		{"the test site", filepath.Join(testSite, siteClustersDir), testNetwork, []string{"cartography", "marina", "shipyard", "treasury"}},
	}
	// The example site an adopter copies (examples/site/README.md).
	example := filepath.Join(root, "examples", "site")
	exampleNetwork, err := proxmox.LoadNetwork(filepath.Join(example, proxmox.NetworkFile))
	if err != nil {
		t.Fatal(err)
	}
	sites = append(sites, site{"the example site", filepath.Join(example, siteClustersDir), exampleNetwork, []string{"estuary"}})
	if d := os.Getenv("HOLOS_SITE_DIR"); d != "" {
		n, err := proxmox.LoadNetwork(filepath.Join(d, proxmox.NetworkFile))
		if err != nil {
			t.Fatal(err)
		}
		sites = append(sites, site{"HOLOS_SITE_DIR", filepath.Join(d, siteClustersDir), n, nil})
	}
	for _, s := range sites {
		t.Run(s.name, func(t *testing.T) {
			entries, err := os.ReadDir(s.dir)
			if err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			owners := map[netip.Addr]string{}
			for _, e := range entries {
				if !e.IsDir() {
					// A site may say what its clusters directory is in a
					// README beside them.
					if !strings.HasSuffix(e.Name(), ".md") {
						t.Errorf("%s: want one directory per cluster", e.Name())
					}
					continue
				}
				seen[e.Name()] = true
				file := filepath.Join(s.dir, e.Name(), clusterConfigFile)
				var stated config
				if err := talos.Decode(file, &stated); err != nil {
					t.Fatal(err)
				}
				if stated.TalosVersion == "" {
					t.Errorf("%s: the file sets no talosVersion", e.Name())
				}
				if stated.FirstAddress == "" {
					t.Errorf("%s: the file sets no firstAddress", e.Name())
				}
				cfg := defaultConfig()
				if err := talos.Decode(file, &cfg); err != nil {
					t.Fatal(err)
				}
				if cfg.Cluster != e.Name() {
					t.Errorf("%s: cluster = %q, want the directory's name", e.Name(), cfg.Cluster)
				}
				// Each is valid by its own provider's rules: Proxmox's node
				// addresses, on the site's network, and settings, or Docker's
				// subnet and the addresses in it.
				if err := cfg.validate(s.network); err != nil {
					t.Errorf("%s: %v", e.Name(), err)
					continue
				}
				specs, err := cfg.TalosConfig.Specs()
				if err != nil {
					t.Errorf("%s: %v", e.Name(), err)
					continue
				}
				for _, sp := range specs {
					if other, dup := owners[sp.Address]; dup {
						t.Errorf("%s: %s is also %s's", e.Name(), sp.Address, other)
					}
					owners[sp.Address] = e.Name()
				}
			}
			for _, name := range s.want {
				if !seen[name] {
					t.Errorf("no config for %s", name)
				}
			}
		})
	}
}

// The test site's treasury is the defaults, at the site's first address.
func TestTreasuryIsTheDefaults(t *testing.T) {
	want := defaultConfig()
	want.siteDefaults(testNetwork)
	want.Cluster = "treasury"
	if got := committedCluster(t, "treasury"); !reflect.DeepEqual(got, want) {
		t.Errorf("config =\n%+v\nwant\n%+v", got, want)
	}
}

// Cartography takes slot 2 at treasury's sizes, a patch ahead of it.
func TestCartography(t *testing.T) {
	cfg := committedCluster(t, "cartography")
	if cfg.TalosVersion != "v1.14.5" {
		t.Errorf("talosVersion = %q", cfg.TalosVersion)
	}
	specs, err := cfg.Specs()
	if err != nil {
		t.Fatal(err)
	}
	type vm struct {
		name, address string
		size          infra.Size
		diskGiB       int
	}
	// The disk is the config's, which the Talos layer asks of compute's
	// disks when it creates the VMs.
	var got []vm
	for i, s := range specs {
		disk := cfg.Pools[0].DiskGiB
		if i == 0 {
			disk = cfg.ControlPlane.DiskGiB
		}
		got = append(got, vm{s.Name, s.Address.String(), s.Size, disk})
	}
	cp, worker := infra.Size{Cores: 2, MemoryMiB: 8192}, infra.Size{Cores: 4, MemoryMiB: 16384}
	want := []vm{
		{"cartography-cp-1", "192.0.2.60", cp, 32},
		{"cartography-general-1", "192.0.2.61", worker, 64},
		{"cartography-general-2", "192.0.2.62", worker, 64},
		{"cartography-general-3", "192.0.2.63", worker, 64},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("specs = %+v\nwant %+v", got, want)
	}
}

// tidepool is the laptop cluster, Talos containers on Docker: one control plane
// and one general worker at fixed addresses on its Docker network's subnet,
// sized by memory limit with no disk, each with its eviction margin, and the
// worker publishing the ingress gateway's node ports on the host's loopback.
func TestTidepool(t *testing.T) {
	cfg := committedCluster(t, "tidepool")
	if cfg.Provider != providerDocker {
		t.Errorf("provider = %q, want %q", cfg.Provider, providerDocker)
	}
	if cfg.TalosVersion != "v1.14.7" {
		t.Errorf("talosVersion = %q", cfg.TalosVersion)
	}
	if v := cfg.KubernetesVersion; v == nil || *v != "1.37.2" {
		t.Errorf("kubernetesVersion = %v, want 1.37.2", v)
	}
	if cfg.Endpoint != nil {
		t.Errorf("endpoint = %q, want none: the issuer is the control plane's address", *cfg.Endpoint)
	}
	if cfg.Subnet != "10.213.17.0/24" || cfg.Network != "tidepool" {
		t.Errorf("subnet %q on network %q, want 10.213.17.0/24 on tidepool, as holos/clusters.cue records", cfg.Subnet, cfg.Network)
	}
	if !reflect.DeepEqual(cfg.ProxmoxConfig, proxmox.Default()) {
		t.Errorf("tidepool sets Proxmox's settings: %+v", cfg.ProxmoxConfig)
	}
	specs, err := cfg.Specs()
	if err != nil {
		t.Fatal(err)
	}
	type vm struct {
		name, address string
		size          infra.Size
	}
	var got []vm
	for _, s := range specs {
		got = append(got, vm{s.Name, s.Address.String(), s.Size})
	}
	want := []vm{
		{"tidepool-cp-1", "10.213.17.10", infra.Size{Cores: 2, MemoryMiB: 3584}},
		{"tidepool-general-1", "10.213.17.11", infra.Size{Cores: 4, MemoryMiB: 7168}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("specs = %+v\nwant %+v", got, want)
	}
	if cfg.ControlPlane.DiskGiB != 0 || cfg.Pools[0].DiskGiB != 0 {
		t.Errorf("diskGiB = %d and %d, want none: a container runs from its image", cfg.ControlPlane.DiskGiB, cfg.Pools[0].DiskGiB)
	}
	// providers/talos/README.md's margins, which holos/rendertest's
	// TestTidepoolWorkerMemoryRequests reads.
	if cfg.ControlPlane.EvictionMarginMiB != 398 || cfg.Pools[0].EvictionMarginMiB != 654 {
		t.Errorf("evictionMarginMiB = %d and %d, want 398 and 654", cfg.ControlPlane.EvictionMarginMiB, cfg.Pools[0].EvictionMarginMiB)
	}
	ports := map[int]int{}
	for _, p := range cfg.Pools[0].PublishedPorts {
		if p.HostAddress != "" {
			t.Errorf("publishedPorts: %d bound to %s, want loopback, the default", p.HostPort, p.HostAddress)
		}
		ports[p.HostPort] = p.Port
	}
	if !reflect.DeepEqual(ports, map[int]int{443: 30443, 80: 30080}) {
		t.Errorf("publishedPorts = %v, want 443 to 30443 and 80 to 30080, the hostPort ingress's node ports", ports)
	}

	root := fakeRepo(t, map[string]string{"lab": `{"provider": "kvm", "firstAddress": "192.0.2.60"}`})
	t.Chdir(root)
	if err := runCommand("create", "lab"); err == nil || !strings.Contains(err.Error(), `provider "kvm": want proxmox or docker`) {
		t.Errorf("create lab: err = %v, want the unknown provider refused", err)
	}
}

// tidepoolFile is tidepool's committed config, to run talosvm on against a
// fake Docker, whose host has nothing bound and no route the subnet overlaps.
func tidepoolFile(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "clusters", "tidepool", clusterConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// talosvm wires the Docker provider in for a config naming it: create makes
// tidepool's containers on the Docker at DOCKER_HOST, list shows them with
// their addresses and container IDs, destroy prints its calls and with -yes
// sends them, and resize is refused for the capability Docker lacks. Nothing
// talks to Proxmox, and no Proxmox setting is needed.
func TestDockerProvider(t *testing.T) {
	f := dockerfake.New()
	sock := f.ServeUnix(t)
	root := fakeRepo(t, map[string]string{"tidepool": tidepoolFile(t)})
	t.Chdir(root)
	getenv := env(map[string]string{"DOCKER_HOST": "unix://" + sock})
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		err := run(context.Background(), args, &out, io.Discard, getenv)
		return out.String(), err
	}
	hostListeners, hostRoutes = func() ([]docker.Listener, error) { return nil, nil }, func() ([]docker.Route, error) { return nil, nil }
	t.Cleanup(func() { hostListeners, hostRoutes = nil, nil })

	out, err := run("check", "-cluster", "tidepool")
	if err != nil || out != "Docker at "+sock+" can run Talos containers: it answers, on Linux, rootful, with cgroup v2\nits kernel, 7.0.0-43-generic, runs Talos v1.14.7 as a container\ncreate would make 2 machines of cluster tidepool, and 0 exist\n" || len(f.Calls) != 0 {
		t.Errorf("check: %v, calls %v\n%s", err, f.Calls, out)
	}
	// check is the whole preflight: a host port in use, a route over the
	// subnet, too few CPUs and too little memory each fail it, and it
	// makes nothing.
	for _, tc := range []struct {
		name  string
		setup func()
		want  string
	}{
		{"port", func() {
			hostListeners = func() ([]docker.Listener, error) {
				return []docker.Listener{{Protocol: "tcp", AddrPort: netip.MustParseAddrPort("0.0.0.0:443")}}, nil
			}
		}, "host port 127.0.0.1:443/tcp is in use on the host"},
		{"route", func() {
			hostRoutes = func() ([]docker.Route, error) {
				return []docker.Route{{Interface: "wg0", Prefix: netip.MustParsePrefix("10.213.0.0/16")}}, nil
			}
		}, "subnet 10.213.17.0/24 overlaps the host's route to 10.213.0.0/16 on wg0"},
		{"CPUs", func() { f.Info.NCPU = 2 }, "asks for 4 CPUs, more than the host's 2"},
		{"memory", func() { f.Info.MemTotal = 8 << 30 }, "more than the host's 8192 MiB"},
	} {
		info := f.Info
		tc.setup()
		if _, err := run("check", "-cluster", "tidepool"); err == nil || !strings.Contains(err.Error(), tc.want) || len(f.Calls) != 0 {
			t.Errorf("check with a %s taken: %v, calls %v, want %q", tc.name, err, f.Calls, tc.want)
		}
		f.Info = info
		hostListeners, hostRoutes = func() ([]docker.Listener, error) { return nil, nil }, func() ([]docker.Route, error) { return nil, nil }
	}
	if out, err := run("create", "-cluster", "tidepool", "-dry-run"); err != nil || len(f.Calls) != 0 || !strings.Contains(out, "dry run: sent none of these 12 calls") {
		t.Errorf("create -dry-run: %v, calls %v\n%s", err, f.Calls, out)
	}
	if out, err := run("create", "-cluster", "tidepool"); err != nil || len(f.Containers) != 2 || !strings.Contains(out, "image ghcr.io/siderolabs/talos:v1.14.7\n") {
		t.Fatalf("create: %v\n%s", err, out)
	}
	cp := f.Container("tidepool-cp-1")
	out, err = run("list", "-cluster", "tidepool")
	wantList := "NAME                CONTAINER     REGION  NODE    ROLE          POOL     ADDRESS       STATUS   CORES  MEMORY   PENDING\n" +
		"tidepool-cp-1       " + cp.ID[:12] + "  docker  laptop  controlplane  -        10.213.17.10  running  2      3584MiB  -\n"
	if err != nil || !strings.HasPrefix(out, wantList) || !strings.Contains(out, "tidepool-general-1") {
		t.Errorf("list: %v\n%s\nwant it to start\n%s", err, out, wantList)
	}
	out, err = run("list", "-cluster", "tidepool", "-json")
	if err != nil || !strings.Contains(out, `"id": "`+cp.ID[:12]+`"`) || strings.Contains(out, "vmid") {
		t.Errorf("list -json: %v\n%s", err, out)
	}
	if _, err := run("resize", "-cluster", "tidepool"); err == nil || !strings.Contains(err.Error(), "needs resize with a power cycle, which Docker lacks") {
		t.Errorf("resize: %v", err)
	}
	// A reboot is refused by name too, before anything is cordoned: Talos
	// refuses one in a container.
	f.Calls = nil
	if _, err := run("restart", "-cluster", "tidepool", "-kubectl", "/bin/true", "-talosctl", "/bin/true"); err == nil || !strings.Contains(err.Error(), "Talos refuses a reboot in a container") || len(f.Calls) != 0 {
		t.Errorf("restart: %v, calls %v", err, f.Calls)
	}
	f.Calls = nil
	if out, err := run("destroy", "-cluster", "tidepool"); err != nil || len(f.Calls) != 0 || !strings.Contains(out, "dry run: sent none of these 11 calls") {
		t.Errorf("destroy: %v, calls %v\n%s", err, f.Calls, out)
	}
	if _, err := run("destroy", "-cluster", "tidepool", "-yes"); err != nil || len(f.Containers) != 0 || len(f.Volumes) != 0 || len(f.Networks) != 1 {
		t.Errorf("destroy -yes: %v, left %d containers, %d volumes, %d networks", err, len(f.Containers), len(f.Volumes), len(f.Networks))
	}

	// A host whose kernel is below Talos v1.14's floor is refused before
	// anything is made.
	f.Info.KernelVersion = "6.12.113+deb13-amd64"
	f.Calls = nil
	if _, err := run("create", "-cluster", "tidepool"); err == nil || !strings.Contains(err.Error(), "Talos v1.14.7 cannot run as a container on host kernel 6.12.113+deb13-amd64") || len(f.Calls) != 0 {
		t.Errorf("create on kernel 6.12: %v, calls %v", err, f.Calls)
	}
	if _, err := run("check", "-cluster", "tidepool"); err == nil || !strings.Contains(err.Error(), "cannot run as a container") {
		t.Errorf("check on kernel 6.12: %v", err)
	}
}

// A file sets its own provider's settings alone, and the Docker provider
// reaches a local socket alone.
func TestProviderSettings(t *testing.T) {
	tp := strings.Replace(tidepoolFile(t), `"subnet": "10.213.17.0/24",`, "", 1)
	root := fakeRepo(t, map[string]string{
		"garage":   `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.90","subnet":"10.213.17.0/24"}`,
		"mixed":    strings.Replace(tidepoolFile(t), `"bridge": "tidepool",`, `"bridge": "tidepool", "searchDomain": "example",`, 1),
		"nosubnet": tp,
		"tidepool": tidepoolFile(t),
	})
	t.Chdir(root)
	for _, tc := range []struct{ cluster, want string }{
		{"garage", "sets subnet, a setting of the Docker provider, and its provider is Proxmox"},
		{"mixed", `names provider "docker" and sets Proxmox's settings`},
		{"nosubnet", "subnet is required"},
	} {
		if err := runCommand("create", tc.cluster); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("create %s: %v, want %q", tc.cluster, err, tc.want)
		}
	}
	err := run(context.Background(), []string{"list", "-cluster", "tidepool"}, io.Discard, io.Discard, env(map[string]string{"DOCKER_HOST": "tcp://10.0.0.1:2375"}))
	if err == nil || !strings.Contains(err.Error(), `DOCKER_HOST "tcp://10.0.0.1:2375": want unix:///path/to/docker.sock`) {
		t.Errorf("list over tcp: %v", err)
	}
}

// fakeRepo makes a directory tree that passes for the repository, with the
// named clusters' config files holding the given text, and returns its root.
func fakeRepo(t *testing.T, clusters map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module "+repoModule+"\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, text := range clusters {
		dir := filepath.Join(root, clusterConfigDir, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, clusterConfigFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// runCommand runs cmd -cluster name with no environment. restart needs a
// kubectl and a talosctl to get as far as the endpoint check, and CI has
// neither.
func runCommand(cmd, cluster string) error {
	args := []string{cmd, "-cluster", cluster}
	if cmd == "restart" {
		args = append(args, "-kubectl", "/bin/true", "-talosctl", "/bin/true")
	}
	return run(context.Background(), args, io.Discard, io.Discard, env(nil))
}

// -cluster alone reads the cluster's file, from anywhere in the repository. The
// file's address shows it was read: the defaults would pass.
func TestClusterConfigIsTheDefault(t *testing.T) {
	root := fakeRepo(t, map[string]string{"lab": `{"firstAddress":"192.0.2.45"}`})
	sub := filepath.Join(root, "providers")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, wd := range []string{root, sub} {
		t.Chdir(wd)
		for _, cmd := range []string{"create", "resize"} {
			if err := runCommand(cmd, "lab"); err == nil || !strings.Contains(err.Error(), "reserved (ingress)") {
				t.Errorf("%s from %s: err = %v, want the file's address refused", cmd, wd, err)
			}
		}
	}
}

// create and resize refuse a cluster with no file, naming the path, from
// anywhere in the repository; the commands that only find a cluster's VMs go
// on to the next check, the endpoint, without it. Reaching PROXMOX_URL shows
// that they got past the config, without any request being sent.
func TestMissingClusterConfig(t *testing.T) {
	root := fakeRepo(t, nil)
	sub := filepath.Join(root, "providers", "talos", "patches")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, clusterConfigDir, "nosuch", clusterConfigFile)
	for _, wd := range []string{root, sub} {
		t.Chdir(wd)
		for _, cmd := range []string{"create", "resize"} {
			err := runCommand(cmd, "nosuch")
			if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "-config") {
				t.Errorf("%s from %s: err = %v, want it to name %s and -config", cmd, wd, err, path)
			}
		}
		for _, cmd := range []string{"list", "restart", "destroy"} {
			if err := runCommand(cmd, "nosuch"); err == nil || !strings.Contains(err.Error(), "PROXMOX_URL") {
				t.Errorf("%s from %s: err = %v, want it to reach the endpoint check", cmd, wd, err)
			}
		}
	}
}

// The cluster steps build from the config too: each refuses a cluster with no
// file, and one whose file states no Talos version, since the version decides
// the client, the machine configs and the installer. gen, apply and up then
// need the Proxmox endpoint; bootstrap, labels and trust read gen's inventory
// and go on without it, as far as the check of the talosctl they are given;
// root needs no talosctl and goes as far as the cluster's kubeconfig.
func TestClusterSteps(t *testing.T) {
	root := fakeRepo(t, map[string]string{
		"lab":       `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.90"}`,
		"unversion": `{"firstAddress":"192.0.2.90"}`,
	})
	t.Chdir(root)
	// A kubectl to find, and a talosctl that is not Talos's.
	bin := t.TempDir()
	for _, name := range []string{"kubectl", "talosctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	home := t.TempDir()
	getenv := env(map[string]string{"HOME": home})
	steps := []string{"gen", "apply", "bootstrap", "labels", "up", "trust", "root"}
	for _, cmd := range steps {
		run := func(cluster string) error {
			return run(context.Background(), []string{cmd, "-cluster", cluster}, io.Discard, io.Discard, getenv)
		}
		if err := run("nosuch"); err == nil || !strings.Contains(err.Error(), filepath.Join(root, clusterConfigDir, "nosuch", clusterConfigFile)) {
			t.Errorf("%s of a cluster with no file: %v", cmd, err)
		}
		if err := run("unversion"); err == nil || !strings.Contains(err.Error(), "talosvm.json sets no talosVersion") {
			t.Errorf("%s of a cluster with no talosVersion: %v", cmd, err)
		}
		err := run("lab")
		want := "PROXMOX_URL"
		switch cmd {
		case "bootstrap", "labels", "trust":
			want = "talosctl is unknown, want v1.14.7; to install it:"
		case "root":
			want = "no kubeconfig at " + filepath.Join(home, ".config", "holos", "talos", "lab", "kubeconfig")
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", cmd, err, want)
		}
	}
	if err := run(context.Background(), []string{"gen"}, io.Discard, io.Discard, getenv); err == nil || !strings.Contains(err.Error(), "cluster is required") {
		t.Errorf("gen without a cluster: %v", err)
	}
	// A step refused for its talosctl has made nothing, as before.
	if _, err := os.Stat(filepath.Join(home, ".config")); !os.IsNotExist(err) {
		t.Errorf("a refused step made the state directory: %v", err)
	}
}

// Outside the repository, and with no site directory, there is no file to
// find: create and resize say so, and the others go on, as they do for a
// cluster with no file. A site directory's cluster needs no repository.
func TestNoRepositoryRoot(t *testing.T) {
	t.Chdir(t.TempDir())
	noSite := env(map[string]string{"HOLOS_SITE_DIR": ""})
	for _, cmd := range []string{"create", "resize"} {
		err := run(context.Background(), []string{cmd, "-cluster", "treasury"}, io.Discard, io.Discard, noSite)
		if err == nil || !strings.Contains(err.Error(), "no go.mod for "+repoModule) || !strings.Contains(err.Error(), "-site-dir") {
			t.Errorf("%s: err = %v, want it to say the repository root was not found, and name -site-dir", cmd, err)
		}
		if err := runCommand(cmd, "treasury"); err == nil || !strings.Contains(err.Error(), "PROXMOX_URL") {
			t.Errorf("%s with the site: err = %v, want it to reach the endpoint check", cmd, err)
		}
	}
	for _, cmd := range []string{"list", "restart", "destroy"} {
		if err := runCommand(cmd, "treasury"); err == nil || !strings.Contains(err.Error(), "PROXMOX_URL") {
			t.Errorf("%s: err = %v, want it to reach the endpoint check", cmd, err)
		}
	}
	// A -config needs no repository.
	file := filepath.Join(t.TempDir(), "talosvm.json")
	if err := os.WriteFile(file, []byte(`{"cluster":"treasury"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"create", "-config", file}, io.Discard, io.Discard, env(nil))
	if err == nil || !strings.Contains(err.Error(), "PROXMOX_URL") {
		t.Errorf("create -config: err = %v, want it to reach the endpoint check", err)
	}
}

// A name that is not a cluster name never becomes a path. The malformed files
// sit where the name would lead if it did, so reading one would fail with the
// file's path instead of the check each command should reach.
func TestClusterNameIsNotAPath(t *testing.T) {
	root := fakeRepo(t, nil)
	t.Chdir(root)
	for _, rel := range []string{"providers/x", "providers/talos", "providers/talos/clusters"} {
		dir := filepath.Join(root, rel)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, clusterConfigFile), []byte("not json"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"../../x", ".", "..", "treasury/../.."} {
		for _, cmd := range []string{"create", "resize"} {
			err := runCommand(cmd, name)
			if err == nil || !strings.Contains(err.Error(), "want a lowercase DNS label") {
				t.Errorf("%s -cluster %q: err = %v, want the cluster name refused", cmd, name, err)
			}
		}
		for _, cmd := range []string{"list", "restart", "destroy"} {
			if err := runCommand(cmd, name); err == nil || !strings.Contains(err.Error(), "PROXMOX_URL") {
				t.Errorf("%s -cluster %q: err = %v, want it to reach the endpoint check", cmd, name, err)
			}
		}
	}
}

// A file that is there but bad stops every command: only a missing file is
// passed over, so a broken config cannot quietly become the defaults.
func TestBadClusterConfig(t *testing.T) {
	for name, text := range map[string]string{"malformed": "not json", "unknown": `{"clustr":"unknown"}`, "empty": ""} {
		root := fakeRepo(t, map[string]string{name: text})
		t.Chdir(root)
		path := filepath.Join(root, clusterConfigDir, name, clusterConfigFile)
		for _, cmd := range []string{"create", "resize", "list", "restart", "destroy"} {
			if err := runCommand(cmd, name); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("%s %s: err = %v, want it to name %s", cmd, name, err, path)
			}
		}
	}
	// A directory where the file should be is unreadable, not missing.
	root := fakeRepo(t, nil)
	t.Chdir(root)
	if err := os.MkdirAll(filepath.Join(root, clusterConfigDir, "dir", clusterConfigFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := runCommand("list", "dir"); err == nil || strings.Contains(err.Error(), "PROXMOX_URL") {
		t.Errorf("list dir: err = %v, want the read refused", err)
	}
}

// -config wins over the cluster's file, and a missing -config stays an error
// for every command, which the default path is not.
func TestExplicitConfig(t *testing.T) {
	root := fakeRepo(t, map[string]string{"lab": "not json"})
	t.Chdir(root)
	good := filepath.Join(root, "good.json")
	if err := os.WriteFile(good, []byte(`{"firstAddress":"192.0.2.110"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(context.Background(), []string{"create", "-cluster", "lab", "-config", good}, io.Discard, io.Discard, env(nil))
	if err == nil || !strings.Contains(err.Error(), "PROXMOX_URL") {
		t.Errorf("-config over a bad cluster file: err = %v, want it to reach the endpoint check", err)
	}
	for _, cmd := range []string{"create", "resize", "list", "restart", "destroy"} {
		err := run(context.Background(), []string{cmd, "-cluster", "lab", "-config", "/nonexistent/talosvm.json"}, io.Discard, io.Discard, env(nil))
		if err == nil || !strings.Contains(err.Error(), "no such file") {
			t.Errorf("%s: err = %v, want the missing -config refused", cmd, err)
		}
	}
}

// The root is the nearest go.mod of this module, whatever other modules' go.mod
// files lie between it and the working directory.
func TestRepoRoot(t *testing.T) {
	root := fakeRepo(t, nil)
	nested := filepath.Join(root, "spike", "tool")
	if err := os.MkdirAll(nested, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "spike", "go.mod"), []byte("module example.com/spike\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := repoRoot(nested); !ok || got != root {
		t.Errorf("repoRoot(%s) = %q, %v, want %q", nested, got, ok, root)
	}
	if got, ok := repoRoot(t.TempDir()); ok {
		t.Errorf("repoRoot outside the repository = %q", got)
	}
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"module go.holos.run/distro\n", true},
		{"// a comment\n\nmodule \"go.holos.run/distro\"\n", true},
		{"module go.holos.run/distro // the distro\n", true},
		{"module go.holos.run/distro/sub\n", false},
		{"// module go.holos.run/distro\nmodule other\n", false},
		{"", false},
	} {
		if got := declaresModule([]byte(tc.text), repoModule); got != tc.want {
			t.Errorf("declaresModule(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

// siteWith makes a site directory with the network and the clusters' files
// given, and returns it.
func siteWith(t *testing.T, network string, clusters map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if network != "" {
		if err := os.WriteFile(filepath.Join(dir, proxmox.NetworkFile), []byte(network), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range clusters {
		if err := os.MkdirAll(filepath.Dir(siteClusterPath(dir, name)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(siteClusterPath(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A Proxmox cluster's node network is its site's. create, resize, restart and
// the cluster steps that make machines refuse to run without a site
// directory, naming -site-dir, and with one whose network.json is missing or
// invalid; list and destroy go on without it. -site-dir wins over
// HOLOS_SITE_DIR, and the site's file wins over the distro's.
func TestSiteDir(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(testSite, proxmox.NetworkFile))
	if err != nil {
		t.Fatal(err)
	}
	good, tp := string(data), tidepoolFile(t)
	outside := strings.Replace(good, `"first": "192.0.2.20", "last": "192.0.2.29"`, `"first": "203.0.113.20", "last": "203.0.113.29"`, 1)
	if outside == good {
		t.Fatal("the test site's network.json has no manual reservation to move")
	}
	lab := `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.110"}`
	root := fakeRepo(t, map[string]string{"lab": `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.45"}`})
	t.Chdir(root)
	full := map[string]string{"HOLOS_SITE_DIR": "", "PROXMOX_URL": "https://pve.example.org:8006", "PROXMOX_TOKEN_ID": "holos@pve!distro", "PROXMOX_TOKEN_SECRET": "x"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for kk, vv := range full {
			m[kk] = vv
		}
		m[k] = v
		return m
	}
	bin := t.TempDir()
	for _, name := range []string{"kubectl", "talosctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	sites := map[string]string{
		"good":    siteWith(t, good, map[string]string{"lab": lab}),
		"outside": siteWith(t, outside, map[string]string{"lab": lab}),
		"none":    siteWith(t, "", map[string]string{"lab": lab}),
		"clash":   siteWith(t, good, map[string]string{"lab": lab, "other": `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.111"}`}),
	}
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"create, no site", []string{"create", "-cluster", "lab"}, full, "cluster lab is on Proxmox, whose node network is its site's: name the site directory, which holds network.json, with -site-dir or HOLOS_SITE_DIR"},
		{"resize, no site", []string{"resize", "-cluster", "lab"}, full, "-site-dir"},
		{"restart, no site", []string{"restart", "-cluster", "lab", "-kubectl", "kubectl", "-talosctl", "talosctl"}, full, "-site-dir"},
		{"gen, no site", []string{"gen", "-cluster", "lab"}, full, "-site-dir"},
		{"up, no site", []string{"up", "-cluster", "lab"}, full, "-site-dir"},
		{"-config, no site", []string{"create", "-config", filepath.Join(root, clusterConfigDir, "lab", clusterConfigFile)}, full, "-site-dir"},
		{"list, no site", []string{"list", "-cluster", "lab"}, without(full, "PROXMOX_URL"), "PROXMOX_URL"},
		{"destroy, no site", []string{"destroy", "-cluster", "lab"}, without(full, "PROXMOX_URL"), "PROXMOX_URL"},
		{"the site's file", []string{"create", "-cluster", "lab", "-site-dir", sites["good"]}, without(full, "PROXMOX_URL"), "PROXMOX_URL"},
		{"HOLOS_SITE_DIR", []string{"create", "-cluster", "lab"}, without(with("HOLOS_SITE_DIR", sites["good"]), "PROXMOX_URL"), "PROXMOX_URL"},
		{"-site-dir over HOLOS_SITE_DIR", []string{"create", "-cluster", "lab", "-site-dir", sites["outside"]}, with("HOLOS_SITE_DIR", sites["good"]), "is outside nodeSubnet"},
		{"reservation outside the subnet", []string{"create", "-cluster", "lab", "-site-dir", sites["outside"]}, full,
			"reservations[0] (manual): first 203.0.113.20 is outside nodeSubnet 192.0.2.0/24"},
		{"reservation outside the subnet, list", []string{"list", "-cluster", "lab", "-site-dir", sites["outside"]}, full, "is outside nodeSubnet"},
		{"no network.json", []string{"create", "-cluster", "lab", "-site-dir", sites["none"]}, full, filepath.Join(sites["none"], proxmox.NetworkFile)},
		{"no network.json, list", []string{"list", "-cluster", "lab", "-site-dir", sites["none"]}, without(full, "PROXMOX_URL"), "PROXMOX_URL"},
		{"bootstrap, no site", []string{"bootstrap", "-cluster", "lab"}, with("HOME", t.TempDir()), "talosctl is unknown"},
		{"root, no site", []string{"root", "-cluster", "lab"}, with("HOME", "/nonexistent"), "no kubeconfig"},
		{"another cluster's address", []string{"create", "-cluster", "lab", "-site-dir", sites["clash"]}, full, "VM lab-general-1: address 192.0.2.111 is also site cluster other's VM other-cp-1"},
	} {
		err := run(context.Background(), tc.args, io.Discard, io.Discard, env(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
	// The distro's own Docker cluster needs no site, and is found with a site
	// that does not have it.
	root = fakeRepo(t, map[string]string{"tidepool": tp})
	t.Chdir(root)
	for _, e := range []map[string]string{{"HOLOS_SITE_DIR": ""}, {"HOLOS_SITE_DIR": sites["good"]}} {
		e["DOCKER_HOST"] = "tcp://192.0.2.200:2375"
		if err := run(context.Background(), []string{"create", "-cluster", "tidepool"}, io.Discard, io.Discard, env(e)); err == nil || !strings.Contains(err.Error(), "DOCKER_HOST") {
			t.Errorf("tidepool with HOLOS_SITE_DIR %q: err = %v, want it to reach the Docker socket check", e["HOLOS_SITE_DIR"], err)
		}
	}
}

// without is m without the key k.
func without(m map[string]string, k string) map[string]string {
	out := map[string]string{}
	for kk, v := range m {
		if kk != k {
			out[kk] = v
		}
	}
	return out
}

// list, restart and destroy go on without a cluster's config, finding its
// machines by name, but warn that it has none and name -site-dir, since a
// site's cluster keeps its talosvm.json in the site directory and a run that
// forgot it acts on real machines all the same. A cluster whose config they
// find, in the repository or in the site directory, gets no warning, and nor
// does a run with -config, or check, which acts on no machine.
func TestNoConfigWarns(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(testSite, proxmox.NetworkFile))
	if err != nil {
		t.Fatal(err)
	}
	lab := `{"talosVersion":"v1.14.7","firstAddress":"192.0.2.110"}`
	site := siteWith(t, string(data), map[string]string{"lab": lab})
	root := fakeRepo(t, map[string]string{"committed": lab})
	t.Chdir(root)
	bin := t.TempDir()
	for _, name := range []string{"kubectl", "talosctl"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	for _, tc := range []struct {
		name    string
		cluster string
		extra   []string
		env     map[string]string
		warns   string
	}{
		{"no site", "lab", nil, map[string]string{"HOLOS_SITE_DIR": ""}, "the site directory names none"},
		{"a site without the cluster", "nosuch", nil, map[string]string{"HOLOS_SITE_DIR": site}, "the site directory " + site + " has no " + filepath.Join("clusters", "nosuch", "talosvm.json")},
		{"the site's cluster", "lab", []string{"-site-dir", site}, nil, ""},
		{"a committed cluster", "committed", nil, map[string]string{"HOLOS_SITE_DIR": ""}, ""},
		{"-config", "lab", []string{"-config", filepath.Join(site, "clusters", "lab", "talosvm.json")}, nil, ""},
	} {
		for _, cmd := range []string{"list", "restart", "destroy"} {
			args := append([]string{cmd, "-cluster", tc.cluster}, tc.extra...)
			if cmd == "restart" {
				args = append(args, "-kubectl", "kubectl", "-talosctl", "talosctl")
			}
			var stderr bytes.Buffer
			// No PROXMOX_URL: every run stops at the endpoint check, or,
			// for restart with no site, at the site's network, after the
			// warning and before any request.
			_ = run(context.Background(), args, io.Discard, &stderr, env(tc.env))
			got := stderr.String()
			switch {
			case tc.warns == "" && strings.Contains(got, "warning"):
				t.Errorf("%s, %s: warned:\n%s", tc.name, cmd, got)
			case tc.warns != "" && !(strings.Contains(got, "talosvm: warning: cluster "+tc.cluster+" has no talosvm.json") &&
				strings.Contains(got, tc.warns) && strings.Contains(got, "-site-dir or HOLOS_SITE_DIR") && strings.Contains(got, cmd+" goes on without it")):
				t.Errorf("%s, %s: stderr %q, want a warning that says %q and names -site-dir", tc.name, cmd, got, tc.warns)
			}
		}
	}
	var stderr bytes.Buffer
	_ = run(context.Background(), []string{"check", "-cluster", "lab"}, io.Discard, &stderr, env(map[string]string{"HOLOS_SITE_DIR": ""}))
	if strings.Contains(stderr.String(), "warning") {
		t.Errorf("check warned:\n%s", stderr.String())
	}
}
