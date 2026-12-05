package urlcheck

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Site serves a built site's directory as Cloudflare Pages would, with its
// _redirects rules applied (the package comment lists the subset).
type Site struct {
	Root  string
	Rules []Rule
}

// Response is what the site answers to one request.
type Response struct {
	Status   int
	Location string // for a redirect
	File     string // the file served, for 200 and 404
}

// Get answers a request for target, a path with an optional query, which is
// ignored.
func (s *Site) Get(target string) Response {
	u, err := url.Parse(target)
	if err != nil {
		return Response{Status: http.StatusBadRequest}
	}
	p := u.Path
	if p == "" {
		p = "/"
	}
	if rule, to, ok := FirstMatch(s.Rules, u.EscapedPath()); ok {
		if rule.Status != 200 {
			return Response{Status: rule.Status, Location: to}
		}
		// A 200 rule serves the destination's file; its rules do not
		// apply again.
		tu, err := url.Parse(to)
		if err != nil {
			return Response{Status: http.StatusInternalServerError}
		}
		p = tu.Path
	}
	return s.serveFile(p)
}

// ServeHTTP lets the site be served for a look in a browser.
func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	res := s.Get(r.URL.RequestURI())
	if res.Location != "" {
		http.Redirect(w, r, res.Location, res.Status)
		return
	}
	if res.File == "" {
		http.Error(w, http.StatusText(res.Status), res.Status)
		return
	}
	w.WriteHeader(res.Status)
	data, _ := os.ReadFile(res.File)
	w.Write(data)
}

func (s *Site) file(p string) (string, bool) {
	f := filepath.Join(s.Root, filepath.FromSlash(path.Clean("/"+p)))
	info, err := os.Stat(f)
	return f, err == nil && info.Mode().IsRegular()
}

// serveFile applies Pages' handling of HTML paths.
func (s *Site) serveFile(p string) Response {
	if strings.HasSuffix(p, "/index.html") {
		if _, ok := s.file(p); ok {
			return Response{Status: http.StatusPermanentRedirect, Location: strings.TrimSuffix(p, "index.html")}
		}
	} else if strings.HasSuffix(p, ".html") {
		if _, ok := s.file(p); ok {
			return Response{Status: http.StatusPermanentRedirect, Location: strings.TrimSuffix(p, ".html")}
		}
	}
	if strings.HasSuffix(p, "/") {
		if f, ok := s.file(p + "index.html"); ok {
			return Response{Status: http.StatusOK, File: f}
		}
		if p != "/" {
			if _, ok := s.file(strings.TrimSuffix(p, "/") + ".html"); ok {
				return Response{Status: http.StatusPermanentRedirect, Location: strings.TrimSuffix(p, "/")}
			}
		}
		return s.notFound(p)
	}
	if f, ok := s.file(p); ok {
		return Response{Status: http.StatusOK, File: f}
	}
	if f, ok := s.file(p + ".html"); ok {
		return Response{Status: http.StatusOK, File: f}
	}
	if _, ok := s.file(p + "/index.html"); ok {
		return Response{Status: http.StatusPermanentRedirect, Location: p + "/"}
	}
	return s.notFound(p)
}

// notFound serves the nearest 404.html with status 404.
func (s *Site) notFound(p string) Response {
	dir := path.Dir(p)
	if strings.HasSuffix(p, "/") {
		dir = path.Clean(p)
	}
	for {
		if f, ok := s.file(path.Join(dir, "404.html")); ok {
			return Response{Status: http.StatusNotFound, File: f}
		}
		if dir == "/" || dir == "." {
			return Response{Status: http.StatusNotFound}
		}
		dir = path.Dir(dir)
	}
}

// The attributes a fragment can name, quoted or as Hugo's minifier leaves
// them unquoted.
var (
	idAttr   = regexp.MustCompile(`(?i)\sid=(?:"([^"]*)"|'([^']*)'|([^\s"'<>=` + "`" + `]+))`)
	aTag     = regexp.MustCompile(`(?is)<a\s[^>]*>`)
	nameAttr = regexp.MustCompile(`(?i)\sname=(?:"([^"]*)"|'([^']*)'|([^\s"'<>=` + "`" + `]+))`)
)

// Anchors returns the fragment targets in an HTML document: the id of any
// element and the name of an <a>.
func Anchors(doc []byte) map[string]bool {
	ids := map[string]bool{}
	add := func(m [][]byte) {
		for _, g := range m[1:] {
			if g != nil {
				ids[html.UnescapeString(string(g))] = true
				return
			}
		}
	}
	for _, m := range idAttr.FindAllSubmatch(doc, -1) {
		add(m)
	}
	for _, tag := range aTag.FindAll(doc, -1) {
		if m := nameAttr.FindSubmatch(tag); m != nil {
			add(m)
		}
	}
	return ids
}
