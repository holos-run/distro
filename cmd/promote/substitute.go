package main

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"go.holos.run/distro/internal/examplevalue"
)

// A render with a site directory is not the committed render: the committed
// render of a cluster whose values moved to the site holds the module's
// example defaults, RFC 5737 addresses and RFC 2606 names, where the site's
// render holds the site's values. So for a candidate with a site, the
// committed-render gate checks a substitution: each file of both artifacts
// is the committed file, byte for byte, but at the example values the
// committed file holds, where the candidate may hold another value. Each
// example value stands for one value across every file of both artifacts,
// and each value put in place of one is a value of the site's files at the
// site commit promote checked: a token of network.json, clusters/** or
// cue/**/*.cue, or, for an IPv4 address, one inside a CIDR or a
// first/last or start/stop range those files hold. Nothing else may differ.
//
// A value written in another form, such as base64 in a Secret or hashed into
// a name, is not a token of the committed file and cannot match: a render
// that needs one is refused, and the check is not loosened for it.
//
// What a refusal says names files and lines, never a value: the gate's
// detail goes into the workflow's history.

// substitution is the example values of the committed render and the
// values a site's render holds in their place.
type substitution struct {
	to map[string]string // example value -> the candidate's value
}

func newSubstitution() *substitution { return &substitution{to: map[string]string{}} }

// token is a value the candidate may hold in place of an example: a DNS name
// or an IPv4 address, dotted labels of letters, digits and hyphens, and an
// IPv6 address, hex digits and colons.
var (
	nameToken = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*`)
	ip4Token  = regexp.MustCompile(`^[0-9]{1,3}(?:\.[0-9]{1,3}){3}`)
	ip6Token  = regexp.MustCompile(`^[0-9A-Fa-f:]*:[0-9A-Fa-f:]*`)
)

// lineAt is the line of s that offset i is on, counted from 1.
func lineAt(s string, i int) int { return strings.Count(s[:min(i, len(s))], "\n") + 1 }

// match checks got, a file or a string of the candidate, against want, the
// committed one: equal but at want's example values, each of which got
// holds a token in place of, the same token everywhere.
func (s *substitution) match(file string, want, got string) error {
	wi, gi := 0, 0
	for _, m := range examplevalue.Ordered(want) {
		lit := want[wi:m.Start]
		if !strings.HasPrefix(got[gi:], lit) {
			return fmt.Errorf("%s differs from the committed file at line %d, outside its example values", file, lineAt(want, wi+commonPrefix(lit, got[gi:])))
		}
		gi += len(lit)
		var n int
		switch m.Kind {
		case examplevalue.IPv6:
			n = len(ip6Token.FindString(got[gi:]))
		case examplevalue.IPv4:
			// An address, unless the candidate holds a name in its place.
			if n = len(ip4Token.FindString(got[gi:])); n == 0 {
				n = len(nameToken.FindString(got[gi:]))
			}
		default:
			n = len(nameToken.FindString(got[gi:]))
		}
		if n == 0 {
			return fmt.Errorf("%s holds no name or address at line %d, where the committed file holds an example value", file, lineAt(want, m.Start))
		}
		example, value := want[m.Start:m.End], got[gi:gi+n]
		if prev, ok := s.to[example]; ok && prev != value {
			return fmt.Errorf("%s, at line %d, puts a value in place of an example value that another place replaces with another value", file, lineAt(want, m.Start))
		}
		s.to[example] = value
		gi += n
		wi = m.End
	}
	if want[wi:] != got[gi:] {
		return fmt.Errorf("%s differs from the committed file at line %d, outside its example values", file, lineAt(want, wi+commonPrefix(want[wi:], got[gi:])))
	}
	return nil
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// replaced is how many example values the candidate holds another value in
// place of.
func (s *substitution) replaced() int {
	n := 0
	for ex, v := range s.to {
		if ex != v {
			n++
		}
	}
	return n
}

// check passes when every value put in place of an example value is one of
// the site's. It names how many are not, never which.
func (s *substitution) check(v *siteValues) error {
	var bad int
	for ex, val := range s.to {
		if ex == val || v.has(val) {
			continue
		}
		bad++
	}
	if bad > 0 {
		return fmt.Errorf("%d of the values the candidate holds in place of example values %s not in the site's files at its commit", bad, map[bool]string{true: "is", false: "are"}[bad == 1])
	}
	return nil
}

// siteValues is what the site's files hold: every name and address token,
// every CIDR, and every IPv4 range.
type siteValues struct {
	tokens   map[string]bool // lower case
	prefixes []netip.Prefix
	ranges   [][2]netip.Addr
}

// The site files whose values a site's render may hold, by their paths from
// the site repository's root: network.json, everything under clusters/,
// and the CUE files under cue/.
func isSiteValueFile(p string) bool {
	switch {
	case p == "network.json":
		return true
	case strings.HasPrefix(p, "clusters/"):
		return true
	case strings.HasPrefix(p, "cue/") && strings.HasSuffix(p, ".cue"):
		return true
	}
	return false
}

var (
	anyName = regexp.MustCompile(`[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*`)
	anyIP6  = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:]+`)
	cidr    = regexp.MustCompile(`(?:^|[^0-9.])([0-9]{1,3}(?:\.[0-9]{1,3}){3}/[0-9]{1,2})(?:$|[^0-9])`)
	// cueRange is a CUE struct's start and stop, as the module writes an
	// ingress pool: start: "<address>" then, within a few lines, stop:.
	cueRange = regexp.MustCompile(`(?s)\bstart:\s*"([0-9.]+)"[^{}]{0,200}?\bstop:\s*"([0-9.]+)"`)
)

// readSiteValues reads the values of files, the site's files by their paths.
func readSiteValues(files map[string][]byte) *siteValues {
	v := &siteValues{tokens: map[string]bool{}}
	for _, p := range sortedKeys(files) {
		if !isSiteValueFile(p) {
			continue
		}
		s := string(files[p])
		for _, t := range anyName.FindAllString(s, -1) {
			v.tokens[strings.ToLower(t)] = true
		}
		for _, t := range anyIP6.FindAllString(s, -1) {
			if a, err := netip.ParseAddr(t); err == nil {
				v.tokens[a.String()] = true
				v.tokens[strings.ToLower(t)] = true
			}
		}
		for _, m := range cidr.FindAllStringSubmatch(s, -1) {
			if pfx, err := netip.ParsePrefix(m[1]); err == nil && pfx.Addr().Is4() {
				v.prefixes = append(v.prefixes, pfx.Masked())
			}
		}
		if strings.HasSuffix(p, ".json") {
			var doc any
			if json.Unmarshal(files[p], &doc) == nil {
				v.jsonRanges(doc)
			}
		}
		if strings.HasSuffix(p, ".cue") {
			for _, m := range cueRange.FindAllStringSubmatch(s, -1) {
				v.addRange(m[1], m[2])
			}
		}
	}
	return v
}

// jsonRanges adds each object's first and last, or start and stop, when
// both are IPv4 addresses.
func (v *siteValues) jsonRanges(doc any) {
	switch d := doc.(type) {
	case map[string]any:
		for _, pair := range [][2]string{{"first", "last"}, {"start", "stop"}} {
			a, _ := d[pair[0]].(string)
			b, _ := d[pair[1]].(string)
			v.addRange(a, b)
		}
		for _, k := range sortedKeys(d) {
			v.jsonRanges(d[k])
		}
	case []any:
		for _, e := range d {
			v.jsonRanges(e)
		}
	}
}

func (v *siteValues) addRange(first, last string) {
	a, err1 := netip.ParseAddr(first)
	b, err2 := netip.ParseAddr(last)
	if err1 != nil || err2 != nil || !a.Is4() || !b.Is4() || b.Less(a) {
		return
	}
	v.ranges = append(v.ranges, [2]netip.Addr{a, b})
}

// has reports whether value is the site's: a token of its files, or an
// IPv4 address inside one of its CIDRs or ranges.
func (v *siteValues) has(value string) bool {
	if v.tokens[strings.ToLower(value)] {
		return true
	}
	a, err := netip.ParseAddr(value)
	if err != nil || !a.Is4() {
		return false
	}
	if slices.ContainsFunc(v.prefixes, func(p netip.Prefix) bool { return p.Contains(a) }) {
		return true
	}
	return slices.ContainsFunc(v.ranges, func(r [2]netip.Addr) bool { return !a.Less(r[0]) && !r[1].Less(a) })
}

// matchDoc checks got, a decoded YAML document of the candidate, against
// want, the committed one: the same structure, keys and scalars, but at the
// example values of want's strings (match).
func (s *substitution) matchDoc(file string, want, got any) error {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || len(g) != len(w) {
			return fmt.Errorf("%s: a document differs from the committed one outside its example values", file)
		}
		for _, k := range sortedKeys(w) {
			gv, ok := g[k]
			if !ok {
				return fmt.Errorf("%s: a document differs from the committed one outside its example values", file)
			}
			if err := s.matchDoc(file, w[k], gv); err != nil {
				return err
			}
		}
		return nil
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return fmt.Errorf("%s: a document differs from the committed one outside its example values", file)
		}
		for i := range w {
			if err := s.matchDoc(file, w[i], g[i]); err != nil {
				return err
			}
		}
		return nil
	case string:
		g, ok := got.(string)
		if !ok {
			return fmt.Errorf("%s: a document differs from the committed one outside its example values", file)
		}
		return s.match(file, w, g)
	}
	if !reflect.DeepEqual(want, got) {
		return fmt.Errorf("%s: a document differs from the committed one outside its example values", file)
	}
	return nil
}
