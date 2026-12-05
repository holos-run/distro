package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// writeRepo makes a repository tree from a map of path to content.
func writeRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for p, c := range files {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// readPage reads a generated page and splits its front matter from its body.
func readPage(t *testing.T, out, p string) (map[string]any, string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(p)))
	if err != nil {
		t.Fatal(err)
	}
	m := frontMatterRE.FindStringSubmatch(string(b))
	if m == nil {
		t.Fatalf("%s: no front matter:\n%s", p, b)
	}
	fm := map[string]any{}
	if err := yaml.Unmarshal([]byte(m[1]), &fm); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return fm, string(b)[len(m[0]):]
}

func fixture() map[string]string {
	return map[string]string{
		"README.md": "# Holos Base Distribution\n\nThe distro. See [`AGENTS.md`](AGENTS.md), the\n[guide](docs/getting-started.md#rung-1-look), the [forks](docs/forks.md),\n[releases](docs/releases/) and [the brand](holos/brand.cue).\n",
		"AGENTS.md": "# AGENTS.md\n\nFor an agent. The [guide](docs/getting-started.md).\n",
		"docs/getting-started.md": "<!-- a comment -->\n# Getting started\n\n" +
			"Climb in three rungs; [`AGENTS.md`](../AGENTS.md) says what each takes,\nand [`holos/`](../holos/) holds the platform.\n\n" +
			"## Rung 1: look\n\n" +
			"```sh\n# [not a link](../AGENTS.md)\n```\n\n" +
			"Code span: `[x](../AGENTS.md)` and a [glossary](glossary.md \"Words\").\n\n" +
			"[ref]: ../holos/README.md#clusters\n" +
			"An [external](https://example.com/a.md) link, a [fragment](#rung-1-look) and a [site path](/docs/).\n",
		"docs/glossary.md":               "---\ntitle: Words\ndescription: Given by hand.\n---\n\n# Glossary\n\nTerms.\n",
		"docs/forks.md":                  "---\ndocsite: false\n---\n\n# Forks\n\nMaintainers only.\n",
		"docs/adr/README.md":             "# Architecture decision records\n\n| ADR |\n| --- |\n| [0001](0001-talos.md) |\n",
		"docs/adr/0001-talos.md":         "# ADR 0001: Talos\n\nStatus: accepted. Back to the [index](README.md).\n",
		"docs/releases/v0.1.0.md":        "# v0.1.0\n\nFirst.\n",
		"docs/releases/v0.2.0.md":        "# v0.2.0\n\nSecond, after [v0.1.0](v0.1.0.md).\n",
		"docs/new-section/some_page.md":  "No heading here.\n",
		"holos/README.md":                "# Platform\n",
		"holos/brand.cue":                "package holos\n",
		"docs/capabilities/README.md":    "# Capabilities\n\nPlaceholder.\n",
		"docs/adr/0002-not-markdown.txt": "ignored\n",
	}
}

func generateFixture(t *testing.T) string {
	t.Helper()
	repo := writeRepo(t, fixture())
	out := filepath.Join(t.TempDir(), "content")
	if err := generate(options{repo: repo, out: out, github: defaultGitHub, branch: "main"}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPages(t *testing.T) {
	out := generateFixture(t)
	for _, p := range []string{
		"docs/_index.md",
		"docs/agents.md",
		"docs/getting-started.md",
		"docs/glossary.md",
		"docs/adr/_index.md",
		"docs/adr/0001-talos.md",
		"docs/releases/_index.md",
		"docs/releases/v0.1.0.md",
		"docs/releases/v0.2.0.md",
		"docs/new-section/_index.md",
		"docs/new-section/some_page.md",
		"docs/capabilities/_index.md",
	} {
		if _, err := os.Stat(filepath.Join(out, p)); err != nil {
			t.Errorf("missing %s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "docs/forks.md")); !os.IsNotExist(err) {
		t.Errorf("docs/forks.md has docsite: false but was written (err %v)", err)
	}
	if _, err := os.Stat(filepath.Join(out, "docs/adr/0002-not-markdown.txt")); !os.IsNotExist(err) {
		t.Errorf("a file that is not Markdown was written")
	}
}

func TestRegenerateRemovesStalePages(t *testing.T) {
	repo := writeRepo(t, fixture())
	out := filepath.Join(t.TempDir(), "content")
	stale := filepath.Join(out, "docs", "stale.md")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := generate(options{repo: repo, out: out, github: defaultGitHub, branch: "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("stale page survived a run")
	}
}

func TestFrontMatter(t *testing.T) {
	out := generateFixture(t)
	tests := []struct {
		page string
		want map[string]any
		none []string
	}{
		{"docs/_index.md", map[string]any{"title": "Holos Base Distribution", "linkTitle": "Docs", "repo_source": "README.md"}, nil},
		{"docs/agents.md", map[string]any{"title": "AGENTS.md", "weight": 20, "summary": "For an agent. The guide."}, nil},
		{"docs/getting-started.md", map[string]any{"title": "Getting started", "weight": 10,
			"summary": "Climb in three rungs; AGENTS.md says what each takes, and holos/ holds the platform."}, nil},
		{"docs/glossary.md", map[string]any{"title": "Words", "description": "Given by hand.", "weight": 50}, []string{"summary", "docsite"}},
		{"docs/releases/_index.md", map[string]any{"title": "Releases", "weight": 60}, nil},
		{"docs/new-section/_index.md", map[string]any{"title": "New Section"}, nil},
		{"docs/new-section/some_page.md", map[string]any{"title": "some_page", "summary": "No heading here."}, nil},
	}
	for _, tt := range tests {
		fm, _ := readPage(t, out, tt.page)
		for k, v := range tt.want {
			if fm[k] != v {
				t.Errorf("%s: %s = %#v, want %#v", tt.page, k, fm[k], v)
			}
		}
		for _, k := range tt.none {
			if _, ok := fm[k]; ok {
				t.Errorf("%s: unexpected %s = %#v", tt.page, k, fm[k])
			}
		}
	}
	v1, _ := readPage(t, out, "docs/releases/v0.1.0.md")
	v2, _ := readPage(t, out, "docs/releases/v0.2.0.md")
	if v2["weight"].(int) >= v1["weight"].(int) {
		t.Errorf("v0.2.0 weight %v should sort above v0.1.0 weight %v", v2["weight"], v1["weight"])
	}
}

func TestTitleHeadingRemoved(t *testing.T) {
	out := generateFixture(t)
	_, body := readPage(t, out, "docs/getting-started.md")
	if strings.Contains(body, "# Getting started") {
		t.Errorf("leading heading kept:\n%s", body)
	}
	if !strings.Contains(body, "## Rung 1: look") {
		t.Errorf("second-level heading lost:\n%s", body)
	}
}

func TestLinks(t *testing.T) {
	out := generateFixture(t)
	gh := defaultGitHub
	tests := []struct {
		page     string
		contains []string
	}{
		{"docs/_index.md", []string{
			"[`AGENTS.md`](/docs/agents/)",
			"[guide](/docs/getting-started/#rung-1-look)",
			"[forks](" + gh + "/blob/main/docs/forks.md)",
			"[releases](/docs/releases/)",
			"[the brand](" + gh + "/blob/main/holos/brand.cue)",
		}},
		{"docs/getting-started.md", []string{
			"[`AGENTS.md`](/docs/agents/)",
			"[`holos/`](" + gh + "/tree/main/holos)",
			"# [not a link](../AGENTS.md)",
			"`[x](../AGENTS.md)`",
			`[glossary](/docs/glossary/ "Words")`,
			"[ref]: " + gh + "/blob/main/holos/README.md#clusters",
			"[external](https://example.com/a.md)",
			"[fragment](#rung-1-look)",
			"[site path](/docs/)",
		}},
		{"docs/adr/_index.md", []string{"[0001](/docs/adr/0001-talos/)"}},
		{"docs/adr/0001-talos.md", []string{"[index](/docs/adr/)"}},
		{"docs/releases/v0.2.0.md", []string{"[v0.1.0](/docs/releases/v0.1.0/)"}},
	}
	for _, tt := range tests {
		_, body := readPage(t, out, tt.page)
		for _, want := range tt.contains {
			if !strings.Contains(body, want) {
				t.Errorf("%s: want %q in:\n%s", tt.page, want, body)
			}
		}
	}
}

func TestDocsReadmeRefused(t *testing.T) {
	files := fixture()
	files["docs/README.md"] = "# Docs\n"
	repo := writeRepo(t, files)
	err := generate(options{repo: repo, out: filepath.Join(t.TempDir(), "c"), github: defaultGitHub, branch: "main"})
	if err == nil || !strings.Contains(err.Error(), "docs/README.md") {
		t.Errorf("want an error naming docs/README.md, got %v", err)
	}
}

func TestBadFrontMatter(t *testing.T) {
	files := fixture()
	files["docs/bad.md"] = "---\ntitle: [unclosed\n---\n\n# Bad\n"
	repo := writeRepo(t, files)
	err := generate(options{repo: repo, out: filepath.Join(t.TempDir(), "c"), github: defaultGitHub, branch: "main"})
	if err == nil || !strings.Contains(err.Error(), "docs/bad.md") {
		t.Errorf("want an error naming docs/bad.md, got %v", err)
	}
}

func TestSplitCodeSpans(t *testing.T) {
	tests := []struct {
		in   string
		want []string
	}{
		{"plain", []string{"plain"}},
		{"a `b` c", []string{"a ", "`b`", " c"}},
		{"a ``b ` c`` d", []string{"a ", "``b ` c``", " d"}},
		{"unclosed ` tick", []string{"unclosed ` tick"}},
	}
	for _, tt := range tests {
		got := splitCodeSpans(tt.in)
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("splitCodeSpans(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// generateFiles runs the tool over the fixture plus extra files.
func generateFiles(t *testing.T, extra map[string]string) string {
	t.Helper()
	files := fixture()
	for k, v := range extra {
		files[k] = v
	}
	repo := writeRepo(t, files)
	out := filepath.Join(t.TempDir(), "content")
	if err := generate(options{repo: repo, out: out, github: defaultGitHub, branch: "main"}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestImageLinks(t *testing.T) {
	out := generateFiles(t, map[string]string{
		"docs/assets/diagram.png": "png",
		"docs/pictures.md": "# Pictures\n\n" +
			"![A diagram](assets/diagram.png) and [the file](assets/diagram.png).\n" +
			"[![Linked badge](assets/diagram.png)](glossary.md)\n" +
			"![a [nested] alt](assets/diagram.png \"Title\")\n",
	})
	_, body := readPage(t, out, "docs/pictures.md")
	raw := "https://raw.githubusercontent.com/holos-run/distro/main/docs/assets/diagram.png"
	for _, want := range []string{
		"![A diagram](" + raw + ")",
		"[the file](" + defaultGitHub + "/blob/main/docs/assets/diagram.png)",
		"[![Linked badge](" + raw + ")](/docs/glossary/)",
		"![a [nested] alt](" + raw + ` "Title")`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("want %q in:\n%s", want, body)
		}
	}
}

func TestFencesAndIndentedCode(t *testing.T) {
	out := generateFiles(t, map[string]string{
		"docs/code.md": "# Code\n\n" +
			"````markdown\n```\n[in four-backtick fence](glossary.md)\n```\n[still in it](glossary.md)\n````\n\n" +
			"[after four](glossary.md)\n\n" +
			"~~~\n```\n[in tilde fence](glossary.md)\n~~~~\n\n" +
			"[after tilde](glossary.md)\n\n" +
			"    [indented code](glossary.md)\n    [more code](glossary.md)\n\n" +
			"[after indented](glossary.md)\n\n" +
			"- an item\n\n    [item continuation](glossary.md)\n\n    [second continuation](glossary.md)\n\n" +
			"Text\n    [lazy continuation](glossary.md)\n",
	})
	_, body := readPage(t, out, "docs/code.md")
	for _, kept := range []string{"in four-backtick fence", "still in it", "in tilde fence", "indented code", "more code"} {
		if !strings.Contains(body, "["+kept+"](glossary.md)") {
			t.Errorf("%q in code was rewritten:\n%s", kept, body)
		}
	}
	for _, rewritten := range []string{"after four", "after tilde", "after indented", "item continuation", "second continuation", "lazy continuation"} {
		if !strings.Contains(body, "["+rewritten+"](/docs/glossary/)") {
			t.Errorf("%q outside code was not rewritten:\n%s", rewritten, body)
		}
	}
}

func TestReleaseOrder(t *testing.T) {
	out := generateFiles(t, map[string]string{
		"docs/releases/v0.1.12.md": "# v0.1.12\n",
		"docs/releases/v0.2.1.md":  "# v0.2.1\n",
		"docs/releases/v0.10.0.md": "# v0.10.0\n",
	})
	order := []string{"v0.10.0", "v0.2.1", "v0.2.0", "v0.1.12", "v0.1.0"}
	prev := -1
	for _, v := range order {
		fm, _ := readPage(t, out, "docs/releases/"+v+".md")
		w := fm["weight"].(int)
		if w <= prev {
			t.Errorf("%s weight %d does not sort after the newer release (weight %d)", v, w, prev)
		}
		prev = w
	}
}

func TestDocsiteFalseString(t *testing.T) {
	out := generateFiles(t, map[string]string{
		"docs/quoted.md": "---\ndocsite: \"false\"\n---\n\n# Quoted\n",
		"docs/kept.md":   "---\ndocsite: true\n---\n\n# Kept\n",
	})
	if _, err := os.Stat(filepath.Join(out, "docs/quoted.md")); !os.IsNotExist(err) {
		t.Errorf(`docsite: "false" was published (err %v)`, err)
	}
	if _, err := os.Stat(filepath.Join(out, "docs/kept.md")); err != nil {
		t.Errorf("docsite: true was left out: %v", err)
	}
}

// TestRepositoryMaintainerPages checks the real repository: the maintainer
// pages stay off the site.
func TestRepositoryMaintainerPages(t *testing.T) {
	repo := filepath.Join("..", "..")
	for _, p := range []string{"docs/forks.md", "docs/temporal.md"} {
		fm, _, err := readDoc(filepath.Join(repo, filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		if !excluded(fm) {
			t.Errorf("%s must carry docsite: false", p)
		}
	}
	out := filepath.Join(t.TempDir(), "content")
	if err := generate(options{repo: repo, out: out, github: defaultGitHub, branch: "main"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"docs/forks.md", "docs/temporal.md"} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(p))); !os.IsNotExist(err) {
			t.Errorf("%s was written to the site (err %v)", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "docs/agents.md")); err != nil {
		t.Errorf("AGENTS.md is missing from the site: %v", err)
	}
}
