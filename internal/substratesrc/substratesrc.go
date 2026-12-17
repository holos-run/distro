// Package substratesrc fetches the source of holos-run/substrate, the fork of
// Agent Substrate the platform runs, at a commit: GitHub's archive of the
// commit, read as a tar stream. cmd/vendor-substrate takes the few files the
// platform reads into holos/vendor/substrate/<commit>/, and cmd/tidepool
// extracts the whole tree into the user's cache to build ate-setup and
// kubectl-ate.
//
// The fork's module path, go.ate.dev/substrate, is a vanity path that
// resolves to upstream, so go mod download cannot fetch the fork; the archive
// is GitHub's, by commit.
//
// What is fetched is trusted as far as TLS to codeload.github.com and the
// commit GitHub writes into the archive's global header, which Walk checks.
// No content hash is checked: there is none to check against before the files
// are vendored, and the cache is not checked again once it is complete.
// cmd/vendor-substrate records each vendored file's sha256, so a change to a
// vendored file shows in review.
package substratesrc

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Repository is the fork the platform runs.
const Repository = "https://github.com/holos-run/substrate"

var commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ValidCommit is whether commit is a full commit SHA, the only form a pin
// takes: a branch moves and a tag can be moved.
func ValidCommit(commit string) bool { return commitRE.MatchString(commit) }

// ArchiveURL is GitHub's gzipped tar archive of the fork at commit.
func ArchiveURL(commit string) string {
	return "https://codeload.github.com/holos-run/substrate/tar.gz/" + commit
}

// Open downloads the archive of the fork at commit, gzipped, with client, or
// http.DefaultClient when it is nil. The caller closes it.
func Open(ctx context.Context, client *http.Client, commit string) (io.ReadCloser, error) {
	if !ValidCommit(commit) {
		return nil, fmt.Errorf("substrate commit %q is not a full commit SHA", commit)
	}
	if client == nil {
		client = http.DefaultClient
	}
	url := ArchiveURL(commit)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

// Entry is one file, directory or symbolic link of the archive.
type Entry struct {
	// Path is the entry's path from the fork's root, slash separated, without
	// the archive's top directory.
	Path string
	// Type is tar.TypeReg, tar.TypeDir or tar.TypeSymlink.
	Type byte
	// Mode is the entry's permission bits.
	Mode fs.FileMode
	// Link is a symbolic link's target.
	Link string
}

// Walk reads a gzipped archive of the fork at commit from r and calls fn for
// each file, directory and symbolic link, in the archive's order, with a
// regular file's contents in body. GitHub writes the commit into the
// archive's global header; Walk refuses an archive of any other commit, one
// without it, and any entry outside the one top directory or of another
// type.
func Walk(r io.Reader, commit string, fn func(e Entry, body io.Reader) error) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("the archive of %s: %w", commit, err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	var top string
	seenCommit := false
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return fmt.Errorf("the archive of %s: %w", commit, err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			if got := h.PAXRecords["comment"]; got != commit {
				return fmt.Errorf("the archive of %s is of commit %q", commit, got)
			}
			seenCommit = true
			continue
		}
		if !seenCommit {
			return fmt.Errorf("the archive of %s does not name its commit before %s", commit, h.Name)
		}
		name := strings.TrimSuffix(h.Name, "/")
		first, rest, _ := strings.Cut(name, "/")
		if top == "" {
			top = first
		}
		if first != top || first == "" {
			return fmt.Errorf("the archive of %s has %s outside its top directory %s", commit, h.Name, top)
		}
		if rest == "" {
			continue
		}
		if !fs.ValidPath(rest) {
			return fmt.Errorf("the archive of %s has an invalid path %s", commit, h.Name)
		}
		e := Entry{Path: rest, Type: h.Typeflag, Mode: h.FileInfo().Mode().Perm(), Link: h.Linkname}
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeDir:
		case tar.TypeSymlink:
			target := path.Join(path.Dir(rest), h.Linkname)
			if path.IsAbs(h.Linkname) || !fs.ValidPath(target) {
				return fmt.Errorf("the archive of %s links %s outside the tree, to %s", commit, rest, h.Linkname)
			}
		default:
			return fmt.Errorf("the archive of %s has %s of type %q", commit, h.Name, h.Typeflag)
		}
		if err := fn(e, tr); err != nil {
			return err
		}
	}
	if !seenCommit {
		return fmt.Errorf("the archive of %s does not name its commit", commit)
	}
	return nil
}

// Extract writes the archive of the fork at commit, read from r, into dir,
// which must not exist yet. Every write goes through an os.Root of dir, so
// nothing is written outside it: a path that resolves outside, through a
// symbolic link the archive made or any other way, is an error.
func Extract(r io.Reader, commit, dir string) error {
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	return Walk(r, commit, func(e Entry, body io.Reader) error {
		name := filepath.FromSlash(e.Path)
		if parent := filepath.Dir(name); parent != "." {
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return err
			}
		}
		switch e.Type {
		case tar.TypeDir:
			return root.MkdirAll(name, 0o755)
		case tar.TypeSymlink:
			return root.Symlink(e.Link, name)
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, e.Mode|0o200)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, body); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
}

// completeFile marks a tree in the cache whose extraction finished: Cache
// writes it, holding the commit, last, before it renames the tree into place.
const completeFile = ".holos-substrate-complete"

// CacheDir is where Cache keeps the fork's tree at commit:
// holos/substrate/<commit> in the user's cache directory.
func CacheDir(commit string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "holos", "substrate", commit), nil
}

// Cache returns the directory that holds the fork's whole tree at commit,
// CacheDir's, and downloads and extracts it first when it is not there. It
// extracts into a temporary directory beside it, writes completeFile with the
// commit last, and renames the tree into place. A directory there without a
// completeFile that names commit, such as one a failed run left part way, is
// removed and fetched again.
func Cache(ctx context.Context, client *http.Client, commit string) (string, error) {
	if !ValidCommit(commit) {
		return "", fmt.Errorf("substrate commit %q is not a full commit SHA", commit)
	}
	dir, err := CacheDir(commit)
	if err != nil {
		return "", err
	}
	if complete(dir, commit) {
		return dir, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), commit+".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	body, err := Open(ctx, client, commit)
	if err != nil {
		return "", err
	}
	defer body.Close()
	tree := filepath.Join(tmp, "tree")
	if err := Extract(body, commit, tree); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(tree, completeFile), []byte(commit+"\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tree, dir); err != nil {
		// Another run may have put it there first.
		if complete(dir, commit) {
			return dir, nil
		}
		return "", err
	}
	return dir, nil
}

// complete is whether dir is a tree Cache finished, at commit.
func complete(dir, commit string) bool {
	data, err := os.ReadFile(filepath.Join(dir, completeFile))
	return err == nil && string(data) == commit+"\n"
}
