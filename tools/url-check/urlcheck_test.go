package urlcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseRedirects(t *testing.T) {
	rules, err := ParseRedirects(strings.NewReader(`
# comment
/a        /b
/c        /d 301
/n/*      /m/:splat 301
/p/:x/q   /r/:x/ 308
/s        https://example.com/s 302
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 5 || rules[0].Status != 302 || rules[1].Status != 301 {
		t.Fatalf("rules = %+v", rules)
	}
	for _, tc := range []struct{ path, to string }{
		{"/a", "/b"},
		{"/n/x/y/", "/m/x/y/"},
		{"/p/v1/q", "/r/v1/"},
	} {
		if _, to, ok := FirstMatch(rules, tc.path); !ok || to != tc.to {
			t.Errorf("FirstMatch(%q) = %q, %v; want %q", tc.path, to, ok, tc.to)
		}
	}
	for _, p := range []string{"/a/", "/n", "/n/", "/p/a/b/q", "/p//q", "/c/"} {
		if _, _, ok := FirstMatch(rules, p); ok {
			t.Errorf("FirstMatch(%q) matched", p)
		}
	}

	for _, bad := range []string{
		"/a /b 404",
		"/a /b 301 extra",
		"a /b",
		"/a?x=1 /b",
		"/*/x/* /b",
		"/:a/:a /b",
		"/a https://example.com/ 200",
		"/a " + strings.Repeat("b", MaxLine),
	} {
		if _, err := ParseRedirects(strings.NewReader(bad)); err == nil {
			t.Errorf("ParseRedirects(%q) accepted it", bad)
		}
	}
	var many strings.Builder
	for i := 0; i <= MaxDynamic; i++ {
		many.WriteString("/d" + strings.Repeat("x", i) + "/* /e 301\n")
	}
	if _, err := ParseRedirects(strings.NewReader(many.String())); err == nil {
		t.Errorf("ParseRedirects accepted %d dynamic rules", MaxDynamic+1)
	}
}

// testSite writes a small site and returns it with its rules.
func testSite(t *testing.T, redirects string) *Site {
	t.Helper()
	root := t.TempDir()
	for name, body := range map[string]string{
		"index.html":          `<h1 id=top>home</h1>`,
		"404.html":            `not found`,
		"docs/index.html":     `<h2 id="intro">x</h2>`,
		"docs/a/index.html":   `<h2 id=Kind>x</h2><a name="old">y</a><div data-id="nope">`,
		"page.html":           `<p id='quoted'>`,
		"img/card.png":        "png",
		"docs/b/c/index.html": `<p id="a&amp;b">`,
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
	}
	os.WriteFile(filepath.Join(root, "_redirects"), []byte(redirects), 0o644)
	s, err := LoadSite(root)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestServe(t *testing.T) {
	s := testSite(t, "/old /docs/a/ 301\n/proxy /docs/a/ 200\n")
	for _, tc := range []struct {
		path     string
		status   int
		location string
	}{
		{"/", 200, ""},
		{"/docs/", 200, ""},
		{"/docs", 308, "/docs/"},
		{"/docs/index.html", 308, "/docs/"},
		{"/page", 200, ""},
		{"/page.html", 308, "/page"},
		{"/page/", 308, "/page"},
		{"/img/card.png", 200, ""},
		{"/old?utm=1", 301, "/docs/a/"},
		{"/proxy", 200, ""},
		{"/missing/", 404, ""},
	} {
		r := s.Get(tc.path)
		if r.Status != tc.status || r.Location != tc.location {
			t.Errorf("Get(%q) = %d %q; want %d %q", tc.path, r.Status, r.Location, tc.status, tc.location)
		}
	}
}

func TestCheck(t *testing.T) {
	s := testSite(t, strings.Join([]string{
		"/old       /docs/a/ 301",
		"/frag      /docs/a/#Kind 301",
		"/badfrag   /docs/a/#Gone 301",
		"/away      https://example.com/x 301",
		"/self      https://holos.run/docs/ 301",
		"/loop      /loop2 301",
		"/loop2     /loop3 301",
		"/loop3     /loop4 301",
		"/loop4     /docs/ 301",
		"/next/*    /docs/:splat 301",
		"/dead      /nowhere/ 301",
	}, "\n"))
	pass := []string{
		"/", "/docs#intro", "/docs/a/#Kind", "/docs/a/#old", "/page#quoted",
		"/old#Kind", "/frag", "/away", "/self#intro", "/next/a/#Kind",
		"/docs/b/c/#a%26b", "/loop2",
	}
	fail := []string{
		"/docs/a/#nope", "/docs/a/#kind", "/img/card.png#x", "/badfrag",
		"/loop", "/dead", "/missing", "/old#Missing",
	}
	for _, u := range pass {
		if r := s.Check(u); r.Err != nil {
			t.Errorf("Check(%q) failed: %v (%v)", u, r.Err, r.Chain)
		}
	}
	for _, u := range fail {
		if r := s.Check(u); r.Err == nil {
			t.Errorf("Check(%q) passed (%v)", u, r.Chain)
		}
	}
}

func TestLint(t *testing.T) {
	s := testSite(t, strings.Join([]string{
		"/x/y      /page 301",  // 1: fine
		"/docs/    /page 301",  // 2: hides /docs/
		"/fine     /docs/ 301", // 3: fine
		"/fine     /page 301",  // 4: already matched by 3
		"/docs/b/* /page 301",  // 5: hides /docs/b/c/
		"/img/*    /docs/ 302", // 6: hides /img/card.png
		"/proxy/*  /docs/ 200", // 7: a rewrite hides nothing
		"/late     /docs/ 301", // 8: static after dynamic
	}, "\n"))
	var got []string
	for _, err := range s.Lint() {
		got = append(got, err.Error())
	}
	all := strings.Join(got, "\n")
	for _, want := range []string{
		"line 4: /fine is already matched by line 3",
		"line 8: static rule /late comes after the dynamic rule on line 5",
		"line 2: /docs/ hides /docs/,",
		"line 5: /docs/b/* hides /docs/b/c/,",
		"line 6: /img/* hides /img/card.png,",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("Lint lacks %q:\n%s", want, all)
		}
	}
	if len(got) != 5 {
		t.Errorf("Lint = %d errors, want 5:\n%s", len(got), all)
	}
}
