package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// siteCUE is the directory of a site directory that holds its CUE files, and
// the files they embed, laid out as the module is.
const siteCUE = "cue"

// siteReadme is the name of the one file a render leaves out of a site's
// files: the site's own notes, which the module often has at the same path.
const siteReadme = "README.md"

// site is the files a site directory adds to the module.
type site struct {
	dir     string   // the site's cue/, absolute and with its links resolved
	files   []string // each file taken from dir, relative to it, slash-separated, sorted
	readmes []string // each README.md left out, likewise
	// components are the site's own components, sorted: each directory
	// cue/components/<name>/ whose components/<name> the module does not
	// have.
	components []string
	// modules are the files that pin CUE modules, all of moduleFiles or none.
	// module.cue takes the place of the module's own.
	modules []string
}

// added is every file that the site adds to the module, or puts in the place of
// one of its files.
func (s *site) added() []string { return slices.Concat(s.files, s.modules) }

// siteComponent is the name of the site's own component that rel, a path
// under the site's cue/, is in, or empty: rel is components/<name>/..., and
// the module in holos has no components/<name>.
func siteComponent(rel, holos string) string {
	parts := strings.Split(rel, "/")
	if len(parts) < 3 || parts[0] != "components" {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(holos, "components", parts[1])); err == nil {
		return ""
	}
	return parts[1]
}

// readSite lists the files the site in dir adds to the module: every regular
// file under its cue/, at any depth, CUE or not. A CUE file may embed another,
// such as a text, a key or a claim's manifest, and one that is missing is not
// always an error: a glob may allow no match (allowEmptyGlob), and the render
// then drops what the file holds without a word. So readSite takes each file or
// refuses it by name, but for a README.md outside a component of the site's
// own, which it leaves out and lists in readmes. A component of the site's own,
// a directory cue/components/<name>/ the module does not have, is taken whole.
// It refuses a site directory in the checkout whose root is top, a file that is
// not regular, such as a link, a file that would replace a file of the module
// in holos, and anything under deploy/. Of cue.mod/ it takes moduleFiles, which
// it lists in modules, and refuses anything else.
func readSite(dir, holos, top string) (*site, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, fmt.Errorf("site directory %s: %w", dir, err)
	}
	if within(abs, top) {
		return nil, fmt.Errorf("--site-dir %s is in the git checkout %s; keep a site's values outside it, so none can be committed", dir, top)
	}
	cue := filepath.Join(abs, siteCUE)
	if cue, err = filepath.EvalSymlinks(cue); err != nil {
		return nil, fmt.Errorf("site directory %s: %w", dir, err)
	}
	if within(cue, top) {
		return nil, fmt.Errorf("%s is in the git checkout %s; keep a site's values outside it, so none can be committed", filepath.Join(dir, siteCUE), top)
	}
	s := &site{dir: cue}
	components := map[string]bool{}
	err = filepath.WalkDir(cue, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(cue, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		top, _, _ := strings.Cut(rel, "/")
		if top == "deploy" {
			return fmt.Errorf("site file %s: a site adds files to the module, not to its %s/", path, top)
		}
		if top == "cue.mod" && rel != top {
			if !slices.Contains(moduleFiles, rel) {
				return fmt.Errorf("site file %s: of cue.mod/ a site has only %s", path, strings.Join(moduleFiles, ", "))
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("site file %s: not a regular file", path)
			}
			s.modules = append(s.modules, rel)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		own := siteComponent(rel, holos)
		if own == "" && d.Name() == siteReadme {
			s.readmes = append(s.readmes, rel)
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("site file %s: not a regular file", path)
		}
		if _, err := os.Lstat(filepath.Join(holos, filepath.FromSlash(rel))); err == nil {
			return fmt.Errorf("site file %s: the module has %s already; a site adds files and replaces none", path, rel)
		}
		s.files = append(s.files, rel)
		if own != "" {
			components[own] = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(s.files, func(f string) bool { return filepath.Ext(f) == ".cue" }) {
		return nil, fmt.Errorf("site directory %s: no CUE file in its %s/", dir, siteCUE)
	}
	if err := checkModuleFiles(cue, s.modules); err != nil {
		return nil, err
	}
	sort.Strings(s.files)
	sort.Strings(s.readmes)
	for c := range components {
		s.components = append(s.components, c)
	}
	sort.Strings(s.components)
	return s, nil
}

// checkSiteComponents checks that the site's own components, the directories
// it adds under cue/components/, are exactly those it names: in listed, its
// site: components, which promote reads from the site commit, or as the
// component of an entry of registered, its site: registry, by the entry's name.
// A directory that neither names would never render, and a name with no
// directory would render the module's nothing. An entry may also name a
// component of the module in holos, for one more instance of it.
func checkSiteComponents(listed []string, registered map[string]string, own []string, holos string) error {
	named := map[string]bool{}
	for _, c := range listed {
		if named[c] {
			return fmt.Errorf("site: components names a component twice: %s", strings.Join(listed, ", "))
		}
		named[c] = true
		if !slices.Contains(own, c) {
			return fmt.Errorf("site: components names %s, but the site has no directory cue/components/%s/ of its own", c, c)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(registered)) {
		c := registered[name]
		named[c] = true
		if slices.Contains(own, c) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(holos, "components", filepath.FromSlash(c))); err != nil || !fi.IsDir() {
			return fmt.Errorf("site: registry: %s is the component %s, but neither the site nor the module has a directory components/%s/", name, c, c)
		}
	}
	for _, c := range own {
		if !named[c] {
			return fmt.Errorf("the site's cue/components/%s/ is a component of its own, which neither site: components nor site: registry names", c)
		}
	}
	return nil
}

// module makes dir a copy of the module in holos, every directory and regular
// file of it but deploy/, with the site's files added, and its module file in
// place of the module's when it pins modules. Nothing in dir is a
// link into holos, so nothing a render writes there, such as a chart holos
// pulls into a component's vendor/ for a version a site pins, reaches the
// checkout. A relative link within the module is copied as the same link,
// and any other link is refused. The module is about
// 30 MB without deploy/, which takes a moment to copy.
func (s *site) module(holos, dir string) error {
	err := filepath.WalkDir(holos, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(holos, path)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, rel)
		switch {
		case rel == "deploy":
			return filepath.SkipDir
		case d.IsDir():
			return os.MkdirAll(dst, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			if filepath.IsAbs(target) || !within(filepath.Join(filepath.Dir(rel), target), ".") {
				return fmt.Errorf("%s: a link out of the module or by an absolute path, which a write in its copy could follow into the checkout", path)
			}
			return os.Symlink(target, dst)
		case slices.Contains(s.modules, filepath.ToSlash(rel)):
			return nil // the site's own comes below
		case d.Type().IsRegular():
			return copyFile(path, dst)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range s.added() {
		dst := filepath.Join(dir, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(s.dir, filepath.FromSlash(f)), dst); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// checkoutRoot is the root of the git checkout dir is in, the nearest
// directory up from it that holds .git, a directory or, in a worktree, a
// file, with its links resolved.
func checkoutRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d, nil
		}
		if filepath.Dir(d) == d {
			return "", fmt.Errorf("%s is in no git checkout", dir)
		}
	}
}

// checkOut is --out, absolute and with its links resolved as far as it
// exists, when a render may write there: it is neither in the checkout nor
// holds it, and it does not exist, is empty, or holds a previous render, its
// manifest at its root, with no link anywhere in it.
func (r *renderer) checkOut(out string) (string, error) {
	abs, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	resolved, err := resolve(abs)
	if err != nil {
		return "", err
	}
	if within(resolved, r.top) {
		return "", fmt.Errorf("--out %s is in the git checkout %s; render a site outside it, so no site's render can be committed", out, r.top)
	}
	if within(r.top, resolved) {
		return "", fmt.Errorf("--out %s holds the git checkout %s; render a site into a directory of its own", out, r.top)
	}
	entries, err := os.ReadDir(resolved)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return resolved, nil
	case err != nil:
		return "", fmt.Errorf("--out %s: %w", out, err)
	case len(entries) == 0:
		return resolved, nil
	}
	if fi, err := os.Lstat(filepath.Join(resolved, manifestFile)); err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("--out %s is neither empty nor a previous render, with %s at its root; render into a new or empty directory", out, manifestFile)
	}
	err = filepath.WalkDir(resolved, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("--out %s holds a link, %s, which a render would write through; remove it", out, path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// resolve is path with the links of its longest existing prefix resolved,
// and the rest, which does not exist yet, appended.
func resolve(path string) (string, error) {
	var rest []string
	for p := path; ; p = filepath.Dir(p) {
		r, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(append([]string{r}, rest...)...), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		if filepath.Dir(p) == p {
			return "", err
		}
		rest = append([]string{filepath.Base(p)}, rest...)
	}
}

// within is whether path is dir or under it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
