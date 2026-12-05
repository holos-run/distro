package urlcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The built site and the lists, from this package's directory.
var (
	publicDir = filepath.Join("..", "..", "site", "public")
	urlsFile  = filepath.Join("..", "..", "site", "testdata", "urls.txt")
	deadFile  = filepath.Join("..", "..", "site", "testdata", "dead-urls.txt")
)

// TestURLs checks every URL of site/testdata/urls.txt against the built
// site, as the package comment says.
func TestURLs(t *testing.T) {
	if _, err := os.Stat(filepath.Join(publicDir, "index.html")); err != nil {
		if os.Getenv("URL_CHECK_REQUIRE_SITE") != "" {
			t.Fatalf("no built site in site/public: run hack/site.sh build first")
		}
		t.Skip("no built site in site/public; run hack/site.sh build, or set URL_CHECK_REQUIRE_SITE to fail here")
	}
	site, err := LoadSite(publicDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range site.Lint() {
		t.Error(err)
	}

	urls, err := ReadList(urlsFile)
	if err != nil {
		t.Fatal(err)
	}
	dead, err := ReadList(deadFile)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, e := range urls {
		listed[e.URL] = true
	}
	isDead := map[string]bool{}
	for _, e := range dead {
		switch {
		case e.Comment == "":
			t.Errorf("dead-urls.txt line %d: %s has no \" # decision\"", e.Line, e.URL)
		case !listed[e.URL]:
			t.Errorf("dead-urls.txt line %d: %s is not in urls.txt; take it off dead-urls.txt", e.Line, e.URL)
		}
		isDead[e.URL] = true
	}

	var passed, skipped int
	for _, e := range urls {
		r := site.Check(e.URL)
		chain := ""
		if len(r.Chain) > 0 {
			chain = " (via " + strings.Join(r.Chain, ", ") + ")"
		}
		switch {
		case isDead[e.URL] && r.Err == nil:
			t.Errorf("%s now resolves%s; take it off site/testdata/dead-urls.txt", e.URL, chain)
		case isDead[e.URL]:
			skipped++
		case r.Err != nil:
			t.Errorf("%s: %v%s", e.URL, r.Err, chain)
		default:
			passed++
		}
	}
	t.Logf("%d URLs: %d pass, %d known dead, %d rules in _redirects", len(urls), passed, skipped, len(site.Rules))
}
