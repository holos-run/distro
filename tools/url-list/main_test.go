package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFindURLs(t *testing.T) {
	in := `
See https://holos.run/docs/v1alpha5/api/core/#BuildPlan.
[docs](https://holos.run/docs/topics/) and <https://www.holos.run/blog/why-cue-for-configuration/>
// holos.run/docs/next/api/author/#Helm
"https://holos.run"
http://holos.run/docs/setup/?utm=x#dependencies,
go.holos.run/distro and https://go.holos.run/x are another host
jeff@holos.run is an address; my-holos.run/docs is another domain
https://holos.run/docs/$version/ is a template
`
	got := FindURLs([]byte(in))
	want := []string{
		"/docs/v1alpha5/api/core/#BuildPlan",
		"/docs/topics/",
		"/blog/why-cue-for-configuration/",
		"/docs/next/api/author/#Helm",
		"/",
		"/docs/setup/#dependencies",
	}
	if !slices.Equal(got, want) {
		t.Errorf("FindURLs:\n got %q\nwant %q", got, want)
	}
}

func TestNormalize(t *testing.T) {
	for raw, want := range map[string]string{
		"https://holos.run":                   "/",
		"https://holos.run/":                  "/",
		"https://holos.run/docs/":             "/docs/",
		"https://holos.run/docs/x/#Frag).":    "/docs/x/#Frag",
		"holos.run/docs/api/core/v1alpha4/":   "/docs/api/core/v1alpha4/",
		"https://WWW.holos.run/a?b=c#d":       "/a#d",
		"https://holos.run/docs/a%20b/":       "/docs/a%20b/",
		"https://holos.run/img/cards/x.png":   "/img/cards/x.png",
		"https://holos.run/docs/next/#Kind":   "/docs/next/#Kind",
		"https://holos.run/docs/v1alpha5/**":  "/docs/v1alpha5/",
		"https://holos.run/docs/topics/;":     "/docs/topics/",
		"https://holos.run/blog/post/'":       "/blog/post/",
		"https://holos.run/docs/a/#anchor_1_": "/docs/a/#anchor_1",
	} {
		// A ) closes the match in FindURLs, so trim it as the regexp does.
		raw = strings.TrimSuffix(strings.TrimSuffix(raw, "."), ")")
		got, ok := Normalize(raw)
		if !ok || got != want {
			t.Errorf("Normalize(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	if _, ok := Normalize("https://go.holos.run/distro"); ok {
		t.Errorf("Normalize accepted another host")
	}
}

func TestScanDirSkips(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "https://holos.run/docs/kept/")
	write("node_modules/x/README.md", "https://holos.run/docs/node/")
	write("vendor/x/doc.go", "https://holos.run/docs/vendor/")
	write("build/index.html", "https://holos.run/docs/build/")
	write("site/hugo.yaml", "baseURL: https://holos.run/docs/hugo/")
	write("site/pages/x.md", "https://holos.run/docs/site/")
	write("bin.dat", "https://holos.run/docs/binary/\x00")

	got, err := ScanDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got["/docs/kept/"] {
		t.Errorf("ScanDir = %v, want only /docs/kept/", got)
	}
}

func TestReadListAndSitemap(t *testing.T) {
	dir := t.TempDir()
	list := filepath.Join(dir, "urls.txt")
	os.WriteFile(list, []byte("# comment\n\n/blog/\n/blog/a/ # note\n/blog/a/  /elsewhere/ 301\n"), 0o644)
	sitemap := filepath.Join(dir, "sitemap.xml")
	os.WriteFile(sitemap, []byte(`<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://holos.run/docs/v1alpha5/</loc></url><url><loc>https://holos.run/</loc></url></urlset>`), 0o644)

	l, err := ReadList(list)
	if err != nil {
		t.Fatal(err)
	}
	if len(l) != 2 || !l["/blog/"] || !l["/blog/a/"] {
		t.Errorf("ReadList = %v", l)
	}
	s, err := ReadSitemap(sitemap)
	if err != nil {
		t.Fatal(err)
	}
	if len(s) != 2 || !s["/docs/v1alpha5/"] || !s["/"] {
		t.Errorf("ReadSitemap = %v", s)
	}

	var buf bytes.Buffer
	WriteList(&buf, []Source{{Name: "a", Paths: l}, {Name: "b", Paths: s}}, "go run ./tools/url-list x")
	out := buf.String()
	for _, want := range []string{"#   go run ./tools/url-list x\n", "#   a: 2\n", "# Total: 4\n", "\n/\n/blog/\n/blog/a/\n/docs/v1alpha5/\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("WriteList output lacks %q:\n%s", want, out)
		}
	}
}

func TestCommand(t *testing.T) {
	got := command([]string{"-out", "site/testdata/urls.txt", "-sitemap", "/home/x/scratch/holos/doc/website/build/sitemap.xml", "/home/x/repos/holos", "../stacks"})
	want := "go run ./tools/url-list -out site/testdata/urls.txt -sitemap ../holos/doc/website/build/sitemap.xml ../holos ../stacks"
	if got != want {
		t.Errorf("command:\n got %q\nwant %q", got, want)
	}
}
