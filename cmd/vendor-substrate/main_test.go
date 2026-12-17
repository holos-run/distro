package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testCommit = "daccfce39ca75573b9433a405de6f81204ac1f3f"

// entry is one entry of a test archive: a directory when its name ends in /.
type entry struct{ name, body, link string }

// archive is a gzipped tar stream in GitHub's shape: a global header whose
// comment is commit, then entries under substrate-<commit>/.
func archive(t *testing.T, commit string, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	if commit != "" {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": commit}}); err != nil {
			t.Fatal(err)
		}
	}
	top := "substrate-" + testCommit + "/"
	all := append([]entry{{name: top}}, entries...)
	for i, e := range all {
		name := e.name
		if i > 0 {
			name = top + e.name
		}
		h := &tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(e.body))}
		switch {
		case strings.HasSuffix(name, "/"):
			h.Typeflag, h.Mode, h.Size = tar.TypeDir, 0o755, 0
		case e.link != "":
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.link, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fork is the files of a small fork: everything vendored and some that is
// not.
func fork() []entry {
	return []entry{
		{name: "LICENSE", body: "Apache License\n"},
		{name: "README.md", body: "not vendored\n"},
		{name: "go.mod", body: "module go.ate.dev/substrate\n\ngo 1.26.0\n"},
		{name: "go.sum", body: "not vendored\n"},
		{name: "cmd/"},
		{name: "cmd/ate-setup/internal/steps/microvm.go", body: "package steps\n"},
		{name: "cmd/ate-setup/main.go", body: "package main\n"},
		{name: "internal/ateclient/router.go", body: "package ateclient\n"},
		{name: "internal/ateclient/client.go", body: "package ateclient\n"},
		{name: "manifests/ate-install/base/kustomization.yaml", body: "resources: []\n"},
		{name: "manifests/ate-install/sandboxconfig-microvm.yaml.tmpl", body: "kind: SandboxConfig\n"},
		{name: "manifests/ate-installer/other.yaml", body: "not vendored\n"},
		{name: "manifests/egress-credential-injection/namespace-policy.yaml", body: "kind: ConfigMap\n"},
		{name: "pkg/postgressetup/setup.sql", body: "CREATE ROLE;\n"},
		{name: "pkg/postgressetup/setup.go", body: "package postgressetup\n"},
	}
}

var wantFiles = []string{
	"LICENSE",
	"VENDOR.json",
	"cmd/ate-setup/internal/steps/microvm.go",
	"go.mod",
	"internal/ateclient/router.go",
	"manifests/ate-install/base/kustomization.yaml",
	"manifests/ate-install/sandboxconfig-microvm.yaml.tmpl",
	"manifests/egress-credential-injection/namespace-policy.yaml",
	"pkg/postgressetup/setup.sql",
}

func TestCollect(t *testing.T) {
	files, err := collect(bytes.NewReader(archive(t, testCommit, fork()...)), testCommit)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for p := range files {
		got = append(got, p)
	}
	slices.Sort(got)
	if !slices.Equal(got, wantFiles) {
		t.Fatalf("collect = %v, want %v", got, wantFiles)
	}
	if string(files["go.mod"]) != "module go.ate.dev/substrate\n\ngo 1.26.0\n" {
		t.Errorf("go.mod = %q", files["go.mod"])
	}
	var rec Record
	if err := json.Unmarshal(files[recordFile], &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Commit != testCommit || rec.Repository != "https://github.com/holos-run/substrate" || !strings.HasSuffix(rec.Archive, "/"+testCommit) {
		t.Errorf("record = %+v", rec)
	}
	if len(rec.Files) != len(wantFiles)-1 || rec.Files[0].Path != "LICENSE" {
		t.Fatalf("record files = %+v", rec.Files)
	}
	// sha256 of "Apache License\n".
	if rec.Files[0].SHA256 != "15ef3a45b062d92684bcdd84d53f8e1120101dd6294ab9af94c5338bf5b5065f" {
		t.Errorf("LICENSE sha256 = %s", rec.Files[0].SHA256)
	}
}

func TestCollectRefuses(t *testing.T) {
	without := func(name string) []entry {
		return slices.DeleteFunc(fork(), func(e entry) bool { return e.name == name })
	}
	for _, tc := range []struct {
		name    string
		data    []byte
		message string
	}{
		{"another commit", archive(t, "e54c359a11c9ed30e0fff6bfbaa2ee2665d809b8", fork()...), `is of commit "e54c359a11c9ed30e0fff6bfbaa2ee2665d809b8"`},
		{"no commit", archive(t, "", fork()...), "does not name its commit"},
		{"a missing file", archive(t, testCommit, without("internal/ateclient/router.go")...), "has no internal/ateclient/router.go"},
		{"a missing directory", archive(t, testCommit, without("manifests/egress-credential-injection/namespace-policy.yaml")...), "has no file in manifests/egress-credential-injection"},
		{"a symbolic link", archive(t, testCommit, append(fork(), entry{name: "manifests/ate-install/link.yaml", link: "base/kustomization.yaml"})...), "is a symbolic link"},
		{"a link out of the tree", archive(t, testCommit, append(fork(), entry{name: "docs/x", link: "../../etc/passwd"})...), "outside the tree"},
		{"a path out of the tree", archive(t, testCommit, append(fork(), entry{name: "../escape", body: "x"})...), "invalid path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := collect(bytes.NewReader(tc.data), testCommit)
			if err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("collect: %v, want an error with %q", err, tc.message)
			}
		})
	}
}

func TestWriteAndCompare(t *testing.T) {
	want, err := collect(bytes.NewReader(archive(t, testCommit, fork()...)), testCommit)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "substrate")
	// A tree from before: a stale file, a file that differs, and one left
	// in a directory that goes.
	for p, data := range map[string]string{
		"go.mod":                         "module old\n",
		"manifests/old/gone.yaml":        "old\n",
		"internal/ateclient/router.go":   "package ateclient\n",
		"manifests/ate-install/old.yaml": "old\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	diffs, err := compare(dir, want)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"differs: go.mod", "missing: LICENSE", "missing: VENDOR.json", "not vendored: manifests/old/gone.yaml", "not vendored: manifests/ate-install/old.yaml"} {
		if !slices.Contains(diffs, d) {
			t.Errorf("compare = %v, want %q in it", diffs, d)
		}
	}
	if slices.ContainsFunc(diffs, func(d string) bool { return strings.HasSuffix(d, "router.go") }) {
		t.Errorf("compare = %v, but router.go is the same", diffs)
	}
	if err := write(dir, want); err != nil {
		t.Fatal(err)
	}
	if diffs, err := compare(dir, want); err != nil || len(diffs) != 0 {
		t.Fatalf("compare after write = %v, %v", diffs, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "manifests", "old")); !os.IsNotExist(err) {
		t.Errorf("manifests/old is left: %v", err)
	}
	// A tree that does not exist yet is all missing, and write makes it.
	fresh := filepath.Join(t.TempDir(), "fresh")
	if diffs, err := compare(fresh, want); err != nil || len(diffs) != len(want) {
		t.Fatalf("compare of no tree = %v, %v", diffs, err)
	}
	if err := write(fresh, want); err != nil {
		t.Fatal(err)
	}
	if diffs, err := compare(fresh, want); err != nil || len(diffs) != 0 {
		t.Fatalf("compare after write = %v, %v", diffs, err)
	}
}

const otherCommit = "e54c359a11c9ed30e0fff6bfbaa2ee2665d809b8"

func TestPinnedCommits(t *testing.T) {
	one := `{"marina":{"substrate":{"commit":"` + testCommit + `"}},"tidepool":{"substrate":{"commit":"` + testCommit + `"}}}`
	got, err := pinnedCommits([]byte(one))
	if err != nil || len(got) != 1 || !slices.Equal(got[testCommit], []string{"marina", "tidepool"}) {
		t.Fatalf("pinnedCommits = %v, %v", got, err)
	}
	two := `{"marina":{"substrate":{"commit":"` + testCommit + `"}},"treasury":{"substrate":{"commit":"` + otherCommit + `"}},"tidepool":{"substrate":{"commit":"` + otherCommit + `"}}}`
	got, err = pinnedCommits([]byte(two))
	if err != nil || len(got) != 2 || !slices.Equal(got[testCommit], []string{"marina"}) || !slices.Equal(got[otherCommit], []string{"tidepool", "treasury"}) {
		t.Fatalf("pinnedCommits of two commits = %v, %v", got, err)
	}
	if _, err := pinnedCommits([]byte(`{"marina":{"substrate":{"commit":"main"}}}`)); err == nil || !strings.Contains(err.Error(), "marina's substrate.commit") {
		t.Fatalf("pinnedCommits took a branch name: %v", err)
	}
	// A cluster with no substrate pin is left out, as the platform leaves it
	// out; with none at all there is no commit.
	if got, err := pinnedCommits([]byte(`{"marina":{"substrate":{"commit":"` + testCommit + `"}},"bare":{}}`)); err != nil || !slices.Equal(got[testCommit], []string{"marina"}) || len(got) != 1 {
		t.Fatalf("pinnedCommits with a cluster without a pin = %v, %v", got, err)
	}
	if _, err := pinnedCommits([]byte(`{"marina":{}}`)); err == nil {
		t.Fatal("pinnedCommits found a commit no cluster pins")
	}
}

func TestSourceCommit(t *testing.T) {
	one := map[string][]string{testCommit: {"marina", "tidepool"}}
	if got, err := sourceCommit(one, ""); err != nil || got != testCommit {
		t.Fatalf("sourceCommit of one commit = %q, %v", got, err)
	}
	two := map[string][]string{testCommit: {"marina"}, otherCommit: {"tidepool", "treasury"}}
	_, err := sourceCommit(two, "")
	if err == nil || !strings.Contains(err.Error(), "marina pins "+testCommit) || !strings.Contains(err.Error(), "tidepool, treasury pins "+otherCommit) || !strings.Contains(err.Error(), "-cluster") {
		t.Fatalf("sourceCommit of two commits: %v", err)
	}
	if got, err := sourceCommit(two, "treasury"); err != nil || got != otherCommit {
		t.Fatalf("sourceCommit of treasury = %q, %v", got, err)
	}
	if _, err := sourceCommit(two, "nowhere"); err == nil {
		t.Fatal("sourceCommit found a pin for a cluster that has none")
	}
}

func TestUnpinned(t *testing.T) {
	trees := filepath.Join(t.TempDir(), "substrate")
	if got, err := unpinned(trees, nil); err != nil || got != nil {
		t.Fatalf("unpinned of no directory = %v, %v", got, err)
	}
	// The tree of a pinned commit stays; the tree of another commit, and the
	// files of the single tree there was before, go.
	for _, p := range []string{testCommit + "/go.mod", otherCommit + "/go.mod", "VENDOR.json", "manifests/ate-install/base/kustomization.yaml"} {
		path := filepath.Join(trees, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := unpinned(trees, map[string][]string{testCommit: {"marina"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"VENDOR.json", otherCommit, "manifests"}; !slices.Equal(got, want) {
		t.Fatalf("unpinned = %v, want %v", got, want)
	}
}

func TestCheckInputs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, testCommit), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testCommit, "kustomization.yaml"), []byte("resources: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkInputs(dir, map[string][]string{testCommit: {"marina"}}); err != nil {
		t.Fatalf("checkInputs of the input of every pin: %v", err)
	}
	err := checkInputs(dir, map[string][]string{otherCommit: {"tidepool"}})
	if err == nil || !strings.Contains(err.Error(), "tidepool pins "+otherCommit) || !strings.Contains(err.Error(), testCommit+" is not the input of a commit a cluster pins") {
		t.Fatalf("checkInputs of a missing and a stale input: %v", err)
	}
}

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module go.holos.run/distro\n\ngo 1.26.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The vendored tree's own go.mod, another module, is not the root.
	sub := filepath.Join(root, "holos", "vendor", "substrate", testCommit)
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "go.mod"), []byte("module go.ate.dev/substrate\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{root, filepath.Join(root, "holos"), sub} {
		if got, err := findRoot(dir); err != nil || got != root {
			t.Errorf("findRoot(%s) = %q, %v, want %s", dir, got, err, root)
		}
	}
	if _, err := findRoot(t.TempDir()); err == nil {
		t.Error("findRoot found a root outside a clone")
	}
}

// TestWriteRecordLast checks that a write that fails part way leaves no
// record: the old one is gone, and the new one is written only after every
// other file.
func TestWriteRecordLast(t *testing.T) {
	want, err := collect(bytes.NewReader(archive(t, testCommit, fork()...)), testCommit)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, recordFile), []byte(`{"commit":"old"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	// LICENSE is a directory, so writing the file fails.
	if err := os.MkdirAll(filepath.Join(dir, "LICENSE", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := write(dir, want); err == nil {
		t.Fatal("write over a directory named LICENSE succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, recordFile)); !os.IsNotExist(err) {
		t.Fatalf("a failed write left %s: %v", recordFile, err)
	}
}
