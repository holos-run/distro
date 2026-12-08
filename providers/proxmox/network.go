package proxmox

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The node network: a site's SDN vnet, whose subnet, gateway, nameserver and
// reserved ranges are the site's facts rather than a cluster's settings. They
// are read from the site directory's network.json (LoadNetwork), one file for
// every cluster of the site, so a cluster's own config cannot move it into a
// reserved range or off the vnet by mistake, and the reservations have one
// copy.
//
// The vnet is an SDN EVPN vnet with an anycast gateway on every Proxmox node
// and no DHCP. Every node address is a /32 and every packet goes to the
// gateway on the node's own hypervisor, so each VM needs a static address and
// an on-link default route, which come from a cloud-init network snippet the
// provider renders from the VM's NIC (NetworkConfig).

// VnetMTU is the vnet's MTU, which each VM's network snippet has its guest
// set.
const VnetMTU = 8950

// NodeNetwork is the network the Kubernetes layer's nodes attach to by
// default: the k8s vnet, whose name is also its bridge's.
const NodeNetwork = "k8s"

// NetworkFile is the name of the site's network file in the site directory.
const NetworkFile = "network.json"

// Network is a site's node network, as network.json holds it.
type Network struct {
	// NodeSubnet is the vnet's subnet, which holds every node address.
	NodeSubnet netip.Prefix `json:"nodeSubnet"`
	// Gateway is the vnet's anycast gateway, inside NodeSubnet.
	Gateway netip.Addr `json:"gateway"`
	// Nameserver is the resolver every node's network snippet names, and
	// the one gen asks for a cluster's endpoint name.
	Nameserver netip.Addr `json:"nameserver"`
	// Reservations are the ranges of NodeSubnet no node may take, such as
	// the ingress Gateways' LoadBalancer addresses.
	Reservations []Reservation `json:"reservations"`
}

// Reservation is a range of the node subnet no node may take.
type Reservation struct {
	Name   string     `json:"name"`
	First  netip.Addr `json:"first"`
	Last   netip.Addr `json:"last"`
	Reason string     `json:"reason"`
}

// Contains reports whether a is inside the reservation.
func (r Reservation) Contains(a netip.Addr) bool {
	return a.Compare(r.First) >= 0 && a.Compare(r.Last) <= 0
}

// LoadNetwork reads a site's network.json and validates it. Unknown keys are
// an error, so a misspelled key fails instead of being silently ignored.
func LoadNetwork(path string) (Network, error) {
	var n Network
	f, err := os.Open(path)
	if err != nil {
		return n, err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&n); err != nil {
		return n, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return n, fmt.Errorf("%s: want one JSON object, and there is more after it", path)
	}
	if err := n.Validate(); err != nil {
		return n, fmt.Errorf("%s: %w", path, err)
	}
	return n, nil
}

// Validate reports every problem in the network at once: an IPv4 subnet
// written as its network address, a gateway and every reservation inside
// it, a nameserver, and no two reservations that overlap.
func (n Network) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	subnetOK := n.NodeSubnet.IsValid() && n.NodeSubnet.Addr().Is4() && n.NodeSubnet.Masked() == n.NodeSubnet && n.NodeSubnet.Bits() <= 30
	if !subnetOK {
		add("nodeSubnet %q: want an IPv4 subnet of at least four addresses, written as its network address", n.NodeSubnet)
	}
	switch {
	case !n.Gateway.IsValid() || !n.Gateway.Is4():
		add("gateway %q: want an IPv4 address", n.Gateway)
	case subnetOK && !n.hostAddr(n.Gateway):
		add("gateway %s: want a host address inside nodeSubnet %s", n.Gateway, n.NodeSubnet)
	}
	if !n.Nameserver.IsValid() || !n.Nameserver.Is4() {
		add("nameserver %q: want an IPv4 address", n.Nameserver)
	}
	names := map[string]bool{}
	var valid []Reservation
	for i, r := range n.Reservations {
		where := fmt.Sprintf("reservations[%d]", i)
		if r.Name != "" {
			where += " (" + r.Name + ")"
		}
		ok := true
		switch {
		case r.Name == "":
			add("%s: name is required", where)
		case names[r.Name]:
			add("%s: name %q is used twice", where, r.Name)
		}
		names[r.Name] = true
		if r.Reason == "" {
			add("%s: reason is required", where)
		}
		for _, f := range []struct {
			key string
			a   netip.Addr
		}{{"first", r.First}, {"last", r.Last}} {
			switch {
			case !f.a.IsValid() || !f.a.Is4():
				add("%s: %s %q: want an IPv4 address", where, f.key, f.a)
				ok = false
			case subnetOK && !n.NodeSubnet.Contains(f.a):
				add("%s: %s %s is outside nodeSubnet %s", where, f.key, f.a, n.NodeSubnet)
				ok = false
			}
		}
		if ok && r.First.Compare(r.Last) > 0 {
			add("%s: first %s is after last %s", where, r.First, r.Last)
			ok = false
		}
		if ok {
			valid = append(valid, r)
		}
	}
	slices.SortFunc(valid, func(a, b Reservation) int { return a.First.Compare(b.First) })
	for i := 1; i < len(valid); i++ {
		if a, b := valid[i-1], valid[i]; b.First.Compare(a.Last) <= 0 {
			add("reservations %s (%s-%s) and %s (%s-%s) overlap", a.Name, a.First, a.Last, b.Name, b.First, b.Last)
		}
	}
	return errors.Join(errs...)
}

// hostAddr reports whether a is inside the subnet and neither its network
// nor its broadcast address.
func (n Network) hostAddr(a netip.Addr) bool {
	return n.NodeSubnet.Contains(a) && a != n.NodeSubnet.Addr() && a != lastAddr(n.NodeSubnet)
}

// FirstNodeAddress is where a cluster's node addresses start when its config
// does not say: the first address after every reservation and the gateway.
func (n Network) FirstNodeAddress() netip.Addr {
	a := n.Gateway
	for _, r := range n.Reservations {
		if r.Last.Compare(a) > 0 {
			a = r.Last
		}
	}
	return a.Next()
}

// CheckNodeAddress refuses an address a node may not have: outside the
// subnet, the subnet's network or broadcast address, the gateway, or inside a
// reservation. Whether another VM already uses it is a question for Proxmox,
// which create asks before it changes anything.
func (n Network) CheckNodeAddress(a netip.Addr) error {
	if !n.NodeSubnet.IsValid() {
		return errors.New("no node network: talosvm reads it from network.json in the site directory (-site-dir)")
	}
	switch {
	case !a.Is4() || !n.NodeSubnet.Contains(a):
		return fmt.Errorf("address %s is outside the node subnet %s", a, n.NodeSubnet)
	case !n.hostAddr(a):
		return fmt.Errorf("address %s is the network or broadcast address of %s", a, n.NodeSubnet)
	case a == n.Gateway:
		return fmt.Errorf("address %s is the gateway", a)
	}
	for _, r := range n.Reservations {
		if r.Contains(a) {
			return fmt.Errorf("address %s is inside %s-%s, reserved (%s) for %s", a, r.First, r.Last, r.Name, r.Reason)
		}
	}
	return nil
}

// nodeAddr reports whether a could be a node's address on the network: in
// the subnet and not the gateway. With no network, nothing is.
func (n Network) nodeAddr(a netip.Addr) bool {
	return n.NodeSubnet.IsValid() && n.NodeSubnet.Contains(a) && a != n.Gateway
}

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := 32 - p.Bits()
	for i := 3; i >= 0 && host > 0; i-- {
		n := min(host, 8)
		b[i] |= byte(1<<n - 1)
		host -= n
	}
	return netip.AddrFrom4(b)
}

// MACFor is a candidate MAC address for a VM's net0: the Proxmox OUI
// BC:24:11 and three bytes of a hash of the cluster, the VM name and, after
// the first, the attempt number. Knowing the MAC before the VM exists is
// what lets the network snippet, which matches the NIC by MAC, be written
// before the VM is created. Three bytes can collide, so create takes the
// first attempt no other guest, and no other VM of the same run, already has;
// the choice is deterministic for a given garage. A VM keeps its MAC for its
// lifetime: create never changes an existing VM's net0.
func MACFor(cluster, vm string, attempt int) string {
	seed := "talosvm/" + cluster + "/" + vm
	if attempt > 0 {
		seed += "/" + strconv.Itoa(attempt)
	}
	h := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("BC:24:11:%02X:%02X:%02X", h[0], h[1], h[2])
}

// guestNetKey matches the config keys that can carry a guest's address:
// ipconfigN on a QEMU VM and netN on an LXC container. A QEMU netN has no
// ip= property, so reading both on every guest is safe.
var guestNetKey = regexp.MustCompile(`^(ipconfig|net)[0-9]+$`)

// GuestAddresses returns the static IPv4 addresses a guest's Proxmox config
// assigns it, from ip=ADDR/LEN properties. dhcp, manual and IPv6 entries are
// skipped. Only addresses Proxmox knows about are found: a guest that sets
// its address inside the guest is invisible here.
func GuestAddresses(conf map[string]string) []netip.Addr {
	var out []netip.Addr
	for k, v := range conf {
		if !guestNetKey.MatchString(k) {
			continue
		}
		for _, prop := range strings.Split(v, ",") {
			val, ok := strings.CutPrefix(strings.TrimSpace(prop), "ip=")
			if !ok {
				continue
			}
			if p, err := netip.ParsePrefix(val); err == nil && p.Addr().Is4() {
				out = append(out, p.Addr())
			} else if a, err := netip.ParseAddr(val); err == nil && a.Is4() {
				out = append(out, a)
			}
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return out
}

// macProp matches a MAC address in a QEMU netN (virtio=MAC) or LXC netN
// (hwaddr=MAC) value.
var macProp = regexp.MustCompile(`(?i)^(?:[a-z0-9]+|hwaddr)=([0-9a-f]{2}(?::[0-9a-f]{2}){5})$`)

// GuestMACs returns the MAC addresses of a guest's NICs, upper case.
func GuestMACs(conf map[string]string) []string {
	var out []string
	for k, v := range conf {
		if !strings.HasPrefix(k, "net") || !guestNetKey.MatchString(k) {
			continue
		}
		for _, prop := range strings.Split(v, ",") {
			if m := macProp.FindStringSubmatch(strings.TrimSpace(prop)); m != nil {
				out = append(out, strings.ToUpper(m[1]))
			}
		}
	}
	slices.Sort(out)
	return out
}

// CustomNetworkVolume returns the volume a cicustom setting names for the
// network config, such as garage:snippets/x.yaml, or "".
func CustomNetworkVolume(conf map[string]string) string {
	for _, prop := range strings.Split(conf["cicustom"], ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(prop), "network="); ok {
			return v
		}
	}
	return ""
}

// snippetAddr is any dotted-quad IPv4 address.
var snippetAddr = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)

// SnippetAddresses returns every IPv4 address a network snippet mentions,
// whatever its version or layout. It is a scan, not a YAML parse, and it
// over-collects on purpose: besides the addresses a guest takes it finds its
// gateway, nameservers and route destinations, and each of those is either
// in use too or never a node address, so treating them all as taken is safe.
func SnippetAddresses(text string) []netip.Addr {
	var out []netip.Addr
	for _, m := range snippetAddr.FindAllString(text, -1) {
		if a, err := netip.ParseAddr(m); err == nil && a.Is4() {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}

// SnippetNodeAddress returns the node address in one of talosvm's own
// snippets: the one address it mentions inside the node subnet other than
// the gateway.
func (n Network) SnippetNodeAddress(text string) (netip.Addr, bool) {
	var found []netip.Addr
	for _, a := range SnippetAddresses(text) {
		if n.nodeAddr(a) {
			found = append(found, a)
		}
	}
	if len(found) != 1 {
		return netip.Addr{}, false
	}
	return found[0], true
}

// netProp returns the value of one property of a guest's netN, or "".
func netProp(v, key string) string {
	for _, prop := range strings.Split(v, ",") {
		if val, ok := strings.CutPrefix(strings.TrimSpace(prop), key+"="); ok {
			return val
		}
	}
	return ""
}

// Net0MAC returns the MAC address on a guest's net0, upper case, or "".
func Net0MAC(conf map[string]string) string {
	for _, prop := range strings.Split(conf["net0"], ",") {
		if m := macProp.FindStringSubmatch(strings.TrimSpace(prop)); m != nil {
			return strings.ToUpper(m[1])
		}
	}
	return ""
}
