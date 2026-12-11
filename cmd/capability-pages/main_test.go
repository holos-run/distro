package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	body := "## What it does\n\nIt works.\n\n## How Holos delivers it\n\nA component.\n\n## Evidence\n\nA log.\n"
	files := map[string]string{
		"identity.md": "---\ntype: capabilities\ntitle: Old\n---\n\n" + body,
		"planned.md":  body,
		"README.md":   "# Capabilities\n",
	}
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pages := map[string]page{
		"identity": {
			Type: "capabilities", Title: "Identity", Group: "secure", Weight: 10,
			Outcome: "People sign in.", Components: []string{"keycloak"},
			Projects: []project{{Name: "Keycloak", URL: "https://www.keycloak.org/", Note: "A note."}},
			Vendors:  []vendor{{Name: "Red Hat", Offer: "RHBK", Project: "Keycloak", URL: "https://example.com/"}},
		},
		"planned": {
			Type: "capabilities", Title: "Planned", Group: "evaluate", Weight: 10,
			Outcome: "Planned: later.", Planned: true,
			Components: []string{}, Projects: []project{}, Vendors: []vendor{},
		},
	}
	if err := write(dir, pages); err != nil {
		t.Fatal(err)
	}

	got := read(t, filepath.Join(dir, "identity.md"))
	for _, want := range []string{
		"type: capabilities\ntitle: Identity\ngroup: secure\nweight: 10\n",
		"outcome: People sign in.\nplanned: false\n",
		"components:\n  - keycloak\n",
		"    note: A note.\n",
		"    project: Keycloak\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("identity.md lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "title: Old") {
		t.Errorf("identity.md kept its old front matter:\n%s", got)
	}
	if !strings.HasSuffix(got, "---\n\n"+body) {
		t.Errorf("identity.md lost its prose:\n%s", got)
	}

	got = read(t, filepath.Join(dir, "planned.md"))
	for _, want := range []string{"planned: true\n", "components: []\n", "projects: []\n", "vendors: []\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("planned.md lacks %q:\n%s", want, got)
		}
	}
	if !strings.HasSuffix(got, "---\n\n"+body) {
		t.Errorf("planned.md lost its prose:\n%s", got)
	}
	if got := read(t, filepath.Join(dir, "README.md")); got != files["README.md"] {
		t.Errorf("README.md changed:\n%s", got)
	}

	// A second run changes nothing.
	before := read(t, filepath.Join(dir, "identity.md"))
	if err := write(dir, pages); err != nil {
		t.Fatal(err)
	}
	if after := read(t, filepath.Join(dir, "identity.md")); after != before {
		t.Errorf("a second run changed identity.md:\n%s", after)
	}
}

func TestWriteRefuses(t *testing.T) {
	p := page{Type: "capabilities", Title: "Identity", Group: "secure", Weight: 10, Outcome: "People sign in."}

	t.Run("a capability with no page", func(t *testing.T) {
		dir := t.TempDir()
		err := write(dir, map[string]page{"identity": p})
		if err == nil || !strings.Contains(err.Error(), "capability identity has no page") {
			t.Fatalf("got %v, want an error naming the capability", err)
		}
	})

	t.Run("a page with no capability", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"identity.md", "stale.md"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("## What it does\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		err := write(dir, map[string]page{"identity": p})
		if err == nil || !strings.Contains(err.Error(), "stale.md: no capability stale") {
			t.Fatalf("got %v, want an error naming the page", err)
		}
	})
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
