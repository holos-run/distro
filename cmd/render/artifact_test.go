package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/memory"
)

var testFiles = []file{
	{"components/b/service-b.yaml", []byte("kind: Service\n")},
	{"components/a/configmap-a.yaml", []byte("kind: ConfigMap\n")},
	{"components/a-b/configmap-ab.yaml", []byte("kind: ConfigMap\n")},
	{"projects/p/configmap-project.yaml", []byte("kind: ConfigMap\n")},
}

type tarEntry struct {
	hdr  *tar.Header
	data []byte
}

// readLayer is a layer's gzip header and tar entries.
func readLayer(t *testing.T, l []byte) (gzip.Header, []tarEntry) {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(l))
	if err != nil {
		t.Fatal(err)
	}
	var entries []tarEntry
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, tarEntry{h, data})
	}
	return zr.Header, entries
}

// TestLayer checks that a layer is the same bytes for the same files in any
// order, that its entries are sorted with each directory before what is in
// it, and that it holds no time, owner or name but the paths.
func TestLayer(t *testing.T) {
	a, err := layer(testFiles)
	if err != nil {
		t.Fatal(err)
	}
	rev := slices.Clone(testFiles)
	slices.Reverse(rev)
	b, err := layer(rev)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("the same files in another order gave another layer")
	}

	zh, entries := readLayer(t, a)
	if !zh.ModTime.IsZero() && zh.ModTime.Unix() != 0 {
		t.Errorf("gzip header time %v, want none", zh.ModTime)
	}
	if zh.Name != "" || zh.Comment != "" || len(zh.Extra) != 0 {
		t.Errorf("gzip header name %q, comment %q, extra %q, want none", zh.Name, zh.Comment, zh.Extra)
	}
	var names []string
	for _, e := range entries {
		h := e.hdr
		names = append(names, h.Name)
		if !h.ModTime.Equal(time.Unix(0, 0)) || !h.AccessTime.IsZero() || !h.ChangeTime.IsZero() {
			t.Errorf("%s: times %v %v %v, want 0", h.Name, h.ModTime, h.AccessTime, h.ChangeTime)
		}
		if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Errorf("%s: owner %d:%d %q:%q, want 0:0 and no names", h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
		}
		if len(h.PAXRecords) != 0 {
			t.Errorf("%s: PAX records %v, want none", h.Name, h.PAXRecords)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if h.Mode != 0o755 || !strings.HasSuffix(h.Name, "/") {
				t.Errorf("%s: directory mode %o, want 755 and a trailing slash", h.Name, h.Mode)
			}
		case tar.TypeReg:
			if h.Mode != 0o644 {
				t.Errorf("%s: mode %o, want 644", h.Name, h.Mode)
			}
		default:
			t.Errorf("%s: type %c", h.Name, h.Typeflag)
		}
	}
	want := []string{
		"components/",
		"components/a-b/",
		"components/a-b/configmap-ab.yaml",
		"components/a/",
		"components/a/configmap-a.yaml",
		"components/b/",
		"components/b/service-b.yaml",
		"projects/",
		"projects/p/",
		"projects/p/configmap-project.yaml",
	}
	if !slices.Equal(names, want) {
		t.Errorf("entries:\n%s\nwant:\n%s", strings.Join(names, "\n"), strings.Join(want, "\n"))
	}

	for _, bad := range []string{"/abs", "a/../b", "../a", "a//b", "./a", ""} {
		if _, err := layer([]file{{bad, nil}}); err == nil {
			t.Errorf("layer took the path %q", bad)
		}
	}
	if _, err := layer([]file{{"a", nil}, {"a", nil}}); err == nil {
		t.Error("layer took a path twice")
	}
}

// goldenComponents is the digest of testFiles packed as the components
// artifact with testAnnotations. A change to it means every render's digest
// changes: the packaging, or the compression's version in go.mod, changed.
// CI's Go job builds it with the Go go.mod names, and a laptop often with a
// newer one, so it holds whatever the toolchain.
const goldenComponents = "sha256:8de61f57cce43579f8cc35e86fbcaf196e6286ab10e0454ce37f8caeaf9e2073"

var testAnnotations = map[string]string{
	revisionAnnotation: "0123456789abcdef0123456789abcdef01234567",
	sourceAnnotation:   "https://github.com/holos-run/distro.git",
	clusterAnnotation:  "marina",
}

// TestPack checks an artifact's manifest: one image manifest, the empty
// config, one tar+gzip layer, the annotations given and no time, and the same
// digest each time.
func TestPack(t *testing.T) {
	a, err := pack("components", testFiles, testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	rev := slices.Clone(testFiles)
	slices.Reverse(rev)
	b, err := pack("components", rev, testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	if a.desc.Digest != b.desc.Digest || !bytes.Equal(a.manifest, b.manifest) {
		t.Fatalf("two packs of the same files: %s and %s", a.desc.Digest, b.desc.Digest)
	}
	if got := a.desc.Digest.String(); got != goldenComponents {
		t.Errorf("digest %s, want %s: the packaging changed, and with it every render's digest", got, goldenComponents)
	}
	if strings.Contains(string(a.manifest), "created") {
		t.Errorf("the manifest holds a time:\n%s", a.manifest)
	}

	var m ocispec.Manifest
	if err := json.Unmarshal(a.manifest, &m); err != nil {
		t.Fatal(err)
	}
	if m.SchemaVersion != 2 || m.MediaType != ocispec.MediaTypeImageManifest || m.ArtifactType != artifactType {
		t.Errorf("manifest %d %s %s", m.SchemaVersion, m.MediaType, m.ArtifactType)
	}
	if m.Config.MediaType != ocispec.MediaTypeEmptyJSON || m.Config.Size != 2 {
		t.Errorf("config %+v, want the empty descriptor", m.Config)
	}
	if len(m.Layers) != 1 || m.Layers[0].MediaType != "application/vnd.oci.image.layer.v1.tar+gzip" ||
		m.Layers[0].Annotations[ocispec.AnnotationTitle] != "components.tar.gz" {
		t.Errorf("layers %+v, want one tar+gzip titled components.tar.gz", m.Layers)
	}
	want := map[string]string{artifactAnnotation: "components"}
	for k, v := range testAnnotations {
		want[k] = v
	}
	if len(m.Annotations) != len(want) {
		t.Errorf("annotations %v, want %v", m.Annotations, want)
	}
	for k, v := range want {
		if m.Annotations[k] != v {
			t.Errorf("annotation %s = %q, want %q", k, m.Annotations[k], v)
		}
	}
	if _, err := pack("apps", nil, nil); err == nil {
		t.Error("packed an artifact with no file")
	}
}

func TestTag(t *testing.T) {
	when := time.Date(2026, 12, 8, 15, 30, 0, 0, time.FixedZone("PST", -8*3600))
	rev := "ed03d08a1b2c3d4e5f60718293a4b5c6d7e8f901"
	if got, want := artifactTag(when, rev, ""), "20261208T233000Z-ed03d08a1b2c"; got != want {
		t.Errorf("tag %s, want %s", got, want)
	}
	if got, want := artifactTag(when, rev, "0123456789abcdef"), "20261208T233000Z-ed03d08a1b2c-0123456789ab"; got != want {
		t.Errorf("tag %s, want %s", got, want)
	}
}

// fetchManifest is the manifest store holds under ref.
func fetchManifest(t *testing.T, s *memory.Store, ref string) (ocispec.Descriptor, ocispec.Manifest) {
	t.Helper()
	ctx := context.Background()
	desc, err := s.Resolve(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	data, err := content.FetchAll(ctx, s, desc)
	if err != nil {
		t.Fatal(err)
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return desc, m
}

// TestPush pushes an artifact twice to a store: the second push changes
// nothing, and the tag resolves to the manifest, whose blobs are there.
func TestPush(t *testing.T) {
	ctx := context.Background()
	a, err := pack("apps", testFiles, testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	s := memory.New()
	for range 2 {
		if err := a.push(ctx, s, "20261208T233000Z-ed03d08a1b2c"); err != nil {
			t.Fatal(err)
		}
	}
	desc, m := fetchManifest(t, s, "20261208T233000Z-ed03d08a1b2c")
	if desc.Digest != a.desc.Digest {
		t.Errorf("tag resolves to %s, want %s", desc.Digest, a.desc.Digest)
	}
	l, err := content.FetchAll(ctx, s, m.Layers[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(l, a.layer) {
		t.Error("the layer pushed is not the layer packed")
	}
	if _, err := content.FetchAll(ctx, s, m.Config); err != nil {
		t.Errorf("config: %v", err)
	}
}

func TestSplitTree(t *testing.T) {
	tree := t.TempDir()
	writeFile(t, filepath.Join(tree, "components", "argocd-apps", "application-a.yaml"), "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: a\n")
	writeFile(t, filepath.Join(tree, "components", "argocd-apps", "appproject-platform.yaml"), "apiVersion: argoproj.io/v1alpha1\nkind: AppProject\n")
	writeFile(t, filepath.Join(tree, "components", "a", "configmap-a.yaml"), "apiVersion: v1\nkind: ConfigMap\n")
	writeFile(t, filepath.Join(tree, "components", "kargo", "crd.yaml"), "apiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\n---\n")
	// An Application of another group is not Argo CD's.
	writeFile(t, filepath.Join(tree, "components", "a", "application-other.yaml"), "apiVersion: app.k8s.io/v1beta1\nkind: Application\n")
	comps, apps, err := splitTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	paths := func(fs []file) []string {
		var p []string
		for _, f := range fs {
			p = append(p, f.path)
		}
		return p
	}
	if got, want := paths(apps), []string{"components/argocd-apps/application-a.yaml", "components/argocd-apps/appproject-platform.yaml"}; !slices.Equal(got, want) {
		t.Errorf("apps %v, want %v", got, want)
	}
	if got, want := paths(comps), []string{"components/a/application-other.yaml", "components/a/configmap-a.yaml", "components/kargo/crd.yaml"}; !slices.Equal(got, want) {
		t.Errorf("components %v, want %v", got, want)
	}

	writeFile(t, filepath.Join(tree, "components", "mixed", "both.yaml"), "apiVersion: v1\nkind: ConfigMap\n---\napiVersion: argoproj.io/v1alpha1\nkind: Application\n")
	if _, _, err := splitTree(tree); err == nil || !strings.Contains(err.Error(), "beside other objects") {
		t.Errorf("err = %v, want a mixed file refused", err)
	}
}

func TestCheckApps(t *testing.T) {
	const (
		repo = "oci://quay.example/trusted/components"
		dig  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	)
	comps := []file{{"components/a/configmap.yaml", nil}, {"projects/p/configmap.yaml", nil}}
	app := func(name, repoURL, rev, path string) file {
		return file{"components/argocd-apps/application-" + name + ".yaml", []byte(
			"apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: " + name +
				"\nspec:\n  source:\n    repoURL: " + repoURL + "\n    targetRevision: " + rev + "\n    path: " + path + "\n")}
	}
	project := func(repos ...string) file {
		return file{"components/argocd-apps/appproject-platform.yaml", []byte(
			"apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nmetadata:\n  name: platform\nspec:\n  sourceRepos: [" + strings.Join(repos, ", ") + "]\n")}
	}
	for _, tc := range []struct {
		name string
		apps []file
		err  string
	}{
		{name: "ok", apps: []file{app("a", repo, dig, "components/a"), app("p", repo, dig, "projects/p"), project(repo)}},
		{name: "git", apps: []file{app("a", "https://github.com/holos-run/distro.git", "main", "holos/deploy/clusters/marina/components/a")}, err: "not the components artifact"},
		{name: "another digest", apps: []file{app("a", repo, "sha256:22", "components/a")}, err: "not the components artifact's digest"},
		{name: "the root", apps: []file{app("argocd-apps", repo, dig, "components/argocd-apps")}, err: "no directory of the components artifact"},
		{name: "a git project", apps: []file{app("a", repo, dig, "components/a"), project("https://github.com/holos-run/distro.git")}, err: "not an OCI repository"},
		{name: "none", apps: []file{project(repo)}, err: "holds no Application"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkApps(tc.apps, comps, repo, dig)
			switch {
			case tc.err == "" && err != nil:
				t.Errorf("err = %v", err)
			case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
				t.Errorf("err = %v, want %q", err, tc.err)
			}
		})
	}
}

func TestSameFiles(t *testing.T) {
	a := []file{{"x", []byte("1")}, {"y", []byte("2")}}
	if err := sameFiles(a, slices.Clone(a)); err != nil {
		t.Error(err)
	}
	err := sameFiles(a, []file{{"x", []byte("1")}, {"y", []byte("3")}, {"z", nil}})
	if err == nil || err.Error() != "y: differs\nz: only in the second pass" {
		t.Errorf("err = %v", err)
	}
}
