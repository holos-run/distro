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
	admin         = identity{}
	asMachinesAPI = identity{user: "system:serviceaccount:machines-api:machines-api", groups: []string{"system:serviceaccounts"}}
	asKRO         = identity{user: "system:serviceaccount:kro:kro", groups: []string{"system:serviceaccounts"}}
	asArgoCD      = identity{user: "system:serviceaccount:argocd:argocd-application-controller", groups: []string{"system:serviceaccounts"}}
	asController  = identity{user: "system:serviceaccount:seabank-controller:seabank-controller-manager", groups: []string{"system:serviceaccounts"}}
	asAuthn       = identity{user: "system:serviceaccount:seabank-authenticator:seabank-authenticator", groups: []string{"system:serviceaccounts"}}
	asGC          = identity{user: "system:serviceaccount:kube-system:generic-garbage-collector", groups: []string{"system:serviceaccounts"}}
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

// committed are the committed render's objects of marina's components.
// delegating is a copy of backend that opts into delegated impersonation,
// which app-backend-impersonation refuses. The CRD refuses impersonation with
// requirePrefix, so the copy drops requirePrefix: the refusal is the policy's.
func delegating(backend map[string]any) map[string]any {
	b := copyObject(backend)
	spec := b["spec"].(map[string]any)
	delete(spec, "requirePrefix")
	spec["impersonation"] = map[string]any{"groups": []any{"/platform/owners"}}
	return b
}

func committed(t *testing.T, components ...string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range components {
		out = append(out, decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", c))...)
	}
	return out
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

// kindCRD is a stand-in for the CRD KRO generates for one of the kinds of
// the App's definitions: the same names and status subresource, a spec it
// does not check, so the policies alone refuse what this test sends, and the
// label KRO puts on a CRD it owns. appCRD is the App's, and nestedCRDs the
// Claim's and the MachinesAPI's.
func kindCRD(kind, plural string) map[string]any {
	return map[string]any{
		"apiVersion": "apiextensions.k8s.io/v1",
		"kind":       "CustomResourceDefinition",
		"metadata": map[string]any{
			"name":   plural + ".machines.holos.run",
			"labels": map[string]any{"kro.run/owned": "true"},
		},
		"spec": map[string]any{
			"group": "machines.holos.run",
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

var (
	appCRD     = kindCRD("App", "apps")
	nestedCRDs = []map[string]any{kindCRD("Claim", "claims"), kindCRD("MachinesAPI", "machinesapis")}
	// serviceCRDs are the managed data services' record kinds.
	serviceCRDs = []map[string]any{kindCRD("ManagedPostgres", "managedpostgreses"), kindCRD("ManagedValkey", "managedvalkeys")}
	// appKindCRD stands for machines-api's AppKind CRD, which is the
	// release's and not KRO's (components/machines-api/vendor).
	appKindCRD = func() map[string]any {
		c := kindCRD("AppKind", "appkinds")
		delete(meta(c), "labels")
		return c
	}()
)

// appKind is an AppKind named name, as the machines-api component renders
// one (AppKinds, components/app-kinds.cue).
func appKind(name string) map[string]any {
	return map[string]any{
		"apiVersion": "machines.holos.run/v1alpha1",
		"kind":       "AppKind",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"definition": "app",
			"record":     map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "App", "plural": "apps"},
			"machines":   map[string]any{"cpus": int64(2), "memoryMB": int64(2048), "count": int64(4)},
		},
	}
}

// nestedInstance is a Claim or a MachinesAPI, kind, as KRO writes it for
// the App app: of the App's name, with the labels KRO puts on an App's
// child.
func nestedInstance(kind, app string) map[string]any {
	o := map[string]any{
		"apiVersion": "machines.holos.run/v1alpha1",
		"kind":       kind,
		"metadata":   map[string]any{"name": app},
		"spec":       map[string]any{"creator": map[string]any{"username": "jeff", "email": "jeff@bank.internal"}},
	}
	if kind == "MachinesAPI" {
		o["spec"].(map[string]any)["namespace"] = app
	}
	return asChild(o, "App", "machines.holos.run", app)
}

// serviceRecord is a managed data service's record of kind, ManagedPostgres
// or ManagedValkey, named name, as machines-api creates one on marina: its
// kind's label, product, default plan and the plan's resources, and the
// kind's defaults.
func serviceRecord(kind, name string) map[string]any {
	o := app(name)
	o["kind"] = kind
	spec := o["spec"].(map[string]any)
	spec["name"] = name
	switch kind {
	case "ManagedPostgres":
		meta(o)["labels"] = map[string]any{"machines.holos.run/data-service-kind": "postgres"}
		spec["product"] = "postgres"
		spec["plan"] = "basic"
		spec["resources"] = map[string]any{"cpu": "500m", "memoryMB": int64(1024), "diskGB": int64(10)}
		spec["postgres"] = map[string]any{"majorVersion": int64(18)}
	case "ManagedValkey":
		meta(o)["labels"] = map[string]any{"machines.holos.run/data-service-kind": "valkey"}
		spec["product"] = "valkey"
		spec["plan"] = "ekQ85Yjkw155ohQ5ALYq0M"
		spec["resources"] = map[string]any{"cpu": "100m", "memoryMB": int64(384), "diskGB": int64(1)}
		spec["valkey"] = map[string]any{"maxmemoryPolicy": "noeviction"}
	}
	return o
}

func app(name string) map[string]any {
	return map[string]any{
		"apiVersion": "machines.holos.run/v1alpha1",
		"kind":       "App",
		"metadata":   map[string]any{"name": name},
		"spec": map[string]any{
			"org": "marina",
			"creator": map[string]any{
				"issuer":   "https://keycloak.marina.aavis.dev/realms/default",
				"subject":  "0b6a7b0c-0000-4000-8000-000000000001",
				"username": "jeff",
				"email":    "jeff@bank.internal",
			},
		},
	}
}

// TestAdmissionPolicies runs the admission policies of marina's committed
// render, app-definition's and kro's, in a real kube-apiserver, and sends
// each at least one write it admits and one it refuses, as the identities
// that write on marina: the Machines service, KRO, Argo CD, holos-controller,
// holos-authenticator, a platform owner, a person and the admin. Every
// Atespace, GroupGrant, Backend, ClusterRoleBinding, ResourceGraphDefinition
// and Namespace marina's render has is admitted as Argo CD writes it.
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
	s := startAPIServer(t, assets)
	names := clusterOIDCNames(t, "marina")
	asOwner, asPerson := marinaIdentities(t)

	appDefinition := committed(t, "app-definition")
	kro := committed(t, "kro")
	authn := committed(t, "seabank-authenticator")
	controller := committed(t, "seabank-controller")

	// The CRDs the policies match, and the App's stand-in.
	for _, o := range ofKind(append(append(append([]map[string]any{}, kro...), authn...), controller...), "CustomResourceDefinition") {
		s.create(o)
	}
	s.create(appCRD)
	s.create(appKindCRD)
	for _, o := range append(append([]map[string]any{}, nestedCRDs...), serviceCRDs...) {
		s.create(o)
	}
	waitFor(t, "the CRDs to be served", func() bool {
		for _, p := range []string{"/apis/machines.holos.run/v1alpha1/apps", "/apis/machines.holos.run/v1alpha1/claims", "/apis/machines.holos.run/v1alpha1/machinesapis", "/apis/machines.holos.run/v1alpha1/appkinds", "/apis/machines.holos.run/v1alpha1/managedpostgreses", "/apis/machines.holos.run/v1alpha1/managedvalkeys", "/apis/substrate.holos.run/v1alpha1/atespaces", "/apis/authenticator.holos.run/v1alpha1/groupgrants", "/apis/kro.run/v1alpha1/resourcegraphdefinitions"} {
			if code, _ := s.call("GET", p, nil, nil, false); code != 200 {
				return false
			}
		}
		return true
	})

	// Everyone the test impersonates may do anything RBAC decides, so what
	// refuses a write is admission.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, ns := range []string{"kro", "ate-system", "seabank-authenticator", "machines-api", "keycloak", "substrate-shim", "app-fixture"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}

	// What exists before the policies: an App, an Atespace and a GroupGrant
	// of a claim, the definition, two more Atespaces, and a child Role of an
	// App.
	seeded := app("seeded")
	s.create(seeded)
	atespace := copyObject(findKind(t, committed(t, "project-choria"), "Atespace", "choria"))
	s.create(atespace)
	grant := copyObject(findKind(t, committed(t, "project-choria"), "GroupGrant", "project-choria"))
	s.create(grant)
	rgd := findKind(t, appDefinition, "ResourceGraphDefinition", "app")
	s.create(rgd)
	// An Atespace written with adopt: false, as an App's was before it left
	// adopt out, and an App's Atespace as the definition renders it.
	notAdopting := copyObject(atespace)
	meta(notAdopting)["name"] = "not-adopting"
	delete(meta(notAdopting), "annotations")
	notAdopting["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:not-adopting:ate-client"}
	notAdopting["spec"].(map[string]any)["adopt"] = false
	// The claim's editors may hold holos-api, which edits no Atespace of
	// another name.
	delete(notAdopting["spec"].(map[string]any), "editors")
	s.create(notAdopting)
	appSpace := copyObject(findKind(t, appDefinitionChildren(t, appDefinition, "app-fixture"), "Atespace", "app-fixture"))
	s.create(appSpace)
	// A Claim and a MachinesAPI of an App, as KRO made them.
	seededNested := map[string]map[string]any{}
	for _, kind := range []string{"Claim", "MachinesAPI"} {
		seededNested[kind] = nestedInstance(kind, "seeded")
		s.create(seededNested[kind])
	}

	// An AppKind, as Argo CD applied it.
	seededKind := appKind("app")
	s.create(seededKind)

	// A managed Postgres's record and a managed Valkey's, as machines-api
	// creates them.
	seededPG := serviceRecord("ManagedPostgres", "pg-seeded")
	s.create(seededPG)
	seededValkey := serviceRecord("ManagedValkey", "valkey-seeded")
	s.create(seededValkey)

	// The policies, their bindings and the parameter object.
	// TestSharedGuards checks the kro component's own of these kinds
	// (SharedGuards), so they are left out here, where either's message
	// could answer.
	shared := []string{"kro-atespaces", "kro-groupgrants", "kro-backend-impersonation", "kro-argocd-guard", "kro-argocd-namespace-guard"}
	for _, o := range append(append([]map[string]any{}, appDefinition...), kro...) {
		if slices.Contains(shared, fmt.Sprint(meta(o)["name"])) {
			continue
		}
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "ConfigMap":
			s.create(o)
		}
	}
	// The policies hold once the API server has loaded them: the admin may
	// not create an App.
	waitFor(t, "the policies to hold", func() bool {
		code, _ := s.call("POST", objectPath(app("probe"), false), app("probe"), &admin, true)
		return code == 403 || code == 422
	})
	// And once each binding is loaded; a refused write is the only sign, so
	// wait for one of the last policy's.
	waitFor(t, "app-backend-impersonation to hold", func() bool {
		b := delegating(findKind(t, authn, "Backend", "kubernetes"))
		code, _ := s.call("POST", objectPath(b, false), b, &admin, true)
		return code == 403 || code == 422
	})
	// The API server loads each policy and binding on its own, so wait for a
	// write each one alone refuses.
	refusedBy := func(policy string, id identity, o map[string]any) {
		t.Helper()
		waitFor(t, policy+" to hold", func() bool {
			code, msg := s.call("POST", objectPath(o, false), o, &id, true)
			return (code == 403 || code == 422) && strings.Contains(msg, "'"+policy+"'")
		})
	}
	probeRGD := copyObject(rgd)
	meta(probeRGD)["name"] = "probe"
	refusedBy("kro-definition-guard", admin, probeRGD)
	refusedBy("kro-cluster-binding-guard", admin, map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "probe"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "edit"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "probe"}},
	})
	probeCRD := copyObject(appCRD)
	meta(probeCRD)["name"] = "probes.example.com"
	probeCRD["spec"].(map[string]any)["group"] = "example.com"
	probeCRD["spec"].(map[string]any)["names"] = map[string]any{"kind": "Probe", "plural": "probes", "singular": "probe", "listKind": "ProbeList"}
	refusedBy("kro-crd-guard", asKRO, probeCRD)
	probeSpace := copyObject(atespace)
	meta(probeSpace)["name"] = "probe"
	delete(meta(probeSpace), "annotations")
	refusedBy("app-atespaces", asPerson, probeSpace)
	probeGrant := copyObject(grant)
	meta(probeGrant)["name"] = "project-probe"
	delete(meta(probeGrant), "annotations")
	refusedBy("app-groupgrants", asPerson, probeGrant)
	refusedBy("app-record", asMachinesAPI, app("kube-probe"))
	probeChild := copyObject(findKind(t, appInstanceChildren(t, appDefinition, "app-fixture"), "ConfigMap", "project"))
	meta(probeChild)["name"] = "probe"
	refusedBy("kro-app-guard", asKRO, probeChild)
	refusedBy("app-argocd-guard", asArgoCD, probeChild)
	refusedBy("app-kind-writers", admin, appKind("probe"))

	// The API server compiles each expression when a policy is created,
	// which refuses one that does not compile. Its type check, which warns,
	// is kube-controller-manager's, which this test does not run.

	type write struct {
		name   string
		as     identity
		method string
		obj    map[string]any
		path   string // the object's own path, or a subresource's, when set
		refuse string // "" admits; otherwise a part of the refusal's message
	}
	check := func(w write) {
		t.Helper()
		path := w.path
		if path == "" {
			path = objectPath(w.obj, w.method != "POST")
		}
		as := w.as
		body := any(w.obj)
		if w.method == "DELETE" {
			body = nil
		}
		code, msg := s.call(w.method, path, body, &as, true)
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
	statusPath := func(o map[string]any) string { return objectPath(o, true) + "/status" }

	// app-writers.
	check(write{name: "the Machines service creates an App", as: asMachinesAPI, method: "POST", obj: app("web-shop")})
	check(write{name: "the admin creates an App", as: admin, method: "POST", obj: app("web-shop"), refuse: "Only the Machines service may create App web-shop"})
	check(write{name: "a platform owner creates an App", as: asOwner, method: "POST", obj: app("web-shop"), refuse: "Only the Machines service may create App web-shop"})
	upd := current(seeded)
	meta(upd)["finalizers"] = []any{"kro.run/finalizer"}
	setLabel(upd, "kro.run/owned", "true")
	setLabel(upd, "applyset.kubernetes.io/id", "applyset-x-v1")
	setLabel(upd, "app.kubernetes.io/managed-by", "kro")
	meta(upd)["annotations"] = map[string]any{"applyset.kubernetes.io/tooling": "kro/v0.10.0", "internal.kro.run/applyset-inventory-hash": "h"}
	check(write{name: "KRO stamps an App's finalizer, labels and annotations", as: asKRO, method: "PUT", obj: upd})
	upd = current(seeded)
	upd["spec"].(map[string]any)["creator"].(map[string]any)["subject"] = "someone-else"
	check(write{name: "KRO changes an App's spec", as: asKRO, method: "PUT", obj: upd, refuse: "KRO may change only the finalizers"})
	upd = current(seeded)
	setLabel(upd, "holos.run/project", "seeded")
	check(write{name: "KRO sets a label of its own choosing on an App", as: asKRO, method: "PUT", obj: upd, refuse: "KRO may change only the finalizers"})
	check(write{name: "the Machines service changes an App", as: asMachinesAPI, method: "PUT", obj: current(seeded)})
	check(write{name: "a person changes an App", as: asPerson, method: "PUT", obj: current(seeded), refuse: "Only the Machines service may change App seeded"})
	// A record's root is kept as it was created (app-record-root), even by
	// the Machines service, which app-record-ready also refuses any change
	// but the ready mark: the API server names one of the two, so the row
	// checks the refusal, and TestAppRecordRoot each policy's sentence.
	upd = current(seeded)
	upd["spec"].(map[string]any)["root"] = "layer"
	check(write{name: "the Machines service gives an App a root", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "App seeded"})
	// The Machines service changes only a record's ready mark
	// (app-record-ready).
	upd = current(seeded)
	setAnnotation(upd, "machines.holos.run/ready-at", "2026-12-05T13:36:36Z")
	check(write{name: "the Machines service marks a root ready", as: asMachinesAPI, method: "PUT", obj: upd})
	upd = current(seeded)
	setLabel(upd, "machines.holos.run/creator-client", "previews-worker")
	check(write{name: "the Machines service sets a label on a record", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at of App seeded"})
	upd = current(seeded)
	setAnnotation(upd, "example.com/note", "x")
	check(write{name: "the Machines service sets another annotation on a record", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at of"})
	// The attachments annotation is a managed data service's alone: on an
	// app's record it is another annotation.
	upd = current(seeded)
	setAnnotation(upd, "machines.holos.run/attachments", `[{"app":"x","uid":"y"}]`)
	check(write{name: "the Machines service sets the attachments annotation on an App", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at of App seeded"})
	upd = current(seeded)
	upd["spec"].(map[string]any)["creator"].(map[string]any)["subject"] = "someone-else"
	check(write{name: "the Machines service changes a record's spec", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at of"})
	upd = current(seeded)
	upd["spec"].(map[string]any)["postgres"] = map[string]any{"users": []any{map[string]any{"name": "app", "role": "writer"}}}
	check(write{name: "the Machines service gives an App Postgres users", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at of App seeded"})
	// fly mpg users and fly mpg databases: the Machines service changes a
	// managed Postgres's spec.postgres.users and spec.postgres.databases,
	// and no other key of its spec (app-record-ready), which
	// data-service-record checks.
	pgSpec := func(o map[string]any) map[string]any { return o["spec"].(map[string]any)["postgres"].(map[string]any) }
	upd = current(seededPG)
	pgSpec(upd)["users"] = []any{map[string]any{"name": "app", "role": "writer"}}
	pgSpec(upd)["databases"] = []any{map[string]any{"name": "shop"}}
	check(write{name: "the Machines service adds a managed Postgres's user and database", as: asMachinesAPI, method: "PUT", obj: upd})
	upd = current(seededPG)
	pgSpec(upd)["users"] = []any{map[string]any{"name": "app", "role": "reader", "passwordGeneration": int64(1)}}
	check(write{name: "the Machines service raises a user's password generation and changes its role", as: asMachinesAPI, method: "PUT", obj: upd})
	upd = current(seededPG)
	pgSpec(upd)["users"] = []any{map[string]any{"name": "app", "role": "reader", "passwordGeneration": int64(1)}, map[string]any{"name": "none", "role": "reader"}}
	check(write{name: "the Machines service adds the user none", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "names the user none, which the service keeps for its own"})
	upd = current(seededPG)
	pgSpec(upd)["majorVersion"] = int64(17)
	check(write{name: "the Machines service changes a managed Postgres's major version", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments and spec.postgres.users and spec.postgres.databases of ManagedPostgres pg-seeded"})
	upd = current(seededPG)
	upd["spec"].(map[string]any)["name"] = "renamed"
	check(write{name: "the Machines service renames a managed Postgres", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments and spec.postgres.users and spec.postgres.databases of ManagedPostgres pg-seeded"})
	upd = current(seededValkey)
	upd["spec"].(map[string]any)["postgres"] = map[string]any{"users": []any{map[string]any{"name": "app", "role": "writer"}}}
	check(write{name: "the Machines service gives a managed Valkey Postgres users", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at, machines.holos.run/attachments of ManagedValkey valkey-seeded"})
	upd = current(seeded)
	meta(upd)["finalizers"] = []any{"example.com/hold"}
	check(write{name: "the Machines service adds a finalizer to a record", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "may change only the annotations machines.holos.run/ready-at of"})
	st := current(seeded)
	st["status"] = map[string]any{"state": "ACTIVE"}
	check(write{name: "KRO writes an App's status", as: asKRO, method: "PUT", obj: st, path: statusPath(seeded)})
	check(write{name: "the Machines service writes an App's status", as: asMachinesAPI, method: "PUT", obj: st, path: statusPath(seeded), refuse: "Only KRO may write the status"})
	upd = current(seeded)
	meta(upd)["finalizers"] = []any{"foregroundDeletion"}
	check(write{name: "the garbage collector changes an App's finalizers", as: asGC, method: "PUT", obj: upd})
	upd = current(seeded)
	setLabel(upd, "kro.run/owned", "true")
	check(write{name: "the garbage collector changes an App's labels", as: asGC, method: "PUT", obj: upd, refuse: "Only the Machines service may change App seeded"})
	check(write{name: "a platform owner deletes an App", as: asOwner, method: "DELETE", obj: seeded})
	check(write{name: "the admin deletes an App", as: admin, method: "DELETE", obj: seeded})
	check(write{name: "a person deletes an App", as: asPerson, method: "DELETE", obj: seeded, refuse: "Only the Machines service and the platform's owners may delete"})
	check(write{name: "KRO deletes an App", as: asKRO, method: "DELETE", obj: seeded, refuse: "may delete"})

	// app-kind-writers: only Argo CD writes an AppKind, the garbage
	// collector its finalizers, and only the Machines service its status.
	newKind := appKind("preview")
	check(write{name: "the admin creates an AppKind", as: admin, method: "POST", obj: newKind, refuse: "Only Argo CD may write an AppKind"})
	check(write{name: "the Machines service creates an AppKind", as: asMachinesAPI, method: "POST", obj: newKind, refuse: "Only Argo CD may write an AppKind"})
	check(write{name: "Argo CD creates an AppKind", as: asArgoCD, method: "POST", obj: newKind})
	kind := seededKind
	upd = current(kind)
	upd["spec"].(map[string]any)["machines"].(map[string]any)["cpus"] = int64(64)
	check(write{name: "the Machines service raises a kind's caps", as: asMachinesAPI, method: "PUT", obj: upd, refuse: "Only Argo CD may write an AppKind"})
	check(write{name: "KRO raises a kind's caps", as: asKRO, method: "PUT", obj: upd, refuse: "Only Argo CD may write an AppKind"})
	check(write{name: "Argo CD changes an AppKind", as: asArgoCD, method: "PUT", obj: upd})
	st = current(kind)
	st["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "True", "reason": "DefinitionActive", "message": "", "lastTransitionTime": "2026-12-03T00:00:00Z"}}}
	check(write{name: "Argo CD writes an AppKind's status", as: asArgoCD, method: "PUT", obj: st, path: statusPath(kind), refuse: "Only the Machines service may write the status of AppKind app"})
	check(write{name: "the admin writes an AppKind's status", as: admin, method: "PUT", obj: st, path: statusPath(kind), refuse: "Only the Machines service may write the status of AppKind app"})
	check(write{name: "the Machines service writes an AppKind's status", as: asMachinesAPI, method: "PUT", obj: st, path: statusPath(kind)})
	upd = current(kind)
	meta(upd)["finalizers"] = []any{"foregroundDeletion"}
	check(write{name: "the garbage collector changes an AppKind's finalizers", as: asGC, method: "PUT", obj: upd})
	upd = current(kind)
	upd["spec"].(map[string]any)["definition"] = "other"
	check(write{name: "the garbage collector changes an AppKind's spec", as: asGC, method: "PUT", obj: upd, refuse: "Only Argo CD may write an AppKind"})
	check(write{name: "the admin deletes an AppKind", as: admin, method: "DELETE", obj: kind, refuse: "Only Argo CD may write an AppKind"})
	check(write{name: "Argo CD deletes an AppKind", as: asArgoCD, method: "DELETE", obj: kind})

	// app-writers: the Claim and the MachinesAPI an App nests, which KRO
	// alone writes, as the App's children of its name. kro-app-guard holds
	// KRO's write of one to the same, so a refusal of KRO's may be either's.
	for _, kind := range []string{"Claim", "MachinesAPI"} {
		n := nestedInstance(kind, "web-shop")
		check(write{name: "KRO creates an App's " + kind, as: asKRO, method: "POST", obj: n})
		check(write{name: "the Machines service creates a " + kind, as: asMachinesAPI, method: "POST", obj: n, refuse: "Only KRO may create " + kind + " web-shop"})
		check(write{name: "the admin creates a " + kind, as: admin, method: "POST", obj: n, refuse: "Only KRO may create " + kind + " web-shop"})
		unrooted := copyObject(n)
		delete(meta(unrooted)["labels"].(map[string]any), "applyset.kubernetes.io/part-of")
		check(write{name: "KRO creates a " + kind + " no App owns", as: asKRO, method: "POST", obj: unrooted, refuse: "KRO may"})
		misnamed := copyObject(n)
		setLabel(misnamed, "kro.run/instance-name", "other")
		check(write{name: "KRO creates a " + kind + " for an App of another name", as: asKRO, method: "POST", obj: misnamed, refuse: "KRO may"})
		other := copyObject(n)
		setLabel(other, "kro.run/instance-kind", "Widget")
		check(write{name: "KRO creates a " + kind + " for an instance of another kind", as: asKRO, method: "POST", obj: other, refuse: "KRO may"})

		sd := seededNested[kind]
		upd := current(sd)
		upd["spec"].(map[string]any)["creator"].(map[string]any)["email"] = "jeff@example.com"
		check(write{name: "KRO changes a " + kind + "'s spec", as: asKRO, method: "PUT", obj: upd})
		upd = current(sd)
		meta(upd)["finalizers"] = []any{"kro.run/finalizer"}
		setLabel(upd, "kro.run/owned", "true")
		setLabel(upd, "applyset.kubernetes.io/id", "applyset-y-v1")
		check(write{name: "KRO stamps a " + kind + "'s finalizer and labels", as: asKRO, method: "PUT", obj: upd})
		upd = current(sd)
		setLabel(upd, "kro.run/instance-name", "other")
		check(write{name: "KRO moves a " + kind + " to another App", as: asKRO, method: "PUT", obj: upd, refuse: "KRO may"})
		check(write{name: "a person changes a " + kind, as: asPerson, method: "PUT", obj: current(sd), refuse: "Only KRO may change " + kind + " seeded"})
		check(write{name: "the Machines service changes a " + kind, as: asMachinesAPI, method: "PUT", obj: current(sd), refuse: "Only KRO may change " + kind + " seeded"})
		st := current(sd)
		st["status"] = map[string]any{"state": "ACTIVE", "namespace": "seeded"}
		check(write{name: "KRO writes a " + kind + "'s status", as: asKRO, method: "PUT", obj: st, path: statusPath(sd)})
		check(write{name: "the Machines service writes a " + kind + "'s status", as: asMachinesAPI, method: "PUT", obj: st, path: statusPath(sd), refuse: "Only KRO may write the status of " + kind + " seeded"})
		upd = current(sd)
		meta(upd)["finalizers"] = []any{"foregroundDeletion"}
		check(write{name: "the garbage collector changes a " + kind + "'s finalizers", as: asGC, method: "PUT", obj: upd})
		check(write{name: "a person deletes a " + kind, as: asPerson, method: "DELETE", obj: sd, refuse: "Only KRO and the platform's owners may delete " + kind + " seeded"})
		check(write{name: "the Machines service deletes a " + kind, as: asMachinesAPI, method: "DELETE", obj: sd, refuse: "Only KRO and the platform's owners may delete " + kind + " seeded"})
		check(write{name: "a platform owner deletes a " + kind, as: asOwner, method: "DELETE", obj: sd})
		check(write{name: "KRO deletes a " + kind, as: asKRO, method: "DELETE", obj: sd})
	}

	// app-record.
	noSpec := app("no-spec")
	delete(noSpec, "spec")
	check(write{name: "an App with no spec", as: asMachinesAPI, method: "POST", obj: noSpec, refuse: "needs a spec that names its creator and its organization"})
	for _, c := range []struct{ name, refuse string }{
		{"demo", "The name demo is taken: an atespace in Substrate has it."},
		{"microvm-test", "an atespace in Substrate has it"},
		{"choria", "a project claim of the platform has it"},
		{"jeff", "it is a person's username"},
		{"secrets", "the platform serves a host of that name"},
		{"keycloak", "a component of the platform has it"},
		{"toolhive-system", "a namespace or another name of its own"},
		{"kube-tools", "begins with kube-"},
		{"seabank-tools", "begins with seabank-"},
		{"project-x", "begins with project-"},
		{"a--b", "is not an app name"},
		{"x", "is 1 characters long"},
		{strings.Repeat("a", 55), "is 55 characters long"},
	} {
		check(write{name: "an App named " + c.name, as: asMachinesAPI, method: "POST", obj: app(c.name), refuse: c.refuse})
	}
	check(write{name: "an App named " + strings.Repeat("a", 54), as: asMachinesAPI, method: "POST", obj: app(strings.Repeat("a", 54))})
	bad := app("bad-creator")
	bad["spec"].(map[string]any)["creator"].(map[string]any)["username"] = "system:admin"
	check(write{name: "an App whose creator's username is system:admin", as: asMachinesAPI, method: "POST", obj: bad, refuse: "is not a Keycloak username"})
	bad = app("bad-email")
	bad["spec"].(map[string]any)["creator"].(map[string]any)["email"] = "Jeff@bank"
	check(write{name: "an App whose creator's email is malformed", as: asMachinesAPI, method: "POST", obj: bad, refuse: "is not an email address"})
	bad = app("bad-org")
	bad["spec"].(map[string]any)["org"] = "shipyard"
	check(write{name: "an App in another organization", as: asMachinesAPI, method: "POST", obj: bad, refuse: "organization marina"})
	bad = app("bad-issuer")
	bad["spec"].(map[string]any)["creator"].(map[string]any)["issuer"] = "https://keycloak.shipyard.bank.internal/realms/default"
	check(write{name: "an App whose creator signed in elsewhere", as: asMachinesAPI, method: "POST", obj: bad, refuse: "is not https://keycloak.marina.aavis.dev/realms/default"})

	// kro-definition-guard.
	other := copyObject(rgd)
	meta(other)["name"] = "other"
	check(write{name: "Argo CD creates a definition", as: asArgoCD, method: "POST", obj: other})
	check(write{name: "the admin creates a definition", as: admin, method: "POST", obj: other, refuse: "Only Argo CD may write a ResourceGraphDefinition"})
	check(write{name: "KRO creates a definition", as: asKRO, method: "POST", obj: other, refuse: "Only Argo CD may write a ResourceGraphDefinition"})
	upd = current(rgd)
	meta(upd)["finalizers"] = []any{"kro.run/finalizer"}
	check(write{name: "KRO adds a definition's finalizer", as: asKRO, method: "PUT", obj: upd})
	upd = current(rgd)
	upd["spec"].(map[string]any)["schema"].(map[string]any)["categories"] = []any{"other"}
	check(write{name: "KRO changes a definition's spec", as: asKRO, method: "PUT", obj: upd, refuse: "Only Argo CD may write a ResourceGraphDefinition"})
	upd = current(rgd)
	meta(upd)["finalizers"] = []any{"foregroundDeletion"}
	check(write{name: "the garbage collector changes a definition's finalizers", as: asGC, method: "PUT", obj: upd})
	upd = current(rgd)
	upd["spec"].(map[string]any)["schema"].(map[string]any)["categories"] = []any{"other"}
	check(write{name: "the garbage collector changes a definition's spec", as: asGC, method: "PUT", obj: upd, refuse: "Only Argo CD may write a ResourceGraphDefinition"})
	revision := map[string]any{
		"apiVersion": "internal.kro.run/v1alpha1", "kind": "GraphRevision",
		"metadata": map[string]any{"name": "app-r00001"},
		"spec":     map[string]any{"revision": 1, "snapshot": map[string]any{"generation": 1, "name": "app", "spec": rgd["spec"]}},
	}
	check(write{name: "KRO creates a GraphRevision", as: asKRO, method: "POST", obj: revision})
	check(write{name: "Argo CD creates a GraphRevision", as: asArgoCD, method: "POST", obj: revision, refuse: "Only KRO may write a GraphRevision"})
	check(write{name: "the admin creates a GraphRevision", as: admin, method: "POST", obj: revision, refuse: "Only KRO may write a GraphRevision"})
	check(write{name: "Argo CD deletes a definition", as: asArgoCD, method: "DELETE", obj: rgd})
	check(write{name: "a platform owner deletes a definition", as: asOwner, method: "DELETE", obj: rgd, refuse: "Only Argo CD"})

	// app-atespaces.
	newSpace := copyObject(atespace)
	meta(newSpace)["name"] = "web-shop"
	delete(meta(newSpace), "annotations")
	newSpace["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:web-shop:ate-client"}
	newSpace["spec"].(map[string]any)["editors"] = []any{"user:system:serviceaccount:machines-api:machines-api"}
	newSpace["spec"].(map[string]any)["adopt"] = false
	// An Atespace and a GroupGrant are a Claim's children.
	asAppChild := func(o map[string]any, app string) map[string]any {
		return asChild(o, "Claim", "machines.holos.run", app)
	}
	check(write{name: "KRO creates an App's Atespace", as: asKRO, method: "POST", obj: asAppChild(newSpace, "web-shop")})
	adopting := copyObject(newSpace)
	adopting["spec"].(map[string]any)["adopt"] = true
	check(write{name: "KRO creates an Atespace that adopts", as: asKRO, method: "POST", obj: asAppChild(adopting, "web-shop"), refuse: "KRO may not write Atespace web-shop with spec.adopt"})
	check(write{name: "a person creates an Atespace", as: asPerson, method: "POST", obj: newSpace, refuse: "Only Argo CD and KRO may create Atespace web-shop"})
	foreign := copyObject(newSpace)
	foreign["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:choria:ate-client"}
	check(write{name: "an Atespace owned by another namespace's ServiceAccount", as: asArgoCD, method: "POST", obj: foreign, refuse: "user:system:serviceaccount:choria:ate-client is an owner"})
	foreign = copyObject(newSpace)
	foreign["spec"].(map[string]any)["editors"] = []any{"user:oidc:jeff"}
	check(write{name: "an Atespace with a person as editor", as: asArgoCD, method: "POST", obj: foreign, refuse: "user:oidc:jeff is an editor"})
	// The Holos API server edits only the Atespace of a claim that opts in
	// to it, or of every claim where static sites are installed
	// (HolosAPIClaims, components/project/app_admission.cue), such as
	// marina's hello-two, which the rendered Atespaces above admit.
	foreign = copyObject(newSpace)
	foreign["spec"].(map[string]any)["editors"] = []any{"user:system:serviceaccount:holos-api:holos-api"}
	check(write{name: "an Atespace with the Holos API server as editor, whose claim does not opt in", as: asArgoCD, method: "POST", obj: foreign, refuse: "user:system:serviceaccount:holos-api:holos-api is an editor"})
	foreign["spec"].(map[string]any)["editors"] = []any{workloadsPrincipal}
	check(write{name: "an Atespace with capabilities-controller as editor, whose claim may make no workloads", as: asArgoCD, method: "POST", obj: foreign, refuse: workloadsPrincipal + " is an editor"})
	upd = current(atespace)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	check(write{name: "holos-controller adds an Atespace's finalizer", as: asController, method: "PUT", obj: upd})
	// holos-controller adds its finalizer with a typed Update, whose
	// omitempty drops a false adopt and an empty editors list; a true adopt
	// it keeps, so one that goes missing is a change of the spec.
	if _, ok := appSpace["spec"].(map[string]any)["adopt"]; ok {
		t.Errorf("the App's Atespace sets spec.adopt: %v", appSpace["spec"].(map[string]any)["adopt"])
	}
	upd = current(appSpace)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	check(write{name: "holos-controller adds the finalizer of an App's Atespace", as: asController, method: "PUT", obj: upd})
	upd = current(notAdopting)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	check(write{name: "holos-controller adds an Atespace's finalizer and keeps adopt: false", as: asController, method: "PUT", obj: upd})
	delete(upd["spec"].(map[string]any), "adopt")
	check(write{name: "holos-controller adds an Atespace's finalizer and drops adopt: false", as: asController, method: "PUT", obj: upd})
	upd["spec"].(map[string]any)["adopt"] = true
	check(write{name: "holos-controller turns adopt: false to true", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace not-adopting"})
	upd = current(atespace)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	delete(upd["spec"].(map[string]any), "adopt")
	check(write{name: "holos-controller drops adopt: true", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace choria"})
	upd = current(atespace)
	upd["spec"].(map[string]any)["adopt"] = false
	check(write{name: "holos-controller turns adopt: true to false", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace choria"})
	upd = current(atespace)
	upd["spec"].(map[string]any)["editors"] = []any{}
	check(write{name: "holos-controller adds an empty editors list", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace choria"})
	upd = current(appSpace)
	delete(upd["spec"].(map[string]any), "deletionPolicy")
	check(write{name: "holos-controller drops an App's Atespace's deletionPolicy", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace app-fixture"})
	upd = current(atespace)
	upd["spec"].(map[string]any)["deletionPolicy"] = "Delete"
	check(write{name: "holos-controller changes an Atespace's spec", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace choria"})
	st = current(atespace)
	st["status"] = map[string]any{"observedGeneration": 1}
	check(write{name: "holos-controller writes an Atespace's status", as: asController, method: "PUT", obj: st, path: statusPath(atespace)})
	check(write{name: "KRO writes an Atespace's status", as: asKRO, method: "PUT", obj: st, path: statusPath(atespace), refuse: "may write the status of Atespace choria"})
	check(write{name: "Argo CD deletes an Atespace", as: asArgoCD, method: "DELETE", obj: atespace})
	check(write{name: "holos-controller deletes an Atespace", as: asController, method: "DELETE", obj: atespace, refuse: "Only Argo CD and KRO may delete Atespace choria"})

	// app-groupgrants.
	newGrant := copyObject(grant)
	meta(newGrant)["name"] = "project-web-shop"
	delete(meta(newGrant), "annotations")
	newGrant["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop/roles/owner")}
	check(write{name: "KRO creates an App's GroupGrant", as: asKRO, method: "POST", obj: asAppChild(newGrant, "web-shop")})
	check(write{name: "the Machines service creates a GroupGrant", as: asMachinesAPI, method: "POST", obj: newGrant, refuse: "Only Argo CD and KRO may create GroupGrant"})
	wide := copyObject(newGrant)
	wide["spec"].(map[string]any)["groups"] = []any{names.group("/platform/owners")}
	check(write{name: "a GroupGrant of /platform/owners", as: asArgoCD, method: "POST", obj: wide, refuse: "may grant only groups under " + names.group("/projects/web-shop/") + ", and " + names.group("/platform/owners") + " is not"})
	misnamed := copyObject(newGrant)
	meta(misnamed)["name"] = "web-shop"
	otherBackend := copyObject(newGrant)
	otherBackend["spec"].(map[string]any)["backendRef"] = map[string]any{"name": "other"}
	check(write{name: "a GroupGrant for another Backend", as: asArgoCD, method: "POST", obj: otherBackend, refuse: "names the Backend other"})
	check(write{name: "a GroupGrant not named project-<name>", as: asArgoCD, method: "POST", obj: misnamed, refuse: "A GroupGrant is named project-<name>"})
	// app-groupgrants and the delegated writes' writes Backend, on marina,
	// which serves the ProjectRoot: <project>.delegated-writes grants
	// exactly the project's owner group, and no grant names the first-write
	// Backend.
	writesGrant := copyObject(newGrant)
	meta(writesGrant)["name"] = "web-shop.delegated-writes"
	writesGrant["spec"].(map[string]any)["backendRef"] = map[string]any{"name": "delegated-writes"}
	check(write{name: "Argo CD creates a project's grant for the writes Backend", as: asArgoCD, method: "POST", obj: writesGrant})
	editorGrant := copyObject(writesGrant)
	meta(editorGrant)["name"] = "web-shop-2.delegated-writes"
	editorGrant["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-2/roles/editor")}
	check(write{name: "a writes grant of an editor group", as: asArgoCD, method: "POST", obj: editorGrant, refuse: "grants exactly " + names.group("/projects/web-shop-2/roles/owner")})
	twoGroups := copyObject(writesGrant)
	meta(twoGroups)["name"] = "web-shop-3.delegated-writes"
	twoGroups["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-3/roles/owner"), names.group("/platform/owners")}
	check(write{name: "a writes grant of two groups", as: asArgoCD, method: "POST", obj: twoGroups, refuse: "grants exactly " + names.group("/projects/web-shop-3/roles/owner")})
	otherProject := copyObject(writesGrant)
	meta(otherProject)["name"] = "web-shop-4.delegated-writes"
	check(write{name: "a writes grant of another project's group", as: asArgoCD, method: "POST", obj: otherProject, refuse: "grants exactly " + names.group("/projects/web-shop-4/roles/owner")})
	claimName := copyObject(writesGrant)
	meta(claimName)["name"] = "project-web-shop-5"
	claimName["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-5/roles/owner")}
	check(write{name: "a writes grant named as a claim's", as: asArgoCD, method: "POST", obj: claimName, refuse: "A GroupGrant for the Backend delegated-writes is named <project>.delegated-writes"})
	firstWriteGrant := copyObject(newGrant)
	meta(firstWriteGrant)["name"] = "project-web-shop-6"
	firstWriteGrant["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-6/roles/owner")}
	firstWriteGrant["spec"].(map[string]any)["backendRef"] = map[string]any{"name": "delegated-first-write"}
	check(write{name: "a grant for the first-write Backend", as: asArgoCD, method: "POST", obj: firstWriteGrant, refuse: "names the Backend delegated-first-write"})
	st = current(grant)
	st["status"] = map[string]any{"observedGeneration": 1}
	check(write{name: "holos-authenticator writes a GroupGrant's status", as: asAuthn, method: "PUT", obj: st, path: statusPath(grant)})
	check(write{name: "holos-controller writes a GroupGrant's status", as: asController, method: "PUT", obj: st, path: statusPath(grant), refuse: "may write the status of GroupGrant"})

	// kro-cluster-binding-guard.
	crb := map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "people-view"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "view"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "people"}},
	}
	check(write{name: "a ClusterRoleBinding to view", as: admin, method: "POST", obj: crb})
	for _, role := range []string{"admin", "edit"} {
		b := copyObject(crb)
		b["roleRef"].(map[string]any)["name"] = role
		check(write{name: "a ClusterRoleBinding to " + role + " by the admin", as: admin, method: "POST", obj: b, refuse: "may not bind the ClusterRole " + role})
		check(write{name: "a ClusterRoleBinding to " + role + " by Argo CD", as: asArgoCD, method: "POST", obj: b, refuse: "may not bind the ClusterRole " + role})
	}

	// app-backend-impersonation.
	backend := findKind(t, authn, "Backend", "kubernetes")
	check(write{name: "the Backend as rendered", as: asArgoCD, method: "POST", obj: backend})
	imp := delegating(backend)
	check(write{name: "a Backend with delegated impersonation", as: asArgoCD, method: "POST", obj: imp, refuse: "may not set spec.impersonation"})

	// kro-crd-guard: KRO generates the CRDs of the App's definitions and of
	// holos-api's data service graphs and of the platform's beside them, the
	// Coder workspace's and the ProjectRoot's on marina, and no other.
	upd = current(appCRD)
	meta(upd)["annotations"] = map[string]any{"kro.run/touched": "yes"}
	check(write{name: "KRO updates the App's CRD", as: asKRO, method: "PUT", obj: upd})
	widget := copyObject(appCRD)
	meta(widget)["name"] = "widgets.example.com"
	widget["spec"].(map[string]any)["group"] = "example.com"
	widget["spec"].(map[string]any)["names"] = map[string]any{"kind": "Widget", "plural": "widgets", "singular": "widget", "listKind": "WidgetList"}
	check(write{name: "KRO creates another CRD", as: asKRO, method: "POST", obj: widget, refuse: "KRO generates the CRDs of the kinds of app and the compositions they nest, and of the kinds of managed data service, and of the platform definitions beside them, apps.machines.holos.run, claims.machines.holos.run, machinesapis.machines.holos.run, layerapps.machines.holos.run, onyxpreviews.machines.holos.run, onyxlives.machines.holos.run, onyxstandalonev2s.machines.holos.run, persistencelayerv2s.machines.holos.run, managedpostgreses.machines.holos.run, managedvalkeys.machines.holos.run, postgresdatabases.data.capabilities.holos.run, valkeycaches.data.capabilities.holos.run, postgresinstancegraphs.api.holos.run, valkeyinstancegraphs.api.holos.run, claudetoolsgraphs.api.holos.run, claudeworkspacegraphs.api.holos.run, claudeagentgraphs.api.holos.run, onyxworkspaces.workspaces.holos.run, holosagents.console.holos.run, projectroots.console.holos.run, and no other"})
	// and the CRDs of holos-api's data service graphs (HolosAPI.dataServices),
	// which its guard entry names (KRO.generatedCRDs).
	graphCRD := copyObject(appCRD)
	meta(graphCRD)["name"] = "postgresinstancegraphs.api.holos.run"
	graphCRD["spec"].(map[string]any)["group"] = "api.holos.run"
	graphCRD["spec"].(map[string]any)["names"] = map[string]any{"kind": "PostgresInstanceGraph", "plural": "postgresinstancegraphs", "singular": "postgresinstancegraph", "listKind": "PostgresInstanceGraphList"}
	check(write{name: "KRO creates holos-api's graph CRD", as: asKRO, method: "POST", obj: graphCRD})
	// and those of the Claude kinds' graphs (HolosAPI.claude), namespaced.
	claudeCRD := copyObject(appCRD)
	meta(claudeCRD)["name"] = "claudeagentgraphs.api.holos.run"
	claudeCRD["spec"].(map[string]any)["group"] = "api.holos.run"
	claudeCRD["spec"].(map[string]any)["scope"] = "Namespaced"
	claudeCRD["spec"].(map[string]any)["names"] = map[string]any{"kind": "ClaudeAgentGraph", "plural": "claudeagentgraphs", "singular": "claudeagentgraph", "listKind": "ClaudeAgentGraphList"}
	check(write{name: "KRO creates the Claude agent's graph CRD", as: asKRO, method: "POST", obj: claudeCRD})
	// and the Coder workspace's (KRO.platformCRDs).
	workspaceCRD := copyObject(appCRD)
	meta(workspaceCRD)["name"] = "onyxworkspaces.workspaces.holos.run"
	workspaceCRD["spec"].(map[string]any)["group"] = "workspaces.holos.run"
	workspaceCRD["spec"].(map[string]any)["scope"] = "Namespaced"
	workspaceCRD["spec"].(map[string]any)["names"] = map[string]any{"kind": "OnyxWorkspace", "plural": "onyxworkspaces", "singular": "onyxworkspace", "listKind": "OnyxWorkspaceList"}
	check(write{name: "KRO creates the Coder workspace's CRD", as: asKRO, method: "POST", obj: workspaceCRD})
	for _, o := range nestedCRDs {
		upd = current(o)
		meta(upd)["annotations"] = map[string]any{"kro.run/touched": "yes"}
		check(write{name: "KRO updates the CRD " + fmt.Sprint(meta(o)["name"]), as: asKRO, method: "PUT", obj: upd})
	}

	// app-argocd-guard: a CUE claim on an App's name. The App web-app's
	// Namespace, a ConfigMap in it and its impersonator ClusterRole exist,
	// as KRO wrote them; the claim of the same name renders objects of the
	// same names, which Argo CD writes.
	appChildren := appInstanceChildren(t, appDefinition, "web-app")
	child := func(kind, name string) map[string]any {
		return copyObject(findKind(t, appChildren, kind, name))
	}
	appNS := child("Namespace", "web-app")
	s.create(appNS)
	appCM := child("ConfigMap", "project")
	s.create(appCM)
	impersonator := "seabank-authenticator-impersonator-project-web-app"
	appRole := child("ClusterRole", impersonator)
	s.create(appRole)

	// kro-app-guard: a child of an App from before the split, which no
	// definition renders now, in the App's Namespace: KRO deletes it, with
	// the App or as a prune, and may not create it.
	oldCM := asChild(findKind(t, appDefinitionChildren(t, appDefinition, "web-app"), "ConfigMap", "project"), "App", "machines.holos.run", "web-app")
	meta(oldCM)["name"] = "project-before-the-split"
	s.create(oldCM)
	check(write{name: "KRO deletes an App's child from before the split", as: asKRO, method: "DELETE", obj: oldCM})
	again := copyObject(oldCM)
	meta(again)["name"] = "project-again"
	check(write{name: "KRO creates an App's child from before the split", as: asKRO, method: "POST", obj: again, refuse: "the definition of App renders no such child"})

	// kro-app-guard: a child Role's rules, in the namespace the App's Claim
	// made.
	role := child("Role", "machines-api-token")
	check(write{name: "KRO writes the Role of an App's MachinesAPI as the definition renders it", as: asKRO, method: "POST", obj: role})
	wider := copyObject(role)
	wider["rules"] = append(wider["rules"].([]any), map[string]any{"apiGroups": []any{""}, "resources": []any{"secrets"}, "verbs": []any{"get"}})
	check(write{name: "KRO writes the Role of an App's MachinesAPI with a rule more", as: asKRO, method: "POST", obj: wider, refuse: "its rules are not the ones the definition of MachinesAPI renders"})
	elsewhere := copyObject(role)
	meta(elsewhere)["namespace"] = "app-fixture"
	setLabel(elsewhere, "kro.run/instance-name", "app-fixture")
	check(write{name: "KRO writes the Role of an App's MachinesAPI in a namespace no Claim made", as: asKRO, method: "POST", obj: elsewhere, refuse: "is in the namespace the Claim of its own record made"})
	claim := committed(t, "project-choria")
	asClaim := func(kind, name string) map[string]any {
		o := copyObject(findKind(t, claim, kind, name))
		b, _ := json.Marshal(o)
		_ = json.Unmarshal([]byte(strings.ReplaceAll(string(b), "choria", "web-app")), &o)
		return o
	}
	claimNS := asClaim("Namespace", "choria")
	meta(claimNS)["resourceVersion"] = meta(current(appNS))["resourceVersion"]
	check(write{name: "Argo CD applies a claim's Namespace over an App's", as: asArgoCD, method: "PUT", obj: claimNS, refuse: "Namespace web-app belongs to App web-app, which KRO manages; a CUE claim of the same name cannot take it, and Argo CD may not update it"})
	check(write{name: "Argo CD prunes an App's Namespace", as: asArgoCD, method: "DELETE", obj: appNS, refuse: "Namespace web-app belongs to App web-app"})
	check(write{name: "Argo CD creates a claim's RoleBinding in an App's Namespace", as: asArgoCD, method: "POST", obj: asClaim("RoleBinding", "choria-owners"), refuse: "RoleBinding web-app/web-app-owners is in Namespace web-app, which belongs to App web-app"})
	check(write{name: "Argo CD updates an App's ConfigMap", as: asArgoCD, method: "PUT", obj: current(appCM), refuse: "ConfigMap web-app/project belongs to App web-app"})
	claimRole := asClaim("ClusterRole", "seabank-authenticator-impersonator-project-choria")
	meta(claimRole)["resourceVersion"] = meta(current(appRole))["resourceVersion"]
	check(write{name: "Argo CD applies a claim's ClusterRole over an App's", as: asArgoCD, method: "PUT", obj: claimRole, refuse: "ClusterRole " + impersonator + " belongs to App web-app"})
	check(write{name: "Argo CD creates an object with an App's labels", as: asArgoCD, method: "POST", obj: child("Namespace", "web-app"), refuse: "belongs to App web-app"})
	// An ApplySet of another tool, such as kubectl's, carries no kro.run/
	// label; another instance of KRO's child carries both.
	tagged := asClaim("Namespace", "choria")
	meta(tagged)["name"] = "tagged"
	setLabel(tagged, "applyset.kubernetes.io/part-of", "applyset-other-v1")
	check(write{name: "Argo CD creates an object in kubectl's ApplySet", as: asArgoCD, method: "POST", obj: tagged})
	setLabel(tagged, "kro.run/instance-kind", "Widget")
	setLabel(tagged, "kro.run/instance-group", "example.com")
	setLabel(tagged, "kro.run/instance-name", "w1")
	check(write{name: "Argo CD creates an object of another KRO instance", as: asArgoCD, method: "POST", obj: tagged, refuse: "Namespace tagged belongs to Widget w1, an instance KRO manages (applyset.kubernetes.io/part-of=applyset-other-v1)"})

	// app-argocd-namespace-guard: an object of a kind no App child is, in
	// an App's Namespace and elsewhere.
	statefulSet := func(ns string) map[string]any {
		labels := map[string]any{"app": "db"}
		return map[string]any{
			"apiVersion": "apps/v1", "kind": "StatefulSet",
			"metadata": map[string]any{"name": "db", "namespace": ns},
			"spec": map[string]any{
				"selector": map[string]any{"matchLabels": labels},
				"template": map[string]any{
					"metadata": map[string]any{"labels": labels},
					"spec":     map[string]any{"containers": []any{map[string]any{"name": "db", "image": "postgres"}}},
				},
			},
		}
	}
	refusedBy("app-argocd-namespace-guard", asArgoCD, statefulSet("web-app"))
	check(write{name: "Argo CD creates a claim's StatefulSet in an App's Namespace", as: asArgoCD, method: "POST", obj: statefulSet("web-app"), refuse: "StatefulSet web-app/db is in Namespace web-app, which belongs to App web-app"})
	check(write{name: "the admin creates a StatefulSet in an App's Namespace", as: admin, method: "POST", obj: statefulSet("web-app")})
	check(write{name: "Argo CD creates a StatefulSet in a Namespace of no App", as: asArgoCD, method: "POST", obj: statefulSet("app-fixture")})
	if code, msg := s.call("POST", objectPath(statefulSet("nowhere"), false), statefulSet("nowhere"), &asArgoCD, true); code != 404 || strings.Contains(msg, "ValidatingAdmissionPolicy") {
		t.Errorf("Argo CD creates a StatefulSet in a namespace that does not exist: %d %s; want 404 from the namespace's lifecycle", code, msg)
	}
	check(write{name: "KRO updates an App's Namespace", as: asKRO, method: "PUT", obj: current(appNS)})
	check(write{name: "KRO updates an App's ClusterRole", as: asKRO, method: "PUT", obj: current(appRole)})
	check(write{name: "a platform owner deletes an App's Namespace", as: asOwner, method: "DELETE", obj: appNS})

	// An App on a removed claim's name: Argo CD leaves the claim's Namespace
	// and its Organization, and KRO may not take either over.
	goneNS := copyObject(findKind(t, claim, "Namespace", "choria"))
	b, _ := json.Marshal(goneNS)
	_ = json.Unmarshal([]byte(strings.ReplaceAll(string(b), "choria", "gone")), &goneNS)
	check(write{name: "Argo CD creates a claim's Namespace, which carries no KRO label", as: asArgoCD, method: "POST", obj: goneNS})
	s.create(goneNS)
	goneOrg := copyObject(findKind(t, claim, "Organization", "choria"))
	b, _ = json.Marshal(goneOrg)
	_ = json.Unmarshal([]byte(strings.ReplaceAll(string(b), "choria", "gone")), &goneOrg)
	s.create(goneOrg)
	goneChildren := appInstanceChildren(t, appDefinition, "gone")
	for _, kind := range []string{"Namespace", "Organization"} {
		o := copyObject(findKind(t, goneChildren, kind, "gone"))
		meta(o)["resourceVersion"] = meta(s.get(o))["resourceVersion"]
		check(write{name: "KRO applies an App's " + kind + " over a removed claim's", as: asKRO, method: "PUT", obj: o, refuse: "KRO may not adopt"})
	}

	// Everything of these kinds that marina's render has is admitted as Argo
	// CD writes it.
	var rendered []map[string]any
	for _, dir := range renderedComponents(t) {
		for _, o := range decodeAll(t, dir) {
			switch o["kind"] {
			case "Atespace", "GroupGrant", "Backend", "ClusterRoleBinding", "ResourceGraphDefinition", "Namespace":
				rendered = append(rendered, o)
			}
		}
	}
	if extra := os.Getenv("ADMISSION_EXTRA_OBJECTS"); extra != "" {
		// A scratch check: objects exported from a live cluster, one JSON or
		// YAML file each or a List, admitted as Argo CD writes them.
		rendered = append(rendered, decodeAll(t, extra)...)
	}
	for _, o := range rendered {
		o = copyObject(o)
		md := meta(o)
		for _, f := range []string{"resourceVersion", "uid", "creationTimestamp", "generation", "managedFields"} {
			delete(md, f)
		}
		delete(o, "status")
		if ns, ok := md["namespace"].(string); ok {
			s.call("POST", "/api/v1/namespaces", map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}, nil, false)
		}
		name := fmt.Sprintf("the rendered %s %v/%v", o["kind"], md["namespace"], md["name"])
		// One that exists already is an update.
		if code, _ := s.call("GET", objectPath(o, true), nil, nil, false); code == 200 {
			md["resourceVersion"] = meta(s.get(o))["resourceVersion"]
			check(write{name: name, as: asArgoCD, method: "PUT", obj: o})
			continue
		}
		check(write{name: name, as: asArgoCD, method: "POST", obj: o})
	}
}

// renderedComponents are the directories of marina's committed render: its
// components and its claims' own manifests.
func renderedComponents(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "marina", "*", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

// appDefinitionChildren are the children of the App's definitions, among
// defs, for an App of name, created by jeff: the App's own Claim and
// MachinesAPI, and theirs (evalApp).
func appDefinitionChildren(t *testing.T, defs []map[string]any, name string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range appChildren(t, defs, name) {
		out = append(out, c.object)
	}
	return out
}

// appInstanceChildren are appDefinitionChildren with the labels KRO puts on
// each, of the instance that writes it: the App, its Claim or its
// MachinesAPI, each of the App's name.
func appInstanceChildren(t *testing.T, defs []map[string]any, name string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range appChildren(t, defs, name) {
		out = append(out, asChild(c.object, c.kind, "machines.holos.run", name))
	}
	return out
}

func appChildren(t *testing.T, defs []map[string]any, name string) []*child {
	t.Helper()
	_, _, byKey := evalApp(t, defs, map[string]string{
		"schema.metadata.name":         name,
		"schema.spec.creator.username": "jeff",
		"schema.spec.creator.email":    "jeff@bank.internal",
	})
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]*child, 0, len(keys))
	for _, k := range keys {
		out = append(out, byKey[k])
	}
	return out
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
