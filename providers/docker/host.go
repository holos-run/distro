package docker

import (
	"bufio"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// Listener is a socket bound on the host: a TCP socket listening, or a UDP
// socket bound, at an address and port.
type Listener struct {
	Protocol string
	netip.AddrPort
}

// HostListeners reads the host's bound sockets from /proc/net. It is the
// machine talosvm runs on, which is the Docker host, since the provider
// talks to a local socket alone (SocketHost).
func HostListeners() ([]Listener, error) {
	var out []Listener
	for _, f := range []struct{ file, proto string }{
		{"/proc/net/tcp", "tcp"}, {"/proc/net/tcp6", "tcp"}, {"/proc/net/udp", "udp"}, {"/proc/net/udp6", "udp"},
	} {
		data, err := os.ReadFile(f.file)
		if errors.Is(err, fs.ErrNotExist) {
			// No IPv6, or not Linux, which Check refuses.
			continue
		}
		if err != nil {
			return nil, err
		}
		ls, err := parseSockets(string(data), f.proto)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.file, err)
		}
		out = append(out, ls...)
	}
	return out, nil
}

// parseSockets reads a /proc/net/tcp, tcp6, udp or udp6 table: TCP sockets
// in LISTEN, state 0A, and every UDP socket, which is bound whatever its
// state.
func parseSockets(text, proto string) ([]Listener, error) {
	var out []Listener
	sc := bufio.NewScanner(strings.NewReader(text))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 4 {
			continue
		}
		if proto == "tcp" && f[3] != "0A" {
			continue
		}
		ap, err := parseProcAddr(f[1])
		if err != nil {
			return nil, err
		}
		out = append(out, Listener{Protocol: proto, AddrPort: ap})
	}
	return out, sc.Err()
}

// parseProcAddr reads a /proc/net address and port, such as 0100007F:01BB
// for 127.0.0.1:443. The address is in the kernel's byte order, each 32-bit
// word little-endian on the machines Talos runs on.
func parseProcAddr(s string) (netip.AddrPort, error) {
	a, p, ok := strings.Cut(s, ":")
	if !ok {
		return netip.AddrPort{}, fmt.Errorf("address %q", s)
	}
	port, err := strconv.ParseUint(p, 16, 16)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("address %q: %w", s, err)
	}
	raw, err := hex.DecodeString(a)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.AddrPort{}, fmt.Errorf("address %q", s)
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	addr, _ := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(addr.Unmap(), uint16(port)), nil
}

// HostRoutes reads the host's IPv4 routes from /proc/net/route, leaving out
// the default route, which every subnet is inside.
func HostRoutes() ([]Route, error) {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return nil, err
	}
	return parseRoutes(string(data))
}

// Route is one route of the host: the destination and the interface it
// goes out of.
type Route struct {
	Interface string
	netip.Prefix
}

func parseRoutes(text string) ([]Route, error) {
	var out []Route
	sc := bufio.NewScanner(strings.NewReader(text))
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 8 {
			continue
		}
		dst, err := procIPv4(f[1])
		if err != nil {
			return nil, err
		}
		mask, err := procIPv4(f[7])
		if err != nil {
			return nil, err
		}
		m := mask.As4()
		bits := 0
		for _, b := range m {
			for ; b&0x80 != 0; b <<= 1 {
				bits++
			}
		}
		if bits == 0 {
			continue
		}
		out = append(out, Route{Interface: f[0], Prefix: netip.PrefixFrom(dst, bits).Masked()})
	}
	return out, sc.Err()
}

func procIPv4(s string) (netip.Addr, error) {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 4 {
		return netip.Addr{}, fmt.Errorf("route field %q", s)
	}
	return netip.AddrFrom4([4]byte{raw[3], raw[2], raw[1], raw[0]}), nil
}
