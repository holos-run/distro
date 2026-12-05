package urlcheck

import (
	"bufio"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// MaxHops is how many redirects a URL may take to reach its page.
const MaxHops = 3

// Result is the outcome of checking one URL.
type Result struct {
	URL   string
	Chain []string // each hop, as "<status> <location>"
	Err   error    // nil when the URL passes
}

// Check requests u, a path with an optional fragment, and follows its
// redirects. It passes when the chain ends in a 200 within MaxHops, or in a
// redirect off holos.run, and when the fragment, if any, names an anchor in
// the final page. A redirect's own fragment replaces the request's, as a
// browser does.
func (s *Site) Check(u string) Result {
	res := Result{URL: u}
	cur, frag, _ := strings.Cut(u, "#")
	for hop := 0; ; hop++ {
		r := s.Get(cur)
		if r.Location == "" {
			if r.Status != http.StatusOK {
				res.Err = fmt.Errorf("%s answers %d", cur, r.Status)
				return res
			}
			if frag != "" {
				res.Err = checkFragment(cur, r.File, frag)
			}
			return res
		}
		res.Chain = append(res.Chain, fmt.Sprintf("%d %s", r.Status, r.Location))
		if hop+1 > MaxHops {
			res.Err = fmt.Errorf("more than %d redirects", MaxHops)
			return res
		}
		loc, err := url.Parse(r.Location)
		if err != nil {
			res.Err = fmt.Errorf("redirect to %q: %w", r.Location, err)
			return res
		}
		if loc.Host != "" {
			host := strings.TrimPrefix(strings.ToLower(loc.Hostname()), "www.")
			if host != "holos.run" {
				return res // off the site: the redirect alone passes
			}
		}
		if loc.Fragment != "" {
			frag = loc.EscapedFragment()
		}
		cur = loc.EscapedPath()
		if cur == "" {
			cur = "/"
		}
		if loc.RawQuery != "" {
			cur += "?" + loc.RawQuery
		}
	}
}

func checkFragment(cur, file, frag string) error {
	if !strings.HasSuffix(file, ".html") {
		return fmt.Errorf("%s is not an HTML page, so #%s names nothing", cur, frag)
	}
	doc, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	id, err := url.PathUnescape(frag)
	if err != nil {
		id = frag
	}
	if !Anchors(doc)[id] {
		return fmt.Errorf("%s has no element with id %q", cur, id)
	}
	return nil
}

// Entry is one line of a URL list.
type Entry struct {
	Line    int
	URL     string
	Comment string
}

// ReadList reads a list of URLs, one a line, with blank lines and lines
// starting with # ignored, and anything after " # " the entry's comment.
func ReadList(file string) ([]Entry, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Entry
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		n++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, comment, _ := strings.Cut(line, " #")
		out = append(out, Entry{Line: n, URL: strings.TrimSpace(u), Comment: strings.TrimSpace(comment)})
	}
	return out, sc.Err()
}

// LoadSite reads root/_redirects and returns the site.
func LoadSite(root string) (*Site, error) {
	f, err := os.Open(filepath.Join(root, "_redirects"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	rules, err := ParseRedirects(f)
	if err != nil {
		return nil, fmt.Errorf("_redirects: %w", err)
	}
	return &Site{Root: root, Rules: rules}, nil
}

// Lint reports the rules that cannot do what they say, or that Cloudflare
// asks to be written otherwise: a static rule below a dynamic one, a static
// rule that an earlier rule already matches, and a redirect, static or
// dynamic, whose source matches a URL the site serves from a file, which the
// rule would hide, since Pages follows redirects before it looks for a file.
func (s *Site) Lint() []error {
	var errs []error
	dynamic := 0
	for i, r := range s.Rules {
		if r.Dynamic() {
			if dynamic == 0 {
				dynamic = r.Line
			}
			continue
		}
		if dynamic != 0 {
			errs = append(errs, fmt.Errorf("_redirects line %d: static rule %s comes after the dynamic rule on line %d; put static rules first", r.Line, r.From, dynamic))
		}
		if prev, _, ok := FirstMatch(s.Rules[:i], r.From); ok {
			errs = append(errs, fmt.Errorf("_redirects line %d: %s is already matched by line %d", r.Line, r.From, prev.Line))
		}
	}
	served, err := s.Served()
	if err != nil {
		return append(errs, err)
	}
	// One error a rule, naming the first URL it hides and how many more.
	hidden := map[int][]string{}
	var lines []int
	byLine := map[int]Rule{}
	for _, p := range served {
		if r, _, ok := FirstMatch(s.Rules, p); ok && r.Status != 200 {
			if hidden[r.Line] == nil {
				lines = append(lines, r.Line)
				byLine[r.Line] = r
			}
			hidden[r.Line] = append(hidden[r.Line], p)
		}
	}
	slices.Sort(lines)
	for _, n := range lines {
		h, r := hidden[n], byLine[n]
		more := ""
		if len(h) > 1 {
			more = fmt.Sprintf(" and %d more", len(h)-1)
		}
		errs = append(errs, fmt.Errorf("_redirects line %d: %s hides %s%s, which the site serves", n, r.From, h[0], more))
	}
	return errs
}

// Served lists the URL paths the site's files answer at: /a/ for
// a/index.html, /a for a.html, and the file's own path for anything else.
func (s *Site) Served() ([]string, error) {
	var out []string
	err := filepath.WalkDir(s.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(s.Root, p)
		if err != nil {
			return err
		}
		u := "/" + filepath.ToSlash(rel)
		switch {
		case u == "/_redirects" || u == "/_headers":
			return nil
		case path.Base(u) == "index.html":
			u = strings.TrimSuffix(u, "index.html")
		case strings.HasSuffix(u, ".html"):
			u = strings.TrimSuffix(u, ".html")
		}
		out = append(out, (&url.URL{Path: u}).EscapedPath())
		return nil
	})
	return out, err
}
