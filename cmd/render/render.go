package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
)

// manifestFile is the list of the files a v1beta1 render wrote, at the root
// of its write-to directory, beside its checksum, manifestFile + ".sha256".
const manifestFile = "holos.manifest.json"

// renderer runs the steps of a render: the tools check, cue vet, holos render
// platform and the checks after it. Each step is a method, so a render with
// more passes, or one that packages its output, composes the same steps.
type renderer struct {
	holos  string   // the module in the checkout, absolute
	top    string   // the root of the git checkout holos is in, links resolved
	env    []string // the environment of every command
	stderr io.Writer

	// testCheckout renders artifacts from a checkout that may be shallow,
	// with changes git has not committed or files it ignores: a test's, in
	// CI's shallow clone or a checkout being changed, never a flag's.
	testCheckout bool

	// vetted skips the cue vet of the module: a test's second render of a
	// module its first vetted, never a flag's.
	vetted bool

	// tools checks the tools and returns the directory to put first on PATH,
	// or "" for none: toolsCheck, unless a test sets another.
	tools func(ctx context.Context, r *renderer) (string, error)
}

func newRenderer(holos string, stderr io.Writer) (*renderer, error) {
	abs, err := filepath.Abs(holos)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(abs, "tools.sh")); err != nil {
		return nil, fmt.Errorf("%s is not the platform's module: %w", holos, err)
	}
	top, err := checkoutRoot(abs)
	if err != nil {
		return nil, err
	}
	return &renderer{holos: abs, top: top, env: os.Environ(), stderr: stderr, tools: toolsCheck}, nil
}

// toolsCheck is render.sh's first step, tools.sh check, and the directory
// tools.sh bin names, where tools.sh installed the tools.
func toolsCheck(ctx context.Context, r *renderer) (string, error) {
	tools := filepath.Join(r.holos, "tools.sh")
	if err := r.command(ctx, r.holos, nil, tools, "check").Run(); err != nil {
		return "", errors.New("tools.sh check failed; nothing was rendered")
	}
	var bin bytes.Buffer
	c := r.command(ctx, r.holos, nil, tools, "bin")
	c.Stdout = &bin
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("tools.sh bin: %w", err)
	}
	return strings.TrimSpace(bin.String()), nil
}

// checkTools runs r.tools and puts the tools first on PATH, for holos too,
// which runs helm and kubectl itself.
func (r *renderer) checkTools(ctx context.Context) error {
	bin, err := r.tools(ctx, r)
	if err != nil {
		return err
	}
	if bin != "" {
		r.env = withPath(r.env, bin)
	}
	return nil
}

// withPath is env with dir first on PATH.
func withPath(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	path := dir
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = dir + string(os.PathListSeparator) + v
			continue
		}
		out = append(out, kv)
	}
	return append(out, "PATH="+path)
}

func (r *renderer) log(format string, args ...any) {
	fmt.Fprintf(r.stderr, "render: "+format+"\n", args...)
}

// command is name with args in dir, its output to r.stderr through paths, if
// it is not nil, which names a file of the temporary module by its source.
// PATH is r.env's: exec.Command looks name up in the process's own PATH, so a
// tool is found by its full path in r.env first. When ctx is done, as on an
// interrupt, the command gets SIGINT, and SIGKILL 10 seconds later.
func (r *renderer) command(ctx context.Context, dir string, paths *pathMap, name string, args ...string) *exec.Cmd {
	if !strings.ContainsRune(name, filepath.Separator) {
		if p, err := lookPath(r.env, name); err == nil {
			name = p
		}
	}
	c := exec.CommandContext(ctx, name, args...)
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGINT) }
	c.WaitDelay = 10 * time.Second
	c.Dir = dir
	c.Env = r.env
	var w io.Writer = r.stderr
	if paths != nil {
		w = paths.writer(r.stderr)
	}
	c.Stdout, c.Stderr = w, w
	return c
}

// lookPath finds name on env's PATH.
func lookPath(env []string, name string) (string, error) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			for _, d := range filepath.SplitList(v) {
				p := filepath.Join(d, name)
				if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
					return p, nil
				}
			}
		}
	}
	return "", exec.ErrNotFound
}

// runCommand runs a command made by command and flushes its rewritten output.
func (r *renderer) runCommand(c *exec.Cmd) error {
	err := c.Run()
	if f, ok := c.Stderr.(interface{ Flush() error }); ok {
		_ = f.Flush()
	}
	return err
}

// vet is dir's vet.sh: cue vet of every package, in a process of its own, so that
// its memory does not grow with the module. dir is the module or a copy of it
// with a site's files, and vet.sh vets the packages of the directory it is in.
func (r *renderer) vet(ctx context.Context, dir string, paths *pathMap) error {
	if r.vetted {
		return nil
	}
	r.log("cue vet of each package (vet.sh)")
	if err := r.runCommand(r.command(ctx, dir, paths, "bash", "vet.sh")); err != nil {
		return errors.New("cue vet failed; nothing was rendered")
	}
	return nil
}

// render is holos render platform in dir, with args.
func (r *renderer) render(ctx context.Context, dir string, paths *pathMap, args ...string) error {
	args = append([]string{"render", "platform"}, args...)
	r.log("holos %s", strings.Join(args, " "))
	if err := r.runCommand(r.command(ctx, dir, paths, "holos", args...)); err != nil {
		return errors.New("the render failed and pruned nothing; fix the error and render again")
	}
	return nil
}

// manifestPaths is the path of each entry of the manifest in dir.
func manifestPaths(dir string) (map[string]bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		return nil, err
	}
	var m struct {
		Entries []struct {
			Path string `json:"path"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, manifestFile), err)
	}
	paths := make(map[string]bool, len(m.Entries))
	for _, e := range m.Entries {
		paths[e.Path] = true
	}
	return paths, nil
}

// unmanaged is each of files, relative to dir, that is not the manifest or its
// checksum and that the manifest in dir does not list, sorted.
func unmanaged(dir string, files []string) ([]string, error) {
	listed, err := manifestPaths(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		if f == "" || strings.HasPrefix(f, manifestFile) || listed[f] {
			continue
		}
		out = append(out, f)
	}
	sort.Strings(out)
	return out, nil
}

// strayError names the files in a write-to directory that no render prunes.
func strayError(dir string, files []string) error {
	return fmt.Errorf("no component renders these files in %s, so no render prunes them; delete them, or make a component render them:\n%s",
		dir, strings.Join(files, "\n"))
}

// renderCheckout is render.sh: vet.sh and holos render platform in
// holos/, into deploy/, and the stray-file check, with git's list of the
// files in deploy/, tracked or not ignored.
func (r *renderer) renderCheckout(ctx context.Context) error {
	if err := r.checkTools(ctx); err != nil {
		return err
	}
	if err := r.vet(ctx, r.holos, nil); err != nil {
		return err
	}
	if err := r.render(ctx, r.holos, nil); err != nil {
		return err
	}
	deploy := filepath.Join(r.holos, "deploy")
	var ls bytes.Buffer
	c := r.command(ctx, deploy, nil, "git", "ls-files", "-z", "-co", "--exclude-standard", ".")
	c.Stdout = &ls
	if err := c.Run(); err != nil {
		return fmt.Errorf("git ls-files in %s: %w", deploy, err)
	}
	stray, err := unmanaged(deploy, strings.Split(ls.String(), "\x00"))
	if err != nil {
		return err
	}
	if len(stray) > 0 {
		return strayError("deploy/", stray)
	}
	r.log("rendered; git status shows what changed")
	return nil
}

// siteModule is a temporary copy of the module with a site's files, vetted,
// and the clusters the site lists. A render pass renders it; the module is
// removed by close.
type siteModule struct {
	tmp      string   // the temporary directory, removed by close
	dir      string   // the module, in tmp
	paths    *pathMap // maps a path in dir back to its source
	clusters []string // the clusters the site sets the values of
}

func (m *siteModule) close() error { return removeAll(m.tmp) }

// renderSite renders the clusters the site in siteDir lists, with its files,
// in a temporary copy of the module, into out, and checks that no
// file of theirs holds an example value. Every path is checked before the
// tools are.
func (r *renderer) renderSite(ctx context.Context, siteDir, out string) error {
	outAbs, err := r.checkOut(out)
	if err != nil {
		return err
	}
	site, err := readSite(siteDir, r.holos, r.top)
	if err != nil {
		return err
	}
	if err := r.checkTools(ctx); err != nil {
		return err
	}
	m, err := r.prepareSite(ctx, site)
	if err != nil {
		return err
	}
	defer m.close()
	if err := r.renderPass(ctx, m, outAbs); err != nil {
		return err
	}
	if err := r.checkRender(m, outAbs); err != nil {
		return err
	}
	r.log("rendered %s into %s", strings.Join(m.clusters, ", "), outAbs)
	return nil
}

// prepareSite copies the module and the site's files to a temporary
// directory, verifies the modules that the site pins, if it pins any, vets the
// copy, and reads the site's clusters.
func (r *renderer) prepareSite(ctx context.Context, s *site) (_ *siteModule, err error) {
	tmp, err := os.MkdirTemp("", "holos-render-")
	if err != nil {
		return nil, err
	}
	for _, f := range s.readmes {
		r.log("leaving out %s, a README", filepath.Join(s.dir, filepath.FromSlash(f)))
	}
	m := &siteModule{tmp: tmp, dir: filepath.Join(tmp, "holos")}
	defer func() {
		if err != nil {
			_ = m.close()
		}
	}()
	if err := s.module(r.holos, m.dir); err != nil {
		return nil, err
	}
	m.paths = newPathMap(m.dir, r.holos, s)
	if len(s.modules) > 0 {
		if err := r.useModules(ctx, s, tmp); err != nil {
			return nil, err
		}
	}
	if err := r.vet(ctx, m.dir, m.paths); err != nil {
		return nil, err
	}
	if len(s.modules) > 0 {
		r.closeRegistry()
	}
	if m.clusters, err = r.siteClusters(ctx, m.dir, m.paths, s.components); err != nil {
		return nil, err
	}
	return m, nil
}

// renderPass renders the site's clusters in m into out, which checkOut
// accepted.
func (r *renderer) renderPass(ctx context.Context, m *siteModule, out string) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	args := []string{"--write-to", out}
	for _, c := range m.clusters {
		args = append(args, "--selector", "cluster="+c)
	}
	return r.render(ctx, m.dir, m.paths, args...)
}

// checkRender is the checks after a render pass into out: every file there
// is in the manifest, the render has a tree for each of the site's clusters,
// and no file of those trees holds an example value.
func (r *renderer) checkRender(m *siteModule, out string) error {
	if err := checkManaged(out); err != nil {
		return err
	}
	return r.checkExamples(m.clusters, out)
}

// checkManaged is the stray-file check of a write-to directory outside git:
// every file under out but the manifest and its checksum is in the manifest.
func checkManaged(out string) error {
	var files []string
	err := filepath.WalkDir(out, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(out, path)
		files = append(files, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		return err
	}
	stray, err := unmanaged(out, files)
	if err != nil {
		return err
	}
	if len(stray) > 0 {
		return strayError(out, stray)
	}
	return nil
}

// checkExamples checks that the render in out has a tree for each of a
// site's clusters, and that no file of those trees holds an example value.
func (r *renderer) checkExamples(clusters []string, out string) error {
	var found []finding
	for _, c := range clusters {
		tree := filepath.Join(out, "clusters", c)
		if fi, err := os.Stat(tree); err != nil || !fi.IsDir() {
			return fmt.Errorf("site: clusters names %s, which the render wrote no tree for: %s", c, tree)
		}
		f, err := scanTree(tree)
		if err != nil {
			return err
		}
		found = append(found, f...)
	}
	if len(found) > 0 {
		for _, f := range found {
			fmt.Fprintln(r.stderr, f)
		}
		values := "example values"
		if len(found) == 1 {
			values = "example value"
		}
		return fmt.Errorf("%d %s in the render of %s, in %s: a public example the site's CUE leaves in place; set the site's own value",
			len(found), values, strings.Join(clusters, ", "), out)
	}
	return nil
}

// siteClusters is site.clusters of the module in dir: the clusters the site
// sets the values of, each a cluster of the platform. It checks too that
// site.components and site.registry name exactly own, the site's own
// components (checkSiteComponents), and warns where a cluster of the site
// takes a siteOnly entry of the registry that site.components leaves out
// (checkSiteOnlyTaken).
func (r *renderer) siteClusters(ctx context.Context, dir string, paths *pathMap, own []string) ([]string, error) {
	var stdout bytes.Buffer
	c := r.command(ctx, dir, paths, "cue", "export", ".", "--out", "json",
		"-e", `{listed: *site.clusters | [], defined: [for k, _ in clusters {k}], components: *site.components | [], registered: {for k, v in site.registry {(k): v.component}}, warnings: Warnings, siteOnly: {for k, v in clusterRegistry {(k): [for C in v if C.siteOnly {C.name}]}}}`)
	c.Stdout = &stdout
	if err := r.runCommand(c); err != nil {
		return nil, fmt.Errorf("reading site.clusters: %w", err)
	}
	var v struct {
		Listed     []string            `json:"listed"`
		Defined    []string            `json:"defined"`
		Components []string            `json:"components"`
		Registered map[string]string   `json:"registered"`
		Warnings   []string            `json:"warnings"`
		SiteOnly   map[string][]string `json:"siteOnly"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &v); err != nil {
		return nil, fmt.Errorf("reading site.clusters: %w", err)
	}
	if err := checkSiteComponents(v.Components, v.Registered, own, r.holos); err != nil {
		return nil, err
	}
	clusters, err := checkSiteClusters(v.Listed, v.Defined)
	if err != nil {
		return nil, err
	}
	// What the platform warns of and still renders (warnings.cue).
	for _, w := range v.Warnings {
		fmt.Fprintf(r.stderr, "render: warning: %s\n", w)
	}
	// A site that leaves out a siteOnly entry its cluster takes still
	// renders, such as examples/site, which no private component of the
	// garage's belongs in: the warning says what the render drops, and
	// promote refuses the render, whose Application leaves that entry's
	// sync wave unused, so the cluster keeps what it runs.
	if err := checkSiteOnlyTaken(clusters, v.Components, v.SiteOnly); err != nil {
		fmt.Fprintf(r.stderr, "render: warning: %v\n", err)
	}
	return clusters, nil
}

// checkSiteOnlyTaken is an error for a site whose cluster takes a siteOnly entry of
// the registry, taken[cluster], that listed, the site's site: components,
// leaves out. The platform renders such an entry only where the site lists
// it (Rendered, registry.cue), so without the refusal the site's render would
// drop the component and its Application, and Argo CD would stop managing
// what it deployed. That is what a distro would do that marks a component
// siteOnly, or names a new one on a cluster, before the site adds it. The
// render warns of it, and promote refuses such a render, whose Applications
// leave the entry's sync wave unused below the last (cmd/promote), so the
// cluster keeps what it runs until the site catches up.
func checkSiteOnlyTaken(clusters, listed []string, taken map[string][]string) error {
	for _, c := range clusters {
		for _, n := range taken[c] {
			if !slices.Contains(listed, n) {
				return fmt.Errorf("cluster %s takes %s, a site's own component (siteOnly, registry.cue), which the site's site: components does not list: the render would drop it from %s; add its directory cue/components/%s/ to the site and list it", c, n, c, n)
			}
		}
	}
	return nil
}

// checkSiteClusters is listed, the site's clusters, when it names at least one
// cluster, each of defined and none twice.
func checkSiteClusters(listed, defined []string) ([]string, error) {
	if len(listed) == 0 {
		return nil, errors.New(`the site lists no cluster: a file of package holos in its cue/ says which clusters it sets the values of, as site: clusters: ["<cluster>"]`)
	}
	known := map[string]bool{}
	for _, d := range defined {
		known[d] = true
	}
	seen := map[string]bool{}
	for _, c := range listed {
		if !known[c] {
			return nil, fmt.Errorf("site: clusters names %s, which is not a cluster of the platform", c)
		}
		if seen[c] {
			return nil, fmt.Errorf("site: clusters names %s twice", c)
		}
		seen[c] = true
	}
	return listed, nil
}
