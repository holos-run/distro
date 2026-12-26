package rendertest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// envtestVar makes TestAdmissionPolicies a failure rather than a skip when the
// API server's binaries are missing, as CI's Admission policies job sets it.
const envtestVar = "ADMISSION_ENVTEST"

// envtestAssets is the directory holding etcd and kube-apiserver:
// KUBEBUILDER_ASSETS, as setup-envtest prints it, or else the newest version
// setup-envtest installed in its default store. Empty if there is none.
func envtestAssets() string {
	has := func(dir string) bool {
		for _, b := range []string{"etcd", "kube-apiserver"} {
			if _, err := os.Stat(filepath.Join(dir, b)); err != nil {
				return false
			}
		}
		return true
	}
	if dir := os.Getenv("KUBEBUILDER_ASSETS"); dir != "" && has(dir) {
		return dir
	}
	home, _ := os.UserHomeDir()
	dirs, _ := filepath.Glob(filepath.Join(home, ".local", "share", "kubebuilder-envtest", "k8s", "*"))
	sort.Strings(dirs)
	for i := len(dirs) - 1; i >= 0; i-- {
		if has(dirs[i]) {
			return dirs[i]
		}
	}
	return ""
}

// apiServer is a kube-apiserver and its etcd, started for one test, and a
// client that calls it with a token of system:masters, impersonating whom a
// request names.
type apiServer struct {
	t      *testing.T
	url    string
	token  string
	client *http.Client
}

// usedPorts are the ports freePort has returned, so that tests in parallel,
// which start their servers some time after they ask, never get the same one.
var usedPorts sync.Map

// freePort is a free port on 127.0.0.1 that no other test of this run has.
func freePort(t *testing.T) int {
	t.Helper()
	for range 100 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if _, used := usedPorts.LoadOrStore(port, true); !used {
			return port
		}
	}
	t.Fatal("no free port on 127.0.0.1 in 100 tries")
	return 0
}

// startAPIServer starts etcd and kube-apiserver from assets, with RBAC, a
// static token for system:masters and every default admission plugin, the
// ValidatingAdmissionPolicy one among them.
func startAPIServer(t *testing.T, assets string) *apiServer {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	etcdPort, peerPort, apiPort := freePort(t), freePort(t), freePort(t)
	etcdURL := fmt.Sprintf("http://127.0.0.1:%d", etcdPort)
	etcd := exec.CommandContext(ctx, filepath.Join(assets, "etcd"),
		"--data-dir", filepath.Join(dir, "etcd"),
		"--listen-client-urls", etcdURL, "--advertise-client-urls", etcdURL,
		"--listen-peer-urls", fmt.Sprintf("http://127.0.0.1:%d", peerPort),
		"--unsafe-no-fsync")
	etcdLog, _ := os.Create(filepath.Join(dir, "etcd.log"))
	etcd.Stdout, etcd.Stderr = etcdLog, etcdLog
	if err := etcd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = etcd.Process.Kill(); _ = etcd.Wait() })

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "sa.key")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}), 0o600); err != nil {
		t.Fatal(err)
	}
	token := "admission-test-token"
	tokens := filepath.Join(dir, "tokens.csv")
	if err := os.WriteFile(tokens, []byte(token+`,admin,admin,"system:masters"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	api := exec.CommandContext(ctx, filepath.Join(assets, "kube-apiserver"),
		"--etcd-servers", etcdURL,
		"--bind-address", "127.0.0.1",
		"--secure-port", fmt.Sprint(apiPort),
		"--cert-dir", filepath.Join(dir, "certs"),
		"--token-auth-file", tokens,
		"--authorization-mode", "RBAC",
		"--service-account-issuer", "https://admission.test",
		"--service-account-key-file", keyFile,
		"--service-account-signing-key-file", keyFile,
		"--service-cluster-ip-range", "10.0.0.0/24",
		"--disable-admission-plugins", "ServiceAccount")
	apiLog, _ := os.Create(filepath.Join(dir, "kube-apiserver.log"))
	api.Stdout, api.Stderr = apiLog, apiLog
	if err := api.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Process.Kill(); _ = api.Wait() })

	s := &apiServer{
		t:     t,
		url:   fmt.Sprintf("https://127.0.0.1:%d", apiPort),
		token: token,
		client: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}},
		},
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		code, _ := s.call("GET", "/readyz", nil, nil, false)
		if code == 200 {
			break
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(filepath.Join(dir, "kube-apiserver.log"))
			t.Fatalf("kube-apiserver is not ready after 90s:\n%s", tail(string(log), 40))
		}
		time.Sleep(500 * time.Millisecond)
	}
	return s
}

func tail(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// identity is whom a request impersonates; the zero identity is the admin.
type identity struct {
	user   string
	groups []string
	// extra are the impersonation extras, each key with one value, sent
	// escaped as an authenticator Backend sends them.
	extra map[string]string
}

var (
	admin        = identity{}
	asKRO        = identity{user: "system:serviceaccount:kro:kro", groups: []string{"system:serviceaccounts"}}
	asArgoCD     = identity{user: "system:serviceaccount:argocd:argocd-application-controller", groups: []string{"system:serviceaccounts"}}
	asController = identity{user: "system:serviceaccount:seabank-controller:seabank-controller-manager", groups: []string{"system:serviceaccounts"}}
	asAuthn      = identity{user: "system:serviceaccount:seabank-authenticator:seabank-authenticator", groups: []string{"system:serviceaccounts"}}
	asGC         = identity{user: "system:serviceaccount:kube-system:generic-garbage-collector", groups: []string{"system:serviceaccounts"}}
)

// call makes one request, as id, and returns the status code and the body,
// or the Status's message for an error.
func (s *apiServer) call(method, path string, body any, id *identity, dryRun bool) (int, string) {
	s.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	if dryRun {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "dryRun=All"
	}
	req, err := http.NewRequest(method, s.url+path, r)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("Content-Type", "application/json")
	if method == "PATCH" && strings.Contains(path, "fieldManager=") {
		req.Header.Set("Content-Type", "application/apply-patch+yaml")
	}
	if id != nil && id.user != "" {
		req.Header.Set("Impersonate-User", id.user)
		for _, g := range id.groups {
			req.Header.Add("Impersonate-Group", g)
		}
		for k, v := range id.extra {
			req.Header["Impersonate-Extra-"+url.PathEscape(k)] = []string{v}
		}
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var st struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &st) == nil && st.Message != "" {
			return resp.StatusCode, st.Message
		}
	}
	return resp.StatusCode, string(b)
}

// path is the REST path of o's collection, or of o itself with named.
func objectPath(o map[string]any, named bool) string {
	apiVersion := fmt.Sprint(o["apiVersion"])
	kind := fmt.Sprint(o["kind"])
	md := o["metadata"].(map[string]any)
	base := "/apis/" + apiVersion
	if !strings.Contains(apiVersion, "/") {
		base = "/api/" + apiVersion
	}
	resource := plural(kind)
	switch kind {
	case "ValidatingAdmissionPolicy":
		resource = "validatingadmissionpolicies"
	case "ValidatingAdmissionPolicyBinding":
		resource = "validatingadmissionpolicybindings"
	case "MutatingAdmissionPolicy":
		resource = "mutatingadmissionpolicies"
	case "MutatingAdmissionPolicyBinding":
		resource = "mutatingadmissionpolicybindings"
	case "ResourceGraphDefinition":
		resource = "resourcegraphdefinitions"
	}
	if ns, ok := md["namespace"].(string); ok && ns != "" {
		base += "/namespaces/" + ns
	}
	p := base + "/" + resource
	if named {
		p += "/" + url.PathEscape(fmt.Sprint(md["name"]))
	}
	return p
}

// create creates o as the admin and fails the test unless it is created.
func (s *apiServer) create(o map[string]any) {
	s.t.Helper()
	if code, msg := s.call("POST", objectPath(o, false), o, nil, false); code != 201 {
		s.t.Fatalf("create %s %v: %d %s", o["kind"], o["metadata"].(map[string]any)["name"], code, msg)
	}
}

// get is the object at o's path, as the admin.
func (s *apiServer) get(o map[string]any) map[string]any {
	s.t.Helper()
	code, body := s.call("GET", objectPath(o, true), nil, nil, false)
	if code != 200 {
		s.t.Fatalf("get %s %v: %d %s", o["kind"], o["metadata"].(map[string]any)["name"], code, body)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func copyObject(o map[string]any) map[string]any {
	var out map[string]any
	b, _ := json.Marshal(o)
	_ = json.Unmarshal(b, &out)
	return out
}

func meta(o map[string]any) map[string]any {
	md, _ := o["metadata"].(map[string]any)
	if md == nil {
		md = map[string]any{}
		o["metadata"] = md
	}
	return md
}

func setLabel(o map[string]any, k, v string) {
	md := meta(o)
	l, _ := md["labels"].(map[string]any)
	if l == nil {
		l = map[string]any{}
		md["labels"] = l
	}
	l[k] = v
}

func setAnnotation(o map[string]any, k, v string) {
	md := meta(o)
	a, _ := md["annotations"].(map[string]any)
	if a == nil {
		a = map[string]any{}
		md["annotations"] = a
	}
	a[k] = v
}

// delegating is a copy of backend that opts into delegated impersonation,
// which kro-backend-impersonation refuses. The CRD refuses impersonation with
// requirePrefix, so the copy drops requirePrefix: the refusal is the policy's.
func delegating(backend map[string]any) map[string]any {
	b := copyObject(backend)
	spec := b["spec"].(map[string]any)
	delete(spec, "requirePrefix")
	spec["impersonation"] = map[string]any{"groups": []any{"/platform/owners"}}
	return b
}

// committed are the committed render's objects of marina's components.
func committed(t *testing.T, components ...string) []map[string]any {
	t.Helper()
	return committedOn(t, "marina", components...)
}

func ofKind(objects []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, o := range objects {
		if o["kind"] == kind {
			out = append(out, o)
		}
	}
	return out
}

// kindCRD is a stand-in for the CRD KRO generates for a definition's kind, in
// the group example.com until the caller names another: the same names and
// status subresource, a spec it does not check, so the policies alone refuse
// what a test sends, and the label KRO puts on a CRD it owns.
func kindCRD(kind, plural string) map[string]any {
	return map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata": map[string]any{
			"name":   plural + ".example.com",
			"labels": map[string]any{"kro.run/owned": "true"},
		},
		"spec": map[string]any{
			"group": "example.com",
			"scope": "Cluster",
			"names": map[string]any{"kind": kind, "plural": plural, "singular": strings.ToLower(kind), "listKind": kind + "List"},
			"versions": []any{map[string]any{
				"name": "v1alpha1", "served": true, "storage": true,
				"subresources": map[string]any{"status": map[string]any{}},
				"schema": map[string]any{"openAPIV3Schema": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"spec":   map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true},
						"status": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true},
					},
				}},
			}},
		},
	}
}

// TestAdmissionPolicies runs the guards of what KRO itself is and generates,
// kro-definition-guard, kro-cluster-binding-guard and kro-crd-guard, from
// the committed render of the kro component of the example cluster, which has no
// definition, and of marina, which has some, in a real kube-apiserver,
// and sends each at least one write it admits and one it refuses, as the
// identities that write there: KRO, Argo CD, the garbage collector, a
// platform owner and the admin. Every ClusterRoleBinding,
// ResourceGraphDefinition and Namespace the cluster's render has is admitted as
// Argo CD writes it. TestSharedGuards checks the kro component's guards of
// the kinds KRO and Argo CD both write, and TestProjectRootPolicies the
// guard of KRO's children.
//
// It needs etcd and kube-apiserver: KUBEBUILDER_ASSETS, or setup-envtest's
// default store. Without them it skips, unless ADMISSION_ENVTEST=1, which CI's
// Admission policies job sets.
func TestAdmissionPolicies(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	for _, cluster := range []string{exampleCluster, "marina"} {
		t.Run(cluster, func(t *testing.T) { admissionPolicies(t, assets, cluster) })
	}
}

func admissionPolicies(t *testing.T, assets, cluster string) {
	s := startAPIServer(t, assets)
	asOwner, _ := identitiesOn(t, cluster)
	kro := committedOn(t, cluster, "kro")
	for _, o := range ofKind(kro, "CustomResourceDefinition") {
		s.create(o)
	}
	waitFor(t, "the ResourceGraphDefinition kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/kro.run/v1alpha1/resourcegraphdefinitions", nil, nil, false)
		return code == 200
	})

	// Everyone the test impersonates may do anything RBAC decides, so what
	// refuses a write is admission.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "kro"}})

	// What exists before the policies: a definition, and a CRD KRO made.
	rgd := map[string]any{
		"apiVersion": "kro.run/v1alpha1", "kind": "ResourceGraphDefinition",
		"metadata": map[string]any{"name": "gadget"},
		"spec": map[string]any{
			"schema": map[string]any{"apiVersion": "v1alpha1", "kind": "Gadget", "group": "example.com", "spec": map[string]any{"note": "string"}},
			"resources": []any{map[string]any{"id": "note", "template": map[string]any{
				"apiVersion": "v1", "kind": "ConfigMap",
				"metadata": map[string]any{"name": "${schema.metadata.name}"},
				"data":     map[string]any{"note": "${schema.spec.note}"},
			}}},
		},
	}
	s.create(rgd)
	graphCRD := func(kind, plural, group, scope string) map[string]any {
		c := kindCRD(kind, plural)
		meta(c)["name"] = plural + "." + group
		spec := c["spec"].(map[string]any)
		spec["group"], spec["scope"] = group, scope
		return c
	}
	rootCRD := graphCRD(projectRootKind, projectRootPlural, projectRootGroup, "Cluster")
	if cluster == "marina" {
		s.create(rootCRD)
	}

	guards := []string{"kro-definition-guard", "kro-cluster-binding-guard", "kro-crd-guard"}
	for _, o := range kro {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			if slices.Contains(guards, fmt.Sprint(meta(o)["name"])) {
				s.create(o)
			}
		}
	}
	// The API server loads each policy and binding on its own, so wait for a
	// write each one alone refuses.
	refusedBy := func(policy string, id identity, o map[string]any) {
		t.Helper()
		waitFor(t, policy+" to hold", func() bool {
			code, msg := s.call("POST", objectPath(o, false), o, &id, true)
			return (code == 403 || code == 422) && strings.Contains(msg, "'"+policy+"'")
		})
	}
	binding := func(role string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
			"metadata": map[string]any{"name": "people"},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "people"}},
		}
	}
	other := copyObject(rgd)
	meta(other)["name"] = "other"
	widget := kindCRD("Widget", "widgets")
	refusedBy("kro-definition-guard", admin, other)
	refusedBy("kro-cluster-binding-guard", admin, binding("edit"))
	refusedBy("kro-crd-guard", asKRO, widget)

	// The API server compiles each expression when a policy is created,
	// which refuses one that does not compile. Its type check, which warns,
	// is kube-controller-manager's, which this test does not run.

	type write struct {
		name   string
		as     identity
		method string
		obj    map[string]any
		refuse string // "" admits; otherwise a part of the refusal's message
	}
	check := func(w write) {
		t.Helper()
		as := w.as
		body := any(w.obj)
		if w.method == "DELETE" {
			body = nil
		}
		code, msg := s.call(w.method, objectPath(w.obj, w.method != "POST"), body, &as, true)
		switch {
		case w.refuse == "" && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", w.name, code, msg)
		case w.refuse != "" && code < 300:
			t.Errorf("%s: admitted; want refused with %q", w.name, w.refuse)
		case w.refuse != "" && !strings.Contains(msg, w.refuse):
			t.Errorf("%s: refused with %d %q; want %q", w.name, code, msg, w.refuse)
		}
	}
	current := func(o map[string]any) map[string]any { return copyObject(s.get(o)) }

	// kro-definition-guard.
	const onlyArgoCD = "Only Argo CD may write a ResourceGraphDefinition"
	check(write{name: "Argo CD creates a definition", as: asArgoCD, method: "POST", obj: other})
	check(write{name: "the admin creates a definition", as: admin, method: "POST", obj: other, refuse: onlyArgoCD})
	check(write{name: "KRO creates a definition", as: asKRO, method: "POST", obj: other, refuse: onlyArgoCD})
	upd := current(rgd)
	meta(upd)["finalizers"] = []any{"kro.run/finalizer"}
	check(write{name: "KRO adds a definition's finalizer", as: asKRO, method: "PUT", obj: upd})
	upd = current(rgd)
	meta(upd)["finalizers"] = []any{"foregroundDeletion"}
	check(write{name: "the garbage collector changes a definition's finalizers", as: asGC, method: "PUT", obj: upd})
	upd = current(rgd)
	upd["spec"].(map[string]any)["schema"].(map[string]any)["categories"] = []any{"other"}
	check(write{name: "KRO changes a definition's spec", as: asKRO, method: "PUT", obj: upd, refuse: onlyArgoCD})
	check(write{name: "the garbage collector changes a definition's spec", as: asGC, method: "PUT", obj: upd, refuse: onlyArgoCD})
	revision := map[string]any{
		"apiVersion": "internal.kro.run/v1alpha1", "kind": "GraphRevision",
		"metadata": map[string]any{"name": "other-r00001"},
		"spec":     map[string]any{"revision": 1, "snapshot": map[string]any{"generation": 1, "name": "other", "spec": rgd["spec"]}},
	}
	check(write{name: "KRO creates a GraphRevision", as: asKRO, method: "POST", obj: revision})
	check(write{name: "Argo CD creates a GraphRevision", as: asArgoCD, method: "POST", obj: revision, refuse: "Only KRO may write a GraphRevision"})
	check(write{name: "the admin creates a GraphRevision", as: admin, method: "POST", obj: revision, refuse: "Only KRO may write a GraphRevision"})
	check(write{name: "Argo CD deletes a definition", as: asArgoCD, method: "DELETE", obj: rgd})
	check(write{name: "a platform owner deletes a definition", as: asOwner, method: "DELETE", obj: rgd, refuse: "Only Argo CD"})

	// kro-cluster-binding-guard.
	check(write{name: "a ClusterRoleBinding to view", as: admin, method: "POST", obj: binding("view")})
	for _, role := range []string{"admin", "edit"} {
		check(write{name: "a ClusterRoleBinding to " + role + " by the admin", as: admin, method: "POST", obj: binding(role), refuse: "may not bind the ClusterRole " + role})
		check(write{name: "a ClusterRoleBinding to " + role + " by Argo CD", as: asArgoCD, method: "POST", obj: binding(role), refuse: "may not bind the ClusterRole " + role})
	}

	// kro-crd-guard: KRO generates the CRDs of the platform's definitions, and no
	// other, so none on the example cluster.
	unlabelled := copyObject(widget)
	delete(meta(unlabelled), "labels")
	check(write{name: "KRO creates a CRD without its own label", as: asKRO, method: "POST", obj: unlabelled, refuse: "KRO writes only the CRDs it generates, labelled kro.run/owned"})
	check(write{name: "Argo CD creates a CRD", as: asArgoCD, method: "POST", obj: unlabelled})
	others := "on this cluster no definition has KRO generate a CRD"
	if cluster == "marina" {
		others = "KRO generates the CRDs of the data services, and of the platform definitions beside them, postgresdatabases.data.capabilities.holos.run, valkeycaches.data.capabilities.holos.run, onyxworkspaces.workspaces.holos.run, holosagents.console.holos.run, projectroots.console.holos.run, maintenancewindows.example.holos.run, and no other"
		upd = current(rootCRD)
		setAnnotation(upd, "kro.run/touched", "yes")
		check(write{name: "KRO updates the ProjectRoot's CRD", as: asKRO, method: "PUT", obj: upd})
		for _, c := range []map[string]any{
			graphCRD("PostgresDatabase", "postgresdatabases", "data.capabilities.holos.run", "Namespaced"),
			graphCRD("OnyxWorkspace", "onyxworkspaces", "workspaces.holos.run", "Namespaced"),
		} {
			check(write{name: "KRO creates the CRD " + fmt.Sprint(meta(c)["name"]), as: asKRO, method: "POST", obj: c})
		}
	}
	check(write{name: "KRO creates another CRD", as: asKRO, method: "POST", obj: widget, refuse: others})

	// Everything of these kinds that the cluster's render has is admitted as
	// Argo CD writes it.
	for _, dir := range renderedComponents(t, cluster) {
		for _, o := range decodeAll(t, dir) {
			switch o["kind"] {
			case "ClusterRoleBinding", "ResourceGraphDefinition", "Namespace":
			default:
				continue
			}
			o = copyObject(o)
			name := fmt.Sprintf("the rendered %s %v", o["kind"], meta(o)["name"])
			// One that exists already is an update.
			if code, _ := s.call("GET", objectPath(o, true), nil, nil, false); code == 200 {
				meta(o)["resourceVersion"] = meta(s.get(o))["resourceVersion"]
				check(write{name: name, as: asArgoCD, method: "PUT", obj: o})
				continue
			}
			check(write{name: name, as: asArgoCD, method: "POST", obj: o})
		}
	}
}

// renderedComponents are the directories of the committed render of cluster: its
// components and its claims' own manifests.
func renderedComponents(t *testing.T, cluster string) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", cluster, "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 60s for %s", what)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
