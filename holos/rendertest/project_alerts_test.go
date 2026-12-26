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
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	projectAlerts  = "alertmanager-projects"
	alertsOperator = projectAlerts + "-operator"
	alertsSecret   = "alert-receivers"
)

// allReceivers lists a host for each kind of receiver, as a platform team would.
const allReceivers = `package holos

clusters: marina: monitoring: projects: alerts: receivers: {
	webhook: "hooks.example.com": {}
	webhook: "hooks2.example.com": port: 8443
	slack: "hooks.slack.com": {}
	pagerduty: "events.pagerduty.com": {}
	email: "smtp.example.com": {}
}
`

// oneService lists a Service of a project and no host outside the cluster.
const oneService = `package holos

clusters: marina: monitoring: projects: alerts: receivers: webhook: "alert-receiver.shop.svc": {
	port: 8080
	pods: app: "alert-receiver"
}
`

// TestProjectAlertsRender checks the committed render of each cluster with the
// Alertmanager of the projects: which projects it reads, that it reaches the
// listed hosts alone, who reaches it, and what its operator may read.
func TestProjectAlertsRender(t *testing.T) {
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
			spec, _ := findObject(objects, "Alertmanager", "projects")["spec"].(map[string]any)
			metrics, _ := findObject(objects, "Prometheus", "projects")["spec"].(map[string]any)
			// The projects whose metrics are read, without those that are stopped.
			if got, want := mustJSON(t, spec["alertmanagerConfigNamespaceSelector"]), mustJSON(t, metrics["serviceMonitorNamespaceSelector"]); got != want {
				t.Errorf("it reads the namespaces %s, want %s", got, want)
			}
			if got := tdig(spec, "alertmanagerConfigMatcherStrategy", "type"); got != "OnNamespace" {
				t.Errorf("it sorts the alerts by %v, want OnNamespace", got)
			}
			policy, _ := findObject(objects, "NetworkPolicy", projectAlerts)["spec"].(map[string]any)
			if got := mustJSON(t, policy["policyTypes"]) + mustJSON(t, policy["egress"]); got != `["Ingress","Egress"][]` {
				t.Errorf("the NetworkPolicy lets it out: %s", got)
			}
			if got, want := mustJSON(t, tdig(findObject(objects, "AuthorizationPolicy", projectAlerts), "spec", "rules")), `[{"from":[{"source":{"principals":["cluster.local/ns/prometheus-projects/sa/prometheus-projects"]}}],"to":[{"operation":{"ports":["9093"]}}]},{"from":[{"source":{"notPrincipals":["*"]}}],"to":[{"operation":{"ports":["9093"]}}]}]`; got != want {
				t.Errorf("the mesh lets in %s, want %s", got, want)
			}
			// Beside what it says of an AlertmanagerConfig, the operator reads in a
			// project the one Secret, and lists the namespaces.
			for _, r := range tdig(findObject(objects, "ClusterRole", alertsOperator), "rules").([]any) {
				resources := strs(tdig(r, "resources"))
				if slices.Contains(resources, "secrets") || slices.Contains(resources, "configmaps") {
					if got := mustJSON(t, tdig(r, "resourceNames")) + mustJSON(t, tdig(r, "verbs")); got != `["`+alertsSecret+`"]["get","list","watch"]` {
						t.Errorf("its operator may do this with %v: %s", resources, got)
					}
				}
				if slices.Contains(resources, "*") || slices.Contains(strs(tdig(r, "verbs")), "*") {
					t.Errorf("its operator may do %s", mustJSON(t, r))
				}
			}
		})
	}
}

// TestProjectAlertsNetwork checks that each host of the list is open to the
// Alertmanager by its name and its port, and nothing else.
func TestProjectAlertsNetwork(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos", toolsVar)
	}
	for _, tc := range []struct{ name, receivers, want string }{
		{"none", "", ""},
		{"a Service", oneService, `{"app":"alert-receiver","k8s:io.kubernetes.pod.namespace":"shop"}:15008`},
		{"each kind", allReceivers, `hooks.example.com:443 tls, hooks2.example.com:8443 tls, hooks.slack.com:443 tls, events.pagerduty.com:443 tls, smtp.example.com:587`},
	} {
		dir := module(t, map[string]string{"receivers.cue": tc.receivers, "clusters.cue": withoutReceivers(t)})
		if tc.receivers == "" {
			_ = os.Remove(filepath.Join(dir, "receivers.cue"))
		}
		if out, err := run(dir, "holos", "render", "component", "./components/"+projectMetrics, "-t", "clusterName=marina", "-t", "holos_component_name="+projectMetrics, "--write-to", "rendered"); err != nil {
			t.Fatalf("%s: %v:\n%s", tc.name, err, out)
		}
		objects := decodeAll(t, filepath.Join(dir, "rendered", "clusters", "marina", "components", projectMetrics))
		policy := findObject(objects, "CiliumNetworkPolicy", projectAlerts+"-receivers")
		if tc.want == "" {
			if policy != nil {
				t.Errorf("%s: it may connect to %s", tc.name, mustJSON(t, tdig(policy, "spec", "egress")))
			}
			continue
		}
		var open, names, asks []string
		for i, e := range tdig(policy, "spec", "egress").([]any) {
			port := tdig(e, "toPorts").([]any)[0]
			if i == 0 {
				for _, n := range tdig(port, "rules", "dns").([]any) {
					asks = append(asks, tstr(tdig(n, "matchName")))
				}
				continue
			}
			if pods, ok := tdig(e, "toEndpoints").([]any); ok {
				names = append(names, "alert-receiver.shop.svc", "alert-receiver.shop.svc.cluster.local")
				open = append(open, mustJSON(t, tdig(pods[0], "matchLabels"))+":"+tstr(tdig(tdig(port, "ports").([]any)[0], "port")))
				continue
			}
			host := tstr(tdig(tdig(e, "toFQDNs").([]any)[0], "matchName"))
			names = append(names, host)
			to := host + ":" + tstr(tdig(tdig(port, "ports").([]any)[0], "port"))
			if sni := strs(tdig(port, "serverNames")); slices.Equal(sni, []string{host}) {
				to += " tls"
			}
			open = append(open, to)
		}
		if got := strings.Join(open, ", "); got != tc.want {
			t.Errorf("%s: it may connect to %s, want %s", tc.name, got, tc.want)
		}
		if !slices.Equal(asks, names) {
			t.Errorf("%s: it may ask for the names %v, want %v", tc.name, asks, names)
		}
	}
}

// withoutReceivers is clusters.cue without marina's own list of receivers.
func withoutReceivers(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	const start = "\tmonitoring: projects: alerts: receivers: "
	if i := strings.Index(s, start); i >= 0 {
		end := strings.Index(s[i:], "\n\t}\n")
		s = s[:i] + s[i+end+len("\n\t}\n"):]
	}
	return s
}

// TestProjectAlerts checks what a project may write to be told of its alerts, and what
// becomes of it, with the programs that marina runs, of the images and the objects
// of the committed render:
//
//   - the API server holds a project to the rules of an AlertmanagerConfig and of
//     the Secret of its receivers, and a refusal names the host and whom to ask;
//   - the operator, with the rights that it has on a cluster, makes one
//     configuration of what several projects wrote, with wrong values in the Secret,
//     which no rule can see;
//   - Alertmanager runs with it, and an alert reaches the receivers of its project
//     alone.
//
// It needs etcd, kube-apiserver and cue, and reads the images from their registries.
func TestProjectAlerts(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd, kube-apiserver and cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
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
	for _, r := range []string{"v1/alertmanagers", "v1alpha1/alertmanagerconfigs"} {
		waitFor(t, r+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/monitoring.coreos.com/"+r, nil, nil, false)
			return code == 200
		})
	}
	// Ann may write anything, so that the rules alone refuse. The operator has no
	// token, and acts as its ServiceAccount, with the rights of the render.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "ann"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{
			map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "oidc:ann@example.com"},
			map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:unauthenticated"},
		},
	})
	for ns, project := range map[string]string{"proj-a": "proj-a", "proj-b": "proj-b", projectMetrics: ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}
	const rules = "capability-telemetry-alertmanagerconfigs.monitoring.coreos.com"
	made := 0
	for _, o := range objects {
		if name := tstr(meta(o)["name"]); strings.HasPrefix(tstr(o["kind"]), "ValidatingAdmissionPolicy") && (name == rules || name == "telemetry-"+alertsSecret) {
			s.create(o)
			made++
		}
	}
	if made != 4 {
		t.Fatalf("the render has %d policies and bindings of the receivers, want 4", made)
	}

	ann := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	of := func(ns, name, spec string) map[string]any {
		t.Helper()
		o := map[string]any{"apiVersion": "monitoring.coreos.com/v1alpha1", "kind": "AlertmanagerConfig", "metadata": map[string]any{"name": name, "namespace": ns}}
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
		if code != 403 && code != 422 {
			t.Fatalf("%s: %d %s", mustJSON(t, o["spec"]), code, msg)
		}
		return msg
	}
	receiver := func(configs string) string {
		return `{"route":{"receiver":"team"},"receivers":[{"name":"team",` + configs + `}]}`
	}
	route := func(more string) string {
		return `{"route":{"receiver":"team",` + more + `},"receivers":[{"name":"team"}]}`
	}
	key := func(k string) string { return `{"name":"` + alertsSecret + `","key":"` + k + `"}` }

	// hold puts the rules for a list of receivers in the place of those before.
	held := rules
	hold := func(name, receivers string) {
		t.Helper()
		dir := module(t, map[string]string{"receivers.cue": receivers, "clusters.cue": withoutReceivers(t)})
		out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "./components/"+projectMetrics, "--out", "json", "-e",
			`[for KIND, OBJECTS in (#KindRulesPolicy & {capability: "telemetry", contact: "the platform team", group: "monitoring.coreos.com", resource: "alertmanagerconfigs", rules: _Alerts.rules, name: "`+name+`"}).out for NAME, O in OBJECTS {O, apiVersion: "admissionregistration.k8s.io/v1", kind: KIND, metadata: name: NAME}]`)
		if err != nil {
			t.Fatalf("cue export: %v\n%s", err, out)
		}
		var policies []map[string]any
		if err := json.Unmarshal([]byte(out), &policies); err != nil {
			t.Fatal(err)
		}
		for _, o := range policies {
			s.create(o)
		}
		for _, kind := range []string{"validatingadmissionpolicybindings", "validatingadmissionpolicies"} {
			if code, msg := s.call("DELETE", "/apis/admissionregistration.k8s.io/v1/"+kind+"/"+held, nil, nil, false); code != 200 {
				t.Fatalf("%d %s", code, msg)
			}
		}
		held = name
	}

	// With the committed render, whose list is empty: a project may tell nobody.
	waitFor(t, "the rules of the render", func() bool { return try(of("proj-a", "new", `{"inhibitRules":[]}`)) != "" })
	if got := try(of("proj-a", "case", receiver(`"webhookConfigs":[{"url":"https://hooks.evil.example/x"}]`))); !strings.Contains(got, "the alerts may not go to the host hooks.evil.example: no host is open for alerts on this cluster yet. Ask the platform team") {
		t.Errorf("a host, with an empty list: refused with %q", got)
	}

	// With one Service.
	const inside = "http://alert-receiver.shop.svc:8080"
	hold("one-service", oneService)
	waitFor(t, "the rules with one Service", func() bool {
		return try(of("proj-a", "new", receiver(`"webhookConfigs":[{"url":"`+inside+`/a"}]`))) == "" && try(of("proj-a", "new", `{"inhibitRules":[]}`)) != ""
	})
	if got := try(of("proj-a", "case", receiver(`"webhookConfigs":[{"url":"`+inside+`/a"}]`))); got != "" {
		t.Errorf("a host of the list: refused with %q", got)
	}
	for _, u := range []string{"https://hooks.evil.example/x", "http://alert-receiver.shop.svc.evil.example:8080/", "http://alert-receiver.shop.svc:8080@evil.example/", "http://alert-receiver.shop.svc:80801/", "https://alert-receiver.shop.svc:8080/", "http://ALERT-receiver.shop.svc:8080", " " + inside, inside + "/a b", inside + "/%zz", inside + "\n"} {
		got := try(of("proj-a", "case", receiver(`"webhookConfigs":[{"url":`+mustJSON(t, u)+`}]`)))
		if !strings.Contains(got, "the alerts may not go to the host ") || !strings.Contains(got, "url may be "+inside) || !strings.Contains(got, "Ask the platform team") {
			t.Errorf("the address %q: refused with %q", u, got)
		}
	}
	if got := try(of("proj-a", "case", receiver(`"webhookConfigs":[{"url":"https://hooks.evil.example:8443/x"}]`))); !strings.Contains(got, "the alerts may not go to the host hooks.evil.example: ") {
		t.Errorf("a host that is not on the list: refused with %q", got)
	}
	for _, c := range []struct{ configs, want string }{
		{`"slackConfigs":[{"apiURL":` + key("url") + `}]`, "slackConfigs is not open for alerts on this cluster yet"},
		{`"pagerdutyConfigs":[{"routingKey":` + key("url") + `}]`, "pagerdutyConfigs is not open for alerts on this cluster yet"},
		{`"emailConfigs":[{"to":"a@example.com","from":"b@example.com","smarthost":"smtp.example.com:587"}]`, "the alerts may not go through the mail server smtp.example.com:587: no mail server is open"},
	} {
		if got := try(of("proj-a", "case", receiver(c.configs))); !strings.Contains(got, c.want) {
			t.Errorf("%s: refused with %q, want %q", c.configs, got, c.want)
		}
	}

	// With a host of each kind.
	hold("each-kind", allReceivers)
	waitFor(t, "the rules with a host of each kind", func() bool {
		return try(of("proj-a", "new", receiver(`"slackConfigs":[{"apiURL":`+key("url")+`}]`))) == "" && try(of("proj-a", "new", `{"inhibitRules":[]}`)) != ""
	})
	const hook = `"url":"https://hooks.example.com/a"`
	const email = `"to":"a@example.com","from":"b@example.com","smarthost":"smtp.example.com:587"`
	for _, c := range []struct{ name, spec, want string }{
		// What Alertmanager or the operator refuses for all projects at once.
		{"no server of Slack", receiver(`"slackConfigs":[{}]`), "slackConfigs[].apiURL.name is required"},
		{"no mail server", receiver(`"emailConfigs":[{"to":"a@example.com","from":"b@example.com"}]`), "smarthost is required"},
		{"no sender", receiver(`"emailConfigs":[{"to":"a@example.com","smarthost":"smtp.example.com:587"}]`), "from is required"},
		{"an empty sender", receiver(`"emailConfigs":[{"to":"a@example.com","from":"","smarthost":"smtp.example.com:587"}]`), "at least 1 chars"},
		{"a mail server without a port", receiver(`"emailConfigs":[{"to":"a@example.com","from":"b@example.com","smarthost":"smtp.example.com:"}]`), "the mail server smtp.example.com:: "},
		{"a timeout", receiver(`"webhookConfigs":[{` + hook + `,"timeout":"99999999999999999999s"}]`), "webhookConfigs[].timeout"},
		{"an empty label", route(`"groupBy":[""]`), "groupBy of a route"},
		{"a label with a space", route(`"groupBy":["a b"]`), "groupBy of a route"},
		{"a label in another script", route(`"groupBy":["é"]`), "groupBy of a route"},
		{"a label with a null byte", route(`"groupBy":["a\u0000"]`), "groupBy of a route"},
		{"a label that ends in a line break", route(`"groupBy":["a\n"]`), "groupBy of a route"},
		{"a group for each alert", route(`"groupBy":["..."]`), "groupBy of a route"},
		{"one alert in many routes", route(`"routes":[{"continue":true}]`), "spec.route.routes[].continue"},
		{"a regular expression", route(`"matchers":[{"name":"a","value":".{0,999}b","matchType":"=~"}]`), "matchers of a route"},
		{"a regular expression inside", route(`"routes":[{"matchers":[{"name":"a","value":"(","matchType":"!~"}]}]`), "matchers of a route"},
		{"all labels and one", route(`"groupBy":["...","a"]`), "groupBy of a route"},
		{"a long wait", route(`"groupWait":"99999y"`), "groupWait, groupInterval"},
		{"a wait that is too long", route(`"repeatInterval":"99999999999999999999s"`), "groupWait, groupInterval"},
		{"no interval", route(`"groupInterval":"0s"`), "groupWait, groupInterval"},
		{"no interval inside", route(`"routes":[{"groupInterval":"0s"}]`), "groupWait, groupInterval"},
		{"a wait that is no time inside", route(`"routes":[{"groupWait":"abc"}]`), "groupWait, groupInterval"},
		{"a wait that is a number inside", route(`"routes":[{"groupWait":1}]`), "expression"},
		{"an empty label inside", route(`"routes":[{"groupBy":[""]}]`), "groupBy of a route"},
		{"the same label twice inside", route(`"routes":[{"groupBy":["a","a"]}]`), "groupBy of a route"},
		{"a matcher with a space", route(`"matchers":[{"name":"a b","value":"x","matchType":"="}]`), "matchers of a route"},
		{"a matcher with quotes", route(`"matchers":[{"name":"a\"b","value":"x","matchType":"="}]`), "matchers of a route"},
		{"a matcher with a space inside", route(`"routes":[{"matchers":[{"name":"a b","value":"x"}]}]`), "matchers of a route"},
		{"a match type inside", route(`"routes":[{"matchers":[{"name":"a","value":"x","matchType":"zz"}]}]`), "matchers of a route"},
		{"a matcher without a name inside", route(`"routes":[{"matchers":[{"value":"x"}]}]`), "expression"},
		{"a route that is a text", route(`"routes":["x"]`), "expression"},
		{"no route in the list", route(`"routes":[null]`), "expression"},
		{"routes in routes", route(`"routes":[{"routes":[{"groupWait":"abc"}]}]`), "spec.route.routes[].routes"},
		{"labels of a route", route(`"labels":[{"key":"namespace","value":"proj-b"}]`), "spec.route.labels"},
		{"a rule that mutes", `{"route":{"receiver":"team"},"receivers":[{"name":"team"}],"inhibitRules":[{"equal":["a b"]}]}`, "spec.inhibitRules"},
		{"times", `{"route":{"receiver":"team"},"receivers":[{"name":"team"}],"muteTimeIntervals":[{"name":"a"}]}`, "spec.muteTimeIntervals"},
		{"Teams", receiver(`"msteamsv2Configs":[{"webhookURL":` + key("url") + `}]`), "spec.receivers[].msteamsv2Configs"},
		{"no route", `{"receivers":[{"name":"team"}]}`, "spec.route.receiver is required"},
		{"a receiver that is not there", route(`"routes":[{"receiver":"other"}]`), "has to be the name of one of spec.receivers"},

		// What could reach past the project or the list.
		{"a proxy", receiver(`"webhookConfigs":[{` + hook + `,"httpConfig":{"proxyURL":"http://evil.example"}}]`), "httpConfig.proxyURL"},
		{"another proxy", receiver(`"webhookConfigs":[{` + hook + `,"httpConfig":{"proxyUrl":"http://evil.example"}}]`), "httpConfig.proxyUrl"},
		{"another Secret", receiver(`"webhookConfigs":[{"urlSecret":{"name":"db-app","key":"password"}}]`), "urlSecret.name may only be " + alertsSecret},
		{"another Secret as a token", receiver(`"webhookConfigs":[{` + hook + `,"httpConfig":{"authorization":{"credentials":{"name":"db-app","key":"password"}}}}]`), "credentials.name may only be " + alertsSecret},
		{"another Secret for email", receiver(`"emailConfigs":[{` + email + `,"authUsername":"a","authPassword":{"name":"db-app","key":"password"}}]`), "authPassword.name may only be " + alertsSecret},
		{"another Secret for Slack", receiver(`"slackConfigs":[{"apiURL":{"name":"db-app","key":"password"}}]`), "apiURL.name may only be " + alertsSecret},
		{"another Secret for PagerDuty", receiver(`"pagerdutyConfigs":[{"routingKey":{"name":"db-app","key":"password"}}]`), "routingKey.name may only be " + alertsSecret},
		{"a Secret without a name", receiver(`"webhookConfigs":[{"urlSecret":{"key":"url"}}]`), "urlSecret.name may only be " + alertsSecret},
		{"basic authentication", receiver(`"webhookConfigs":[{` + hook + `,"httpConfig":{"basicAuth":{"username":` + key("url") + `}}}]`), "httpConfig.basicAuth"},
		{"a type of authorization", receiver(`"webhookConfigs":[{` + hook + `,"httpConfig":{"authorization":{"type":"a\nb","credentials":` + key("url") + `}}}]`), "authorization.type may only be Bearer"},
		{"another port", receiver(`"webhookConfigs":[{"url":"https://hooks.example.com:8443/a"}]`), "the host hooks.example.com: "},
		{"no TLS", receiver(`"webhookConfigs":[{"url":"http://hooks.example.com/a"}]`), "the host hooks.example.com: "},
		{"another mail server", receiver(`"emailConfigs":[{"to":"a@example.com","from":"b@example.com","smarthost":"mail.example.com:25"}]`), "the mail server mail.example.com:25: "},
		{"email in plain text", receiver(`"emailConfigs":[{` + email + `,"requireTLS":false}]`), "requireTLS may only be true"},
		{"a header", receiver(`"emailConfigs":[{` + email + `,"headers":[{"key":"Subject","value":"{{ bad"}]}]`), "emailConfigs[].headers"},
		{"a template", receiver(`"slackConfigs":[{"apiURL":` + key("url") + `,"text":"{{ .ExternalURL }}"}]`), "slackConfigs[].text"},
		{"a template as the channel", receiver(`"slackConfigs":[{"apiURL":` + key("url") + `,"channel":"{{ .Status }}"}]`), "the name of a channel"},
		{"another server of PagerDuty", receiver(`"pagerdutyConfigs":[{"routingKey":` + key("url") + `,"url":"https://evil.example"}]`), "pagerdutyConfigs[].url"},
		{"a url and a Secret", receiver(`"webhookConfigs":[{` + hook + `,"urlSecret":` + key("url") + `}]`), "either url or urlSecret"},
		{"no url", receiver(`"webhookConfigs":[{}]`), "either url or urlSecret"},
		{"fewer than no alerts", receiver(`"webhookConfigs":[{` + hook + `,"maxAlerts":-1}]`), "maxAlerts"},

		// Sizes.
		{"many receivers", `{"route":{"receiver":"r0"},"receivers":[` + repeat(6, `{"name":"r#"}`) + `]}`, "at most 5 entries"},
		{"many of a kind", receiver(`"webhookConfigs":[` + repeat(3, `{`+hook+`}`) + `]`), "at most 2 configurations"},
		{"many routes", route(`"routes":[` + repeat(11, `{}`) + `]`), "at most 10 entries"},
		{"many matchers", route(`"matchers":[` + repeat(6, `{"name":"a#","value":"x"}`) + `]`), "matchers of a route"},
		{"a long matcher", route(`"routes":[{"matchers":[{"name":"a","value":"` + strings.Repeat("a", 201) + `"}]}]`), "matchers of a route"},
		{"a long address", receiver(`"webhookConfigs":[{"url":"https://hooks.example.com/` + strings.Repeat("a", 500) + `"}]`), "the host hooks.example.com: "},
	} {
		if got := try(of("proj-a", "case", c.spec)); got == "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: refused with %q, want %q", c.name, got, c.want)
		}
	}

	// The Secret, with what no rule can see: an address that is none.
	values := map[string]string{
		"url": "https://hooks.example.com/secret", "empty": "", "space": "  ", "lines": "a\nb", "binary": "\xff\xfe\x00", "brace": "https://a/{ {x{",
		"scheme": "ftp://a/b", "host": "https:///x", "percent": "https://a/%zz", "long": strings.Repeat("x", 1000),
	}
	secret := func(ns string, values map[string]string) map[string]any {
		data := map[string]any{}
		for k, v := range values {
			data[k] = base64.StdEncoding.EncodeToString([]byte(v))
		}
		return map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": alertsSecret, "namespace": ns}, "data": data}
	}
	for name, v := range map[string]map[string]string{
		"a long value": {"a": strings.Repeat("x", 1100)},
		"many keys":    {"0": "", "1": "", "2": "", "3": "", "4": "", "5": "", "6": "", "7": "", "8": "", "9": "", "10": ""},
	} {
		if got := try(secret("proj-a", v)); !strings.Contains(got, "at most 10 keys") {
			t.Errorf("a Secret with %s: refused with %q", name, got)
		}
	}
	// Alertmanager runs an address and a key as a template, which can fill its memory.
	for i := range 7 {
		o := secret("proj-a", map[string]string{"a": "b", "url": "https://a/"[:3+i] + "{{ .x }}"})
		if got := try(o); !strings.Contains(got, "may not have {{ in a value") {
			t.Errorf("a template after %d characters: refused with %q", 3+i, got)
		}
		delete(o, "data")
		o["stringData"] = map[string]any{"url": strings.Repeat("a", i) + "{{"}
		if got := try(o); !strings.Contains(got, "may not have {{ in a value") {
			t.Errorf("a template after %d characters of stringData: refused with %q", i, got)
		}
		// Bytes that end with one brace, and that begin with one in the next value.
		if got := try(secret("proj-a", map[string]string{"a": strings.Repeat("a", i) + "{", "b": "{" + strings.Repeat("\xff{", i)})); got != "" {
			t.Errorf("one brace after %d characters: refused with %q", i, got)
		}
	}
	good := []map[string]any{
		secret("proj-a", values),
		of("proj-a", "good", receiver(`"webhookConfigs":[{"url":"https://hooks.example.com/proj-a"}]`)),
		of("proj-b", "good", receiver(`"webhookConfigs":[{"url":"https://hooks.example.com/proj-b"}]`)),
		// One that asks for the alerts of another project.
		of("proj-a", "claim", `{"route":{"receiver":"team","matchers":[{"name":"namespace","value":"proj-b","matchType":"="}],"routes":[{"matchers":[{"name":"holos_project","value":"proj-b"}]}]},"receivers":[{"name":"team","webhookConfigs":[{"url":"https://hooks.example.com/claim"}]}]}`),
		// All that one may have, as long as it may be.
		of("proj-a", "full", `{"route":{"receiver":"r0","groupBy":["alertname"],"groupWait":"99h","groupInterval":"99m","repeatInterval":"7d","matchers":[`+
			repeat(5, `{"name":"l#","value":"`+strings.Repeat(`\\\"`, 66)+`","matchType":"!="}`)+`],"routes":[`+
			repeat(10, `{"receiver":"r1","groupBy":["alertname","a#"],"groupWait":"1s","matchers":[{"name":"a","value":"(","matchType":"="},{"name":"b","value":"warning|critical","matchType":"=~"},{"name":"c","value":"x","matchType":"!~"},{"name":"d"}]}`)+`]},"receivers":[`+
			repeat(5, `{"name":"r#","webhookConfigs":[{"url":"https://hooks2.example.com:8443/a%20b?c=1&d=$e","sendResolved":false,"maxAlerts":100,"httpConfig":{"authorization":{"type":"Bearer","credentials":`+key("lines")+`}}},{"urlSecret":`+key("url")+`}],"slackConfigs":[{"apiURL":`+key("url")+`,"channel":"#alerts","sendResolved":true}],"pagerdutyConfigs":[{"routingKey":`+key("url")+`,"severity":"critical"}],"emailConfigs":[{"to":"a@example.com, b@example.com","from":"c@example.com","smarthost":"smtp.example.com:587","authUsername":"a","authPassword":`+key("binary")+`,"requireTLS":true}]}`)+`]}`),
	}
	for _, k := range []string{"empty", "space", "lines", "binary", "brace", "scheme", "host", "percent", "long", "none"} {
		for i, c := range []string{
			`"webhookConfigs":[{"urlSecret":` + key(k) + `}]`, `"slackConfigs":[{"apiURL":` + key(k) + `}]`, `"pagerdutyConfigs":[{"routingKey":` + key(k) + `}]`,
			`"webhookConfigs":[{` + hook + `,"httpConfig":{"authorization":{"credentials":` + key(k) + `}}}]`, `"emailConfigs":[{` + email + `,"authUsername":"a","authPassword":` + key(k) + `}]`,
		} {
			good = append(good, of("proj-a", fmt.Sprintf("wrong-%s-%d", k, i), receiver(c)))
		}
	}
	// The operator reads no other Secret of the project, whatever it is told to.
	other := secret("proj-a", map[string]string{"password": "b"})
	meta(other)["name"] = "db-app"
	good = append(good, other)
	for _, o := range good {
		if code, msg := s.call("POST", objectPath(o, false), o, &ann, false); code != 201 {
			t.Errorf("the good %s: %d %s", objectKey(o), code, msg)
		}
	}
	if t.Failed() {
		return
	}

	for _, o := range objects {
		switch name := tstr(meta(o)["name"]); tstr(o["kind"]) {
		case "ServiceAccount", "ClusterRole", "ClusterRoleBinding", "Role", "RoleBinding", "ConfigMap":
			if strings.HasPrefix(name, projectAlerts) {
				s.create(o)
			}
		case "Alertmanager", "AlertmanagerConfig":
			s.create(o)
		}
	}
	class := tdig(findObject(objects, "Alertmanager", "projects"), "spec", "storage", "volumeClaimTemplate", "spec", "storageClassName")
	s.create(map[string]any{"apiVersion": "storage.k8s.io/v1", "kind": "StorageClass", "metadata": map[string]any{"name": class}, "provisioner": "none"})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": projectAlerts + "-tls", "namespace": projectMetrics}, "stringData": map[string]any{"tls.crt": "a", "tls.key": "b"}})
	container := tdig(findObject(objects, "Deployment", alertsOperator), "spec", "template", "spec", "containers").([]any)[0]
	bin, err := imageBinaryRetry(t, tstr(tdig(container, "image")), "prometheus-operator", "bin/operator")
	if err != nil {
		t.Fatal(err)
	}
	account := "system:serviceaccount:" + projectMetrics + ":" + alertsOperator
	as := identity{user: account, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	if code, _ := s.call("GET", "/api/v1/namespaces/proj-a/secrets/db-app", nil, &as, false); code != 403 {
		t.Errorf("the operator reads another Secret of the project: %d", code)
	}
	args := []string{"--apiserver=" + s.url, "--tls-insecure", "--as=" + account}
	for _, a := range strs(tdig(container, "args")) {
		if strings.HasPrefix(a, "--web.listen-address=") {
			a = fmt.Sprintf("--web.listen-address=127.0.0.1:%d", freePort(t))
		}
		args = append(args, a)
	}
	log := runProgram(t, "the operator", bin, args...)
	config, files := "", map[string]string{}
	waitFor(t, "the operator's configuration", func() bool {
		code, body := s.call("GET", "/api/v1/namespaces/"+projectMetrics+"/secrets/"+projectAlerts+"-generated", nil, nil, false)
		if code != 200 {
			return false
		}
		var generated struct{ Data map[string]string }
		if err := json.Unmarshal([]byte(body), &generated); err != nil {
			t.Fatal(err)
		}
		for k, v := range generated.Data {
			b, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(k, ".gz") {
				z, err := gzip.NewReader(bytes.NewReader(b))
				if err != nil {
					t.Fatal(err)
				}
				if b, err = io.ReadAll(z); err != nil {
					t.Fatal(err)
				}
				config = string(b)
				continue
			}
			files[k] = string(b)
		}
		return strings.Contains(config, "proj-a/full/r4") && strings.Contains(config, "proj-b/good/team")
	})
	if strings.Contains(log.String(), "forbidden") {
		t.Errorf("the operator lacks a right:\n%s", tail(log.String(), 20))
	}
	// A project sees in the status and in an Event that its object was not used.
	waitFor(t, "the status of the objects", func() bool {
		_, one := s.call("GET", "/apis/monitoring.coreos.com/v1alpha1/namespaces/proj-a/alertmanagerconfigs/good", nil, nil, false)
		_, two := s.call("GET", "/apis/monitoring.coreos.com/v1alpha1/namespaces/proj-a/alertmanagerconfigs/wrong-none-0", nil, nil, false)
		return strings.Contains(one, `"type":"Accepted"`) && strings.Contains(one, `"status":"True"`) && strings.Contains(two, `"status":"False"`)
	})

	// What each address got: the project of each alert, by the path of the request.
	var got sync.Map
	hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.Store(r.URL.Path+" "+string(b), true)
	}))
	t.Cleanup(hooks.Close)
	am := t.TempDir()
	for name, f := range files {
		if err := os.WriteFile(filepath.Join(am, name), []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	templates, _ := findObject(objects, "ConfigMap", projectAlerts+"-templates")["data"].(map[string]any)
	if err := os.WriteFile(filepath.Join(am, "projects.tmpl"), []byte(tstr(templates["projects.tmpl"])), 0o644); err != nil {
		t.Fatal(err)
	}
	var c map[string]any
	if err := yaml.Unmarshal([]byte(strings.NewReplacer("https://hooks.example.com", hooks.URL).Replace(config)), &c); err != nil {
		t.Fatal(err)
	}
	if n := len(strs(c["templates"])); n != 1 {
		t.Errorf("the configuration has %d templates, want the platform's", n)
	}
	c["templates"] = []string{filepath.Join(am, "projects.tmpl")}
	// Slack's and PagerDuty's texts go to the same place, to be read here.
	c["receivers"] = append(c["receivers"].([]any), map[string]any{
		"name":              "slack",
		"slack_configs":     []any{map[string]any{"api_url": hooks.URL + "/slack", "channel": "#a"}},
		"pagerduty_configs": []any{map[string]any{"routing_key": "a", "url": hooks.URL + "/pagerduty"}},
	})
	c["route"].(map[string]any)["group_wait"] = "0s"
	c["route"].(map[string]any)["routes"] = append([]any{map[string]any{"receiver": "slack", "continue": true}}, c["route"].(map[string]any)["routes"].([]any)...)
	data, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(am, "alertmanager.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	bin, err = imageBinaryRetry(t, tstr(tdig(findObject(objects, "Alertmanager", "projects"), "spec", "image")), "alertmanager", "usr/bin/alertmanager")
	if err != nil {
		t.Fatal(err)
	}
	address := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	runProgram(t, "Alertmanager", bin, "--config.file="+filepath.Join(am, "alertmanager.yaml"), "--storage.path="+filepath.Join(am, "data"), "--web.listen-address="+address, "--cluster.listen-address=", "--enable-feature=receiver-name-in-metrics", "--log.level=debug")
	waitFor(t, "Alertmanager", func() bool {
		res, err := http.Get("http://" + address + "/-/ready")
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 200
	})
	for _, p := range []string{"proj-a", "proj-b"} {
		res, err := http.Post("http://"+address+"/api/v2/alerts", "application/json", strings.NewReader(`[{"labels":{"alertname":"Down","namespace":"`+p+`","holos_project":"`+p+`"},"annotations":{"summary":"It is down <b>."}}]`))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatalf("Alertmanager took no alert: %s", res.Status)
		}
	}
	requests := func(path string) []string {
		var out []string
		got.Range(func(k, _ any) bool {
			if p, body, _ := strings.Cut(k.(string), " "); p == path {
				out = append(out, body)
			}
			return true
		})
		return out
	}
	waitFor(t, "the messages", func() bool {
		return len(requests("/proj-a")) > 0 && len(requests("/proj-b")) > 0 && len(requests("/slack")) == 2 && len(requests("/pagerduty")) == 2
	})
	for _, p := range []string{"proj-a", "proj-b"} {
		for _, body := range requests("/" + p) {
			var m struct {
				Alerts []struct{ Labels map[string]string }
			}
			if err := json.Unmarshal([]byte(body), &m); err != nil {
				t.Fatal(err)
			}
			for _, a := range m.Alerts {
				if a.Labels["namespace"] != p {
					t.Errorf("the receiver of %s got an alert of %s", p, a.Labels["namespace"])
				}
			}
		}
	}
	if n := len(requests("/claim")); n != 0 {
		t.Errorf("a receiver of proj-a got %d messages of proj-b", n)
	}
	// The metrics that say which messages failed, as the ScrapeConfig and the platform's
	// rules name them.
	res, err := http.Get("http://" + address + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	metrics, _ := io.ReadAll(res.Body)
	res.Body.Close()
	label := strs(tdig(tdig(findObject(objects, "ScrapeConfig", "alerts"), "spec", "metricRelabelings").([]any)[0], "sourceLabels"))
	for _, want := range []string{
		`alertmanager_notifications_total{integration="webhook",` + label[len(label)-1] + `="proj-a/good/team"}`,
		`alertmanager_notifications_failed_total{integration="webhook",reason="other",` + label[len(label)-1] + `="proj-a/good/team"}`,
		"alertmanager_dispatcher_aggregation_groups ", `alertmanager_alerts{state="active"} `, "alertmanager_config_last_reload_successful 1",
	} {
		if !strings.Contains(string(metrics), "\n"+want) {
			t.Errorf("Alertmanager has no metric %s", want)
		}
	}
	for _, path := range []string{"/slack", "/pagerduty"} {
		for _, body := range requests(path) {
			if !strings.Contains(body, "[FIRING] Down in proj-") || !strings.Contains(body, "on marina") || !strings.Contains(body, "/dashboards/project") || !strings.Contains(body, "It is down") {
				t.Errorf("the message to %s is %s", path, body)
			}
		}
	}
}

// repeat is n copies of a text with commas between, with its number for each #.
func repeat(n int, text string) string {
	var out []string
	for i := range n {
		out = append(out, strings.ReplaceAll(text, "#", fmt.Sprint(i)))
	}
	return strings.Join(out, ",")
}

// TestProjectDefaultAlerts runs the rules that every project has with promtool, on the
// metrics as they are in the Prometheus of the projects, once a minute.
func TestProjectDefaultAlerts(t *testing.T) {
	if os.Getenv(envtestVar) != "1" && os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 or %s=1 to run it, with the network", envtestVar, toolsVar)
	}
	objects := decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", projectMetrics))
	bin, err := imageBinaryRetry(t, tstr(tdig(findObject(objects, "Prometheus", "projects"), "spec", "image")), "prometheus", "usr/bin/promtool")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, v any) string {
		b, err := yaml.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
		return filepath.Join(dir, name)
	}
	write("rules.yaml", findObject(objects, "PrometheusRule", "every-project")["spec"])
	const up = `up{job="scrapeConfig/prometheus-projects/platform"}`
	const pod = `holos_project="a",pod="web-1",container="web"`
	const waiting = `kube_pod_container_status_waiting_reason{` + pod + `,reason="`
	const restarts = `kube_pod_container_status_restarts_total{` + pod + `}`
	const crashes = `ate_actor_crashes_total{holos_project="a",service_name="web",instance="r1",ate_actor_operation_name="unknown"}`
	all := []string{"ContainerCrashes", "PodCannotStart", "DeploymentHasTooFewPods", "StatefulSetHasTooFewPods", "AppCrashed", "PostgresHasNoNewBackup", "PostgresLogNotSaved"}
	const server = `{holos_project="a",server="db",pod="backups-1"}`
	const since, copied, archived = "postgres_backup_due_since_timestamp_seconds" + server, "postgres_backup_last_full_copy_timestamp_seconds" + server, "postgres_backup_log_archived" + server
	var tests []any
	for _, tc := range []struct {
		name   string
		series map[string]string
		at     string
		fires  string
	}{
		// A container that ends at once: Kubernetes waits 10 s, 20 s, 40 s and so on.
		{"a container that ends at once", map[string]string{waiting + `CrashLoopBackOff"}`: "_ 1x20", restarts: "0 2 3 4 5 5 5 5 6x20"}, "4m", "ContainerCrashes"},
		// It waits five minutes each time after a while, and runs in between.
		{"one that has crashed for long", map[string]string{waiting + `CrashLoopBackOff"}`: "1 1 1 1 _ _ 1 1 1 1 _ _ 1 1 1 1 _ _ 1", restarts: "50x20"}, "18m", "ContainerCrashes"},
		// One that needs more and more memory runs for a while, and Kubernetes never waits.
		{"one that crashes each 15 minutes", map[string]string{restarts: "0x14 1x14 2x14 3x14 4x14"}, "70m", "ContainerCrashes"},
		// Someone repaired the app, so another pod runs.
		{"one whose pod is gone", map[string]string{waiting + `CrashLoopBackOff"}`: "_ 1x8 _x40", restarts: "0 2 3 4 5 5 5 5 6 _x40"}, "16m", ""},
		{"one that started twice", map[string]string{waiting + `CrashLoopBackOff"}`: "1 _x20", restarts: "0 2x20"}, "8m", ""},
		{"one that crashed long ago", map[string]string{restarts: "9x30"}, "20m", ""},
		// The two reasons of an image take turns.
		{"an image that is not there", map[string]string{waiting + `ErrImagePull"}`: "1 _ 1 _ 1 _ 1 _ 1", waiting + `ImagePullBackOff"}`: "_ 1 _ 1 _ 1 _ 1 _"}, "6m", "PodCannotStart"},
		{"a pod with no node", map[string]string{`kube_pod_status_phase{holos_project="a",pod="web-1",phase="Pending"}`: "1x20", `kube_pod_status_phase{holos_project="a",pod="web-1",phase="Running"}`: "0x20"}, "6m", "PodCannotStart"},
		{"a pod that starts", map[string]string{waiting + `ContainerCreating"}`: "1 1", `kube_pod_status_phase{holos_project="a",pod="web-1",phase="Pending"}`: "1 1 0x20"}, "8m", ""},
		{"pods that are refused", map[string]string{`kube_deployment_spec_replicas{holos_project="a",deployment="web"}`: "2x20", `kube_deployment_status_replicas{holos_project="a",deployment="web"}`: "1x20"}, "6m", "DeploymentHasTooFewPods"},
		{"pods of a StatefulSet that are refused", map[string]string{`kube_statefulset_replicas{holos_project="a",statefulset="db"}`: "2x20", `kube_statefulset_status_replicas{holos_project="a",statefulset="db"}`: "1x20"}, "6m", "StatefulSetHasTooFewPods"},
		// The first crash makes the series.
		{"the first crash of an app", map[string]string{up: "1x40", crashes: "_x20 1x20"}, "21m", "AppCrashed"},
		{"the first crash, ten minutes later", map[string]string{up: "1x40", crashes: "_x19 1x20"}, "32m", ""},
		{"one more crash", map[string]string{up: "1x40", crashes: "1x20 2x20"}, "22m", "AppCrashed"},
		{"old crashes, after the metrics were gone", map[string]string{up: "_x20 1x20", crashes: "_x20 4x20"}, "22m", ""},
		{"old crashes, after the metrics failed", map[string]string{up: "0x20 1x20", crashes: "_x20 4x20"}, "22m", ""},
		// The clock starts at 0, which is when each server is made.
		{"a server that is backed up", map[string]string{since: "1x3000", copied: "0x5 300x1400 86700x1600", archived: "0x3 1x3000"}, "49h", ""},
		{"a copy that is an hour late", map[string]string{since: "1x3000", copied: "300x3000", archived: "1x3000"}, "25h", ""},
		{"a copy that did not come", map[string]string{since: "1x3000", copied: "300x3000", archived: "1x3000"}, "26h30m", "PostgresHasNoNewBackup"},
		{"a backup that never started", map[string]string{since: "1x3000", copied: "0x3000"}, "75m", "PostgresHasNoNewBackup"},
		{"a new server", map[string]string{since: "1x3000", copied: "0x3000", archived: "0x10 1x3000"}, "55m", ""},
		{"copies that somebody deleted", map[string]string{since: "1x3000", copied: "300x200 0x3000", archived: "1x3000"}, "4h", "PostgresHasNoNewBackup"},
		{"a log that does not arrive", map[string]string{since: "1x3000", copied: "300x3000", archived: "1x60 0x3000"}, "80m", "PostgresLogNotSaved"},
	} {
		var series, alerts []any
		for s, v := range tc.series {
			series = append(series, map[string]any{"series": s, "values": v})
		}
		for _, a := range all {
			// Only whether it fires and for whom.
			var want []any
			if a == tc.fires {
				want = append(want, map[string]any{"labels": `{holos_project="a"}`, "value": 1})
			}
			alerts = append(alerts, map[string]any{"expr": `count by (holos_project) (ALERTS{alertname="` + a + `",alertstate="firing"})`, "eval_time": tc.at, "exp_samples": want})
		}
		tests = append(tests, map[string]any{"name": tc.name, "interval": "1m", "input_series": series, "promql_expr_test": alerts})
	}
	// A project that sends series of these names has at most 20 alerts of a rule, and
	// the others keep theirs.
	many := []any{map[string]any{"series": `kube_pod_status_phase{holos_project="b",pod="web-1",phase="Pending"}`, "values": "1x20"}}
	for i := range 50 {
		many = append(many, map[string]any{"series": fmt.Sprintf(`kube_pod_status_phase{holos_project="a",pod="f%d",phase="Pending"}`, i), "values": "1x20"})
	}
	tests = append(tests, map[string]any{"name": "many pods", "interval": "1m", "input_series": many, "promql_expr_test": []any{map[string]any{
		"expr": `count by (holos_project) (ALERTS{alertstate="firing",holos_project!=""})`, "eval_time": "10m",
		"exp_samples": []any{map[string]any{"labels": `{holos_project="a"}`, "value": 20}, map[string]any{"labels": `{holos_project="b"}`, "value": 1}},
	}}})
	// The platform hears of a receiver that gets nothing, also while another's works.
	write("platform.yaml", findObject(objects, "PrometheusRule", projectAlerts)["spec"])
	sent := func(name, receiver, values string) any {
		return map[string]any{"series": `alertmanager_notifications_` + name + `{job="` + projectAlerts + `",integration="webhook",receiver_name="` + receiver + `"}`, "values": values}
	}
	tests = append(tests, map[string]any{"name": "messages that fail", "interval": "1m", "input_series": []any{
		sent("total", "a/team/hook", "0+1x200"), sent("failed_total", "a/team/hook", "0+1x200"), sent("total", "b/team/hook", "0+1x200"), sent("failed_total", "b/team/hook", "0x200"),
	}, "promql_expr_test": []any{map[string]any{
		"expr": `count by (receiver_name) (ALERTS{alertname="ProjectAlertsNotSent",alertstate="firing"})`, "eval_time": "150m",
		"exp_samples": []any{map[string]any{"labels": `{receiver_name="a/team/hook"}`, "value": 1}},
	}}})
	// So does the platform of the backups, with the same expressions, and of the program
	// that says how they stand.
	files := []string{"rules.yaml", "platform.yaml"}
	if os.Getenv(toolsVar) == "1" {
		cmd := exec.Command("cue", "export", "-t", "clusterName=marina", "./components/cloudnative-pg", "-e", `Capabilities.backups.resources.PrometheusRule["capabilities-backups"].spec`, "--out", "yaml")
		cmd.Dir = module(t, nil)
		b, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "backups.yaml"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, "backups.yaml")
		const theirs = `{namespace="a",server="db"}`
		firing := func(series map[string]string, at string, want ...string) any {
			var in, out []any
			for s, v := range series {
				in = append(in, map[string]any{"series": s, "values": v})
			}
			for _, a := range want {
				out = append(out, map[string]any{"labels": a, "value": 1})
			}
			return map[string]any{"name": "backups", "interval": "1m", "input_series": in, "promql_expr_test": []any{map[string]any{
				"expr": `count by (alertname, namespace, server) (ALERTS{alertname=~"ProjectBackup.*",alertstate="firing"})`, "eval_time": at, "exp_samples": out,
			}}}
		}
		const program = `up{job="capabilities-backups/capabilities-backups"}`
		tests = append(tests,
			firing(map[string]string{program: "1x3000", "postgres_backup_due_since_timestamp_seconds" + theirs: "1x3000", "postgres_backup_last_full_copy_timestamp_seconds" + theirs: "300x3000", "postgres_backup_log_archived" + theirs: "1x3000"}, "20h"),
			firing(map[string]string{program: "1x3000", "postgres_backup_due_since_timestamp_seconds" + theirs: "1x3000", "postgres_backup_last_full_copy_timestamp_seconds" + theirs: "0x3000", "postgres_backup_log_archived" + theirs: "0x3000", `postgres_backup_look_failed{namespace="b"}`: "1x3000"}, "2h",
				`{alertname="ProjectBackupMissing",namespace="a",server="db"}`, `{alertname="ProjectBackupLogNotArchived",namespace="a",server="db"}`, `{alertname="ProjectBackupLookFailed",namespace="b"}`),
			firing(map[string]string{program: "1x10 0x3000"}, "1h", `{alertname="ProjectBackupsDown"}`),
		)
	}
	out, err := exec.Command(bin, "test", "rules", write("tests.yaml", map[string]any{"rule_files": files, "evaluation_interval": "1m", "tests": tests})).CombinedOutput()
	if err != nil {
		t.Errorf("%v:\n%s", err, out)
	}
}
