package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// projectKinds are the kinds every claim's AppProject allows, group/kind: the
// kinds a claim's own manifests may hold (#ProjectKinds, manifests.cue), then
// ReplicaSet and Pod, so Argo CD shows a workload's pods
// (#ProjectVisibleKinds). A change to either changes this too, on purpose:
// each kind added is a kind a claim's owner may sync.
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
	"console.holos.run/HolosAgent",
	"capabilities.holos.run/TemporalNamespace",
	"apps/ReplicaSet",
	"/Pod",
}

// TestClaimAppProjectKinds checks the committed tree's AppProject of every
// claim on every cluster: its namespaceResourceWhitelist is projectKinds, with
// no blacklist and no cluster-scoped kind. So no claim may sync a Secret, a
// Gateway API kind, one of Istio's but AuthorizationPolicy, or a Role.
func TestClaimAppProjectKinds(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "project-*", "appproject-*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no claim's AppProject in the committed tree")
	}
	for _, path := range paths {
		want := projectKinds
		// The capabilities telemetry, postgres, temporal, agents, model-access and access-rules have the rules of
		// these kinds, and marina alone offers them.
		if strings.Contains(path, "/marina/") {
			i := slices.Index(want, "apps/ReplicaSet")
			want = slices.Insert(slices.Clone(want), i,
				"monitoring.coreos.com/ServiceMonitor", "monitoring.coreos.com/PodMonitor", "monitoring.coreos.com/PrometheusRule",
				"postgresql.cnpg.io/Cluster", "postgresql.cnpg.io/DatabaseRole", "temporal.io/WorkerDeployment",
				"api.kagent.dev/Agent", "api.kagent.dev/AgentTemplate", "api.kagent.dev/Harness", "api.kagent.dev/ModelConfig",
				"security.istio.io/AuthorizationPolicy")
		}
		for _, o := range readRenderedObjects(t, filepath.Dir(path)) {
			if o.Kind != "AppProject" {
				continue
			}
			var got []string
			for _, k := range o.Spec.NamespaceResourceWhitelist {
				got = append(got, k.Group+"/"+k.Kind)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: namespaceResourceWhitelist is %v, want %v", path, got, want)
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

// doc is a manifest of kind, apiVersion and name, with the YAML of more, which
// may be empty, after its metadata.
func doc(apiVersion, kind, name, more string) string {
	return "apiVersion: " + apiVersion + "\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n" + more
}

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
	// manifestsProxy is a Deployment whose pods carry oauth2-proxy's labels,
	// which TestClaimRoute relabels as the sign-in proxy's.
	manifestsProxy = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: proxy
spec:
  selector:
    matchLabels: {app.kubernetes.io/instance: signin, app.kubernetes.io/name: oauth2-proxy}
  template:
    metadata:
      labels: {app.kubernetes.io/instance: signin, app.kubernetes.io/name: oauth2-proxy}
    spec:
      containers: [{name: app, image: x}]
`
)

// TestClaimManifests checks a claim's own manifests (claimManifests,
// projectManifests and #ManifestImpersonation, manifests.cue, and
// components/project): what renders into the claim's directory, in its
// namespace, beside its ConfigMap project, and each thing refused, which fails
// cue vet and holos's render of the claim's component alike, with the file's
// path in the message, but for an object that would pass for one of the
// platform's, which only the render reports. cue vet refuses a directory with no claim.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimManifests(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	const prefix = "projects/manifests-test/"
	for _, tc := range []struct {
		name       string
		files      map[string]string
		want       string // in cue vet's output and the render's, or "" where both pass
		renderOnly bool   // only the render refuses it
		renders    []string
	}{
		{
			name:    "deployment and service",
			files:   map[string]string{"deployment.yaml": manifestsDeployment, "service.yaml": manifestsService},
			renders: []string{"configmap-project.yaml", "deployment-web.yaml", "service-web.yaml"},
		},
		{
			name: "several documents, an empty one and .yml",
			files: map[string]string{
				"all.yaml":   manifestsDeployment + "---\n" + manifestsService + "---\n",
				"config.yml": doc("v1", "ConfigMap", "settings", "data: {a: b}\n"),
			},
			renders: []string{"configmap-project.yaml", "configmap-settings.yaml", "deployment-web.yaml", "service-web.yaml"},
		},
		{
			name:  "secret",
			files: map[string]string{"deployment.yaml": manifestsDeployment, "secret.yaml": doc("v1", "Secret", "token", "stringData: {token: hunter2}\n")},
			want:  prefix + "secret.yaml: Secret (v1) is not a kind a claim may sync",
		},
		{
			name:  "gateway",
			files: map[string]string{"gateway.yaml": doc("gateway.networking.k8s.io/v1", "Gateway", "mine", "")},
			want:  prefix + "gateway.yaml: Gateway (gateway.networking.k8s.io/v1) is not a kind a claim may sync",
		},
		{
			name:  "cluster-scoped",
			files: map[string]string{"clusterrole.yaml": doc("rbac.authorization.k8s.io/v1", "ClusterRole", "mine", "rules: []\n")},
			want:  prefix + "clusterrole.yaml: ClusterRole (rbac.authorization.k8s.io/v1) is not a kind a claim may sync, since it is cluster-scoped",
		},
		{
			name:  "istio policy",
			files: map[string]string{"policy.yaml": doc("security.istio.io/v1", "AuthorizationPolicy", "allow", "spec: {action: ALLOW, rules: [{}]}\n")},
			want:  prefix + "policy.yaml: AuthorizationPolicy (security.istio.io/v1) is not a kind a claim may sync, since an owner's AuthorizationPolicy could open",
		},
		{
			name:  "request authentication",
			files: map[string]string{"jwt.yaml": doc("security.istio.io/v1", "RequestAuthentication", "jwt", "spec: {jwtRules: [{issuer: x, jwksUri: 'http://169.254.169.254/'}]}\n")},
			want:  prefix + "jwt.yaml: RequestAuthentication (security.istio.io/v1) is not a kind a claim may sync",
		},
		{
			name:  "replicaset",
			files: map[string]string{"rs.yaml": doc("apps/v1", "ReplicaSet", "rs", "")},
			want:  prefix + "rs.yaml: ReplicaSet (apps/v1) is not a kind a claim may sync, since the claim's Deployments make them",
		},
		{
			name:    "holos agent",
			files:   map[string]string{"agent.yaml": doc("console.holos.run/v1alpha1", "HolosAgent", "holos-agent", "spec: {deliveryMode: OverTheAir}\n")},
			renders: []string{"configmap-project.yaml", "holosagent-holos-agent.yaml"},
		},
		{
			name:  "holos agent, another group",
			files: map[string]string{"agent.yaml": doc("example.com/v1", "HolosAgent", "holos-agent", "")},
			want:  prefix + "agent.yaml: HolosAgent (example.com/v1) is not a kind a claim may sync",
		},
		{
			name:  "same kind, another group",
			files: map[string]string{"knative.yaml": doc("serving.knative.dev/v1", "Service", "web", "")},
			want:  prefix + "knative.yaml: Service (serving.knative.dev/v1) is not a kind a claim may sync",
		},
		{
			name:  "another namespace",
			files: map[string]string{"settings.yaml": doc("v1", "ConfigMap", "settings", "  namespace: kube-system\n")},
			want:  prefix + `settings.yaml: ConfigMap settings names the namespace \"kube-system\"`,
		},
		{
			name:  "empty namespace",
			files: map[string]string{"settings.yaml": doc("v1", "ConfigMap", "settings", "  namespace: \"\"\n")},
			want:  prefix + `settings.yaml: ConfigMap settings names the namespace \"\"`,
		},
		{
			name:  "duplicate",
			files: map[string]string{"a.yaml": manifestsService, "b.yaml": manifestsService},
			want:  prefix + "b.yaml: Service web is also in " + prefix + "a.yaml",
		},
		{
			name:  "nameless",
			files: map[string]string{"all.yaml": manifestsService + "---\napiVersion: v1\nkind: ConfigMap\nmetadata: {generateName: x-}\n"},
			want:  prefix + "all.yaml, document 2: ConfigMap has no metadata.name",
		},
		{
			name:  "not an object",
			files: map[string]string{"list.yaml": "- a\n- b\n"},
			want:  prefix + "list.yaml is not a Kubernetes object",
		},
		{
			name:  "configmap project",
			files: map[string]string{"project.yaml": doc("v1", "ConfigMap", "project", "")},
			want:  prefix + "project.yaml: ConfigMap project is not the claim's to make, since it is the platform's",
		},
		{
			name:  "kube-root-ca.crt",
			files: map[string]string{"ca.yaml": doc("v1", "ConfigMap", "kube-root-ca.crt", "")},
			want:  prefix + "ca.yaml: ConfigMap kube-root-ca.crt is not the claim's to make",
		},
		{
			name:  "private root bundle",
			files: map[string]string{"ca.yaml": doc("v1", "ConfigMap", "private-ca", "")},
			want:  prefix + "ca.yaml: ConfigMap private-ca is not the claim's to make, since trust-manager",
		},
		{
			name:  "default serviceaccount",
			files: map[string]string{"sa.yaml": doc("v1", "ServiceAccount", "default", "")},
			want:  prefix + "sa.yaml: ServiceAccount default is not the claim's to make",
		},
		{
			name:  "load balancer",
			files: map[string]string{"lb.yaml": doc("v1", "Service", "lb", "spec: {type: LoadBalancer, ports: [{port: 80}]}\n")},
			want:  prefix + "lb.yaml: Service lb is of type LoadBalancer",
		},
		{
			name:  "external ips",
			files: map[string]string{"lb.yaml": doc("v1", "Service", "lb", "spec: {externalIPs: [192.0.2.1], ports: [{port: 80}]}\n")},
			want:  prefix + "lb.yaml: Service lb sets externalIPs",
		},
		{
			name:  "external name",
			files: map[string]string{"lb.yaml": doc("v1", "Service", "lb", "spec: {type: ExternalName, externalName: example.com}\n")},
			want:  prefix + "lb.yaml: Service lb sets externalName",
		},
		{
			name:  "node port",
			files: map[string]string{"lb.yaml": doc("v1", "Service", "lb", "spec: {ports: [{port: 80, nodePort: 30080}]}\n")},
			want:  prefix + "lb.yaml: Service lb sets a nodePort",
		},
		{
			name:    "stays in ambient",
			files:   map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "labels: {app: web}", "labels: {app: web, istio.io/dataplane-mode: ambient}", 1), "service.yaml": manifestsService},
			renders: []string{"configmap-project.yaml", "deployment-web.yaml", "service-web.yaml"},
		},
		{
			name:  "leaves ambient",
			files: map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "labels: {app: web}", "labels: {app: web, istio.io/dataplane-mode: none}", 1)},
			want:  prefix + "deployment.yaml: Deployment web's pods carry the label istio.io/dataplane-mode, which takes them out of the ambient mesh",
		},
		{
			name:  "bypasses inbound capture",
			files: map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "      labels: {app: web}\n    spec:", "      labels: {app: web}\n      annotations: {ambient.istio.io/bypass-inbound-capture: \"true\"}\n    spec:", 1)},
			want:  prefix + "deployment.yaml: Deployment web's pods carry the annotation ambient.istio.io/bypass-inbound-capture, which has ztunnel leave their inbound traffic alone",
		},
		{
			name:  "says it has a sidecar",
			files: map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "      labels: {app: web}\n    spec:", "      labels: {app: web}\n      annotations: {sidecar.istio.io/status: \"{}\"}\n    spec:", 1)},
			want:  prefix + "deployment.yaml: Deployment web's pods carry the annotation sidecar.istio.io/status, which says that they have a sidecar",
		},
		{
			name:  "takes what comes in for what goes out",
			files: map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "      labels: {app: web}\n    spec:", "      labels: {app: web}\n      annotations: {istio.io/reroute-virtual-interfaces: eth0}\n    spec:", 1)},
			want:  prefix + "deployment.yaml: Deployment web's pods carry the annotation istio.io/reroute-virtual-interfaces",
		},
		{
			name:    "asks for no sidecar",
			files:   map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "labels: {app: web}", "labels: {app: web, sidecar.istio.io/inject: \"false\"}", 1), "service.yaml": manifestsService},
			renders: []string{"configmap-project.yaml", "deployment-web.yaml", "service-web.yaml"},
		},
		{
			name:  "sidecar by label",
			files: map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "labels: {app: web}", "labels: {app: web, sidecar.istio.io/inject: \"true\"}", 1)},
			want:  prefix + "deployment.yaml: Deployment web's pods carry the label sidecar.istio.io/inject",
		},
		{
			name: "sidecar by revision, in a cronjob",
			files: map[string]string{"job.yaml": doc("batch/v1", "CronJob", "nightly",
				"spec:\n  schedule: '0 0 * * *'\n  jobTemplate:\n    spec:\n      template:\n        metadata:\n          labels: {istio.io/rev: canary}\n        spec:\n          restartPolicy: Never\n          containers: [{name: a, image: x}]\n")},
			want: prefix + "job.yaml: CronJob nightly's pods carry the label istio.io/rev",
		},
		{
			name:       "account of a tool server's proxy",
			files:      map[string]string{"deployment.yaml": strings.Replace(manifestsDeployment, "      containers:", "      serviceAccountName: acme-proxy-runner\n      containers:", 1)},
			want:       prefix + "deployment.yaml: Deployment web runs as the ServiceAccount acme-proxy-runner, and one whose name ends in -proxy-runner is for the proxy of a tool server",
			renderOnly: true,
		},
		{
			name:  "not yaml",
			files: map[string]string{"bad.yaml": "a: [\n"},
			want:  prefix + "bad.yaml is not YAML",
		},
		{
			name:  "json",
			files: map[string]string{"web.json": `{"apiVersion": "v1"}`},
			want:  prefix + "web.json is not a manifest",
		},
		{
			name:  "upper-case extension",
			files: map[string]string{"web.YAML": manifestsService},
			want:  prefix + "web.YAML is not a manifest",
		},
		{
			name:  "dotfile",
			files: map[string]string{".web.yaml": manifestsService},
			want:  prefix + ".web.yaml is not a manifest",
		},
		{
			name:  "nested",
			files: map[string]string{filepath.Join("sub", "deeper", "web.yaml"): manifestsService},
			want:  prefix + "sub/deeper/web.yaml is in a directory below its claim's",
		},
		{
			name:       "platform's name",
			files:      map[string]string{"account.yaml": doc("v1", "ServiceAccount", "ate-client", "")},
			want:       prefix + "account.yaml: ServiceAccount ate-client is the platform's",
			renderOnly: true,
		},
		{
			name: "platform's account",
			files: map[string]string{"job.yaml": doc("batch/v1", "CronJob", "nightly",
				"spec:\n  schedule: '0 0 * * *'\n  jobTemplate:\n    spec:\n      template:\n        spec:\n          serviceAccountName: ate-client\n          restartPolicy: Never\n          containers: [{name: a, image: x}]\n")},
			want:       prefix + "job.yaml: CronJob nightly runs as the ServiceAccount ate-client, which is project-manifests-test's",
			renderOnly: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				filepath.Join("projects", manifestsClaim+".cue"): manifestsClaimData,
				testPeopleFile: testPerson("manifests-owner@example.org"),
			}
			for name, data := range tc.files {
				files[filepath.Join("projects", manifestsClaim, name)] = data
			}
			dir := module(t, files)

			out, err := run(dir, "cue", "vet", ".")
			switch {
			case (tc.want == "" || tc.renderOnly) && err != nil:
				t.Errorf("cue vet: %v:\n%s", err, out)
			case tc.want != "" && !tc.renderOnly && err == nil:
				t.Errorf("cue vet passed, want it refused with %q", tc.want)
			case tc.want != "" && !tc.renderOnly && !strings.Contains(out, tc.want):
				t.Errorf("cue vet failed without %q:\n%s", tc.want, out)
			}

			out, err = run(dir, "holos", "render", "component", "./components/project",
				"-t", "project="+manifestsClaim, "-t", "clusterName=tidepool", "--write-to", "out")
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("render: %v:\n%s", err, out)
			case tc.want != "" && err == nil:
				t.Fatalf("render passed, want it refused with %q", tc.want)
			case tc.want != "" && !strings.Contains(out, tc.want):
				t.Fatalf("render failed without %q:\n%s", tc.want, out)
			case tc.want != "":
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

	// A directory whose name is no claim's fails cue vet, and every claim's
	// render, naming it.
	dir := module(t, map[string]string{filepath.Join("projects", "no-such-claim", "service.yaml"): manifestsService})
	want := "projects/no-such-claim/ is no claim's directory: there is no claim no-such-claim"
	out, err := run(dir, "cue", "vet", ".")
	if err == nil || !strings.Contains(out, want) {
		t.Errorf("cue vet of a directory with no claim: %v, want it refused with %q:\n%s", err, want, out)
	}
	out, err = run(dir, "holos", "render", "component", "./components/project",
		"-t", "project=sample", "-t", "clusterName=tidepool", "--write-to", "out")
	if err == nil || !strings.Contains(out, want) {
		t.Errorf("render of project-sample beside a directory with no claim: %v, want it refused with %q:\n%s", err, want, out)
	}
}
