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
	"testing"
	"time"
)

// upgradeVar makes TestAppDefinitionUpgrade a failure rather than a skip
// when what it needs is missing: etcd and kube-apiserver, the revision of the
// definition in force, or KRO's controller, as CI's Render job sets it.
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
// components, and KRO's image.
type world struct {
	name  string
	crds  []map[string]any
	kro   []map[string]any
	app   []map[string]any
	rgd   map[string]any
	image string
}

// childKinds are the group/kind pairs of a definition's children.
func childKinds(rgd map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
		tpl := r.(map[string]any)["template"].(map[string]any)
		gv := fmt.Sprint(tpl["apiVersion"])
		g := ""
		if i := strings.LastIndex(gv, "/"); i >= 0 {
			g = gv[:i]
		}
		out[g+"/"+fmt.Sprint(tpl["kind"])] = true
	}
	return out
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
func childCRDFiles(t *testing.T, rgds ...map[string]any) []string {
	t.Helper()
	want := map[string]bool{}
	for _, rgd := range rgds {
		for k := range childKinds(rgd) {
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
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("%s runs on linux, not %s", image, runtime.GOOS)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	fetch := func(kind, ref, want string, accept ...string) ([]byte, error) {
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
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(b)
		if got := "sha256:" + hex.EncodeToString(sum[:]); got != want {
			return nil, fmt.Errorf("%s %s has digest %s", kind, want, got)
		}
		return b, nil
	}
	idx, err := fetch("manifests", digest, digest, "application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json")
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
	mb, err := fetch("manifests", manifestDigest, manifestDigest, "application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json")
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
		layer, err := fetch("blobs", manifest.Layers[i].Digest, manifest.Layers[i].Digest)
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
			if _, err := io.Copy(tmp, tr); err != nil {
				tmp.Close()
				return "", err
			}
			tmp.Close()
			if err := os.Chmod(tmp.Name(), 0o755); err != nil {
				return "", err
			}
			return bin, os.Rename(tmp.Name(), bin)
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
					if m["type"] == "Ready" && m["status"] == "True" && fmt.Sprint(m["observedGeneration"]) == fmt.Sprint(gen) {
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
//     app-definition components, and main's KRO; the definition applied as
//     Argo CD, and an App created as the Machines service, which becomes
//     ACTIVE with main's children.
//  2. this change's world, applied over it in the same order, with this
//     change's KRO if its image differs: the definition becomes Ready at its
//     new generation, and the App ACTIVE with every child of the new
//     definition and none that it removed, and stays so through two of
//     KRO's requeues.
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
// APP_UPGRADE_ENVTEST=1, which CI's Render job sets.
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
	rev := baseRevision(t)
	if _, ok := gitShow(t, rev, appDefinitionFile); !ok {
		need("%s has no App definition", rev)
	}
	start := time.Now()

	next := loadWorld(t, "this change", "", nil)
	baseRGD := findKind(t, treeAt(t, rev, marinaComponent("app-definition")), "ResourceGraphDefinition", "app")
	crdFiles := childCRDFiles(t, baseRGD, next.rgd)
	base := loadWorld(t, rev, rev, crdFiles)
	next = loadWorld(t, "this change", "", crdFiles)

	baseBin, err := kroController(t, base.image)
	if err != nil {
		need("KRO's controller from %s: %v", base.image, err)
	}
	nextBin, err := kroController(t, next.image)
	if err != nil {
		need("KRO's controller from %s: %v", next.image, err)
	}
	t.Logf("KRO from %s, then %s (%s)", base.image, next.image, time.Since(start).Round(time.Millisecond))

	s := startAPIServer(t, assets)
	t.Logf("kube-apiserver ready (%s)", time.Since(start).Round(time.Millisecond))

	// The namespaces the children are in, but the App's own, and KRO's.
	namespaces := map[string]bool{"kro": true}
	for _, w := range []world{base, next} {
		for _, r := range w.rgd["spec"].(map[string]any)["resources"].([]any) {
			md, _ := r.(map[string]any)["template"].(map[string]any)["metadata"].(map[string]any)
			if ns, ok := md["namespace"].(string); ok && !strings.Contains(ns, "${") {
				namespaces[ns] = true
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

	// install applies a world: the CRDs, then the components but the
	// definition and KRO's Deployment, each ClusterRole that aggregates to
	// KRO's bound to KRO directly (an API server alone does not aggregate),
	// then the definition as Argo CD.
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
		s.apply(w.rgd, asArgoCD)
	}

	var kro *kroProcess
	rgdStatus := func() string {
		o := s.get(map[string]any{"apiVersion": "kro.run/v1alpha1", "kind": "ResourceGraphDefinition", "metadata": map[string]any{"name": "app"}})
		b, _ := json.MarshalIndent(map[string]any{"generation": meta(o)["generation"], "status": o["status"]}, "", "  ")
		return string(b) + "\nKRO:\n" + kro.tail()
	}
	// rgdReady is whether the definition's every condition is true for its
	// generation and it is Active.
	rgdReady := func() bool {
		o := s.get(map[string]any{"apiVersion": "kro.run/v1alpha1", "kind": "ResourceGraphDefinition", "metadata": map[string]any{"name": "app"}})
		st, _ := o["status"].(map[string]any)
		if st["state"] != "Active" {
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
	// settled waits for the App to be ACTIVE with every child of rgd and
	// none of gone, and then for it to stay so through two requeues.
	settled := func(step string, rgd map[string]any, gone []map[string]any, extra func() bool) {
		t.Helper()
		children := appDefinitionChildren(t, rgd, name)
		check := func() bool {
			if appState() != "ACTIVE" {
				return false
			}
			for _, c := range children {
				if !exists(c) {
					return false
				}
			}
			for _, c := range gone {
				if exists(c) {
					return false
				}
			}
			return extra == nil || extra()
		}
		missing := func() string {
			var m []string
			for _, c := range children {
				if !exists(c) {
					m = append(m, "missing "+objectKey(c))
				}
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
	waitUntil(t, 2*time.Minute, "main's definition to be Ready", rgdReady, rgdStatus)
	t.Logf("main's definition is Ready (%s)", time.Since(start).Round(time.Millisecond))
	if code, msg := s.call("POST", objectPath(theApp, false), theApp, &asMachinesAPI, false); code != 201 {
		t.Fatalf("the Machines service creates App %s: %d %s", name, code, msg)
	}
	settled("main's definition", base.rgd, nil, nil)

	// 2. this change's world over it.
	if next.image != base.image {
		kro.stop()
		kro = startKRO(t, s, nextBin, kroArgs(t, next.kro), "kro-next")
	}
	install(next)
	waitUntil(t, 2*time.Minute, "this change's definition to be Ready", rgdReady, rgdStatus)
	t.Logf("this change's definition is Ready (%s)", time.Since(start).Round(time.Millisecond))
	nextKeys := map[string]bool{}
	for _, c := range appDefinitionChildren(t, next.rgd, name) {
		nextKeys[objectKey(c)] = true
	}
	var removed []map[string]any
	for _, c := range appDefinitionChildren(t, base.rgd, name) {
		if !nextKeys[objectKey(c)] {
			removed = append(removed, c)
		}
	}
	settled("this change's definition", next.rgd, removed, nil)

	// 3. a further revision reaches the App.
	further := copyObject(next.rgd)
	var projectCM map[string]any
	for _, r := range further["spec"].(map[string]any)["resources"].([]any) {
		if r.(map[string]any)["id"] == "configMapProject" {
			tpl := r.(map[string]any)["template"].(map[string]any)
			data, _ := tpl["data"].(map[string]any)
			if data == nil {
				data = map[string]any{}
				tpl["data"] = data
			}
			data["upgrade-probe"] = "a further revision"
		}
	}
	for _, c := range appDefinitionChildren(t, further, name) {
		if c["kind"] == "ConfigMap" && meta(c)["name"] == "project" {
			projectCM = c
		}
	}
	if projectCM == nil {
		t.Fatal("the definition has no child configMapProject, which step 3 changes: change the test with it")
	}
	s.apply(further, asArgoCD)
	waitUntil(t, 2*time.Minute, "the further revision to be Ready", rgdReady, rgdStatus)
	settled("a further revision", further, nil, func() bool {
		o := s.get(projectCM)
		data, _ := o["data"].(map[string]any)
		return data["upgrade-probe"] == "a further revision"
	})

	// 4. the App deleted.
	if code, msg := s.call("DELETE", objectPath(theApp, true), nil, &asMachinesAPI, false); code != 200 && code != 202 {
		t.Fatalf("the Machines service deletes App %s: %d %s", name, code, msg)
	}
	children := appDefinitionChildren(t, further, name)
	waitUntil(t, 3*time.Minute, "the App and its children to be gone", func() bool {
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
	t.Logf("the App and its %d children are gone (%s)", len(children), time.Since(start).Round(time.Millisecond))
}
