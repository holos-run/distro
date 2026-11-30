package rendertest

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// sourceRepoURL and sourceRevision are the test cluster's source, a fork's, as
// the generated fork.cue gives the URL (fork, argocd.cue).
const (
	sourceRepoURL  = "https://github.com/source-test/distro.git"
	sourceRevision = "source-test"
)

// sourceFork is fork.cue with the fork's URL alone, which leaves the branch
// to the cluster: package holos, at the module's root.
const sourceFork = `package holos

fork: repoURL: "` + sourceRepoURL + `"
`

// sourceForkBranch is fork.cue as tidepool.sh up writes it from a clone's
// origin and the branch checked out (cmd/tidepool), here a branch other than
// main.
const sourceForkBranch = `package holos

fork: {
	repoURL:        "` + sourceRepoURL + `"
	targetRevision: "` + sourceRevision + `"
}
`

// sourceModule is a copy of the module with TestClusterVariants' site, cluster,
// pins and claim, the cluster's source stated as source is (left out where it
// is empty), and fork.cue where fork says so, sourceFork's unless forkFile
// gives another.
func sourceModule(t *testing.T, fork bool, source string, forkFile ...string) string {
	t.Helper()
	files := map[string]string{
		"variants-test.cue":                            variantsData(map[string]string{"source": source}),
		filepath.Join("pins", "variants-test.cue"):     clusterPins(t, variantsCluster),
		filepath.Join("projects", "variants-test.cue"): variantsClaimData,
		testPeopleFile:                                 testPerson("tenant@example.org"),
	}
	if fork {
		files["fork.cue"] = sourceFork
		if len(forkFile) > 0 {
			files["fork.cue"] = forkFile[0]
		}
	}
	return module(t, files)
}

// TestClusterSource checks a cluster's source (#Cluster.source, clusters.cue):
// a cluster that syncs another repository, at another revision, with no
// signing keys, as a newcomer's cluster syncs their fork, renders every
// Application and AppProject at that URL and revision with no signature
// requirement, the platform's (argocd-apps) and its claim's (project-<claim>)
// alike, and nothing on it names holos-run/distro or either of its keys. The
// URL comes from fork.cue, as a newcomer's does. The garage's clusters, which
// sync upstream, render as committed, which CI's Render job checks.
//
// It checks tidepool's source (clusters.cue), which names fork.repoURL only
// where fork.cue defines it: with the file its argocd-apps names the fork's
// URL alone with no keys, at the file's targetRevision or main where it gives
// none, and without it upstream's, holos-run/distro at main with its two keys.
//
// It then checks what a cluster must state: one with no source fails cue vet,
// and so does one that names fork.repoURL in a module with no fork.cue.
//
// It runs only with RENDERTEST_TOOLS=1, as TestSiteData does and for the same
// reason.
func TestClusterSource(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue, holos, helm and kubectl on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)

	const forkSource = `source: {repoURL: fork.repoURL, targetRevision: "` + sourceRevision + `", signingKeys: {}}`

	t.Run("renders a fork with no keys", func(t *testing.T) {
		dir := sourceModule(t, true, forkSource)
		for _, args := range [][]string{
			{"cue", "vet", "-c", "."},
			vetEverything(t),
			{"holos", "render", "platform", "--selector", "cluster=" + variantsCluster},
		} {
			if out, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
			}
		}
		tree := filepath.Join(dir, "deploy", "clusters", variantsCluster)

		type object struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Data map[string]string `yaml:"data"`
			Spec struct {
				Source struct {
					RepoURL        string `yaml:"repoURL"`
					TargetRevision string `yaml:"targetRevision"`
				} `yaml:"source"`
				Sources       []any    `yaml:"sources"`
				SourceRepos   []string `yaml:"sourceRepos"`
				SignatureKeys []any    `yaml:"signatureKeys"`
			} `yaml:"spec"`
		}
		applications := map[string]bool{}
		projects := map[string]bool{}
		keyring := false
		err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			file := strings.TrimPrefix(path, tree)
			for _, s := range []string{"holos-run/distro", "7716CCA9F8F7BE25", "B5690EEEBB952194"} {
				if strings.Contains(string(data), s) {
					t.Errorf("%s: holds %q", file, s)
				}
			}
			if !strings.HasSuffix(path, ".yaml") {
				return nil
			}
			dec := yaml.NewDecoder(bytes.NewReader(data))
			for {
				var o object
				if err := dec.Decode(&o); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					return err
				}
				switch {
				case o.Kind == "Application":
					applications[o.Metadata.Name] = true
					if got := o.Spec.Source; got.RepoURL != sourceRepoURL || got.TargetRevision != sourceRevision {
						t.Errorf("%s: Application %s syncs %s at %s, want %s at %s", file, o.Metadata.Name, got.RepoURL, got.TargetRevision, sourceRepoURL, sourceRevision)
					}
					if o.Spec.Sources != nil {
						t.Errorf("%s: Application %s has sources, want source alone", file, o.Metadata.Name)
					}
				case o.Kind == "AppProject":
					projects[o.Metadata.Name] = true
					if len(o.Spec.SourceRepos) != 1 || o.Spec.SourceRepos[0] != sourceRepoURL {
						t.Errorf("%s: AppProject %s sourceRepos %v, want [%s]", file, o.Metadata.Name, o.Spec.SourceRepos, sourceRepoURL)
					}
					if o.Spec.SignatureKeys != nil {
						t.Errorf("%s: AppProject %s requires signatureKeys %v, want none", file, o.Metadata.Name, o.Spec.SignatureKeys)
					}
				case o.Kind == "ConfigMap" && o.Metadata.Name == "argocd-gpg-keys-cm":
					keyring = true
					if len(o.Data) > 0 {
						t.Errorf("%s: Argo CD's keyring holds %d keys, want none", file, len(o.Data))
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		// The platform's AppProject and its root Application, and the
		// claim's AppProject, its Application, and the platform's
		// Application of the claim's component.
		for _, name := range []string{"argocd-apps", "argocd", "project-" + variantsClaim, variantsClaim} {
			if !applications[name] {
				t.Errorf("no Application %s", name)
			}
		}
		for _, name := range []string{"platform", variantsClaim} {
			if !projects[name] {
				t.Errorf("no AppProject %s", name)
			}
		}
		if !keyring {
			t.Error("no ConfigMap argocd-gpg-keys-cm")
		}
	})

	// tidepool, in clusters.cue, follows fork.cue where there is one, at its
	// targetRevision or main, with no keys, and upstream where there is
	// none, holos-run/distro's main with its two keys, so the committed
	// render, which has no fork.cue, vets and renders upstream's policy, and a
	// fork's render its own.
	for _, tc := range []struct {
		name     string
		fork     bool
		forkFile string
		url      string
		rev      string
		keys     []string
	}{
		{name: "tidepool follows fork.cue", fork: true, forkFile: sourceFork, url: sourceRepoURL, rev: "main"},
		{name: "tidepool follows fork.cue's branch", fork: true, forkFile: sourceForkBranch, url: sourceRepoURL, rev: sourceRevision},
		{name: "tidepool without fork.cue", fork: false, url: "https://github.com/holos-run/distro.git", rev: "main", keys: []string{"7716CCA9F8F7BE25", "B5690EEEBB952194"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := sourceModule(t, tc.fork, `source: upstream`, tc.forkFile)
			for _, args := range [][]string{
				{"cue", "vet", "-c", "."},
				{"holos", "render", "platform", "--selector", "cluster=tidepool,component=argocd-apps"},
			} {
				if got, err := run(dir, args...); err != nil {
					t.Fatalf("%s: %v:\n%s", strings.Join(args[:min(len(args), 4)], " "), err, got)
				}
			}
			type object struct {
				Kind     string `yaml:"kind"`
				Metadata struct {
					Name string `yaml:"name"`
				} `yaml:"metadata"`
				Spec struct {
					Source struct {
						RepoURL        string `yaml:"repoURL"`
						TargetRevision string `yaml:"targetRevision"`
					} `yaml:"source"`
					SourceRepos   []string `yaml:"sourceRepos"`
					SignatureKeys []struct {
						KeyID string `yaml:"keyID"`
					} `yaml:"signatureKeys"`
				} `yaml:"spec"`
			}
			tree := filepath.Join(dir, "deploy", "clusters", "tidepool")
			applications, projects := 0, 0
			err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".yaml") {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				file := strings.TrimPrefix(path, tree)
				dec := yaml.NewDecoder(bytes.NewReader(data))
				for {
					var o object
					if err := dec.Decode(&o); errors.Is(err, io.EOF) {
						break
					} else if err != nil {
						return err
					}
					switch o.Kind {
					case "Application":
						applications++
						if got := o.Spec.Source; got.RepoURL != tc.url || got.TargetRevision != tc.rev {
							t.Errorf("%s: Application %s syncs %s at %s, want %s at %s", file, o.Metadata.Name, got.RepoURL, got.TargetRevision, tc.url, tc.rev)
						}
					case "AppProject":
						projects++
						if len(o.Spec.SourceRepos) != 1 || o.Spec.SourceRepos[0] != tc.url {
							t.Errorf("%s: AppProject %s sourceRepos %v, want [%s]", file, o.Metadata.Name, o.Spec.SourceRepos, tc.url)
						}
						var keys []string
						for _, k := range o.Spec.SignatureKeys {
							keys = append(keys, k.KeyID)
						}
						slices.Sort(keys)
						if !slices.Equal(keys, tc.keys) {
							t.Errorf("%s: AppProject %s signatureKeys %v, want %v", file, o.Metadata.Name, keys, tc.keys)
						}
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if applications == 0 || projects == 0 {
				t.Errorf("tidepool's argocd-apps rendered %d Applications and %d AppProjects, want some of each", applications, projects)
			}
		})
	}

	for _, tc := range []struct {
		name    string
		fork    bool
		source  string
		message string
	}{
		{name: "no source", fork: true, source: "", message: "source: field is required but not present"},
		{name: "no fork.cue", fork: false, source: forkSource, message: "source.repoURL: cannot reference optional field: fork"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := sourceModule(t, tc.fork, tc.source)
			out, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case err == nil:
				t.Errorf("cue vet: passed, want it to fail with %q", tc.message)
			case !strings.Contains(out, tc.message):
				t.Errorf("cue vet: failed without %q:\n%s", tc.message, out)
			}
		})
	}
}
