// Command vendor-substrate writes holos/vendor/substrate/, the files of
// holos-run/substrate, the fork of Agent Substrate, that the platform reads,
// at the commit every cluster pins (pins.substrate.commit in
// holos/pins/<cluster>.cue). go generate runs it, from the directive in
// holos/generate.go:
//
//	go generate ./...
//
// It reads the pins with cue export, and refuses pins that name more than one
// commit, since there is one tree. It downloads GitHub's archive of the fork
// at the commit (the fork's module path, go.ate.dev/substrate, resolves to
// upstream, so go mod download cannot), writes the files vendored names into
// holos/vendor/substrate/, removes every other file there, and records the
// repository, the commit and each file's sha256 in VENDOR.json beside them.
// The render reads that record, and fails when a cluster's pin is not its
// commit (holos/platform/platform.cue).
//
// With -check it writes nothing: it compares the tree with what it would
// write and exits 1, naming each file that differs, when they are not the
// same.
//
// It finds the repository's root from its working directory, upward, as the
// directory whose go.mod is module go.holos.run/distro, so it runs from the
// root as go run ./cmd/vendor-substrate and from holos/ under go generate.
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"go.holos.run/distro/internal/substratesrc"
)

// module is the distro's module path, which marks the repository's root.
const module = "go.holos.run/distro"

// treeDir is the vendored tree, from the repository's root.
const treeDir = "holos/vendor/substrate"

// recordFile is the record of what the tree holds, in the tree.
const recordFile = "VENDOR.json"

// vendoredDirs are the directories of the fork whose every file is vendored,
// and vendoredFiles the single files, each from the fork's root. Each names
// what reads it.
var (
	vendoredDirs = []string{
		// Upstream's install tree: the substrate component's kustomization
		// (holos/components/substrate/upstream) reads base/ and files beside
		// it, and holos/substrate.cue the microVM SandboxConfig template.
		"manifests/ate-install",
		// The Kubernetes Secrets credential provider and its namespace
		// policy, which the same kustomization reads.
		"manifests/egress-credential-injection",
	}
	vendoredFiles = []string{
		// The role SQL, which the kustomization makes a ConfigMap of.
		"pkg/postgressetup/setup.sql",
		// routerClientServiceAccount, which holos/substrate.cue and
		// holos/rendertest/router_test.go read.
		"internal/ateclient/router.go",
		// The Kata and Cloud Hypervisor versions
		// holos/components/substrate/stage-microvm-assets.sh stages.
		"cmd/ate-setup/internal/steps/microvm.go",
		// The go directive tidepool.sh checks Go against, since tidepool
		// builds ate-setup and kubectl-ate from the fork.
		"go.mod",
		// The fork's license, which its files carry here too.
		"LICENSE",
	}
)

// vendored is whether the fork's file at name, slash separated from its
// root, is one the tree holds.
func vendored(name string) bool {
	if slices.Contains(vendoredFiles, name) {
		return true
	}
	for _, d := range vendoredDirs {
		if strings.HasPrefix(name, d+"/") {
			return true
		}
	}
	return false
}

// Record is VENDOR.json: where the tree is from, and each file it holds but
// the record, with its sha256, sorted by path.
type Record struct {
	Repository string       `json:"repository"`
	Commit     string       `json:"commit"`
	Archive    string       `json:"archive"`
	Files      []RecordFile `json:"files"`
}

// RecordFile is one vendored file.
type RecordFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

func main() {
	check := flag.Bool("check", false, "write nothing; exit 1 naming each file that differs from what would be written")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: vendor-substrate [-check]\n\nIt writes %s/ from holos-run/substrate at the commit every cluster pins.\n\n", treeDir)
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := run(context.Background(), *check, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "vendor-substrate: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, check bool, out io.Writer) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := findRoot(wd)
	if err != nil {
		return err
	}
	pins, err := exportPins(ctx, root)
	if err != nil {
		return err
	}
	commit, err := pinnedCommit(pins)
	if err != nil {
		return err
	}
	body, err := substratesrc.Open(ctx, nil, commit)
	if err != nil {
		return err
	}
	defer body.Close()
	want, err := collect(body, commit)
	if err != nil {
		return err
	}
	dir := filepath.Join(root, filepath.FromSlash(treeDir))
	if check {
		diffs, err := compare(dir, want)
		if err != nil {
			return err
		}
		if len(diffs) > 0 {
			return fmt.Errorf("%s is not holos-run/substrate at %s; run go generate ./...:\n  %s", treeDir, commit, strings.Join(diffs, "\n  "))
		}
		fmt.Fprintf(out, "vendor-substrate: %s is holos-run/substrate at %s\n", treeDir, commit)
		return nil
	}
	if err := write(dir, want); err != nil {
		return err
	}
	fmt.Fprintf(out, "vendor-substrate: wrote %s from holos-run/substrate at %s, %d files\n", treeDir, commit, len(want)-1)
	return nil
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

// exportPins is cue export ./pins -e pins in holos/, every cluster's pins, as
// JSON. It runs the cue holos/tools.sh installs when it is there, else the
// one on PATH.
func exportPins(ctx context.Context, root string) ([]byte, error) {
	cue := filepath.Join(root, ".tools", "bin", "cue")
	if _, err := os.Stat(cue); err != nil {
		cue = "cue"
	}
	cmd := exec.CommandContext(ctx, cue, "export", "./pins", "-e", "pins", "--out", "json")
	cmd.Dir = filepath.Join(root, "holos")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("cue export ./pins -e pins in holos/ (holos/tools.sh installs cue): %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return data, nil
}

// pinnedCommit is the Substrate commit every cluster in pins, cue's JSON of
// the pins package's pins, pins. Clusters on different commits are an error
// that names each, since there is one vendored tree.
func pinnedCommit(pins []byte) (string, error) {
	var clusters map[string]struct {
		Substrate struct {
			Commit string `json:"commit"`
		} `json:"substrate"`
	}
	if err := json.Unmarshal(pins, &clusters); err != nil {
		return "", fmt.Errorf("the pins: %w", err)
	}
	byCommit := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(clusters)) {
		c := clusters[name].Substrate.Commit
		if c == "" {
			return "", fmt.Errorf("cluster %s pins no substrate.commit (holos/pins/%s.cue)", name, name)
		}
		byCommit[c] = append(byCommit[c], name)
	}
	switch len(byCommit) {
	case 0:
		return "", errors.New("no cluster pins a Substrate commit")
	case 1:
		for c := range byCommit {
			if !substratesrc.ValidCommit(c) {
				return "", fmt.Errorf("substrate.commit %q is not a full commit SHA", c)
			}
			return c, nil
		}
	}
	var each []string
	for _, c := range slices.Sorted(maps.Keys(byCommit)) {
		each = append(each, fmt.Sprintf("%s pins %s", strings.Join(byCommit[c], ", "), c))
	}
	return "", fmt.Errorf("the clusters pin more than one Substrate commit, and %s holds one: %s; give every cluster the same pins.substrate", treeDir, strings.Join(each, "; "))
}

// collect reads the archive of the fork at commit from r and returns the
// files the tree holds, VENDOR.json among them, by path from the tree's root.
// It fails when the archive has none of a vendored file or directory, which
// a fork that moved one would otherwise drop silently.
func collect(r io.Reader, commit string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := substratesrc.Walk(r, commit, func(e substratesrc.Entry, body io.Reader) error {
		if !vendored(e.Path) {
			return nil
		}
		switch e.Type {
		case tar.TypeReg:
			data, err := io.ReadAll(body)
			if err != nil {
				return err
			}
			files[e.Path] = data
		case tar.TypeSymlink:
			return fmt.Errorf("%s at %s is a symbolic link, which the tree does not hold", e.Path, commit)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, f := range vendoredFiles {
		if _, ok := files[f]; !ok {
			return nil, fmt.Errorf("holos-run/substrate at %s has no %s", commit, f)
		}
	}
	for _, d := range vendoredDirs {
		if !slices.ContainsFunc(slices.Collect(maps.Keys(files)), func(p string) bool { return strings.HasPrefix(p, d+"/") }) {
			return nil, fmt.Errorf("holos-run/substrate at %s has no file in %s", commit, d)
		}
	}
	rec := Record{Repository: substratesrc.Repository, Commit: commit, Archive: substratesrc.ArchiveURL(commit), Files: []RecordFile{}}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		sum := sha256.Sum256(files[p])
		rec.Files = append(rec.Files, RecordFile{Path: p, SHA256: hex.EncodeToString(sum[:])})
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return nil, err
	}
	files[recordFile] = append(data, '\n')
	return files, nil
}

// compare lists how the tree in dir differs from want: each file that is
// missing, differs or is not in want.
func compare(dir string, want map[string][]byte) ([]string, error) {
	have, err := readTree(dir)
	if err != nil {
		return nil, err
	}
	var diffs []string
	for _, p := range slices.Sorted(maps.Keys(want)) {
		data, ok := have[p]
		switch {
		case !ok:
			diffs = append(diffs, "missing: "+p)
		case !bytes.Equal(data, want[p]):
			diffs = append(diffs, "differs: "+p)
		}
	}
	for _, p := range slices.Sorted(maps.Keys(have)) {
		if _, ok := want[p]; !ok {
			diffs = append(diffs, "not vendored: "+p)
		}
	}
	return diffs, nil
}

// readTree is every file under dir by its slash-separated path from dir, or
// none when dir does not exist.
func readTree(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == dir {
			return fs.SkipAll
		}
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	return files, err
}

// write makes the tree in dir exactly want: it writes each file that is
// missing or differs, removes every other file, and then every directory
// left empty.
func write(dir string, want map[string][]byte) error {
	have, err := readTree(dir)
	if err != nil {
		return err
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			if err := os.Remove(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
				return err
			}
		}
	}
	for p, data := range want {
		if old, ok := have[p]; ok && bytes.Equal(old, data) {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
	}
	return removeEmpty(dir)
}

// removeEmpty removes every empty directory under dir, deepest first.
func removeEmpty(dir string) error {
	var dirs []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != dir {
			dirs = append(dirs, p)
		}
		return err
	})
	if err != nil {
		return err
	}
	slices.Reverse(dirs)
	for _, d := range dirs {
		entries, err := os.ReadDir(d)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			if err := os.Remove(d); err != nil {
				return err
			}
		}
	}
	return nil
}
