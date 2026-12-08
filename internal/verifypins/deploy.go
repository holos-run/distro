package verifypins

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// rendered is one reference to a component's image in the rendered tree.
type rendered struct {
	component
	cluster string
	where   string // <file>:<line>
	version string
	digest  string
}

var (
	// imageRefRE finds a reference to either image, the image's name and
	// whatever follows it up to a space, a quote or YAML or JSON
	// punctuation. A name that only starts with an image's, such as
	// holos-controller-debug, is found too and fails the form.
	imageRefRE = regexp.MustCompile(`ghcr\.io/holos-run/holos-(?:controller|authenticator)[^\s"'` + "`" + `,\]\[{}()]*`)
	// pinnedRefRE is the one form a reference may have.
	pinnedRefRE = regexp.MustCompile(`^(ghcr\.io/holos-run/holos-(?:controller|authenticator)):v(` + versionPattern + `)@(sha256:[0-9a-f]{64})$`)
)

// scanDeploy reads every file under dir, holos/deploy/clusters, whose first
// level is a directory per cluster, and returns every reference to either
// image, and a problem for every reference that is not
// <image>:v<version>@sha256:<digest> or is outside a cluster's directory.
func scanDeploy(dir string) ([]rendered, []string, error) {
	if info, err := os.Stat(dir); err != nil {
		return nil, nil, fmt.Errorf("the rendered tree: %w", err)
	} else if !info.IsDir() {
		return nil, nil, fmt.Errorf("the rendered tree %s is not a directory", dir)
	}
	var refs []rendered
	var problems []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(data, []byte("ghcr.io/holos-run/holos-")) {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		cluster, _, inCluster := strings.Cut(filepath.ToSlash(rel), "/")
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 0, 64*1024), len(data)+1)
		for n := 1; sc.Scan(); n++ {
			for _, ref := range imageRefRE.FindAllString(sc.Text(), -1) {
				where := fmt.Sprintf("%s:%d", path, n)
				if !inCluster {
					problems = append(problems, fmt.Sprintf("%s: %s is outside every cluster's directory", where, ref))
					continue
				}
				m := pinnedRefRE.FindStringSubmatch(ref)
				if m == nil {
					problems = append(problems, fmt.Sprintf("%s: %s is not <image>:v<version>@sha256:<digest>; render the image from its pin", where, ref))
					continue
				}
				var comp component
				for _, c := range components {
					if c.image == m[1] {
						comp = c
					}
				}
				refs = append(refs, rendered{component: comp, cluster: cluster, where: where, version: m[2], digest: m[3]})
			}
		}
		return sc.Err()
	})
	if err != nil {
		return nil, nil, fmt.Errorf("reading the rendered tree: %w", err)
	}
	return refs, problems, nil
}
