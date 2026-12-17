// Command vendor-substrate writes holos/vendor/substrate/<commit>/, the files
// of holos-run/substrate, the fork of Agent Substrate, that the platform reads,
// once for each commit a cluster pins (pins.substrate.commit in
// holos/pins/<cluster>.cue). go generate runs it, from the directive in
// holos/generate.go:
//
//	go generate ./...
//
// It reads the pins with cue export. For each commit they name, it downloads
// GitHub's archive of the fork at the commit (the fork's module path,
// go.ate.dev/substrate, resolves to upstream, so go mod download cannot),
// writes the files vendored names into holos/vendor/substrate/<commit>/,
// removes every other file there, and records the repository, the commit and
// each file's sha256 in VENDOR.json beside them. It then removes everything in
// holos/vendor/substrate/ that is not the tree of a pinned commit, so the
// tree of a commit the last cluster moved off goes with the move. Each cluster
// renders from the tree of its own pin, so a pull request that moves one
// cluster's pin moves that cluster alone. The render reads each record, and
// fails when a cluster's pin has no tree (holos/platform/platform.cue).
//
// The substrate component's input is one kustomization per pinned commit,
// holos/components/substrate/upstream/<commit>/kustomization.yaml, written by
// hand, since a commit may add or drop a file the input lists. It fails, after
// it writes the trees, when a pinned commit has no input or an input is of a
// commit no cluster pins.
//
// With -check it writes nothing: it compares the trees with what it would
// write and exits 1, naming each file that differs, when they are not the
// same.
//
// With -source it writes nothing in the repository either: it makes sure the
// fork's whole source at a pinned commit is in the user's cache, the
// directory tidepool builds ate-setup and kubectl-ate in
// (substratesrc.Cache), and prints that directory, for a person who builds
// them by hand (holos/README.md, Substrate). The commit is the one -cluster
// pins, or the one every cluster pins when -cluster is not given.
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
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"go.holos.run/distro/internal/substratesrc"
)

// module is the distro's module path, which marks the repository's root.
const module = "go.holos.run/distro"

// treesDir holds the vendored trees, one per pinned commit, each in a
// directory named for its commit, from the repository's root.
const treesDir = "holos/vendor/substrate"

// inputDir holds the substrate component's input, one kustomization per
// pinned commit, from the repository's root.
const inputDir = "holos/components/substrate/upstream"

// recordFile is the record of what a tree holds, in the tree.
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

// timeout bounds a run: the download and the cue export. The archive of the
// whole fork, which -source fetches, is tens of megabytes.
const timeout = 10 * time.Minute

func main() {
	check := flag.Bool("check", false, "write nothing; exit 1 naming each file that differs from what would be written")
	source := flag.Bool("source", false, "write nothing in the repository; fetch the fork's whole source at a pin into the user's cache, and print its directory")
	cluster := flag.String("cluster", "", "with -source, the cluster whose pin to fetch; needed when the clusters pin more than one commit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: vendor-substrate [-check | -source [-cluster <name>]]\n\nIt writes %s/<commit>/ from holos-run/substrate for each commit a cluster pins.\n\n", treesDir)
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 || (*check && *source) || (*cluster != "" && !*source) {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := run(ctx, *check, *source, *cluster, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "vendor-substrate: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, check, source bool, cluster string, out io.Writer) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	root, err := findRoot(wd)
	if err != nil {
		return err
	}
	data, err := exportPins(ctx, root)
	if err != nil {
		return err
	}
	pins, err := pinnedCommits(data)
	if err != nil {
		return err
	}
	if source {
		commit, err := sourceCommit(pins, cluster)
		if err != nil {
			return err
		}
		dir, err := substratesrc.Cache(ctx, nil, commit)
		if err != nil {
			return err
		}
		fmt.Fprintln(out, dir)
		return nil
	}
	trees := filepath.Join(root, filepath.FromSlash(treesDir))
	var diffs []string
	for _, commit := range slices.Sorted(maps.Keys(pins)) {
		want, err := fetch(ctx, commit)
		if err != nil {
			return err
		}
		dir := filepath.Join(trees, commit)
		tree := treesDir + "/" + commit
		if check {
			d, err := compare(dir, want)
			if err != nil {
				return err
			}
			for _, diff := range d {
				diffs = append(diffs, tree+": "+diff)
			}
			continue
		}
		if err := write(dir, want); err != nil {
			return err
		}
		fmt.Fprintf(out, "vendor-substrate: wrote %s from holos-run/substrate at %s, %d files, for %s\n", tree, commit, len(want)-1, strings.Join(pins[commit], ", "))
	}
	stale, err := unpinned(trees, pins)
	if err != nil {
		return err
	}
	for _, name := range stale {
		if check {
			diffs = append(diffs, "not pinned: "+treesDir+"/"+name)
			continue
		}
		if err := os.RemoveAll(filepath.Join(trees, name)); err != nil {
			return err
		}
		fmt.Fprintf(out, "vendor-substrate: removed %s/%s, which no cluster pins\n", treesDir, name)
	}
	if len(diffs) > 0 {
		return fmt.Errorf("%s is not holos-run/substrate at the pinned commits; run go generate ./...:\n  %s", treesDir, strings.Join(diffs, "\n  "))
	}
	if err := checkInputs(filepath.Join(root, filepath.FromSlash(inputDir)), pins); err != nil {
		return err
	}
	if check {
		for _, commit := range slices.Sorted(maps.Keys(pins)) {
			fmt.Fprintf(out, "vendor-substrate: %s/%s is holos-run/substrate at %s, for %s\n", treesDir, commit, commit, strings.Join(pins[commit], ", "))
		}
	}
	return nil
}

// fetch downloads the archive of the fork at commit and returns the files its
// tree holds, as collect does.
func fetch(ctx context.Context, commit string) (map[string][]byte, error) {
	body, err := substratesrc.Open(ctx, nil, commit)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return collect(body, commit)
}

// unpinned is the name of each entry in trees that is not the tree of a
// commit in pins, sorted, or none when trees does not exist. A file there,
// such as one left from when trees held a single tree, is not a tree.
func unpinned(trees string, pins map[string][]string) ([]string, error) {
	entries, err := os.ReadDir(trees)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if _, ok := pins[e.Name()]; ok && e.IsDir() {
			continue
		}
		names = append(names, e.Name())
	}
	return names, nil
}

// checkInputs fails when a commit in pins has no kustomization in dir, the
// substrate component's input, or when dir holds an input of a commit no
// cluster pins. The input is written by hand: a bump copies the input of the
// commit it replaces and adds or drops what the new commit changed.
func checkInputs(dir string, pins map[string][]string) error {
	var problems []string
	for _, commit := range slices.Sorted(maps.Keys(pins)) {
		if _, err := os.Stat(filepath.Join(dir, commit, "kustomization.yaml")); err != nil {
			problems = append(problems, fmt.Sprintf("%s pins %s, but %s/%s/kustomization.yaml is missing: copy the input of the commit it replaces, and add or drop what the new commit changed", strings.Join(pins[commit], ", "), commit, inputDir, commit))
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if _, ok := pins[e.Name()]; !ok {
			problems = append(problems, fmt.Sprintf("%s/%s is not the input of a commit a cluster pins: remove it", inputDir, e.Name()))
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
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
		err = fmt.Errorf("cue export ./pins -e pins in holos/ (holos/tools.sh installs cue): %w", err)
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return data, nil
}

// pinnedCommits maps each Substrate commit a cluster pins in pins, cue's JSON
// of the pins package's pins, to the sorted names of the clusters that pin
// it. A cluster with no substrate pin is left out, as
// platform/platform.cue leaves it out. A commit that is not a full commit SHA
// is an error, and so are pins that name no commit.
func pinnedCommits(pins []byte) (map[string][]string, error) {
	var clusters map[string]struct {
		Substrate struct {
			Commit string `json:"commit"`
		} `json:"substrate"`
	}
	if err := json.Unmarshal(pins, &clusters); err != nil {
		return nil, fmt.Errorf("the pins: %w", err)
	}
	byCommit := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(clusters)) {
		c := clusters[name].Substrate.Commit
		if c == "" {
			continue
		}
		if !substratesrc.ValidCommit(c) {
			return nil, fmt.Errorf("%s's substrate.commit %q is not a full commit SHA", name, c)
		}
		byCommit[c] = append(byCommit[c], name)
	}
	if len(byCommit) == 0 {
		return nil, errors.New("no cluster pins a Substrate commit")
	}
	return byCommit, nil
}

// sourceCommit is the commit -source fetches: the one cluster pins, or, with
// no cluster, the one every cluster pins. Clusters on different commits with
// no cluster are an error that names each.
func sourceCommit(pins map[string][]string, cluster string) (string, error) {
	if cluster != "" {
		for commit, names := range pins {
			if slices.Contains(names, cluster) {
				return commit, nil
			}
		}
		return "", fmt.Errorf("no cluster %s pins a Substrate commit", cluster)
	}
	if len(pins) == 1 {
		for commit := range pins {
			return commit, nil
		}
	}
	var each []string
	for _, c := range slices.Sorted(maps.Keys(pins)) {
		each = append(each, fmt.Sprintf("%s pins %s", strings.Join(pins[c], ", "), c))
	}
	return "", fmt.Errorf("the clusters pin more than one Substrate commit: %s; name one with -cluster", strings.Join(each, "; "))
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
// left empty. When the record changes, it removes the old one first and
// writes the new one last, so a run that fails part way leaves no record that
// claims a commit the files are not at, and the render refuses the tree.
func write(dir string, want map[string][]byte) error {
	have, err := readTree(dir)
	if err != nil {
		return err
	}
	record := filepath.Join(dir, recordFile)
	newRecord := !bytes.Equal(have[recordFile], want[recordFile])
	if _, ok := have[recordFile]; ok && newRecord {
		if err := os.Remove(record); err != nil {
			return err
		}
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			if err := os.Remove(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
				return err
			}
		}
	}
	for _, p := range slices.Sorted(maps.Keys(want)) {
		if p == recordFile {
			continue
		}
		if old, ok := have[p]; ok && bytes.Equal(old, want[p]) {
			continue
		}
		dst := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, want[p], 0o644); err != nil {
			return err
		}
	}
	if err := removeEmpty(dir); err != nil {
		return err
	}
	if newRecord {
		return os.WriteFile(record, want[recordFile], 0o644)
	}
	return nil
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
