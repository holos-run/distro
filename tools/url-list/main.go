// Command url-list writes site/testdata/urls.txt, the holos.run URLs that
// the URL check (tools/url-check) proves the site still answers. It collects
// them from three kinds of source:
//
//   - local clones of the repositories that link to holos.run, given as
//     arguments: every text file is scanned for https://holos.run/... (or
//     http, or www.holos.run) and for holos.run/docs... without a scheme;
//   - the old Docusaurus site's sitemap.xml, with -sitemap;
//   - lists of paths, one a line with # comments, with -list, such as
//     site/testdata/urls-blog.txt, or the old site's static/_redirects,
//     whose source paths were URLs that answered.
//
// Each URL is reduced to its path and fragment, the query dropped, and the
// list is sorted and written once per URL, with a header naming the sources
// and the command that wrote it. From the repository root, with the clones
// beside each other:
//
//	go run ./tools/url-list -out site/testdata/urls.txt \
//	  -sitemap ../holos/doc/website/build/sitemap.xml \
//	  -list site/testdata/urls-blog.txt \
//	  -list ../holos/doc/website/static/_redirects \
//	  ../holos ../distro ../stacks
//
// In a git clone only tracked files are scanned, which leaves out build
// output and installed dependencies; a directory that is not a clone is
// walked without .git, build, public, resources, dist and .docusaurus.
// Either way vendor/, node_modules/, a Hugo site's own sources (a directory
// holding hugo.yaml, such as distro's site/), binary files and files over
// 4 MiB are skipped.
package main

import (
	"bufio"
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// skipDirs are directory names never scanned: VCS data, dependencies and
// build output.
var skipDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"vendor":       true,
	"build":        true,
	"public":       true,
	"resources":    true,
	"dist":         true,
	".docusaurus":  true,
}

const maxFileSize = 4 << 20

// urlPattern finds holos.run URLs: with a scheme, any path; without one, only
// holos.run/docs paths, since a bare holos.run is usually prose. The match
// stops at whitespace, quotes, brackets and the like; trimURL takes off
// trailing punctuation.
var urlPattern = regexp.MustCompile(`(?:https?://(?:www\.)?holos\.run(?:[/?#][^\s"'<>` + "`" + `()\[\]{}\\|^]*)?|holos\.run/docs[^\s"'<>` + "`" + `()\[\]{}\\|^]*)`)

// Source is a named set of the paths found in it.
type Source struct {
	Name  string
	Paths map[string]bool
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "url-list:", err)
		os.Exit(1)
	}
}

type listFlag []string

func (l *listFlag) String() string     { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error { *l = append(*l, v); return nil }

func run(args []string, stdout io.Writer) error {
	fset := flag.NewFlagSet("url-list", flag.ContinueOnError)
	out := fset.String("out", "", "file to write (default standard output)")
	var sitemaps, lists listFlag
	fset.Var(&sitemaps, "sitemap", "a sitemap.xml whose <loc> URLs to include (repeatable)")
	fset.Var(&lists, "list", "a file of paths, one a line, # comments (repeatable)")
	if err := fset.Parse(args); err != nil {
		return err
	}

	var sources []Source
	for _, dir := range fset.Args() {
		paths, err := ScanDir(dir)
		if err != nil {
			return err
		}
		sources = append(sources, Source{Name: shortPath(filepath.Clean(dir)), Paths: paths})
	}
	for _, f := range sitemaps {
		paths, err := ReadSitemap(f)
		if err != nil {
			return err
		}
		sources = append(sources, Source{Name: "sitemap " + shortPath(f), Paths: paths})
	}
	for _, f := range lists {
		paths, err := ReadList(f)
		if err != nil {
			return err
		}
		sources = append(sources, Source{Name: "list " + shortPath(f), Paths: paths})
	}
	if len(sources) == 0 {
		return errors.New("no sources: give clone directories, -sitemap or -list")
	}

	var buf bytes.Buffer
	WriteList(&buf, sources, command(args))
	if *out == "" {
		_, err := stdout.Write(buf.Bytes())
		return err
	}
	return os.WriteFile(*out, buf.Bytes(), 0o644)
}

// command renders the invocation with absolute paths made relative, as
// shortPath does.
func command(args []string) string {
	parts := []string{"go run ./tools/url-list"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-out" || a == "-sitemap" || a == "-list":
			if i+1 < len(args) {
				parts = append(parts, a, shortPath(args[i+1]))
				i++
			}
		case strings.HasPrefix(a, "-"):
			parts = append(parts, a)
		default:
			parts = append(parts, shortPath(a))
		}
	}
	return strings.Join(parts, " ")
}

// shortPath keeps a relative path as it is and writes an absolute one as a
// sibling clone, ../<clone>/..., as site/README.md runs the command, so the
// header holds no machine-specific path. A path into an old site's build is
// cut at its clone's doc/website/.
func shortPath(p string) string {
	if !filepath.IsAbs(p) {
		return p
	}
	if i := strings.Index(p, "/doc/website/"); i >= 0 {
		return "../" + filepath.Base(p[:i]) + p[i:]
	}
	return "../" + filepath.Base(p)
}

// WriteList writes the header and the deduplicated, sorted paths.
func WriteList(w io.Writer, sources []Source, cmd string) {
	all := map[string]bool{}
	fmt.Fprintln(w, "# holos.run URLs, as path and fragment, that the site must answer:")
	fmt.Fprintln(w, "# each is served, or redirected by static/_redirects to a page that is,")
	fmt.Fprintln(w, "# and its fragment names an id on that page (tools/url-check). Generated;")
	fmt.Fprintln(w, "# do not edit. Regenerate (site/README.md, URL check) with:")
	fmt.Fprintf(w, "#   %s\n", cmd)
	fmt.Fprintln(w, "# Sources, with the distinct URLs found in each:")
	for _, s := range sources {
		fmt.Fprintf(w, "#   %s: %d\n", s.Name, len(s.Paths))
		for p := range s.Paths {
			all[p] = true
		}
	}
	keys := make([]string, 0, len(all))
	for p := range all {
		keys = append(keys, p)
	}
	slices.Sort(keys)
	fmt.Fprintf(w, "# Total: %d\n", len(keys))
	for _, p := range keys {
		fmt.Fprintln(w, p)
	}
}

// ScanDir returns the normalized holos.run URLs in the text files of dir. In
// a git work tree it reads the tracked files alone, which leaves out build
// output and installed dependencies whatever their names; elsewhere it walks
// the tree, skipping skipDirs. Either way it skips vendor/, node_modules/ and
// a Hugo site's own sources.
func ScanDir(dir string) (map[string]bool, error) {
	files, err := gitFiles(dir)
	if err != nil {
		files, err = walkFiles(dir)
		if err != nil {
			return nil, err
		}
	}
	hugo := map[string]bool{}
	paths := map[string]bool{}
	for _, rel := range files {
		if skipFile(dir, rel, hugo) {
			continue
		}
		p := filepath.Join(dir, rel)
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxFileSize {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 {
			continue // binary
		}
		for _, u := range FindURLs(data) {
			paths[u] = true
		}
	}
	return paths, nil
}

// gitFiles lists the files git tracks in dir, relative to dir.
func gitFiles(dir string) ([]string, error) {
	cmd := exec.Command("git", "-C", dir, "ls-files", "-z")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" {
			files = append(files, filepath.FromSlash(f))
		}
	}
	return files, nil
}

// walkFiles lists the files under dir, relative to dir, leaving out
// skipDirs.
func walkFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files = append(files, rel)
		return nil
	})
	return files, err
}

// skipFile reports whether rel lies under vendor/, node_modules/, .git/ or a
// Hugo site's root, caching the Hugo answer per directory.
func skipFile(dir, rel string, hugo map[string]bool) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for i, part := range parts[:len(parts)-1] {
		if part == "vendor" || part == "node_modules" || part == ".git" {
			return true
		}
		d := filepath.Join(dir, filepath.Join(parts[:i+1]...))
		is, ok := hugo[d]
		if !ok {
			is = isHugoSite(d)
			hugo[d] = is
		}
		if is {
			return true
		}
	}
	return false
}

// isHugoSite reports whether dir is a Hugo site's root, whose pages are the
// new site's own sources rather than links into it.
func isHugoSite(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "hugo.yaml"))
	return err == nil
}

// FindURLs returns the normalized holos.run URLs in data.
func FindURLs(data []byte) []string {
	var out []string
	for _, loc := range urlPattern.FindAllIndex(data, -1) {
		if loc[0] > 0 {
			// Not a subdomain such as go.holos.run, nor an address.
			c := data[loc[0]-1]
			if c == '.' || c == '-' || c == '@' || c == '_' || c == '/' ||
				('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') {
				continue
			}
		}
		if p, ok := Normalize(string(data[loc[0]:loc[1]])); ok {
			out = append(out, p)
		}
	}
	return out
}

// Normalize reduces a holos.run URL to its path and fragment. It reports
// false for one that is not a usable link, such as a template.
func Normalize(raw string) (string, bool) {
	raw = trimURL(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	if strings.ContainsAny(raw, "$*") || strings.Contains(raw, "%s") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	if host != "holos.run" {
		return "", false
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if u.Fragment != "" {
		p += "#" + u.EscapedFragment()
	}
	return p, true
}

// trimURL takes off punctuation that ends a sentence or wraps the URL.
func trimURL(s string) string {
	return strings.TrimRight(s, ".,;:!?'\"*_")
}

// ReadSitemap returns the paths of a sitemap's <loc> URLs.
func ReadSitemap(file string) (map[string]bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var doc struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	paths := map[string]bool{}
	for _, u := range doc.URLs {
		if p, ok := Normalize(strings.TrimSpace(u.Loc)); ok {
			paths[p] = true
		}
	}
	return paths, nil
}

// ReadList returns the paths of a list file: one path a line, blank lines and
// lines starting with # ignored, and anything after " #" a comment. Only a
// line's first field counts, so a _redirects file reads as its sources.
func ReadList(file string) (map[string]bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	paths := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, " #"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.Fields(line)[0]
		if p, ok := Normalize("https://holos.run" + line); ok {
			paths[p] = true
		}
	}
	return paths, sc.Err()
}
