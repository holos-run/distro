package proxmox

import (
	"fmt"
	"net/netip"
	"strings"
)

// NIC is a VM's one network interface on the node network, with what its
// guest needs to set it up. The vnet has no DHCP, so the address, route and
// resolvers reach the guest in the VM's network snippet, which NetworkConfig
// renders from this.
type NIC struct {
	Network string
	MAC     string
	// Address is the VM's address with the prefix length the guest sets,
	// such as <node address>/32. It is invalid when the provider cannot tell.
	Address netip.Prefix
	// Subnet is the network's subnet, which holds every VM address on it.
	Subnet netip.Prefix
	// Gateway is the default route's next hop. Outside a /32 it is on-link.
	Gateway       netip.Addr
	MTU           int
	Nameservers   []netip.Addr
	SearchDomains []string
}

// NetworkConfig is a VM's cloud-init network-config, version 2, rendered
// from its NIC: the address, the MAC to match, the MTU, the gateway and the
// resolvers. It is the VM's network snippet, which a guest on the NoCloud
// platform, as Talos's nocloud image is, reads from the cloud-init drive in
// maintenance mode and on every boot after the install, since the installed
// system is on the same platform.
//
// Version 2, because version 1 cannot say that the gateway of a /32 is
// on-link; Talos's nocloud platform honors on-link on a version 2 route by
// adding a link-scope route to the gateway first. This is the shape the
// garage's maintenance-mode Talos VMs already boot with. Talos reads the
// nameservers; it parses but does not apply search.
func NetworkConfig(nic NIC) string {
	join := func(vs []string) string { return strings.Join(vs, ", ") }
	var ns []string
	for _, a := range nic.Nameservers {
		ns = append(ns, a.String())
	}
	return fmt.Sprintf(`version: 2
ethernets:
  net0:
    match:
      macaddress: "%s"
    addresses:
      - %s
    mtu: %d
    routes:
      - to: 0.0.0.0/0
        via: %s
        on-link: true
    nameservers:
      addresses: [%s]
      search: [%s]
`, nic.MAC, nic.Address, nic.MTU, nic.Gateway, join(ns), join(nic.SearchDomains))
}
