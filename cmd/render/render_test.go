package main

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
		want options
		err  string
	}{
		{name: "no flag", want: options{holos: "holos"}},
		{name: "site and out", args: []string{"--site-dir", "s", "--out", "o"}, want: options{holos: "holos", siteDir: "s", out: "o"}},
		{name: "site from the environment", args: []string{"--out", "o"}, env: map[string]string{"HOLOS_SITE_DIR": "s"}, want: options{holos: "holos", siteDir: "s", out: "o"}},
		{name: "flag over the environment", args: []string{"--site-dir", "f", "--out", "o"}, env: map[string]string{"HOLOS_SITE_DIR": "s"}, want: options{holos: "holos", siteDir: "f", out: "o"}},
		{name: "site with no out", args: []string{"--site-dir", "s"}, err: "--site-dir needs --out"},
		{name: "site from the environment with no out", env: map[string]string{"HOLOS_SITE_DIR": "s"}, err: "--site-dir needs --out"},
		{name: "out with no site", args: []string{"--out", "o"}, err: "--out needs --site-dir"},
		{name: "an argument", args: []string{"x"}, err: `unexpected argument "x"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parse(tc.args, &bytes.Buffer{}, env(tc.env))
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// checkout is a directory with .git, as a clone's root, and its holos/.

// checkout is a directory with .git, as a clone's root, its holos/ with a
// tools.sh, and a renderer of it with no tools check.
func checkout(t *testing.T) (top, holos string, r *renderer) {
	t.Helper()
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	holos = filepath.Join(top, "holos")
	for _, d := range []string{filepath.Join(top, ".git"), filepath.Join(holos, "deploy")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(holos, "tools.sh"), "#!/bin/sh\n")
	r, err = newRenderer(holos, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	r.tools = func(context.Context, *renderer) (string, error) { return "", nil }
	return top, holos, r
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckOut(t *testing.T) {
	top, holos, r := checkout(t)
	if r.top != top {
		t.Fatalf("top = %q, want %q", r.top, top)
	}

	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	linkIn := filepath.Join(outside, "into-checkout")
	if err := os.Symlink(holos, linkIn); err != nil {
		t.Fatal(err)
	}
	linkOut := filepath.Join(top, "out-link")
	if err := os.Symlink(outside, linkOut); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(outside, "empty")
	previous := filepath.Join(outside, "previous")
	other := filepath.Join(outside, "other")
	withLink := filepath.Join(outside, "with-link")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(previous, manifestFile), "{}")
	writeFile(t, filepath.Join(previous, "clusters", "a", "f.yaml"), "")
	writeFile(t, filepath.Join(other, "notes.txt"), "")
	writeFile(t, filepath.Join(withLink, manifestFile), "{}")
	if err := os.Symlink(holos, filepath.Join(withLink, "clusters")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, out, want, err string
	}{
		{name: "the checkout", out: top, err: "is in the git checkout"},
		{name: "its deploy", out: filepath.Join(holos, "deploy"), err: "is in the git checkout"},
		{name: "a new directory in it", out: filepath.Join(top, "new", "dir"), err: "is in the git checkout"},
		{name: "a link into it", out: linkIn, err: "is in the git checkout"},
		{name: "a new directory under a link into it", out: filepath.Join(linkIn, "new"), err: "is in the git checkout"},
		{name: "by .. into it", out: filepath.Join(outside, "..", filepath.Base(top), "x"), err: "is in the git checkout"},
		{name: "a directory holding it", out: filepath.Dir(top), err: "holds the git checkout"},
		{name: "a directory of something else", out: other, err: "neither empty nor a previous render"},
		{name: "a previous render with a link in it", out: withLink, err: "holds a link"},
		{name: "new, outside", out: filepath.Join(outside, "render"), want: filepath.Join(outside, "render")},
		{name: "empty", out: empty, want: empty},
		{name: "a previous render", out: previous, want: previous},
		{name: "a link in it to outside", out: filepath.Join(linkOut, "render"), want: filepath.Join(outside, "render")},
		{name: "a sibling with its name as a prefix", out: top + "-render", want: top + "-render"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.checkOut(tc.out)
			switch {
			case tc.err != "" && err == nil:
				t.Errorf("checkOut(%s) = %q, want it refused", tc.out, got)
			case tc.err != "" && !strings.Contains(err.Error(), tc.err):
				t.Errorf("err = %v, want %q", err, tc.err)
			case tc.err == "" && err != nil:
				t.Errorf("err = %v", err)
			case tc.err == "" && got != tc.want:
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestRunRefuses checks that run refuses a site directory or an --out in the
// checkout before it checks the tools, and runs nothing.
func TestRunRefuses(t *testing.T) {
	top, holos, _ := checkout(t)
	inside := filepath.Join(top, "site")
	writeFile(t, filepath.Join(inside, siteCUE, "site.cue"), "package holos\n")
	outside := testSite(t, map[string]string{"site.cue": "package holos\n"})
	for _, tc := range []struct {
		name      string
		site, out string
		err       string
	}{
		{name: "site in the checkout", site: inside, out: filepath.Join(t.TempDir(), "out"), err: "--site-dir " + inside + " is in the git checkout"},
		{name: "out in the checkout", site: outside, out: filepath.Join(holos, "deploy"), err: "is in the git checkout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			err := run(context.Background(), []string{"--holos", holos, "--site-dir", tc.site, "--out", tc.out}, io.Discard, &log, func(string) string { return "" })
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("err = %v, want %q:\n%s", err, tc.err, log.String())
			}
			if log.Len() != 0 {
				t.Errorf("ran something:\n%s", log.String())
			}
		})
	}
}

func TestExamples(t *testing.T) {
	for _, tc := range []struct {
		line string
		want []string
	}{
		{line: `address: 192.0.2.10`, want: []string{"192.0.2.10"}},
		{line: `- "198.51.100.7:6443"`, want: []string{"198.51.100.7"}},
		{line: `server: https://203.0.113.255:6443/`, want: []string{"203.0.113.255"}},
		{line: `cidr: 192.0.2.0/24 and 192.0.2.1.`, want: []string{"192.0.2.0", "192.0.2.1"}},
		{line: `a 192.0.2.1,192.0.2.2`, want: []string{"192.0.2.1", "192.0.2.2"}},
		{line: `address: 2001:db8::10`, want: []string{"2001:db8::10"}},
		{line: `server: https://[2001:DB8:0:1::5]:6443`, want: []string{"2001:DB8:0:1::5"}},
		{line: `prefix: 2001:0db8::/32`, want: []string{"2001:0db8::"}},
		{line: `email: admin@example.com`, want: []string{"example.com"}},
		{line: `host: quay.site.example.net.`, want: []string{"quay.site.example.net"}},
		{line: `url: https://Foo.Example.ORG/path`, want: []string{"Foo.Example.ORG"}},
		{line: `zone: cluster.example`, want: []string{"cluster.example"}},
		{line: `host: api.site.test:6443`, want: []string{"api.site.test"}},
		{line: `issuer: 192.0.2.5 and example.com and 2001:db8::1`, want: []string{"192.0.2.5", "2001:db8::1", "example.com"}},

		{line: `address: 10.0.0.1`},
		{line: `address: 1192.0.2.1`},
		{line: `address: 192.0.2.1234`},
		{line: `address: 192.0.2.1.5`},
		{line: `address: 5.192.0.2.1`},
		{line: `version: 203.0.1130`},
		{line: `address: 2001:db9::1`},
		{line: `address: 12001:db8::1`},
		{line: `address: fd00::2001:db8:1`},
		{line: `host: example.community`},
		{line: `host: notexample.com`},
		{line: `host: example.com.au`},
		{line: `host: example.co`},
		{line: `host: foo.testing`},
		{line: `host: foo.test.internal`},
		{line: `sni: sni-required.egress.ate.invalid`},
		{line: `zone: tidepool.localhost`},
		{line: `image: ghcr.io/example/test:v1`},
	} {
		if got := examples(tc.line); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("examples(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestScanFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, data string) string {
		p := filepath.Join(dir, name)
		writeFile(t, p, data)
		return p
	}
	p := write("cm.yaml", "kind: ConfigMap\ndata:\n  server: 198.18.0.5\n  issuer: https://192.0.2.60:6443\n  owner: admin@example.com\n")
	got, err := scanFile(p, "cm.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := []finding{{"cm.yaml", 4, "192.0.2.60"}, {"cm.yaml", 5, "example.com"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if s := want[0].String(); s != "cm.yaml:4: 192.0.2.60 is an example value" {
		t.Errorf("String() = %q", s)
	}

	p = write("crd.yaml", "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nspec:\n  description: e.g. foo.example.com\n")
	if got, err := scanFile(p, "crd.yaml"); err != nil || len(got) != 0 {
		t.Errorf("a CRD: %v, %v, want nothing", got, err)
	}

	// Only the CRD's own document is skipped: a ConfigMap after it that
	// names the kind in its data, and a List whose item's kind is the
	// CRD's, are read.
	p = write("multi.yaml", `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
spec:
  description: e.g. foo.example.com
---
apiVersion: v1
kind: ConfigMap
data:
  note: |
    kind: CustomResourceDefinition
  server: 192.0.2.7
--- # a comment
kind: List
items:
- kind: CustomResourceDefinition
  host: api.example.net
`)
	got, err = scanFile(p, "multi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want = []finding{{"multi.yaml", 11, "192.0.2.7"}, {"multi.yaml", 16, "api.example.net"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("multi.yaml: got %v, want %v", got, want)
	}
}

// TestCommittedRenderHasNoExample scans the committed render of every cluster
// but the laptop's, which no site sets and none of whose values is an example: a
// pattern that matches upstream content, as example.com in a CRD's
// description or atenet's .invalid sentinel would, fails here first.
// The laptop's sample admin is admin@example.com (sites.laptop, clusters.cue),
// a value a site would set.
//
// A cluster the render worker renders with a site directory
// (RenderWorker.sites, holos/render-targets.cue), such as estuary,
// renders the module's example defaults for the values the site sets, so its
// committed render holds example values by design. For such a cluster an
// example value passes only where it is one of the cluster's example
// defaults in holos/clusters.cue, or one of its site's, such as the
// resolver and the Ceph cluster of coast, or an address in its example
// ingress.loadBalancer block, from start to stop: anything else, an upstream
// match among them, still fails. A cluster the worker does not render with
// a site syncs its committed render, so an example default in its block
// fails here.
func TestCommittedRenderHasNoExample(t *testing.T) {
	sites := workerSites(t, filepath.Join("..", "..", "holos", "render-targets.cue"))
	defaults := moduleExamples(t, filepath.Join("..", "..", "holos", "clusters.cue"))
	for cluster := range defaults {
		if !sites[cluster] {
			t.Errorf("clusters: %s has an example default in holos/clusters.cue, but the render worker does not render it with a site (RenderWorker.sites)", cluster)
		}
	}
	clusters, err := os.ReadDir(filepath.Join("..", "..", "holos", "deploy", "clusters"))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range clusters {
		if c.Name() == "tidepool" || c.Name() == "tidepool-large" {
			continue
		}
		n++
		found, err := scanTree(filepath.Join("..", "..", "holos", "deploy", "clusters", c.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			if sites[c.Name()] && defaults[c.Name()].holds(f.value) {
				continue
			}
			t.Error(f)
		}
	}
	if n == 0 {
		t.Fatal("no cluster in holos/deploy/clusters")
	}
}

// TestExampleDefaultsLabeled checks that every example default in
// holos/clusters.cue, a default *"<value>" that holds an example value, says
// so on its line with a comment that starts // example, so a reader of the
// public CUE does not take it for a real address.
func TestExampleDefaultsLabeled(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "holos", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	def := regexp.MustCompile(`\*"([^"]+)"`)
	n := 0
	for i, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			continue
		}
		// The default is matched in the whole line, before the comment is
		// split off, so a default that holds // itself, such as a URL, is
		// found; its comment is what follows the line's last default.
		ms := def.FindAllStringSubmatchIndex(line, -1)
		if len(ms) == 0 {
			continue
		}
		_, comment, _ := strings.Cut(line[ms[len(ms)-1][1]:], "//")
		for _, m := range ms {
			v := line[m[2]:m[3]]
			if len(examples(v)) == 0 {
				continue
			}
			n++
			if !strings.HasPrefix(strings.TrimSpace(comment), "example") {
				t.Errorf("holos/clusters.cue:%d: the example default %s has no // example comment", i+1, v)
			}
		}
	}
	if n == 0 {
		t.Log("holos/clusters.cue has no example default")
	}
}

// TestExampleTreeNote checks that the committed tree of each cluster the
// render worker renders with a site, whose tree holds example values,
// carries the README.md that says so (components/argocd-apps), with the text
// of cluster-readme.md, and that no other cluster's does.
func TestExampleTreeNote(t *testing.T) {
	sites := workerSites(t, filepath.Join("..", "..", "holos", "render-targets.cue"))
	want, err := os.ReadFile(filepath.Join("..", "..", "holos", "components", "argocd-apps", "cluster-readme.md"))
	if err != nil {
		t.Fatal(err)
	}
	if found := examples(string(want)); len(found) > 0 {
		t.Errorf("cluster-readme.md holds example values %v, which the example check would find in every tree it is in", found)
	}
	clusters, err := os.ReadDir(filepath.Join("..", "..", "holos", "deploy", "clusters"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		note := filepath.Join("..", "..", "holos", "deploy", "clusters", c.Name(), "README.md")
		got, err := os.ReadFile(note)
		switch {
		case sites[c.Name()] && err != nil:
			t.Errorf("%s holds example values, but has no README.md that says so: %v", c.Name(), err)
		case sites[c.Name()] && !bytes.Equal(got, want):
			t.Errorf("%s is not holos/components/argocd-apps/cluster-readme.md", note)
		case !sites[c.Name()] && err == nil:
			t.Errorf("%s says its tree holds example values, but the render worker does not render %s with a site", note, c.Name())
		}
	}
}

// workerSites reads the clusters the render worker renders with a site
// directory, the keys of RenderWorker.sites, each written as
// sites: <cluster>: "ssh://...", from the file of the render targets. It fails when it finds none, so a change of that form cannot
// leave every cluster unexempted without notice, nor exempt one silently.
func workerSites(t *testing.T, path string) map[string]bool {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	site := regexp.MustCompile(`^\tsites: ([a-z0-9-]+): +"ssh://`)
	out := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if m := site.FindStringSubmatch(line); m != nil {
			out[m[1]] = true
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: no sites: <cluster>: \"ssh://...\" line, the form RenderWorker.sites is read in", path)
	}
	return out
}

// clusterExamples is a cluster's example defaults in holos/clusters.cue.
type clusterExamples struct {
	values map[string]bool
	// start and stop are its example ingress.loadBalancer block, when both
	// are example defaults.
	start, stop netip.Addr
}

// holds is whether v is one of the cluster's example defaults, or an IPv4
// address in its example LoadBalancer block.
func (e clusterExamples) holds(v string) bool {
	if e.values[v] {
		return true
	}
	a, err := netip.ParseAddr(v)
	if err != nil || !a.Is4() || !e.start.IsValid() || !e.stop.IsValid() {
		return false
	}
	return e.start.Compare(a) <= 0 && a.Compare(e.stop) <= 0
}

// moduleExamples reads each cluster's example defaults from the file of
// clusters: the string literals marked as a default, *"<value>", in the
// block clusters: <name>: { ... } that are example values, and the start
// and stop of its ingress: loadBalancer: { ... } block among them. A
// cluster also takes the example defaults of its site's block,
// sites: <name>: { ... }, which it names as site: sites.<name>: a string
// default there, or each string of a list default, *["<value>", ...].
func moduleExamples(t *testing.T, path string) map[string]clusterExamples {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	open := regexp.MustCompile(`^clusters: "?([a-z0-9-]+)"?: \{$`)
	openSite := regexp.MustCompile(`^sites: ([a-z0-9-]+): \{$`)
	siteOf := regexp.MustCompile(`^\tsite: +sites\.([a-z0-9-]+)$`)
	def := regexp.MustCompile(`\*"([^"]+)"`)
	listDef := regexp.MustCompile(`\*\[([^\]]*)\]`)
	str := regexp.MustCompile(`"([^"]+)"`)
	bound := regexp.MustCompile(`^\t\t(start|stop): +\*"([^"]+)"`)
	out := map[string]clusterExamples{}
	siteValues := map[string]map[string]bool{}
	clusterSite := map[string]string{}
	cluster, site, inLB := "", "", false
	for _, line := range strings.Split(string(data), "\n") {
		if m := open.FindStringSubmatch(line); m != nil {
			cluster, site, inLB = m[1], "", false
			continue
		}
		if m := openSite.FindStringSubmatch(line); m != nil {
			cluster, site, inLB = "", m[1], false
			continue
		}
		if line == "}" {
			cluster, site, inLB = "", "", false
			continue
		}
		if site != "" {
			var lits []string
			for _, m := range def.FindAllStringSubmatch(line, -1) {
				lits = append(lits, m[1])
			}
			for _, m := range listDef.FindAllStringSubmatch(line, -1) {
				for _, q := range str.FindAllStringSubmatch(m[1], -1) {
					lits = append(lits, q[1])
				}
			}
			for _, l := range lits {
				for _, v := range examples(l) {
					if siteValues[site] == nil {
						siteValues[site] = map[string]bool{}
					}
					siteValues[site][v] = true
				}
			}
			continue
		}
		if cluster == "" {
			continue
		}
		if m := siteOf.FindStringSubmatch(line); m != nil {
			clusterSite[cluster] = m[1]
		}
		switch line {
		case "\tingress: loadBalancer: {":
			inLB = true
		case "\t}":
			inLB = false
		}
		for _, m := range def.FindAllStringSubmatch(line, -1) {
			for _, v := range examples(m[1]) {
				e := out[cluster]
				if e.values == nil {
					e.values = map[string]bool{}
				}
				e.values[v] = true
				out[cluster] = e
			}
		}
		if m := bound.FindStringSubmatch(line); inLB && m != nil && len(examples(m[2])) > 0 {
			a, err := netip.ParseAddr(m[2])
			if err != nil || !a.Is4() {
				continue
			}
			e := out[cluster]
			if m[1] == "start" {
				e.start = a
			} else {
				e.stop = a
			}
			out[cluster] = e
		}
	}
	for c, st := range clusterSite {
		if len(siteValues[st]) == 0 {
			continue
		}
		e := out[c]
		if e.values == nil {
			e.values = map[string]bool{}
		}
		for v := range siteValues[st] {
			e.values[v] = true
		}
		out[c] = e
	}
	return out
}

// TestModuleExamples checks what the exemption above reads from a file of
// clusters: the defaults of each cluster's own block, and a LoadBalancer
// block of its start and stop alone, so an address between the block and
// the API server's address is not taken, and the defaults of the block of
// the site a cluster names, string and list defaults alike, but not a value
// of the site that is not a default.
func TestModuleExamples(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clusters.cue")
	if err := os.WriteFile(path, []byte(`clusters: alpha: {
	ingress: loadBalancer: {
		start: *"192.0.2.10" | string
		stop:  *"192.0.2.13" | string
	}
	apiServer: address: *"192.0.2.20" | string
	dnsDomain: *"cluster.local" | string
}
clusters: beta: {
	apiServer: address: "10.0.0.1"
}
sites: lab: {
	dns: forward: resolvers: *["198.51.100.53"] | [...string]
	ceph: {
		fsid:     *"00000000-0000-0000-0000-000000000000" | string
		monitors: *["198.51.100.61:6789", "198.51.100.62:6789"] | [...string]
	}
	emailDomain: "example.org"
}
sites: home: {
	dns: forward: resolvers: ["10.0.0.53"]
}
clusters: gamma: {
	site: sites.lab
	apiServer: address: "10.0.0.2"
}
clusters: delta: {
	site: sites.home
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := moduleExamples(t, path)
	if len(got) != 2 || got["beta"].values != nil || got["delta"].values != nil {
		t.Fatalf("clusters with example defaults: %v, want alpha and gamma", got)
	}
	for v, want := range map[string]bool{
		"198.51.100.53": true, "198.51.100.61": true, "198.51.100.62": true,
		"00000000-0000-0000-0000-000000000000": true, "example.org": false, "198.51.100.63": false,
	} {
		if got["gamma"].holds(v) != want {
			t.Errorf("gamma: holds(%s) = %v, want %v", v, !want, want)
		}
	}
	alpha := got["alpha"]
	for v, want := range map[string]bool{
		"192.0.2.10": true, "192.0.2.11": true, "192.0.2.13": true, "192.0.2.20": true,
		"192.0.2.9": false, "192.0.2.14": false, "192.0.2.17": false, "198.51.100.1": false, "example.com": false,
	} {
		if alpha.holds(v) != want {
			t.Errorf("holds(%s) = %v, want %v", v, !want, want)
		}
	}
	sitesPath := filepath.Join(t.TempDir(), "render-worker.cue")
	if err := os.WriteFile(sitesPath, []byte("\tsites: [T=string]: =~\"^ssh://[^ ]+$\"\n\tsites: alpha:     \"ssh://git@example.com/site.git\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if s := workerSites(t, sitesPath); !reflect.DeepEqual(s, map[string]bool{"alpha": true}) {
		t.Errorf("workerSites = %v, want alpha alone", s)
	}
}

func TestCheckSiteClusters(t *testing.T) {
	defined := []string{"a", "b"}
	if got, err := checkSiteClusters([]string{"b"}, defined); err != nil || !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("got %v, %v", got, err)
	}
	for listed, msg := range map[string]string{
		"":    "the site lists no cluster",
		"c":   "site: clusters names c, which is not a cluster",
		"a,a": "names a twice",
	} {
		var l []string
		if listed != "" {
			l = strings.Split(listed, ",")
		}
		if _, err := checkSiteClusters(l, defined); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%q: err = %v, want %q", listed, err, msg)
		}
	}
}

// TestCheckSiteOnlyTaken checks that a site render refuses a cluster of the
// site that takes a siteOnly entry the site does not list, which the render
// would otherwise drop with its Application.
func TestCheckSiteOnlyTaken(t *testing.T) {
	taken := map[string][]string{"estuary": {"holos-api"}, "another": {"other"}}
	if err := checkSiteOnlyTaken([]string{"estuary"}, []string{"holos-api"}, taken); err != nil {
		t.Errorf("listed: %v", err)
	}
	if err := checkSiteOnlyTaken([]string{"tidepool"}, nil, taken); err != nil {
		t.Errorf("a cluster that takes none: %v", err)
	}
	err := checkSiteOnlyTaken([]string{"estuary"}, nil, taken)
	if err == nil || !strings.Contains(err.Error(), "cluster estuary takes holos-api") {
		t.Errorf("a missing siteOnly component: %v", err)
	}
	err = checkSiteOnlyTaken([]string{"estuary", "another"}, []string{"holos-api"}, taken)
	if err == nil || !strings.Contains(err.Error(), "cluster another takes other") {
		t.Errorf("a missing siteOnly component on a second cluster: %v", err)
	}
}

func TestCheckSiteComponents(t *testing.T) {
	_, holos, _ := checkout(t)
	writeFile(t, filepath.Join(holos, "components", "hello", "hello.cue"), "package x\n")
	for _, tc := range []struct {
		listed     []string
		registered map[string]string
		own        []string
		err        string
	}{
		{},
		{listed: []string{"api"}, own: []string{"api"}},
		{listed: []string{"web", "api"}, own: []string{"api", "web"}},
		{listed: []string{"api"}, err: "no directory cue/components/api/"},
		{own: []string{"api"}, err: "which neither site: components nor site: registry names"},
		{listed: []string{"api", "api"}, own: []string{"api"}, err: "names a component twice"},
		{listed: []string{"api"}, registered: map[string]string{"web": "web"}, own: []string{"api", "web"}},
		{registered: map[string]string{"web-one": "web", "web-two": "web"}, own: []string{"web"}},
		{registered: map[string]string{"hello-two": "hello"}},
		{registered: map[string]string{"web": "web"}, err: "neither the site nor the module has a directory components/web/"},
		{registered: map[string]string{"web": "web"}, own: []string{"api", "web"}, err: "cue/components/api/ is a component of its own"},
	} {
		err := checkSiteComponents(tc.listed, tc.registered, tc.own, holos)
		switch {
		case tc.err == "" && err != nil:
			t.Errorf("%+v: %v", tc, err)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("%+v: %v, want %q", tc, err, tc.err)
		}
	}
}

// testSite is a site directory with files, under its cue/.
func testSite(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, siteCUE), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		writeFile(t, filepath.Join(dir, siteCUE, filepath.FromSlash(name)), data)
	}
	return dir
}

func TestReadSite(t *testing.T) {
	top, holos, _ := checkout(t)
	writeFile(t, filepath.Join(holos, "clusters.cue"), "package x\n")
	writeFile(t, filepath.Join(holos, "pins", "estuary.cue"), "package x\n")
	writeFile(t, filepath.Join(holos, "README.md"), "module\n")
	writeFile(t, filepath.Join(holos, "pins", "README.md"), "module\n")
	writeFile(t, filepath.Join(holos, "keys", "old.pub"), "key\n")

	// Every file is taken, CUE or not, but a README.md, which is left out by
	// name, even where the module has its path.
	s, err := readSite(testSite(t, map[string]string{
		"site.cue":                 "",
		"pins/laptop.cue":          "",
		"README.md":                "site\n",
		"pins/README.md":           "site\n",
		"keys/new.pub":             "key\n",
		"dashboards/site.json":     "{}\n",
		"guide/GUIDE.md":           "site\n",
		"projects/web/deploy.yaml": "kind: Deployment\n",
		"projects/web/.hidden":     "",
	}), holos, top)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"dashboards/site.json", "guide/GUIDE.md", "keys/new.pub", "pins/laptop.cue", "projects/web/.hidden", "projects/web/deploy.yaml", "site.cue"}; !reflect.DeepEqual(s.files, want) {
		t.Errorf("files = %q, want %q", s.files, want)
	}
	if want := []string{"README.md", "pins/README.md"}; !reflect.DeepEqual(s.readmes, want) {
		t.Errorf("readmes = %q, want %q", s.readmes, want)
	}

	// A component of the site's own, a directory the module does not have
	// under components/, is taken whole, its README.md too.
	writeFile(t, filepath.Join(holos, "components", "hello", "hello.cue"), "package x\n")
	s, err = readSite(testSite(t, map[string]string{
		"site.cue":                             "",
		"components/api/api.cue":               "",
		"components/api/README.md":             "site\n",
		"components/api/typemeta.yaml":         "kind: BuildPlan\n",
		"components/api/vendor/abc/crd/x.yaml": "kind: CustomResourceDefinition\n",
		"components/hello/extra.cue":           "",
		"components/hello/vendor/x.yaml":       "site\n",
		"components/web.cue":                   "",
	}), holos, top)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"components/api/README.md", "components/api/api.cue", "components/api/typemeta.yaml", "components/api/vendor/abc/crd/x.yaml",
		"components/hello/extra.cue", "components/hello/vendor/x.yaml", "components/web.cue", "site.cue"}; !reflect.DeepEqual(s.files, want) {
		t.Errorf("files = %q, want %q", s.files, want)
	}
	if want := []string{"api"}; !reflect.DeepEqual(s.components, want) {
		t.Errorf("components = %q, want %q", s.components, want)
	}

	inside := filepath.Join(top, "site")
	writeFile(t, filepath.Join(inside, siteCUE, "site.cue"), "")
	linked := t.TempDir()
	if err := os.Symlink(filepath.Join(inside, siteCUE), filepath.Join(linked, siteCUE)); err != nil {
		t.Fatal(err)
	}

	// A link is refused by name whatever it names, a directory too, since
	// nothing under it would be taken.
	link := testSite(t, map[string]string{"site.cue": ""})
	if err := os.Symlink(t.TempDir(), filepath.Join(link, siteCUE, "keys")); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		dir  string
		err  string
	}{
		{name: "a link", dir: link, err: "keys: not a regular file"},
		{name: "replaces a file that is not CUE", dir: testSite(t, map[string]string{"site.cue": "", "keys/old.pub": ""}), err: "the module has keys/old.pub already"},
		{name: "replaces a file", dir: testSite(t, map[string]string{"clusters.cue": ""}), err: "the module has clusters.cue already"},
		{name: "replaces a nested file", dir: testSite(t, map[string]string{"pins/estuary.cue": ""}), err: "the module has pins/estuary.cue already"},
		{name: "into deploy", dir: testSite(t, map[string]string{"deploy/x.yaml": ""}), err: "not to its deploy/"},
		{name: "into cue.mod", dir: testSite(t, map[string]string{"cue.mod/x.cue": ""}), err: "of cue.mod/ a site has only"},
		{name: "replaces a file beside a README", dir: testSite(t, map[string]string{"README.md": "", "pins/estuary.cue": ""}), err: "the module has pins/estuary.cue already"},
		{name: "empty", dir: testSite(t, map[string]string{}), err: "no CUE file in its cue/"},
		{name: "no CUE file", dir: testSite(t, map[string]string{"README.md": ""}), err: "no CUE file in its cue/"},
		{name: "a component of its own with no CUE file", dir: testSite(t, map[string]string{"components/api/typemeta.yaml": ""}), err: "no CUE file in its cue/"},
		{name: "replaces a file of a component", dir: testSite(t, map[string]string{"components/hello/hello.cue": ""}), err: "the module has components/hello/hello.cue already"},
		{name: "in the checkout", dir: inside, err: "is in the git checkout"},
		{name: "its cue/ a link into the checkout", dir: linked, err: "is in the git checkout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readSite(tc.dir, holos, top); err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("err = %v, want %q", err, tc.err)
			}
		})
	}
}

// TestModule checks that the temporary module is a copy, with no link out of
// it: a write anywhere in it, such as the chart holos pulls into a
// component's vendor/ for a version a site pins and the module has not
// vendored, stays out of holos/.
func TestModule(t *testing.T) {
	top, holos, _ := checkout(t)
	for _, f := range []string{"clusters.cue", "pins/estuary.cue", "components/coredns/coredns.cue", "components/coredns/vendor/1.0.0/coredns/Chart.yaml", "deploy/clusters/a/f.yaml"} {
		writeFile(t, filepath.Join(holos, filepath.FromSlash(f)), f)
	}
	if err := os.Symlink("coredns.cue", filepath.Join(holos, "components", "coredns", "alias.cue")); err != nil {
		t.Fatal(err)
	}
	s, err := readSite(testSite(t, map[string]string{"site.cue": "site", "pins/laptop.cue": "pins"}), holos, top)
	if err != nil {
		t.Fatal(err)
	}
	mod := filepath.Join(t.TempDir(), "holos")
	if err := s.module(holos, mod); err != nil {
		t.Fatal(err)
	}

	err = filepath.WalkDir(mod, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		if !within(target, mod) {
			t.Errorf("%s: a link out of the module, to %s", path, target)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"clusters.cue", "pins/estuary.cue", "pins/laptop.cue", "site.cue", "components/coredns/vendor/1.0.0/coredns/Chart.yaml"} {
		if fi, err := os.Lstat(filepath.Join(mod, p)); err != nil || !fi.Mode().IsRegular() {
			t.Errorf("%s: want a copy, %v", p, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(mod, "deploy")); !os.IsNotExist(err) {
		t.Errorf("deploy: %v, want no entry, so no render writes to the checkout's", err)
	}

	// What holos does for a chart version that is not vendored, and an
	// overwrite of a file the module has, through a link and not.
	writeFile(t, filepath.Join(mod, "components", "coredns", "vendor", "1.0.1", "coredns", "Chart.yaml"), "pulled")
	writeFile(t, filepath.Join(mod, "components", "coredns", "vendor", "1.0.0", "coredns", "Chart.yaml"), "changed")
	writeFile(t, filepath.Join(mod, "components", "coredns", "alias.cue"), "changed")
	for _, p := range []string{"site.cue", "pins/laptop.cue", "components/coredns/vendor/1.0.1"} {
		if _, err := os.Stat(filepath.Join(holos, filepath.FromSlash(p))); !os.IsNotExist(err) {
			t.Errorf("holos/%s: %v, want nothing written into holos/", p, err)
		}
	}
	for _, p := range []string{"components/coredns/vendor/1.0.0/coredns/Chart.yaml", "components/coredns/coredns.cue"} {
		if got, err := os.ReadFile(filepath.Join(holos, filepath.FromSlash(p))); err != nil || string(got) != p {
			t.Errorf("holos/%s = %q, %v, want it unchanged", p, got, err)
		}
	}

	// A link out of the module is refused.
	if err := os.Symlink(filepath.Join(top, ".git"), filepath.Join(holos, "out.cue")); err != nil {
		t.Fatal(err)
	}
	if err := s.module(holos, filepath.Join(t.TempDir(), "holos")); err == nil || !strings.Contains(err.Error(), "a link out of the module") {
		t.Errorf("a link out of the module: err = %v", err)
	}
}

func TestPathMap(t *testing.T) {
	siteDir := filepath.FromSlash("/sites/laptop/cue")
	holos := filepath.FromSlash("/src/distro/holos")
	mod := filepath.FromSlash("/tmp/holos-render-1/holos")
	m := newPathMap(mod, holos, &site{dir: siteDir, files: []string{"site.cue", "pins/laptop.cue"}})
	for _, tc := range []struct{ in, want string }{
		{
			in:   `clusters.laptop.production: conflicting values "yes" and bool (mismatched types string and bool):`,
			want: `clusters.laptop.production: conflicting values "yes" and bool (mismatched types string and bool):`,
		},
		{in: `    ./site.cue:12:3`, want: `    /sites/laptop/cue/site.cue:12:3`},
		{in: `    site.cue:12:3`, want: `    /sites/laptop/cue/site.cue:12:3`},
		{in: `    ./clusters.cue:115:2`, want: `    ./clusters.cue:115:2`},
		{in: `    /tmp/holos-render-1/holos/site.cue:4:1`, want: `    /sites/laptop/cue/site.cue:4:1`},
		{in: `    /tmp/holos-render-1/holos/pins/laptop.cue:4:1`, want: `    /sites/laptop/cue/pins/laptop.cue:4:1`},
		{in: `    ./pins/laptop.cue:4:1`, want: `    /sites/laptop/cue/pins/laptop.cue:4:1`},
		{in: `    /tmp/holos-render-1/holos/clusters.cue:115:2`, want: `    /src/distro/holos/clusters.cue:115:2`},
		{in: `could not run: "/tmp/holos-render-1/holos/components/x"`, want: `could not run: "/src/distro/holos/components/x"`},
		{in: `    ../cue-cache/mod/extract/packages.example.com/note@v0.1.0/note.cue:3:1`, want: `    packages.example.com/note@v0.1.0/note.cue:3:1`},
		{in: `/tmp/holos-render-1/cue-cache/mod/extract/packages.example.com/note@v0.1.0 has h1:x`, want: `packages.example.com/note@v0.1.0 has h1:x`},
		{in: `    ./mysite.cue:1:1`, want: `    ./mysite.cue:1:1`},
	} {
		if got := m.rewrite(filepath.FromSlash(tc.in)); got != filepath.FromSlash(tc.want) {
			t.Errorf("rewrite(%q) =\n  %q, want\n  %q", tc.in, got, tc.want)
		}
	}

	var b bytes.Buffer
	w := m.writer(&b)
	for _, p := range []string{"error at ./si", "te.cue:1:2\nnext /tmp/holos-render-1/holos/x", ".cue"} {
		if _, err := w.Write([]byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if want := filepath.FromSlash("error at /sites/laptop/cue/site.cue:1:2\nnext /src/distro/holos/x.cue"); b.String() != want {
		t.Errorf("writer wrote %q, want %q", b.String(), want)
	}
}
