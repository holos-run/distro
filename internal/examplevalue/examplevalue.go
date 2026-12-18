// Package examplevalue finds the public example values the module writes as
// the defaults of a site's values: IPv4 addresses in RFC 5737's
// documentation networks, IPv6 addresses in RFC 3849's prefix, names RFC
// 2606 reserves for examples, and UUIDs of the module's own examples, whose
// first twelve hex digits are zero. cmd/render fails a site's render that left
// one in place, and cmd/promote takes them as the places where a site's
// render may differ from the committed render (docs/sites.md).
package examplevalue

import (
	"regexp"
	"sort"
)

// address is an IPv4 address in one of RFC 5737's documentation networks,
// 192.0.2.0/24, 198.51.100.0/24 and 203.0.113.0/24, not part of a longer
// run of digits and dots. A CIDR of one is the address followed by its
// prefix length.
var address = regexp.MustCompile(`(?:^|[^0-9.])((?:192\.0\.2|198\.51\.100|203\.0\.113)\.(?:25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9]))(?:$|[^0-9.]|\.(?:$|[^0-9]))`)

// address6 is an IPv6 address in RFC 3849's documentation prefix,
// 2001:db8::/32, not part of a longer run of hex digits and colons.
var address6 = regexp.MustCompile(`(?i)(?:^|[^0-9a-f:])(2001:0{0,2}db8:[0-9a-f:]*)(?:$|[^0-9a-f:])`)

// name is a DNS name RFC 2606 reserves for examples: example.com,
// example.net or example.org or a name under one, or a name in the TLDs
// .example or .test, not part of a longer name. RFC 2606 reserves .invalid
// and .localhost too, but neither is an example here: upstream names a
// sentinel meant never to resolve under .invalid, such as atenet's
// sni-required.egress.ate.invalid, and .localhost is a laptop site's own
// zone, tidepool's among them.
var name = regexp.MustCompile(`(?i)(?:^|[^a-z0-9.-])((?:[a-z0-9-]+\.)*(?:example\.(?:com|net|org)|[a-z0-9-]+\.(?:example|test)))(?:$|[^a-z0-9.-]|\.(?:$|[^a-z0-9-]))`)

// uuid is a UUID the module takes as an example, such as the nil UUID a
// site's Ceph fsid defaults to: no RFC reserves UUIDs for documentation, so
// the module's examples are those whose first two groups, the first twelve
// hex digits, are zero, which a random or time-based UUID all but never is.
// It is not part of a longer run of hex digits and hyphens.
var uuid = regexp.MustCompile(`(?i)(?:^|[^0-9a-f-])(00000000-0000-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(?:$|[^0-9a-f-])`)

// Kind is what an example value is.
type Kind int

const (
	IPv4 Kind = iota
	IPv6
	Name
	UUID
)

// Match is an example value in a string: its kind and its byte offsets.
type Match struct {
	Kind       Kind
	Start, End int
}

// Find is each example value in s, IPv4 addresses, then IPv6 addresses,
// then names, then UUIDs, each kind in the order it appears.
func Find(s string) []Match {
	var out []Match
	for k, re := range []*regexp.Regexp{address, address6, name, uuid} {
		// The patterns consume the character on either side, so a value
		// right after another is found by searching again from the value's
		// own end.
		for off := 0; ; {
			m := re.FindStringSubmatchIndex(s[off:])
			if m == nil {
				break
			}
			out = append(out, Match{Kind: Kind(k), Start: off + m[2], End: off + m[3]})
			off += m[3]
		}
	}
	return out
}

// Values is each example value in s, as Find orders them.
func Values(s string) []string {
	var out []string
	for _, m := range Find(s) {
		out = append(out, s[m.Start:m.End])
	}
	return out
}

// Ordered is Find's matches of s in the order they appear in s, with any
// that overlaps an earlier one dropped.
func Ordered(s string) []Match {
	ms := Find(s)
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].Start < ms[j].Start })
	var out []Match
	end := 0
	for _, m := range ms {
		if m.Start < end {
			continue
		}
		out = append(out, m)
		end = m.End
	}
	return out
}
