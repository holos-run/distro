package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"go.holos.run/distro/internal/examplevalue"
)

// A render with a site directory is not the committed render: the committed
// render of a cluster whose values moved to the site holds the module's
// example defaults, RFC 5737 addresses and RFC 2606 names, where the site's
// render holds the site's values. So for a candidate with a site, the
// committed-render gate checks a substitution: each file of both artifacts
// is the committed file, byte for byte, but at the example values the
// committed file holds, where the candidate may hold another value of the
// same kind. A YAML file is also decoded on both sides and compared as data,
// so a value cannot change a scalar's type, such as an address to null.
//
// Each example value stands for one value across every file of both
// artifacts, two example values never stand for the same value, and each
// value put in place of one is a value the site's files give at the site
// commit promote checked: a value of a string in network.json or in the
// cluster's own clusters/<cluster>/*.json, or of a string literal in
// cue/**/*.cue, never a key, a comment or prose. A UUID, such as a Ceph
// fsid, passes in place of an example UUID when it is one of those strings'
// UUIDs. An IPv4 address passes
// too inside a first/last or start/stop range those strings give, or inside
// a CIDR they give but for its network and broadcast addresses; a CIDR
// passes at the same prefix length inside one of theirs. Nothing else may
// differ.
//
// A value written in another form, such as base64 in a Secret or hashed into
// a name, is not a token of the committed file and cannot match: a render
// that needs one is refused, and the check is not loosened for it.
//
// What a refusal says names files and lines, never a value: the gate's
// detail goes into the workflow's history.

// valueKind is what an example value is, and so what may stand in its place.
type valueKind int

const (
	kindIPv4 valueKind = iota
	kindCIDR
	kindIPv6
	kindName
	kindUUID
)

// substitution is the example values of the committed render and the
// values a site's render holds in their place.
type substitution struct {
	to   map[string]string    // example value -> the candidate's value
	kind map[string]valueKind // example value -> its kind
	// components are the site's own components the site commit declares
	// for the cluster, whose files the committed render lacks
	// (sitecomponents.go), and added counts the files of theirs taken.
	components map[string]*siteComponent
	added      int
}

func newSubstitution() *substitution {
	return &substitution{to: map[string]string{}, kind: map[string]valueKind{}, components: map[string]*siteComponent{}}
}

// The tokens the candidate may hold in place of an example: a DNS name,
// dotted labels of letters, digits and hyphens; an IPv4 address, and with a
// prefix length a CIDR; an IPv6 address, hex digits and colons; and a UUID.
var (
	nameToken  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)*`)
	ip4Token   = regexp.MustCompile(`^[0-9]{1,3}(?:\.[0-9]{1,3}){3}`)
	cidrToken  = regexp.MustCompile(`^[0-9]{1,3}(?:\.[0-9]{1,3}){3}/[0-9]{1,2}`)
	ip6Token   = regexp.MustCompile(`^[0-9A-Fa-f:]*:[0-9A-Fa-f:]*`)
	prefixLen  = regexp.MustCompile(`^/[0-9]{1,2}`)
	uuidToken  = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)
	dottedName = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)+$`)
)

// lineAt is the line of s that offset i is on, counted from 1.
func lineAt(s string, i int) int { return strings.Count(s[:min(i, len(s))], "\n") + 1 }

// match checks got, a file or a string of the candidate, against want, the
// committed one: equal but at want's example values, each of which got
// holds a token of the same form in place of, the same token everywhere.
func (s *substitution) match(file string, want, got string) error {
	wi, gi := 0, 0
	for _, m := range examplevalue.Ordered(want) {
		if m.Start < wi {
			continue
		}
		lit := want[wi:m.Start]
		if !strings.HasPrefix(got[gi:], lit) {
			return fmt.Errorf("%s differs from the committed file at line %d, outside its example values", file, lineAt(want, wi+commonPrefix(lit, got[gi:])))
		}
		gi += len(lit)
		end, kind := m.End, kindName
		var n int
		switch m.Kind {
		case examplevalue.IPv6:
			kind = kindIPv6
			n = len(ip6Token.FindString(got[gi:]))
		case examplevalue.UUID:
			kind = kindUUID
			n = len(uuidToken.FindString(got[gi:]))
		case examplevalue.IPv4:
			// A CIDR of an example address is one example value, its
			// prefix length with it.
			if p := prefixLen.FindString(want[m.End:]); p != "" {
				end, kind = m.End+len(p), kindCIDR
				n = len(cidrToken.FindString(got[gi:]))
			} else {
				kind = kindIPv4
				n = len(ip4Token.FindString(got[gi:]))
			}
		default:
			n = len(nameToken.FindString(got[gi:]))
		}
		if n == 0 {
			return fmt.Errorf("%s holds no value of the example value's kind at line %d", file, lineAt(want, m.Start))
		}
		example, value := want[m.Start:end], got[gi:gi+n]
		if prev, ok := s.to[example]; ok && prev != value {
			return fmt.Errorf("%s, at line %d, puts a value in place of an example value that another place replaces with another value", file, lineAt(want, m.Start))
		}
		s.to[example], s.kind[example] = value, kind
		gi += n
		wi = end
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

// matchFile is match of a whole file, and for a YAML file the documents of
// both, decoded, by matchDoc: a value in place of an example value must
// leave every scalar's type as it is.
func (s *substitution) matchFile(file string, want, got []byte) error {
	if err := s.match(file, string(want), string(got)); err != nil {
		return err
	}
	if ext := path.Ext(file); ext != ".yaml" && ext != ".yml" {
		return nil
	}
	wd, err := yamlDocs(want)
	if err != nil {
		// Not YAML as committed: the bytes decided.
		return nil
	}
	gd, err := yamlDocs(got)
	if err != nil || len(gd) != len(wd) {
		return fmt.Errorf("%s does not decode as the committed file does", file)
	}
	for i := range wd {
		if err := s.matchDoc(file, wd[i], gd[i]); err != nil {
			return err
		}
	}
	return nil
}

// yamlDocs is every document of data, decoded.
func yamlDocs(data []byte) ([]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var docs []any
	for {
		var d any
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
}

// matchDoc checks got, a decoded YAML document of the candidate, against
// want, the committed one: the same structure, keys and scalars of the same
// types, but at the example values of want's strings (match).
func (s *substitution) matchDoc(file string, want, got any) error {
	differs := fmt.Errorf("%s: a document differs from the committed one outside its example values", file)
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok || len(g) != len(w) {
			return differs
		}
		for _, k := range sortedKeys(w) {
			gv, ok := g[k]
			if !ok {
				return differs
			}
			if err := s.matchDoc(file, w[k], gv); err != nil {
				return err
			}
		}
		return nil
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return differs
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
			return differs
		}
		return s.match(file, w, g)
	}
	if !reflect.DeepEqual(want, got) {
		return differs
	}
	return nil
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
// the site's, of the example's kind, and no two example values stand for
// one value. It counts what fails, and names no value.
func (s *substitution) check(v *siteValues) error {
	var bad, shared int
	seen := map[string]bool{}
	for _, ex := range sortedKeys(s.to) {
		val := s.to[ex]
		if ex == val {
			continue
		}
		if seen[val] {
			shared++
		}
		seen[val] = true
		if !v.has(s.kind[ex], ex, val) {
			bad++
		}
	}
	var errs []string
	if bad > 0 {
		errs = append(errs, fmt.Sprintf("%d of the values the candidate holds in place of example values %s not the site's values of the example's kind at its commit", bad, isAre(bad)))
	}
	if shared > 0 {
		errs = append(errs, fmt.Sprintf("%d %s in place of more than one example value", shared, map[bool]string{true: "value stands", false: "values stand"}[shared == 1]))
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

// siteValues is what the site's files give as values: the addresses, CIDRs,
// names and UUIDs in their strings, and their IPv4 ranges.
type siteValues struct {
	addrs    map[netip.Addr]bool
	prefixes []netip.Prefix
	ranges   [][2]netip.Addr
	names    map[string]bool // lower case
	uuids    map[string]bool // lower case
}

// siteValueFiles is which of the site's files, by their paths from its
// root, give a cluster's values: network.json, the cluster's own JSON files
// in clusters/<cluster>/, and the CUE files under cue/ but cue/components/,
// where a site's own components are (sitecomponents.go): their strings are a
// component's code, not the site's values, and give no value in place of an
// example.
func siteValueFile(p, cluster string) bool {
	switch {
	case strings.HasPrefix(p, "cue/components/"):
		return false
	case p == "network.json":
		return true
	case path.Dir(p) == "clusters/"+cluster && path.Ext(p) == ".json":
		return true
	case strings.HasPrefix(p, "cue/") && path.Ext(p) == ".cue":
		return true
	}
	return false
}

var (
	ip4InString  = regexp.MustCompile(`(?:^|[^0-9.])([0-9]{1,3}(?:\.[0-9]{1,3}){3})(/[0-9]{1,2})?(?:$|[^0-9./])`)
	ip6InString  = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:]+`)
	nameInString = regexp.MustCompile(`[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)+`)
	uuidInString = regexp.MustCompile(`(?:^|[^0-9A-Fa-f-])([0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12})(?:$|[^0-9A-Fa-f-])`)
	// cueRange is a CUE struct's start and stop, as the module writes an
	// ingress pool: start: "<address>" then, within a few lines, stop:.
	cueRange = regexp.MustCompile(`(?s)\bstart:\s*"([0-9.]+)"[^{}]{0,200}?\bstop:\s*"([0-9.]+)"`)
)

// readSiteValues reads the values of the site's files, by their paths, that
// give cluster's values.
func readSiteValues(files map[string][]byte, cluster string) *siteValues {
	v := &siteValues{addrs: map[netip.Addr]bool{}, names: map[string]bool{}, uuids: map[string]bool{}}
	for _, p := range sortedKeys(files) {
		if !siteValueFile(p, cluster) {
			continue
		}
		switch path.Ext(p) {
		case ".json":
			var doc any
			if json.Unmarshal(files[p], &doc) == nil {
				v.json(doc)
			}
		case ".cue":
			strs, code := cueStrings(string(files[p]))
			for _, str := range strs {
				v.add(str)
			}
			for _, m := range cueRange.FindAllStringSubmatch(code, -1) {
				v.addRange(m[1], m[2])
			}
		}
	}
	return v
}

// json adds every string of doc, and each object's first and last, or start
// and stop, when both are IPv4 addresses.
func (v *siteValues) json(doc any) {
	switch d := doc.(type) {
	case string:
		v.add(d)
	case map[string]any:
		for _, pair := range [][2]string{{"first", "last"}, {"start", "stop"}} {
			a, _ := d[pair[0]].(string)
			b, _ := d[pair[1]].(string)
			v.addRange(a, b)
		}
		for _, k := range sortedKeys(d) {
			v.json(d[k])
		}
	case []any:
		for _, e := range d {
			v.json(e)
		}
	}
}

// add adds the values of a string: its IPv4 addresses and CIDRs, its IPv6
// addresses, its dotted names, such as the host of a URL, and its UUIDs.
func (v *siteValues) add(s string) {
	for _, m := range ip4InString.FindAllStringSubmatch(s, -1) {
		a, err := netip.ParseAddr(m[1])
		if err != nil || !a.Is4() {
			continue
		}
		if m[2] == "" {
			v.addrs[a] = true
			continue
		}
		if p, err := netip.ParsePrefix(m[1] + m[2]); err == nil {
			v.prefixes = append(v.prefixes, p.Masked())
		}
	}
	for _, t := range ip6InString.FindAllString(s, -1) {
		if a, err := netip.ParseAddr(t); err == nil && a.Is6() {
			v.addrs[a] = true
		}
	}
	for _, t := range nameInString.FindAllString(s, -1) {
		if _, err := netip.ParseAddr(t); err == nil || ip4Token.MatchString(t) {
			continue
		}
		v.names[strings.ToLower(t)] = true
	}
	for _, m := range uuidInString.FindAllStringSubmatch(s, -1) {
		v.uuids[strings.ToLower(m[1])] = true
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

// has reports whether value, in place of example of kind, is the site's.
func (v *siteValues) has(kind valueKind, example, value string) bool {
	switch kind {
	case kindIPv4:
		a, err := netip.ParseAddr(value)
		return err == nil && a.Is4() && v.hasAddr4(a)
	case kindCIDR:
		p, err := netip.ParsePrefix(value)
		ex, exErr := netip.ParsePrefix(example)
		if err != nil || exErr != nil || !p.Addr().Is4() || p.Bits() != ex.Bits() || p.Masked() != p {
			return false
		}
		return slices.ContainsFunc(v.prefixes, func(s netip.Prefix) bool { return s.Bits() <= p.Bits() && s.Contains(p.Addr()) })
	case kindIPv6:
		a, err := netip.ParseAddr(value)
		return err == nil && a.Is6() && v.addrs[a]
	case kindUUID:
		return uuidToken.MatchString(value) && len(value) == 36 && v.uuids[strings.ToLower(value)]
	default:
		l := strings.ToLower(value)
		if !dottedName.MatchString(l) || ip4Token.MatchString(l) {
			return false
		}
		return v.names[l]
	}
}

// hasAddr4 is whether a is an address of the site's strings, in one of its
// ranges, or in one of its CIDRs but for the network and broadcast
// addresses of a CIDR wider than /31.
func (v *siteValues) hasAddr4(a netip.Addr) bool {
	if v.addrs[a] {
		return true
	}
	if slices.ContainsFunc(v.ranges, func(r [2]netip.Addr) bool { return !a.Less(r[0]) && !r[1].Less(a) }) {
		return true
	}
	for _, p := range v.prefixes {
		if !p.Contains(a) {
			continue
		}
		if p.Bits() >= 31 {
			return true
		}
		if a != p.Addr() && a != broadcast(p) {
			return true
		}
	}
	return false
}

// broadcast is the last address of an IPv4 prefix.
func broadcast(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	host := uint32(1)<<(32-p.Bits()) - 1
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n |= host
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

// cueStrings is the string literals of CUE source, never a comment, a key
// or other code, and the source with its comments and multi-line strings
// blanked but for their line breaks, for the ranges and for the site's
// declarations (sitecomponents.go), which a line inside a string must never
// pass for.
func cueStrings(src string) ([]string, string) {
	var strs []string
	code := []byte(src)
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "//"):
			j := strings.IndexByte(src[i:], '\n')
			if j < 0 {
				j = len(src) - i
			}
			for k := i; k < i+j; k++ {
				code[k] = ' '
			}
			i += j
		case strings.HasPrefix(src[i:], `"""`), strings.HasPrefix(src[i:], "'''"):
			// A multi-line string, blanked in the code but for its line
			// breaks, so nothing inside it reads as a declaration.
			delim := src[i : i+3]
			j := strings.Index(src[i+3:], delim)
			end := i + 3 + j + 3
			if j < 0 {
				end = len(src)
			}
			for k := i; k < end; k++ {
				if code[k] != '\n' {
					code[k] = ' '
				}
			}
			if j < 0 {
				return strs, string(code)
			}
			if delim == `"""` {
				strs = append(strs, src[i+3:i+3+j])
			}
			i = end
		case src[i] == '"':
			j := i + 1
			for j < len(src) && src[j] != '"' && src[j] != '\n' {
				if src[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(src) || src[j] != '"' {
				i = j
				continue
			}
			// A quoted label is a key, not a value.
			if rest := strings.TrimLeft(src[j+1:], " \t"); !strings.HasPrefix(rest, ":") {
				if u, err := strconv.Unquote(src[i : j+1]); err == nil {
					strs = append(strs, u)
				} else {
					strs = append(strs, src[i+1:j])
				}
			}
			i = j + 1
		default:
			i++
		}
	}
	return strs, string(code)
}
