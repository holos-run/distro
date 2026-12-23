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

// upgradeVar makes TestAppDefinitionUpgrade a failure rather than a skip
// when what it needs is missing: etcd and kube-apiserver, the revision of the
// definition in force, or KRO's controller, as CI's App definition job sets it.
const upgradeVar = "APP_UPGRADE_ENVTEST"

// marinaComponent is the path of a component of marina's render, relative to
// the repository's root.
func marinaComponent(c string) string {
	return path.Join("holos", "deploy", "clusters", "marina", "components", c)
}

// treeAt are the objects of the YAML files under dir, relative to the
// repository's root, as they are at rev, or in the working tree when rev is
// "".
func treeAt(t *testing.T, rev, dir string) []map[string]any {
	t.Helper()
	if rev == "" {
		return decodeAll(t, filepath.Join(repoRoot(t), dir))
	}
	out, err := exec.Command("git", "-C", repoRoot(t), "ls-tree", "-r", "--name-only", rev, "--", dir+"/").Output()
	if err != nil {
		t.Fatalf("git ls-tree %s %s: %v", rev, dir, err)
	}
	var objects []map[string]any
	for _, f := range strings.Fields(string(out)) {
		if !strings.HasSuffix(f, ".yaml") {
			continue
		}
		data, ok := gitShow(t, rev, f)
		if !ok {
			t.Fatalf("%s:%s is listed but cannot be read", rev, f)
		}
		objects = append(objects, decodeBytes(t, rev+":"+f, data)...)
	}
	return objects
}

// world is what a revision of the platform puts on marina for an App: the
// CRDs of the children's kinds and KRO's, the kro and app-definition
// components, the definitions among them in the order they are applied,
// those an App nests first, and KRO's image.
type world struct {
	name  string
	crds  []map[string]any
	kro   []map[string]any
	app   []map[string]any
	rgd   map[string]any
	defs  []map[string]any
	image string
}

// nested is whether the world's App nests a Claim and a MachinesAPI.
func (w world) nested() bool { return len(w.defs) > 1 }

// creatorIssuer is the realm the world's app-record policy asks a new
// record's creator to have signed in to. The two worlds' differ in the change
// that moves a cluster's Keycloak to its public name (PublicNames), where an
// App made before the move must live on under the new policy.
func (w world) creatorIssuer(t *testing.T) string {
	t.Helper()
	policy, err := json.Marshal(findKind(t, w.app, "ValidatingAdmissionPolicy", "app-record"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`creator signed in to (https://[^ ,"]+), the realm`).FindSubmatch(policy)
	if m == nil {
		t.Fatalf("%s: the app-record policy names no realm a creator signs in to", w.name)
	}
	return string(m[1])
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

// definitions are the ResourceGraphDefinitions of the app-definition
// component's objects in the order they are applied, each after those whose
// kinds it nests, since KRO builds a definition from the CRDs it generates
// for them, and the App's last: by name among those whose nested kinds are
// all ahead of them. A definition that nests a kind of one behind it, as
// layer-app nests machinesapi's MachinesAPI, would otherwise wait on a CRD
// that is not there.
func definitions(t *testing.T, objects []map[string]any) []map[string]any {
	t.Helper()
	var rest []map[string]any
	var app map[string]any
	for _, o := range ofKind(objects, "ResourceGraphDefinition") {
		if meta(o)["name"] == "app" {
			app = o
			continue
		}
		rest = append(rest, o)
	}
	sort.Slice(rest, func(i, j int) bool { return fmt.Sprint(meta(rest[i])["name"]) < fmt.Sprint(meta(rest[j])["name"]) })
	// own is each definition's kind, by group/kind.
	own := map[string]bool{}
	for _, rgd := range rest {
		schema := rgd["spec"].(map[string]any)["schema"].(map[string]any)
		own[fmt.Sprint(schema["group"])+"/"+fmt.Sprint(schema["kind"])] = true
	}
	// needs are the kinds of other definitions rgd nests.
	needs := func(rgd map[string]any) []string {
		var out []string
		for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
			tpl := resourceObject(r)
			gv := fmt.Sprint(tpl["apiVersion"])
			g := ""
			if i := strings.LastIndex(gv, "/"); i >= 0 {
				g = gv[:i]
			}
			if k := g + "/" + fmt.Sprint(tpl["kind"]); own[k] {
				out = append(out, k)
			}
		}
		return out
	}
	var out []map[string]any
	placed := map[string]bool{}
	for len(rest) > 0 {
		i := -1
		for j, rgd := range rest {
			ok := true
			for _, k := range needs(rgd) {
				ok = ok && placed[k]
			}
			if ok {
				i = j
				break
			}
		}
		if i < 0 {
			var names []string
			for _, rgd := range rest {
				names = append(names, fmt.Sprint(meta(rgd)["name"]))
			}
			t.Fatalf("the definitions %s nest each other's kinds in a cycle", strings.Join(names, ", "))
		}
		schema := rest[i]["spec"].(map[string]any)["schema"].(map[string]any)
		placed[fmt.Sprint(schema["group"])+"/"+fmt.Sprint(schema["kind"])] = true
		out = append(out, rest[i])
		rest = append(rest[:i:i], rest[i+1:]...)
	}
	return append(out, app)
}

// loadWorld reads a revision's world, rev "" for the working tree. The CRDs
// are those marina's render holds for the children's kinds, found by name in
// the working tree and read at rev; a CRD rev does not have is the working
// tree's.
func loadWorld(t *testing.T, name, rev string, crdFiles []string) world {
	t.Helper()
	w := world{name: name}
	w.kro = treeAt(t, rev, marinaComponent("kro"))
	w.app = treeAt(t, rev, marinaComponent("app-definition"))
	w.rgd = findKind(t, w.app, "ResourceGraphDefinition", "app")
	w.defs = definitions(t, w.app)
	for _, f := range crdFiles {
		var objs []map[string]any
		if rev != "" {
			if data, ok := gitShow(t, rev, f); ok {
				objs = decodeBytes(t, rev+":"+f, data)
			}
		}
		if objs == nil {
			objs = decodeAll(t, filepath.Join(repoRoot(t), f))
		}
		w.crds = append(w.crds, objs...)
	}
	w.crds = append(w.crds, ofKind(w.kro, "CustomResourceDefinition")...)
	dep := findKind(t, w.kro, "Deployment", "kro")
	containers := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
	w.image = fmt.Sprint(containers[0].(map[string]any)["image"])
	return w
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

// What kroController reads may be at most this large.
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

var kroControllerMu sync.Mutex

// kroControllerRetry is kroController, tried a second time after a failure,
// as a registry or its storage can fail one request.
//
// One test at a time reads it, so that tests in parallel neither read the
// image twice nor find a binary another is still writing.
func kroControllerRetry(t *testing.T, image string) (string, error) {
	t.Helper()
	kroControllerMu.Lock()
	defer kroControllerMu.Unlock()
	bin, err := kroController(t, image)
	if err != nil {
		t.Logf("reading KRO's controller from %s: %v; trying once more", image, err)
		time.Sleep(3 * time.Second)
		bin, err = kroController(t, image)
	}
	return bin, err
}

// kroController is the path of KRO's controller binary from image, the
// image the kro component runs, pinned by its index digest: read from the
// registry, each manifest and layer checked against its digest, and cached
// by the digest in the user's cache directory.
func kroController(t *testing.T, image string) (string, error) {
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
	dir := filepath.Join(cache, "holos-rendertest", "kro", strings.TrimPrefix(digest, "sha256:"), runtime.GOARCH)
	bin := filepath.Join(dir, "controller")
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
	// limit bounds what a response may be: an index or a manifest is a few
	// KiB, a layer of this image tens of MiB.
	fetch := func(kind, ref, want string, limit int64, accept ...string) ([]byte, error) {
		req, err := http.NewRequest("GET", fmt.Sprintf("https://%s/v2/%s/%s/%s", registry, repo, kind, ref), nil)
		if err != nil {
			return nil, err
		}
		for _, a := range accept {
			req.Header.Add("Accept", a)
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
	// ko puts the binary, /ko-app/controller, in the last layer; look from
	// the last.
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
			if strings.TrimPrefix(h.Name, "/") != "ko-app/controller" || h.Typeflag != tar.TypeReg {
				continue
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return "", err
			}
			tmp, err := os.CreateTemp(dir, "controller-*")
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
				return "", fmt.Errorf("%s: /ko-app/controller is larger than %d bytes", image, maxBinary)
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
	return "", fmt.Errorf("%s has no /ko-app/controller", image)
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

// apply creates o as id, or replaces what is there, as Argo CD syncs.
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

// notHeld is where live does not hold want, every field want sets with the
// same value, as KRO's server-side apply leaves a child: "" if it does. A
// list must hold want's elements in order; live may hold more fields, which
// the API server and KRO add.
func notHeld(live, want any, path string) string {
	switch w := want.(type) {
	case map[string]any:
		l, ok := live.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s is %v, want an object", path, live)
		}
		for _, k := range sortedMapKeys(w) {
			if p := notHeld(l[k], w[k], path+"."+k); p != "" {
				return p
			}
		}
		return ""
	case []any:
		l, ok := live.([]any)
		if !ok || len(l) != len(w) {
			return fmt.Sprintf("%s is %v, want %v", path, live, want)
		}
		for i := range w {
			if p := notHeld(l[i], w[i], fmt.Sprintf("%s[%d]", path, i)); p != "" {
				return p
			}
		}
		return ""
	default:
		if fmt.Sprint(live) != fmt.Sprint(want) {
			return fmt.Sprintf("%s is %v, want %v", path, live, want)
		}
		return ""
	}
}

func sortedMapKeys(m map[string]any) []string {
	var k []string
	for key := range m {
		k = append(k, key)
	}
	sort.Strings(k)
	return k
}

func equalObjects(a, b map[string]any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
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

// TestAppDefinitionUpgrade applies the App definition of this change to a
// real KRO that holds an App made from the definition in force on main, and
// sees the App return to ACTIVE with exactly the new definition's children,
// as Argo CD's sync of the change would on marina.
//
// The KRO is the controller of the image the kro component runs, by its
// digest, read from the registry, against a kube-apiserver and etcd from
// setup-envtest, as system:serviceaccount:kro:kro with the rendered RBAC,
// under the rendered admission policies. A stand-in sets the Ready condition
// of the controllers' kinds, which the definition's readyWhen reads, and
// finalizes a deleted Namespace. In order:
//
//  1. main's world: the CRDs of the children's kinds, the kro and
//     app-definition components, and main's KRO; the definitions applied as
//     Argo CD, those the App nests first, and an App created as the
//     Machines service, which becomes ACTIVE with main's children.
//  2. this change's world, applied over it in the same order, with this
//     change's KRO if its image differs: the definitions become Ready at
//     their new generations, and the App ACTIVE with every child of the new
//     definitions and none that they removed, and stays so through two of
//     KRO's requeues. A change that splits the App into the Claim and the
//     MachinesAPI syncs over the App, deletes it, and sees every child of
//     either definition gone, then creates it again, as the rollout of the
//     split does with an App that lives across the sync.
//  3. a further revision, a key added to the project ConfigMap's data, which
//     reaches the App: the test's own check that a new revision is rolled
//     out to an App that exists, so step 2 is not passed by a KRO that
//     ignores a change.
//  4. the App deleted as the Machines service: KRO serves its finalizer,
//     deletes every child, and the App is gone.
//
// The definition in force is APP_DEFINITION_BASE's, or origin/main's. It
// needs etcd and kube-apiserver (KUBEBUILDER_ASSETS, or setup-envtest's
// store) and registry.k8s.io; without them it skips, unless
// APP_UPGRADE_ENVTEST=1, which CI's App definition job sets.
func TestAppDefinitionUpgrade(t *testing.T) {
	need := func(format string, args ...any) {
		t.Helper()
		if os.Getenv(upgradeVar) == "1" {
			t.Fatalf(upgradeVar+"=1 and "+format, args...)
		}
		t.Skipf(format+" (set "+upgradeVar+"=1 to fail)", args...)
	}
	assets := envtestAssets()
	if assets == "" {
		need("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)")
	}
	t.Parallel()
	rev := baseRevision(t)
	baseDefinition(t, rev)
	start := time.Now()

	next := loadWorld(t, "this change", "", nil)
	baseDefs := definitions(t, treeAt(t, rev, marinaComponent("app-definition")))
	crdFiles := childCRDFiles(t, baseDefs, next.defs)
	base := loadWorld(t, rev, rev, crdFiles)
	next = loadWorld(t, "this change", "", crdFiles)

	baseBin, err := kroControllerRetry(t, base.image)
	if err != nil {
		need("KRO's controller from %s: %v", base.image, err)
	}
	nextBin, err := kroControllerRetry(t, next.image)
	if err != nil {
		need("KRO's controller from %s: %v", next.image, err)
	}
	t.Logf("KRO from %s, then %s (%s)", base.image, next.image, time.Since(start).Round(time.Millisecond))

	s := startAPIServer(t, assets)
	t.Logf("kube-apiserver ready (%s)", time.Since(start).Round(time.Millisecond))

	// The namespaces the children are in, but the App's own, and KRO's.
	namespaces := map[string]bool{"kro": true}
	for _, w := range []world{base, next} {
		for _, rgd := range w.defs {
			for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
				md, _ := resourceObject(r)["metadata"].(map[string]any)
				if ns, ok := md["namespace"].(string); ok && !strings.Contains(ns, "${") {
					namespaces[ns] = true
				}
			}
		}
	}
	for ns := range namespaces {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	// Who writes on marina, but KRO, may do what RBAC decides: what refuses
	// them is admission.
	for _, id := range []identity{asArgoCD, asMachinesAPI, asController, asAuthn} {
		s.create(map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
			"metadata": map[string]any{"name": "test-" + strings.ReplaceAll(id.user, ":", "-")},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": id.user}},
		})
	}

	// install applies a world but its definitions: the CRDs, then the
	// components but the definitions and KRO's Deployment, each ClusterRole
	// that aggregates to KRO's bound to KRO directly (an API server alone
	// does not aggregate). The caller starts KRO, if it is another, and
	// applies the definitions as Argo CD after it, as a sync does
	// (applyDefinitions).
	install := func(w world) {
		t.Helper()
		for _, o := range w.crds {
			s.apply(o, admin)
		}
		waitUntil(t, time.Minute, "the CRDs to be served", func() bool {
			for _, o := range w.crds {
				spec := o["spec"].(map[string]any)
				version := ""
				for _, v := range spec["versions"].([]any) {
					if v.(map[string]any)["served"] == true {
						version = fmt.Sprint(v.(map[string]any)["name"])
					}
				}
				p := "/apis/" + fmt.Sprint(spec["group"]) + "/" + version + "/" + fmt.Sprint(spec["names"].(map[string]any)["plural"])
				if code, _ := s.call("GET", p, nil, nil, false); code != 200 {
					return false
				}
			}
			return true
		}, func() string { return "" })
		for _, o := range append(append([]map[string]any{}, w.kro...), w.app...) {
			switch o["kind"] {
			case "CustomResourceDefinition", "Deployment", "Namespace", "ResourceGraphDefinition":
				continue
			}
			s.apply(o, admin)
			if o["kind"] == "ClusterRole" {
				l, _ := meta(o)["labels"].(map[string]any)
				if l["rbac.kro.run/aggregate-to-controller"] == "true" {
					name := fmt.Sprint(meta(o)["name"])
					s.apply(map[string]any{
						"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
						"metadata": map[string]any{"name": "test-kro-" + strings.ReplaceAll(name, ":", "-")},
						"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": name},
						"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"}},
					}, admin)
				}
			}
		}
		probe := copyObject(w.rgd)
		meta(probe)["name"] = "probe"
		waitUntil(t, time.Minute, "kro-definition-guard to hold", func() bool {
			code, msg := s.call("POST", objectPath(probe, false), probe, &admin, true)
			return (code == 403 || code == 422) && strings.Contains(msg, "kro-definition-guard")
		}, func() string { return "" })
	}

	var kro *kroProcess
	revisions := func() []map[string]any {
		_, body := s.call("GET", "/apis/internal.kro.run/v1alpha1/graphrevisions", nil, nil, false)
		var l struct {
			Items []map[string]any `json:"items"`
		}
		_ = json.Unmarshal([]byte(body), &l)
		return l.Items
	}
	rgdStatus := func(name string) string {
		o := s.get(map[string]any{"apiVersion": "kro.run/v1alpha1", "kind": "ResourceGraphDefinition", "metadata": map[string]any{"name": name}})
		var revs []any
		for _, r := range revisions() {
			revs = append(revs, map[string]any{"name": meta(r)["name"], "snapshotGeneration": r["spec"].(map[string]any)["snapshot"].(map[string]any)["generation"], "status": r["status"]})
		}
		b, _ := json.MarshalIndent(map[string]any{"generation": meta(o)["generation"], "status": o["status"], "graphRevisions": revs}, "", "  ")
		return string(b) + "\nKRO:\n" + kro.tail()
	}
	// revisionReady is whether a GraphRevision of the definition's
	// generation is Ready: the revision KRO compiled from this generation,
	// which the instance controller then serves.
	revisionReady := func(name string, gen any) bool {
		for _, r := range revisions() {
			snap, _ := r["spec"].(map[string]any)["snapshot"].(map[string]any)
			if snap["name"] != name || fmt.Sprint(snap["generation"]) != fmt.Sprint(gen) {
				continue
			}
			st, _ := r["status"].(map[string]any)
			conds, _ := st["conditions"].([]any)
			for _, c := range conds {
				m := c.(map[string]any)
				if m["type"] == "Ready" && m["status"] == "True" {
					return true
				}
			}
		}
		return false
	}
	// rgdReady is whether the definition's every condition is true for its
	// generation, it is Active, and the GraphRevision of its generation is
	// Ready.
	rgdReady := func(name string) bool {
		o := s.get(map[string]any{"apiVersion": "kro.run/v1alpha1", "kind": "ResourceGraphDefinition", "metadata": map[string]any{"name": name}})
		st, _ := o["status"].(map[string]any)
		if st["state"] != "Active" || !revisionReady(name, meta(o)["generation"]) {
			return false
		}
		conds, _ := st["conditions"].([]any)
		ready := false
		for _, c := range conds {
			m := c.(map[string]any)
			if fmt.Sprint(m["observedGeneration"]) != fmt.Sprint(meta(o)["generation"]) || m["status"] != "True" {
				return false
			}
			if m["type"] == "Ready" {
				ready = true
			}
		}
		return ready
	}

	// applyDefinitions applies definitions as Argo CD, each once the one
	// before it is Ready: those an App nests first, since KRO builds the
	// App's from the CRDs it generates for them.
	applyDefinitions := func(step string, defs []map[string]any) {
		t.Helper()
		for _, rgd := range defs {
			n := fmt.Sprint(meta(rgd)["name"])
			s.apply(rgd, asArgoCD)
			waitUntil(t, 2*time.Minute, step+": the definition "+n+" to be Ready", func() bool { return rgdReady(n) }, func() string { return rgdStatus(n) })
		}
		t.Logf("%s: %d definitions are Ready (%s)", step, len(defs), time.Since(start).Round(time.Millisecond))
	}

	const name = "upgrade-probe"
	theApp := app(name)
	appState := func() string {
		code, body := s.call("GET", objectPath(theApp, true), nil, nil, false)
		if code != 200 {
			return fmt.Sprint(code)
		}
		var o map[string]any
		_ = json.Unmarshal([]byte(body), &o)
		st, _ := o["status"].(map[string]any)
		return fmt.Sprint(st["state"])
	}
	appStatus := func() string {
		_, body := s.call("GET", objectPath(theApp, true), nil, nil, false)
		return body + "\nKRO:\n" + kro.tail()
	}
	exists := func(o map[string]any) bool {
		code, _ := s.call("GET", objectPath(o, true), nil, nil, false)
		return code == 200
	}
	// differs is why the live object of child c does not hold what the
	// definition's template sets, or "" if it does: KRO applied this
	// definition's child, not an earlier revision's.
	differs := func(c map[string]any) string {
		code, body := s.call("GET", objectPath(c, true), nil, nil, false)
		if code != 200 {
			return "missing " + objectKey(c)
		}
		var live map[string]any
		_ = json.Unmarshal([]byte(body), &live)
		if p := notHeld(live, c, ""); p != "" {
			return objectKey(c) + ": " + p
		}
		return ""
	}
	// readySince is when live's Ready condition last became True, if it is
	// True for live's current generation, and false otherwise: the zero time
	// with true for an object with no generation to compare.
	readySince := func(live map[string]any) (time.Time, bool) {
		st, _ := live["status"].(map[string]any)
		conds, _ := st["conditions"].([]any)
		for _, x := range conds {
			m, _ := x.(map[string]any)
			if m["type"] != "Ready" || m["status"] != "True" {
				continue
			}
			if g := meta(live)["generation"]; g != nil && fmt.Sprint(m["observedGeneration"]) != fmt.Sprint(g) {
				return time.Time{}, false
			}
			at, err := time.Parse(time.RFC3339, fmt.Sprint(m["lastTransitionTime"]))
			return at, err == nil
		}
		return time.Time{}, false
	}
	// unready is why child c, of a kind whose controller reports Ready
	// (readyKinds), is not Ready for its current generation, or "" if it is
	// or its kind reports none, with when it became Ready. The definition's
	// readyWhen tests exactly this.
	unready := func(c map[string]any) (string, time.Time) {
		p := "/apis/" + fmt.Sprint(c["apiVersion"]) + "/" + plural(fmt.Sprint(c["kind"]))
		reports := false
		for _, k := range readyKinds {
			reports = reports || k.path == p
		}
		if !reports {
			return "", time.Time{}
		}
		code, body := s.call("GET", objectPath(c, true), nil, nil, false)
		if code != 200 {
			return "missing " + objectKey(c), time.Time{}
		}
		var live map[string]any
		_ = json.Unmarshal([]byte(body), &live)
		at, ok := readySince(live)
		if !ok {
			return objectKey(c) + ": not Ready for generation " + fmt.Sprint(meta(live)["generation"]), time.Time{}
		}
		return "", at
	}
	// appReadySince is when the App's Ready condition last became True: KRO's
	// latest verdict that every child is ready. The App's own generation
	// does not change with the definition, so it is the one mark of when
	// KRO reached that verdict.
	appReadySince := func() (time.Time, bool) {
		_, body := s.call("GET", objectPath(theApp, true), nil, nil, false)
		var o map[string]any
		_ = json.Unmarshal([]byte(body), &o)
		st, _ := o["status"].(map[string]any)
		conds, _ := st["conditions"].([]any)
		for _, x := range conds {
			m, _ := x.(map[string]any)
			if m["type"] == "Ready" && m["status"] == "True" {
				at, err := time.Parse(time.RFC3339, fmt.Sprint(m["lastTransitionTime"]))
				return at, err == nil
			}
		}
		return time.Time{}, false
	}
	// current is "" if the App's ACTIVE is KRO's verdict on its children as
	// they now are: its Ready became True no earlier than the latest of its
	// children's did for their current generations. A definition that
	// changes a child of a readyKinds kind, such as a Client's redirect URI,
	// raises its generation, and the App reads ACTIVE from the earlier
	// verdict until KRO, having applied it, reports IN_PROGRESS until the
	// stand-in marks the new generation Ready, as holos-controller would,
	// and then ACTIVE again.
	current := func(children []map[string]any) string {
		var latest time.Time
		for _, c := range children {
			u, at := unready(c)
			if u != "" {
				return u
			}
			if at.After(latest) {
				latest = at
			}
		}
		app, ok := appReadySince()
		if !ok {
			return "the App is not Ready"
		}
		if app.Before(latest) {
			return fmt.Sprintf("the App's Ready (%s) predates its children's (%s)", app.Format(time.RFC3339), latest.Format(time.RFC3339))
		}
		return ""
	}
	// settled waits for the App to be ACTIVE with every child of rgd, each
	// holding what its template sets and Ready for its current generation,
	// and none of gone, with KRO's verdict reached after those children were
	// Ready (current), and then for it to stay so through two requeues.
	settled := func(step string, defs []map[string]any, gone []map[string]any) {
		t.Helper()
		children := appDefinitionChildren(t, defs, name)
		check := func() bool {
			if appState() != "ACTIVE" {
				return false
			}
			for _, c := range children {
				if differs(c) != "" {
					return false
				}
			}
			if current(children) != "" {
				return false
			}
			for _, c := range gone {
				if exists(c) {
					return false
				}
			}
			return true
		}
		missing := func() string {
			var m []string
			for _, c := range children {
				if d := differs(c); d != "" {
					m = append(m, d)
				}
			}
			if u := current(children); u != "" {
				m = append(m, u)
			}
			for _, c := range gone {
				if exists(c) {
					m = append(m, "still there "+objectKey(c))
				}
			}
			return strings.Join(m, "\n") + "\n" + appStatus()
		}
		waitUntil(t, 3*time.Minute, step+": the App ACTIVE with the definition's children", check, missing)
		t.Logf("%s: the App is ACTIVE with %d children (%s)", step, len(children), time.Since(start).Round(time.Millisecond))
		deadline := time.Now().Add(7 * time.Second)
		for time.Now().Before(deadline) {
			if !check() {
				t.Fatalf("%s: the App left ACTIVE after reaching it:\n%s", step, missing())
			}
			time.Sleep(500 * time.Millisecond)
		}
	}

	// 1. main's world, and an App of main's definition.
	install(base)
	ctx, stopStandIn := context.WithCancel(context.Background())
	t.Cleanup(stopStandIn)
	go standIn(ctx, s)
	kro = startKRO(t, s, baseBin, kroArgs(t, base.kro), "kro-base")
	applyDefinitions("main's definitions", base.defs)
	create := func(w world) {
		t.Helper()
		theApp["spec"].(map[string]any)["creator"].(map[string]any)["issuer"] = w.creatorIssuer(t)
		if code, msg := s.call("POST", objectPath(theApp, false), theApp, &asMachinesAPI, false); code != 201 {
			t.Fatalf("the Machines service creates App %s: %d %s", name, code, msg)
		}
	}
	create(base)
	settled("main's definitions", base.defs, nil)

	// gone waits for the App and every object of children to be gone, once
	// the Machines service has deleted it.
	gone := func(step string, children []map[string]any) {
		t.Helper()
		if code, msg := s.call("DELETE", objectPath(theApp, true), nil, &asMachinesAPI, false); code != 200 && code != 202 {
			t.Fatalf("%s: the Machines service deletes App %s: %d %s", step, name, code, msg)
		}
		waitUntil(t, 3*time.Minute, step+": the App and its children to be gone", func() bool {
			if exists(theApp) {
				return false
			}
			for _, c := range children {
				if exists(c) {
					return false
				}
			}
			return true
		}, func() string {
			var m []string
			for _, c := range children {
				if exists(c) {
					m = append(m, "still there "+objectKey(c))
				}
			}
			return strings.Join(m, "\n") + "\n" + appStatus()
		})
		t.Logf("%s: the App and its %d children are gone (%s)", step, len(children), time.Since(start).Round(time.Millisecond))
	}

	// 2. this change's world over it: its CRDs, KRO's among them, and the
	// components first, then its KRO if the pin moved, then its definitions.
	// A change that splits the App into the Claim and the MachinesAPI it
	// nests deletes the App and creates it again on the new definitions, as
	// the rollout does with every live App
	// (Preview_Environments, interview Q22a): an App's children move into
	// its Claim and MachinesAPI, which may not adopt them.
	//
	// The test does the worse of the two orders: the definitions sync over
	// the App first, as they would over an App made between the deletes and
	// the sync, and then the App is deleted. KRO must still delete every
	// child of the old definition, which none of the new renders, and the
	// Claim and MachinesAPI it may have begun, or the App's finalizer stays.
	recreate := next.nested() && !base.nested()
	install(next)
	if next.image != base.image {
		kro.stop()
		kro = startKRO(t, s, nextBin, kroArgs(t, next.kro), "kro-next")
		t.Logf("KRO is now %s", next.image)
	}
	applyDefinitions("this change's definitions", next.defs)
	var removed []map[string]any
	if recreate {
		// Let KRO take up the App on the new definitions before it goes.
		waitUntil(t, time.Minute, "KRO to make the App's Claim on the new definitions", func() bool {
			return exists(map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "Claim", "metadata": map[string]any{"name": name}})
		}, appStatus)
		children := appDefinitionChildren(t, base.defs, name)
		for _, c := range appDefinitionChildren(t, next.defs, name) {
			if c["kind"] == "Claim" || c["kind"] == "MachinesAPI" {
				children = append(children, c)
			}
		}
		gone("an App live across the split", children)
		create(next)
	} else {
		nextKeys := map[string]bool{}
		for _, c := range appDefinitionChildren(t, next.defs, name) {
			nextKeys[objectKey(c)] = true
		}
		for _, c := range appDefinitionChildren(t, base.defs, name) {
			if !nextKeys[objectKey(c)] {
				removed = append(removed, c)
			}
		}
	}
	settled("this change's definitions", next.defs, removed)

	// 3. a further revision reaches the App.
	var further []map[string]any
	changed := 0
	for _, rgd := range next.defs {
		f := copyObject(rgd)
		for _, r := range f["spec"].(map[string]any)["resources"].([]any) {
			if r.(map[string]any)["id"] == "configMapProject" {
				tpl := r.(map[string]any)["template"].(map[string]any)
				data, _ := tpl["data"].(map[string]any)
				if data == nil {
					data = map[string]any{}
					tpl["data"] = data
				}
				data["upgrade-probe"] = "a further revision"
				changed++
			}
		}
		further = append(further, f)
	}
	if changed != 1 {
		t.Fatalf("the definitions have %d children configMapProject, which step 3 changes, want 1: change the test with them", changed)
	}
	applyDefinitions("a further revision", further)
	// settled compares each child with the further revision's template, so
	// the project ConfigMap must hold the new key.
	settled("a further revision", further, nil)

	// 4. the App deleted.
	gone("the App deleted", appDefinitionChildren(t, further, name))
}

// TestDefinitionsOrder checks the order TestAppDefinitionUpgrade applies
// marina's definitions in: each after every definition whose kind it nests,
// as layer-app nests machinesapi's MachinesAPI, and the App's last.
func TestDefinitionsOrder(t *testing.T) {
	defs := definitions(t, decodeAll(t, filepath.Join(repoRoot(t), marinaComponent("app-definition"))))
	if n := meta(defs[len(defs)-1])["name"]; n != "app" {
		t.Errorf("the last definition is %v, want app", n)
	}
	ahead := map[string]bool{}
	for _, rgd := range defs {
		schema := rgd["spec"].(map[string]any)["schema"].(map[string]any)
		for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
			tpl := resourceObject(r)
			k := fmt.Sprint(tpl["apiVersion"]) + "/" + fmt.Sprint(tpl["kind"])
			for _, other := range defs {
				sch := other["spec"].(map[string]any)["schema"].(map[string]any)
				if k == fmt.Sprint(sch["group"])+"/"+fmt.Sprint(sch["apiVersion"])+"/"+fmt.Sprint(sch["kind"]) && !ahead[k] {
					t.Errorf("the definition %v nests %s, whose definition %v is not ahead of it", meta(rgd)["name"], k, meta(other)["name"])
				}
			}
		}
		ahead[fmt.Sprint(schema["group"])+"/"+fmt.Sprint(schema["apiVersion"])+"/"+fmt.Sprint(schema["kind"])] = true
	}
}

// TestNotHeld checks the comparison TestAppDefinitionUpgrade makes of a live
// child with its template: fields the API server or KRO add pass, and a value
// of an earlier revision, a missing field or another list fails.
func TestNotHeld(t *testing.T) {
	want := map[string]any{"metadata": map[string]any{"name": "project"}, "data": map[string]any{"a": "1"}, "list": []any{"x", map[string]any{"k": 2}}}
	for _, c := range []struct {
		name string
		live map[string]any
		fail bool
	}{
		{"the same", copyObject(want), false},
		{"more fields", map[string]any{"metadata": map[string]any{"name": "project", "uid": "u", "labels": map[string]any{"kro.run/owned": "true"}}, "data": map[string]any{"a": "1", "b": "2"}, "list": []any{"x", map[string]any{"k": 2, "d": true}}}, false},
		{"an earlier revision's value", map[string]any{"metadata": map[string]any{"name": "project"}, "data": map[string]any{"a": "0"}, "list": []any{"x", map[string]any{"k": 2}}}, true},
		{"a missing field", map[string]any{"metadata": map[string]any{"name": "project"}, "list": []any{"x", map[string]any{"k": 2}}}, true},
		{"another list", map[string]any{"metadata": map[string]any{"name": "project"}, "data": map[string]any{"a": "1"}, "list": []any{"x"}}, true},
	} {
		if got := notHeld(c.live, want, ""); (got != "") != c.fail {
			t.Errorf("%s: notHeld = %q, want a failure: %v", c.name, got, c.fail)
		}
	}
}
