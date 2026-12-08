package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// siteCUE is the directory of a site directory that holds its CUE files, laid
// out as the module is.
const siteCUE = "cue"

// site is a site directory's CUE files.
type site struct {
	dir   string   // the site's cue/, absolute and with its links resolved
	files []string // each *.cue file under dir, relative to it, slash-separated, sorted
}

// readSite lists the CUE files of the site in dir, every *.cue file under its
// cue/ at any depth, and leaves out any other file, such as a README, which
// the module may have at the same path. It refuses a site directory in the
// checkout whose root is top, and a CUE file that would replace a file of the
// module in holos, or anything under deploy/ or cue.mod/.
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
		if top == "deploy" || top == "cue.mod" {
			return fmt.Errorf("site file %s: a site adds CUE to the module, not to its %s/", path, top)
		}
		if d.IsDir() || filepath.Ext(rel) != ".cue" {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("site file %s: not a regular file", path)
		}
		if _, err := os.Lstat(filepath.Join(holos, filepath.FromSlash(rel))); err == nil {
			return fmt.Errorf("site file %s: the module has %s already; a site adds files and replaces none", path, rel)
		}
		s.files = append(s.files, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(s.files) == 0 {
		return nil, fmt.Errorf("site directory %s: no CUE file in its %s/", dir, siteCUE)
	}
	sort.Strings(s.files)
	return s, nil
}

// module makes dir a copy of the module in holos, every directory and regular
// file of it but deploy/, with the site's CUE files added. Nothing in dir is a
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
		case d.Type().IsRegular():
			return copyFile(path, dst)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range s.files {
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
