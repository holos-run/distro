package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// upstreamURL and upstreamRevision are holos-run/distro's main, the source of
// the committed render (upstream, holos/argocd.cue). A clone of upstream
// itself on main needs no fork.cue.
const (
	upstreamURL      = "https://github.com/holos-run/distro.git"
	upstreamRevision = "main"
)

// forkFile is where the fork's URL and branch live, beside argocd.cue.
const forkFile = "holos/fork.cue"

// errPush stops a run that needs a commit or a push from the newcomer.
var errPush = errors.New("commit and push the render, then run the same command again")

var (
	// scpLike is git's scp-like syntax, user@host:path.
	scpLike = regexp.MustCompile(`^(?:[A-Za-z0-9._~-]+@)?([A-Za-z0-9.-]+):([^/].*)$`)
	// branchName is a branch fork.cue may name: what git allows, kept to
	// characters that need no quoting in CUE or the shell.
	branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// forkURL is the HTTPS URL Argo CD reads a clone's origin at, anonymously:
// an SSH origin, git@github.com:owner/distro.git or
// ssh://git@github.com/owner/distro, becomes https://github.com/owner/distro.git,
// and the user and password of an HTTPS origin are dropped, since the URL is
// committed and Argo CD needs no credential for a public fork.
func forkURL(origin string) (string, error) {
	origin = strings.TrimSpace(origin)
	var host, path string
	if m := scpLike.FindStringSubmatch(origin); m != nil && !strings.Contains(origin, "://") {
		host, path = m[1], m[2]
	} else {
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("origin %q is not a URL Argo CD can read; set it to your fork on GitHub, such as https://github.com/<you>/distro.git", redact(origin))
		}
		switch u.Scheme {
		case "https", "ssh", "git", "git+ssh", "ssh+git", "http":
		default:
			return "", fmt.Errorf("origin %q: Argo CD reads a fork over HTTPS; set origin to your fork on GitHub, such as https://github.com/<you>/distro.git", redact(origin))
		}
		host, path = u.Hostname(), u.Path
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	if host == "" || path == "" || strings.ContainsAny(path, " \"\\") {
		return "", fmt.Errorf("origin %q names no repository", redact(origin))
	}
	return "https://" + strings.ToLower(host) + "/" + path + ".git", nil
}

// forkCUE is fork.cue for a fork at url following revision, or "" when the
// clone is upstream's own main, whose committed render needs none.
func forkCUE(url, revision string) string {
	if strings.EqualFold(url, upstreamURL) && revision == upstreamRevision {
		return ""
	}
	return fmt.Sprintf(`// fork.cue is the repository and branch Argo CD on a laptop cluster syncs
// from, this clone's origin on GitHub (fork, argocd.cue). tidepool.sh up
// writes it from git remote get-url origin and the branch checked out; it is
// committed, since the render Argo CD syncs is made from it.
package holos

fork: {
	repoURL:        %q
	targetRevision: %q
}
`, url, revision)
}

// writeFork makes fork.cue say content, removing it for "", and reports
// whether it changed.
func writeFork(repo, content string) (bool, error) {
	path := filepath.Join(repo, forkFile)
	have, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	switch {
	case content == "" && !exists:
		return false, nil
	case content == "":
		return true, os.Remove(path)
	case exists && bytes.Equal(have, []byte(content)):
		return false, nil
	}
	return true, os.WriteFile(path, []byte(content), 0o644)
}

// fork is step 2: it writes fork.cue from the clone's origin and branch,
// renders, and stops with errPush unless the render is committed and the
// fork's branch on GitHub holds this render of the cluster, since that, and
// not the working tree, is what Argo CD syncs.
func (u *up) fork(ctx context.Context) error {
	origin, err := u.output(ctx, Cmd{Name: "git", Args: []string{"remote", "get-url", "origin"}})
	if err != nil {
		return fmt.Errorf("the clone has no origin: %w; clone your fork of holos-run/distro, or git remote add origin https://github.com/<you>/distro.git", err)
	}
	repoURL, err := forkURL(origin)
	if err != nil {
		return err
	}
	revision := u.revision
	if revision == "" {
		branch, err := u.output(ctx, Cmd{Name: "git", Args: []string{"symbolic-ref", "--short", "-q", "HEAD"}})
		if err != nil || branch == "" {
			return errors.New("no branch is checked out: check out the branch Argo CD is to follow, such as main, or pass -revision")
		}
		revision = branch
	}
	if !branchName.MatchString(revision) || strings.Contains(revision, "..") {
		return fmt.Errorf("branch %q: want letters, digits, '.', '_', '-' and '/'", revision)
	}
	content := forkCUE(repoURL, revision)
	changed, err := writeFork(u.repo, content)
	if err != nil {
		return err
	}
	upstream := strings.EqualFold(repoURL, upstreamURL)
	switch {
	case content == "":
		u.logf("Argo CD syncs %s at %s, signed, as the committed render does: no fork.cue", repoURL, revision)
	case changed:
		u.logf("wrote %s: Argo CD syncs %s at %s, with no signature check", forkFile, repoURL, revision)
	default:
		u.logf("%s: Argo CD syncs %s at %s, with no signature check", forkFile, repoURL, revision)
	}
	if upstream && content != "" {
		u.logf(`WARNING: origin is holos-run/distro itself, not a fork, and the branch is %s, not main.
WARNING: %s points tidepool at holos-run/distro %s with no signature check.
WARNING: It must never reach holos-run/distro's main, whose CI refuses it.
WARNING: A newcomer forks holos-run/distro on GitHub and sets origin to the fork:
WARNING:   git remote set-url origin https://github.com/<you>/distro.git`, revision, forkFile, revision)
	}
	// push is the advice that ends in a push, which is never to
	// holos-run/distro: there it keeps the lines before the push, such as
	// the commit of the render, and says why the push is left out.
	push := func(lines ...string) string {
		if !upstream {
			return "\n  " + strings.Join(lines, "\n  ") + "\n\nthen run " + u.upCommand() + " again."
		}
		never := "origin is holos-run/distro, which this command never tells you to push to: fork it on GitHub, set origin to the fork with git remote set-url origin https://github.com/<you>/distro.git, and run " + u.upCommand() + " again. A maintainer who means holos-run/distro's branch " + revision + " to carry the render pushes that branch by hand, never main."
		var local []string
		for _, l := range lines {
			if !strings.HasPrefix(l, "git push") {
				local = append(local, l)
			}
		}
		if len(local) == 0 {
			return never
		}
		return "\n  " + strings.Join(local, "\n  ") + "\n\n" + never
	}

	// from is what the commit of the render says the cluster syncs.
	from := "my fork"
	if upstream {
		from = "holos-run/distro " + revision
	}

	u.logf("rendering the platform (holos/render.sh)")
	if err := u.x.Run(ctx, Cmd{Name: filepath.Join(u.repo, "holos", "render.sh")}); err != nil {
		return err
	}
	status, err := u.output(ctx, Cmd{Name: "git", Args: []string{"status", "--porcelain", "--", forkFile, "holos/deploy"}})
	if err != nil {
		return err
	}
	if status != "" {
		u.logf("the render changed:\n%s", indent(status))
		then := "commit the render and push it"
		if upstream {
			then = "commit the render"
		}
		u.logf("Argo CD on %s syncs %s at %s, not this working tree, so %s:\n%s", u.cluster, repoURL, revision, then,
			push("git add "+forkFile+" holos/deploy", `git commit -m "Sync `+u.cluster+` from `+from+`"`, "git push origin HEAD:"+revision))
		return errPush
	}

	// Argo CD reads repoURL anonymously over HTTPS, so the check does too,
	// rather than through origin, which may be SSH with this machine's keys
	// or an SSH host alias.
	anon := func(args ...string) Cmd {
		return Cmd{Name: "git", Args: append([]string{"-c", "credential.helper="}, args...), Env: []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true"}}
	}
	if _, err := u.x.Output(ctx, anon("ls-remote", "--exit-code", repoURL, "refs/heads/"+revision)); err != nil {
		if exitCode(err) == 2 {
			u.logf("%s has no branch %s yet; push this clone's:\n%s", repoURL, revision, push("git push origin HEAD:"+revision))
			return errPush
		}
		return fmt.Errorf(`Argo CD could not read %s: git ls-remote, anonymously over HTTPS, failed: %w
Is the fork public, and is the host right? Argo CD reads it with no credential.
origin is %s; an SSH host alias from ~/.ssh/config, such as git@github-work:<you>/distro.git,
gives a URL whose host is the alias: set origin to the fork's real URL,
such as https://github.com/<you>/distro.git`, repoURL, err, redact(origin))
	}
	if _, err := u.x.Output(ctx, anon("fetch", "--quiet", repoURL, "refs/heads/"+revision)); err != nil {
		return fmt.Errorf("fetching %s %s: %w", repoURL, revision, err)
	}
	tree := "holos/deploy/clusters/" + u.cluster
	if _, err := u.output(ctx, Cmd{Name: "git", Args: []string{"diff", "--quiet", "FETCH_HEAD", "HEAD", "--", forkFile, tree}}); err == nil {
		u.logf("%s at %s holds this render of %s", repoURL, revision, u.cluster)
		return nil
	}
	ancestor := func(a, b string) bool {
		_, err := u.x.Output(ctx, Cmd{Name: "git", Args: []string{"merge-base", "--is-ancestor", a, b}})
		return err == nil
	}
	switch {
	case ancestor("HEAD", "FETCH_HEAD"):
		u.logf(`%s at %s is ahead of this clone, and its render of %s differs from this one: bring the clone up to date, then run %s again:

  git pull --ff-only origin %s`, repoURL, revision, u.cluster, u.upCommand(), revision)
	case ancestor("FETCH_HEAD", "HEAD"):
		u.logf("%s at %s does not hold this clone's render of %s, which Argo CD would sync; push it:\n%s", repoURL, revision, u.cluster, push("git push origin HEAD:"+revision))
	default:
		u.logf("%s at %s and this clone have diverged, and their renders of %s differ: rebase this clone on it, render, and push:\n%s", repoURL, revision, u.cluster,
			push("git pull --rebase origin "+revision, "holos/render.sh", "git push origin HEAD:"+revision))
	}
	return errPush
}

// exitCode is a failed program's exit status, or -1.
func exitCode(err error) int {
	var e interface{ ExitCode() int }
	if errors.As(err, &e) {
		return e.ExitCode()
	}
	return -1
}

// userinfo is the user and password of a URL.
var userinfo = regexp.MustCompile(`://[^/@]*@`)

// redact drops the user and password from an origin before it is printed.
func redact(origin string) string { return userinfo.ReplaceAllString(origin, "://***@") }

func indent(s string) string {
	return "  " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n  ")
}
