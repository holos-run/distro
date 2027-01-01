package rendertest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ownSiteServer is a copy of the module in which the example cluster makes
// projects from the console, and serves their static sites with a program of
// the site directory's own (docs/sites.md, A site's own server of static sites).
func ownSiteServer(t *testing.T) string {
	t.Helper()
	files := map[string]string{}
	// The component is a site's own, and a site that runs these tests lists it.
	if site.cluster == "" {
		files["own-site-server-test.cue"] = "package holos\n\nsite: components: [\"holos-api\"]\n"
	}
	insert := func(name, after, text string) {
		t.Helper()
		data, ok := files[name]
		if !ok {
			b, err := os.ReadFile(filepath.Join("..", name))
			if err != nil {
				t.Fatal(err)
			}
			data = string(b)
		}
		i := strings.Index(data, after)
		if i < 0 {
			t.Fatalf("%s has no %q", name, after)
		}
		i += len(after)
		files[name] = data[:i] + text + data[i:]
	}
	insert("clusters.cue", "\nclusters: "+exampleCluster+": {\n\tsite: sites.coast\n\tcomponents: [\n", `		"holos-api",
		"console-project-root",
`)
	insert("clusters.cue", "\nclusters: "+exampleCluster+": {\n", `	providers: holosAPI: siteServer: {
		namespace:      "pages"
		serviceAccount: "pages-server"
		service:        "pages-gate"
		actorHosts: ["page-*"]
	}
`)
	insert(filepath.Join("pins", exampleCluster+".cue"), "\npins: "+exampleCluster+": {\n", `	holosAPI: enabled: true
`)
	return module(t, files)
}

// TestOwnSiteServerProjectRoot checks that KRO's guards let a project claimed in
// the console have static sites that a program of the site directory's own
// serves: KRO writes each object that the definition of ProjectRoot makes for
// them, and may not send the same names to another program.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does, and holos on
// PATH.
func TestOwnSiteServerProjectRoot(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	if os.Getenv(envtestVar) != "1" && os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", envtestVar)
	}
	requireTools(t)
	dir := ownSiteServer(t)
	render := func(component string) []map[string]any {
		t.Helper()
		out := t.TempDir()
		if o, err := run(dir, "holos", "render", "component", "./components/"+component,
			"-t", "clusterName="+exampleCluster, "-t", "holos_component_name="+component, "--write-to", out); err != nil {
			t.Fatalf("holos render component %s: %v:\n%s", component, err, o)
		}
		return decodeAll(t, out)
	}

	s := startAPIServer(t, assets)
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, ns := range []string{"ate-system", "istio-ingress", "pages"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	for _, o := range ofKind(committedOn(t, exampleCluster, "cert-manager", "gateway-api", "seabank-controller"), "CustomResourceDefinition") {
		switch meta(o)["name"] {
		case "atespaces.substrate.holos.run", "certificates.cert-manager.io", "listenersets.gateway.networking.k8s.io", "httproutes.gateway.networking.k8s.io":
			s.create(o)
		}
	}
	for _, o := range render("kro") {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			s.create(o)
		}
	}

	// children are what KRO applies for the root acme, by the ID in the
	// definition.
	children := map[string]map[string]any{}
	rgd := findKind(t, render("console-project-root"), "ResourceGraphDefinition", "project-root")
	for _, r := range field(rgd, "spec", "resources").([]any) {
		r := r.(map[string]any)
		id := r["id"].(string)
		switch id {
		case "atespace", "sitesCertificate", "sitesListener", "sitesRoute":
		default:
			continue
		}
		text := strings.NewReplacer(
			"${schema.metadata.name}", "acme", "${projectNamespace.metadata.name}", "acme",
			"${sitesCertificate.metadata.name}", "sites-project-acme", "${sitesListener.metadata.name}", "sites-project-acme",
		).Replace(mustJSON(t, r["template"]))
		if strings.Contains(text, "${") {
			t.Fatalf("the child %s has an expression this test does not evaluate: %s", id, text)
		}
		var o map[string]any
		if err := json.Unmarshal([]byte(text), &o); err != nil {
			t.Fatal(err)
		}
		children[id] = asChild(o, "ProjectRoot", "console.holos.run", "acme")
	}
	if len(children) != 4 {
		t.Fatalf("the definition makes %d of the 4 objects of a project's static sites", len(children))
	}

	const refusal = "the children of a ProjectRoot are the Namespace of its name"
	write := func(o map[string]any) (int, string) { return s.call("POST", objectPath(o, false), o, &asKRO, true) }
	// to is the root's route, sent to the Service name.
	to := func(name string) map[string]any {
		o := copyObject(children["sitesRoute"])
		field(o, "spec", "rules").([]any)[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)["name"] = name
		return o
	}
	waitFor(t, "kro-child-guard to hold", func() bool {
		code, msg := write(to("elsewhere"))
		return code == 403 && strings.Contains(msg, refusal)
	})
	for id, o := range children {
		if code, msg := write(o); code != 201 {
			t.Errorf("KRO writes a root's %s: %d %s", id, code, msg)
		}
	}

	// holos-api serves no site, so nothing goes to it.
	if code, msg := write(to("holos-api-actors")); code != 403 || !strings.Contains(msg, refusal) {
		t.Errorf("KRO sends a root's sites to holos-api: %d %s", code, msg)
	}
	open := copyObject(children["sitesListener"])
	namespaces := field(open, "spec", "listeners").([]any)[0].(map[string]any)["allowedRoutes"].(map[string]any)["namespaces"].(map[string]any)
	namespaces["selector"].(map[string]any)["matchExpressions"].([]any)[0].(map[string]any)["values"] = []any{"holos-api"}
	if code, msg := write(open); code != 403 || !strings.Contains(msg, refusal) {
		t.Errorf("KRO writes a listener that admits another program's routes: %d %s", code, msg)
	}
}

// TestOwnSiteServerLister checks the key that tells how much room a site takes in
// the bucket of the saved apps: a user of its own, in a Secret of its own, whose
// policy lists that one bucket and reads no object, and which a cluster with no
// site server does not have.
func TestOwnSiteServerLister(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	dir := ownSiteServer(t)
	out := t.TempDir()
	if o, err := run(dir, "holos", "render", "component", "./components/rustfs",
		"-t", "clusterName="+exampleCluster, "-t", "holos_component_name=rustfs", "--write-to", out); err != nil {
		t.Fatalf("holos render component rustfs: %v:\n%s", err, o)
	}
	objects := decodeAll(t, out)
	findKind(t, objects, "ExternalSecret", "rustfs-substrate-list")
	script := registerScript(t, objects)
	for _, want := range []string{
		"allow_list substrate\n",
		`add_lister substrate "$SUBSTRATE_LIST_ACCESS_KEY" "$SUBSTRATE_LIST_SECRET_KEY"` + "\n",
		`drop_listers substrate "$SUBSTRATE_LIST_ACCESS_KEY"` + "\n",
		`"Action": ["s3:ListBucket"],` + "\n",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("the register script has no %q", want)
		}
	}
	file := filepath.Join(t.TempDir(), "register.sh")
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	if o, err := exec.Command("sh", "-n", file).CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v:\n%s", err, o)
	}

	committed := committedOn(t, exampleCluster, "rustfs")
	if strings.Contains(registerScript(t, committed), "lister") || findObject(committed, "ExternalSecret", "rustfs-substrate-list") != nil {
		t.Error("a cluster with no site server has the lister")
	}
}

// registerScript is the script of RustFS's register Job among objects.
func registerScript(t *testing.T, objects []map[string]any) string {
	t.Helper()
	data, _ := field(findKind(t, objects, "ConfigMap", "rustfs-register"), "data").(map[string]any)
	for name, v := range data {
		if strings.HasSuffix(name, ".sh") {
			return tstr(v)
		}
	}
	t.Fatal("the ConfigMap rustfs-register has no script")
	return ""
}
