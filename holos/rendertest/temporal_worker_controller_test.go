package rendertest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The worker controller's names (components/temporal-worker-controller.cue):
// its component, its namespace, the Certificate its webhook configurations
// take their caBundle from, and the API group of its kinds.
const (
	twcComponent   = "temporal-worker-controller"
	twcNamespace   = "temporal-worker-controller"
	twcCertificate = "temporal-worker-controller-serving-cert"
	twcGroup       = "temporal.io"
)

// twcTenantKinds are the kinds a claim's owners and editors write, and
// twcPlatformKinds the kinds that say where a worker dials and with which
// credentials, which no claim's people may write.
var (
	twcTenantKinds   = []string{"workerdeployments", "workerresourcetemplates"}
	twcPlatformKinds = []string{"connections", "clusterconnections", "temporalconnections"}
	twcReadVerbs     = []string{"get", "list", "watch"}
)

// aggregateTargets are the default roles a ClusterRole's labels aggregate it
// into, of admin, edit and view.
func aggregateTargets(o temporalObject) []string {
	var to []string
	for _, r := range []string{"admin", "edit", "view"} {
		if tstr(tdig(o.obj, "metadata", "labels", "rbac.authorization.k8s.io/aggregate-to-"+r)) == "true" {
			to = append(to, r)
		}
	}
	return to
}

// grants are the verbs a ClusterRole's rules give on resource of group.
func grants(o temporalObject, group, resource string) []string {
	var verbs []string
	rules, _ := tdig(o.obj, "rules").([]any)
	for _, r := range rules {
		groups := strs(tdig(r, "apiGroups"))
		resources := strs(tdig(r, "resources"))
		if !(slices.Contains(groups, group) || slices.Contains(groups, "*")) ||
			!(slices.Contains(resources, resource) || slices.Contains(resources, "*")) {
			continue
		}
		verbs = append(verbs, strs(tdig(r, "verbs"))...)
	}
	return verbs
}

// checkWorkerControllerRoles checks the controller component's aggregated
// roles: together, admin and edit get every write verb on the tenant kinds,
// view gets read on them and on Connection, and no role that aggregates into
// any of the three gives a verb beyond read on a platform kind.
func checkWorkerControllerRoles(t *testing.T, cluster string, objects []temporalObject) {
	t.Helper()
	have := map[string]map[string][]string{} // target, resource, verbs
	for _, o := range objects {
		if o.kind() != "ClusterRole" {
			continue
		}
		targets := aggregateTargets(o)
		for _, res := range twcPlatformKinds {
			for _, v := range grants(o, twcGroup, res) {
				if len(targets) > 0 && !slices.Contains(twcReadVerbs, v) {
					t.Errorf("%s: ClusterRole %s aggregates into %v and gives %s on %s, which no claim's people may write", cluster, o.name(), targets, v, res)
				}
			}
		}
		for _, to := range targets {
			if have[to] == nil {
				have[to] = map[string][]string{}
			}
			for _, res := range append(slices.Clone(twcTenantKinds), twcPlatformKinds...) {
				have[to][res] = append(have[to][res], grants(o, twcGroup, res)...)
			}
		}
	}
	write := []string{"create", "delete", "get", "list", "patch", "update", "watch"}
	for _, to := range []string{"admin", "edit"} {
		for _, res := range twcTenantKinds {
			for _, v := range write {
				if !slices.Contains(have[to][res], v) {
					t.Errorf("%s: nothing aggregates %s on %s.%s into %s", cluster, v, res, twcGroup, to)
				}
			}
		}
	}
	for _, res := range append(slices.Clone(twcTenantKinds), "connections") {
		for _, v := range twcReadVerbs {
			if !slices.Contains(have["view"][res], v) {
				t.Errorf("%s: nothing aggregates %s on %s.%s into view", cluster, v, res, twcGroup)
			}
		}
	}
}

// checkSystemWorkerController checks the controller of the system instance: no
// ClusterRole aggregates into a role a claim's people hold; none lets the
// controller read a Secret or write a Deployment, which its Role in the
// worker's namespace does; and that namespace has the one Connection, to the
// system instance.
func checkSystemWorkerController(t *testing.T, cluster string, objects []temporalObject) {
	t.Helper()
	writes := []string{}
	for _, o := range objects {
		switch o.kind() {
		case "ClusterRole":
			// A project's people have the WorkerDeployment alone, by the capability
			// temporal, whose rules hold what they write (TestWorkerRules).
			want := map[string][]string{"capability-temporal-edit": {"admin", "edit"}, "capability-temporal-view": {"admin", "edit", "view"}}[o.name()]
			if to := aggregateTargets(o); !slices.Equal(to, want) {
				t.Errorf("%s: ClusterRole %s aggregates into %v, want %v", cluster, o.name(), to, want)
			}
			if want != nil {
				for _, res := range append([]string{"workerresourcetemplates"}, twcPlatformKinds...) {
					if len(grants(o, twcGroup, res)) > 0 {
						t.Errorf("%s: ClusterRole %s reaches %s", cluster, o.name(), res)
					}
				}
			}
			if len(grants(o, "", "secrets")) > 0 || len(grants(o, "apps", "deployments")) > 0 {
				t.Errorf("%s: ClusterRole %s reaches Secrets or Deployments of every namespace", cluster, o.name())
			}
		case "Role":
			if len(grants(o, "apps", "deployments")) > 0 {
				writes = append(writes, tstr(tdig(o.obj, "metadata", "namespace")))
			}
		case "Connection":
			for path, w := range map[string]string{
				"spec.hostPort":             temporalSystem + "-grpc." + cluster + ".bank.internal:443",
				"spec.apiKeySecretRef.name": temporalPreviews + "-temporal-token",
				"metadata.namespace":        temporalPreviews,
			} {
				if got := tstr(tdig(o.obj, strings.Split(path, ".")...)); got != w {
					t.Errorf("%s: Connection %s %s is %q, want %q", cluster, o.name(), path, got, w)
				}
			}
		}
	}
	if !slices.Equal(writes, []string{temporalPreviews}) {
		t.Errorf("%s: the controller writes Deployments in %v, want %s alone", cluster, writes, temporalPreviews)
	}
}

// checkWorkerControllerWebhook checks the controller's webhook takes its
// serving certificate from the private CA: the component's Certificate,
// from the private-ca ClusterIssuer, in the Secret the Deployment mounts,
// every webhook configuration's caBundle injected from it by cainjector,
// none set by hand, and no Issuer of the chart's own. The namespace is
// restricted, and outside the mesh.
func checkWorkerControllerWebhook(t *testing.T, cluster string, objects []temporalObject) {
	t.Helper()
	var cert, deploy, ns *temporalObject
	configs := 0
	var services []string // <name>.<namespace>.svc the configurations dial
	for i, o := range objects {
		switch {
		case o.kind() == "Issuer" || o.kind() == "ClusterIssuer":
			t.Errorf("%s: %s renders %s %s; its certificate is the private CA's", cluster, twcComponent, o.kind(), o.name())
		case o.kind() == "Certificate":
			if o.name() != twcCertificate {
				t.Errorf("%s: %s renders Certificate %s, want %s alone", cluster, twcComponent, o.name(), twcCertificate)
			}
			cert = &objects[i]
		case o.kind() == "Deployment":
			deploy = &objects[i]
		case o.kind() == "Namespace":
			ns = &objects[i]
		case o.kind() == "ValidatingWebhookConfiguration" || o.kind() == "MutatingWebhookConfiguration":
			configs++
			if got, want := tstr(tdig(o.obj, "metadata", "annotations", "cert-manager.io/inject-ca-from")), twcNamespace+"/"+twcCertificate; got != want {
				t.Errorf("%s: %s %s inject-ca-from is %q, want %q", cluster, o.kind(), o.name(), got, want)
			}
			hooks, _ := tdig(o.obj, "webhooks").([]any)
			for _, h := range hooks {
				services = append(services, tstr(tdig(h, "clientConfig", "service", "name"))+"."+tstr(tdig(h, "clientConfig", "service", "namespace"))+".svc")
				if tdig(h, "clientConfig", "caBundle") != nil {
					t.Errorf("%s: %s %s sets a caBundle, which cainjector writes", cluster, o.kind(), o.name())
				}
			}
		}
	}
	if configs == 0 {
		t.Errorf("%s: %s renders no webhook configuration", cluster, twcComponent)
	}
	if cert == nil || deploy == nil || ns == nil {
		t.Fatalf("%s: %s lacks its Certificate, Deployment or Namespace", cluster, twcComponent)
	}
	if got := tstr(tdig(cert.obj, "spec", "issuerRef", "kind")) + "/" + tstr(tdig(cert.obj, "spec", "issuerRef", "name")); got != "ClusterIssuer/private-ca" {
		t.Errorf("%s: Certificate %s is issued by %s, want ClusterIssuer/private-ca", cluster, cert.name(), got)
	}
	dnsNames := strs(tdig(cert.obj, "spec", "dnsNames"))
	for _, svc := range services {
		if !slices.Contains(dnsNames, svc) {
			t.Errorf("%s: a webhook configuration dials %s, which Certificate %s's dnsNames %v do not name", cluster, svc, cert.name(), dnsNames)
		}
	}
	secret := tstr(tdig(cert.obj, "spec", "secretName"))
	mounted := false
	vols, _ := tdig(deploy.obj, "spec", "template", "spec", "volumes").([]any)
	for _, v := range vols {
		mounted = mounted || tstr(tdig(v, "secret", "secretName")) == secret
	}
	if !mounted {
		t.Errorf("%s: Deployment %s does not mount the Certificate's Secret %s", cluster, deploy.name(), secret)
	}
	if got := tstr(tdig(ns.obj, "metadata", "labels", "pod-security.kubernetes.io/enforce")); got != "restricted" {
		t.Errorf("%s: namespace %s enforces %q, want restricted", cluster, ns.name(), got)
	}
	if got := tstr(tdig(ns.obj, "metadata", "labels", "istio.io/dataplane-mode")); got != "" {
		t.Errorf("%s: namespace %s is in the mesh (%s), want it outside, as the other webhooks are", cluster, ns.name(), got)
	}
}

// checkClaimConnection checks a claim's Connection: where the claim opts in
// to Temporal on a cluster that takes the worker controller, one Connection,
// temporal, which dials the frontend's public address with the claim's
// token Secret as its API key and the same Secret's ca.crt as its CA, and
// that the token's ExternalSecret copies ca.crt into it; elsewhere none.
func checkClaimConnection(t *testing.T, cluster, claim string, objects []temporalObject, want bool) {
	t.Helper()
	token := claim + "-temporal-token"
	var found []string
	for _, o := range objects {
		if o.kind() == "ExternalSecret" && o.name() == token {
			from, _ := tdig(o.obj, "spec", "target", "template", "templateFrom").([]any)
			copies := false
			for _, f := range from {
				items, _ := tdig(f, "configMap", "items").([]any)
				copies = copies || tstr(tdig(f, "configMap", "name")) == "private-ca" &&
					len(items) == 1 && tstr(tdig(items[0], "key")) == "ca.crt"
			}
			if !copies {
				t.Errorf("%s/%s: ExternalSecret %s does not copy ca.crt from the private-ca ConfigMap", cluster, claim, token)
			}
			// The controller's API-key mode refuses a Secret of any other
			// type (clientpool.go, parseClientSecret).
			if got := tstr(tdig(o.obj, "spec", "target", "template", "type")); got != "Opaque" {
				t.Errorf("%s/%s: ExternalSecret %s makes a Secret of type %q, want Opaque", cluster, claim, token, got)
			}
		}
		if o.kind() != "Connection" {
			continue
		}
		found = append(found, o.name())
		spec := tdig(o.obj, "spec")
		for path, w := range map[string]string{
			"hostPort":                    "temporal-grpc." + cluster + ".bank.internal:443",
			"apiKeySecretRef.name":        token,
			"apiKeySecretRef.key":         "token",
			"tls.caCertSecretRef.name":    token,
			"metadata.namespace (object)": claim,
		} {
			var got string
			if path == "metadata.namespace (object)" {
				got = tstr(tdig(o.obj, "metadata", "namespace"))
			} else {
				got = tstr(tdig(spec, strings.Split(path, ".")...))
			}
			if got != w {
				t.Errorf("%s/%s: Connection %s %s is %q, want %q", cluster, claim, o.name(), path, got, w)
			}
		}
		if tdig(spec, "mutualTLSSecretRef") != nil {
			t.Errorf("%s/%s: Connection %s sets mutualTLSSecretRef, want API key mode", cluster, claim, o.name())
		}
	}
	switch {
	case want && !slices.Equal(found, []string{"temporal"}):
		t.Errorf("%s/%s: Connections %v, want [temporal]", cluster, claim, found)
	case !want && len(found) > 0:
		t.Errorf("%s/%s: renders Connections %v, want none", cluster, claim, found)
	}
}

// TestTemporalWorkerControllerRender checks the committed tree: on a cluster
// with the worker controller, its roles (checkWorkerControllerRoles) and its
// webhook (checkWorkerControllerWebhook), and on every cluster, a Connection
// in each claim that opts in to Temporal where the cluster has the
// controller, and in no claim elsewhere (checkClaimConnection).
func TestTemporalWorkerControllerRender(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	took := 0
	for _, dir := range clusters {
		cluster := filepath.Base(dir)
		// No ClusterConnection, nor the deprecated TemporalConnection, in
		// any component: a WorkerDeployment of any namespace could name a
		// ClusterConnection, and with it another claim's credentials.
		components, err := filepath.Glob(filepath.Join(dir, "components", "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range components {
			for _, o := range readTemporalObjects(t, c) {
				if (o.kind() == "ClusterConnection" || o.kind() == "TemporalConnection") && strings.HasPrefix(tstr(o.obj["apiVersion"]), twcGroup+"/") {
					t.Errorf("%s: %s renders %s %s; nothing may", cluster, o.file, o.kind(), o.name())
				}
			}
		}
		controller := filepath.Join(dir, "components", twcComponent)
		_, err = os.Stat(controller)
		has := err == nil
		if _, err := os.Stat(filepath.Join(dir, "components", twcComponent+"-crds")); (err == nil) != has {
			t.Errorf("%s: has one of %s and %s-crds but not both", cluster, twcComponent, twcComponent)
		}
		if has {
			took++
			objects := readTemporalObjects(t, controller)
			if cluster == temporalSystemCluster {
				checkSystemWorkerController(t, cluster, objects)
			} else {
				checkWorkerControllerRoles(t, cluster, objects)
			}
			checkWorkerControllerWebhook(t, cluster, objects)
		}
		projects, err := filepath.Glob(filepath.Join(dir, "components", "project-*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range projects {
			claim := strings.TrimPrefix(filepath.Base(p), "project-")
			objects := readTemporalObjects(t, p)
			in := slices.ContainsFunc(objects, func(o temporalObject) bool {
				return o.kind() == "ConfigMap" && o.name() == "temporal" && tstr(tdig(o.obj, "metadata", "namespace")) == claim
			})
			if in {
				checkClaimConnection(t, cluster, claim, objects, has)
			} else if slices.ContainsFunc(objects, func(o temporalObject) bool { return o.kind() == "Connection" }) {
				t.Errorf("%s/%s: does not opt in to Temporal, but renders a Connection", cluster, claim)
			}
		}
	}
	if took == 0 {
		t.Errorf("no cluster has %s in the committed render; shipyard should", twcComponent)
	}
}

// TestTemporalWorkerControllerGate checks that cue vet refuses a cluster that
// names the worker controller without its CRDs, without temporal, without
// its pin, or with a Temporal server older than 1.29.1 (clusters.cue), each
// on a copy of shipyard's files.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestTemporalWorkerControllerGate(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	clusters, pins := read("clusters.cue"), read(filepath.Join("pins", "shipyard.cue"))
	shipyard := regexp.MustCompile(`(?s)clusters: shipyard: \{\n\tsite: sites.garage\n\tcomponents: \[\n.*?\n\t\]`)
	list := shipyard.FindString(clusters)
	if list == "" || !strings.Contains(list, `"`+twcComponent+`-crds",`) {
		t.Fatalf("clusters.cue: shipyard's components do not name %s-crds", twcComponent)
	}
	without := func(name string) map[string]string {
		return map[string]string{"clusters.cue": strings.Replace(clusters, list, strings.Replace(list, "\n\t\t\""+name+"\",", "", 1), 1)}
	}
	pinBlock := regexp.MustCompile(`(?s)\n\ttemporalWorkerController: \{\n.*?\n\t\}\n`)
	if !pinBlock.MatchString(pins) {
		t.Fatal("pins/shipyard.cue has no temporalWorkerController block")
	}
	temporalVersion := regexp.MustCompile(`\n\t\tversion: "1\.32\.2"\n`)
	if !temporalVersion.MatchString(pins) {
		t.Fatal(`pins/shipyard.cue's temporal has no version: "1.32.2"; update the test`)
	}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		message string
	}{
		{"without its CRDs", without(twcComponent + "-crds"),
			"shipyard names one of temporal-worker-controller and temporal-worker-controller-crds but not both"},
		{"without temporal", without("temporal"),
			"shipyard names temporal-worker-controller but not temporal, whose server it drives"},
		{"without its pin", map[string]string{filepath.Join("pins", "shipyard.cue"): pinBlock.ReplaceAllString(pins, "\n")},
			"shipyard names temporal-worker-controller but sets no pins.temporalWorkerController"},
		{"an older server", map[string]string{filepath.Join("pins", "shipyard.cue"): temporalVersion.ReplaceAllString(pins, "\n\t\tversion: \"1.29.0\"\n")},
			"shipyard names temporal-worker-controller but runs Temporal 1.29.0, older than the 1.29.1 it needs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, tc.files)
			got, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case err == nil:
				t.Errorf("cue vet passed, want it to fail with %q", tc.message)
			case !strings.Contains(got, tc.message):
				t.Errorf("cue vet failed without %q:\n%s", tc.message, got)
			}
		})
	}
}
