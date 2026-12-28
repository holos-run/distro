package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/registry"
	"github.com/opencontainers/go-digest"
	"github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/registry/remote"
)

// moduleHost is a registry of CUE modules on this computer, and a key that
// signs them.
type moduleHost struct {
	t    *testing.T
	host string
	key  *ecdsa.PrivateKey
}

func newModuleHost(t *testing.T) *moduleHost {
	t.Helper()
	srv := httptest.NewServer(registry.New(registry.WithReferrersSupport(true), registry.Logger(log.New(io.Discard, "", 0))))
	t.Cleanup(srv.Close)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &moduleHost{t: t, host: strings.TrimPrefix(srv.URL, "http://"), key: key}
}

// cueRegistry is the CUE_REGISTRY that names the registry.
func (h *moduleHost) cueRegistry() string { return h.host + "+insecure" }

// keys is a holos.keys that trusts the key for every module of
// packages.example.com.
func (h *moduleHost) keys() string {
	h.t.Helper()
	der, err := x509.MarshalPKIXPublicKey(&h.key.PublicKey)
	if err != nil {
		h.t.Fatal(err)
	}
	return "packages.example.com/... " + base64.StdEncoding.EncodeToString(der) + "\n"
}

// push stores a manifest of the layers in the module's repository, with its
// tag if it has one.
func (h *moduleHost) push(path, tag string, m ocispec.Manifest, layers map[string][]byte) ocispec.Descriptor {
	h.t.Helper()
	ctx := context.Background()
	repository, _, _ := strings.Cut(path, "@")
	repo, err := remote.NewRepository(h.host + "/" + repository)
	if err != nil {
		h.t.Fatal(err)
	}
	repo.PlainHTTP = true
	blob := func(mediaType string, data []byte) ocispec.Descriptor {
		d := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
		if err := repo.Push(ctx, d, bytes.NewReader(data)); err != nil {
			h.t.Fatal(err)
		}
		return d
	}
	m.Versioned = specs.Versioned{SchemaVersion: 2}
	m.MediaType = ocispec.MediaTypeImageManifest
	m.Config = blob(m.Config.MediaType, []byte("{}"))
	for i, l := range m.Layers {
		m.Layers[i] = blob(l.MediaType, layers[l.MediaType])
	}
	data, err := json.Marshal(m)
	if err != nil {
		h.t.Fatal(err)
	}
	d := ocispec.Descriptor{MediaType: m.MediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
	if tag == "" {
		tag = d.Digest.String()
	}
	if err := repo.PushReference(ctx, d, bytes.NewReader(data), tag); err != nil {
		h.t.Fatal(err)
	}
	return d
}

// publish pushes a module, such as packages.example.com/note@v0, with files
// beside its module file, as cue mod publish does.
func (h *moduleHost) publish(path, version string, files map[string]string) ocispec.Descriptor {
	h.t.Helper()
	module := fmt.Sprintf("module: %q\nlanguage: version: \"v0.11.1\"\nsource: kind: \"self\"\n", path)
	all := map[string]string{moduleFile: module}
	for name, data := range files {
		all[name] = data
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, data := range all {
		w, err := z.Create(name)
		if err != nil {
			h.t.Fatal(err)
		}
		if _, err := io.WriteString(w, data); err != nil {
			h.t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		h.t.Fatal(err)
	}
	const zipType, fileType = "application/zip", "application/vnd.cue.modulefile.v1"
	return h.push(path, version, ocispec.Manifest{
		Config: ocispec.Descriptor{MediaType: "application/vnd.cue.module.v1+json"},
		Layers: []ocispec.Descriptor{{MediaType: zipType}, {MediaType: fileType}},
	}, map[string][]byte{zipType: b.Bytes(), fileType: []byte(module)})
}

// sign signs a module as cosign 3 does: a Sigstore bundle, a referrer of the
// module's manifest, that names its digest, path and version.
func (h *moduleHost) sign(d ocispec.Descriptor, path, version string) {
	h.t.Helper()
	const payloadType, bundleType = "application/vnd.in-toto+json", "application/vnd.dev.sigstore.bundle.v0.3+json"
	payload := fmt.Sprintf(`{"_type":"https://in-toto.io/Statement/v1","subject":[{"digest":{"sha256":%q},"annotations":{"module":%q,"version":%q}}],"predicateType":"https://sigstore.dev/cosign/sign/v1","predicate":{}}`,
		d.Digest.Encoded(), path, version)
	hash := sha256.Sum256(fmt.Appendf(nil, "DSSEv1 %d %s %d %s", len(payloadType), payloadType, len(payload), payload))
	sig, err := ecdsa.SignASN1(rand.Reader, h.key, hash[:])
	if err != nil {
		h.t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	bundle := fmt.Sprintf(`{"dsseEnvelope":{"payload":%q,"payloadType":%q,"signatures":[{"sig":%q}]}}`, b64([]byte(payload)), payloadType, b64(sig))
	h.push(path, "", ocispec.Manifest{
		// The test's registry lists a referrer by the type of its config.
		Config:  ocispec.Descriptor{MediaType: bundleType},
		Layers:  []ocispec.Descriptor{{MediaType: bundleType}},
		Subject: &d,
	}, map[string][]byte{bundleType: []byte(bundle)})
}

// release publishes and signs a module.
func (h *moduleHost) release(path, version string, files map[string]string) {
	h.t.Helper()
	h.sign(h.publish(path, version, files), path, version)
}

// notePackage is the module of the tests, with a file that it embeds, as the
// packages of packages.holos.run have.
const notePackage = "packages.example.com/note@v0"

func noteFiles(note string) map[string]string {
	return map[string]string{
		"note.cue": `@extern(embed)

package note

#Note: _ @embed(file=note.json)
`,
		"note.json": fmt.Sprintf("{%q: %q}\n", "note", note),
	}
}

// moduleCUE is the module file of holos/ with deps added, a list of a path and
// a version each.
func moduleCUE(t *testing.T, deps ...[2]string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "holos", filepath.FromSlash(moduleFile)))
	if err != nil {
		t.Fatal(err)
	}
	out := string(data)
	for _, d := range deps {
		out += fmt.Sprintf("deps: %q: v: %q\n", d[0], d[1])
	}
	return out
}

// pin writes the files that pin modules into the site: the module file, the
// keys, and the holos.sum that holos module check writes in the site's cue/.
func (h *moduleHost) pin(r *renderer, site, module string) {
	h.t.Helper()
	cue := filepath.Join(site, siteCUE)
	writeFile(h.t, filepath.Join(cue, moduleFile), module)
	writeFile(h.t, filepath.Join(cue, keysFile), h.keys())
	var out bytes.Buffer
	c := r.command(context.Background(), cue, nil, "holos", "module", "check")
	c.Env = setenv(c.Env, "CUE_REGISTRY", h.cueRegistry())
	c.Stdout, c.Stderr = &out, &out
	if err := c.Run(); err != nil {
		h.t.Fatalf("holos module check: %v:\n%s", err, out.String())
	}
}

// moduleRenderer is a renderer of holos/ that takes modules from h, and
// the user's CUE cache, which a render must not touch.
func moduleRenderer(t *testing.T, h *moduleHost) (*renderer, *bytes.Buffer, string) {
	t.Helper()
	var stderr bytes.Buffer
	r, err := newRenderer(filepath.Join("..", "..", "holos"), &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.checkTools(context.Background()); err != nil {
		t.Fatalf("%v:\n%s", err, stderr.String())
	}
	cache := filepath.Join(t.TempDir(), "user-cache")
	r.env = setenv(r.env, "CUE_CACHE_DIR", cache)
	r.env = setenv(r.env, "CUE_REGISTRY", h.cueRegistry())
	return r, &stderr, cache
}

func TestReadSiteModules(t *testing.T) {
	top, holos, _ := checkout(t)
	writeFile(t, filepath.Join(holos, moduleFile), "module: \"example.com/holos\"\n")
	pinned := func(extra ...string) map[string]string {
		files := map[string]string{"site.cue": "", moduleFile: "", sumFile: "", keysFile: ""}
		for _, f := range extra {
			files[f] = ""
		}
		return files
	}
	without := func(name string) map[string]string {
		files := pinned()
		delete(files, name)
		return files
	}

	s, err := readSite(testSite(t, pinned()), holos, top)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{sumFile, keysFile, moduleFile}; !slices.Equal(slices.Sorted(slices.Values(s.modules)), slices.Sorted(slices.Values(want))) {
		t.Errorf("modules = %q, want %q", s.modules, want)
	}
	if want := []string{"site.cue"}; !slices.Equal(s.files, want) {
		t.Errorf("files = %q, want %q", s.files, want)
	}
	if s, err = readSite(testSite(t, map[string]string{"site.cue": ""}), holos, top); err != nil || len(s.modules) != 0 {
		t.Errorf("a site with no pins: modules = %q, %v", s.modules, err)
	}

	link := testSite(t, without(keysFile))
	if err := os.Symlink(filepath.Join(link, siteCUE, "site.cue"), filepath.Join(link, siteCUE, filepath.FromSlash(keysFile))); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, dir, err string
	}{
		{"local-module.cue", testSite(t, pinned("cue.mod/local-module.cue")), "of cue.mod/ a site has only"},
		{"a copy in pkg", testSite(t, pinned("cue.mod/pkg/packages.example.com/note/note.cue")), "of cue.mod/ a site has only"},
		{"a README", testSite(t, pinned("cue.mod/README.md")), "of cue.mod/ a site has only"},
		{"a link", link, "holos.keys: not a regular file"},
		{"no holos.sum", testSite(t, without(sumFile)), "has no " + sumFile},
		{"no holos.keys", testSite(t, without(keysFile)), "has no " + keysFile},
		{"no module.cue", testSite(t, without(moduleFile)), "has no " + moduleFile},
		{"pins alone", testSite(t, without("site.cue")), "no CUE file in its cue/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := readSite(tc.dir, holos, top); err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("err = %v, want %q", err, tc.err)
			}
		})
	}
}

// TestRemoveAll checks that a CUE cache, whose directories are read-only, goes
// with the temporary module.
func TestRemoveAll(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tmp")
	ro := filepath.Join(dir, "cue-cache", "mod")
	writeFile(t, filepath.Join(ro, "x.cue"), "")
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := removeAll(dir); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("%s: %v, want it gone", dir, err)
	}
}

// TestSiteModulesRefused checks each reason to refuse the modules of a site,
// before any of its CUE is loaded.
func TestSiteModulesRefused(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the tools holos/tools.sh installs", toolsVar)
	}
	t.Parallel()
	for _, tc := range []struct {
		name string
		// spoil makes a site with one good pin a bad one.
		spoil func(t *testing.T, h *moduleHost, r *renderer, cue string)
		err   string
	}{
		{
			name: "no signature",
			spoil: func(t *testing.T, h *moduleHost, _ *renderer, cue string) {
				h.publish(notePackage, "v0.2.0", noteFiles("unsigned"))
				writeFile(t, filepath.Join(cue, moduleFile), moduleCUE(t, [2]string{notePackage, "v0.2.0"}))
			},
			err: "packages.example.com/note@v0.2.0: no signature",
		},
		{
			name: "a signature for another version",
			spoil: func(t *testing.T, h *moduleHost, _ *renderer, cue string) {
				h.sign(h.publish(notePackage, "v0.2.0", noteFiles("old")), notePackage, "v0.1.0")
				writeFile(t, filepath.Join(cue, moduleFile), moduleCUE(t, [2]string{notePackage, "v0.2.0"}))
			},
			err: "the signature is for the module",
		},
		{
			name: "changed content, signed again",
			spoil: func(_ *testing.T, h *moduleHost, _ *renderer, _ string) {
				h.release(notePackage, "v0.1.0", noteFiles("changed"))
			},
			err: "the registry has the digest",
		},
		{
			name: "two major versions",
			spoil: func(t *testing.T, h *moduleHost, _ *renderer, cue string) {
				const v1 = "packages.example.com/note@v1"
				h.release(v1, "v1.0.0", noteFiles("one"))
				writeFile(t, filepath.Join(cue, moduleFile), moduleCUE(t, [2]string{notePackage, "v0.1.0"}, [2]string{v1, "v1.0.0"}))
			},
			err: "two major versions, v0.1.0 and v1.0.0",
		},
		{
			name: "a new version that holos.sum does not have",
			spoil: func(t *testing.T, h *moduleHost, _ *renderer, cue string) {
				h.release(notePackage, "v0.2.0", noteFiles("new"))
				writeFile(t, filepath.Join(cue, moduleFile), moduleCUE(t, [2]string{notePackage, "v0.2.0"}))
			},
			err: "holos.sum is not what holos module check writes",
		},
		{
			name: "a line that holos.sum has no module for",
			spoil: func(t *testing.T, _ *moduleHost, _ *renderer, cue string) {
				writeFile(t, filepath.Join(cue, moduleFile), moduleCUE(t))
			},
			err: "holos.sum is not what holos module check writes",
		},
		{
			name: "another key",
			spoil: func(t *testing.T, _ *moduleHost, _ *renderer, cue string) {
				writeFile(t, filepath.Join(cue, keysFile), newModuleHost(t).keys())
			},
			err: "does not trust",
		},
		{
			name: "no registry",
			spoil: func(_ *testing.T, _ *moduleHost, r *renderer, _ string) {
				r.env = setenv(r.env, "CUE_REGISTRY", "none")
			},
			err: "holos module check failed",
		},
		{
			name: "another language version than the module's",
			spoil: func(t *testing.T, _ *moduleHost, _ *renderer, cue string) {
				writeFile(t, filepath.Join(cue, moduleFile), "module: \"go.holos.run/distro/holos\"\nlanguage: version: \"v0.9.0\"\n")
			},
			err: "may differ from it only in deps",
		},
		{
			// CUE refuses it below language v0.17.0. A module with a later one
			// needs a check of its own in checkModuleFile.
			name: "a dep that names a replacement",
			spoil: func(t *testing.T, _ *moduleHost, _ *renderer, cue string) {
				writeFile(t, filepath.Join(cue, moduleFile), moduleCUE(t, [2]string{notePackage, "v0.1.0"})+
					fmt.Sprintf("deps: %q: replaceWith: \"./elsewhere\"\n", notePackage))
			},
			err: "cue.mod/module.cue: exit status 1",
		},
		{
			name: "a local-module.cue in the checkout",
			spoil: func(t *testing.T, _ *moduleHost, r *renderer, _ string) {
				holos := t.TempDir()
				for _, f := range []string{moduleFile, "cue.mod/local-module.cue"} {
					writeFile(t, filepath.Join(holos, f), moduleCUE(t))
				}
				r.holos = holos
			},
			err: "local-module.cue can replace a module",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newModuleHost(t)
			r, stderr, _ := moduleRenderer(t, h)
			h.release(notePackage, "v0.1.0", noteFiles("good"))
			dir := testSite(t, map[string]string{"site.cue": "package holos\n"})
			h.pin(r, dir, moduleCUE(t, [2]string{notePackage, "v0.1.0"}))
			tc.spoil(t, h, r, filepath.Join(dir, siteCUE))

			s, err := readSite(dir, r.holos, r.top)
			if err != nil {
				t.Fatal(err)
			}
			_, err = r.prepareSite(context.Background(), s)
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("err = %v, want %q:\n%s", err, tc.err, stderr.String())
			}
			if strings.Contains(stderr.String(), "cue vet") {
				t.Errorf("loaded the site's CUE before the check:\n%s", stderr.String())
			}
			if out := fmt.Sprint(stderr, err); strings.Contains(out, "holos-render-") {
				t.Errorf("names the temporary directory:\n%s", out)
			}
		})
	}
}

// TestSiteModules renders a site that pins a module and has a component made of
// it, and pins one that nothing imports, from an empty cache. It checks that the
// user's cache and the site's files are as they were.
func TestSiteModules(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the tools holos/tools.sh installs", toolsVar)
	}
	t.Parallel()
	h := newModuleHost(t)
	r, stderr, cache := moduleRenderer(t, h)
	h.release(notePackage, "v0.1.0", noteFiles("from the package"))
	const unused = "packages.example.com/unused@v0"
	h.release(unused, "v0.1.0", map[string]string{"unused.cue": "package unused\n"})
	site := siteDir(t, "", "")
	h.pin(r, site, moduleCUE(t, [2]string{notePackage, "v0.1.0"}, [2]string{unused, "v0.1.0"}))
	writeFile(t, filepath.Join(site, siteCUE, "components", "site-note", "site-note.cue"), `package holos

import "packages.example.com/note"

holos: spec: tasks: (#ResourcesTasks & {resources: ConfigMap: "site-note": {
	metadata: namespace: "default"
	data: note.#Note
}}).tasks
`)
	sum, err := os.ReadFile(filepath.Join(site, siteCUE, sumFile))
	if err != nil {
		t.Fatal(err)
	}

	out := filepath.Join(t.TempDir(), "out")
	if err := r.renderSite(context.Background(), site, out); err != nil {
		t.Fatalf("%v:\n%s", err, stderr.String())
	}
	cm, err := os.ReadFile(filepath.Join(out, "clusters", siteCluster, "components", "site-note", "configmap-site-note.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cm), "note: from the package") {
		t.Errorf("the ConfigMap is not the package's:\n%s", cm)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("%s: %v, want the user's cache left alone", cache, err)
	}
	if got, err := os.ReadFile(filepath.Join(site, siteCUE, sumFile)); err != nil || !bytes.Equal(got, sum) {
		t.Errorf("%s changed: %v", sumFile, err)
	}
}
