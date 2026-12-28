package main

import (
	"bytes"
	"io"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// pathMap maps a path in the temporary module back to its source: a site's
// file to its path under the site's cue/, and any other to its path in the
// checkout's holos/. cue and holos name a file by its absolute path or by its
// path from the module's root, the directory they run in, with or without a
// leading ./. A file of a module that the site pins loses the path of CUE's cache,
// so its path starts with the module's.
type pathMap struct {
	abs  []string        // old, new pairs for absolute paths, longest first
	site map[string]bool // the site's files, relative to the module's root
	dir  string          // the site's cue/
}

func newPathMap(mod, holos string, s *site) *pathMap {
	m := &pathMap{site: map[string]bool{}, dir: s.dir}
	roots := []string{mod}
	if r, err := filepath.EvalSymlinks(mod); err == nil && r != mod {
		roots = append(roots, r)
	}
	type pair struct{ old, new string }
	var pairs []pair
	for _, root := range roots {
		for _, f := range s.added() {
			pairs = append(pairs, pair{filepath.Join(root, filepath.FromSlash(f)), filepath.Join(s.dir, filepath.FromSlash(f))})
		}
		extract := filepath.Join(filepath.Dir(root), cacheDir, "mod", "extract") + string(filepath.Separator)
		pairs = append(pairs, pair{root, holos}, pair{extract, ""})
	}
	for _, f := range s.added() {
		m.site[f] = true
	}
	sort.SliceStable(pairs, func(i, j int) bool { return len(pairs[i].old) > len(pairs[j].old) })
	pairs = append(pairs, pair{filepath.Join("..", cacheDir, "mod", "extract") + string(filepath.Separator), ""})
	for _, p := range pairs {
		m.abs = append(m.abs, p.old, p.new)
	}
	return m
}

// relPath is a path from the module's root, as cue prints one: at the start
// of a line or after a space, a quote or an open parenthesis, ending in .cue,
// .yaml, .yml or .json, and followed by a colon, a space, a closing quote or
// the end of the line.
var relPath = regexp.MustCompile(`(^|[\s"'(])((?:\./)?[A-Za-z0-9_.@/-]+\.(?:cue|ya?ml|json))\b`)

// rewrite is line with each path in the temporary module mapped back.
func (m *pathMap) rewrite(line string) string {
	line = strings.NewReplacer(m.abs...).Replace(line)
	return relPath.ReplaceAllStringFunc(line, func(s string) string {
		sub := relPath.FindStringSubmatch(s)
		rel := strings.TrimPrefix(sub[2], "./")
		if !m.site[rel] {
			return s
		}
		return sub[1] + filepath.Join(m.dir, filepath.FromSlash(rel))
	})
}

// writer is a writer to w that rewrites each line written to it. Its Flush
// writes a last line with no newline.
func (m *pathMap) writer(w io.Writer) *lineWriter {
	return &lineWriter{w: w, rewrite: m.rewrite}
}

type lineWriter struct {
	w       io.Writer
	rewrite func(string) string
	buf     []byte
}

// Write takes all of p into its buffer, so it reports len(p) written, with
// the error of writing a whole line to w, if there is one.
func (l *lineWriter) Write(p []byte) (int, error) {
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := l.buf[:i]
		l.buf = l.buf[i+1:]
		if _, err := io.WriteString(l.w, l.rewrite(string(line))+"\n"); err != nil {
			return len(p), err
		}
	}
}

func (l *lineWriter) Flush() error {
	if len(l.buf) == 0 {
		return nil
	}
	_, err := io.WriteString(l.w, l.rewrite(string(l.buf)))
	l.buf = nil
	return err
}
