// Package urlcheck proves that every known holos.run URL still answers on the
// built site. Its test, TestURLs, serves site/public as Cloudflare Pages
// would, with static/_redirects applied, and requests each URL in
// site/testdata/urls.txt (written by tools/url-list). A URL passes when it
// answers 200, or redirects, in at most three hops, to a page that does, or
// redirects off the site; and, when it has a fragment, when the final page
// holds an element with that id (or an <a name>). URLs in
// site/testdata/dead-urls.txt are known to be dead and are skipped, and one
// that starts to pass fails the test until it is taken off that list.
//
// The site build must come first; from the repository root:
//
//	hack/site.sh build
//	URL_CHECK_REQUIRE_SITE=1 go test ./tools/url-check/
//
// Without site/public the test is skipped, unless URL_CHECK_REQUIRE_SITE is
// set, as the site workflow sets it.
//
// # The subset of Cloudflare Pages it implements
//
// From developers.cloudflare.com/pages/configuration/redirects/ and
// serving-pages/, as read on 2026-12-04:
//
//   - _redirects holds one rule a line, "<source> <destination> [status]",
//     with # comments. The status is 301, 302, 303, 307 or 308 for a
//     redirect, 302 when left out, or 200 to serve the destination's file
//     at the source's URL. At most 2,000 static and 100 dynamic rules, and
//     1,000 characters a line.
//   - The first rule whose source matches applies, and redirects are
//     followed whether or not a file exists at the source. The source is a
//     path; it matches the request's path exactly, without its query
//     string and without adding or removing a trailing slash.
//   - A source may hold one splat, *, which matches a run of one or more
//     characters, and placeholders, :name, which match one path segment.
//     Cloudflare does not say whether a splat matches the empty run, so the
//     check never lets one: /a/* does not match /a/, which needs a static
//     rule of its own. The destination uses them as :splat and
//     :name, and may carry a fragment, which the browser keeps.
//   - With no rule matched, a request is served from the files: /a/b/
//     serves a/b/index.html; /a/b serves the file a/b, else a/b.html, else
//     redirects to /a/b/ when a/b/index.html exists; /a/index.html redirects
//     to /a/ and /a.html to /a. These Pages redirects are 308, which
//     Cloudflare does not document either. Anything else is 404, with the
//     nearest 404.html.
//
// The test also fails on a _redirects file Cloudflare would refuse, on a
// static rule below a dynamic one (Cloudflare asks for static rules first),
// on a static rule an earlier rule hides, and on any redirect whose source
// matches a page or file in public/, which the rule would hide.
package urlcheck

import (
	"bufio"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// Limits Cloudflare Pages sets on a _redirects file.
const (
	MaxStatic  = 2000
	MaxDynamic = 100
	MaxLine    = 1000
)

// Rule is one line of _redirects.
type Rule struct {
	Line   int
	From   string
	To     string
	Status int
	re     *regexp.Regexp
	names  []string
}

// Dynamic reports whether the rule's source holds a splat or a placeholder.
func (r Rule) Dynamic() bool { return r.re != nil }

var placeholder = regexp.MustCompile(`:[A-Za-z]\w*`)

// ParseRedirects reads a _redirects file, refusing what Cloudflare would.
func ParseRedirects(r io.Reader) ([]Rule, error) {
	var rules []Rule
	var static, dynamic int
	sc := bufio.NewScanner(r)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		if len(line) > MaxLine {
			return nil, fmt.Errorf("line %d: longer than %d characters", n, MaxLine)
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || len(f) > 3 {
			return nil, fmt.Errorf("line %d: want <source> <destination> [status], got %q", n, line)
		}
		rule := Rule{Line: n, From: f[0], To: f[1], Status: 302}
		if len(f) == 3 {
			s, err := strconv.Atoi(f[2])
			if err != nil {
				return nil, fmt.Errorf("line %d: status %q", n, f[2])
			}
			rule.Status = s
		}
		switch rule.Status {
		case 200, 301, 302, 303, 307, 308:
		default:
			return nil, fmt.Errorf("line %d: status %d is not supported", n, rule.Status)
		}
		if !strings.HasPrefix(rule.From, "/") {
			return nil, fmt.Errorf("line %d: source %q is not a path", n, rule.From)
		}
		if strings.ContainsAny(rule.From, "?#") {
			return nil, fmt.Errorf("line %d: source %q has a query or fragment, which never match", n, rule.From)
		}
		if rule.Status == 200 && !strings.HasPrefix(rule.To, "/") {
			return nil, fmt.Errorf("line %d: a 200 rule proxies only to a path on the site", n)
		}
		if err := rule.compile(); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if rule.Dynamic() {
			dynamic++
		} else {
			static++
		}
		rules = append(rules, rule)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if static > MaxStatic {
		return nil, fmt.Errorf("%d static rules, more than %d", static, MaxStatic)
	}
	if dynamic > MaxDynamic {
		return nil, fmt.Errorf("%d dynamic rules, more than %d", dynamic, MaxDynamic)
	}
	return rules, nil
}

func (r *Rule) compile() error {
	if strings.Count(r.From, "*") > 1 {
		return fmt.Errorf("source %q has more than one splat", r.From)
	}
	if !strings.Contains(r.From, "*") && !placeholder.MatchString(r.From) {
		return nil
	}
	var b strings.Builder
	b.WriteString("^")
	seen := map[string]bool{}
	rest := r.From
	for rest != "" {
		switch {
		case rest[0] == '*':
			b.WriteString("(.+)")
			r.names = append(r.names, "splat")
			rest = rest[1:]
		case placeholder.MatchString(rest) && placeholder.FindStringIndex(rest)[0] == 0:
			name := placeholder.FindString(rest)
			if seen[name] {
				return fmt.Errorf("placeholder %s used twice", name)
			}
			seen[name] = true
			b.WriteString("([^/]+)")
			r.names = append(r.names, name[1:])
			rest = rest[len(name):]
		default:
			b.WriteString(regexp.QuoteMeta(rest[:1]))
			rest = rest[1:]
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return err
	}
	r.re = re
	return nil
}

// Match reports whether the rule applies to path, a request's path without
// its query, and returns the destination with its splat and placeholders
// filled in.
func (r Rule) Match(path string) (string, bool) {
	if r.re == nil {
		return r.To, path == r.From
	}
	m := r.re.FindStringSubmatch(path)
	if m == nil {
		return "", false
	}
	to := r.To
	// Longest names first, so :splat is not taken for a :s placeholder.
	type kv struct{ k, v string }
	var subs []kv
	for i, name := range r.names {
		subs = append(subs, kv{":" + name, m[i+1]})
	}
	for i := range subs {
		for j := i + 1; j < len(subs); j++ {
			if len(subs[j].k) > len(subs[i].k) {
				subs[i], subs[j] = subs[j], subs[i]
			}
		}
	}
	for _, s := range subs {
		to = strings.ReplaceAll(to, s.k, s.v)
	}
	return to, true
}

// FirstMatch returns the first rule that applies to path.
func FirstMatch(rules []Rule, path string) (Rule, string, bool) {
	for _, r := range rules {
		if to, ok := r.Match(path); ok {
			return r, to, true
		}
	}
	return Rule{}, "", false
}
