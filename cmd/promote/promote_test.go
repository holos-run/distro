package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-containerregistry/pkg/registry"
	digest "github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/crypto/nacl/secretbox"
	"golang.org/x/crypto/scrypt"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"

	"go.holos.run/distro/internal/verifypins"
)

// fixture is a git checkout of a small distro, signed and unsigned commits
// in it, the keys, and a registry with candidates and trusted.
type fixture struct {
	t        *testing.T
	dir      string // the checkout's root
	gnupg    string
	trusted  string            // the long key ID of the committed commit signing key
	other    string            // a key that signs, not committed
	keys     map[string]string // cosign key files: worker, breakglass, rogue
	host     string
	commits  map[string]string
	pinsSeen []string
	// pinned is the clusters verify-pins finds pins of, and pinFiles the
	// pins it was given, by name.
	pinned   []string
	pinFiles map[string]string
	// main is --main, refs/heads/main if empty.
	main string
	// wrapTrusted, if set, wraps the trusted repositories.
	wrapTrusted func(opener) opener
	// siteDir is the site's repository, if the fixture has one
	// (addSite), and siteCommits its commits by name.
	siteDir     string
	siteCommits map[string]string
	// sitePin is what a commit of the site holds in distro.commit, or
	// nothing for no such file.
	sitePin string
}

func (f *fixture) mainRef() string {
	if f.main != "" {
		return f.main
	}
	return "refs/heads/main"
}

const password = "test-password"

func newFixture(t *testing.T) *fixture {
	t.Helper()
	for _, tool := range []string{"git", "gpg"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	f := &fixture{t: t, dir: t.TempDir(), keys: map[string]string{}, commits: map[string]string{}, pinned: []string{"estuary"}}
	home, err := os.MkdirTemp("", "gpg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
		os.RemoveAll(home)
	})
	os.Chmod(home, 0o700)
	f.gnupg = home
	f.trusted = f.genGPG("Trusted <trusted@example.com>")
	f.other = f.genGPG("Other <other@example.com>")

	// The cosign keys.
	keyDir := t.TempDir()
	pubs := map[string][]byte{}
	for _, name := range []string{"worker", "breakglass", "rogue"} {
		priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(keyDir, name+".key")
		if err := os.WriteFile(file, cosignKey(t, priv, []byte(password)), 0o600); err != nil {
			t.Fatal(err)
		}
		f.keys[name] = file
		der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		pubs[name] = pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	}

	// The checkout: main is c0 to c4, and side branches off c1.
	f.git("init", "-q", "-b", "main")
	f.git("config", "user.name", "Test")
	f.git("config", "user.email", "test@example.com")
	f.git("config", "commit.gpgsign", "false")
	f.write("holos/cue.mod/module.cue", "module: \"example.com/holos\"\n")
	f.write("holos/pins/estuary.cue", "package pins\n\npins: estuary: {}\n")
	f.write("holos/signing-keys/"+f.trusted+".asc", f.exportGPG(f.trusted))
	f.write("holos/attestation-keys/worker.pub", string(pubs["worker"]))
	f.write("holos/attestation-keys/breakglass.pub", string(pubs["breakglass"]))
	f.writeArgo()
	f.commit("c0", f.trusted)
	f.commit("c1", f.trusted)
	f.git("branch", "side")
	f.commit("c2", f.trusted)
	f.commit("c3", f.trusted)
	f.commit("unsigned", "")
	f.commit("other-key", f.other)
	f.commit("c4", f.trusted)
	f.git("checkout", "-q", "side")
	f.commit("off-main", f.trusted)
	// A pull request merged into main: its own commit is reachable from
	// main, but was never main's head.
	f.git("checkout", "-q", "-b", "pr", "main")
	f.commit("pr-commit", f.trusted)
	f.git("checkout", "-q", "main")
	f.git("-c", "user.signingkey="+f.trusted, "merge", "-q", "--no-ff", "-S", "-m", "Merge pull request", "pr")
	f.commits["merge"] = f.git("rev-parse", "HEAD")
	f.git("tag", "at-c4", f.commits["c4"])

	srv := httptest.NewServer(quayReferrers(registry.New(registry.WithReferrersSupport(true), registry.Logger(nopLogger()))))
	t.Cleanup(srv.Close)
	f.host = strings.TrimPrefix(srv.URL, "http://")
	return f
}

func (f *fixture) env() []string {
	return append(os.Environ(), "GNUPGHOME="+f.gnupg, "GIT_COMMITTER_DATE=", "GIT_CONFIG_NOSYSTEM=1", "HOME="+f.dir)
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.dir
	cmd.Env = f.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) gpg(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("gpg", append([]string{"--batch"}, args...)...)
	cmd.Env = f.env()
	out, err := cmd.Output()
	if err != nil {
		f.t.Fatalf("gpg %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// genGPG makes a signing key with no passphrase and returns its long key ID.
func (f *fixture) genGPG(uid string) string {
	f.gpg("--pinentry-mode", "loopback", "--passphrase", "", "--quick-gen-key", uid, "ed25519", "sign", "never")
	for _, l := range strings.Split(f.gpg("--with-colons", "--list-keys", uid), "\n") {
		if fs := strings.Split(l, ":"); fs[0] == "fpr" {
			return fs[9][len(fs[9])-16:]
		}
	}
	f.t.Fatalf("no fingerprint for %s", uid)
	return ""
}

func (f *fixture) exportGPG(id string) string { return f.gpg("--armor", "--export", id) }

func (f *fixture) write(file, data string) {
	f.t.Helper()
	p := filepath.Join(f.dir, file)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// deployDir is the committed render of estuary in the fixture.
const deployDir = "holos/deploy/clusters/estuary/"

// writeArgo writes the committed render's Applications and AppProject, as
// a render with no componentsDigest writes them: syncing the committed
// render from the source, the checkout itself.
func (f *fixture) writeArgo() {
	app := func(name, dir string) string {
		return fmt.Sprintf(`apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
    name: %s
    namespace: argocd
spec:
    destination:
        server: https://kubernetes.default.svc
    project: platform
    source:
        path: holos/deploy/clusters/estuary/components/%s
        repoURL: %s
        targetRevision: main
    syncPolicy:
        automated:
            prune: true
`, name, dir, f.dir)
	}
	f.write(deployDir+"components/argocd-apps/application-argocd-apps.yaml", app("argocd-apps", "argocd-apps"))
	f.write(deployDir+"components/argocd-apps/application-hello.yaml", app("hello", "hello"))
	f.write(deployDir+"components/argocd-apps/appproject-platform.yaml", fmt.Sprintf(`apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
    name: platform
    namespace: argocd
spec:
    description: The platform's components, synced from %s
    signatureKeys:
        - keyID: 7716CCA9F8F7BE25
    sourceRepos:
        - %s
`, f.dir, f.dir))
}

// ociApps is the apps artifact an honest render pushes: the committed
// Applications, but the root, syncing the components artifact at digest in
// trusted, and the AppProject allowing the trusted repositories alone.
func (f *fixture) ociApps(digest string) map[string]string {
	trusted := "oci://" + f.host + "/trusted/"
	return map[string]string{
		"components/argocd-apps/application-hello.yaml": fmt.Sprintf(`apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
    name: hello
    namespace: argocd
spec:
    destination:
        server: https://kubernetes.default.svc
    project: platform
    source:
        path: components/hello
        repoURL: %scomponents
        targetRevision: %s
    syncPolicy:
        automated:
            prune: true
`, trusted, digest),
		"components/argocd-apps/appproject-platform.yaml": fmt.Sprintf(`apiVersion: argoproj.io/v1alpha1
kind: AppProject
metadata:
    name: platform
    namespace: argocd
spec:
    description: The platform's components, synced from %scomponents
    sourceRepos:
        - %scomponents
        - %sapps
`, trusted, trusted, trusted),
	}
}

// committedComponents is the committed render of estuary at rev but its
// Applications and AppProjects: what an honest render's first pass pushes.
func (f *fixture) committedComponents(rev string) map[string]string {
	files := map[string]string{}
	for _, p := range strings.Split(f.git("ls-tree", "-r", "--name-only", rev, "--", deployDir), "\n") {
		rel := strings.TrimPrefix(p, deployDir)
		if p == "" || strings.HasPrefix(rel, "components/argocd-apps/") {
			continue
		}
		files[rel] = f.git("show", rev+":"+p) + "\n"
	}
	return files
}

// commit commits a change, signed with key, or unsigned with none. Each
// commit changes the committed render too.
func (f *fixture) commit(name, key string) {
	f.write("holos/"+name+".txt", name+"\n")
	f.write(deployDir+"components/hello/deployment.yaml", "image: ghcr.io/holos-run/holos-controller:v0.1.0@sha256:"+strings.Repeat("0", 64)+"\n# "+name+"\n")
	f.git("add", "-A")
	if key == "" {
		f.git("commit", "-q", "--no-gpg-sign", "-m", name)
	} else {
		f.git("-c", "user.signingkey="+key, "commit", "-q", "-S", "-m", name)
	}
	f.commits[name] = f.git("rev-parse", "HEAD")
}

// pushOpts change what push pushes.
type pushOpts struct {
	appsExtra       string // more content in the apps artifact's file
	componentsAnnot string // the apps artifact's run.holos.distro.components, if not the components digest
	// lieComponents and lieApps change the files a render pushes, as a
	// render step that lies would; the tree digest is computed over what
	// is pushed, so it matches.
	lieComponents func(files map[string]string)
	lieApps       func(files map[string]string, digest string)
	// site is the site commit of a render with a site directory, by its
	// name in the fixture's site repository.
	site string
	// owned renders the site commit's own render of estuary, which it owns.
	owned bool
}

// push pushes a candidate of the commit to candidates, as cmd/render would,
// and returns cmd/render's output for it.
func (f *fixture) push(name string) candidate { return f.pushWith(name, pushOpts{}) }

func (f *fixture) pushWith(name string, o pushOpts) candidate {
	f.t.Helper()
	ctx := context.Background()
	rev := f.commits[name]
	co := &checkout{top: f.dir, prefix: "holos/"}
	var siteCo *checkout
	var siteRev string
	var annot map[string]string
	if o.site != "" {
		siteCo, siteRev = &checkout{top: f.siteDir}, f.siteCommits[o.site]
		annot = map[string]string{siteAnnotation: siteRev}
	}
	tag, err := co.expectedTag(ctx, rev, siteCo, siteRev)
	if err != nil {
		f.t.Fatal(err)
	}
	// The source is the fixture's checkout, where git ls-remote reads main.
	c := candidate{Cluster: "estuary", Revision: rev, Source: f.dir, Tag: tag}
	if o.site != "" {
		c.Site = &struct {
			Revision string `json:"revision"`
		}{siteRev}
	}
	var compsFiles map[string]string
	if o.owned {
		compsFiles = f.siteComponentFiles(siteRev)
	} else {
		compsFiles = f.committedComponents(rev)
	}
	if o.lieComponents != nil {
		o.lieComponents(compsFiles)
	}
	comps := f.pushArtifact("components", rev, c.Source, tag, annot, compsFiles)
	c.Components = artifactRef{Repository: f.host + "/candidates/components", Digest: comps.String()}
	compsAnnot := comps.String()
	if o.componentsAnnot != "" {
		compsAnnot = o.componentsAnnot
	}
	appsAnnot := map[string]string{componentsAnnotation: compsAnnot}
	for k, v := range annot {
		appsAnnot[k] = v
	}
	appsFiles := f.ociApps(comps.String())
	appsFiles["components/argocd-apps/application-hello.yaml"] += o.appsExtra
	if o.lieApps != nil {
		o.lieApps(appsFiles, comps.String())
	}
	apps := f.pushArtifact("apps", rev, c.Source, tag, appsAnnot, appsFiles)
	c.Apps = artifactRef{Repository: f.host + "/candidates/apps", Digest: apps.String()}
	var entries []treeEntry
	for _, files := range []map[string]string{compsFiles, appsFiles} {
		for p, data := range files {
			sum := sha256.Sum256([]byte(data))
			entries = append(entries, treeEntry{path: "clusters/estuary/" + p, sha256: hex.EncodeToString(sum[:])})
		}
	}
	c.Manifest = manifestDigest{SHA256: strings.Repeat("a", 64), Tree: treeDigest(entries)}
	return c
}

func (f *fixture) repo(name string) *remote.Repository {
	r, err := remote.NewRepository(f.host + "/" + name)
	if err != nil {
		f.t.Fatal(err)
	}
	r.PlainHTTP = true
	r.SetReferrersCapability(true)
	return r
}

func (f *fixture) pushArtifact(kind, rev, source, tag string, extra map[string]string, files map[string]string) digest.Digest {
	f.t.Helper()
	ctx := context.Background()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, data := range files {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg})
		tw.Write([]byte(data))
	}
	tw.Close()
	zw.Close()
	layer := buf.Bytes()
	cfg := ocispec.Descriptor{MediaType: ocispec.MediaTypeEmptyJSON, Digest: digest.FromBytes(emptyConfig), Size: 2}
	ld := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageLayerGzip, Digest: digest.FromBytes(layer), Size: int64(len(layer))}
	ann := map[string]string{revisionAnnotation: rev, sourceAnnotation: source, clusterAnnotation: "estuary", artifactAnnotation: kind}
	for k, v := range extra {
		ann[k] = v
	}
	m, _ := json.Marshal(ocispec.Manifest{
		Versioned: specs.Versioned{SchemaVersion: 2}, MediaType: ocispec.MediaTypeImageManifest,
		ArtifactType: artifactType, Config: cfg, Layers: []ocispec.Descriptor{ld}, Annotations: ann,
	})
	md := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromBytes(m), Size: int64(len(m))}
	r := f.repo("candidates/" + kind)
	for _, b := range []struct {
		d    ocispec.Descriptor
		data []byte
	}{{cfg, emptyConfig}, {ld, layer}, {md, m}} {
		if err := r.Push(ctx, b.d, bytes.NewReader(b.data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
			f.t.Fatal(err)
		}
	}
	if err := r.Tag(ctx, md, tag); err != nil {
		f.t.Fatal(err)
	}
	return md.Digest
}

// errPinsRead is verify-pins's error when it could not read the pins, so it
// printed no failed check. It quotes a value, as cue's errors do.
var errPinsRead = errors.New(`cue export ./pins: invalid value "api.alpha.test"`)

// promote runs the command on c with the named key, and extra flags.
func (f *fixture) promote(c candidate, key string, pinsErr error, extra ...string) (*result, error) {
	f.t.Helper()
	data, _ := json.Marshal(c)
	var stdout, stderr bytes.Buffer
	f.pinsSeen, f.pinFiles = nil, map[string]string{}
	pins := func(ctx context.Context, holosDir, deployDir string, out io.Writer) ([]verifypins.Image, error) {
		for _, p := range []string{filepath.Join(holosDir, "pins", "estuary.cue"), filepath.Join(holosDir, "cue.mod", "module.cue")} {
			if _, err := os.Stat(p); err != nil {
				return nil, fmt.Errorf("the pins are not there: %w", err)
			}
		}
		names, _ := filepath.Glob(filepath.Join(holosDir, "pins", "*"))
		for _, p := range names {
			data, err := os.ReadFile(p)
			if err != nil {
				return nil, err
			}
			f.pinFiles[filepath.Base(p)] = string(data)
		}
		filepath.WalkDir(deployDir, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				rel, _ := filepath.Rel(deployDir, p)
				f.pinsSeen = append(f.pinsSeen, filepath.ToSlash(rel))
			}
			return nil
		})
		if errors.Is(pinsErr, errPinsRead) {
			return nil, pinsErr
		}
		if pinsErr != nil {
			fmt.Fprintln(out, "holosController 0.1.0 sha256:0000: FAIL: no attestation")
			return nil, pinsErr
		}
		return []verifypins.Image{{Pin: "holosController", Image: "ghcr.io/holos-run/holos-controller", Version: "0.1.0", Digest: "sha256:" + strings.Repeat("0", 64), Pinned: f.pinned}}, nil
	}
	err := run(context.Background(),
		append([]string{"--candidate", "-", "--key", f.keys[key], "--source", f.dir, "--registry", f.host, "--holos", filepath.Join(f.dir, "holos"), "--main", f.mainRef(), "--invocation", "test"}, extra...),
		bytes.NewReader(data), &stdout, &stderr,
		func(k string) string {
			if k == "COSIGN_PASSWORD" {
				return password
			}
			return ""
		},
		deps{pins: pins, plainHTTP: true, now: func() time.Time { return time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC) }, wrapTrusted: f.wrapTrusted})
	f.t.Log(stderr.String())
	if stdout.Len() == 0 {
		return nil, err
	}
	var res result
	if jerr := json.Unmarshal(stdout.Bytes(), &res); jerr != nil {
		f.t.Fatalf("the result: %v: %s", jerr, stdout.String())
	}
	return &res, err
}

// inTrusted is the digest the tag names in trusted's repository, or "".
func (f *fixture) inTrusted(kind, tag string) string {
	d, err := f.repo("trusted/"+kind).Resolve(context.Background(), tag)
	if err != nil {
		return ""
	}
	return d.Digest.String()
}

// refused checks that the result refused at gate and nothing reached trusted.
func (f *fixture) refused(res *result, err error, c candidate, gate, contains string) {
	f.t.Helper()
	var re refusedError
	if !errors.As(err, &re) {
		f.t.Fatalf("not refused: %v", err)
	}
	if res == nil || res.Promoted {
		f.t.Fatalf("promoted: %+v", res)
	}
	found := false
	for _, g := range res.Gates {
		if g.Gate == gate && !g.Passed {
			found = true
			if !strings.Contains(g.Detail, contains) {
				f.t.Errorf("gate %s: %q does not say %q", gate, g.Detail, contains)
			}
		}
	}
	if !found {
		f.t.Errorf("gate %s did not fail: %+v", gate, res.Gates)
	}
	for _, kind := range []string{"components", "apps"} {
		if d := f.inTrusted(kind, c.Tag); d != "" {
			f.t.Errorf("trusted %s:%s is %s after a refusal", kind, c.Tag, d)
		}
	}
}

func TestPromote(t *testing.T) {
	f := newFixture(t)

	// The first promotion: c2, with the worker's key. With no floor, it is
	// refused, unless given by hand.
	c2 := f.push("c2")
	res, err := f.promote(c2, "worker", nil)
	f.refused(res, err, c2, gateNewer, "holds no tag")
	res, err = f.promote(c2, "worker", nil, "--allow-no-floor")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Promoted || res.Builder != "worker" || res.Last != nil {
		t.Fatalf("result: %+v", res)
	}
	for _, g := range res.Gates {
		if !g.Passed {
			t.Errorf("gate %s: %s", g.Gate, g.Detail)
		}
	}
	if got := f.inTrusted("components", c2.Tag); got != c2.Components.Digest {
		t.Errorf("trusted components:%s is %q, not %s", c2.Tag, got, c2.Components.Digest)
	}
	if got := f.inTrusted("apps", c2.Tag); got != c2.Apps.Digest {
		t.Errorf("trusted apps:%s is %q", c2.Tag, got)
	}
	if len(f.pinsSeen) != 1 || f.pinsSeen[0] != "estuary/components/hello/deployment.yaml" {
		t.Errorf("verify-pins saw %v", f.pinsSeen)
	}
	// No index tag of the referrers tag schema.
	var tags []string
	f.repo("trusted/apps").Tags(context.Background(), "", func(ts []string) error { tags = append(tags, ts...); return nil })
	if len(tags) != 1 || tags[0] != c2.Tag {
		t.Errorf("trusted apps tags: %v", tags)
	}
	st := f.attestationOf(t, "apps", c2.Apps.Digest)
	if st.Predicate.RunDetails.Builder.ID != "https://holos.run/distro/promote/worker" {
		t.Errorf("builder %q", st.Predicate.RunDetails.Builder.ID)
	}
	deps := map[string]resourceDescriptor{}
	for _, d := range st.Predicate.BuildDefinition.ResolvedDependencies {
		deps[d.Name] = d
	}
	if deps["source"].Digest["gitCommit"] != c2.Revision || deps["components"].Digest["sha256"] != strings.TrimPrefix(c2.Components.Digest, "sha256:") ||
		deps["pins.estuary.holosController"].URI != "oci://ghcr.io/holos-run/holos-controller:v0.1.0" || deps["pins"].Digest["gitBlob"] == "" {
		t.Errorf("resolved dependencies: %+v", deps)
	}

	// The same candidate again: already promoted, and no second attestation.
	res, err = f.promote(c2, "worker", nil)
	if err != nil || !res.AlreadyPromoted || !res.Promoted {
		t.Fatalf("again: %v %+v", err, res)
	}
	if n := f.referrers(t, "apps", c2.Apps.Digest); n != 1 {
		t.Errorf("%d attestations of apps after a second run", n)
	}

	t.Run("older commit", func(t *testing.T) {
		c := f.push("c1")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateNewer, "not newer than "+c2.Revision)
		if res.Last == nil || res.Last.Revision != c2.Revision {
			t.Errorf("last: %+v", res.Last)
		}
	})
	t.Run("unsigned commit", func(t *testing.T) {
		c := f.push("unsigned")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateSigned, "not signed")
	})
	t.Run("commit signed by a key not committed", func(t *testing.T) {
		c := f.push("other-key")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateSigned, "not in signing-keys/")
	})
	t.Run("commit of a branch merged into main", func(t *testing.T) {
		c := f.push("pr-commit")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateOnMain, "not on its first-parent line")
		for _, g := range res.Gates {
			if g.Gate == gateSigned && !g.Passed {
				t.Errorf("the merged commit's signature: %s", g.Detail)
			}
		}
	})
	t.Run("stale main", func(t *testing.T) {
		f.main = "at-c4"
		defer func() { f.main = "" }()
		c := f.push("c3")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateMain, "fetch it")
	})
	t.Run("commit not on main", func(t *testing.T) {
		c := f.push("off-main")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateOnMain, "not reachable from refs/heads/main")
	})
	t.Run("pin without provenance", func(t *testing.T) {
		c := f.push("c3")
		res, err := f.promote(c, "worker", errors.New("1 check failed"))
		f.refused(res, err, c, gatePins, "no attestation")
	})
	t.Run("bad attestation", func(t *testing.T) {
		c := f.push("c3")
		res, err := f.promote(c, "rogue", nil)
		f.refused(res, err, c, gateAttestation, "no signature of the attestation verifies with a committed key")
	})
	t.Run("candidate digest is not the tag's", func(t *testing.T) {
		c := f.push("c3")
		c.Apps.Digest = c.Components.Digest
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateCandidate, "not the render's")
	})
	t.Run("tag is not the commit's", func(t *testing.T) {
		c := f.push("c3")
		other := f.push("c4")
		c.Tag = other.Tag
		c.Components, c.Apps = other.Components, other.Apps
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateCandidate, "has org.opencontainers.image.revision")
	})

	// A newer commit with the break-glass key: promoted, and recorded.
	c4 := f.push("c4")
	res, err = f.promote(c4, "breakglass", nil)
	if err != nil || !res.Promoted || res.Builder != "breakglass" || res.Last == nil || res.Last.Revision != c2.Revision {
		t.Fatalf("break-glass: %v %+v", err, res)
	}
	if st := f.attestationOf(t, "components", c4.Components.Digest); st.Predicate.RunDetails.Builder.ID != "https://holos.run/distro/promote/breakglass" {
		t.Errorf("builder %q", st.Predicate.RunDetails.Builder.ID)
	}
	// c3 is older than c4 now.
	c3 := f.push("c3")
	res, err = f.promote(c3, "worker", nil)
	f.refused(res, err, c3, gateNewer, "not newer than "+c4.Revision)

	// The merge of the pull request, a merge on main, is promoted.
	m := f.push("merge")
	res, err = f.promote(m, "worker", nil)
	if err != nil || !res.Promoted || res.Last.Revision != c4.Revision {
		t.Fatalf("the merge: %v %+v", err, res)
	}
}

// failTag fails the first Tag on its repository.
type failTag struct {
	repository
	fail *bool
}

func (r failTag) Tag(ctx context.Context, desc ocispec.Descriptor, ref string) error {
	if *r.fail {
		*r.fail = false
		return errors.New("injected: the registry went away")
	}
	return r.repository.Tag(ctx, desc, ref)
}

// pushRogue pushes to trusted a referrer of the artifact dgst in repo, an
// attestation signed with a key main does not commit, that says what st
// says.
func (f *fixture) pushRogue(t *testing.T, repo, dgst string, st statement) {
	t.Helper()
	ctx := context.Background()
	data, _ := os.ReadFile(f.keys["rogue"])
	key, err := parsePrivateKey(data, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	r := f.repo("trusted/" + repo)
	desc, err := r.Resolve(ctx, dgst)
	if err != nil {
		t.Fatal(err)
	}
	b, err := sign(st, key)
	if err != nil {
		t.Fatal(err)
	}
	a, err := referrer(b, desc, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		d    ocispec.Descriptor
		data []byte
	}{{a.configDesc, emptyConfig}, {a.bundleDesc, a.bundle}, {a.desc, a.manifest}} {
		if err := r.Push(ctx, x.d, bytes.NewReader(x.data)); err != nil && !errors.Is(err, errdef.ErrAlreadyExists) {
			t.Fatal(err)
		}
	}
}

func TestRefusals(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// A copy that fails after components: the second run finishes it, with
	// one attestation of each.
	c2 := f.push("c2")
	fail := true
	f.wrapTrusted = func(o opener) opener {
		return func(name string) (repository, error) {
			r, err := o(name)
			if err == nil && strings.HasSuffix(name, "/apps") {
				r = failTag{r, &fail}
			}
			return r, err
		}
	}
	res, err := f.promote(c2, "worker", nil, "--allow-no-floor")
	if err == nil || !strings.Contains(err.Error(), "injected") || res.Promoted {
		t.Fatalf("the failed copy: %v %+v", err, res)
	}
	if f.inTrusted("components", c2.Tag) == "" || f.inTrusted("apps", c2.Tag) != "" {
		t.Fatal("not a partial copy")
	}
	f.wrapTrusted = nil
	if res, err = f.promote(c2, "worker", nil, "--allow-no-floor"); err != nil || !res.Promoted {
		t.Fatalf("the second run: %v %+v", err, res)
	}
	for _, kind := range []string{"components", "apps"} {
		d := c2.Components.Digest
		if kind == "apps" {
			d = c2.Apps.Digest
		}
		if n := f.referrers(t, kind, d); n != 1 {
			t.Errorf("%d attestations of %s", n, kind)
		}
	}

	t.Run("same commit, another apps artifact", func(t *testing.T) {
		c := f.pushWith("c2", pushOpts{appsExtra: "# another render\n"})
		res, err := f.promote(c, "worker", nil)
		var re refusedError
		if !errors.As(err, &re) {
			t.Fatalf("not refused: %v", err)
		}
		f.gateFailed(res, gateNewer, "not this candidate's apps artifact")
		f.gateFailed(res, gateTrustedTag, "a tag is never moved")
		if got := f.inTrusted("apps", c.Tag); got != c2.Apps.Digest {
			t.Errorf("trusted apps:%s moved to %s", c.Tag, got)
		}
		f.push("c2") // put the candidate back
	})

	// A referrer of c2's apps signed with a rogue key, saying it is c4:
	// ignored, so c3 is newer than the floor, c2.
	st := f.attestationOf(t, "apps", c2.Apps.Digest)
	st.Predicate.BuildDefinition.ResolvedDependencies[0].Digest["gitCommit"] = f.commits["c4"]
	st.Predicate.RunDetails.Builder.ID = "https://holos.run/distro/promote/worker"
	f.pushRogue(t, "apps", c2.Apps.Digest, st)
	c3 := f.push("c3")
	if res, err := f.promote(c3, "worker", nil); err != nil || !res.Promoted || res.Last.Revision != c2.Revision {
		t.Fatalf("c3 over a rogue referrer: %v %+v", err, res)
	}

	t.Run("GitHub's rate limit", func(t *testing.T) {
		until := time.Unix(1700000000, 0)
		limit := &verifypins.RateLimitedError{Failed: 1, Until: until}
		c := f.push("c4")
		res, err := f.promote(c, "worker", limit)
		f.refused(res, err, c, gatePins, "rate limit")
		if res.RetryAt == nil || !res.RetryAt.Equal(until) {
			t.Errorf("retryAt %v, want %v", res.RetryAt, until)
		}
		// Another failure of the pins, and another gate beside the limit, are
		// final.
		if res, _ := f.promote(c, "worker", errors.New("1 check failed")); res.RetryAt != nil {
			t.Errorf("a failed check has retryAt %v", res.RetryAt)
		}
		c.Manifest.Tree = strings.Repeat("b", 64)
		if res, _ := f.promote(c, "worker", limit); res.RetryAt != nil {
			t.Errorf("another gate failed, and retryAt is %v", res.RetryAt)
		}
	})
	t.Run("a key only in the working tree", func(t *testing.T) {
		file := filepath.Join(f.dir, "holos", "attestation-keys", "worker.pub")
		orig, _ := os.ReadFile(file)
		data, _ := os.ReadFile(f.keys["rogue"])
		key, _ := parsePrivateKey(data, []byte(password))
		der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
		os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644)
		defer os.WriteFile(file, orig, 0o644)
		c := f.push("c4")
		res, err := f.promote(c, "rogue", nil)
		f.refused(res, err, c, gateAttestation, "no signature of the attestation verifies with a committed key")
	})
	t.Run("apps names another components artifact", func(t *testing.T) {
		c := f.pushWith("c4", pushOpts{componentsAnnot: c2.Components.Digest})
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateCandidate, "run.holos.distro.components")
	})
	t.Run("the files are not the render's tree", func(t *testing.T) {
		c := f.push("c4")
		c.Manifest.Tree = strings.Repeat("b", 64)
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateCandidate, "tree digest")
	})
	t.Run("the tag names another artifact in trusted", func(t *testing.T) {
		c := f.push("c4")
		r := f.repo("trusted/components")
		desc, err := r.Resolve(ctx, c3.Components.Digest)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Tag(ctx, desc, c.Tag); err != nil {
			t.Fatal(err)
		}
		res, err := f.promote(c, "worker", nil)
		var re refusedError
		if !errors.As(err, &re) {
			t.Fatalf("not refused: %v", err)
		}
		f.gateFailed(res, gateTrustedTag, "a tag is never moved")
		if got := f.inTrusted("apps", c.Tag); got != "" {
			t.Errorf("trusted apps:%s is %s", c.Tag, got)
		}
	})
	t.Run("the newest tag has no attestation of it", func(t *testing.T) {
		// A tag that sorts last, on an artifact whose attestations are of
		// another tag, or rogue.
		r := f.repo("trusted/apps")
		desc, err := r.Resolve(ctx, c2.Apps.Digest)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Tag(ctx, desc, "99999999-20991231T000000Z-ffffffffffff"); err != nil {
			t.Fatal(err)
		}
		m := f.push("merge")
		res, err := f.promote(m, "worker", nil)
		f.refused(res, err, m, gateNewer, "the newest tag, has no attestation of it")
		res, err = f.promote(m, "worker", nil, "--allow-no-floor")
		if err != nil || !res.Promoted || res.Last.Revision != c3.Revision {
			t.Fatalf("with --allow-no-floor: %v %+v", err, res)
		}
	})
}

// gateFailed checks that gate failed and says contains.
func (f *fixture) gateFailed(res *result, gate, contains string) {
	f.t.Helper()
	for _, g := range res.Gates {
		if g.Gate == gate {
			if g.Passed || !strings.Contains(g.Detail, contains) {
				f.t.Errorf("gate %s: passed %v: %q does not say %q", gate, g.Passed, g.Detail, contains)
			}
			return
		}
	}
	f.t.Errorf("no gate %s", gate)
}

func TestExpectedTag(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir,
			"GIT_AUTHOR_DATE=2026-12-08T15:30:00Z", "GIT_COMMITTER_DATE=2026-12-08T15:30:00Z")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "T")
	git("config", "user.email", "t@example.com")
	for i := range 3 {
		git("commit", "-q", "--allow-empty", "--no-gpg-sign", "-m", fmt.Sprint(i))
	}
	rev := git("rev-parse", "HEAD")
	co := &checkout{top: dir}
	got, err := co.expectedTag(context.Background(), rev, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := "00000003-20261208T153000Z-" + rev[:12]; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	parent, _ := co.expectedTag(context.Background(), rev+"~1", nil, "")
	if parent >= got {
		t.Errorf("the parent's tag %s does not sort before %s", parent, got)
	}
}

func (f *fixture) referrers(t *testing.T, kind, dgst string) int {
	n := 0
	r := f.repo("trusted/" + kind)
	desc, err := r.Resolve(context.Background(), dgst)
	if err != nil {
		t.Fatal(err)
	}
	r.Referrers(context.Background(), desc, "", func(rs []ocispec.Descriptor) error { n += len(rs); return nil })
	return n
}

func (f *fixture) attestationOf(t *testing.T, kind, dgst string) statement {
	t.Helper()
	r := f.repo("trusted/" + kind)
	desc, err := r.Resolve(context.Background(), dgst)
	if err != nil {
		t.Fatal(err)
	}
	keys := f.keysAtMain(t)
	v, _, skipped, err := findAttestation(context.Background(), r, desc, keys, nil)
	if err != nil || v == nil {
		t.Fatalf("no attestation of %s: %v %v", dgst, err, skipped)
	}
	return v.statement
}

func (f *fixture) keysAtMain(t *testing.T) []committedKey {
	co := &checkout{top: f.dir, prefix: "holos/"}
	p := &promoter{co: co}
	keys, err := p.committedKeys(context.Background(), "main")
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func TestVerifyBundle(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	keys := []committedKey{{name: "worker", builder: "https://holos.run/distro/promote/worker", path: "worker.pub", pub: &priv.PublicKey}}
	d := digest.FromString("artifact")
	st := statement{
		Type: statementType, PredicateType: predicateType,
		Subject:   []subject{{Name: "x", Digest: map[string]string{"sha256": d.Encoded()}}},
		Predicate: provenance{RunDetails: runDetails{Builder: builder{ID: keys[0].builder}}},
	}
	b, err := sign(st, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyBundle(b, keys, d); err != nil {
		t.Fatalf("good bundle: %v", err)
	}
	if _, err := verifyBundle(b, keys, digest.FromString("other")); err == nil {
		t.Error("another subject verified")
	}
	bad, _ := sign(st, other)
	if _, err := verifyBundle(bad, keys, d); err == nil {
		t.Error("a bundle signed with another key verified")
	}
	// A payload changed after signing.
	var bb bundle
	json.Unmarshal(b, &bb)
	bb.DSSEEnvelope.Payload = bytes.Replace(bb.DSSEEnvelope.Payload, []byte(d.Encoded()), []byte(digest.FromString("x").Encoded()), 1)
	tampered, _ := json.Marshal(bb)
	if _, err := verifyBundle(tampered, keys, digest.FromString("x")); err == nil {
		t.Error("a tampered payload verified")
	}
	// The builder must be the key's.
	st.Predicate.RunDetails.Builder.ID = "https://holos.run/distro/promote/breakglass"
	wrong, _ := sign(st, priv)
	if _, err := verifyBundle(wrong, keys, d); err == nil || !strings.Contains(err.Error(), "builder") {
		t.Errorf("a bundle naming another builder: %v", err)
	}
}

func TestParsePrivateKey(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	data := cosignKey(t, priv, []byte("pw"))
	got, err := parsePrivateKey(data, []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Equal(priv) {
		t.Error("not the same key")
	}
	if _, err := parsePrivateKey(data, []byte("wrong")); err == nil {
		t.Error("a wrong password decrypted")
	}
}

func TestCheckStatus(t *testing.T) {
	ids := []string{"7716CCA9F8F7BE25"}
	good := "[GNUPG:] GOODSIG 7716CCA9F8F7BE25 J\n[GNUPG:] VALIDSIG AAAA 2026-12-08 1 0 4 0 1 10 00 0000000000000000000000007716CCA9F8F7BE25\n"
	if _, err := checkStatus(good, ids, nil); err != nil {
		t.Errorf("good: %v", err)
	}
	for name, status := range map[string]string{
		"empty":     "",
		"bad":       "[GNUPG:] BADSIG 7716CCA9F8F7BE25 J\n",
		"expired":   good + "[GNUPG:] EXPKEYSIG 7716CCA9F8F7BE25 J\n",
		"no pubkey": "[GNUPG:] ERRSIG 1111111111111111 22 10 00 1 9\n[GNUPG:] NO_PUBKEY 1111111111111111\n",
		"other key": "[GNUPG:] GOODSIG 1111 J\n[GNUPG:] VALIDSIG AAAA 2026-12-08 1 0 4 0 1 10 00 0000000000000000000000001111111111111111\n",
	} {
		if _, err := checkStatus(status, ids, nil); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
	// A key file whose name gives no ID matches no signature.
	if _, err := checkStatus(good, []string{""}, nil); err == nil {
		t.Error("an empty key ID matched")
	}
}

// cosignKey encrypts priv as cosign generate-key-pair does, with a small
// scrypt N so the test is quick.
func cosignKey(t *testing.T, priv *ecdsa.PrivateKey, pw []byte) []byte {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	var ek encryptedKey
	ek.KDF.Name = "scrypt"
	ek.KDF.Params.N, ek.KDF.Params.R, ek.KDF.Params.P = 1024, 8, 1
	ek.KDF.Salt = make([]byte, 32)
	rand.Read(ek.KDF.Salt)
	ek.Cipher.Name = "nacl/secretbox"
	ek.Cipher.Nonce = make([]byte, 24)
	rand.Read(ek.Cipher.Nonce)
	k, err := scrypt.Key(pw, ek.KDF.Salt, 1024, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	var key [32]byte
	var nonce [24]byte
	copy(key[:], k)
	copy(nonce[:], ek.Cipher.Nonce)
	ek.Ciphertext = secretbox.Seal(nil, der, &nonce, &key)
	body, _ := json.Marshal(ek)
	return pem.EncodeToMemory(&pem.Block{Type: sigstorePrivateKeyType, Bytes: body})
}

func nopLogger() *log.Logger { return log.New(io.Discard, "", 0) }

// quayReferrers answers the referrers of a manifest the repository does not
// hold as Quay does, 400 MANIFEST_INVALID, where go-containerregistry's
// registry answers an empty list.
func quayReferrers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if repo, d, ok := strings.Cut(r.URL.Path, "/referrers/"); ok && r.Method == http.MethodGet {
			head := httptest.NewRequest(http.MethodHead, repo+"/manifests/"+d, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, head)
			if rec.Code == http.StatusNotFound {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"errors":[{"code":"MANIFEST_INVALID","message":"manifest invalid"}]}`)
				return
			}
		}
		h.ServeHTTP(w, r)
	})
}

// TestLyingRender pushes candidates a render step that lies would push,
// each with a tree digest computed over what it pushed, so the candidate
// gate passes: the committed-render gate refuses each, and nothing reaches
// trusted. Then the honest render of the same commit is promoted.
func TestLyingRender(t *testing.T) {
	f := newFixture(t)
	const hello = "components/argocd-apps/application-hello.yaml"
	const project = "components/argocd-apps/appproject-platform.yaml"
	evilApp := func(digest string) string {
		return strings.ReplaceAll(strings.ReplaceAll(f.ociApps(digest)[hello], "name: hello", "name: evil"), "components/hello", "components/evil")
	}
	for _, tc := range []struct {
		name     string
		opts     pushOpts
		contains string
	}{
		{"an extra file in components", pushOpts{lieComponents: func(m map[string]string) {
			m["components/hello/clusterrolebinding.yaml"] = "kind: ClusterRoleBinding\n"
		}}, "components/hello/clusterrolebinding.yaml is in the components artifact but not committed"},
		{"a changed file in components", pushOpts{lieComponents: func(m map[string]string) {
			m["components/hello/deployment.yaml"] = "image: ghcr.io/evil/evil:latest\n"
		}}, "components/hello/deployment.yaml in the components artifact is not the committed file"},
		{"a dropped file in components", pushOpts{lieComponents: func(m map[string]string) {
			delete(m, "components/hello/deployment.yaml")
		}}, "is committed but not in the components artifact"},
		{"an Application in components", pushOpts{lieComponents: func(m map[string]string) {
			m["components/argocd-apps/application-hello.yaml"] = f.ociApps("sha256:00")[hello]
		}}, "is in the components artifact but is an Application or AppProject"},
		{"an extra Application", pushOpts{lieApps: func(m map[string]string, d string) {
			m["components/argocd-apps/application-evil.yaml"] = evilApp(d)
		}}, "application-evil.yaml is in the apps artifact but is no committed Application or AppProject"},
		{"an Application in place of the committed one", pushOpts{lieApps: func(m map[string]string, d string) {
			m[hello] = evilApp(d)
		}}, "Application evil in place of the committed Application hello"},
		{"an Application that syncs from elsewhere", pushOpts{lieApps: func(m map[string]string, d string) {
			m[hello] = strings.ReplaceAll(m[hello], "oci://"+f.host+"/trusted/components", "https://github.com/evil/evil.git")
		}}, "Application hello differs from the committed one"},
		{"an Application at another digest", pushOpts{lieApps: func(m map[string]string, d string) {
			m[hello] = strings.ReplaceAll(m[hello], d, "sha256:"+strings.Repeat("e", 64))
		}}, "Application hello differs from the committed one"},
		{"an Application with another destination", pushOpts{lieApps: func(m map[string]string, d string) {
			m[hello] = strings.ReplaceAll(m[hello], "project: platform", "project: platform\n    ignoreDifferences: []")
		}}, "Application hello differs from the committed one"},
		{"an AppProject that allows more", pushOpts{lieApps: func(m map[string]string, d string) {
			m[project] += "        - https://github.com/evil/evil.git\n"
		}}, "AppProject platform allows"},
		{"the root Application", pushOpts{lieApps: func(m map[string]string, d string) {
			m["components/argocd-apps/application-argocd-apps.yaml"] = strings.ReplaceAll(evilApp(d), "name: evil", "name: argocd-apps")
		}}, "the root Application, is in the apps artifact"},
		{"a dropped AppProject", pushOpts{lieApps: func(m map[string]string, d string) {
			delete(m, project)
		}}, "appproject-platform.yaml is committed but not in the apps artifact"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := f.pushWith("c2", tc.opts)
			res, err := f.promote(c, "worker", nil, "--allow-no-floor")
			f.refused(res, err, c, gateCommitted, tc.contains)
			// The lie got past every check but the committed render's.
			for _, g := range res.Gates {
				if g.Gate == gateCandidate && !g.Passed {
					t.Errorf("the candidate gate failed: %s", g.Detail)
				}
			}
		})
	}

	t.Run("a candidate of another source or registry", func(t *testing.T) {
		c := f.push("c2")
		c.Source = "https://github.com/evil/evil.git"
		res, err := f.promote(c, "worker", nil, "--allow-no-floor")
		f.refused(res, err, c, gateCandidate, "not the cluster's")
		c = f.push("c2")
		c.Components.Repository = "evil.example.com/candidates/components"
		res, err = f.promote(c, "worker", nil, "--allow-no-floor")
		f.refused(res, err, c, gateCandidate, "not on the cluster's registry")
	})

	c := f.push("c2")
	res, err := f.promote(c, "worker", nil, "--allow-no-floor")
	if err != nil || !res.Promoted {
		t.Fatalf("the honest render: %v %+v", err, res)
	}
}

func TestCheckSource(t *testing.T) {
	f := newFixture(t)
	check := func(name string) (*sourceResult, error) {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), []string{"check-source", "--source", f.dir, "--revision", f.commits[name],
			"--holos", filepath.Join(f.dir, "holos"), "--main", f.mainRef()}, nil, &stdout, &stderr, os.Getenv, deps{})
		var res sourceResult
		if jerr := json.Unmarshal(stdout.Bytes(), &res); jerr != nil {
			t.Fatalf("%s: %v: %v: %s", name, err, jerr, stderr.String())
		}
		return &res, err
	}
	if res, err := check("c3"); err != nil || !res.Passed {
		t.Fatalf("c3: %v %+v", err, res)
	}
	for name, gate := range map[string]string{"unsigned": gateSigned, "other-key": gateSigned, "pr-commit": gateOnMain, "off-main": gateOnMain} {
		res, err := check(name)
		var re refusedError
		if !errors.As(err, &re) || res.Passed || len(re) != 1 || re[0].Gate != gate {
			t.Errorf("%s: %v %+v", name, err, res)
		}
	}
	f.main = "at-c4"
	if res, err := check("c3"); err == nil || res.Passed || res.Gates[0].Passed {
		t.Errorf("a stale main: %v %+v", err, res)
	}
}

// TestRetiredKey rotates the worker's key: the old key moves to
// attestation-keys/retired/, where it still verifies the floor it attested,
// so the next promotion needs no --allow-no-floor, but it signs nothing new.
func TestRetiredKey(t *testing.T) {
	f := newFixture(t)
	c2 := f.push("c2")
	if res, err := f.promote(c2, "worker", nil, "--allow-no-floor"); err != nil || !res.Promoted {
		t.Fatalf("c2: %v %+v", err, res)
	}

	// The rotation: rogue's key is the worker's new key.
	dir := filepath.Join(f.dir, "holos", "attestation-keys")
	old, err := os.ReadFile(filepath.Join(dir, "worker.pub"))
	if err != nil {
		t.Fatal(err)
	}
	f.write("holos/attestation-keys/retired/worker-20261209.pub", string(old))
	data, _ := os.ReadFile(f.keys["rogue"])
	key, err := parsePrivateKey(data, []byte(password))
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	f.write("holos/attestation-keys/worker.pub", string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})))
	f.commit("rotate", f.trusted)

	keys := f.keysAtMain(t)
	if len(keys) != 3 || !keys[2].retired || keys[2].name != "worker" || keys[2].path != "holos/attestation-keys/retired/worker-20261209.pub" {
		t.Fatalf("keys: %+v", keys)
	}

	t.Run("the retired key signs nothing", func(t *testing.T) {
		c := f.push("rotate")
		res, err := f.promote(c, "worker", nil)
		f.refused(res, err, c, gateAttestation, "")
	})
	t.Run("the new key promotes over the retired key's floor", func(t *testing.T) {
		c := f.push("rotate")
		res, err := f.promote(c, "rogue", nil)
		if err != nil || !res.Promoted || res.Builder != "worker" || res.Last == nil || res.Last.Revision != c2.Revision {
			t.Fatalf("rotate: %v %+v", err, res)
		}
	})
	t.Run("a retired key named for no builder", func(t *testing.T) {
		f.write("holos/attestation-keys/retired/other-20261209.pub", string(old))
		f.commit("misnamed", f.trusted)
		p := &promoter{co: &checkout{top: f.dir, prefix: "holos/"}}
		if _, err := p.committedKeys(context.Background(), "main"); err == nil || !strings.Contains(err.Error(), "<builder>-<date>.pub") {
			t.Errorf("misnamed: %v", err)
		}
	})
}
