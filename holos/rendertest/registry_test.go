package rendertest

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestTidepoolPlainRegistry checks that a laptop cluster's plain registry is one name
// at one address in the places that are written apart, so an image pushed
// from the host as localhost:<port>/<repository> pulls on a node and as an
// actor under the same name (README.md, "The plain registry"):
//
//   - the committed render's atelet, whose --localhost-registry-replacement
//     the platform's CUE writes from registry.plain's address and port
//     (components/substrate), which CI's Render job holds to
//     holos/clusters.cue;
//   - the nodes' Talos registry mirror,
//     providers/talos/clusters/<cluster>/all.yaml, whose name is the image's
//     registry, localhost and the port, and whose endpoint is
//     http://<address>:<port>, with no fallback; plain-registry reads it for
//     where to run the registry;
//   - the cluster's Docker network in its talosvm.json, which the address must be
//     a container's address on, clear of the gateway and of the machines'
//     addresses.
func TestTidepoolPlainRegistry(t *testing.T) {
	for _, cluster := range laptopClusters {
		t.Run(cluster, func(t *testing.T) { checkPlainRegistry(t, cluster) })
	}
}

func checkPlainRegistry(t *testing.T, cluster string) {
	// The mirror: localhost:<port> to http://<address>:<port>.
	patch := filepath.Join("..", "..", "providers", "talos", "clusters", cluster, "all.yaml")
	data, err := os.ReadFile(patch)
	if err != nil {
		t.Fatal(err)
	}
	var mirror struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Name       string `yaml:"name"`
		Endpoints  []struct {
			URL string `yaml:"url"`
		} `yaml:"endpoints"`
		SkipFallback bool `yaml:"skipFallback"`
	}
	if err := yaml.Unmarshal(data, &mirror); err != nil {
		t.Fatalf("%s: %v", patch, err)
	}
	if mirror.APIVersion != "v1alpha1" || mirror.Kind != "RegistryMirrorConfig" || len(mirror.Endpoints) != 1 || !mirror.SkipFallback {
		t.Fatalf("%s: want one RegistryMirrorConfig with one endpoint and skipFallback, got %+v", patch, mirror)
	}
	name, port, ok := strings.Cut(mirror.Name, ":")
	if !ok || name != "localhost" {
		t.Fatalf("%s: the mirror is for %q, want localhost:<port>, which the host's Docker pushes to over plain HTTP", patch, mirror.Name)
	}
	u, err := url.Parse(mirror.Endpoints[0].URL)
	if err != nil || u.Scheme != "http" || u.Port() != port {
		t.Fatalf("%s: endpoint %s, want http://<address>:%s, the registry's plain HTTP at the port the image names", patch, mirror.Endpoints[0].URL, port)
	}
	address := u.Hostname()
	addr, err := netip.ParseAddr(address)
	if err != nil || !addr.Is4() {
		t.Fatalf("%s: endpoint %s: the host is no IPv4 address", patch, mirror.Endpoints[0].URL)
	}

	// atelet: the same name rewritten to the same address and port.
	file := filepath.Join("..", "deploy", "clusters", cluster, "components", "substrate", "daemonset-atelet.yaml")
	data, err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var ds struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name string   `yaml:"name"`
						Args []string `yaml:"args"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &ds); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	var replacements []string
	for _, c := range ds.Spec.Template.Spec.Containers {
		for _, a := range c.Args {
			if v, ok := strings.CutPrefix(a, "--localhost-registry-replacement="); ok && c.Name == "atelet" {
				replacements = append(replacements, v)
			}
		}
	}
	if want := address + ":" + port; len(replacements) != 1 || replacements[0] != want {
		t.Errorf("%s: atelet's --localhost-registry-replacement %q, want one, %s, where the mirror sends %s", file, replacements, want, mirror.Name)
	}

	// The network: the address is a container's on the cluster's subnet, not
	// the gateway's and not a machine's.
	data, err = os.ReadFile(filepath.Join("..", "..", "providers", "talos", "clusters", cluster, "talosvm.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vm struct {
		Subnet       string `json:"subnet"`
		FirstAddress string `json:"firstAddress"`
		ControlPlane struct {
			Count int `json:"count"`
		} `json:"controlPlane"`
		Pools []struct {
			Count int `json:"count"`
		} `json:"pools"`
	}
	if err := json.Unmarshal(data, &vm); err != nil {
		t.Fatalf("talosvm.json: %v", err)
	}
	subnet, err := netip.ParsePrefix(vm.Subnet)
	if err != nil {
		t.Fatalf("talosvm.json: subnet %q: %v", vm.Subnet, err)
	}
	if !subnet.Contains(addr) || addr == subnet.Addr() || addr == subnet.Addr().Next() {
		t.Errorf("registry address %s is not a container's address on %s's network %s", addr, cluster, subnet)
	}
	machines := vm.ControlPlane.Count
	for _, p := range vm.Pools {
		machines += p.Count
	}
	a := netip.MustParseAddr(vm.FirstAddress)
	for range machines {
		if a == addr {
			t.Errorf("registry address %s is a machine's (talosvm.json, firstAddress %s)", addr, vm.FirstAddress)
		}
		a = a.Next()
	}
}
