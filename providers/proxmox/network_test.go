package proxmox

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// siteNetwork is the tests' site network, testdata/network.json, in RFC 5737
// addresses: the node subnet 192.0.2.0/24 with its gateway at .1, the
// nameserver 198.51.100.1, and two reserved ranges, .20-.29 and .30-.49.
var siteNetwork = func() Network {
	n, err := LoadNetwork(filepath.Join("testdata", NetworkFile))
	if err != nil {
		panic(err)
	}
	return n
}()

func TestCheckNodeAddress(t *testing.T) {
	for _, tc := range []struct {
		addr, want string
	}{
		{"192.0.2.50", ""},
		{"192.0.2.19", ""},
		{"192.0.2.254", ""},
		{"192.0.2.20", "reserved (manual)"},
		{"192.0.2.25", "reserved (manual)"},
		{"192.0.2.29", "reserved (manual)"},
		{"192.0.2.30", "reserved (ingress)"},
		{"192.0.2.40", "reserved (ingress)"},
		{"192.0.2.49", "reserved (ingress)"},
		{"192.0.2.1", "gateway"},
		{"192.0.2.0", "network or broadcast"},
		{"192.0.2.255", "network or broadcast"},
		{"203.0.113.50", "outside the node subnet"},
		{"198.51.100.50", "outside the node subnet"},
	} {
		err := siteNetwork.CheckNodeAddress(netip.MustParseAddr(tc.addr))
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v, want accepted", tc.addr, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want %q", tc.addr, err, tc.want)
		}
	}
}

func TestMACFor(t *testing.T) {
	a, b := MACFor("treasury", "treasury-cp-1", 0), MACFor("treasury", "treasury-general-1", 0)
	if a != MACFor("treasury", "treasury-cp-1", 0) || a == b || a == MACFor("lab", "treasury-cp-1", 0) {
		t.Errorf("MACFor not deterministic per cluster and VM: %s %s", a, b)
	}
	if a1 := MACFor("treasury", "treasury-cp-1", 1); a1 == a || a1 != MACFor("treasury", "treasury-cp-1", 1) {
		t.Errorf("MACFor attempt 1 = %s, want a different, stable candidate", a1)
	}
	if !strings.HasPrefix(a, "BC:24:11:") || len(a) != 17 || strings.ToUpper(a) != a {
		t.Errorf("MACFor = %q, want BC:24:11:XX:XX:XX", a)
	}
}

func TestSnippetAddresses(t *testing.T) {
	// The garage's existing hand-written snippet, and a version 1 one.
	v2 := "version: 2\nethernets:\n  net0:\n    addresses:\n      - 192.0.2.30/32\n    routes:\n      - to: 0.0.0.0/0\n        via: 192.0.2.1\n        on-link: true\n    nameservers:\n      addresses: [198.51.100.1]\n"
	got := SnippetAddresses(v2)
	if !slices.Contains(got, netip.MustParseAddr("192.0.2.30")) {
		t.Errorf("SnippetAddresses(v2) = %v, lacks 192.0.2.30", got)
	}
	v1 := "version: 1\nconfig:\n  - type: physical\n    subnets:\n      - type: static\n        address: '192.0.2.77'\n        netmask: '255.255.255.255'\n"
	if got := SnippetAddresses(v1); !slices.Contains(got, netip.MustParseAddr("192.0.2.77")) {
		t.Errorf("SnippetAddresses(v1) = %v, lacks 192.0.2.77", got)
	}
}

func TestGuestMACsAndCicustom(t *testing.T) {
	conf := map[string]string{
		"net0":     "virtio=bc:24:11:d1:ba:a5,bridge=k8s,mtu=1",
		"net1":     "name=eth0,bridge=k8s,hwaddr=BC:24:11:00:00:02,ip=dhcp",
		"cicustom": "user=garage:snippets/u.yaml,network=garage:snippets/tenant-k8s1-api1-net.yaml",
	}
	if got := GuestMACs(conf); !slices.Equal(got, []string{"BC:24:11:00:00:02", "BC:24:11:D1:BA:A5"}) {
		t.Errorf("GuestMACs = %v", got)
	}
	if got := CustomNetworkVolume(conf); got != "garage:snippets/tenant-k8s1-api1-net.yaml" {
		t.Errorf("CustomNetworkVolume = %q", got)
	}
	if p, ok := SnippetFileForVolume("/mnt/s", "garage", "garage:snippets/a.yaml"); !ok || p != "/mnt/s/a.yaml" {
		t.Errorf("SnippetFileForVolume = %q, %v", p, ok)
	}
	for _, v := range []string{"local:snippets/a.yaml", "garage:snippets/../x", "garage:snippets/", "garage:iso/a.iso"} {
		if _, ok := SnippetFileForVolume("/mnt/s", "garage", v); ok {
			t.Errorf("SnippetFileForVolume accepted %q", v)
		}
	}
}

func TestGuestAddresses(t *testing.T) {
	conf := map[string]string{
		"ipconfig0": "ip=192.0.2.4/32,gw=192.0.2.1",
		"ipconfig1": "ip=dhcp",
		"ipconfig2": "ip6=auto",
		"net0":      "virtio=BC:24:11:00:00:01,bridge=k8s",               // a QEMU NIC
		"net1":      "name=eth0,bridge=k8s,ip=192.0.2.5/24,gw=192.0.2.1", // an LXC NIC
		"name":      "ip=192.0.2.6/24",                                   // not a network key
	}
	got := GuestAddresses(conf)
	want := []netip.Addr{netip.MustParseAddr("192.0.2.4"), netip.MustParseAddr("192.0.2.5")}
	if !slices.Equal(got, want) {
		t.Errorf("GuestAddresses = %v, want %v", got, want)
	}
}

// The search domain goes into every VM's network config, and the storages
// into Proxmox property strings.
func TestConfigValidate(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatal(err)
	}
	c := Default()
	c.DiskStorage = "local-zfs,ssd=0"
	c.SearchDomain = "lan]\n  evil: [x"
	c.Nodes = []string{""}
	err := c.Validate()
	for _, want := range []string{"diskStorage", "searchDomain", "empty node name"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %s:\n%v", want, err)
		}
	}
}

// The network config is the shape the garage's maintenance-mode Talos VMs
// already boot with: a /32 and an on-link default route to the gateway,
// byte for byte what talosvm wrote for the same NIC when the Kubernetes layer
// rendered it.
func TestNetworkConfig(t *testing.T) {
	nic := NIC{
		MAC: "BC:24:11:D1:BA:A5", Address: netip.MustParsePrefix("192.0.2.50/32"), Gateway: netip.MustParseAddr("192.0.2.1"), MTU: 8950,
		Nameservers: []netip.Addr{netip.MustParseAddr("198.51.100.1")}, SearchDomains: []string{"lan"},
	}
	got := NetworkConfig(nic)
	want := `version: 2
ethernets:
  net0:
    match:
      macaddress: "BC:24:11:D1:BA:A5"
    addresses:
      - 192.0.2.50/32
    mtu: 8950
    routes:
      - to: 0.0.0.0/0
        via: 192.0.2.1
        on-link: true
    nameservers:
      addresses: [198.51.100.1]
      search: [lan]
`
	if got != want {
		t.Errorf("NetworkConfig =\n%s\nwant\n%s", got, want)
	}
	nic.Nameservers = append(nic.Nameservers, netip.MustParseAddr("198.51.100.2"))
	if got := NetworkConfig(nic); !strings.Contains(got, "      addresses: [198.51.100.1, 198.51.100.2]\n") {
		t.Errorf("two nameservers:\n%s", got)
	}
}

// A site's network.json is refused unless the gateway and every reservation
// are inside the node subnet and no two reservations overlap, and an unknown
// key is refused rather than dropped.
func TestLoadNetwork(t *testing.T) {
	if got, want := siteNetwork.FirstNodeAddress(), netip.MustParseAddr("192.0.2.50"); got != want {
		t.Errorf("FirstNodeAddress = %s, want %s, the first after the reservations", got, want)
	}
	if err := (Network{}).CheckNodeAddress(netip.MustParseAddr("192.0.2.50")); err == nil || !strings.Contains(err.Error(), "-site-dir") {
		t.Errorf("no network: %v, want a refusal naming -site-dir", err)
	}
	const ok = `"nodeSubnet": "192.0.2.0/24", "gateway": "192.0.2.1", "nameserver": "198.51.100.1"`
	for _, tc := range []struct {
		name, json string
		want       []string
	}{
		{"valid", `{` + ok + `, "reservations": [{"name": "a", "first": "192.0.2.20", "last": "192.0.2.29", "reason": "r"}]}`, nil},
		{"reservation outside the subnet", `{` + ok + `, "reservations": [{"name": "far", "first": "203.0.113.20", "last": "203.0.113.29", "reason": "r"}]}`,
			[]string{"reservations[0] (far): first 203.0.113.20 is outside nodeSubnet 192.0.2.0/24", "last 203.0.113.29 is outside"}},
		{"reservation leaving the subnet", `{` + ok + `, "reservations": [{"name": "edge", "first": "192.0.2.250", "last": "192.0.3.5", "reason": "r"}]}`,
			[]string{"last 192.0.3.5 is outside nodeSubnet"}},
		{"overlap", `{` + ok + `, "reservations": [{"name": "a", "first": "192.0.2.20", "last": "192.0.2.35", "reason": "r"}, {"name": "b", "first": "192.0.2.30", "last": "192.0.2.49", "reason": "r"}]}`,
			[]string{"reservations a (192.0.2.20-192.0.2.35) and b (192.0.2.30-192.0.2.49) overlap"}},
		{"backwards", `{` + ok + `, "reservations": [{"name": "a", "first": "192.0.2.29", "last": "192.0.2.20", "reason": "r"}]}`,
			[]string{"first 192.0.2.29 is after last 192.0.2.20"}},
		{"gateway outside", `{"nodeSubnet": "192.0.2.0/24", "gateway": "198.51.100.1", "nameserver": "198.51.100.1"}`,
			[]string{"gateway 198.51.100.1: want a host address inside nodeSubnet"}},
		{"not the network address", `{"nodeSubnet": "192.0.2.7/24", "gateway": "192.0.2.1", "nameserver": "198.51.100.1"}`,
			[]string{"nodeSubnet"}},
		{"missing", `{}`, []string{"nodeSubnet", "gateway", "nameserver"}},
		{"unnamed and no reason", `{` + ok + `, "reservations": [{"first": "192.0.2.20", "last": "192.0.2.29"}]}`,
			[]string{"name is required", "reason is required"}},
		{"unknown key", `{` + ok + `, "firstNodeAddress": "192.0.2.50"}`, []string{"unknown field"}},
		{"trailing object", `{` + ok + `} {}`, []string{"there is more after it"}},
		{"trailing text", `{` + ok + `} x`, []string{"there is more after it"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), NetworkFile)
			if err := os.WriteFile(path, []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := LoadNetwork(path)
			if len(tc.want) == 0 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted, want a refusal")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error lacks %q:\n%v", w, err)
				}
			}
		})
	}
}
