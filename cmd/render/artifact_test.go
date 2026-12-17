package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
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

// TestConfigIsAnImageConfig holds the artifacts' config to what the check
// before the sync needs (Promotion.policy, holos/components/promotion.cue).
// Kyverno's ImageValidatingPolicy reads an artifact's config blob as an
// image's ConfigFile, through go-containerregistry, before it reads the
// attestation (kyverno/sdk, extensions/imagedataloader/loader.go): a config
// that is not a JSON object fails that parse, and then every Application's
// check errors, which refuses every promotion. The config is the OCI empty
// descriptor's, {}, which parses as an empty ConfigFile.
func TestConfigIsAnImageConfig(t *testing.T) {
	a, err := pack("apps", testFiles, testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	for _, blob := range [][]byte{emptyConfig, a.configDesc.Data} {
		var obj map[string]any
		if err := json.Unmarshal(blob, &obj); err != nil {
			t.Errorf("the config %q is not a JSON object: %v", blob, err)
		}
		if _, err := v1.ParseConfigFile(bytes.NewReader(blob)); err != nil {
			t.Errorf("the config %q does not parse as an image ConfigFile: %v", blob, err)
		}
	}
	if a.configDesc.Digest.String() != "sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a" {
		t.Errorf("the config is %s, not the OCI empty descriptor's", a.configDesc.Digest)
	}
}

func TestTag(t *testing.T) {
	at := func(h, m, sec int) time.Time { return time.Date(2026, 12, 8, h, m, sec, 0, time.UTC) }
	src := commit{revision: "ed03d08a1b2c3d4e5f60718293a4b5c6d7e8f901", time: at(23, 30, 0), count: 1234}
	site := &commit{revision: "0123456789abcdef0123", time: at(23, 40, 0), count: 56}
	if got, want := artifactTag(src, nil), "00001234-20261208T233000Z-ed03d08a1b2c"; got != want {
		t.Errorf("tag %s, want %s", got, want)
	}
	if got, want := artifactTag(src, site), "00001234.00000056-20261208T233000Z-ed03d08a1b2c-0123456789ab"; got != want {
		t.Errorf("tag %s, want %s", got, want)
	}

	// Each pair is in commit order: the second tag must sort after the first.
	for _, tc := range []struct {
		name         string
		first, later string
	}{
		{"a commit in the same second", artifactTag(commit{"aaaaaaaaaaaaaaaa", at(1, 0, 0), 9}, nil), artifactTag(commit{"0000000000000000", at(1, 0, 0), 10}, nil)},
		{"a later commit with an earlier time", artifactTag(commit{"a", at(9, 0, 0), 99}, nil), artifactTag(commit{"b", at(1, 0, 0), 100}, nil)},
		{"past a power of ten", artifactTag(commit{"a", at(1, 0, 0), 999}, nil), artifactTag(commit{"b", at(2, 0, 0), 1000}, nil)},
		{"a new site commit", artifactTag(src, &commit{"s1", at(1, 0, 0), 56}), artifactTag(src, &commit{"s2", at(1, 0, 0), 57})},
		// A stale distro checkout rendered with a newer site commit, whose
		// time is later, sorts before a newer distro commit with the older
		// site: the distro's count comes first.
		{"a stale distro checkout with a newer site", artifactTag(commit{"old", at(1, 0, 0), 99}, &commit{"s2", at(9, 0, 0), 57}), artifactTag(commit{"new", at(2, 0, 0), 100}, &commit{"s1", at(1, 0, 0), 56})},
	} {
		if !(tc.first < tc.later) {
			t.Errorf("%s: %s does not sort before %s", tc.name, tc.first, tc.later)
		}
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

// tagLog is a target that records each tag it is asked for.
type tagLog struct {
	*memory.Store
	repo string
	log  *[]string
}

func (l tagLog) Tag(ctx context.Context, desc ocispec.Descriptor, ref string) error {
	*l.log = append(*l.log, l.repo+":"+ref)
	return l.Store.Tag(ctx, desc, ref)
}

// TestPublish publishes the two artifacts twice: the apps artifact is tagged
// before the components artifact, the second publish tags nothing, and the
// tag resolves to the manifest, whose blobs are there. A render with another
// digest for the same tag is refused, and changes no tag.
func TestPublish(t *testing.T) {
	ctx := context.Background()
	comps, err := pack("components", testFiles, testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := pack("apps", testFiles[:1], testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	stores := map[string]*memory.Store{"c": memory.New(), "a": memory.New()}
	var log []string
	push := func(repo string) (target, error) { return tagLog{stores[repo], repo, &log}, nil }
	r := &renderer{stderr: &bytes.Buffer{}}
	const tag = "00001234-20261208T233000Z-ed03d08a1b2c"
	arts := []published{{"a", apps}, {"c", comps}}
	for range 2 {
		if err := r.publish(ctx, push, tag, arts); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"a:" + tag, "c:" + tag}; !slices.Equal(log, want) {
		t.Errorf("tags %v, want %v: apps first, components last, and once", log, want)
	}
	desc, m := fetchManifest(t, stores["c"], tag)
	if desc.Digest != comps.desc.Digest {
		t.Errorf("tag resolves to %s, want %s", desc.Digest, comps.desc.Digest)
	}
	l, err := content.FetchAll(ctx, stores["c"], m.Layers[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(l, comps.layer) {
		t.Error("the layer pushed is not the layer packed")
	}
	if _, err := content.FetchAll(ctx, stores["c"], m.Config); err != nil {
		t.Errorf("config: %v", err)
	}

	// Another render of the same commits: the components tag names another
	// digest, so nothing is tagged, apps neither.
	other, err := pack("components", testFiles[1:], testAnnotations)
	if err != nil {
		t.Fatal(err)
	}
	log = nil
	err = r.publish(ctx, push, tag, []published{{"a", apps}, {"c", other}})
	if err == nil || !strings.Contains(err.Error(), "is not moved") {
		t.Errorf("err = %v, want the moved tag refused", err)
	}
	if len(log) != 0 {
		t.Errorf("tagged %v after a refusal", log)
	}
	if desc, _ := fetchManifest(t, stores["c"], tag); desc.Digest != comps.desc.Digest {
		t.Errorf("the tag moved to %s", desc.Digest)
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
	// A markdown note is no manifest, and need not be YAML: a mapping, then a
	// sequence.
	writeFile(t, filepath.Join(tree, "README.md"), "# A note\n\nSee: docs/sites.md\n- and more\n")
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
	if got, want := paths(comps), []string{"README.md", "components/a/application-other.yaml", "components/a/configmap-a.yaml", "components/kargo/crd.yaml"}; !slices.Equal(got, want) {
		t.Errorf("components %v, want %v", got, want)
	}

	writeFile(t, filepath.Join(tree, "components", "mixed", "both.yaml"), "apiVersion: v1\nkind: ConfigMap\n---\napiVersion: argoproj.io/v1alpha1\nkind: Application\n")
	if _, _, err := splitTree(tree); err == nil || !strings.Contains(err.Error(), "beside other objects") {
		t.Errorf("err = %v, want a mixed file refused", err)
	}
	if err := os.Remove(filepath.Join(tree, "components", "mixed", "both.yaml")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(tree, "components", "set", "applicationset.yaml"), "apiVersion: argoproj.io/v1alpha1\nkind: ApplicationSet\n")
	if _, _, err := splitTree(tree); err == nil || !strings.Contains(err.Error(), "ApplicationSet") {
		t.Errorf("err = %v, want an ApplicationSet refused", err)
	}
}

func TestCheckApps(t *testing.T) {
	const (
		repo = "oci://quay.example/trusted/components"
		apps = "oci://quay.example/trusted/apps"
		dig  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	)
	comps := []file{{"components/a/configmap.yaml", nil}, {"projects/p/configmap.yaml", nil}}
	app := func(name, repoURL, rev, path string) file {
		return file{"components/argocd-apps/application-" + name + ".yaml", []byte(
			"apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n  name: " + name +
				"\nspec:\n  source:\n    repoURL: " + repoURL + "\n    targetRevision: " + rev + "\n    path: " + path + "\n")}
	}
	project := func(name, extra string, repos ...string) file {
		return file{"components/x/appproject-" + name + ".yaml", []byte(
			"apiVersion: argoproj.io/v1alpha1\nkind: AppProject\nmetadata:\n  name: " + name + "\nspec:\n  sourceRepos: [" + strings.Join(repos, ", ") + "]\n" + extra)}
	}
	ok := app("a", repo, dig, "components/a")
	for _, tc := range []struct {
		name string
		apps []file
		err  string
	}{
		{name: "ok", apps: []file{ok, app("p", repo, dig, "projects/p"), project("platform", "", apps, repo), project("p", "", repo)}},
		{name: "git", apps: []file{app("a", "https://github.com/holos-run/distro.git", "main", "holos/deploy/clusters/marina/components/a")}, err: "not the components artifact"},
		{name: "the apps artifact", apps: []file{app("root", apps, dig, "components/a")}, err: "not the components artifact"},
		{name: "another digest", apps: []file{app("a", repo, "sha256:22", "components/a")}, err: "not the components artifact's digest"},
		{name: "the root", apps: []file{app("argocd-apps", repo, dig, "components/argocd-apps")}, err: "no directory of the components artifact"},
		{name: "a git project", apps: []file{ok, project("platform", "", repo, apps, "https://github.com/holos-run/distro.git")}, err: "want exactly"},
		{name: "a platform project without apps", apps: []file{ok, project("platform", "", repo)}, err: "want exactly"},
		{name: "a claim's project with apps", apps: []file{ok, project("p", "", repo, apps)}, err: "want exactly"},
		{name: "a project with a wildcard", apps: []file{ok, project("p", "", "'*'")}, err: "want exactly"},
		{name: "signature keys", apps: []file{ok, project("p", "  signatureKeys: [{keyID: ABC}]\n", repo)}, err: "requires signatureKeys"},
		{name: "none", apps: []file{project("p", "", repo)}, err: "holds no Application"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkApps(tc.apps, comps, repo, apps, dig, "platform")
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
