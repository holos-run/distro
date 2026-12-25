package rendertest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// telemetryGateway is the door by which projects send their metrics and traces
// (Monitoring.gateway, components/monitoring.cue).
const telemetryGateway = "opentelemetry-gateway"

// issuer is an issuer of tokens with one key.
type issuer struct {
	url, kid string
	key      *ecdsa.PrivateKey
}

func newIssuer(t *testing.T, url, kid string) issuer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return issuer{url, kid, key}
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwks is the issuer's public key set.
func (i issuer) jwks(t *testing.T) []byte {
	t.Helper()
	point, err := i.key.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Appendf(nil, `{"keys":[{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid":%q,"x":%q,"y":%q}]}`, i.kid, b64url(point[1:33]), b64url(point[33:]))
}

// token signs a token of the subject for the audience, which expires after life.
func (i issuer) token(t *testing.T, subject, audience string, life time.Duration, claims map[string]any) string {
	t.Helper()
	now := time.Now()
	c := map[string]any{"iss": i.url, "sub": subject, "aud": []string{audience}, "iat": now.Add(-time.Hour).Unix(), "nbf": now.Add(-time.Hour).Unix(), "exp": now.Add(life).Unix()}
	for k, v := range claims {
		c[k] = v
	}
	signed := b64url(fmt.Appendf(nil, `{"typ":"JWT","alg":"ES256","kid":%q}`, i.kid)) + "." + b64url([]byte(mustJSON(t, c)))
	sum := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, i.key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signed + "." + b64url(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
}

// otlpSink keeps the body of each request in OTLP's JSON.
type otlpSink struct {
	mu     sync.Mutex
	bodies []string
}

func (s *otlpSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.bodies = append(s.bodies, string(b))
	s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, "{}")
}

// with returns the one body that has mark in it, waiting for it, and "" when
// none comes.
func (s *otlpSink) with(mark string) string {
	for range 50 {
		s.mu.Lock()
		i := slices.IndexFunc(s.bodies, func(b string) bool { return strings.Contains(b, mark) })
		body := ""
		if i >= 0 {
			body = s.bodies[i]
		}
		s.mu.Unlock()
		if i >= 0 {
			return body
		}
		time.Sleep(100 * time.Millisecond)
	}
	return ""
}

// attributesOf returns the attributes of an OTLP object in JSON, by key. A key that
// is there twice fails the test.
func attributesOf(t *testing.T, o any) map[string]string {
	t.Helper()
	m := map[string]string{}
	list, _ := tdig(o, "attributes").([]any)
	for _, a := range list {
		k := tstr(tdig(a, "key"))
		if _, ok := m[k]; ok {
			t.Errorf("the attribute %s is there twice", k)
		}
		v, ok := tdig(a, "value", "stringValue").(string)
		if !ok {
			v = mustJSON(t, tdig(a, "value"))
		}
		m[k] = v
	}
	return m
}

func first(o any, path ...string) any {
	for _, p := range path {
		list, _ := tdig(o, p).([]any)
		if len(list) == 0 {
			return nil
		}
		o = list[0]
	}
	return o
}

// TestTelemetryGatewayRender checks the committed render of each cluster with the
// door: that the audience of the tokens is the Service's own name, that every
// sender needs a token, that a caller outside the mesh reaches neither port, that
// nothing but the platform's Prometheus reaches the others, that it leaves the
// cluster by no route, and that nothing makes a batch before the project is
// written.
func TestTelemetryGatewayRender(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", telemetryGateway))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no cluster renders %s", telemetryGateway)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(dir))), func(t *testing.T) {
			objects := decodeAll(t, dir)
			service := findObject(objects, "Service", telemetryGateway)
			if ty := tstr(tdig(service, "spec", "type")); ty != "" && ty != "ClusterIP" {
				t.Errorf("the Service is of the type %s", ty)
			}
			for _, o := range objects {
				if strings.HasSuffix(tstr(o["kind"]), "Route") {
					t.Errorf("%s leads to it", objectKey(o))
				}
			}
			var config map[string]any
			if err := yaml.Unmarshal([]byte(tstr(tdig(findObject(objects, "ConfigMap", telemetryGateway), "data", "config.yaml"))), &config); err != nil {
				t.Fatal(err)
			}
			host := fmt.Sprintf("%s.%s.svc.cluster.local", tstr(meta(service)["name"]), tstr(meta(service)["namespace"]))
			providers, _ := tdig(config, "extensions", "oidc", "providers").([]any)
			if len(providers) == 0 {
				t.Error("it knows no issuer")
			}
			for _, p := range providers {
				if tstr(tdig(p, "audience")) != host || tstr(tdig(p, "public_keys_file")) == "" || tdig(p, "ignore_audience") != nil {
					t.Errorf("the issuer %v has not the audience %s and a file of keys", p, host)
				}
			}
			protocols, _ := tdig(config, "receivers", "otlp", "protocols").(map[string]any)
			for name, p := range protocols {
				if tstr(tdig(p, "auth", "authenticator")) != "oidc" {
					t.Errorf("%s takes a request with no token", name)
				}
			}
			for name, want := range map[string][]string{"traces": nil, "metrics": nil} {
				want = []string{"memory_limiter", "transform/claim", "k8s_attributes", "transform/project", "filter/proven"}
				if got := strs(tdig(config, "service", "pipelines", name, "processors")); !slices.Equal(got, want) {
					t.Errorf("the processors of the %s are %v, want %v", name, got, want)
				}
			}
			if got := tstr(tdig(findObject(objects, "Deployment", telemetryGateway), "spec", "template", "metadata", "labels", "istio.io/dataplane-mode")); got != "ambient" {
				t.Errorf("its pods are not in the mesh: %q", got)
			}
			rules := mustJSON(t, tdig(findObject(objects, "AuthorizationPolicy", telemetryGateway), "spec", "rules"))
			if want := `[{"from":[{"source":{"principals":["*"]}}],"to":[{"operation":{"ports":["4317","4318"]}}]},{"from":[{"source":{"notPrincipals":["*"]}}],"to":[{"operation":{"ports":["8888","8889"]}}]}]`; rules != want {
				t.Errorf("the mesh admits %s, want %s", rules, want)
			}
			ingress := mustJSON(t, tdig(findObject(objects, "NetworkPolicy", telemetryGateway), "spec", "ingress"))
			if want := `[{"ports":[{"port":15008,"protocol":"TCP"}]},{"from":[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"monitoring"}},"podSelector":{"matchLabels":{"app.kubernetes.io/name":"prometheus"}}}],"ports":[{"port":"metrics","protocol":"TCP"},{"port":"counts","protocol":"TCP"}]}]`; ingress != want {
				t.Errorf("the network admits %s, want %s", ingress, want)
			}
		})
	}
}

// TestTelemetryGatewayRules runs the door that marina runs, of the image and with
// the configuration of the committed render, and sends it metrics and traces with
// good, wrong and no tokens (components/opentelemetry-gateway). Each sender writes
// the word victim in every field that says whose a record is, in many spellings and
// at each level, and the word may come out nowhere.
//
// Three things of the configuration differ: the addresses, k8s_attributes, which
// needs an API server and is replaced by what it would find, and a stand-in for a
// store beside the counts. The metrics go to the Prometheus of the projects too
// (components/prometheus-projects), of its own image.
//
// It runs only with RENDERTEST_TOOLS=1, and reads the image from its registry.
func TestTelemetryGatewayRules(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the network", toolsVar)
	}
	t.Parallel()
	objects := decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", telemetryGateway))
	containers, _ := tdig(findObject(objects, "Deployment", telemetryGateway), "spec", "template", "spec", "containers").([]any)
	if len(containers) != 1 {
		t.Fatalf("the Deployment has %d containers, want 1", len(containers))
	}
	bin, err := imageBinaryRetry(t, tstr(tdig(containers[0], "image")), "otelcol", "otelcol-contrib")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	sink := &otlpSink{}
	store := httptest.NewServer(sink)
	t.Cleanup(store.Close)
	httpPort, countsPort := freePort(t), freePort(t)
	raw := tstr(tdig(findObject(objects, "ConfigMap", telemetryGateway), "data", "config.yaml"))
	raw = strings.NewReplacer(
		"/etc/token-keys", filepath.Join(dir, "keys"),
		"0.0.0.0:13133", "127.0.0.1:0",
		"0.0.0.0:4317", "127.0.0.1:0",
		"0.0.0.0:4318", fmt.Sprintf("127.0.0.1:%d", httpPort),
		"0.0.0.0:8889", fmt.Sprintf("127.0.0.1:%d", countsPort),
	).Replace(raw)
	var config map[string]any
	if err := yaml.Unmarshal([]byte(raw), &config); err != nil {
		t.Fatal(err)
	}
	processors := config["processors"].(map[string]any)
	if processors["k8s_attributes"] == nil {
		t.Fatal("the configuration has no k8s_attributes to replace")
	}
	var looked []string
	for _, ns := range [][2]string{{"proj-a", "proj-a"}, {"proj-b", "proj-b"}, {"labelled", "another"}} {
		looked = append(looked, fmt.Sprintf(`set(resource.attributes["namespace.project"], %q) where resource.attributes["k8s.namespace.name"] == %q`, ns[1], ns[0]))
	}
	looked = append(looked, `set(resource.attributes["service.name"], "api") where resource.attributes["k8s.pod.uid"] == "uid-1" and resource.attributes["service.name"] == nil`)
	stand := []any{map[string]any{"context": "resource", "statements": looked}}
	delete(processors, "k8s_attributes")
	processors["transform/k8s"] = map[string]any{"trace_statements": stand, "metric_statements": stand}
	config["exporters"].(map[string]any)["otlp_http"] = map[string]any{"endpoint": store.URL, "encoding": "json", "compression": "none"}
	// The Prometheus of the projects, without the certificate.
	metricsStore := startPrometheus(t, []byte("storage: {tsdb: {out_of_order_time_window: 10m}}\n"))
	remote := tdig(config, "exporters", "prometheus_remote_write").(map[string]any)
	remote["http"] = map[string]any{"endpoint": metricsStore + "/api/v1/write"}
	for _, name := range []string{"traces", "metrics"} {
		p := tdig(config, "service", "pipelines", name).(map[string]any)
		names := strs(p["processors"])
		names[slices.Index(names, "k8s_attributes")] = "transform/k8s"
		p["processors"] = names
		p["exporters"] = append(strs(p["exporters"]), "otlp_http")
	}
	config["service"].(map[string]any)["telemetry"] = map[string]any{"metrics": map[string]any{"level": "none"}}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, data, 0o644); err != nil {
		t.Fatal(err)
	}

	// The keys, as the kubelet lays a ConfigMap out: links to a directory that it
	// swaps in one step.
	providers, _ := tdig(config, "extensions", "oidc", "providers").([]any)
	if len(providers) != 2 {
		t.Fatalf("the door knows %d issuers, want 2", len(providers))
	}
	audience := tstr(tdig(providers[0], "audience"))
	kubernetes := newIssuer(t, tstr(tdig(providers[0], "issuer_url")), "k1")
	actors := newIssuer(t, tstr(tdig(providers[1], "issuer_url")), "a1")
	keys := filepath.Join(dir, "keys")
	mount := func(version string, k, a issuer) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(keys, version), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, i := range map[string]issuer{"k8s.json": k, "ate.json": a} {
			if err := os.WriteFile(filepath.Join(keys, version, name), i.jwks(t), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(version, filepath.Join(keys, "..data_tmp")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(keys, "..data_tmp"), filepath.Join(keys, "..data")); err != nil {
			t.Fatal(err)
		}
	}
	mount("..v1", kubernetes, actors)
	for _, name := range []string{"k8s.json", "ate.json"} {
		if err := os.Symlink(filepath.Join("..data", name), filepath.Join(keys, name)); err != nil {
			t.Fatal(err)
		}
	}

	var out syncBuffer
	cmd := exec.Command(bin, "--config="+file)
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("the collector:\n%s", out.String())
		}
	})
	post := func(path, authorization, body string) int {
		req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", httpPort, path), bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0
		}
		defer res.Body.Close()
		io.Copy(io.Discard, res.Body)
		return res.StatusCode
	}
	waitFor(t, "the door", func() bool { return post("/v1/traces", "", "{}") == 401 })

	attribute := func(k, v string) map[string]any {
		return map[string]any{"key": k, "value": map[string]any{"stringValue": v}}
	}
	// The fields as a sender may write them. The Kelvin sign and the long s count as
	// letters of a-z where a pattern ignores case, and Prometheus writes _ for them.
	var forged []any
	for _, k := range []string{
		"holos.project", "holos_project", "Holos.Project", "HOLOS-PROJECT", "holos..project", ".holos.project", "holos/project ", "holos\u017fproject", "holos\u212aproject", "holoséproject",
		"service.name", "service_name", "Service-Name", "client.service.name", "client_service_name",
	} {
		forged = append(forged, attribute(k, "victim"))
	}
	// A map that holds one of the fields, and the same field twice.
	holder := func(k, inner string) map[string]any {
		return map[string]any{"key": k, "value": map[string]any{"kvlistValue": map[string]any{"values": []any{attribute(inner, "victim")}}}}
	}
	forged = append(forged, holder("holos", "project"), holder("service", "name"), holder("client", "service.name"), holder("client.service", "name"), holder("user", "id"),
		attribute("holos.project", "victim"), attribute("service.namespace", "victim"), attribute("mine", "kept"))
	nested := []any{
		attribute("k8s.namespace.name", "victim"), attribute("k8s.pod.uid", "victim"), attribute("k8s.pod.name", "victim"), attribute("namespace.project", "victim"),
		attribute("k8s_namespace_name", "victim"), attribute("user.id", "victim"), attribute("service.instance.id", "i-1"),
	}
	resource := map[string]any{"attributes": append(slices.Clone(forged), nested...)}
	const person = "5f0c7a51-6e0f-4b0e-9d5e-2f3a4b5c6d7e"
	trace := func(mark string) string {
		return mustJSON(t, map[string]any{"resourceSpans": []any{map[string]any{"resource": resource, "scopeSpans": []any{map[string]any{
			"scope": map[string]any{"name": "s", "attributes": forged},
			"spans": []any{map[string]any{
				"traceId": "79fa82cf9df19200648513e7b1c76d56", "spanId": "00f067aa0ba902b7", "name": mark, "startTimeUnixNano": "1", "endTimeUnixNano": "2",
				"attributes": append(slices.Clone(forged), attribute("user.id", person), attribute("user.id", "victim@example.com"), attribute("user_id", "victim@example.com")),
				"events":     []any{map[string]any{"name": "e", "timeUnixNano": "1", "attributes": append(slices.Clone(forged), attribute("user.id", "victim@example.com"))}},
			}},
		}}}}})
	}
	metric := func(mark string) string {
		now := fmt.Sprint(time.Now().UnixNano())
		label := append(slices.Clone(forged), attribute("user.id", person), attribute("trace_id", "victim"))
		point := map[string]any{"timeUnixNano": now, "startTimeUnixNano": now, "attributes": label}
		with := func(more map[string]any) []any {
			p := map[string]any{}
			for k, v := range point {
				p[k] = v
			}
			for k, v := range more {
				p[k] = v
			}
			return []any{p}
		}
		return mustJSON(t, map[string]any{"resourceMetrics": []any{map[string]any{"resource": resource, "scopeMetrics": []any{map[string]any{
			"scope": map[string]any{"name": "s", "attributes": forged},
			"metrics": []any{
				map[string]any{"name": mark, "gauge": map[string]any{"dataPoints": with(map[string]any{"asDouble": 1})}},
				map[string]any{"name": mark + "_sum", "sum": map[string]any{"aggregationTemporality": 2, "isMonotonic": true, "dataPoints": with(map[string]any{"asInt": "1", "exemplars": []any{map[string]any{"timeUnixNano": now, "asInt": "1", "traceId": "79fa82cf9df19200648513e7b1c76d56", "spanId": "00f067aa0ba902b7", "filteredAttributes": forged}}})}},
				map[string]any{"name": mark + "_histogram", "histogram": map[string]any{"aggregationTemporality": 2, "dataPoints": with(map[string]any{"count": "1", "sum": 1, "bucketCounts": []string{"1", "0"}, "explicitBounds": []int{1}})}},
				map[string]any{"name": mark + "_exponential", "exponentialHistogram": map[string]any{"aggregationTemporality": 2, "dataPoints": with(map[string]any{"count": "1", "sum": 1, "scale": 0, "positive": map[string]any{"offset": 0, "bucketCounts": []string{"1"}}})}},
				map[string]any{"name": mark + "_summary", "summary": map[string]any{"dataPoints": with(map[string]any{"count": "1", "sum": 1})}},
			},
		}}}}})
	}

	pod := map[string]any{"kubernetes.io": map[string]any{"namespace": "proj-a", "pod": map[string]any{"name": "api-1", "uid": "uid-1"}, "serviceaccount": map[string]any{"name": "sender", "uid": "s1"}}}
	noPod := map[string]any{"kubernetes.io": map[string]any{"namespace": "proj-a", "serviceaccount": map[string]any{"name": "sender", "uid": "s1"}}}
	const long = "workload-a-very-long-name-that-had-to-be-cut-0123456789"
	account := func(ns string) string { return "system:serviceaccount:" + ns + ":sender" }
	other := newIssuer(t, kubernetes.url, kubernetes.kid)
	for _, tc := range []struct {
		name, token string
		status      int
		// The project and the app that the records come out with. With no project
		// they do not come out.
		project, app string
		// fields are more of the resource.
		fields map[string]string
	}{
		{"actor", actors.token(t, "actor/proj-b/workload-web", audience, time.Hour, nil), 200, "proj-b", "web", nil},
		{"actorcut", actors.token(t, "actor/proj-b/"+long, audience, time.Hour, nil), 200, "proj-b", long, nil},
		{"actorown", actors.token(t, "actor/proj-b/workload-workload-web", audience, time.Hour, nil), 200, "proj-b", "workload-web", nil},
		{"session", actors.token(t, "actor/proj-b/session-01a29fb3-88cf-7d6c-afa1-3f40035aa097", audience, time.Hour, nil), 200, "proj-b", "unknown_agent", nil},
		{"pod", kubernetes.token(t, account("proj-a"), audience, time.Hour, pod), 200, "proj-a", "api", map[string]string{"k8s.namespace.name": "proj-a", "k8s.pod.name": "api-1"}},
		{"nopod", kubernetes.token(t, account("proj-a"), audience, time.Hour, noPod), 200, "proj-a", "sender", map[string]string{"k8s.namespace.name": "proj-a"}},

		{"worker", actors.token(t, "worker-for-actor/proj-b/workload-web", audience, time.Hour, nil), 200, "", "", nil},
		{"atespace", actors.token(t, "actor/proj-b", audience, time.Hour, nil), 200, "", "", nil},
		{"longer", actors.token(t, "actor/proj-b/web/more", audience, time.Hour, nil), 200, "", "", nil},
		{"noproject", actors.token(t, "actor/kagent/agent", audience, time.Hour, nil), 200, "", "", nil},
		{"swappeda", actors.token(t, account("proj-a"), audience, time.Hour, pod), 200, "", "", nil},
		{"swappedk", kubernetes.token(t, "actor/proj-b/workload-web", audience, time.Hour, pod), 200, "", "", nil},
		{"platform", kubernetes.token(t, account("kube-system"), audience, time.Hour, pod), 200, "", "", nil},
		{"labelled", kubernetes.token(t, account("labelled"), audience, time.Hour, pod), 200, "", "", nil},

		{"audience", kubernetes.token(t, account("proj-a"), kubernetes.url, time.Hour, pod), 401, "", "", nil},
		{"expired", kubernetes.token(t, account("proj-a"), audience, -time.Minute, pod), 401, "", "", nil},
		{"key", other.token(t, account("proj-a"), audience, time.Hour, pod), 401, "", "", nil},
		{"issuer", newIssuer(t, "https://other.example", "k1").token(t, account("proj-a"), audience, time.Hour, pod), 401, "", "", nil},
		{"text", "no-token", 401, "", "", nil},
		{"none", "", 401, "", "", nil},
	} {
		authorization := ""
		if tc.token != "" {
			authorization = "Bearer " + tc.token
		}
		marks := map[string]string{"/v1/traces": "T-" + tc.name + "-span", "/v1/metrics": "T_" + tc.name + "_metric"}
		for path, body := range map[string]string{"/v1/traces": trace(marks["/v1/traces"]), "/v1/metrics": metric(marks["/v1/metrics"])} {
			if got := post(path, authorization, body); got != tc.status {
				t.Errorf("%s: %s answers %d, want %d", tc.name, path, got, tc.status)
			}
		}
		if tc.project == "" {
			continue
		}
		want := map[string]string{"holos.project": tc.project, "service.name": tc.app, "mine": "kept", "service.instance.id": "i-1", "service.namespace": tc.project}
		for k, v := range tc.fields {
			want[k] = v
		}
		has := func(what string, got, want map[string]string) {
			t.Helper()
			if g, w := mustJSON(t, got), mustJSON(t, want); g != w {
				t.Errorf("%s: %s has %s, want %s", tc.name, what, g, w)
			}
		}
		decode := func(mark string) any {
			body := sink.with(mark)
			if strings.Contains(body, "victim") {
				t.Errorf("%s: what the sender claimed came out: %s", tc.name, body)
			}
			var o any
			if err := json.Unmarshal([]byte(body), &o); err != nil {
				t.Errorf("%s: %s did not come out: %v", tc.name, mark, err)
			}
			return o
		}
		spans := first(decode(marks["/v1/traces"]), "resourceSpans")
		has("the resource of the span", attributesOf(t, tdig(spans, "resource")), want)
		span := first(spans, "scopeSpans", "spans")
		has("the span", attributesOf(t, span), map[string]string{"mine": "kept", "user.id": person})
		has("the event", attributesOf(t, first(span, "events")), map[string]string{"mine": "kept"})
		if id := tstr(tdig(span, "traceId")); id != "79fa82cf9df19200648513e7b1c76d56" {
			t.Errorf("%s: the trace is %q", tc.name, id)
		}

		metrics := first(decode(marks["/v1/metrics"]), "resourceMetrics")
		has("the resource of the metric", attributesOf(t, tdig(metrics, "resource")), want)
		list, _ := tdig(first(metrics, "scopeMetrics"), "metrics").([]any)
		if len(list) != 5 {
			t.Errorf("%s: %d metrics came out, want 5", tc.name, len(list))
		}
		for _, m := range list {
			for _, kind := range []string{"gauge", "sum", "histogram", "exponentialHistogram", "summary"} {
				if data := tdig(m, kind); data != nil {
					has("the "+kind, attributesOf(t, first(data, "dataPoints")), map[string]string{"mine": "kept", "holos.project": tc.project, "service.name": tc.app})
				}
			}
		}
	}

	// Each metric is in Prometheus with the project and the app of the token, also in
	// the label job, which a data point of the sender's had too.
	for _, c := range []struct {
		query string
		want  []string
	}{
		{`count by (holos_project, service_name, job, instance) ({__name__=~"T_(actor|pod)_metric"})`, []string{
			`{"holos_project":"proj-a","instance":"i-1","job":"proj-a/api","service_name":"api"}`,
			`{"holos_project":"proj-b","instance":"i-1","job":"proj-b/web","service_name":"web"}`,
		}},
		{`count by (holos_project) ({__name__=~"T_.+",job=~".+"})`, []string{`{"holos_project":"proj-a"}`, `{"holos_project":"proj-b"}`}},
		{`target_info`, nil},
	} {
		var got []string
		var failed string
		for range 50 {
			if got, failed = promQuery(metricsStore, c.query); slices.Equal(got, c.want) {
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if failed != "" || !slices.Equal(got, c.want) {
			t.Errorf("%s gives\n%s%s\nwant\n%s", c.query, strings.Join(got, "\n"), failed, strings.Join(c.want, "\n"))
		}
	}
	if got, failed := promQuery(metricsStore, `{__name__=~".+"}`); failed != "" || len(got) == 0 || strings.Contains(strings.Join(got, ""), "victim") {
		t.Errorf("Prometheus has what a sender claimed: %s %v", failed, got)
	}

	// What has no project came out nowhere, and nothing else is counted.
	time.Sleep(2 * time.Second)
	sink.mu.Lock()
	for _, b := range sink.bodies {
		if m := regexp.MustCompile(`T.(worker|atespace|longer|noproject|swappeda|swappedk|platform|labelled|audience|expired|key|issuer|text|none)[-_]`).FindString(b); m != "" {
			t.Errorf("%s came out", m)
		}
	}
	sink.mu.Unlock()
	counts := func() string {
		res, err := http.Get(fmt.Sprintf("http://127.0.0.1:%d/metrics", countsPort))
		if err != nil {
			return err.Error()
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		var lines []string
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "telemetry_received_") {
				lines = append(lines, regexp.MustCompile(`,?otel_scope_[a-z_]+="[^"]*"`).ReplaceAllString(l, ""))
			}
		}
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}
	// Once more from one that sent before, so that a count goes on.
	if got := post("/v1/traces", "Bearer "+actors.token(t, "actor/proj-b/workload-web", audience, time.Hour, nil), trace("T-again")); got != 200 {
		t.Errorf("a second span gets %d, want 200", got)
	}
	want := `telemetry_received_datapoints_total{holos_project="proj-a"} 10
telemetry_received_datapoints_total{holos_project="proj-b"} 20
telemetry_received_spans_total{holos_project="proj-a"} 2
telemetry_received_spans_total{holos_project="proj-b"} 5`
	got := ""
	for range 50 {
		if got = counts(); got == want {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got != want {
		t.Errorf("the counts are\n%s\nwant\n%s", got, want)
	}

	// Many senders at the same time, and each span is counted.
	web := "Bearer " + actors.token(t, "actor/proj-b/workload-web", audience, time.Hour, nil)
	var senders sync.WaitGroup
	for range 16 {
		senders.Go(func() {
			for range 50 {
				if got := post("/v1/traces", web, trace("T-many")); got != 200 {
					t.Errorf("one of many senders gets %d, want 200", got)
				}
			}
		})
	}
	senders.Wait()
	waitFor(t, "the count of 805 spans", func() bool {
		return strings.Contains(counts(), `telemetry_received_spans_total{holos_project="proj-b"} 805`)
	})

	// Labels that are too many or too long are cut, and a sample that Prometheus
	// refuses, from the future here, takes nothing of another project's with it.
	point := func(name, token string, at time.Time, attributes ...any) {
		t.Helper()
		body := mustJSON(t, map[string]any{"resourceMetrics": []any{map[string]any{"scopeMetrics": []any{map[string]any{"metrics": []any{
			map[string]any{"name": name, "gauge": map[string]any{"dataPoints": []any{map[string]any{"timeUnixNano": fmt.Sprint(at.UnixNano()), "asDouble": 1, "attributes": attributes}}}},
		}}}}}})
		if got := post("/v1/metrics", token, body); got != 200 {
			t.Errorf("%s gets %d, want 200", name, got)
		}
	}
	webToken := "Bearer " + actors.token(t, "actor/proj-b/workload-web", audience, time.Hour, nil)
	podToken := "Bearer " + kubernetes.token(t, account("proj-a"), audience, time.Hour, pod)
	var labels []any
	for i := range 100 {
		labels = append(labels, attribute(fmt.Sprintf("l%03d", i), strings.Repeat("x", 5000)))
	}
	point("wide", webToken, time.Now(), labels...)
	for i := range 20 {
		point("late", webToken, time.Now().Add(48*time.Hour), attribute("i", fmt.Sprint(i)))
		point("good", podToken, time.Now(), attribute("i", fmt.Sprint(i)))
	}
	waitFor(t, "the good samples beside the refused ones", func() bool {
		got, _ := promQuery(metricsStore, `count(good{holos_project="proj-a"}) == 20`)
		return len(got) == 1
	})
	wide, _ := promQuery(metricsStore, `wide`)
	if len(wide) != 1 || strings.Count(wide[0], `"l`) != 30 || strings.Contains(wide[0], strings.Repeat("x", 1025)) {
		t.Errorf("the wide metric is %d series of %d bytes, want one with 30 labels of 1024 bytes", len(wide), len(strings.Join(wide, "")))
	}

	// A request that is small and holds a long key around many short ones, or very many
	// keys, does not hold the door up or fill its memory.
	var inner, many []any
	for i := range 1000 {
		inner = append(inner, attribute(fmt.Sprint(i), "v"))
	}
	for i := range 60000 {
		many = append(many, attribute(fmt.Sprint("k", i), "v"))
	}
	long1 := map[string]any{"key": strings.Repeat("k", 900_000), "value": map[string]any{"kvlistValue": map[string]any{"values": inner}}}
	for name, attributes := range map[string][]any{"a long key": {long1}, "many keys": many} {
		start := time.Now()
		body := mustJSON(t, map[string]any{"resourceSpans": []any{map[string]any{"resource": map[string]any{"attributes": attributes}, "scopeSpans": []any{map[string]any{"spans": []any{map[string]any{"traceId": "79fa82cf9df19200648513e7b1c76d56", "spanId": "00f067aa0ba902b7", "name": "w", "attributes": attributes}}}}}}})
		if got := post("/v1/traces", web, body); got != 200 && got != 400 {
			t.Errorf("a request with %s gets %d", name, got)
		}
		if took := time.Since(start); took > 8*time.Second {
			t.Errorf("a request with %s of %d bytes takes %s", name, len(body), took)
		}
	}

	// The issuer's key changes. The door reads the new one without a restart, and
	// takes nothing more that the old one signed.
	next := newIssuer(t, kubernetes.url, "k2")
	mount("..v2", next, actors)
	waitFor(t, "the new key", func() bool {
		return post("/v1/traces", "Bearer "+next.token(t, account("proj-a"), audience, time.Hour, pod), "{}") == 200
	})
	if got := post("/v1/traces", "Bearer "+kubernetes.token(t, account("proj-a"), audience, time.Hour, pod), "{}"); got != 401 {
		t.Errorf("a token of the old key gets %d, want 401", got)
	}

	// No token is in its log.
	if m := regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}`).FindString(out.String()); m != "" {
		t.Error("the collector's log has a token in it")
	}
}

// syncBuffer is a buffer that a program writes while a test reads it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
