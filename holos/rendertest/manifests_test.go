package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// projectKinds are the kinds every claim's AppProject allows, group/kind, and
// nothing else (#ProjectKinds, manifests.cue). A change to the list changes
// this too, on purpose: each kind added is a kind every claim's owner may
// sync.
var projectKinds = []string{
	"apps/Deployment",
	"apps/StatefulSet",
	"batch/Job",
	"batch/CronJob",
	"/Service",
	"/ConfigMap",
	"/ServiceAccount",
	"/PersistentVolumeClaim",
	"autoscaling/HorizontalPodAutoscaler",
	"networking.k8s.io/NetworkPolicy",
	"security.istio.io/AuthorizationPolicy",
	"security.istio.io/RequestAuthentication",
}

// TestClaimAppProjectKinds checks the committed tree's AppProject of every
// claim on every cluster: its namespaceResourceWhitelist is projectKinds, with
// no blacklist and no cluster-scoped kind, bound or not, opted in to the
// Machines API or not. So no claim may sync a Secret, a Gateway API or Istio
// networking kind, a Role, or machines-api's Release and Machine.
func TestClaimAppProjectKinds(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "project-*", "appproject-*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no claim's AppProject in the committed tree")
	}
	for _, path := range paths {
		for _, o := range readRenderedObjects(t, filepath.Dir(path)) {
			if o.Kind != "AppProject" {
				continue
			}
			var got []string
			for _, k := range o.Spec.NamespaceResourceWhitelist {
				got = append(got, k.Group+"/"+k.Kind)
			}
			if !slices.Equal(got, projectKinds) {
				t.Errorf("%s: namespaceResourceWhitelist is %v, want %v", path, got, projectKinds)
			}
			if len(o.Spec.NamespaceResourceBlacklist) > 0 || len(o.Spec.ClusterResourceWhitelist) > 0 {
				t.Errorf("%s: has a namespaceResourceBlacklist %v or a clusterResourceWhitelist %v, want neither",
					path, o.Spec.NamespaceResourceBlacklist, o.Spec.ClusterResourceWhitelist)
			}
		}
	}
}

// sampleClaim is the sample claim on tidepool with its own manifests
// (projects/sample.cue and projects/sample/).
const sampleClaim = "sample"

// TestSampleClaimManifests checks that the committed render of tidepool puts
// the sample claim's own manifests, a Deployment and a Service, in the claim's
// directory, in its namespace, beside its ConfigMap project, and that the
// claim's Application, in the claim's AppProject, syncs that directory. The
// Deployment's image is pulled by digest, as the plain registry needs.
func TestSampleClaimManifests(t *testing.T) {
	dir := filepath.Join("..", "deploy", "clusters", "tidepool", "projects", sampleClaim)
	got := map[string]bool{}
	for _, o := range readRenderedObjects(t, dir) {
		got[o.Kind+"/"+o.Metadata.Name] = true
		if o.Metadata.Namespace != sampleClaim {
			t.Errorf("%s %s is in namespace %q, want %s", o.Kind, o.Metadata.Name, o.Metadata.Namespace, sampleClaim)
		}
		if o.Kind == "Deployment" {
			for _, c := range o.Spec.Template.Spec.Containers {
				if !strings.Contains(c.Image, "@sha256:") {
					t.Errorf("Deployment %s runs %s, want an image by digest", o.Metadata.Name, c.Image)
				}
			}
		}
	}
	for _, want := range []string{"ConfigMap/project", "Deployment/sample", "Service/sample"} {
		if !got[want] {
			t.Errorf("%s holds no %s", dir, want)
		}
	}

	var synced bool
	for _, o := range readRenderedObjects(t, filepath.Join("..", "deploy", "clusters", "tidepool", "components", "project-"+sampleClaim)) {
		if o.Kind == "Application" && o.Metadata.Name == sampleClaim {
			synced = o.Spec.Project == sampleClaim && o.Spec.Source.Path == "holos/deploy/clusters/tidepool/projects/"+sampleClaim
			if !synced {
				t.Errorf("Application %s is in project %q and syncs %q", sampleClaim, o.Spec.Project, o.Spec.Source.Path)
			}
		}
	}
	if !synced {
		t.Errorf("no Application %s syncs the sample's directory", sampleClaim)
	}
}

// manifestsClaim is the claim TestClaimManifests adds, on tidepool, to a copy
// of the module, never to the tree, with the files of a case in its directory.
const manifestsClaim = "manifests-test"

const manifestsClaimData = `package projects

projects: "` + manifestsClaim + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
	owners: "manifests-owner@example.org": _
}
`

const (
	manifestsDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
spec:
  selector:
    matchLabels: {app: web}
  template:
    metadata:
      labels: {app: web}
    spec:
      containers:
        - name: app
          image: localhost:5001/manifests-test/web@sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44
          ports: [{name: http, containerPort: 8080}]
`
	manifestsService = `apiVersion: v1
kind: Service
metadata:
  name: web
  namespace: manifests-test
spec:
  selector: {app: web}
  ports: [{name: http, port: 80, targetPort: http}]
`
	manifestsSecret = `apiVersion: v1
kind: Secret
metadata:
  name: token
stringData: {token: hunter2}
`
	manifestsGateway = `apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: mine
spec:
  gatewayClassName: istio
  listeners: [{name: http, port: 80, protocol: HTTP}]
`
	manifestsClusterRole = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: mine
rules: []
`
	manifestsElsewhere = `apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
  namespace: kube-system
data: {a: b}
`
	manifestsPlatformName = `apiVersion: v1
kind: ServiceAccount
metadata:
  name: ate-client
`
)

// TestClaimManifests checks a claim's own manifests (claimManifests and
// projectManifests, manifests.cue, and components/project): a directory
// holding a Deployment and a Service renders both into the claim's directory,
// in its namespace, beside its ConfigMap project, while one holding a Secret,
// a Gateway, a cluster-scoped kind, or a kind in another namespace fails cue
// vet and holos's render of the claim's component, each with the file's path
// in the message. So does an object of a name the platform renders into the
// namespace, which only the render reports, whether the claim's component or
// a bound product's renders it, and a directory with no claim, which cue vet
// reports.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimManifests(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	claimDir := filepath.Join("projects", manifestsClaim)
	for _, tc := range []struct {
		name    string
		files   map[string]string
		vet     string // in cue vet's output, or "" where it passes
		render  string // in the render's output, or "" where it renders
		renders []string
	}{
		{
			name:    "deployment and service",
			files:   map[string]string{"deployment.yaml": manifestsDeployment, "service.yaml": manifestsService},
			renders: []string{"configmap-project.yaml", "deployment-web.yaml", "service-web.yaml"},
		},
		{
			name:   "secret",
			files:  map[string]string{"deployment.yaml": manifestsDeployment, "secret.yaml": manifestsSecret},
			vet:    "projects/manifests-test/secret.yaml: Secret (v1) is not a kind a claim may sync",
			render: "projects/manifests-test/secret.yaml: Secret (v1) is not a kind a claim may sync",
		},
		{
			name:   "gateway",
			files:  map[string]string{"gateway.yaml": manifestsGateway},
			vet:    "projects/manifests-test/gateway.yaml: Gateway (gateway.networking.k8s.io/v1) is not a kind a claim may sync",
			render: "projects/manifests-test/gateway.yaml: Gateway (gateway.networking.k8s.io/v1) is not a kind a claim may sync",
		},
		{
			name:   "cluster-scoped",
			files:  map[string]string{"clusterrole.yaml": manifestsClusterRole},
			vet:    "projects/manifests-test/clusterrole.yaml: ClusterRole (rbac.authorization.k8s.io/v1) is not a kind a claim may sync, since it is cluster-scoped",
			render: "projects/manifests-test/clusterrole.yaml: ClusterRole (rbac.authorization.k8s.io/v1) is not a kind a claim may sync, since it is cluster-scoped",
		},
		{
			name:   "another namespace",
			files:  map[string]string{"settings.yaml": manifestsElsewhere},
			vet:    "projects/manifests-test/settings.yaml: ConfigMap settings names the namespace kube-system",
			render: "projects/manifests-test/settings.yaml: ConfigMap settings names the namespace kube-system",
		},
		{
			name:   "platform's name",
			files:  map[string]string{"account.yaml": manifestsPlatformName},
			render: "projects/manifests-test/account.yaml: ServiceAccount ate-client is the platform's",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				filepath.Join("projects", manifestsClaim+".cue"): manifestsClaimData,
				testPeopleFile: testPerson("manifests-owner@example.org"),
			}
			for name, data := range tc.files {
				files[filepath.Join(claimDir, name)] = data
			}
			dir := module(t, files)

			out, err := run(dir, "cue", "vet", ".")
			switch {
			case tc.vet == "" && err != nil:
				t.Errorf("cue vet: %v:\n%s", err, out)
			case tc.vet != "" && err == nil:
				t.Errorf("cue vet passed, want it refused with %q", tc.vet)
			case tc.vet != "" && !strings.Contains(out, tc.vet):
				t.Errorf("cue vet failed without %q:\n%s", tc.vet, out)
			}

			out, err = run(dir, "holos", "render", "component", "./components/project",
				"-t", "project="+manifestsClaim, "-t", "clusterName=tidepool", "--write-to", "out")
			switch {
			case tc.render == "" && err != nil:
				t.Fatalf("render: %v:\n%s", err, out)
			case tc.render != "" && err == nil:
				t.Fatalf("render passed, want it refused with %q", tc.render)
			case tc.render != "" && !strings.Contains(out, tc.render):
				t.Fatalf("render failed without %q:\n%s", tc.render, out)
			case tc.render != "":
				return
			}
			rendered := filepath.Join(dir, "out", "clusters", "tidepool", "projects", manifestsClaim)
			entries, err := os.ReadDir(rendered)
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if !slices.Equal(names, tc.renders) {
				t.Errorf("%s holds %v, want %v", rendered, names, tc.renders)
			}
			for _, o := range readRenderedObjects(t, rendered) {
				if o.Metadata.Namespace != manifestsClaim {
					t.Errorf("%s %s is in namespace %q, want %s", o.Kind, o.Metadata.Name, o.Metadata.Namespace, manifestsClaim)
				}
			}
		})
	}

	// A bound product's render fails on an object of a claim's own manifests
	// that has the kind and name of one the product renders in the claim's
	// namespace, in either bucket: Planboard's AuthorizationPolicy planboard,
	// in its project bucket, and its ServiceAccount planboard-oauth2-proxy, in
	// its platform bucket. The claim and binding are TestClaimSandboxClass's,
	// on marina.
	for _, tc := range []struct{ kind, name, apiVersion string }{
		{"AuthorizationPolicy", "planboard", "security.istio.io/v1"},
		{"ServiceAccount", "planboard-oauth2-proxy", "v1"},
	} {
		object := "apiVersion: " + tc.apiVersion + "\nkind: " + tc.kind + "\nmetadata:\n  name: " + tc.name + "\n"
		dir := module(t, map[string]string{
			filepath.Join("projects", claimFile):                        claim("marina", ""),
			filepath.Join("projects", "sandbox-class-test", "own.yaml"): object,
			filepath.Join("bindings", bindingFile):                      binding,
			testPeopleFile:                                              testPerson("sandbox-owner@bank.internal"),
		})
		out, err := run(dir, "holos", "render", "component", "./components/product-planboard",
			"-t", "project=sandbox-class-test", "-t", "product=planboard", "-t", "clusterName=marina", "--write-to", "out")
		want := "projects/sandbox-class-test/own.yaml: " + tc.kind + " " + tc.name + " is the claim's own, and product planboard renders one of the same name"
		if err == nil || !strings.Contains(out, want) {
			t.Errorf("product-planboard with the claim's own %s %s: %v, want it refused with %q:\n%s", tc.kind, tc.name, err, want, out)
		}
	}

	// A directory whose name is no claim's fails cue vet, naming it.
	dir := module(t, map[string]string{filepath.Join("projects", "no-such-claim", "service.yaml"): manifestsService})
	out, err := run(dir, "cue", "vet", ".")
	want := "projects/no-such-claim/ holds manifests, but there is no claim no-such-claim"
	if err == nil || !strings.Contains(out, want) {
		t.Errorf("cue vet of a directory with no claim: %v, want it refused with %q:\n%s", err, want, out)
	}
}
