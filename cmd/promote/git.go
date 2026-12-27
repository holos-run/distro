package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// checkout is the git checkout the promote step reads: the commits, main,
// and, at main's head, the keys.
type checkout struct {
	top    string // the checkout's root
	prefix string // the CUE module's path from the root, slash-separated, ending in a slash: holos/
}

// openCheckout is the git checkout holding the CUE module at holos.
func openCheckout(ctx context.Context, holos string) (*checkout, error) {
	c := &checkout{top: holos}
	top, err := c.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%s is not in a git checkout: %w", holos, err)
	}
	prefix, err := c.git(ctx, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	c.top = strings.TrimSpace(top)
	c.prefix = strings.TrimSpace(prefix)
	if c.prefix == "" {
		return nil, fmt.Errorf("%s is the checkout's root, not the CUE module in it", holos)
	}
	shallow, err := c.git(ctx, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(shallow) == "true" {
		return nil, fmt.Errorf("%s is a shallow clone: whether a commit is on main, and its number of commits, are not known; fetch its history with git fetch --unshallow", c.top)
	}
	return c, nil
}

// git runs git in the checkout and returns its stdout; an error carries its
// stderr.
func (c *checkout) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = c.top
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return stdout.String(), fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return stdout.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, msg)
	}
	return stdout.String(), nil
}

// commitOf resolves ref to a full commit hash.
func (c *checkout) commitOf(ctx context.Context, ref string) (string, error) {
	out, err := c.git(ctx, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%s is not a commit in %s; fetch it: %w", ref, c.top, err)
	}
	return strings.TrimSpace(out), nil
}

// objectOf is the hash of the git object, a tree or a blob, at path from the
// checkout's root in the commit rev.
func (c *checkout) objectOf(ctx context.Context, rev, path string) (string, error) {
	out, err := c.git(ctx, "rev-parse", "--verify", "--end-of-options", rev+":"+path)
	if err != nil {
		return "", fmt.Errorf("%s holds no %s: %w", short(rev), path, err)
	}
	return strings.TrimSpace(out), nil
}

// show is a file's bytes at a commit, by its path from the module's root.
func (c *checkout) show(ctx context.Context, rev, file string) ([]byte, error) {
	out, err := c.git(ctx, "show", rev+":"+c.prefix+file)
	if err != nil {
		return nil, err
	}
	return []byte(out), nil
}

// list is the files of a directory at a commit, by their paths from the
// module's root.
func (c *checkout) list(ctx context.Context, rev, dir string) ([]string, error) {
	out, err := c.git(ctx, "ls-tree", "--name-only", rev, "--", c.prefix+dir+"/")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			files = append(files, strings.TrimPrefix(l, c.prefix))
		}
	}
	return files, nil
}

// expectedTag is the tag cmd/render gives a render of rev: git rev-list
// --count in eight digits, the committer time in UTC, and the first 12 hex
// digits (cmd/render, artifactTag). With a site, the site commit's count
// follows the distro's after a dot, and its first 12 hex digits come last,
// both read from site, the site's checkout:
//
//	<count>-<time>-<revision>
//	<count>.<site count>-<time>-<revision>-<site revision>
func (c *checkout) expectedTag(ctx context.Context, rev string, site *checkout, siteRev string) (string, error) {
	out, err := c.git(ctx, "log", "-1", "--format=%ct", rev)
	if err != nil {
		return "", err
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64)
	if err != nil {
		return "", fmt.Errorf("the committer time of %s: %w", rev, err)
	}
	count, err := c.count(ctx, rev)
	if err != nil {
		return "", err
	}
	tag := fmt.Sprintf("%08d", count)
	if site != nil {
		sc, err := site.count(ctx, siteRev)
		if err != nil {
			return "", fmt.Errorf("the site's %w", err)
		}
		tag += fmt.Sprintf(".%08d", sc)
	}
	tag += "-" + time.Unix(secs, 0).UTC().Format("20060102T150405Z") + "-" + rev[:12]
	if site != nil {
		tag += "-" + siteRev[:12]
	}
	return tag, nil
}

// count is the number of commits in rev's history.
func (c *checkout) count(ctx context.Context, rev string) (int, error) {
	out, err := c.git(ctx, "rev-list", "--count", rev)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("commit count of %s: %w", rev, err)
	}
	return n, nil
}

// openSiteCheckout is the git checkout of a site directory's repository at
// dir, its root: a full clone, with the site's main fetched. Only git
// objects are read from it.
func openSiteCheckout(ctx context.Context, dir string) (*checkout, error) {
	c := &checkout{top: dir}
	top, err := c.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("the site checkout %s is not a git checkout: %w", dir, err)
	}
	c.top = strings.TrimSpace(top)
	shallow, err := c.git(ctx, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(shallow) == "true" {
		return nil, fmt.Errorf("the site checkout %s is a shallow clone: whether a commit is on its main, and its number of commits, are not known; fetch its history with git fetch --unshallow", c.top)
	}
	return c, nil
}

// keyID is a long key ID, or a fingerprint, as signing-keys/ names a file.
var keyID = regexp.MustCompile(`^([0-9A-F]{16}|[0-9A-F]{40})$`)

// firstParent is the commits on the first-parent line of rev: for main, the
// commits that were main's head, each merge and each direct push, and not
// the commits of a branch merged into it.
func (c *checkout) firstParent(ctx context.Context, rev string) (map[string]bool, error) {
	out, err := c.git(ctx, "rev-list", "--first-parent", rev)
	if err != nil {
		return nil, err
	}
	line := map[string]bool{}
	for _, r := range strings.Fields(out) {
		line[r] = true
	}
	return line, nil
}

// remoteMain is the commit refs/heads/main names in the repository at url.
func (c *checkout) remoteMain(ctx context.Context, url string) (string, error) {
	out, err := c.git(ctx, "ls-remote", "--exit-code", "--end-of-options", url, "refs/heads/main")
	if err != nil {
		return "", err
	}
	f := strings.Fields(out)
	if len(f) != 2 || !hexRevision.MatchString(f[0]) {
		return "", fmt.Errorf("git ls-remote %s refs/heads/main: %q", url, out)
	}
	return f[0], nil
}

// isAncestor reports whether a is b or one of its ancestors.
func (c *checkout) isAncestor(ctx context.Context, a, b string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", a, b)
	cmd.Dir = c.top
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	default:
		return false, fmt.Errorf("git merge-base --is-ancestor %s %s: %w: %s", a, b, err, strings.TrimSpace(stderr.String()))
	}
}

// signingKeysDir is the directory of the public keys commits are signed
// with, from the module's root (holos/README.md, Signed commits).
const signingKeysDir = "signing-keys"

// verifyCommit checks that rev is signed by a key in signing-keys/ as main
// holds it, at mainRev: the maintainer's key, or GitHub's web-flow key, which
// signs a merge made in GitHub's UI. It imports those keys alone into an
// empty keyring, runs git verify-commit --raw, and takes the signature only
// on GOODSIG and a VALIDSIG whose primary key is one of them. It returns the
// signing key's fingerprint.
func (c *checkout) verifyCommit(ctx context.Context, mainRev, rev string) (string, error) {
	return c.verifyCommitIn(ctx, c.top, mainRev, rev)
}

// verifyCommitIn is verifyCommit of rev, a commit of the git checkout at
// dir, such as the site's, with the keys in signing-keys/ as main holds it
// in this checkout, at mainRev: the same keys sign the distro and the site.
func (c *checkout) verifyCommitIn(ctx context.Context, dir, mainRev, rev string) (string, error) {
	files, err := c.list(ctx, mainRev, signingKeysDir)
	if err != nil {
		return "", err
	}
	home, err := os.MkdirTemp("", "promote-gpg-")
	if err != nil {
		return "", err
	}
	defer func() {
		// gpg may have started an agent or keyboxd for the keyring.
		_ = exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
		_ = os.RemoveAll(home)
	}()
	if err := os.Chmod(home, 0o700); err != nil {
		return "", err
	}
	env := []string{"GNUPGHOME=" + home}
	var ids []string
	for _, f := range files {
		if path.Ext(f) != ".asc" {
			continue
		}
		data, err := c.show(ctx, mainRev, f)
		if err != nil {
			return "", err
		}
		file := filepath.Join(home, path.Base(f))
		if err := os.WriteFile(file, data, 0o600); err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, "gpg", "--batch", "--quiet", "--import", file)
		cmd.Env = append(os.Environ(), env...)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("importing %s%s: %w: %s", c.prefix, f, err, strings.TrimSpace(string(out)))
		}
		id := strings.ToUpper(strings.TrimSuffix(path.Base(f), ".asc"))
		if !keyID.MatchString(id) {
			return "", fmt.Errorf("%s%s is not named <long key ID>.asc", c.prefix, f)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("main, at %s, has no key in %s%s/", mainRev, c.prefix, signingKeysDir)
	}
	// --raw writes gpg's status lines to stderr; git fails on a bad or
	// missing signature, and passes on a good one by a key the keyring does
	// not trust, so the status lines decide.
	cmd := exec.CommandContext(ctx, "git", "-c", "gpg.format=openpgp", "-c", "gpg.program=gpg", "verify-commit", "--raw", rev)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	runErr := cmd.Run()
	return checkStatus(stderr.String(), ids, runErr)
}

// checkStatus reads gpg's status lines for a commit's signature. It passes
// only on GOODSIG and VALIDSIG, with no BADSIG, ERRSIG, EXPSIG, EXPKEYSIG or
// REVKEYSIG, and a primary key whose fingerprint ends in one of ids, the long
// key IDs of the committed keys.
func checkStatus(status string, ids []string, runErr error) (string, error) {
	var good bool
	var primary string
	sc := bufio.NewScanner(strings.NewReader(status))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || f[0] != "[GNUPG:]" {
			continue
		}
		switch f[1] {
		case "GOODSIG":
			good = true
		case "VALIDSIG":
			// VALIDSIG <fpr> <date> <ts> <expire> <version> <reserved>
			// <pubkey-algo> <hash-algo> <sig-class> <primary-fpr>
			if len(f) >= 12 {
				primary = f[11]
			} else if len(f) >= 3 {
				primary = f[2]
			}
		case "BADSIG", "ERRSIG", "EXPSIG", "EXPKEYSIG", "REVKEYSIG":
			if f[1] == "ERRSIG" && len(f) >= 8 && f[7] == "9" {
				return "", fmt.Errorf("signed by key %s, which is not in %s/", f[2], signingKeysDir)
			}
			return "", fmt.Errorf("the signature is not good: %s", strings.Join(f[1:], " "))
		}
	}
	if !good || primary == "" {
		if strings.TrimSpace(status) == "" {
			return "", errors.New("the commit is not signed")
		}
		if runErr != nil {
			return "", fmt.Errorf("the signature does not verify: %v: %s", runErr, strings.TrimSpace(status))
		}
		return "", fmt.Errorf("no good signature: %s", strings.TrimSpace(status))
	}
	for _, id := range ids {
		if keyID.MatchString(id) && strings.HasSuffix(strings.ToUpper(primary), id) {
			return primary, nil
		}
	}
	return "", fmt.Errorf("signed by %s, which is not in %s/", primary, signingKeysDir)
}
