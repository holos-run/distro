// Command site-content writes the Hugo content of the holos.run docs from the
// Markdown the repository already keeps, so the README, AGENTS.md, the
// getting-started guide, the ADRs, the glossary and the release notes publish
// without being copied into site/. hack/site.sh runs it before Hugo, from the
// repository root:
//
//	go run ./tools/site-content --out site/content
//
// The output directory is removed and written again on every run, and git
// ignores it.
//
// The sources are the root README.md, which becomes the Docs landing page,
// the root AGENTS.md, which holds the onboarding ladder, and every .md file
// under docs/. A file under docs/ maps to the same path under docs/ on the
// site, and a README.md to its directory's _index.md. A directory with pages
// but no README.md gets an _index.md with a title made from its name.
//
// The files carry no front matter as a rule, so the tool infers what Hugo
// needs: the title from the leading "# Heading", which it removes since Docsy
// prints the title, and a summary from the first paragraph. A file that has
// YAML front matter keeps it, and a file with docsite: false in it stays off
// the site, as docs/forks.md and docs/temporal.md do.
//
// Relative links are rewritten. A link to a file the site includes becomes a
// link to its page, and a link to anything else in the repository becomes a
// link to it on GitHub, so ../holos/README.md#clusters still works on the
// site. Links in fenced code and in code spans are left alone.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

const defaultGitHub = "https://github.com/holos-run/distro"

// weights orders the Docs sidebar. A page not listed sorts after these, by
// title.
var weights = map[string]int{
	"docs/getting-started.md":     10,
	"AGENTS.md":                   20,
	"docs/capabilities/README.md": 30,
	"docs/adr/README.md":          40,
	"docs/glossary.md":            50,
	"docs/releases":               60,
	"docs/go-module.md":           70,
}

// rootPages are the files outside docs/ the site includes, and where each
// goes under the content directory.
var rootPages = map[string]string{
	"README.md": "docs/_index.md",
	"AGENTS.md": "docs/agents.md",
}

// linkTitles shortens a sidebar entry where the heading is long or says
// little.
var linkTitles = map[string]string{
	"README.md": "Docs",
	"AGENTS.md": "Onboarding ladder (AGENTS.md)",
}

// dirTitles names a generated section page.
var dirTitles = map[string]string{
	"docs/releases": "Releases",
}

var (
	frontMatterRE = regexp.MustCompile(`\A---\r?\n((?s:.*?)\r?\n)?---\r?\n`)
	// leadingH1RE matches the first heading, after any blank lines and HTML
	// comments.
	leadingH1RE = regexp.MustCompile(`\A(?s:\s*(?:<!--.*?-->\s*)*)# +([^\n]+)\n*`)
	// inlineLinkRE matches the target of an inline link or image:
	// ](target) or ](target "title").
	inlineLinkRE = regexp.MustCompile(`\]\(\s*(<[^>]*>|[^)\s]+)(\s+"[^"]*")?\s*\)`)
	// refDefRE matches a link reference definition: [label]: target.
	refDefRE   = regexp.MustCompile(`^(\s{0,3}\[[^\]]+\]:\s*)(\S+)(.*)$`)
	schemeRE   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	mdLinkRE   = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	whitespace = regexp.MustCompile(`\s+`)
	orderedRE  = regexp.MustCompile(`^\d+\. `)
	listItemRE = regexp.MustCompile(`^\s{0,3}(?:[-*+]|\d{1,9}[.)])(?:\s|$)`)
)

type options struct {
	repo   string
	out    string
	github string
	branch string
}

// source is one Markdown file the site includes.
type source struct {
	repoPath string // path from the repository root, slash separated
	outPath  string // path under the content directory
	url      string // the page's URL path on the site, ending in /
	fm       map[string]any
	body     string
	weight   int // a computed sidebar weight, such as a release's; 0 if none
}

func main() {
	var o options
	flag.StringVar(&o.repo, "repo", ".", "path to the repository root")
	flag.StringVar(&o.out, "out", "", "Hugo content directory to write, such as site/content (removed first)")
	flag.StringVar(&o.github, "github", defaultGitHub, "GitHub URL of the repository, for links to files the site does not include")
	flag.StringVar(&o.branch, "branch", "main", "branch the GitHub links name")
	flag.Parse()
	if o.out == "" {
		fmt.Fprintln(os.Stderr, "site-content: --out is required")
		os.Exit(2)
	}
	if err := generate(o); err != nil {
		fmt.Fprintf(os.Stderr, "site-content: %v\n", err)
		os.Exit(1)
	}
}

func generate(o options) error {
	srcs, err := collect(o.repo)
	if err != nil {
		return err
	}
	pages := make(map[string]*source, len(srcs))
	dirs := map[string]string{"docs": "/docs/"}
	for _, s := range srcs {
		pages[s.repoPath] = s
		if path.Base(s.outPath) == "_index.md" && s.repoPath != "README.md" {
			dirs[path.Dir(s.repoPath)] = s.url
		}
	}
	// Directories with pages but no README.md get a generated section page.
	var genDirs []string
	for _, s := range srcs {
		for d := path.Dir(s.repoPath); strings.HasPrefix(d, "docs/"); d = path.Dir(d) {
			if _, ok := dirs[d]; !ok {
				dirs[d] = "/" + d + "/"
				genDirs = append(genDirs, d)
			}
		}
	}
	slices.Sort(genDirs)

	if err := os.RemoveAll(o.out); err != nil {
		return fmt.Errorf("removing %s: %w", o.out, err)
	}
	rel := releaseWeights(srcs)
	for _, s := range srcs {
		s.weight = rel[s.repoPath]
	}
	rw := rewriter{repo: o.repo, github: strings.TrimSuffix(o.github, "/"), branch: o.branch, pages: pages, dirs: dirs}
	for _, s := range srcs {
		if err := writePage(o.out, s, rw); err != nil {
			return err
		}
	}
	for _, d := range genDirs {
		fm := map[string]any{"title": dirTitle(d)}
		if w, ok := weights[d]; ok {
			fm["weight"] = w
		}
		if err := writeDoc(filepath.Join(o.out, filepath.FromSlash(d), "_index.md"), fm, ""); err != nil {
			return err
		}
	}
	return nil
}

// collect reads the root pages and every .md file under docs/, leaving out
// the ones marked docsite: false.
func collect(repo string) ([]*source, error) {
	var srcs []*source
	add := func(repoPath, outPath string) error {
		fm, body, err := readDoc(filepath.Join(repo, filepath.FromSlash(repoPath)))
		if err != nil {
			return fmt.Errorf("%s: %w", repoPath, err)
		}
		if excluded(fm) {
			return nil
		}
		srcs = append(srcs, &source{repoPath: repoPath, outPath: outPath, url: pageURL(outPath), fm: fm, body: body})
		return nil
	}
	for _, p := range []string{"README.md", "AGENTS.md"} {
		if err := add(p, rootPages[p]); err != nil {
			return nil, err
		}
	}
	docs := filepath.Join(repo, "docs")
	err := filepath.WalkDir(docs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, err := filepath.Rel(repo, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		out := rel
		if path.Base(rel) == "README.md" {
			if rel == "docs/README.md" {
				return errors.New("docs/README.md: the root README.md is the Docs landing page; move this file")
			}
			out = path.Join(path.Dir(rel), "_index.md")
		}
		return add(rel, out)
	})
	if err != nil {
		return nil, err
	}
	return srcs, nil
}

func readDoc(p string) (map[string]any, string, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, "", err
	}
	text := string(raw)
	fm := map[string]any{}
	if m := frontMatterRE.FindStringSubmatch(text); m != nil {
		if strings.TrimSpace(m[1]) != "" {
			if err := yaml.Unmarshal([]byte(m[1]), &fm); err != nil {
				return nil, "", fmt.Errorf("parsing front matter: %w", err)
			}
			if fm == nil {
				fm = map[string]any{}
			}
		}
		text = text[len(m[0]):]
	}
	return fm, text, nil
}

// excluded reports whether front matter keeps a file off the site:
// docsite: false, or the string "false".
func excluded(fm map[string]any) bool {
	switch v := fm["docsite"].(type) {
	case bool:
		return !v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "false")
	}
	return false
}

// pageURL is the URL path Hugo gives a content file.
func pageURL(outPath string) string {
	if path.Base(outPath) == "_index.md" {
		return "/" + path.Dir(outPath) + "/"
	}
	return "/" + strings.TrimSuffix(outPath, ".md") + "/"
}

func dirTitle(d string) string {
	if t, ok := dirTitles[d]; ok {
		return t
	}
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(path.Base(d)))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

func writePage(out string, s *source, rw rewriter) error {
	fm := make(map[string]any, len(s.fm)+4)
	for k, v := range s.fm {
		if k != "docsite" {
			fm[k] = v
		}
	}
	body := s.body
	title := ""
	if m := leadingH1RE.FindStringSubmatch(body); m != nil {
		title = strings.TrimSpace(strings.ReplaceAll(m[1], "`", ""))
		body = body[len(m[0]):]
	}
	if t, _ := fm["title"].(string); strings.TrimSpace(t) == "" {
		if title == "" {
			title = strings.TrimSuffix(path.Base(s.repoPath), ".md")
		}
		fm["title"] = title
	}
	if _, ok := fm["linkTitle"]; !ok {
		if lt, ok := linkTitles[s.repoPath]; ok {
			fm["linkTitle"] = lt
		}
	}
	if _, ok := fm["weight"]; !ok {
		if w, ok := weights[s.repoPath]; ok {
			fm["weight"] = w
		} else if s.weight != 0 {
			fm["weight"] = s.weight
		}
	}
	body = rw.rewrite(body, path.Dir(s.repoPath))
	// The summary feeds the meta description, search and llms.txt; Docsy
	// shows front matter description as a lead paragraph, which would repeat
	// the first paragraph of the page.
	if _, ok := fm["description"]; !ok {
		if _, ok := fm["summary"]; !ok {
			if d := inferSummary(body); d != "" {
				fm["summary"] = d
			}
		}
	}
	fm["repo_source"] = s.repoPath
	return writeDoc(filepath.Join(out, filepath.FromSlash(s.outPath)), fm, body)
}

// releaseVersion parses a release notes file name, such as v0.12.1.md, into
// its major, minor and patch numbers. A name that is not a version is all
// zeros.
func releaseVersion(p string) [3]int {
	v := strings.TrimPrefix(strings.TrimSuffix(path.Base(p), ".md"), "v")
	var r [3]int
	for i, f := range strings.SplitN(v, ".", 3) {
		n := 0
		for _, c := range f {
			if c < '0' || c > '9' {
				break
			}
			n = n*10 + int(c-'0')
		}
		r[i] = n
	}
	return r
}

// releaseWeights orders the release notes newest first, comparing versions
// number by number, so v0.2.1 sorts above v0.1.12.
func releaseWeights(srcs []*source) map[string]int {
	var rel []string
	for _, s := range srcs {
		if path.Dir(s.repoPath) == "docs/releases" && path.Base(s.outPath) != "_index.md" {
			rel = append(rel, s.repoPath)
		}
	}
	slices.SortStableFunc(rel, func(a, b string) int {
		va, vb := releaseVersion(a), releaseVersion(b)
		for i := range va {
			if va[i] != vb[i] {
				return vb[i] - va[i] // descending
			}
		}
		return strings.Compare(a, b)
	})
	w := make(map[string]int, len(rel))
	for i, p := range rel {
		w[p] = 1000 + i
	}
	return w
}

func writeDoc(p string, fm map[string]any, body string) error {
	var buf bytes.Buffer
	buf.WriteString("---\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(fm); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	if err := enc.Close(); err != nil {
		return err
	}
	buf.WriteString("---\n\n")
	buf.WriteString(body)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, buf.Bytes(), 0o644)
}

// inferSummary returns the first paragraph of prose, as plain text.
func inferSummary(body string) string {
	var para []string
	inCode, inComment := false, false
	for line := range strings.SplitSeq(body, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~"):
			inCode = !inCode
			continue
		case inCode:
			continue
		case inComment:
			inComment = !strings.Contains(t, "-->")
			continue
		case strings.HasPrefix(t, "<!--"):
			inComment = !strings.Contains(t, "-->")
			continue
		}
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "|") ||
			strings.HasPrefix(t, ">") || strings.HasPrefix(t, "<") ||
			strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") ||
			strings.HasPrefix(t, ": ") || orderedRE.MatchString(t) {
			if len(para) > 0 {
				break
			}
			continue
		}
		para = append(para, t)
	}
	s := strings.Join(para, " ")
	s = mdLinkRE.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("`", "", "**", "", "__", "").Replace(s)
	return whitespace.ReplaceAllString(strings.TrimSpace(s), " ")
}

// rawBase is the raw.githubusercontent.com URL of the repository, for
// images, or the GitHub URL with /raw when it is not on github.com.
func (rw rewriter) rawBase() string {
	if repo, ok := strings.CutPrefix(rw.github, "https://github.com/"); ok {
		return "https://raw.githubusercontent.com/" + repo
	}
	return rw.github + "/raw"
}

// rewriter rewrites the relative links of a page.
type rewriter struct {
	repo   string
	github string
	branch string
	pages  map[string]*source // by path from the repository root
	dirs   map[string]string  // directory path to section URL
}

// rewrite rewrites the relative link targets in body, a page whose source is
// in the repository directory dir. Fenced code and code spans are left as
// they are.
func (rw rewriter) rewrite(body, dir string) string {
	lines := strings.SplitAfter(body, "\n")
	var fenceChar byte
	var fenceLen int
	prevBlank := true // the start of the body counts as a blank line
	inList := false   // since a list item, with no unindented text after it
	inIndented := false
	for i, line := range lines {
		text := strings.TrimRight(line, "\r\n")
		blank := strings.TrimSpace(text) == ""
		indent := indentWidth(text)
		t := strings.TrimLeft(text, " ")
		if fenceChar != 0 {
			if indent < 4 {
				if n := runOf(t, fenceChar); n >= fenceLen && strings.TrimSpace(t[n:]) == "" {
					fenceChar = 0
				}
			}
			prevBlank = false
			continue
		}
		if indent < 4 {
			if n := runOf(t, '`'); n >= 3 && !strings.Contains(t[n:], "`") {
				fenceChar, fenceLen = '`', n
				prevBlank, inIndented = false, false
				continue
			}
			if n := runOf(t, '~'); n >= 3 {
				fenceChar, fenceLen = '~', n
				prevBlank, inIndented = false, false
				continue
			}
		}
		// An indented code block: lines indented four spaces or a tab after
		// a blank line, outside a list, where indentation continues an item.
		switch {
		case blank:
			prevBlank = true
			continue
		case indent >= 4 && !inList && (prevBlank || inIndented):
			inIndented = true
			prevBlank = false
			continue
		}
		inIndented = false
		prevBlank = false
		if listItemRE.MatchString(text) {
			inList = true
		} else if indent == 0 {
			inList = false
		}
		if m := refDefRE.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil {
			lines[i] = m[1] + rw.target(m[2], dir, false) + m[3] + line[len(strings.TrimRight(line, "\r\n")):]
			continue
		}
		lines[i] = rw.rewriteLine(line, dir)
	}
	return strings.Join(lines, "")
}

// indentWidth is the width of a line's leading whitespace, a tab counting
// as four.
func indentWidth(s string) int {
	w := 0
	for _, c := range s {
		switch c {
		case ' ':
			w++
		case '\t':
			w += 4 - w%4
		default:
			return w
		}
	}
	return w
}

// runOf is the length of the run of c at the start of s.
func runOf(s string, c byte) int {
	n := 0
	for n < len(s) && s[n] == c {
		n++
	}
	return n
}

// rewriteLine rewrites inline links outside code spans.
func (rw rewriter) rewriteLine(line, dir string) string {
	var b strings.Builder
	for i, part := range splitCodeSpans(line) {
		if i%2 == 1 {
			b.WriteString(part)
			continue
		}
		last := 0
		for _, idx := range inlineLinkRE.FindAllStringSubmatchIndex(part, -1) {
			b.WriteString(part[last:idx[0]])
			last = idx[1]
			m := part[idx[0]:idx[1]]
			sm := inlineLinkRE.FindStringSubmatch(m)
			target := sm[1]
			bracketed := strings.HasPrefix(target, "<")
			if bracketed {
				target = strings.Trim(target, "<>")
			}
			nt := rw.target(target, dir, isImage(part, idx[0]))
			if nt == target {
				b.WriteString(m)
				continue
			}
			b.WriteString("](" + nt + sm[2] + ")")
		}
		b.WriteString(part[last:])
	}
	return b.String()
}

// isImage reports whether the link whose "](" starts at close in s is an
// image, ![alt](target): it finds the matching "[" and looks for a "!"
// before it.
func isImage(s string, close int) bool {
	depth := 0
	for i := close - 1; i >= 0; i-- {
		switch s[i] {
		case ']':
			depth++
		case '[':
			if depth == 0 {
				return i > 0 && s[i-1] == '!'
			}
			depth--
		}
	}
	return false
}

// splitCodeSpans splits a line into alternating text and code spans, text
// first. A backtick run with no closing run of the same length is text.
func splitCodeSpans(line string) []string {
	var parts []string
	start := 0
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		n := 0
		for i+n < len(line) && line[i+n] == '`' {
			n++
		}
		delim := line[i : i+n]
		end := -1
		for j := i + n; j < len(line); {
			k := strings.Index(line[j:], delim)
			if k < 0 {
				break
			}
			k += j
			if (k+n >= len(line) || line[k+n] != '`') && (k == 0 || line[k-1] != '`') {
				end = k
				break
			}
			j = k + 1
			for j < len(line) && line[j] == '`' {
				j++
			}
		}
		if end < 0 {
			i += n
			continue
		}
		parts = append(parts, line[start:i], line[i:end+n])
		start = end + n
		i = start
	}
	return append(parts, line[start:])
}

// target rewrites one link target. Absolute URLs, fragments and site paths
// are kept. An image that is not a page goes to the file's raw content,
// since a GitHub blob URL serves an HTML page.
func (rw rewriter) target(t, dir string, image bool) string {
	if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "/") || schemeRE.MatchString(t) {
		return t
	}
	p, frag := t, ""
	if i := strings.IndexAny(t, "#?"); i >= 0 {
		p, frag = t[:i], t[i:]
	}
	clean := path.Clean(path.Join(dir, p))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return t // outside the repository
	}
	if s, ok := rw.pages[clean]; ok {
		return s.url + frag
	}
	if u, ok := rw.dirs[clean]; ok {
		return u + frag
	}
	if image && clean != "." {
		return fmt.Sprintf("%s/%s/%s%s", rw.rawBase(), rw.branch, clean, frag)
	}
	kind := "blob"
	if fi, err := os.Stat(filepath.Join(rw.repo, filepath.FromSlash(clean))); err == nil && fi.IsDir() {
		kind = "tree"
	}
	if clean == "." {
		return rw.github + frag
	}
	return fmt.Sprintf("%s/%s/%s/%s%s", rw.github, kind, rw.branch, clean, frag)
}
