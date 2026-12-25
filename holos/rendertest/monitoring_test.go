package rendertest

import (
	"encoding/base64"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The monitoring's names (components/monitoring.cue): its component, the CRDs'
// component, its namespace, and the API group of its kinds.
const (
	monComponent = "kube-prometheus-stack"
	monCRDs      = "prometheus-operator-crds"
	monNamespace = "monitoring"
	monGroup     = "monitoring.coreos.com/"
)

// monSelectors are the Prometheus's selectors of the namespaces it reads each
// kind in.
var monSelectors = []string{
	"serviceMonitorNamespaceSelector",
	"podMonitorNamespaceSelector",
	"probeNamespaceSelector",
	"ruleNamespaceSelector",
	"scrapeConfigNamespaceSelector",
}

// builtinNamespaces are Kubernetes' own, which no component renders and the
// platform's Prometheus reads.
var builtinNamespaces = []string{"default", "kube-system"}

// siteNamespaces are those of components that only the site's private
// repository renders (docs/sites.md).
var siteNamespaces = []string{"holos-api", "capabilities", "capabilities-backups", "capabilities-repositories", "capabilities-projects", "capabilities-temporal", "capabilities-temporal-workers"}

// TestMonitoringNamespaces checks the committed render of each cluster. On one
// with the monitoring, the namespaces that the platform's Prometheus reads
// monitors and rules in are those the platform's components make, no more and
// no fewer: a missing one would leave a component unwatched with no error, and
// a claim's would let the claim's people change what the platform watches. Each
// monitor and rule that is rendered is in one of them. On a cluster without the
// monitoring, no component renders an object of its kinds, which Argo CD could
// not apply there.
func TestMonitoringNamespaces(t *testing.T) {
	root := filepath.Join("..", "deploy", "clusters")
	clusters, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range clusters {
		cluster := c.Name()
		dir := filepath.Join(root, cluster, "components")
		watched := fileExists(filepath.Join(dir, monComponent))
		found = found || watched
		t.Run(cluster, func(t *testing.T) {
			components, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			platform, claims := map[string]string{}, map[string]string{}
			for _, n := range builtinNamespaces {
				platform[n] = "Kubernetes"
			}
			monitors := map[string]string{} // the object, its namespace
			for _, e := range components {
				name := e.Name()
				for _, o := range decodeAll(t, filepath.Join(dir, name)) {
					if o["kind"] == "Namespace" {
						into := platform
						if strings.HasPrefix(name, "project-") {
							into = claims
						}
						into[tstr(meta(o)["name"])] = name
					}
					if strings.HasPrefix(tstr(o["apiVersion"]), monGroup) {
						monitors[name+": "+objectKey(o)] = tstr(meta(o)["namespace"])
					}
				}
			}
			if !watched {
				for _, m := range slices.Sorted(maps.Keys(monitors)) {
					t.Errorf("%s, but the cluster does not name %s", m, monComponent)
				}
				return
			}

			objects := decodeAll(t, filepath.Join(dir, monComponent))
			prometheus := ofKind(objects, "Prometheus")
			if len(prometheus) != 1 {
				t.Fatalf("%d Prometheus objects, want 1", len(prometheus))
			}
			var read []string
			for _, s := range monSelectors {
				expressions, _ := tdig(prometheus[0], "spec", s, "matchExpressions").([]any)
				if len(expressions) != 1 || tstr(tdig(expressions[0], "key")) != "kubernetes.io/metadata.name" || tstr(tdig(expressions[0], "operator")) != "In" {
					t.Fatalf("the Prometheus's %s is %v, want one list of names: an empty one is every namespace", s, tdig(prometheus[0], "spec", s))
				}
				names := strs(tdig(expressions[0], "values"))
				if read != nil && !slices.Equal(read, names) {
					t.Errorf("%s has %v, want %v, as the others", s, names, read)
				}
				read = names
			}
			for _, n := range read {
				if by, ok := claims[n]; ok {
					t.Errorf("the platform's Prometheus reads %s, the namespace of the claim %s", n, by)
				} else if _, ok := platform[n]; !ok && !slices.Contains(siteNamespaces, n) {
					t.Errorf("the platform's Prometheus reads %s, which no component makes (Monitoring.namespaces, components/monitoring.cue)", n)
				}
			}
			for _, n := range slices.Sorted(maps.Keys(platform)) {
				if !slices.Contains(read, n) {
					t.Errorf("the platform's Prometheus does not read %s, the namespace of %s: add it to Monitoring.namespaces (components/monitoring.cue)", n, platform[n])
				}
			}
			for _, m := range slices.Sorted(maps.Keys(monitors)) {
				if !slices.Contains(read, monitors[m]) {
					t.Errorf("%s is in %q, which the platform's Prometheus does not read", m, monitors[m])
				}
			}

			// Prometheus checks the operator's certificate against a name that
			// the certificate has.
			endpoints, _ := tdig(findObject(objects, "ServiceMonitor", "prometheus-operator"), "spec", "endpoints").([]any)
			dns := strs(tdig(findObject(objects, "Certificate", "prometheus-operator-webhook"), "spec", "dnsNames"))
			if len(endpoints) != 1 || !slices.Contains(dns, tstr(tdig(endpoints[0], "tlsConfig", "serverName"))) {
				t.Errorf("the operator's ServiceMonitor expects %v, want one name of its certificate, %v", endpoints, dns)
			}

			// An alert on a workload is for the same namespaces.
			pattern := strings.Join(read, "|")
			expressions := 0
			for _, r := range ofKind(objects, "PrometheusRule") {
				groups, _ := tdig(r, "spec", "groups").([]any)
				for _, g := range groups {
					rules, _ := tdig(g, "rules").([]any)
					for _, rule := range rules {
						expr := tstr(tdig(rule, "expr"))
						if tstr(tdig(rule, "alert")) == "" || !strings.Contains(expr, `namespace=~"`) {
							continue
						}
						expressions++
						for _, m := range regexp.MustCompile(`namespace=~"([^"]*)"`).FindAllStringSubmatch(expr, -1) {
							// One alert is on the config reloaders' own
							// metrics, from wherever they are scraped.
							if m[1] != pattern && m[1] != ".+" {
								t.Errorf("the alert %v is for the namespaces %q, want %q", tdig(rule, "alert"), m[1], pattern)
							}
						}
					}
				}
			}
			if expressions == 0 {
				t.Error("no alert is for the platform's namespaces alone")
			}
		})
	}
	if !found {
		t.Errorf("no cluster under deploy/clusters renders %s, so nothing was checked", monComponent)
	}
}

// TestMonitoringRender checks, in a copy of the module, what no committed
// render shows: that a cluster names the monitoring whole, with its pin, that
// each receiver of the platform's alerts renders, and that the Secrets
// Manager's controller brings its monitor and rules.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMonitoringRender(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	read := func(t *testing.T, path ...string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(append([]string{".."}, path...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	replace := func(t *testing.T, s, old, new string) string {
		t.Helper()
		if strings.Count(s, old) != 1 {
			t.Fatalf("%q is there %d times, want once", old, strings.Count(s, old))
		}
		return strings.Replace(s, old, new, 1)
	}
	render := func(t *testing.T, dir, cluster, component string) []map[string]any {
		t.Helper()
		if out, err := run(dir, "holos", "render", "component", "./components/"+component,
			"-t", "clusterName="+cluster, "-t", "holos_component_name="+component, "--write-to", "rendered"); err != nil {
			t.Fatalf("holos render component %s: %v:\n%s", component, err, out)
		}
		return decodeAll(t, filepath.Join(dir, "rendered", "clusters", cluster, "components", component))
	}
	pin := func(t *testing.T) string {
		t.Helper()
		b := regexp.MustCompile(`(?s)\n\tkubePrometheusStack: \{\n.*?\n\t\}\n`).FindString(read(t, "pins", "marina.cue"))
		if b == "" {
			t.Fatal("pins/marina.cue has no kubePrometheusStack block")
		}
		return b
	}

	for _, tc := range []struct {
		name, want string
		files      func(t *testing.T) map[string]string
	}{
		{"the CRDs alone", "names one of kube-prometheus-stack and prometheus-operator-crds but not both", func(t *testing.T) map[string]string {
			return map[string]string{"clusters.cue": replace(t, read(t, "clusters.cue"), "\t\t\"kube-prometheus-stack\",\n", "")}
		}},
		{"the stack alone", "names one of kube-prometheus-stack and prometheus-operator-crds but not both", func(t *testing.T) map[string]string {
			return map[string]string{"clusters.cue": replace(t, read(t, "clusters.cue"), "\t\t\"prometheus-operator-crds\",\n", "")}
		}},
		{"no pin", "sets no pins.kubePrometheusStack", func(t *testing.T) map[string]string {
			return map[string]string{filepath.Join("pins", "marina.cue"): replace(t, read(t, "pins", "marina.cue"), pin(t), "\n")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := module(t, tc.files(t))
			out, err := run(dir, "cue", "vet", ".")
			if err == nil {
				t.Fatal("cue vet passes; want a refusal")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("cue vet says:\n%s\nwant %q", out, tc.want)
			}
		})
	}

	for _, tc := range []struct{ name, receiver, configs, file, secret, key string }{
		{"no receiver", "", "", "", "", ""},
		{"slack", "slack: {}", "slack_configs", "api_url_file", "alertmanager-receiver", "url"},
		{"email", `email: {to: "ops@example.com", from: "alerts@example.com", smarthost: "smtp.example.com:587", username: "alerts", secret: "mail"}`, "email_configs", "auth_password_file", "mail", "password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{}
			if tc.receiver != "" {
				files["receiver.cue"] = "package holos\n\nclusters: marina: monitoring: alerts: receiver: " + tc.receiver + "\n"
			}
			dir := module(t, files)
			objects := render(t, dir, "marina", monComponent)

			config := alertmanagerConfig(t, objects)
			var platform map[string]any
			for _, r := range config["receivers"].([]any) {
				if m := r.(map[string]any); m["name"] == "platform" {
					platform = m
				}
			}
			mounted := strs(tdig(ofKind(objects, "Alertmanager")[0], "spec", "secrets"))
			copies := ofKind(objects, "ExternalSecret")
			if tc.receiver == "" {
				if len(platform) != 1 || len(mounted) != 0 || len(copies) != 0 {
					t.Errorf("the receiver is %v, with the Secrets %v and %d ExternalSecrets, want its name alone", platform, mounted, len(copies))
				}
				return
			}
			sends, _ := platform[tc.configs].([]any)
			if len(platform) != 2 || len(sends) != 1 {
				t.Fatalf("the receiver is %v, want one of %s", platform, tc.configs)
			}
			if got, want := tstr(tdig(sends[0], tc.file)), "/etc/alertmanager/secrets/"+tc.secret+"/"+tc.key; got != want {
				t.Errorf("%s is %q, want %q", tc.file, got, want)
			}
			if !slices.Equal(mounted, []string{tc.secret}) {
				t.Errorf("Alertmanager mounts the Secrets %v, want %s", mounted, tc.secret)
			}
			if len(copies) != 1 || meta(copies[0])["name"] != tc.secret || meta(copies[0])["namespace"] != monNamespace {
				t.Errorf("the ExternalSecrets are %v, want %s in %s", copies, tc.secret, monNamespace)
			}
			if len(ofKind(objects, "SecretStore")) != 1 {
				t.Error("no SecretStore reads the receiver's key")
			}
		})
	}

	t.Run("the Secrets Manager's controller", func(t *testing.T) {
		t.Parallel()
		pins := strings.TrimSuffix(strings.TrimRight(rbacPins(t, rbacVersion, true, `authorizationMode: "shadow"`), "\n"), "}") + pin(t)[1:] + "}\n"
		clusters := read(t, "clusters.cue")
		at := strings.Index(clusters, "\nclusters: "+rbacCluster+": {")
		if at < 0 {
			t.Fatalf("clusters.cue has no %s", rbacCluster)
		}
		clusters = clusters[:at] + strings.Replace(clusters[at:], "\tcomponents: [\n", "\tcomponents: [\n\t\t\""+monCRDs+"\",\n\t\t\""+monComponent+"\",\n", 1)
		dir := module(t, map[string]string{filepath.Join("pins", rbacCluster+".cue"): pins, "clusters.cue": clusters})
		objects := render(t, dir, rbacCluster, "secrets-manager")
		for _, want := range []struct{ kind, name string }{
			{"ServiceMonitor", "secrets-manager"},
			{"ServiceMonitor", "secrets-manager-controller"},
			{"PrometheusRule", "secrets-manager-console"},
			{"PrometheusRule", "secrets-manager-controller"},
		} {
			if findObject(objects, want.kind, want.name) == nil {
				t.Errorf("no %s %s", want.kind, want.name)
			}
		}
		// Each monitor selects a Service that is there, by its labels.
		for _, m := range ofKind(objects, "ServiceMonitor") {
			labels, _ := tdig(m, "spec", "selector", "matchLabels").(map[string]any)
			selected := slices.ContainsFunc(ofKind(objects, "Service"), func(s map[string]any) bool {
				for k, v := range labels {
					if tdig(s, "metadata", "labels", k) != v {
						return false
					}
				}
				return len(labels) > 0
			})
			if !selected {
				t.Errorf("ServiceMonitor %v selects no Service by %v", meta(m)["name"], labels)
			}
		}
	})
}

// alertmanagerConfig is Alertmanager's configuration, from its Secret in
// objects.
func alertmanagerConfig(t *testing.T, objects []map[string]any) map[string]any {
	t.Helper()
	secret := findObject(objects, "Secret", "alertmanager-platform")
	if secret == nil {
		t.Fatal("no Secret alertmanager-platform")
	}
	data := tstr(tdig(secret, "stringData", "alertmanager.yaml"))
	if data == "" {
		b, err := base64.StdEncoding.DecodeString(tstr(tdig(secret, "data", "alertmanager.yaml")))
		if err != nil {
			t.Fatal(err)
		}
		data = string(b)
	}
	var config map[string]any
	if err := yaml.Unmarshal([]byte(data), &config); err != nil {
		t.Fatal(err)
	}
	return config
}
