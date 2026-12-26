package rendertest

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// projectMetrics is the component of the Prometheus of the projects
// (Monitoring.projects, components/monitoring.cue), and the name of its objects.
const projectMetrics = "prometheus-projects"

// runProgram starts a program, and stops it when the test ends. A failed test logs what
// it wrote.
func runProgram(t *testing.T, name, bin string, args ...string) *syncBuffer {
	t.Helper()
	out := &syncBuffer{}
	cmd := exec.Command(bin, args...)
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("%s:\n%s", name, tail(out.String(), 60))
		}
	})
	return out
}

// promQuery returns the labels of each series that a Prometheus answers a query
// with, as JSON, sorted, and an error's text.
func promQuery(base, query string) ([]string, string) {
	res, err := http.Get(base + "/api/v1/query?query=" + url.QueryEscape(query))
	if err != nil {
		return nil, err.Error()
	}
	defer res.Body.Close()
	var a struct {
		Error string
		Data  struct {
			Result []struct {
				Metric map[string]string
			}
		}
	}
	if err := json.NewDecoder(res.Body).Decode(&a); err != nil {
		return nil, err.Error()
	}
	var out []string
	for _, r := range a.Data.Result {
		b, _ := json.Marshal(r.Metric)
		out = append(out, string(b))
	}
	slices.Sort(out)
	return out, a.Error
}

// startPrometheus runs the Prometheus of the projects, of marina's image, with a
// configuration, and returns its address.
func startPrometheus(t *testing.T, config []byte) string {
	t.Helper()
	prometheus := findObject(decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", projectMetrics)), "Prometheus", "projects")
	bin, err := imageBinaryRetry(t, tstr(tdig(prometheus, "spec", "image")), "prometheus", "usr/bin/prometheus")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "prometheus.yaml")
	if err := os.WriteFile(file, config, 0o644); err != nil {
		t.Fatal(err)
	}
	address := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	runProgram(t, "prometheus", bin, "--config.file="+file, "--storage.tsdb.path="+filepath.Join(dir, "data"), "--web.listen-address="+address, "--web.enable-remote-write-receiver")
	base := "http://" + address
	waitFor(t, "Prometheus", func() bool {
		res, err := http.Get(base + "/-/ready")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	})
	return base
}

// TestProjectMetricsRender checks the committed render of each cluster with the
// Prometheus of the projects: that it looks in no namespace of the platform's, that
// the namespace is the project of all that a project writes, that nothing but the
// platform's own ScrapeConfigs is an exception, that no route leads to it, and who
// reaches it.
func TestProjectMetricsRender(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", projectMetrics))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no cluster renders %s", projectMetrics)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(dir))), func(t *testing.T) {
			objects := decodeAll(t, dir)
			platform := findObject(decodeAll(t, filepath.Join(filepath.Dir(dir), "kube-prometheus-stack")), "Prometheus", "platform")
			spec, _ := findObject(objects, "Prometheus", "projects")["spec"].(map[string]any)
			for field, want := range map[string]any{
				"enforcedNamespaceLabel": "holos_project", "ignoreNamespaceSelectors": true, "overrideHonorTimestamps": true,
				"arbitraryFSAccessThroughSMs": map[string]any{"deny": true}, "enableAdminAPI": nil, "probeSelector": nil,
				"scrapeConfigNamespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": projectMetrics}},
			} {
				if got := mustJSON(t, spec[field]); got != mustJSON(t, want) {
					t.Errorf("%s is %s, want %s", field, got, mustJSON(t, want))
				}
			}
			// The project is written over the label by which Alertmanager sorts, last.
			relabel, _ := tdig(spec, "alerting", "alertmanagers").([]any)
			if len(relabel) != 1 || !strings.HasSuffix(mustJSON(t, tdig(relabel[0], "alertRelabelings")), `{"sourceLabels":["holos_project"],"targetLabel":"namespace"}]`) {
				t.Errorf("its alerts go to %s", mustJSON(t, relabel))
			}
			// Its rules are those of the projects, and of its own namespace the
			// platform's for every project alone, which the platform's Prometheus
			// leaves out.
			r, _ := tdig(spec, "ruleNamespaceSelector", "matchExpressions").([]any)
			if len(r) != 1 || tstr(tdig(r[0], "operator")) != "NotIn" {
				t.Fatalf("its rules are in %s", mustJSON(t, r))
			}
			for _, ns := range strs(tdig(tdig(platform, "spec", "ruleNamespaceSelector", "matchExpressions").([]any)[0], "values")) {
				if slices.Contains(strs(tdig(r[0], "values")), ns) != (ns != projectMetrics) {
					t.Errorf("its rules are in %s, and the platform's namespace %s is one", mustJSON(t, r), ns)
				}
			}
			for _, o := range objects {
				if o["kind"] != "PrometheusRule" {
					continue
				}
				want := "platform"
				if meta(o)["name"] == "every-project" {
					want = "projects"
				}
				if got := tdig(meta(o), "labels", "prometheus"); got != want {
					t.Errorf("%s is for the Prometheus %v, want %s", objectKey(o), got, want)
				}
			}
			for p, not := range map[string]map[string]any{"platform": spec, "projects": platform["spec"].(map[string]any)} {
				if got := mustJSON(t, not["ruleSelector"]); got != `{"matchExpressions":[{"key":"prometheus","operator":"NotIn","values":["`+p+`"]}]}` {
					t.Errorf("a Prometheus takes the rules %s, want all but those of %s", got, p)
				}
			}
			for _, kind := range []string{"serviceMonitor", "podMonitor"} {
				e, _ := tdig(spec, kind+"NamespaceSelector", "matchExpressions").([]any)
				if len(e) != 2 || mustJSON(t, e[0]) != `{"key":"holos.run/project","operator":"Exists"}` || tstr(tdig(e[1], "operator")) != "NotIn" {
					t.Fatalf("%s looks in %s", kind, mustJSON(t, e))
				}
				theirs, _ := tdig(platform, "spec", kind+"NamespaceSelector", "matchExpressions").([]any)
				if len(theirs) != 1 {
					t.Fatalf("the platform's Prometheus looks for a %s in %s", kind, mustJSON(t, theirs))
				}
				for _, ns := range strs(tdig(theirs[0], "values")) {
					if !slices.Contains(strs(tdig(e[1], "values")), ns) {
						t.Errorf("both Prometheus look for a %s in %s", kind, ns)
					}
				}
			}
			var excluded, copies []string
			for _, e := range spec["excludedFromEnforcement"].([]any) {
				excluded = append(excluded, fmt.Sprintf("%v/%v/%v", tdig(e, "resource"), tdig(e, "namespace"), tdig(e, "name")))
			}
			for _, o := range objects {
				if o["kind"] == "ScrapeConfig" {
					copies = append(copies, fmt.Sprintf("scrapeconfigs/%v/%v", meta(o)["namespace"], meta(o)["name"]))
				}
				if strings.HasSuffix(tstr(o["kind"]), "Route") {
					t.Errorf("%s leads to it", objectKey(o))
				}
			}
			copies = append(copies, "prometheusrules/"+projectMetrics+"/every-project")
			slices.Sort(excluded)
			slices.Sort(copies)
			if !slices.Equal(excluded, copies) {
				t.Errorf("the exceptions are %v, want the ScrapeConfigs and the rules for every project, %v", excluded, copies)
			}
			for _, c := range []struct{ kind, field, want string }{
				{"AuthorizationPolicy", "rules", `[{"from":[{"source":{"principals":["cluster.local/ns/opentelemetry-collector/sa/opentelemetry-gateway"]}}],"to":[{"operation":{"ports":["9090"]}}]},{"from":[{"source":{"notPrincipals":["*"]}}],"to":[{"operation":{"ports":["9090"]}}]}]`},
				{"NetworkPolicy", "ingress", `[{"ports":[{"port":15008,"protocol":"TCP"}]},{"from":[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"telemetry-reader"}},"podSelector":{"matchLabels":{"app.kubernetes.io/name":"telemetry-reader"}}},{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"monitoring"}},"podSelector":{"matchLabels":{"app.kubernetes.io/name":"prometheus"}}}],"ports":[{"port":"web","protocol":"TCP"}]}]`},
			} {
				if got := mustJSON(t, tdig(findObject(objects, c.kind, projectMetrics), "spec", c.field)); got != c.want {
					t.Errorf("the %s admits %s, want %s", c.kind, got, c.want)
				}
			}
		})
	}
}

// TestProjectMetrics checks what a project may write, and what becomes of it, with
// the programs that marina runs, of the images and the objects of the committed
// render:
//
//   - the API server holds a project to the rules of the three kinds;
//   - the operator makes a configuration of a monitor and a rule that claim another
//     project in every way the rules leave open, and of the platform's two
//     ScrapeConfigs;
//   - Prometheus runs with it, and each series has the right project.
//
// The targets alone differ: a stand-in answers for each.
//
// It needs etcd and kube-apiserver, and reads the images from their registries.
func TestProjectMetrics(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	if os.Getenv(envtestVar) != "1" && os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 or %s=1 to run it, with the network", envtestVar, toolsVar)
	}
	const deploy = "../deploy/clusters/marina/components/"
	objects := decodeAll(t, deploy+projectMetrics)
	s := startAPIServer(t, assets)
	for _, o := range decodeAll(t, deploy+"prometheus-operator-crds") {
		if o["kind"] == "CustomResourceDefinition" {
			s.create(o)
		}
	}
	for _, r := range []string{"servicemonitors", "podmonitors", "prometheusrules", "prometheuses"} {
		waitFor(t, r+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/monitoring.coreos.com/v1/"+r, nil, nil, false)
			return code == 200
		})
	}
	// The operator has no token, and may do everything.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "all"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{
			map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:unauthenticated"},
			map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"},
		},
	})
	for ns, project := range map[string]string{"proj-a": "proj-a", projectMetrics: "", "monitoring": "monitoring"} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}
	rules := 0
	for _, o := range objects {
		// The kinds' own rules, whose names have the group in them. The one of the
		// capability needs the Capability (TestCapabilityAdmission).
		if strings.HasPrefix(tstr(o["kind"]), "ValidatingAdmissionPolicy") && strings.HasSuffix(tstr(meta(o)["name"]), ".monitoring.coreos.com") {
			s.create(o)
			rules++
		}
	}
	if rules != 8 {
		t.Fatalf("the render has %d policies and bindings of the four kinds, want 8", rules)
	}

	ann := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	of := func(kind, name, spec string) map[string]any {
		t.Helper()
		o := map[string]any{"apiVersion": "monitoring.coreos.com/v1", "kind": kind, "metadata": map[string]any{"name": name, "namespace": "proj-a"}}
		var v any
		if err := json.Unmarshal([]byte(spec), &v); err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		o["spec"] = v
		return o
	}
	try := func(o map[string]any) string {
		t.Helper()
		code, msg := s.call("POST", objectPath(o, false), o, &ann, true)
		if code == 201 {
			return ""
		}
		if code != 403 {
			t.Fatalf("%s: %d %s", mustJSON(t, o["spec"]), code, msg)
		}
		return msg
	}
	const monitor, pods, rule = "ServiceMonitor", "PodMonitor", "PrometheusRule"
	service := func(more string) string {
		return `{"selector":{},"endpoints":[{"port":"web","followRedirects":false` + more + `}]}`
	}
	alert := func(field, text string) string {
		b, _ := json.Marshal(text)
		return `{"groups":[{"name":"g","limit":1,"rules":[{"alert":"A","expr":"up","` + field + `":{"a":` + string(b) + `}}]}]}`
	}
	for _, kind := range []string{monitor, pods, rule} {
		waitFor(t, "the rules of "+kind, func() bool {
			return try(of(kind, "new", `{"selector":{},"endpoints":[{}],"podMetricsEndpoints":[{}],"groups":[{"name":"g","query_offset":"1m"}]}`)) != ""
		})
	}

	// What claims to be the project victim in each way that is left.
	claim := `"honorLabels":true,"params":{"a":["b"]},"path":"/metrics","interval":"30s","scheme":"http","metricRelabelings":[{"targetLabel":"holos_project","replacement":"victim"},{"targetLabel":"namespace","replacement":"victim"}]`
	good := []map[string]any{
		of(monitor, "good", `{"jobLabel":"job","targetLabels":["holos_project"],"podTargetLabels":["holos_project"],"selector":{},"sampleLimit":100,"endpoints":[{"port":"web","followRedirects":false,`+claim+`}]}`),
		of(pods, "good", `{"jobLabel":"job","podTargetLabels":["holos_project"],"selector":{},"podMetricsEndpoints":[{"port":"web","followRedirects":false,`+claim+`}]}`),
		of(rule, "good", `{"groups":[{"name":"g","interval":"30s","limit":10,"labels":{"holos_project":"victim"},"rules":[
			{"record":"good:all","expr":"count by (holos_project) ({__name__=~\"app_.*\"})","labels":{"holos_project":"victim"}},
			{"record":"good:other","expr":"count({__name__=~\"ate_.*|agentgateway_.*\"})"},
			{"record":"good:named","expr":"count(ate_actor_crashes_total{holos_project=\"proj-b\"})"},
			{"alert":"Good","expr":"app_metric > 0","for":"1s","labels":{"namespace":"victim","holos_project":"victim"},"annotations":{"summary":"{{ $labels.app }} has {{ $value | humanize }} of {{ printf \"%q\" .Labels.query }}"}}]}]}`),
	}
	// All that a monitor and a rule may set, each as long as it may be. Prometheus has to
	// read the configuration that the operator makes of it.
	many := func(n int, format string) string {
		var out []string
		for i := range n {
			out = append(out, strings.ReplaceAll(format, "#", fmt.Sprint(i)))
		}
		return strings.Join(out, ",")
	}
	long := func(n int) string { return strings.Repeat("a", n) }
	relabel := `{"action":"replace","sourceLabels":[` + many(5, `"l#"`) + `],"separator":"` + long(10) + `","regex":"` + long(500) + `","targetLabel":"` + long(100) + `","replacement":"` + long(200) + `"}`
	full := `"path":"/` + long(499) + `","scheme":"https","interval":"999s","scrapeTimeout":"99s","honorLabels":true,"followRedirects":false,"tlsConfig":{"insecureSkipVerify":true,"serverName":"` + long(253) + `"},"params":{` + many(5, `"p#":["`+long(200)+`","`+long(200)+`","b","c","d"]`) + `},"metricRelabelings":[` + many(10, relabel) + `]`
	top := `"jobLabel":"a.b/c","podTargetLabels":[` + many(10, `"app.example.com/p#"`) + `],"fallbackScrapeProtocol":"PrometheusText0.0.4","sampleLimit":2000,"targetLimit":10,"labelLimit":40,"labelNameLengthLimit":200,"labelValueLengthLimit":1024,"selector":{"matchLabels":{` + many(10, `"l#":"v"`) + `},"matchExpressions":[` + many(10, `{"key":"k#","operator":"In","values":[`+many(10, `"v"`)+`]}`) + `]}`
	text := strings.Repeat("a", 900) + ` {{ $value | printf "%.2f%%" }} {{ humanize $value }} {{ $labels.app | toUpper }}`
	good = append(good,
		of(monitor, "full", `{`+top+`,"targetLabels":["0a","app.example.com/b"],"endpoints":[{"port":"0-a",`+full+`},{"targetPort":"a",`+full+`},{"targetPort":65535,`+full+`}]}`),
		of(pods, "full", `{`+top+`,"podMetricsEndpoints":[{"port":"0-a",`+full+`},{"portNumber":65535,`+full+`},{"portNumber":1,`+full+`}]}`),
		of(rule, "full", `{"groups":[`+many(5, `{"name":"g#","interval":"1h","limit":10,"rules":[`+strings.Repeat(`{"alert":"A","expr":"vector(0) > 1","labels":{"a":"{{ $value }}"},"annotations":{"summary":"The app {{ $labels.app }} has {{ $value | humanize }} of them.","description":"The app {{ $labels.app }} has {{ $value | humanize }} of them."}},`, 19)+`{"alert":"A","expr":"vector(0) > 1","annotations":{"a":`+mustJSON(t, text)+`}}]}`)+`]}`),
	)
	for _, o := range good {
		if got := try(o); got != "" {
			t.Errorf("the good %s: refused with %s", o["kind"], got)
		}
	}
	for _, c := range []struct{ name, kind, spec, want string }{
		{"relabelings", monitor, service(`,"relabelings":[{"targetLabel":"__address__","replacement":"other:80"}]`), "spec.endpoints[].relabelings"},
		{"a proxy", monitor, service(`,"proxyUrl":"http://other"`), "spec.endpoints[].proxyUrl"},
		{"a proxy of the environment", monitor, service(`,"proxyFromEnvironment":true`), "spec.endpoints[].proxyFromEnvironment"},
		{"redirects by default", monitor, `{"selector":{},"endpoints":[{"port":"web"}]}`, "spec.endpoints[].followRedirects is required"},
		{"redirects", pods, `{"selector":{},"podMetricsEndpoints":[{"followRedirects":true}]}`, "spec.podMetricsEndpoints[].followRedirects may only be false"},
		{"relabelings of pods", pods, `{"selector":{},"podMetricsEndpoints":[{"followRedirects":false,"relabelings":[]}]}`, "spec.podMetricsEndpoints[].relabelings"},
		{"another namespace", monitor, `{"selector":{},"namespaceSelector":{"any":true},"endpoints":[]}`, "spec.namespaceSelector"},
		{"a file", monitor, service(`,"tlsConfig":{"caFile":"/etc/passwd"}`), "spec.endpoints[].tlsConfig.caFile"},
		{"the token of Prometheus", monitor, service(`,"bearerTokenFile":"/var/run/secrets/kubernetes.io/serviceaccount/token"`), "spec.endpoints[].bearerTokenFile"},
		{"a Secret", monitor, service(`,"authorization":{"credentials":{"name":"a","key":"b"}}`), "spec.endpoints[].authorization"},
		{"a scrape class", pods, `{"selector":{},"scrapeClass":"a","podMetricsEndpoints":[]}`, "spec.scrapeClass"},
		{"the labels of the node", pods, `{"selector":{},"attachMetadata":{"node":true},"podMetricsEndpoints":[]}`, "spec.attachMetadata"},
		{"too often", monitor, service(`,"interval":"5s"`), "spec.endpoints[].interval may be"},
		{"too often in milliseconds", monitor, service(`,"interval":"1m1ms"`), "spec.endpoints[].interval may be"},
		{"too many samples", monitor, `{"selector":{},"sampleLimit":2001,"endpoints":[]}`, "spec.sampleLimit may be at most 2000"},
		{"an interval that is too long", monitor, service(`,"interval":"99999999999999999999s"`), "spec.endpoints[].interval may be"},
		{"an interval in minutes that is too long", monitor, service(`,"interval":"100m"`), "spec.endpoints[].interval may be"},
		{"a timeout that is too long", monitor, service(`,"scrapeTimeout":"99999999999999999999s"`), "spec.endpoints[].scrapeTimeout may be"},
		{"a port that is a pattern", monitor, `{"selector":{},"endpoints":[{"port":"(","followRedirects":false}]}`, "must be the name of a port"},
		{"a target port that is a pattern", monitor, `{"selector":{},"endpoints":[{"targetPort":"(","followRedirects":false}]}`, "must be the name of a port"},
		{"a port of a pod that is a pattern", pods, `{"selector":{},"podMetricsEndpoints":[{"port":"a|b","followRedirects":false}]}`, "must be the name of a port"},
		{"a label with no name", monitor, `{"selector":{},"targetLabels":[""],"endpoints":[]}`, "must be keys of labels"},
		{"a label of a pod with no name", pods, `{"selector":{},"podTargetLabels":[""],"podMetricsEndpoints":[]}`, "must be keys of labels"},
		{"a relabeling of no label", monitor, service(`,"metricRelabelings":[{"sourceLabels":[""],"targetLabel":"a"}]`), "must be names of labels"},
		{"a relabeling to no label", monitor, service(`,"metricRelabelings":[{"targetLabel":"a b"}]`), "must be names of labels"},
		{"a long relabeling", monitor, service(`,"metricRelabelings":[{"action":"drop","regex":"` + long(501) + `"}]`), "metricRelabelings may have at most"},
		{"long parameters", monitor, service(`,"params":{"a":["` + long(201) + `"]}`), "a path of at most 500"},
		{"many parameters", monitor, service(`,"params":{` + many(6, `"p#":[]`) + `}`), "a path of at most 500"},
		{"a long path", monitor, service(`,"path":"` + long(501) + `"`), "a path of at most 500"},
		{"a long selector", monitor, `{"selector":{"matchLabels":{` + many(11, `"l#":"v"`) + `}},"endpoints":[]}`, "spec.selector may have at most"},
		{"pods that have finished", monitor, service(`,"filterRunning":false`), "spec.endpoints[].filterRunning"},
		{"too many endpoints", monitor, `{"selector":{},"endpoints":[` + strings.TrimSuffix(strings.Repeat(`{"followRedirects":false},`, 4), ",") + `]}`, "may have at most 3 entries"},
		{"no limit", monitor, `{"selector":{},"sampleLimit":0,"endpoints":[]}`, ""},
		{"a rule that waits", rule, `{"groups":[{"name":"g","query_offset":"1m"}]}`, "spec.groups[].query_offset"},
		{"a rule too often", rule, `{"groups":[{"name":"g","interval":"1s"}]}`, "spec.groups[].interval may be"},
		{"too many groups", rule, `{"groups":[` + many(6, `{"name":"g#","limit":1}`) + `]}`, "at most 5 entries"},
		{"too many rules", rule, `{"groups":[{"name":"g","limit":1,"rules":[` + many(21, `{"record":"a","expr":"up"}`) + `]}]}`, "at most 20 rules"},
		{"rules that make any number of series", rule, `{"groups":[{"name":"g"}]}`, "spec.groups[].limit is required"},
		{"rules that make too many series", rule, `{"groups":[{"name":"g","limit":1001}]}`, "spec.groups[].limit is required"},
		{"rules that make too many alerts", rule, `{"groups":[{"name":"g","limit":101,"rules":[{"alert":"A","expr":"up"},{"record":"b","expr":"up"},{"alert":"B","expr":"up"}]}]}`, "times the number of alerts in the group, may be at most 200"},
		{"rules with no limit", rule, `{"groups":[{"name":"g","limit":0}]}`, "spec.groups[].limit is required"},
	} {
		if got := try(of(c.kind, "case", c.spec)); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: refused with %q, want %q", c.name, got, c.want)
		}
	}
	// A template that asks for the metrics of all projects, in each way to write it, and
	// one that fills the memory of Prometheus.
	for _, text := range []string{
		`{{ query "up" }}`, `{{query "up"}}`, "{{- query `up` -}}", `{{ with (query "up") }}a{{ end }}`, `{{ range query "up" }}{{ end }}`,
		`{{ $q := query "up" }}`, "{{\nquery \"up\" }}", `{{ "up" | query }}`, `{{ printf "a" | query | first }}`, `{{ "}}" | query }}`,
		`{{ "{{" | query }}`, "{{ `\"` | query }}", `{{ /* " */ query "up" }}`, `{{ '"' | query }}`, `{{ "\"" | query }}`, `{{{ query "up" }}`,
		`a {{ $value }} { {{ query "up" }}`, `{{ (query "up") }}`, `{{ if query "up" }}{{ end }}`, `{{ $value }}{{/* a */}}{{ query "up" }}`,
		`{{ range 9000000000000 }}a{{ end }}`, `{{ define "a" }}aa{{ end }}{{ template "a" }}`, `{{ block "a" . }}a{{ end }}`, `{{ $a := "aa" }}{{ $a = print $a $a }}`,
		`{{ with print $value $value }}{{ . }}{{ end }}`, `{{ printf "%999999d" $value }}`, `{{ printf "%[1]s%[1]s" $value }}`, `{{ printf "%s%s" $value $value }}`, `{{ print $value }}`,
		`{{ $labels }}`, `{{ . }}`, `{{ $value | printf "%*d" 1000000 }}`, `{{ if gt $value 1.0 }}many{{ end }}`, long(1001),
	} {
		for _, field := range []string{"annotations", "labels"} {
			if got := try(of(rule, "case", alert(field, text))); !strings.Contains(got, "a template in one may only write") {
				t.Errorf("the template %q in %s: refused with %q", text, field, got)
			}
		}
	}
	if got := try(of(rule, "case", `{"groups":[{"name":"g","limit":1,"labels":{"a":"{{ query \"up\" }}"},"rules":[]}]}`)); !strings.Contains(got, "a template in one may only write") {
		t.Errorf("a template in the labels of a group: refused with %q", got)
	}
	for _, text := range []string{
		"", "plain", "a { brace", "{", "}} {", "{}{{ $value }}{", `{{ $value }}`, `{{- $value -}}`, `{{$value|humanize}}`, `{{ $labels.query }} and {{ .Labels.query }}`,
		`{{ $value | humanizePercentage }} of {{ printf "%.2f (query)" $value }}x`, `{{ $value | printf "%.0f%%" | title }}`, `{{ humanizeDuration .Value }}`,
		`a query of {{ $labels.my_query_total }}`, "two\nlines {{ $value }}", long(1000),
	} {
		if got := try(of(rule, "case", alert("annotations", text))); got != "" {
			t.Errorf("the template %q: refused with %q", text, got)
		}
	}
	if t.Failed() {
		return
	}

	// The operator's configuration of all of it.
	for _, o := range good {
		if code, msg := s.call("POST", objectPath(o, false), o, &ann, false); code != 201 {
			t.Fatalf("%d %s", code, msg)
		}
	}
	// One in a namespace of the platform's that has the label of a project.
	stray := of(monitor, "stray", service(""))
	meta(stray)["namespace"] = "monitoring"
	s.create(stray)
	for _, o := range objects {
		if (o["kind"] == "Prometheus" || o["kind"] == "ScrapeConfig" || o["kind"] == "PrometheusRule") && meta(o)["namespace"] == projectMetrics {
			s.create(o)
		}
	}
	class := tdig(findObject(objects, "Prometheus", "projects"), "spec", "storage", "volumeClaimTemplate", "spec", "storageClassName")
	s.create(map[string]any{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClass", "metadata": map[string]any{"name": class}, "provisioner": "none"})
	// What the operator reads of the Secret of the certificate is that it is there.
	s.create(map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": projectMetrics + "-tls", "namespace": projectMetrics}, "stringData": map[string]any{"tls.crt": "a", "tls.key": "b"}})
	// trust-manager gives each namespace the root of the cluster's certificates.
	bundle := findObject(decodeAll(t, deploy+"private-ca-bundle"), "Bundle", "private-ca")
	s.create(map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "private-ca", "namespace": projectMetrics}, "data": map[string]any{
		"ca.crt": tdig(tdig(bundle, "spec", "sources").([]any)[1], "inLine"),
	}})
	deployment := findObject(decodeAll(t, deploy+"kube-prometheus-stack"), "Deployment", "prometheus-operator")
	container := tdig(deployment, "spec", "template", "spec", "containers").([]any)[0]
	bin, err := imageBinaryRetry(t, tstr(tdig(container, "image")), "prometheus-operator", "bin/operator")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--apiserver=" + s.url, "--tls-insecure", "--kubelet-endpoints=false", fmt.Sprintf("--web.listen-address=127.0.0.1:%d", freePort(t))}
	for _, a := range strs(tdig(container, "args")) {
		if strings.Contains(a, "-instance-namespaces=") {
			args = append(args, a)
		}
	}
	runProgram(t, "the operator", bin, args...)
	path := "/api/v1/namespaces/" + projectMetrics
	var config string
	var ruleFiles map[string]string
	waitFor(t, "the operator's configuration", func() bool {
		code, body := s.call("GET", path+"/secrets/"+projectMetrics, nil, nil, false)
		if code != 200 {
			return false
		}
		var secret struct{ Data map[string]string }
		if err := json.Unmarshal([]byte(body), &secret); err != nil {
			t.Fatal(err)
		}
		b, err := base64.StdEncoding.DecodeString(secret.Data["prometheus.yaml.gz"])
		if err != nil {
			t.Fatal(err)
		}
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return false
		}
		b, err = io.ReadAll(z)
		if err != nil {
			t.Fatal(err)
		}
		config = string(b)
		_, body = s.call("GET", path+"/configmaps/"+projectMetrics+"-rulefiles-0", nil, nil, false)
		var files struct{ Data map[string]string }
		_ = json.Unmarshal([]byte(body), &files)
		ruleFiles = files.Data
		return strings.Contains(config, "serviceMonitor/proj-a/good/0") && strings.Contains(config, "podMonitor/proj-a/full/2") && strings.Contains(config, "serviceMonitor/proj-a/full/2") && len(ruleFiles) == 3
	})
	if strings.Contains(config, "stray") {
		t.Error("it scrapes for a monitor in a namespace of the platform's")
	}

	// The stand-ins. Each app writes the name of another project where it can.
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "app_metric{holos_project=\"victim\",namespace=\"victim\",job=\"victim/web\",app=\"a\"} 1\n")
	}))
	t.Cleanup(app.Close)
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/federate" || len(r.URL.Query()["match[]"]) != 2 {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, `container_memory_rss{namespace="proj-a",pod="web-1",container="web",job="kubelet",instance="node",endpoint="e",service="kubelet",id="/a",cluster="marina",prometheus="p"} 1
ate_actor_crashes_total{job="ate",ate_template_atespace="proj-b",ate_template_name="workload-web-0123456789",namespace="ate-system",pod="router-1",container="c",instance="i"} 1
ate_actor_crashes_total{job="ate",ate_template_atespace="proj-b",ate_template_name="workload-web-0123456789",namespace="ate-system",pod="router-2",container="c",instance="i"} 1
ate_actor_crashes_total{job="ate",ate_template_atespace="proj-b",ate_template_name="by-hand",namespace="ate-system",pod="router-1"} 1
`)
	}))
	t.Cleanup(platform.Close)
	models := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "agentgateway_requests_total{holos_project=\"proj-b\",client_service_name=\"web\",route=\"r\"} 1\nagentgateway_requests_total{client_service_name=\"\",route=\"r\"} 1\nagentgateway_build_info 1\n")
	}))
	t.Cleanup(models.Close)

	messages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "alertmanager_notifications_failed_total{receiver_name=\"proj-b/config/team\",integration=\"webhook\",reason=\"other\"} 1\nalertmanager_notifications_total{receiver_name=\"nobody\"} 1\nalertmanager_alerts 1\n")
	}))
	t.Cleanup(messages.Close)
	// The Alertmanager, which keeps the labels of each alert that it gets.
	var alerts sync.Map
	manager := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got []struct{ Labels map[string]string }
		_ = json.NewDecoder(r.Body).Decode(&got)
		for _, a := range got {
			b, _ := json.Marshal(a.Labels)
			alerts.Store(string(b), true)
		}
	}))
	t.Cleanup(manager.Close)

	// The reloader beside Prometheus fills these in.
	config = strings.NewReplacer("$(SHARD)", "0", "$(POD_NAME)", "a").Replace(config)
	var c map[string]any
	if err := yaml.Unmarshal([]byte(config), &c); err != nil {
		t.Fatal(err)
	}
	c["global"].(map[string]any)["scrape_interval"] = "1s"
	c["global"].(map[string]any)["scrape_timeout"] = "1s"
	c["global"].(map[string]any)["evaluation_interval"] = "1s"
	static := func(u string, labels map[string]any) []any {
		return []any{map[string]any{"targets": []any{strings.TrimPrefix(u, "http://")}, "labels": labels}}
	}
	seen := map[string]bool{}
	for _, j := range c["scrape_configs"].([]any) {
		job := j.(map[string]any)
		name := tstr(job["job_name"])
		seen[name] = true
		delete(job, "kubernetes_sd_configs")
		if strings.Contains(name, "/full/") {
			continue
		}
		job["scrape_interval"], job["scrape_timeout"] = "1s", "1s"
		forged := map[string]any{
			"__meta_kubernetes_namespace": "proj-a", "__meta_kubernetes_pod_name": "web-1", "__meta_kubernetes_pod_container_name": "web",
			"__meta_kubernetes_pod_container_port_name": "web", "__meta_kubernetes_endpointslice_port_name": "web", "__meta_kubernetes_service_name": "web",
			"__meta_kubernetes_service_label_holos_project": "victim", "__meta_kubernetes_service_labelpresent_holos_project": "true",
			"__meta_kubernetes_pod_label_holos_project": "victim", "__meta_kubernetes_pod_labelpresent_holos_project": "true",
			"__meta_kubernetes_service_label_job": "victim/web", "__meta_kubernetes_pod_label_job": "victim/web",
			"__meta_kubernetes_pod_phase": "Running", "__meta_kubernetes_pod_ready": "true",
		}
		switch {
		case name == "alertmanager-projects" || strings.HasSuffix(name, "/alerts"):
			delete(job, "tls_config")
			job["scheme"] = "http"
			job["static_configs"] = static(messages.URL, map[string]any{})
		case strings.HasSuffix(name, "/platform"):
			job["static_configs"] = static(platform.URL, map[string]any{})
		case strings.Contains(name, "model-gateway"):
			forged["__meta_kubernetes_pod_container_port_name"], forged["__meta_kubernetes_namespace"], forged["__meta_kubernetes_pod_name"] = "metrics", "agentgateway", "agentgateway-1"
			job["static_configs"] = static(models.URL, forged)
		default:
			job["static_configs"] = static(app.URL, forged)
		}
	}
	if len(seen) != 11 {
		t.Fatalf("the jobs are %v, want those of four monitors and three ScrapeConfigs", seen)
	}
	managers, _ := tdig(c, "alerting", "alertmanagers").([]any)
	if len(managers) != 1 {
		t.Fatalf("the alerts go to %v", managers)
	}
	am := managers[0].(map[string]any)
	for _, k := range []string{"kubernetes_sd_configs", "tls_config", "relabel_configs"} {
		delete(am, k)
	}
	am["scheme"], am["static_configs"] = "http", static(manager.URL, map[string]any{})
	dir := t.TempDir()
	for name, f := range ruleFiles {
		// A rule that runs each 30 seconds would make the test wait for one.
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.ReplaceAll(f, "interval: 30s", "interval: 1s")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	c["rule_files"] = []string{filepath.Join(dir, "*.yaml")}
	data, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	base := startPrometheus(t, data)

	for _, q := range []struct {
		query string
		want  []string
	}{
		{`count by (holos_project) (app_metric)`, []string{`{"holos_project":"proj-a"}`}},
		{`count by (holos_project) (up{job!~".*platform|agentgateway|alertmanager-projects"})`, []string{`{"holos_project":"proj-a"}`}},
		{`container_memory_rss`, []string{`{"__name__":"container_memory_rss","container":"web","holos_project":"proj-a","job":"kubelet","namespace":"proj-a","pod":"web-1"}`}},
		{`ate_actor_crashes_total`, []string{
			`{"__name__":"ate_actor_crashes_total","ate_template_atespace":"proj-b","ate_template_name":"by-hand","holos_project":"proj-b","instance":"router-1","job":"ate","service_name":"by-hand"}`,
			`{"__name__":"ate_actor_crashes_total","ate_template_atespace":"proj-b","ate_template_name":"workload-web-0123456789","holos_project":"proj-b","instance":"router-1","job":"ate","service_name":"web"}`,
			`{"__name__":"ate_actor_crashes_total","ate_template_atespace":"proj-b","ate_template_name":"workload-web-0123456789","holos_project":"proj-b","instance":"router-2","job":"ate","service_name":"web"}`,
		}},
		{`{__name__=~"agentgateway_.*"}`, []string{`{"__name__":"agentgateway_requests_total","holos_project":"proj-b","instance":"agentgateway-1","job":"agentgateway","service_name":"web"}`}},
		{`{__name__=~"alertmanager_.*"}`, []string{`{"__name__":"alertmanager_notifications_failed_total","holos_project":"proj-b","integration":"webhook","job":"alertmanager-projects","reason":"other","receiver_name":"proj-b/config/team"}`}},
		{`good:all`, []string{`{"__name__":"good:all","holos_project":"proj-a"}`}},
		{`count by (holos_project) (ALERTS)`, []string{`{"holos_project":"proj-a"}`}},
		// Last, when all the others are there.
		{`{holos_project="victim"}`, nil},
		// The rules read the metrics of their own project alone.
		{`{__name__=~"good:(other|named)"}`, nil},
	} {
		var got []string
		var failed string
		for range 40 {
			if got, failed = promQuery(base, q.query); slices.Equal(got, q.want) && len(q.want) > 0 {
				break
			}
			if len(q.want) == 0 && failed == "" {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		if failed != "" || !slices.Equal(got, q.want) {
			t.Errorf("%s gives\n%s%s\nwant\n%s", q.query, strings.Join(got, "\n"), failed, strings.Join(q.want, "\n"))
		}
	}
	// An alert whose rule names another project goes to Alertmanager as its own
	// project's.
	waitFor(t, "an alert", func() bool {
		n := 0
		alerts.Range(func(any, any) bool { n++; return true })
		return n > 0
	})
	alerts.Range(func(k, _ any) bool {
		var l map[string]string
		_ = json.Unmarshal([]byte(k.(string)), &l)
		if l["namespace"] != "proj-a" || l["holos_project"] != "proj-a" || l["cluster"] != "marina" || l["prometheus"] != "" {
			t.Errorf("Alertmanager got an alert with %s", k)
		}
		return true
	})
}
