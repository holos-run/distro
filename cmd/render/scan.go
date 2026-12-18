package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.holos.run/distro/internal/examplevalue"
)

// The example check finds a public example value that a site left in place.
// It depends on the module's defaults for a site's values being example
// values, such as *"192.0.2.10" | string, so a site that leaves one out
// renders the example, which no real site uses. A default that is not an
// example value is not found.

// The example values themselves, RFC 5737 and RFC 3849 addresses, RFC 2606
// names and example UUIDs, are internal/examplevalue's, which cmd/promote reads too.

// topKind is a YAML document's top-level kind, at the start of a line.
var topKind = regexp.MustCompile(`^kind:\s*['"]?([A-Za-z0-9]+)['"]?\s*(?:#.*)?$`)

// finding is an example value in a file of a render.
type finding struct {
	file  string
	line  int
	value string
}

func (f finding) String() string {
	return fmt.Sprintf("%s:%d: %s is an example value", f.file, f.line, f.value)
}

// examples is each example value in line, IPv4 addresses, then IPv6
// addresses, then names.
func examples(line string) []string { return examplevalue.Values(line) }

// scanFile is each example value in the file at path, named by name. A YAML
// document whose top-level kind is CustomResourceDefinition is not read: its
// schema's descriptions are upstream's, which name example.com, and no site
// value reaches them.
func scanFile(path, name string) ([]finding, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(bytes.TrimSuffix(data, []byte("\n"))), "\n")
	var out []finding
	for start := 0; start < len(lines); {
		end := start + 1
		for end < len(lines) && !isSeparator(lines[end]) {
			end++
		}
		if !isCRD(lines[start:end]) {
			for i := start; i < end; i++ {
				for _, v := range examples(lines[i]) {
					out = append(out, finding{file: name, line: i + 1, value: v})
				}
			}
		}
		start = end
	}
	return out, nil
}

// isSeparator is whether line starts a YAML document: --- alone, or before
// a comment or content.
func isSeparator(line string) bool {
	return line == "---" || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "---\t")
}

// isCRD is whether the document of lines, its separator first if it has one,
// has the top-level kind CustomResourceDefinition.
func isCRD(lines []string) bool {
	for _, l := range lines {
		if m := topKind.FindStringSubmatch(strings.TrimRight(l, "\r")); m != nil {
			return m[1] == "CustomResourceDefinition"
		}
	}
	return false
}

// scanTree is each example value in the files under tree, each named by its
// path.
func scanTree(tree string) ([]finding, error) {
	var out []finding
	err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, err := scanFile(path, path)
		out = append(out, f...)
		return err
	})
	return out, err
}
