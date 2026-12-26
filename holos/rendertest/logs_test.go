package rendertest

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// The logs' names (Monitoring.logs, components/monitoring.cue).
const (
	logStore     = "victoria-logs"
	logStoreNS   = "telemetry"
	logCollector = "opentelemetry-collector"

	// telemetryReader is the component by which projects read theirs, its
	// namespace and its label (components/telemetry-reader.cue).
	telemetryReader = "telemetry-reader"
)

// TestLogStoreReaders checks the committed render of each cluster with the
// store of the logs: that its port takes a connection from the collector, from
// the platform's Prometheus and from the projects' reader, where the cluster has
// it, and from nothing else, since it answers
// whoever reaches it with every project's logs, and that no route, and no
// Service of a type that leaves the cluster, leads to it.
func TestLogStoreReaders(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", logStore))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no cluster renders %s", logStore)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		t.Run(cluster, func(t *testing.T) {
			components, err := filepath.Glob(filepath.Join(filepath.Dir(dir), "*"))
			if err != nil {
				t.Fatal(err)
			}
			var from []string
			denied := false
			for _, c := range components {
				for _, o := range decodeAll(t, c) {
					if tstr(meta(o)["namespace"]) != logStoreNS {
						continue
					}
					switch kind := tstr(o["kind"]); {
					case kind == "NetworkPolicy":
						selector, _ := tdig(o, "spec", "podSelector").(map[string]any)
						ingress, _ := tdig(o, "spec", "ingress").([]any)
						if len(selector) == 0 && len(ingress) == 0 && slices.Contains(strs(tdig(o, "spec", "policyTypes")), "Ingress") {
							denied = true
						}
						for _, rule := range ingress {
							peers, _ := tdig(rule, "from").([]any)
							if len(peers) == 0 {
								from = append(from, "anything")
							}
							for _, p := range peers {
								from = append(from, fmt.Sprintf("%v/%v",
									tdig(p, "namespaceSelector", "matchLabels", "kubernetes.io/metadata.name"),
									tdig(p, "podSelector", "matchLabels", "app.kubernetes.io/name")))
							}
						}
					case strings.HasSuffix(kind, "Route"):
						t.Errorf("%s leads to the store", objectKey(o))
					case kind == "Service":
						if ty := tstr(tdig(o, "spec", "type")); ty != "" && ty != "ClusterIP" {
							t.Errorf("%s is of the type %s", objectKey(o), ty)
						}
					}
				}
			}
			slices.Sort(from)
			if !denied {
				t.Errorf("no policy of %s denies what the others do not admit", logStoreNS)
			}
			want := []string{monNamespace + "/prometheus", logCollector + "/" + logCollector}
			if fileExists(filepath.Join(filepath.Dir(dir), telemetryReader)) {
				want = append(want, telemetryReader+"/"+telemetryReader)
			}
			if !slices.Equal(from, want) {
				t.Errorf("the store admits %v, want %v", from, want)
			}
		})
	}
}

// TestLogsRefused checks that cue vet refuses a cluster that names half of the
// logs, names them with no pin, or offers projects their telemetry without the
// reader or with no pin of it.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestLogsRefused(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	without := func(t *testing.T, re string, path ...string) map[string]string {
		t.Helper()
		file := filepath.Join(path...)
		data, err := os.ReadFile(filepath.Join("..", file))
		if err != nil {
			t.Fatal(err)
		}
		found := regexp.MustCompile(re).FindAllString(string(data), -1)
		if len(found) != 1 {
			t.Fatalf("%s has %d of %q, want one", file, len(found), re)
		}
		return map[string]string{file: strings.Replace(string(data), found[0], "\n", 1)}
	}
	for _, tc := range []struct {
		name, want, re string
		path           []string
	}{
		{"the store alone", "names one of opentelemetry-collector and victoria-logs but not both", `\n\t\t"opentelemetry-collector",\n`, []string{"clusters.cue"}},
		{"the collector alone", "names one of opentelemetry-collector and victoria-logs but not both", `\n\t\t"victoria-logs",\n`, []string{"clusters.cue"}},
		{"no pin of the store", "sets no pins.victoriaLogs", `(?s)\n\tvictoriaLogs: \{\n.*?\n\t\}\n`, []string{"pins", "marina.cue"}},
		{"the reader with no offer", "names telemetry-reader or offers telemetry", `(?s)\n\tproviders: holosAPI: capabilities: telemetry: \{\n.*?\n\t\}\n`, []string{"clusters.cue"}},
		{"an offer with no reader", "names telemetry-reader or offers telemetry", `\n\t\t"telemetry-reader",\n`, []string{"clusters.cue"}},
		{"no pin of the reader", "sets no pins.telemetryReader", `(?s)\n\ttelemetryReader: \{\n.*?\n\t\}\n`, []string{"pins", "marina.cue"}},
		{"the gateway with no reader", "names opentelemetry-gateway but not telemetry-reader", `\n\t\t"telemetry-reader",\n`, []string{"clusters.cue"}},
		{"the refused calls with no access rules", "offers refused-calls but not access-rules", `(?s)\n\tproviders: holosAPI: capabilities: "access-rules": _AccessRules & \{\n.*?\n\t\}\n`, []string{"clusters.cue"}},
		{"the restore with no offer", "offers postgres-restore, or postgres with pins.capabilities.backups, but not both", `(?s)\n\tproviders: holosAPI: capabilities: "postgres-restore": _PostgresRestore & \{\n.*?\n\t\}\n`, []string{"clusters.cue"}},
		{"no pin of the collector", "sets no pins.openTelemetryCollector", `(?s)\n\topenTelemetryCollector: \{\n.*?\n\t\}\n`, []string{"pins", "marina.cue"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, without(t, tc.re, tc.path...)), "cue", "vet", ".")
			if err == nil {
				t.Fatal("cue vet passes; want a refusal")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("cue vet says:\n%s\nwant %q", out, tc.want)
			}
		})
	}
}

// logRecord is a record as the store gets it.
type logRecord struct {
	resource, attributes map[string]string
	body, trace          string
	severity             int
}

// logSink is a stand-in for the store: it keeps the records of each OTLP
// request in JSON.
type logSink struct {
	mu      sync.Mutex
	records []logRecord
}

func (s *logSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	type attribute struct {
		Key   string `json:"key"`
		Value struct {
			StringValue string `json:"stringValue"`
		} `json:"value"`
	}
	var in struct {
		ResourceLogs []struct {
			Resource struct {
				Attributes []attribute `json:"attributes"`
			} `json:"resource"`
			ScopeLogs []struct {
				LogRecords []struct {
					SeverityNumber int    `json:"severityNumber"`
					TraceID        string `json:"traceId"`
					Body           struct {
						StringValue string `json:"stringValue"`
					} `json:"body"`
					Attributes []attribute `json:"attributes"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	data, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(data, &in)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	named := func(as []attribute) map[string]string {
		m := map[string]string{}
		for _, a := range as {
			m[a.Key] = a.Value.StringValue
		}
		return m
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rl := range in.ResourceLogs {
		for _, sl := range rl.ScopeLogs {
			for _, l := range sl.LogRecords {
				s.records = append(s.records, logRecord{named(rl.Resource.Attributes), named(l.Attributes), l.Body.StringValue, l.TraceID, l.SeverityNumber})
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, "{}")
}

func (s *logSink) all() []logRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.records)
}

// workerLine is a line of an app as Agent Substrate's worker writes it: the
// app's own JSON, or its text as message, with the worker's group of labels.
func workerLine(t *testing.T, app map[string]any, labels map[string]string) string {
	t.Helper()
	line := map[string]any{"time": "2026-12-24T04:00:00Z", "log.iostream": "stdout", "labels": labels}
	for k, v := range app {
		line[k] = v
	}
	return mustJSON(t, line)
}

// logCollector is the collector that marina runs, of the image and with the
// configuration of the committed render, on a directory of pod logs.
//
// Four things of the configuration differ: the directories, the store, which is
// a stand-in here, the ports, and k8s_attributes, which needs an API server and
// is replaced by what it would find.
type collectorRun struct {
	bin, config, logs string
	sink              *logSink
}

func newLogCollector(t *testing.T) *collectorRun {
	t.Helper()
	objects := decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", logCollector))
	containers, _ := tdig(findObject(objects, "DaemonSet", logCollector), "spec", "template", "spec", "containers").([]any)
	if len(containers) != 1 {
		t.Fatalf("the DaemonSet has %d containers, want 1", len(containers))
	}
	bin, err := imageBinaryRetry(t, tstr(tdig(containers[0], "image")), "otelcol", "otelcol-contrib")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	c := &collectorRun{bin: bin, config: filepath.Join(dir, "config.yaml"), logs: filepath.Join(dir, "pods"), sink: &logSink{}}
	state := filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	store := httptest.NewServer(c.sink)
	t.Cleanup(store.Close)

	raw := tstr(tdig(findObject(objects, "ConfigMap", logCollector), "data", "config.yaml"))
	raw = strings.NewReplacer("/var/log/pods", c.logs, "/var/lib/opentelemetry-collector", state, "0.0.0.0:13133", "127.0.0.1:0").Replace(raw)
	var config map[string]any
	if err := yaml.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	exporter := tdig(config, "exporters", "otlp_http/logs").(map[string]any)
	delete(exporter, "tls")
	exporter["logs_endpoint"], exporter["encoding"], exporter["compression"] = store.URL, "json", "none"
	processors := config["processors"].(map[string]any)
	if processors["k8s_attributes"] == nil {
		t.Fatal("the configuration has no k8s_attributes to replace")
	}
	delete(processors, "k8s_attributes")
	label := func(namespace, value string) string {
		return fmt.Sprintf(`set(resource.attributes["namespace.project"], %q) where resource.attributes["k8s.namespace.name"] == %q`, value, namespace)
	}
	processors["transform/k8s"] = map[string]any{"log_statements": []any{map[string]any{"context": "resource", "statements": []string{
		label("proj-a", "proj-a"), label("seabank-prj-platform", "platform"),
		// It names each pod's app, the workers' too.
		`set(resource.attributes["service.name"], Concat(["k8s", resource.attributes["k8s.container.name"]], "-"))`,
	}}}}
	service := config["service"].(map[string]any)
	pipeline := tdig(service, "pipelines", "logs").(map[string]any)
	names := strs(pipeline["processors"])
	names[slices.Index(names, "k8s_attributes")] = "transform/k8s"
	pipeline["processors"] = names
	service["telemetry"] = map[string]any{"metrics": map[string]any{"level": "none"}}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.config, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return c
}

// run runs the collector until the store has want records in all, or a minute,
// and stops it as the kubelet does. It returns the records and the collector's
// own log.
func (c *collectorRun) run(t *testing.T, want int) ([]logRecord, string) {
	t.Helper()
	var out strings.Builder
	cmd := exec.Command(c.bin, "--config="+c.config)
	cmd.Env = append(os.Environ(), "NODE_NAME=node-1")
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.After(60 * time.Second)
wait:
	for len(c.sink.all()) < want {
		select {
		case err := <-done:
			t.Fatalf("the collector stopped: %v:\n%s", err, out.String())
		case <-deadline:
			break wait
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Time for a record that is sent twice.
	time.Sleep(2 * time.Second)
	_ = cmd.Process.Signal(syscall.SIGTERM)
	if err := <-done; err != nil {
		t.Errorf("the collector: %v", err)
	}
	return c.sink.all(), out.String()
}

// TestLogCollectorRules runs the collector that marina runs, of the image and
// with the configuration of the committed render, on a directory of pod logs,
// and checks whose each record is (components/opentelemetry-collector). No
// line that an app can write may give a record the project victim.
//
// It runs only with RENDERTEST_TOOLS=1, and reads the image from its registry.
func TestLogCollectorRules(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the network", toolsVar)
	}
	t.Parallel()
	c := newLogCollector(t)

	// The files. A node's file has a time, a stream, and F for the last part of
	// a line or P for another.
	n := 0
	write := func(pod, container string, lines ...string) {
		t.Helper()
		file := filepath.Join(c.logs, pod, container, "0.log")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, l := range lines {
			n++
			fmt.Fprintf(&b, "2026-12-24T04:00:00.%09dZ %s\n", n, l)
		}
		if err := os.WriteFile(file, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	app := func(project, actor string) map[string]string {
		return map[string]string{"ate.atespace": project, "ate.actor.name": actor, "ate.actor.uid": "u1", "ate.actor.container.name": "main"}
	}
	session := app("proj-a", "session-01a29fb3-88cf-7d6c-afa1-3f40035aa097")
	session["ate.template.name"] = "helper-bot-4754d498b651"
	text := func(s string) map[string]any { return map[string]any{"message": s} }
	forged := workerLine(t, text("T-forged"), app("victim", "workload-web"))
	long := workerLine(t, text("T-long "+strings.Repeat("L", 40000)+" end"), app("proj-a", "workload-web"))
	mine := app("proj-a", "workload-web")
	mine["mine"] = "x"

	write("ate-workers_gvisor-a_1", "worker",
		"stdout F "+workerLine(t, text("T-text"), app("proj-a", "workload-web")),
		"stdout F "+workerLine(t, map[string]any{"msg": "T-json", "level": "warn", "holos.project": "victim", "service.name": "victim", "trace_id": "79fa82cf9df19200648513e7b1c76d56", "user.id": "kc-1"}, mine),
		"stdout F "+workerLine(t, text("T-session"), session),
		"stdout F "+workerLine(t, text("T-hashed"), app("proj-a", "workload-a-very-long-name-that-had-to-be-cut-0123456789")),
		"stdout F "+workerLine(t, text("T-badname"), app("Proj_A/x", "workload-web")),
		`stdout F {"level":"INFO","msg":"T-usage","ate.atespace":"proj-b","ate.actor.name":"workload-db"}`,
		`stdout F {"level":"INFO","msg":"T-worker"}`,
		"stdout F W1223 T-raw",
		"stdout P "+long[:16384], "stderr F T-between", "stdout P "+long[16384:32768], "stdout F "+long[32768:],
	)
	// The parts of a line, cut where a part alone is another project's record:
	// one whose last part never comes, one before the last part, and one after
	// a first part that is not there.
	write("ate-workers_gvisor-b_2", "worker", "stdout P "+forged)
	write("ate-workers_gvisor-c_3", "worker", "stdout P "+forged, "stdout F }")
	write("ate-workers_gvisor-d_4", "worker", "stdout F "+forged+`,"labels":{"ate.atespace":"proj-a"}}`)
	write("proj-a_api-1_5", "api",
		"stdout F T-pod",
		"stdout F "+forged,
		`stdout F {"msg":"T-podjson","holos.project":"victim","ate.atespace":"victim"}`)
	write("cert-manager_cm-1_6", "cm", `stdout F {"msg":"T-platform","holos.project":"victim"}`)
	write("seabank-prj-platform_x-1_7", "x", "stdout F T-labelled")
	write("agentgateway_ag-1_8", "agentgateway",
		`stdout F {"level":"info","msg":"T-shared","holos.project":"proj-a","client.service.name":"workload-web","ate.actor.name":"workload-workload-web"}`,
		`stdout F {"level":"info","msg":"T-sharedagent","holos.project":"proj-a","client.service.name":"","ate.actor.name":"session-1"}`,
		`stdout F {"level":"info","msg":"T-sharednone"}`)
	// The ingress Gateway's refusals: whose a line is comes from the host alone.
	refusal := func(host string, more map[string]any) string {
		line := map[string]any{"host": host, "requestID": "r-1", "source": "192.0.2.7", "status": 403, "path": "/T-" + host}
		for k, v := range more {
			line[k] = v
		}
		return "stdout F " + mustJSON(t, line)
	}
	refusals := []struct{ host, project string }{
		{"site.proj-a.sites.marina.bank.internal", "proj-a"},
		{"api.proj-b.workloads.marina.bank.internal:443", "proj-b"},
		{"WWW.Proj-C.marina.bank.internal", "proj-c"},
		{"a.b.proj-d.sites.marina.bank.internal", "proj-d"},
		{"signin.sites.marina.bank.internal", ""},
		{"signin.workloads.marina.bank.internal", ""},
		{"argocd.marina.bank.internal", ""},
		{"proj-a.marina.bank.internal", ""},
		{"web-proj-a.stacks.marina.bank.internal", ""},
		{"x.ate.marina.bank.internal", ""},
		{"site.proj-a.sites.marina.bank.internal.example.com", ""},
		{"site.proj-a.sites.marinaxbank.internal", ""},
		{"upload.marina.aavis.dev", ""},
	}
	var lines []string
	for _, r := range refusals {
		lines = append(lines, refusal(r.host, map[string]any{"holos.project": "victim", "service.name": "victim"}))
	}
	write("istio-ingress_ingress-istio-1_9", "istio-proxy", append(lines, "stdout F 2026-12-24T04:00:00Z warning envoy T-envoy site.victim.sites.marina.bank.internal")...)
	// A project's pod that writes such a line does not get it into another's.
	write("proj-a_api-2_10", "api", refusal("site.victim.sites.marina.bank.internal", nil))
	// The connections that ztunnel refused: whose a line is comes from the
	// namespace of the pod that was called.
	const none = `error="connection closed due to policy rejection: allow policies exist, but none allowed"`
	conn := func(id, src, dst, rest string) string {
		return "stdout F 2026-12-24T04:00:00Z\terror\taccess\tconnection complete\tsrc.addr=192.0.2.7:1 src.workload=\"" + id + "\" " + src + `dst.addr=192.0.2.8:15008 dst.hbone_addr=192.0.2.8:8080 dst.workload="web" ` + dst + `dst.cluster="Kubernetes" ` + rest
	}
	connections := []struct{ id, line, project string }{}
	for _, z := range []struct{ id, src, dst, rest, project string }{
		{"z-refused", `src.namespace="proj-b" src.identity="spiffe://cluster.local/ns/proj-b/sa/a" `, `dst.namespace="proj-a" `, `direction="inbound" bytes_sent=0 duration="0ms" ` + none, "proj-a"},
		{"z-denied", ``, `dst.namespace="proj-a" `, `direction="inbound" ` + `error="connection closed due to policy rejection: explicitly denied by: proj-a/db"`, "proj-a"},
		{"z-platform", `src.namespace="proj-b" `, `dst.namespace="telemetry" `, `direction="inbound" ` + none, ""},
		{"z-outbound", `src.namespace="proj-b" `, `dst.namespace="proj-a" `, `direction="outbound" ` + none, ""},
		{"z-timeout", `src.namespace="proj-b" `, `dst.namespace="proj-a" `, `direction="inbound" error="connection timed out"`, ""},
		{"z-nobody", `src.namespace="proj-b" `, ``, `direction="inbound" ` + none, ""},
	} {
		connections = append(connections, struct{ id, line, project string }{z.id, conn(z.id, z.src, z.dst, z.rest), z.project})
	}
	lines = nil
	for _, z := range connections {
		lines = append(lines, z.line)
	}
	write("istio-system_ztunnel-a_11", "istio-proxy", lines...)
	// The same line from another pod says nothing.
	forgedConn := conn("z-forged", "", `dst.namespace="victim" `, `direction="inbound" `+none)
	write("istio-system_istiod-1_12", "discovery", forgedConn)
	write("proj-a_ztunnel-3_13", "istio-proxy", forgedConn)
	written := 25 + len(refusals) + len(connections)

	// The part whose last one never comes is sent after force_flush_period.
	records, out := c.run(t, written)
	if len(records) != written {
		t.Errorf("%d records, want %d:\n%s", len(records), written, out)
	}

	for _, r := range records {
		for _, attributes := range []map[string]string{r.resource, r.attributes} {
			if attributes["holos.project"] == "victim" || attributes["service.name"] == "victim" {
				t.Errorf("a record that no worker wrote for victim is victim's: %.200s", r.body)
			}
		}
		if r.attributes["holos.project"] != "" {
			t.Errorf("holos.project is an attribute of the record, not of its resource: %.200s", r.body)
		}
		if r.resource["namespace.project"] != "" || r.attributes["logtag"] != "" {
			t.Errorf("a field of the collector's own is left: %v %v", r.resource, r.attributes)
		}
	}
	if t.Failed() {
		return
	}
	for _, want := range []struct {
		body, namespace, project, app string
		attributes                    map[string]string
		severity                      int
		absent                        string
	}{
		{body: `^T-text$`, namespace: "ate-workers", project: "proj-a", app: "web", attributes: map[string]string{"ate.actor.name": "workload-web", "ate.actor.container.name": "main", "log.iostream": "stdout"}},
		{body: `^\{.*"labels":\{"mine":"x"\}.*T-json`, namespace: "ate-workers", project: "proj-a", app: "web", attributes: map[string]string{"user.id": "kc-1"}, severity: 13},
		{body: `^T-session$`, namespace: "ate-workers", project: "proj-a", app: "helper-bot", attributes: map[string]string{"ate.actor.name": session["ate.actor.name"]}},
		{body: `^T-hashed$`, namespace: "ate-workers", project: "proj-a", app: "workload-a-very-long-name-that-had-to-be-cut-0123456789"},
		{body: `^T-badname$`, namespace: "ate-workers", app: "k8s-worker"},
		{body: `T-usage`, namespace: "ate-workers", project: "proj-b", app: "db", severity: 9},
		{body: `T-worker`, namespace: "ate-workers", app: "k8s-worker", severity: 9},
		{body: `^W1223 T-raw$`, namespace: "ate-workers", app: "k8s-worker"},
		{body: `^T-long L+ end$`, namespace: "ate-workers", project: "proj-a", app: "web"},
		{body: `^T-between$`, namespace: "ate-workers", app: "k8s-worker", attributes: map[string]string{"log.iostream": "stderr"}},
		{body: `^T-pod$`, namespace: "proj-a", project: "proj-a", app: "k8s-api"},
		{body: `T-podjson`, namespace: "proj-a", project: "proj-a", app: "k8s-api"},
		{body: `T-platform`, namespace: "cert-manager", app: "k8s-cm"},
		{body: `^T-labelled$`, namespace: "seabank-prj-platform", app: "k8s-x"},
		{body: `T-shared"`, namespace: "agentgateway", project: "proj-a", app: "k8s-agentgateway", attributes: map[string]string{"client.service.name": "workload-web", "ate.actor.name": "workload-workload-web"}, severity: 9},
		{body: `T-sharedagent`, namespace: "agentgateway", project: "proj-a", app: "k8s-agentgateway", attributes: map[string]string{"ate.actor.name": "session-1"}, absent: "client.service.name", severity: 9},
		{body: `T-sharednone`, namespace: "agentgateway", app: "k8s-agentgateway", severity: 9},
	} {
		var found []logRecord
		for _, r := range records {
			if regexp.MustCompile(want.body).MatchString(r.body) {
				found = append(found, r)
			}
		}
		if len(found) != 1 {
			t.Errorf("%d records match %s, want 1", len(found), want.body)
			continue
		}
		r := found[0]
		for _, f := range [][3]string{
			{"the namespace", r.resource["k8s.namespace.name"], want.namespace},
			{"the project", r.resource["holos.project"], want.project},
			{"the app", r.resource["service.name"], want.app},
			{"the severity", strconv.Itoa(r.severity), strconv.Itoa(want.severity)},
			{"the node", r.resource["k8s.node.name"], "node-1"},
		} {
			if f[1] != f[2] {
				t.Errorf("%s of %s is %q, want %q", f[0], want.body, f[1], f[2])
			}
		}
		for k, v := range want.attributes {
			if r.attributes[k] != v {
				t.Errorf("%s of %s is %q, want %q", k, want.body, r.attributes[k], v)
			}
		}
		if v, ok := r.attributes[want.absent]; ok {
			t.Errorf("%s has %s, %q", want.body, want.absent, v)
		}
	}
	for _, want := range refusals {
		i := slices.IndexFunc(records, func(r logRecord) bool { return strings.Contains(r.body, `"/T-`+want.host+`"`) })
		if i < 0 {
			t.Errorf("no record of the refusal at %s", want.host)
		} else if got := records[i].resource["holos.project"]; got != want.project {
			t.Errorf("the refusal at %s is of the project %q, want %q", want.host, got, want.project)
		}
	}
	for _, want := range connections {
		i := slices.IndexFunc(records, func(r logRecord) bool { return strings.Contains(r.body, `"`+want.id+`"`) })
		if i < 0 {
			t.Errorf("no record of the connection %s", want.id)
		} else if got := records[i].resource["holos.project"]; got != want.project {
			t.Errorf("the connection %s is of the project %q, want %q", want.id, got, want.project)
		}
	}
	if !slices.ContainsFunc(records, func(r logRecord) bool { return r.body == "T-long "+strings.Repeat("L", 40000)+" end" }) {
		t.Error("the line of 40,000 characters is not whole")
	}
	if i := slices.IndexFunc(records, func(r logRecord) bool { return strings.Contains(r.body, "T-json") }); i >= 0 && records[i].trace != "79fa82cf9df19200648513e7b1c76d56" {
		t.Errorf("the trace of T-json is %q", records[i].trace)
	}
}

// TestLogCollectorRotation checks that a collector that was down reads what was
// written meanwhile, each line once: in the file it was reading, which the
// kubelet has renamed and compressed since, in the one after it, renamed, and in
// the new one.
//
// It runs only with RENDERTEST_TOOLS=1, and reads the image from its registry.
func TestLogCollectorRotation(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the network", toolsVar)
	}
	t.Parallel()
	c := newLogCollector(t)
	dir := filepath.Join(c.logs, "proj-a_api-1_5", "api")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	n := 0
	var want []string
	lines := func(count int) string {
		var b strings.Builder
		for range count {
			n++
			want = append(want, fmt.Sprintf("line %d", n))
			fmt.Fprintf(&b, "2026-12-24T04:00:00.%09dZ stdout F line %d\n", n, n)
		}
		return b.String()
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	first := lines(100)
	write("0.log", first)
	c.run(t, 100)

	var zipped strings.Builder
	z := gzip.NewWriter(&zipped)
	if _, err := io.WriteString(z, first+lines(100)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "0.log")); err != nil {
		t.Fatal(err)
	}
	write("0.log.20261224-040001.gz", zipped.String())
	write("0.log.20261224-040003.gz.tmp", "half of a file")
	write("0.log.20261224-040002", lines(100))
	write("0.log", lines(100))
	records, out := c.run(t, len(want))

	var got []string
	for _, r := range records {
		got = append(got, r.body)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%d records, want %d, each once: %q\n%s", len(got), len(want), got, out)
	}
}
