// Command capability-pages writes the front matter of each page of the
// foundation, what capabilities and controls stand on. It, holos/capabilities
// and docs/capabilities keep the name the list had before, and "capability"
// in this package means a part of the foundation. It writes
// docs/capabilities/<slug>.md, from the capability data in
// holos/capabilities/. go generate runs it, from the directive in
// holos/generate.go:
//
//	go generate ./...
//
// It reads pages, the front matter of each capability, with
// cue export ./capabilities -e pages in holos/, and writes it above the prose
// of the page, which it keeps as it is. holos.run publishes each page at
// /foundation/<slug>/ under the docsite contract
// (https://github.com/holos-run/holos.run/blob/main/docs/contract.md), which names the keys a capability page
// must have.
//
// A capability with no page is an error, and so is a page with no
// capability: write the page's prose first, with its three sections. The
// pages are committed, and CI fails when go generate changes them.
//
// It finds the repository's root from its working directory, upward, as the
// directory whose go.mod is module go.holos.run/distro, so it runs from the
// root as go run ./cmd/capability-pages and from holos/ under go generate.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

// module is the distro's module path, which marks the repository's root.
const module = "go.holos.run/distro"

// pagesDir is where the capability pages are, from the repository's root.
const pagesDir = "docs/capabilities"

// page is the front matter of one capability page, in the order it is
// written. The docsite contract requires every key but weight, and a list
// may be empty but must be there.
type page struct {
	Type       string    `json:"type" yaml:"type"`
	Title      string    `json:"title" yaml:"title"`
	Group      string    `json:"group" yaml:"group"`
	Weight     int       `json:"weight" yaml:"weight"`
	Outcome    string    `json:"outcome" yaml:"outcome"`
	Planned    bool      `json:"planned" yaml:"planned"`
	Components []string  `json:"components" yaml:"components"`
	Projects   []project `json:"projects" yaml:"projects"`
	Vendors    []vendor  `json:"vendors" yaml:"vendors"`
}

type project struct {
	Name string `json:"name" yaml:"name"`
	URL  string `json:"url" yaml:"url"`
	Note string `json:"note,omitempty" yaml:"note,omitempty"`
}

type vendor struct {
	Name    string `json:"name" yaml:"name"`
	Offer   string `json:"offer" yaml:"offer"`
	Project string `json:"project" yaml:"project"`
	URL     string `json:"url" yaml:"url"`
}

// frontMatterRE matches the YAML front matter at the top of a page.
var frontMatterRE = regexp.MustCompile(`\A---\r?\n(?s:.*?\r?\n)?---\r?\n`)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "capability-pages: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out io.Writer) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := findRoot(wd)
	if err != nil {
		return err
	}
	data, err := exportPages(ctx, root)
	if err != nil {
		return err
	}
	var pages map[string]page
	if err := json.Unmarshal(data, &pages); err != nil {
		return fmt.Errorf("decode cue export of pages: %w", err)
	}
	dir := filepath.Join(root, pagesDir)
	if err := write(dir, pages); err != nil {
		return err
	}
	fmt.Fprintf(out, "capability-pages: wrote the front matter of %d pages in %s\n", len(pages), pagesDir)
	return nil
}

// write writes the front matter of each page in pages into dir/<slug>.md,
// above the prose already there. It refuses a capability with no page and a
// page with no capability, other than the section page, README.md.
func write(dir string, pages map[string]page) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || filepath.Ext(name) != ".md" || name == "README.md" || name == "_index.md" {
			continue
		}
		if _, ok := pages[strings.TrimSuffix(name, ".md")]; !ok {
			return fmt.Errorf("%s/%s: no capability %s in holos/capabilities", pagesDir, name, strings.TrimSuffix(name, ".md"))
		}
	}
	slugs := make([]string, 0, len(pages))
	for s := range pages {
		slugs = append(slugs, s)
	}
	slices.Sort(slugs)
	// Check that every page exists before rewriting any, so a missing page
	// leaves the others as they were.
	for _, s := range slugs {
		if _, err := os.Stat(filepath.Join(dir, s+".md")); err != nil {
			return fmt.Errorf("capability %s has no page: %w", s, err)
		}
	}
	for _, s := range slugs {
		p := filepath.Join(dir, s+".md")
		old, err := os.ReadFile(p)
		if err != nil {
			return fmt.Errorf("capability %s has no page: %w", s, err)
		}
		fm, err := frontMatter(pages[s])
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		body := bytes.TrimLeft(frontMatterRE.ReplaceAll(old, nil), "\r\n")
		var b bytes.Buffer
		b.WriteString("---\n")
		b.Write(fm)
		b.WriteString("---\n\n")
		b.Write(body)
		if bytes.Equal(b.Bytes(), old) {
			continue
		}
		if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// frontMatter is p as YAML, with a comment that says where it comes from.
func frontMatter(p page) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("# Generated from holos/capabilities by go generate ./... (cmd/capability-pages).\n")
	b.WriteString("# Edit the CUE, not this front matter. The prose below is written by hand.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(p); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// findRoot is dir or the nearest directory above it whose go.mod declares
// module.
func findRoot(dir string) (string, error) {
	for d := dir; ; {
		f, err := os.Open(filepath.Join(d, "go.mod"))
		if err == nil {
			s := bufio.NewScanner(f)
			for s.Scan() {
				if strings.TrimSpace(s.Text()) == "module "+module {
					f.Close()
					return d, nil
				}
			}
			f.Close()
		}
		up := filepath.Dir(d)
		if up == d {
			return "", fmt.Errorf("%s is not in a clone of %s: no go.mod above it declares module %s", dir, module, module)
		}
		d = up
	}
}

// exportPages is cue export ./capabilities -e pages in holos/, as JSON. It
// runs the cue holos/tools.sh installs when it is there, else the one on
// PATH.
func exportPages(ctx context.Context, root string) ([]byte, error) {
	cue := filepath.Join(root, ".tools", "bin", "cue")
	if _, err := os.Stat(cue); err != nil {
		cue = "cue"
	}
	cmd := exec.CommandContext(ctx, cue, "export", "./capabilities", "-e", "pages", "--out", "json")
	cmd.Dir = filepath.Join(root, "holos")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		err = fmt.Errorf("cue export ./capabilities -e pages in holos/ (holos/tools.sh cue installs cue): %w", err)
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return data, nil
}
