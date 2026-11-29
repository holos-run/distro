package rendertest

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// variantsSite, variantsCluster and variantsClaim are a site, a cluster on it
// and a claim on that cluster, which TestClusterVariants adds to a copy of the
// module, as TestSiteData adds its own. The cluster is on the arms of its
// unions that the garage's clusters are not on: storage localPath, registry
// plain and ingress hostPort (#Cluster, clusters.cue), the arms a laptop
// cluster, Talos in Docker, has.
const (
	variantsSite    = "variants-test"
	variantsCluster = "variants-test-cluster"
	variantsClaim   = "variants-test-claim"
)

// variantsFields are the fields of the test's cluster, in the order it states
// them. It syncs upstream, as the garage's clusters do, which
// TestClusterSource replaces. It takes the four optional components Planboard needs, so a binding
// of Planboard would land on it but for its registry.
var variantsFields = []struct{ name, cue string }{
	{"source", `source: upstream`},
	{"components", `components: ["substrate", "substrate-shim", "kagent-crds", "kagent"]`},
	{"storage", `storage: localPath: {}`},
	{"registry", `registry: plain: {host: "localhost:5001", address: "192.0.2.5"}`},
	{"ingress", `ingress: hostPort: {}`},
	{"serviceAccountIssuer", `serviceAccountIssuer: "https://192.0.2.60:6443"`},
}

// variantsData is the test's site and its cluster, a file of package holos at
// the module's root. The site is TestSiteData's but for its name and its Ceph
// cluster, which it does not have. A field of the cluster named in with is
// stated as it is there, and left out where that is empty.
func variantsData(with map[string]string) string {
	var b strings.Builder
	b.WriteString("package holos\n\nsites: \"" + variantsSite + "\": {\n")
	for _, f := range siteFields {
		if f.name == "ceph" {
			continue
		}
		b.WriteString("\t" + f.cue + "\n")
	}
	b.WriteString("}\n\nclusters: \"" + variantsCluster + "\": {\n\tsite: sites.\"" + variantsSite + "\"\n")
	for _, f := range variantsFields {
		cue, ok := with[f.name]
		if !ok {
			cue = f.cue
		}
		if cue != "" {
			b.WriteString("\t" + cue + "\n")
		}
	}
	b.WriteString(`	apiServer: address: "192.0.2.60"
}
`)
	return b.String()
}

// variantsClaimData is a claim on the test's cluster.
const variantsClaimData = `package projects

projects: "` + variantsClaim + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + variantsCluster + `"
	owners: "tenant@example.org": _
}
`

// variantsBindingData binds Planboard, whose images are in Quay, to the claim.
const variantsBindingData = `package bindings

bindings: "` + variantsClaim + `-planboard": {
	project: "` + variantsClaim + `"
	productRefs: [{name: "planboard"}]
}
`

// variantsModule is a copy of the module with the test's site, cluster, pins
// and claim, and Planboard's binding where binding says so.
func variantsModule(t *testing.T, binding bool, with map[string]string) string {
	t.Helper()
	files := map[string]string{
		"variants-test.cue":                            variantsData(with),
		filepath.Join("pins", "variants-test.cue"):     clusterPins(t, variantsCluster),
		filepath.Join("projects", "variants-test.cue"): variantsClaimData,
		testPeopleFile:                                 testPerson("tenant@example.org"),
	}
	if binding {
		files[filepath.Join("bindings", "variants-test.cue")] = variantsBindingData
	}
	return module(t, files)
}

// TestClusterVariants checks the three unions every cluster states, storage,
// registry and ingress (#Cluster, clusters.cue): a cluster on localPath, plain
// and hostPort renders, whole, with none of what the other arms bring.
//
//   - It takes neither ceph-csi-rbd nor quay, which require ceph and quay
//     (#Registration.requires, registry.cue): neither is rendered nor has an
//     Application.
//   - local-path is the default StorageClass, and rustfs's volume is on it.
//   - Nothing couples to Quay: no realm user svc-quay-controller, no
//     quay.holos.run object, such as an Organization for the claim (the
//     platform controller's CRDs for them stay), no quay key in RustFS and
//     no quay host. Nor does anything name ceph-rbd or ceph-csi.
//   - cilium-resources renders no LB IPAM pool and no L2 announcement policy,
//     the ingress Gateway asks for no address, and istiod is told to make its
//     Service a NodePort on the pinned ports, 30443 for HTTPS and 30080 for
//     HTTP.
//   - The plain registry, on localhost as tidepool's is, is where atelet
//     rewrites a localhost reference to, its address and port, and the
//     claim's ConfigMap project names it, as the registry its images are
//     under.
//   - The render passes cmd/contract-check, as CI runs it over holos/deploy.
//
// It then checks what a cluster must state: one without a storage, a registry
// or an ingress, or with both arms of one, fails cue vet; one whose storage is
// ceph on a site with no Ceph fails cue vet and the render of ceph-csi-rbd with
// a sentence naming the cluster and the site; and a binding of Planboard, which
// requires a registry of quay, fails cue vet and the render of its component
// with a sentence naming the product and the cluster (productVariants,
// collections.cue). Its site's dns is rewrite, so a serviceAccountIssuer under
// the cluster's ingressDomain, which a pod would resolve to the ingress
// Gateway, fails cue vet with a sentence naming the cluster, the issuer and
// the site (issuerOutsideIngressDomain, clusters.cue). A plain registry on
// localhost with no address, which a node and a pod would look for on their
// own loopback, fails cue vet with a sentence naming the cluster and the
// registry (registryAddress), and so does one named by a loopback address or
// localhost with no port, which gets no rewrite for atelet
// (registryLoopback).
//
// It runs only with RENDERTEST_TOOLS=1, as TestSiteData does and for the same
// reason, and needs go on PATH too, for contract-check.
func TestClusterVariants(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue, holos, helm, kubectl and go on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)

	t.Run("renders localPath, plain and hostPort", func(t *testing.T) {
		dir := variantsModule(t, false, nil)
		for _, args := range [][]string{
			{"cue", "vet", "-c", "."},
			// As render.sh runs it, over every instance, the platform's
			// among them, with the garage's clusters beside the test's. The
			// platform instance is where an arm left standing beside the one
			// written shows, as an unresolved disjunction (#Cluster,
			// clusters.cue), which cue vet -c . does not see.
			vetEverything(t),
			{"holos", "render", "platform", "--selector", "cluster=" + variantsCluster},
		} {
			if out, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
			}
		}
		tree := filepath.Join(dir, "deploy", "clusters", variantsCluster)
		components := filepath.Join(tree, "components")

		for _, name := range []string{"ceph-csi-rbd", "quay"} {
			if _, err := os.Stat(filepath.Join(components, name)); !os.IsNotExist(err) {
				t.Errorf("components/%s: rendered (%v), want no such component", name, err)
			}
		}
		for _, name := range []string{"local-path", "rustfs", "cilium-resources", "ingress-gateway", "keycloak-realm", "project-" + variantsClaim} {
			if _, err := os.Stat(filepath.Join(components, name)); err != nil {
				t.Errorf("components/%s: %v", name, err)
			}
		}

		// No file of the tree carries what only the other arms bring.
		host := "quay." + variantsCluster + ".localhost"
		files := 0
		err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			files++
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, s := range []string{
				"kind: CiliumLoadBalancerIPPool", "kind: CiliumL2AnnouncementPolicy",
				"apiVersion: quay.holos.run/", "svc-quay-controller", "rustfs-quay", host,
				"ceph-rbd", "ceph-csi",
			} {
				if strings.Contains(string(data), s) {
					t.Errorf("%s: holds %q", strings.TrimPrefix(path, tree), s)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files == 0 {
			t.Fatalf("%s: the render wrote no file", tree)
		}

		for _, tc := range []struct {
			file string
			want []string
			not  []string
		}{
			{
				file: "components/local-path/storageclass-local-path.yaml",
				want: []string{`storageclass.kubernetes.io/is-default-class: "true"`},
			},
			{
				file: "components/rustfs/persistentvolumeclaim-rustfs-data.yaml",
				want: []string{"storageClassName: local-path"},
			},
			{
				file: "components/ingress-gateway/gateway-ingress.yaml",
				want: []string{"networking.istio.io/service-type: NodePort"},
				not:  []string{"addresses:"},
			},
			{
				file: "components/argocd-apps/application-local-path.yaml",
				want: []string{"name: local-path"},
			},
		} {
			data, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(tc.file)))
			if err != nil {
				t.Error(err)
				continue
			}
			for _, s := range tc.want {
				if !strings.Contains(string(data), s) {
					t.Errorf("%s: no %q", tc.file, s)
				}
			}
			for _, s := range tc.not {
				if strings.Contains(string(data), s) {
					t.Errorf("%s: has %q", tc.file, s)
				}
			}
		}
		// The node ports by listener port, from the service key istiod merges
		// into the gateway's Service: HTTPS's 443 on 30443 and HTTP's 80 on
		// 30080, and no other pair.
		{
			file := "components/ingress-gateway/configmap-ingress-gateway.yaml"
			data, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(file)))
			if err != nil {
				t.Fatal(err)
			}
			var configMap struct {
				Data map[string]string `yaml:"data"`
			}
			if err := yaml.Unmarshal(data, &configMap); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			var service struct {
				Spec struct {
					Ports []struct {
						Port     int `yaml:"port"`
						NodePort int `yaml:"nodePort"`
					} `yaml:"ports"`
				} `yaml:"spec"`
			}
			if err := yaml.Unmarshal([]byte(configMap.Data["service"]), &service); err != nil {
				t.Fatalf("%s: service: %v", file, err)
			}
			got := map[int]int{}
			for _, p := range service.Spec.Ports {
				got[p.Port] = p.NodePort
			}
			if want := map[int]int{443: 30443, 80: 30080}; !maps.Equal(got, want) {
				t.Errorf("%s: service node ports by port %v, want %v", file, got, want)
			}
		}

		// atelet rewrites the registry's localhost name to its address.
		{
			file := "components/substrate/daemonset-atelet.yaml"
			data, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(file)))
			if err != nil {
				t.Fatal(err)
			}
			if want := "- --localhost-registry-replacement=192.0.2.5:5001\n"; strings.Count(string(data), want) != 1 {
				t.Errorf("%s: want one %q:\n%s", file, want, data)
			}
		}
		{
			file := filepath.Join(dir, "deploy", "clusters", variantsCluster, "projects", variantsClaim, "configmap-project.yaml")
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var configMap struct {
				Data map[string]string `yaml:"data"`
			}
			if err := yaml.Unmarshal(data, &configMap); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			if got, want := configMap.Data["registry"], "localhost:5001"; got != want {
				t.Errorf("the claim's ConfigMap project: registry %q, want %q", got, want)
			}
		}

		for _, name := range []string{"ceph-csi-rbd", "quay"} {
			file := filepath.Join(components, "argocd-apps", "application-"+name+".yaml")
			if _, err := os.Stat(file); !os.IsNotExist(err) {
				t.Errorf("components/argocd-apps: an Application for %s (%v), want none", name, err)
			}
		}

		// ADR 0003's Service contract, as CI's Render job checks it over
		// holos/deploy, from the repository's root.
		repo, err := filepath.Abs(filepath.Join("..", ".."))
		if err != nil {
			t.Fatal(err)
		}
		if out, err := run(repo, "go", "run", "./cmd/contract-check", filepath.Join(dir, "deploy")); err != nil {
			t.Errorf("contract-check: %v:\n%s", err, out)
		}
	})

	const noCeph = `cluster ` + variantsCluster + ` provisions its volumes from Ceph, which its site ` + variantsSite + ` does not have: sites.` + variantsSite + ` states no ceph (clusters.cue)`
	const issuerUnderIngress = `cluster ` + variantsCluster + ` names its API endpoint https://api.` + variantsCluster + `.localhost:6443, under its ingressDomain ` + variantsCluster + `.localhost, where site ` + variantsSite + `'s dns rewrite answers with the ingress Gateway, not the control plane`
	const needsQuay = `product planboard, bound to claim ` + variantsClaim + `, requires registry quay, which cluster ` + variantsCluster + ` is not on: its registry is plain (clusters.cue)`
	for _, tc := range []struct {
		name    string
		with    map[string]string
		binding bool
		message string
		// args is a render that fails with the message too.
		args []string
	}{
		{name: "no storage", with: map[string]string{"storage": ""}, message: "storage: field is required but not present"},
		{name: "no registry", with: map[string]string{"registry": ""}, message: "registry: field is required but not present"},
		{name: "no ingress", with: map[string]string{"ingress": ""}, message: "ingress: field is required but not present"},
		{name: "both storage arms", with: map[string]string{"storage": `storage: {localPath: {}, ceph: {pool: "p", user: "u"}}`}, message: "storage: 2 errors in empty disjunction"},
		{name: "both registry arms", with: map[string]string{"registry": `registry: {quay: {}, plain: host: "registry.example.com"}`}, message: "registry: 2 errors in empty disjunction"},
		{name: "both ingress arms", with: map[string]string{"ingress": `ingress: {hostPort: {}, loadBalancer: {start: "192.0.2.40", stop: "192.0.2.43"}}`}, message: "ingress: 2 errors in empty disjunction"},
		{
			name:    "ceph on a site without it",
			with:    map[string]string{"storage": `storage: ceph: {pool: "p", user: "u"}`},
			message: noCeph,
			args: []string{"holos", "render", "component", "./components/ceph-csi-rbd",
				"-t", "clusterName=" + variantsCluster, "-t", "holos_component_name=ceph-csi-rbd"},
		},
		{
			name:    "issuer under ingressDomain on a rewrite site",
			with:    map[string]string{"serviceAccountIssuer": `serviceAccountIssuer: "https://api.` + variantsCluster + `.localhost:6443"`},
			message: issuerUnderIngress,
		},
		{
			name:    "issuer under ingressDomain in upper case with a trailing dot",
			with:    map[string]string{"serviceAccountIssuer": `serviceAccountIssuer: "https://API.` + strings.ToUpper(variantsCluster) + `.localhost.:6443"`},
			message: `cluster ` + variantsCluster + ` names its API endpoint https://API.` + strings.ToUpper(variantsCluster) + `.localhost.:6443, under its ingressDomain ` + variantsCluster + `.localhost`,
		},
		{
			name:    "plain registry on localhost with no address",
			with:    map[string]string{"registry": `registry: plain: host: "localhost:5001"`},
			message: `cluster ` + variantsCluster + ` names its plain registry localhost:5001, which is a node's and a pod's own loopback: set registry.plain.address to the registry's address in the cluster's network (clusters.cue)`,
		},
		{
			name:    "plain registry on a loopback address",
			with:    map[string]string{"registry": `registry: plain: {host: "127.0.0.1:5001", address: "192.0.2.5"}`},
			message: `cluster ` + variantsCluster + ` names its plain registry 127.0.0.1:5001 by a loopback address: name it localhost:<port>, which the platform rewrites for atelet (clusters.cue)`,
		},
		{
			name:    "plain registry on localhost with no port",
			with:    map[string]string{"registry": `registry: plain: {host: "localhost", address: "192.0.2.5"}`},
			message: `cluster ` + variantsCluster + ` names its plain registry localhost with no port: name it localhost:<port>, the port it is published on (clusters.cue)`,
		},
		{
			name:    "planboard on plain",
			binding: true,
			message: needsQuay,
			args: []string{"holos", "render", "component", "./components/product-planboard",
				"-t", "project=" + variantsClaim, "-t", "product=planboard", "-t", "clusterName=" + variantsCluster},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := variantsModule(t, tc.binding, tc.with)
			commands := [][]string{{"cue", "vet", "-c", "."}}
			if tc.args != nil {
				commands = append(commands, append(tc.args, "--write-to", t.TempDir()))
			}
			for _, args := range commands {
				out, err := run(dir, args...)
				command := strings.Join(args[:min(len(args), 4)], " ")
				switch {
				case err == nil:
					t.Errorf("%s: passed, want it to fail with %q", command, tc.message)
				case !strings.Contains(out, tc.message):
					t.Errorf("%s: failed without %q:\n%s", command, tc.message, out)
				}
			}
		})
	}
}

// vetEverything is cue vet over every instance of the module, as render.sh's
// cue vet ./... is, to run in a copy of it (module). The copy's directories are
// links, which ./... does not follow, so the instances are named one by one:
// each directory of the module with a CUE file git tracks, but cue.mod.
func vetEverything(t *testing.T) []string {
	t.Helper()
	out, err := run("..", "git", "ls-files", "--", "*.cue")
	if err != nil {
		t.Fatalf("git ls-files: %v:\n%s", err, out)
	}
	seen := map[string]bool{}
	args := []string{"cue", "vet"}
	for _, file := range strings.Fields(out) {
		d := filepath.Dir(file)
		if d == "cue.mod" || strings.HasPrefix(d, "cue.mod/") || seen[d] {
			continue
		}
		seen[d] = true
		args = append(args, "./"+d)
	}
	if len(args) < 3 {
		t.Fatal("git ls-files: no CUE file in holos/")
	}
	return args
}
