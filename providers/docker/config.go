package docker

import (
	"errors"
	"fmt"
	"net/netip"
)

// Config is what the provider needs beside the specs: the subnet of the
// group's Docker network. It is read from the same JSON file as the
// cluster's own config, whose other fields are the Kubernetes layer's.
type Config struct {
	// Subnet is the IPv4 subnet of the group's Docker network, such as
	// 10.213.17.0/24. It has no default: a cluster's API server address is
	// baked into what runs on it, so the subnet is chosen once, clear of the
	// host's other networks, and recorded with the cluster.
	Subnet string `json:"subnet,omitempty"`
}

// Validate reports every problem in the config at once.
func (c Config) Validate() error {
	_, err := c.prefix()
	return err
}

// prefix is the subnet, checked: IPv4, written as its network address, and
// with room for a gateway and at least one machine.
func (c Config) prefix() (netip.Prefix, error) {
	if c.Subnet == "" {
		return netip.Prefix{}, errors.New("subnet is required: the Docker network's IPv4 subnet, such as 10.213.17.0/24")
	}
	p, err := netip.ParsePrefix(c.Subnet)
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, fmt.Errorf("subnet %q: want an IPv4 subnet such as 10.213.17.0/24", c.Subnet)
	}
	if p.Masked() != p {
		return netip.Prefix{}, fmt.Errorf("subnet %q: want its network address, %s", c.Subnet, p.Masked())
	}
	if p.Bits() > 29 {
		return netip.Prefix{}, fmt.Errorf("subnet %q: want a /29 or larger, with room for the gateway and the machines", c.Subnet)
	}
	return p, nil
}

// Gateway is the network's gateway, its first address, which Docker gives
// the bridge on the host. No machine may have it.
func Gateway(subnet netip.Prefix) netip.Addr { return subnet.Addr().Next() }

// CheckAddress refuses an address a machine may not have on subnet: one
// outside it, its network or broadcast address, and its gateway.
func CheckAddress(subnet netip.Prefix, a netip.Addr) error {
	switch {
	case !a.Is4() || !subnet.Contains(a):
		return fmt.Errorf("address %s is not in the Docker network's subnet %s", a, subnet)
	case a == subnet.Addr():
		return fmt.Errorf("address %s is the network address of %s", a, subnet)
	case a == broadcast(subnet):
		return fmt.Errorf("address %s is the broadcast address of %s", a, subnet)
	case a == Gateway(subnet):
		return fmt.Errorf("address %s is the gateway of %s, the host's end of the network", a, subnet)
	}
	return nil
}

func broadcast(p netip.Prefix) netip.Addr {
	b := p.Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	v := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]) | host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}
