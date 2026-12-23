package main

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// exampleSite is the distro's example site directory, which docs/sites.md
// describes and an adopter copies out of the clone.
var exampleSite = filepath.Join("..", "..", "examples", "site")

// TestExampleSite renders examples/site with --site-dir, as its README says
// an adopter does, so the example cannot fall out of step with the public
// CUE. cmd/render refuses a site directory in the checkout, so the test
// renders a copy of it in a temporary directory, as the README tells an
// adopter to copy it out of the clone.
//
// Every value the example sets is an example value, RFC 5737's, so the
// render's example check fails it, and the production check is not loosened
// for it: no flag, environment variable or field of a site turns the check
// off. The test instead holds the render to the one failure an adopter is
// meant to see:
//
//   - The render of each of the site's clusters is written, into --out.
//   - The only error is the example check's.
//   - Each example value the check names is a value the site's own CUE sets,
//     or an address in the LoadBalancer block it sets: none is a default of
//     the module that the site left in place.
//   - Each value the site sets reaches the render.
//
// So a change to the public CUE that breaks the example, such as a field
// renamed or a cluster's values moved, fails here, and so does one that
// leaves a module default in a site's render. git status is as it was.
//
// It runs only with RENDERTEST_TOOLS=1, as TestSiteRender does.
func TestExampleSite(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the tools holos/tools.sh installs", toolsVar)
	}
	t.Parallel()
	before := gitStatus(t)
	site := filepath.Join(t.TempDir(), "site")
	copyTree(t, exampleSite, site)
	set, block := exampleSiteValues(t, filepath.Join(site, siteCUE))
	clusters := exampleSiteClusters(t, filepath.Join(site, siteCUE, "site.cue"))

	out := filepath.Join(t.TempDir(), "out")
	var stderr bytes.Buffer
	err := run(context.Background(), []string{"--holos", filepath.Join("..", "..", "holos"), "--site-dir", site, "--out", out},
		io.Discard, &stderr, func(string) string { return "" })
	log := stderr.String()
	if err == nil {
		t.Fatalf("the example site rendered with no example value; its values are all examples, so the example check must name them:\n%s", log)
	}
	if !regexp.MustCompile(`^[0-9]+ example values? in the render of ` + regexp.QuoteMeta(strings.Join(clusters, ", ")) + `, in `).MatchString(err.Error()) {
		t.Fatalf("err = %v, want only the example check's failure:\n%s", err, log)
	}
	for _, c := range clusters {
		if fi, err := os.Stat(filepath.Join(out, "clusters", c)); err != nil || !fi.IsDir() {
			t.Errorf("no render of %s in %s: %v", c, out, err)
		}
	}

	finding := regexp.MustCompile(`(?m)^(.+):[0-9]+: (\S+) is an example value$`)
	found := map[string]bool{}
	for _, m := range finding.FindAllStringSubmatch(log, -1) {
		v := m[2]
		found[v] = true
		if !set[v] && !block.holds(v) {
			t.Errorf("%s holds %s, an example value the site does not set: a default of the module the site leaves in place", m[1], v)
		}
	}
	if len(found) == 0 {
		t.Fatalf("the example check named no value:\n%s", log)
	}
	for v := range set {
		if !found[v] {
			t.Errorf("the site sets %s, which is not in the render of %s", v, strings.Join(clusters, ", "))
		}
	}
	if after := gitStatus(t); after != before {
		t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// exampleSiteValues reads the example values a site's CUE files under dir
// set, in their string literals, comments left out, and the LoadBalancer
// block a start and a stop among them make.
func exampleSiteValues(t *testing.T, dir string) (map[string]bool, clusterExamples) {
	t.Helper()
	lit := regexp.MustCompile(`"([^"]*)"`)
	bound := regexp.MustCompile(`^\s*(start|stop):\s*"([^"]+)"`)
	set := map[string]bool{}
	var block clusterExamples
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".cue" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(data), "\n") {
			code, _, _ := strings.Cut(line, "//")
			for _, m := range lit.FindAllStringSubmatch(code, -1) {
				for _, v := range examples(m[1]) {
					set[v] = true
				}
			}
			if m := bound.FindStringSubmatch(code); m != nil {
				if a, err := netip.ParseAddr(m[2]); err == nil && a.Is4() {
					if m[1] == "start" {
						block.start = a
					} else {
						block.stop = a
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(set) == 0 {
		t.Fatalf("%s sets no example value", dir)
	}
	return set, block
}

// exampleSiteClusters reads site: clusters from the site's site.cue, sorted
// as the render names them.
func exampleSiteClusters(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^site: clusters: \[([^\]]*)\]`).FindStringSubmatch(string(data))
	if m == nil {
		t.Fatalf("%s: no site: clusters: [...] line", path)
	}
	var out []string
	for _, c := range strings.Split(m[1], ",") {
		if c = strings.Trim(strings.TrimSpace(c), `"`); c != "" {
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// copyTree copies the regular files under src to dst.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		return copyFile(path, filepath.Join(dst, rel))
	})
	if err != nil {
		t.Fatal(err)
	}
}
