package verifypins

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// bump moves pin to version in each cluster's file, once the version's digest
// passes the check every image is held to. Every cluster must be one the pins
// hold, and every file is rewritten in memory before any is written, so a
// cluster it cannot rewrite leaves every file as it was.
func (c *checker) bump(ctx context.Context, stdout io.Writer, pin, version string, clusters []string) error {
	comp, ok := componentByPin(pin)
	if !ok {
		return fmt.Errorf("unknown pin %q; verify-pins checks %s", pin, pinNames())
	}
	if err := checkVersion(version); err != nil {
		return err
	}
	pins, err := c.load(ctx)
	if err != nil {
		return err
	}
	for _, cluster := range clusters {
		if _, ok := pins[cluster]; !ok || !clusterRE.MatchString(cluster) {
			return fmt.Errorf("no cluster %q in the pins; the clusters are %s", cluster, strings.Join(pins.names(), ", "))
		}
	}

	tag := tagOf(version)
	digest, err := c.tags.resolve(ctx, comp.image, tag)
	if err != nil {
		return fmt.Errorf("resolving %s:%s: %w", comp.image, tag, err)
	}
	s := subject{component: comp, version: version, digest: digest, pinned: clusters}
	if problems, _ := c.check(ctx, s); len(problems) > 0 {
		fmt.Fprintln(stdout, s.failLine(problems))
		return fmt.Errorf("refusing to pin %s %s: %s", pin, version, problems[0])
	}

	type edit struct {
		file string
		data []byte
		mode os.FileMode
	}
	var edits []edit
	for _, cluster := range slices.Compact(slices.Sorted(slices.Values(clusters))) {
		file := filepath.Join(c.holosDir, "pins", cluster+".cue")
		info, err := os.Stat(file)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		out, err := rewritePin(src, pin, version, digest)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		edits = append(edits, edit{file, out, info.Mode().Perm()})
	}
	for _, e := range edits {
		if err := writeFileAtomic(e.file, e.data, e.mode); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s: %s is %s %s\n", e.file, pin, version, digest)
	}
	vendor := filepath.Join(c.holosDir, "components", comp.component, "vendor", version)
	if _, err := os.Stat(vendor); err != nil {
		fmt.Fprintf(stdout, "next: vendor the %s release into %s, render (holos/README.md, Render), and run verify-pins again, which checks the render\n", version, vendor)
	} else {
		fmt.Fprintln(stdout, "next: render (holos/README.md, Render), and run verify-pins again, which checks the render")
	}
	return nil
}

// writeFileAtomic replaces file with data by renaming a file written beside
// it, so a failure leaves the old file whole.
func writeFileAtomic(file string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), "."+filepath.Base(file)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// rewritePin sets the version and digest of pin in a cluster's file. The
// pin's block is the one #Image of that name, which has no nested braces:
//
//	holosController: {
//		version: "0.23.1"
//		digest:  "sha256:..."
//	}
//
// Its version and digest must each appear exactly once, as one string, or
// the file is left alone and the error says so.
func rewritePin(src []byte, pin, version, digest string) ([]byte, error) {
	block := regexp.MustCompile(`\b` + regexp.QuoteMeta(pin) + `:\s*\{[^{}]*\}`)
	locs := block.FindAllIndex(src, -1)
	if len(locs) != 1 {
		return nil, fmt.Errorf("found %d %s blocks, want 1", len(locs), pin)
	}
	start, end := locs[0][0], locs[0][1]
	b := src[start:end]
	for _, f := range []struct{ name, value string }{{"version", version}, {"digest", digest}} {
		field := regexp.MustCompile(`(\b` + f.name + `:[ \t]*)"[^"]*"[ \t]*(\n|//)`)
		if n := len(field.FindAllIndex(b, -1)); n != 1 {
			return nil, fmt.Errorf("found %d %s fields of one string in the %s block, want 1", n, f.name, pin)
		}
		b = field.ReplaceAll(b, []byte(`${1}`+fmt.Sprintf("%q", f.value)+`${2}`))
	}
	return slices.Concat(src[:start], b, src[end:]), nil
}
