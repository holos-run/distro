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
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// A site pins CUE modules, such as the packages of packages.holos.run, in
// three files below its cue/. moduleFile is the module's own cue.mod/module.cue
// with the site's deps added, keysFile the public keys that the site trusts to
// sign them, and sumFile the digest and the content hash of each module, which
// holos module check writes.
const (
	moduleFile = "cue.mod/module.cue"
	sumFile    = "cue.mod/holos.sum"
	keysFile   = "cue.mod/holos.keys"
)

var moduleFiles = []string{sumFile, keysFile, moduleFile}

// moduleRegistry is where a render gets modules from, unless CUE_REGISTRY names
// another registry, such as a mirror.
const moduleRegistry = "packages.holos.run=quay.io/holos-run"

// cacheDir is CUE's cache in the temporary directory of a render, beside the
// copy of the module.
const cacheDir = "cue-cache"

// checkModuleFiles checks that a site with any of moduleFiles has them all.
func checkModuleFiles(dir string, files []string) error {
	if len(files) == 0 {
		return nil
	}
	for _, f := range moduleFiles {
		if !slices.Contains(files, f) {
			return fmt.Errorf("site directory: %s has no %s: a site that pins modules has %s, and holos module check writes the last one",
				dir, f, strings.Join([]string{moduleFile, keysFile, sumFile}, ", "))
		}
	}
	return nil
}

// useModules makes the commands after it take the modules that s pins, whose
// files are in m, the copy that renders. It verifies them in the registry with
// holos module check, before anything loads them, and points CUE at a new, empty
// cache. So a render never reads a module that another program left in the user's
// cache.
//
// The registry stays on for the render. CUE gets a module only when it needs it,
// and holos needs every pin, also one that no package imports. holos compares
// each module that it loads with holos.sum.
func (r *renderer) useModules(ctx context.Context, s *site, m *siteModule) error {
	const local = "cue.mod/local-module.cue"
	if _, err := os.Lstat(filepath.Join(m.dir, filepath.FromSlash(local))); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s can replace a module that the site pins with one that nothing checks: remove it",
			filepath.Join(r.holos, filepath.FromSlash(local)))
	}
	// The check renders a platform that it finds beside cue.mod/, to compare
	// its objects. holos render platform compares them too, so the check gets a
	// directory with cue.mod/ alone.
	dir := filepath.Join(m.tmp, "modules")
	if err := os.MkdirAll(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		return err
	}
	for _, f := range s.modules {
		if err := copyFile(filepath.Join(m.dir, filepath.FromSlash(f)), filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			return err
		}
	}
	paths := &pathMap{abs: []string{dir, s.dir}}
	if err := r.checkModuleFile(ctx, dir, paths); err != nil {
		return err
	}

	registry := getenv(r.env, "CUE_REGISTRY")
	if registry == "" {
		registry = moduleRegistry
	}
	r.env = setenv(r.env, "CUE_REGISTRY", registry)
	r.env = setenv(r.env, "CUE_CACHE_DIR", filepath.Join(m.tmp, cacheDir))

	r.log("holos module check, with CUE_REGISTRY=%s", registry)
	var out bytes.Buffer
	c := r.command(ctx, dir, paths, "holos", "module", "check")
	w := io.MultiWriter(c.Stderr, &out)
	log := c.Stderr
	c.Stdout, c.Stderr = w, w
	err := c.Run()
	if f, ok := log.(interface{ Flush() error }); ok {
		_ = f.Flush()
	}
	if err != nil {
		return fmt.Errorf("holos module check failed; nothing was rendered%s", problems(out.String()))
	}
	was, err := os.ReadFile(filepath.Join(m.dir, filepath.FromSlash(sumFile)))
	if err != nil {
		return err
	}
	is, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(sumFile)))
	if err != nil {
		return err
	}
	if !bytes.Equal(was, is) {
		return fmt.Errorf("%s is not what holos module check writes for %s: run it in %s and commit the file; nothing was rendered",
			filepath.Join(s.dir, filepath.FromSlash(sumFile)), moduleFile, s.dir)
	}
	return nil
}

// problems is the lines of holos module check that name a problem, for an
// error that may be all that is left of a render on another machine.
func problems(out string) string {
	var b strings.Builder
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "problem: "); ok {
			b.WriteString("; " + p)
		}
	}
	return b.String()
}

// checkModuleFile checks that the site's module file, in dir, is the one of the
// module in r.holos with deps added. It takes the place of the module's, so
// anything else that differs would change how the module itself is read.
func (r *renderer) checkModuleFile(ctx context.Context, dir string, paths *pathMap) error {
	site, err := r.readModuleFile(ctx, dir, paths)
	if err != nil {
		return err
	}
	module, err := r.readModuleFile(ctx, r.holos, nil)
	if err != nil {
		return err
	}
	const deps = "deps"
	siteDeps, _ := site[deps].(map[string]any)
	moduleDeps, _ := module[deps].(map[string]any)
	for path, dep := range moduleDeps {
		if !reflect.DeepEqual(siteDeps[path], dep) {
			return fmt.Errorf("the site's %s has to have the module's own dep %s as it is there", moduleFile, path)
		}
	}
	delete(site, deps)
	delete(module, deps)
	if !reflect.DeepEqual(site, module) {
		return fmt.Errorf("the site's %s takes the place of the module's, and may differ from it only in deps: want %v beside them, got %v", moduleFile, module, site)
	}
	return nil
}

// readModuleFile reads the module file of the module at root.
func (r *renderer) readModuleFile(ctx context.Context, root string, paths *pathMap) (map[string]any, error) {
	var stdout bytes.Buffer
	name := filepath.Join(root, filepath.FromSlash(moduleFile))
	c := r.command(ctx, root, paths, "cue", "export", name, "--out", "json")
	c.Stdout = &stdout
	if paths != nil {
		name = paths.rewrite(name)
	}
	if err := r.runCommand(c); err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	var v map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &v); err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return v, nil
}

// getenv is the value of name in env, or "".
func getenv(env []string, name string) string {
	value := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			value = v
		}
	}
	return value
}

// setenv is env with name set to value.
func setenv(env []string, name, value string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
	return append(out, name+"="+value)
}

// removeAll is os.RemoveAll for a directory with a CUE cache in it, whose
// directories CUE makes read-only.
func removeAll(dir string) error {
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return os.Chmod(path, 0o700)
	})
	return errors.Join(err, os.RemoveAll(dir))
}
