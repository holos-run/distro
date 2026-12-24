package rendertest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// kroControllerVar makes a test that runs KRO a failure rather than a skip when
// what it needs is missing: etcd and kube-apiserver, KRO's controller, or cue,
// as CI's KRO controller job sets it.
const kroControllerVar = "KRO_CONTROLLER_ENVTEST"

// kroForTest returns the directory of the API server's binaries and the
// controller of the image that the kro component, whose objects kroObjs are,
// runs. Without them, or without cue, it skips the test, or fails it with
// kroControllerVar=1.
func kroForTest(t *testing.T, kroObjs []map[string]any) (assets, bin string) {
	t.Helper()
	need := func(format string, args ...any) {
		t.Helper()
		if os.Getenv(kroControllerVar) == "1" {
			t.Fatalf(kroControllerVar+"=1 and "+format, args...)
		}
		t.Skipf(format+" (set "+kroControllerVar+"=1 to fail)", args...)
	}
	if assets = envtestAssets(); assets == "" {
		need("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)")
	}
	if _, err := exec.LookPath("cue"); err != nil {
		need("cue is not on PATH")
	}
	image := fmt.Sprint(field(findKind(t, kroObjs, "Deployment", "kro"), "spec", "template", "spec", "containers").([]any)[0].(map[string]any)["image"])
	bin, err := imageBinaryRetry(t, image, "kro", kroController)
	if err != nil {
		need("KRO's controller from %s: %v", image, err)
	}
	return assets, bin
}

// marinaComponent is the path of a component of marina's render, relative to
// the repository's root.
func marinaComponent(c string) string {
	return path.Join("holos", "deploy", "clusters", "marina", "components", c)
}

// childKinds are the group/kind pairs of the definitions' children, but the
// kinds of the definitions themselves, whose CRDs KRO generates.
func childKinds(rgds ...map[string]any) map[string]bool {
	own := map[string]bool{}
	for _, rgd := range rgds {
		schema := rgd["spec"].(map[string]any)["schema"].(map[string]any)
		own[fmt.Sprint(schema["group"])+"/"+fmt.Sprint(schema["kind"])] = true
	}
	out := map[string]bool{}
	for _, rgd := range rgds {
		for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
			tpl := resourceObject(r)
			gv := fmt.Sprint(tpl["apiVersion"])
			g := ""
			if i := strings.LastIndex(gv, "/"); i >= 0 {
				g = gv[:i]
			}
			if k := g + "/" + fmt.Sprint(tpl["kind"]); !own[k] {
				out[k] = true
			}
		}
	}
	return out
}

// resourceObject is a definition's resource's object: its template, or the
// object an external reference reads, whose kind KRO needs the CRD of too.
func resourceObject(r any) map[string]any {
	m := r.(map[string]any)
	if tpl, ok := m["template"].(map[string]any); ok {
		return tpl
	}
	ref, _ := m["externalRef"].(map[string]any)
	return ref
}

// childCRDFiles are the files of marina's render, relative to the
// repository's root, that hold the CRDs of the kinds the definitions'
// children are, of the API groups an API server does not serve itself.
func childCRDFiles(t *testing.T, worlds ...[]map[string]any) []string {
	t.Helper()
	want := map[string]bool{}
	for _, defs := range worlds {
		for k := range childKinds(defs...) {
			want[k] = true
		}
	}
	root := repoRoot(t)
	files, err := filepath.Glob(filepath.Join(root, marinaComponent("*"), "customresourcedefinition-*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	var out []string
	for _, f := range files {
		for _, o := range decodeAll(t, f) {
			spec, _ := o["spec"].(map[string]any)
			names, _ := spec["names"].(map[string]any)
			k := fmt.Sprint(spec["group"]) + "/" + fmt.Sprint(names["kind"])
			if want[k] && !found[k] {
				found[k] = true
				rel, _ := filepath.Rel(root, f)
				out = append(out, filepath.ToSlash(rel))
			}
		}
	}
	for k := range want {
		g := strings.Split(k, "/")[0]
		builtin := g == "" || g == "apps" || g == "rbac.authorization.k8s.io" || g == "policy" || g == "batch" || g == "networking.k8s.io"
		if !builtin && !found[k] {
			t.Fatalf("marina's render has no CRD for the child kind %s", k)
		}
	}
	sort.Strings(out)
	return out
}

// imageRE splits an image reference pinned by digest.
var imageRE = regexp.MustCompile(`^([^/]+)/([^:@]+)(:[^@]+)?@(sha256:[0-9a-f]{64})$`)

// What imageBinary reads may be at most this large.
const (
	maxManifest = 4 << 20
	maxLayer    = 200 << 20
	maxBinary   = 500 << 20
)

// fileSHA256 is the hex SHA-256 of a file.
func fileSHA256(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

var imageBinaryMu sync.Mutex

// imageBinaryRetry is imageBinary, tried a second time after a failure, as a
// registry or its storage can fail one request.
//
// One test at a time reads it, so that tests in parallel neither read the
// image twice nor find a binary another is still writing.
func imageBinaryRetry(t *testing.T, image, name, file string) (string, error) {
	t.Helper()
	imageBinaryMu.Lock()
	defer imageBinaryMu.Unlock()
	bin, err := imageBinary(t, image, name, file)
	if err != nil {
		t.Logf("reading /%s from %s: %v; trying once more", file, image, err)
		time.Sleep(3 * time.Second)
		bin, err = imageBinary(t, image, name, file)
	}
	return bin, err
}

// kroController is KRO's controller in its image, which ko builds.
const kroController = "ko-app/controller"

// imageBinary is the path of a copy of file, a program in image, pinned by its
// index digest: read from the registry, each manifest and layer checked against
// its digest, and cached by the digest in the directory name of the user's
// cache.
func imageBinary(t *testing.T, image, name, file string) (string, error) {
	t.Helper()
	m := imageRE.FindStringSubmatch(image)
	if m == nil {
		return "", fmt.Errorf("%s is not pinned by a sha256 digest", image)
	}
	registry, repo, digest := m[1], m[2], m[4]
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	dir := filepath.Join(cache, "holos-rendertest", name, strings.TrimPrefix(digest, "sha256:"), runtime.GOARCH)
	bin := filepath.Join(dir, path.Base(file))
	sumFile := bin + ".sha256"
	// A cached binary is used only if it still hashes to the sum recorded
	// when it was extracted from the verified layer; otherwise it is read
	// again.
	if want, err := os.ReadFile(sumFile); err == nil {
		if got, err := fileSHA256(bin); err == nil && got == strings.TrimSpace(string(want)) {
			return bin, nil
		}
		_ = os.Remove(bin)
		_ = os.Remove(sumFile)
	}
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("%s runs on linux, not %s", image, runtime.GOOS)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	token, err := pullToken(client, registry, repo)
	if err != nil {
		return "", err
	}
	// limit bounds what a response may be: an index or a manifest is a few
	// KiB, a layer of these images up to a hundred MiB.
	fetch := func(kind, ref, want string, limit int64, accept ...string) ([]byte, error) {
		req, err := http.NewRequest("GET", fmt.Sprintf("https://%s/v2/%s/%s/%s", registry, repo, kind, ref), nil)
		if err != nil {
			return nil, err
		}
		for _, a := range accept {
			req.Header.Add("Accept", a)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, fmt.Errorf("GET %s %s: %s", kind, ref, resp.Status)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return nil, err
		}
		if int64(len(b)) > limit {
			return nil, fmt.Errorf("%s %s is larger than %d bytes", kind, ref, limit)
		}
		sum := sha256.Sum256(b)
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != want {
			return nil, fmt.Errorf("%s %s has digest %s", kind, want, got)
		}
		return b, nil
	}
	idx, err := fetch("manifests", digest, digest, maxManifest, "application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json")
	if err != nil {
		return "", err
	}
	var index struct {
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if err := json.Unmarshal(idx, &index); err != nil {
		return "", err
	}
	manifestDigest := ""
	for _, x := range index.Manifests {
		if x.Platform.OS == "linux" && x.Platform.Architecture == runtime.GOARCH {
			manifestDigest = x.Digest
		}
	}
	if manifestDigest == "" {
		return "", fmt.Errorf("%s has no linux/%s image", image, runtime.GOARCH)
	}
	mb, err := fetch("manifests", manifestDigest, manifestDigest, maxManifest, "application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json")
	if err != nil {
		return "", err
	}
	var manifest struct {
		Layers []struct {
			Digest string `json:"digest"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(mb, &manifest); err != nil {
		return "", err
	}
	// The program is in one of the last layers; look from the last.
	for i := len(manifest.Layers) - 1; i >= 0; i-- {
		layer, err := fetch("blobs", manifest.Layers[i].Digest, manifest.Layers[i].Digest, maxLayer)
		if err != nil {
			return "", err
		}
		zr, err := gzip.NewReader(bytes.NewReader(layer))
		if err != nil {
			return "", err
		}
		tr := tar.NewReader(zr)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			} else if err != nil {
				return "", err
			}
			if strings.TrimPrefix(h.Name, "/") != file || h.Typeflag != tar.TypeReg {
				continue
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			tmp, err := os.CreateTemp(dir, path.Base(file)+"-*")
			if err != nil {
				return "", err
			}
			h256 := sha256.New()
			n, err := io.Copy(io.MultiWriter(tmp, h256), io.LimitReader(tr, maxBinary+1))
			tmp.Close()
			if err != nil {
				return "", err
			}
			if n > maxBinary {
				return "", fmt.Errorf("%s: /%s is larger than %d bytes", image, file, maxBinary)
			}
			if err := os.Chmod(tmp.Name(), 0o755); err != nil {
				return "", err
			}
			if err := os.Rename(tmp.Name(), bin); err != nil {
				return "", err
			}
			return bin, os.WriteFile(sumFile, []byte(hex.EncodeToString(h256.Sum(nil))+"\n"), 0o644)
		}
	}
	return "", fmt.Errorf("%s has no /%s", image, file)
}

// pullToken is an anonymous token to read repo with, from GitHub's registry,
// which wants one for a public image too, and is empty for any other.
func pullToken(client *http.Client, registry, repo string) (string, error) {
	if registry != "ghcr.io" {
		return "", nil
	}
	resp, err := client.Get("https://ghcr.io/token?service=ghcr.io&scope=repository:" + repo + ":pull")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("a token for %s: %s", repo, resp.Status)
	}
	var out struct {
		Token string `json:"token"`
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, maxManifest)).Decode(&out)
	return out.Token, err
}

// kroArgs are the kro Deployment's arguments with its environment
// substituted, the controller namespace kro, no metrics or probe server, and
// the leader election's namespace, which a pod would find itself.
func kroArgs(t *testing.T, objects []map[string]any) []string {
	t.Helper()
	dep := findKind(t, objects, "Deployment", "kro")
	c := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	env := map[string]string{}
	for _, e := range c["env"].([]any) {
		m := e.(map[string]any)
		if v, ok := m["value"].(string); ok {
			env[fmt.Sprint(m["name"])] = v
		} else {
			env[fmt.Sprint(m["name"])] = "kro" // metadata.namespace
		}
	}
	env["KRO_METRICS_BIND_ADDRESS"] = "0"
	env["KRO_HEALTH_PROBE_BIND_ADDRESS"] = "0"
	ref := regexp.MustCompile(`\$\(([A-Z0-9_]+)\)`)
	var args []string
	for _, a := range c["args"].([]any) {
		args = append(args, ref.ReplaceAllStringFunc(fmt.Sprint(a), func(s string) string { return env[ref.FindStringSubmatch(s)[1]] }))
	}
	return append(args, "--leader-election-namespace", "kro")
}

// kroProcess is KRO's controller, running as its ServiceAccount.
type kroProcess struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	log    string
}

// startKRO runs bin with args against s as system:serviceaccount:kro:kro,
// through a kubeconfig that impersonates it with the admin's token.
func startKRO(t *testing.T, s *apiServer, bin string, args []string, name string) *kroProcess {
	t.Helper()
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	cfg := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: envtest
  cluster:
    server: %s
    insecure-skip-tls-verify: true
users:
- name: kro
  user:
    token: %s
    as: system:serviceaccount:kro:kro
    as-groups: [system:serviceaccounts, system:serviceaccounts:kro, system:authenticated]
contexts:
- name: envtest
  context: {cluster: envtest, user: kro}
current-context: envtest
`, s.url, s.token)
	if err := os.WriteFile(kubeconfig, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &kroProcess{cancel: cancel, log: filepath.Join(dir, name+".log")}
	p.cmd = exec.CommandContext(ctx, bin, args...)
	p.cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfig)
	f, _ := os.Create(p.log)
	p.cmd.Stdout, p.cmd.Stderr = f, f
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.stop)
	return p
}

func (p *kroProcess) stop() {
	if p.cmd.Process != nil && p.cmd.ProcessState == nil {
		p.cancel()
		_ = p.cmd.Wait()
	}
}

func (p *kroProcess) tail() string {
	b, _ := os.ReadFile(p.log)
	return tail(string(b), 40)
}

// waitUntil is waitFor with a deadline of d, and what to show if it passes.
func waitUntil(t *testing.T, d time.Duration, what string, f func() bool, why func() string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s:\n%s", d, what, why())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// readyKinds are the kinds whose controllers report Ready, which the
// definition's readyWhen reads, with who writes their status on marina.
var readyKinds = []struct {
	path string
	as   identity
}{
	{"/apis/keycloak.holos.run/v1alpha1/groups", asController},
	{"/apis/keycloak.holos.run/v1alpha1/groupmemberships", asController},
	{"/apis/keycloak.holos.run/v1alpha1/clients", asController},
	{"/apis/quay.holos.run/v1alpha1/organizations", asController},
	{"/apis/quay.holos.run/v1alpha1/repositories", asController},
	{"/apis/substrate.holos.run/v1alpha1/atespaces", asController},
	{"/apis/authenticator.holos.run/v1alpha1/groupgrants", asAuthn},
}

// standIn does what the controllers this test does not run would do, until
// ctx ends: it sets the Ready condition of every object of readyKinds for its
// generation, as holos-controller and holos-authenticator do, and finalizes a
// deleted Namespace, as the namespace controller does once it is empty.
func standIn(ctx context.Context, s *apiServer) {
	list := func(p string) []map[string]any {
		code, body := s.call("GET", p, nil, nil, false)
		if code != 200 {
			return nil
		}
		var l struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.Unmarshal([]byte(body), &l)
		return l.Items
	}
	for ctx.Err() == nil {
		for _, k := range readyKinds {
			for _, o := range list(k.path) {
				gen := meta(o)["generation"]
				ready := false
				st, _ := o["status"].(map[string]any)
				conds, _ := st["conditions"].([]any)
				for _, c := range conds {
					m := c.(map[string]any)
					// A test may say that a member has no Keycloak user.
					if m["type"] == "Ready" && (m["status"] == "True" || m["reason"] == "MemberNotFound") && fmt.Sprint(m["observedGeneration"]) == fmt.Sprint(gen) {
						ready = true
					}
				}
				if ready || meta(o)["deletionTimestamp"] != nil {
					continue
				}
				o["status"] = map[string]any{"conditions": []any{map[string]any{
					"type": "Ready", "status": "True", "reason": "Reconciled", "message": "the test's stand-in",
					"observedGeneration": gen, "lastTransitionTime": time.Now().UTC().Format(time.RFC3339),
				}}}
				as := k.as
				s.call("PUT", objectPath(o, true)+"/status", o, &as, false)
			}
		}
		for _, ns := range list("/api/v1/namespaces") {
			if meta(ns)["deletionTimestamp"] == nil {
				continue
			}
			ns["spec"] = map[string]any{"finalizers": []any{}}
			s.call("PUT", "/api/v1/namespaces/"+fmt.Sprint(meta(ns)["name"])+"/finalize", ns, nil, false)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// apply creates o as id, or replaces the one that exists.
func (s *apiServer) apply(o map[string]any, id identity) {
	s.t.Helper()
	o = copyObject(o)
	code, body := s.call("GET", objectPath(o, true), nil, nil, false)
	switch code {
	case 404:
		if code, msg := s.call("POST", objectPath(o, false), o, &id, false); code != 201 {
			s.t.Fatalf("create %s %v: %d %s", o["kind"], meta(o)["name"], code, msg)
		}
	case 200:
		var cur map[string]any
		_ = json.Unmarshal([]byte(body), &cur)
		meta(o)["resourceVersion"] = meta(cur)["resourceVersion"]
		if f, ok := meta(cur)["finalizers"]; ok {
			meta(o)["finalizers"] = f
		}
		if code, msg := s.call("PUT", objectPath(o, true), o, &id, false); code != 200 {
			s.t.Fatalf("update %s %v: %d %s", o["kind"], meta(o)["name"], code, msg)
		}
	default:
		s.t.Fatalf("get %s %v: %d %s", o["kind"], meta(o)["name"], code, body)
	}
}
