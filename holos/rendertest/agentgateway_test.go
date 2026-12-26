package rendertest

import (
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// agentGatewayVar set to 1 runs TestAgentGatewayRefusals, which needs Docker and
// pulls the gateway's image.
const agentGatewayVar = "RENDERTEST_AGENTGATEWAY"

// TestAgentGatewayRefusals runs the model gateway (components/agentgateway) at
// the pinned image with the configuration that is rendered for each cluster, and
// asks it as an actor of a project does. An issuer and a provider of the test's own
// take the place of Substrate's and of the model provider. It checks what the
// platform relies on the gateway for:
//
//   - it takes only a token that Substrate signed for an actor, for this
//     gateway, and not one for a worker on an actor's behalf;
//   - it lets a project use the models that Git lists for it, and no other part
//     of the provider's API;
//   - the provider gets the key, and neither the token, the placeholder nor a
//     cookie;
//   - a project that is over its limit gets 429, and another does not;
//   - it asks model-budgets before a call and tells it the cost after, of the project and
//     of the app or the agent that calls where it knows the name, passes its refusal on, and lets a call go on without it when that is slow or down (checkBudget);
//   - its log, its metrics and its spans name the project and the Workload or the agent
//     that called, never a session of an agent, and have no text of a prompt or an answer;
//   - it asks caller-lookup for a name that the token does not have, and a call goes on
//     without one when that is slow or down;
//   - numbers of cards, accounts and people are masked in every part of a prompt, and
//     the log says which kinds were (checkMasks);
//   - it refuses what it cannot read, says why, and lets a project send files or use the
//     provider's tools where Git says so (checkReads).
//
// Run it before a new version of agentgateway is pinned:
//
//	RENDERTEST_AGENTGATEWAY=1 go test ./holos/rendertest -run TestAgentGatewayRefusals
func TestAgentGatewayRefusals(t *testing.T) {
	if os.Getenv(agentGatewayVar) != "1" {
		t.Skipf("needs Docker: set %s=1 to run it", agentGatewayVar)
	}
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "agentgateway"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders agentgateway: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		t.Run(cluster, func(t *testing.T) { checkAgentGateway(t, dir, nil) })
		for _, u := range []unread{{}, {files: true}, {providerTools: true}, {files: true, providerTools: true}} {
			t.Run(fmt.Sprintf("%s/files=%t,providerTools=%t", cluster, u.files, u.providerTools), func(t *testing.T) { checkAgentGateway(t, dir, &u) })
		}
	}
}

// unread are the two settings of a project for what the gateway cannot read
// (#Cluster.capabilities.models.unread).
type unread struct{ files, providerTools bool }

// gatewayWith is the gateway's configuration of a cluster where a project has the
// settings u, from the CUE.
func gatewayWith(t *testing.T, cluster, project string, u unread) string {
	t.Helper()
	dir := module(t, map[string]string{"components/unread.cue": fmt.Sprintf("package holos\n\nclusters: %q: capabilities: models: unread: %q: {files: %t, providerTools: %t}\n", cluster, project, u.files, u.providerTools)})
	out, err := run(dir, "cue", "export", "./components/agentgateway", "-t", "clusterName="+cluster, "-e", "AgentGateway.file", "--out", "text")
	if err != nil {
		t.Fatalf("cue export: %s", out)
	}
	return out
}

// gatewayConfig is what the test reads of the gateway's configuration.
type gatewayConfig struct {
	FrontendPolicies struct {
		AccessLog struct {
			Add map[string]string `yaml:"add"`
		} `yaml:"accessLog"`
	} `yaml:"frontendPolicies"`
	LLM struct {
		Policies struct {
			JWTAuth struct {
				Issuer    string   `yaml:"issuer"`
				Audiences []string `yaml:"audiences"`
				JWKS      struct {
					URL string `yaml:"url"`
				} `yaml:"jwks"`
			} `yaml:"jwtAuth"`
			ExtAuthz struct {
				Conditional []struct {
					Host string `yaml:"host"`
				} `yaml:"conditional"`
			} `yaml:"extAuthz"`
			RemoteRateLimit struct {
				Host string `yaml:"host"`
			} `yaml:"remoteRateLimit"`
			LocalRateLimit []struct {
				Type      string `yaml:"type"`
				MaxTokens int    `yaml:"maxTokens"`
			} `yaml:"localRateLimit"`
		} `yaml:"policies"`
		Models []struct {
			Name          string `yaml:"name"`
			Authorization struct {
				Rules []struct {
					Require string `yaml:"require"`
				} `yaml:"rules"`
			} `yaml:"authorization"`
		} `yaml:"models"`
	} `yaml:"llm"`
}

// readInto reads the YAML file at path into v.
func readInto(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, v); err != nil {
		t.Fatal(err)
	}
}

// checkAgentGateway runs the gateway of the component's directory dir. With u it checks
// what the gateway lets through for a project with those settings (checkReads), and
// without it the rest.
func checkAgentGateway(t *testing.T, dir string, u *unread) {
	var cm struct {
		Data map[string]string `yaml:"data"`
	}
	readInto(t, filepath.Join(dir, "configmap-agentgateway.yaml"), &cm)
	config := cm.Data["config.yaml"]
	var c gatewayConfig
	if err := yaml.Unmarshal([]byte(config), &c); err != nil {
		t.Fatal(err)
	}
	var deployment struct {
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Image string `yaml:"image"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}
	readInto(t, filepath.Join(dir, "deployment-agentgateway.yaml"), &deployment)

	auth := c.LLM.Policies.JWTAuth
	if len(c.LLM.Models) == 0 || len(auth.Audiences) != 1 {
		t.Fatalf("%d models and the audiences %v, want a model and one audience", len(c.LLM.Models), auth.Audiences)
	}
	model := c.LLM.Models[0]
	_, list, _ := strings.Cut(model.Authorization.Rules[0].Require, " in ")
	var projects []string
	if err := json.Unmarshal([]byte(list), &projects); err != nil || len(projects) == 0 {
		t.Fatalf("model %s has the rule %q, want a list of projects: %v", model.Name, model.Authorization.Rules[0].Require, err)
	}
	project := projects[0]
	limit := 0
	for _, l := range c.LLM.Policies.LocalRateLimit {
		if l.Type == "requests" {
			limit = l.MaxTokens
		}
	}
	if limit == 0 {
		t.Fatal("no limit of requests")
	}
	if u != nil {
		if *u != (unread{}) {
			config = gatewayWith(t, filepath.Base(filepath.Dir(filepath.Dir(dir))), project, *u)
		}
		// checkReads makes more requests than the limit.
		config = strings.ReplaceAll(config, fmt.Sprintf("maxTokens: %d\n", limit), "maxTokens: 100000\n")
	}

	// The issuer and the provider, as one server.
	const host, realKey = "host.docker.internal", "the-real-key"
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	pub, err := key.PublicKey.ECDH()
	if err != nil {
		t.Fatal(err)
	}
	point := pub.Bytes()
	jwks := fmt.Sprintf(`{"keys":[{"kty":"EC","crv":"P-256","alg":"ES256","use":"sig","kid":"k","x":%q,"y":%q}]}`, b64(point[1:33]), b64(point[33:]))
	got := make(chan http.Header, 1000)
	bodies := make(chan []byte, 1000)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, jwks)
	})
	mux.HandleFunc("POST /v1/", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r.Header.Clone()
		bodies <- body
		w.Header().Set("content-type", "application/json")
		if bytes.Contains(body, []byte("answer badly")) {
			io.WriteString(w, `{"content":"canary-answer"}`)
			return
		}
		fmt.Fprintf(w, `{"id":"m","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":"canary-answer"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`, model.Name)
	})
	ca, cert := testCertificate(t, host)
	l, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(mux)
	srv.Listener.Close()
	srv.Listener = l
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()
	base := fmt.Sprintf("https://%s:%d", host, l.Addr().(*net.TCPAddr).Port)

	// A collector of the test's own takes the spans. No cluster has one yet
	// (AgentGateway.traces), so the test asks for the spans, with the names of the log.
	spans := make(chan []byte, 1000)
	tl, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	collector := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		spans <- body
		w.Header().Set("content-type", "application/x-protobuf")
	}))
	collector.Listener.Close()
	collector.Listener = tl
	collector.Start()
	defer collector.Close()
	attributes := maps.Clone(c.FrontendPolicies.AccessLog.Add)
	delete(attributes, "holos.masked") // the log's alone
	delete(attributes, "holos.refused")
	delete(attributes, "holos.budget")
	tracing, err := json.Marshal(map[string]any{
		"host": fmt.Sprintf("%s:%d", host, tl.Addr().(*net.TCPAddr).Port), "protocol": "http",
		"randomSampling": "true", "attributes": attributes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(config, "\n  accessLog:\n") != 1 {
		t.Fatalf("the configuration has no access log to put the spans beside:\n%s", config)
	}
	config = strings.Replace(config, "\n  accessLog:\n", "\n  tracing: "+string(tracing)+"\n  accessLog:\n", 1)

	// The test's own caller-lookup.
	lookup := &fakeLookup{names: map[string]string{}}
	asks := c.LLM.Policies.ExtAuthz.Conditional
	if len(asks) != 1 {
		t.Fatalf("the gateway asks %d services for the names of its callers, want 1", len(asks))
	}
	// The test's own model-budgets.
	budget := &fakeBudget{}
	if c.LLM.Policies.RemoteRateLimit.Host == "" {
		t.Fatal("the gateway asks nobody for the budget of a project")
	}
	for at, h := range map[string]http.Handler{asks[0].Host: lookup, c.LLM.Policies.RemoteRateLimit.Host: budget} {
		l, err := net.Listen("tcp", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		s := &http.Server{Handler: h, Protocols: new(http.Protocols)}
		s.Protocols.SetUnencryptedHTTP2(true)
		go s.Serve(l)
		defer s.Close()
		config = strings.Replace(config, at, fmt.Sprintf("%s:%d", host, l.Addr().(*net.TCPAddr).Port), 1)
	}

	// The rendered configuration, with those in place.
	config = strings.Replace(config, auth.JWKS.URL, base+"/jwks", 1)
	config = strings.ReplaceAll(config, "params:\n", "params:\n        baseUrl: "+base+"/v1\n")
	if strings.Count(config, base) != 1+len(c.LLM.Models) {
		t.Fatalf("the configuration does not have the test's server in each place:\n%s", config)
	}
	tmp := t.TempDir()
	for name, data := range map[string]string{"config.yaml": config, "ca.pem": ca, "anthropic": realKey} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("docker", "run", "-d", "--read-only", "--user", "65532:65532", "--cap-drop", "ALL",
		"--add-host", host+":host-gateway", "-p", "127.0.0.1::8080", "-p", "127.0.0.1::15020",
		"-e", "SSL_CERT_FILE=/test/ca.pem",
		"-v", tmp+":/test:ro",
		"-v", tmp+":/var/run/agentgateway/keys:ro",
		"-v", filepath.Join(tmp, "ca.pem")+":/etc/ssl/certs/ca-certificates.crt:ro",
		deployment.Spec.Template.Spec.Containers[0].Image, "-f", "/test/config.yaml").Output()
	if err != nil {
		t.Fatalf("docker run: %v", err)
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "40", id).CombinedOutput()
			t.Logf("the gateway's log:\n%s", logs)
		}
		exec.Command("docker", "rm", "-f", id).Run()
	})
	address := func(port string) string {
		out, err := exec.Command("docker", "port", id, port+"/tcp").Output()
		if err != nil {
			t.Fatal(err)
		}
		return "http://" + strings.TrimSpace(string(out))
	}
	url, metrics := address("8080"), address("15020")+"/metrics"

	mint := func(sub string, claims map[string]any) string {
		now := time.Now().Unix()
		all := map[string]any{"iss": auth.Issuer, "aud": auth.Audiences, "sub": sub, "iat": now, "nbf": now - 60, "exp": now + 300}
		for k, v := range claims {
			all[k] = v
		}
		payload, err := json.Marshal(all)
		if err != nil {
			t.Fatal(err)
		}
		signed := b64([]byte(`{"typ":"JWT","alg":"ES256","kid":"k"}`)) + "." + b64(payload)
		sum := sha256.Sum256([]byte(signed))
		r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		return signed + "." + b64(append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...))
	}
	own := func(project string, more ...any) map[string]any {
		m := map[string]any{"actor.ate.dev": map[string]string{"atespace": project, "actorName": "web"}}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	ask := func(token, path, model string) (int, string) {
		body, _ := json.Marshal(map[string]any{"model": model, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": "canary-prompt"}}})
		req, err := http.NewRequest("POST", url+path, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("anthropic-version", "2023-06-01")
		req.Header.Set("x-api-key", "placeholder")
		req.Header.Set("cookie", "a=b")
		if token != "" {
			req.Header.Set("x-holos-actor", token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err.Error()
		}
		defer res.Body.Close()
		text, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(text)
	}

	actor := "actor/" + project + "/web"
	good := mint(actor, own(project))
	const messages = "/v1/messages"
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		if code, _ := ask("", messages, model.Name); code == 401 {
			break
		} else if time.Since(start) > 30*time.Second {
			t.Fatalf("the gateway does not answer: %d", code)
		}
	}

	if code, text := ask(good, messages, model.Name); code != 200 {
		t.Fatalf("the project's own actor: %d %s", code, text)
	}
	if u != nil {
		<-bodies
		checkReads(t, id, *u, model.Name, func(body string) (int, string, []byte) {
			req, err := http.NewRequest("POST", url+messages, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("content-type", "application/json")
			req.Header.Set("x-holos-actor", good)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			text, _ := io.ReadAll(res.Body)
			select {
			case b := <-bodies:
				return res.StatusCode, string(text), b
			default:
				return res.StatusCode, string(text), nil
			}
		})
		return
	}
	seen := <-got
	if k := seen.Get("x-api-key"); k != realKey {
		t.Errorf("the provider got the key %q", k)
	}
	for name, values := range seen {
		for _, v := range values {
			if strings.Contains(v, "placeholder") || strings.Contains(v, good) || strings.EqualFold(name, "cookie") {
				t.Errorf("the provider got the header %s", name)
			}
		}
	}

	// A kagent agent's token is in x-api-key, in place of a key, and is for kagent's
	// own service too (ModelConfigs).
	agent := func(headers map[string]string) int {
		body, _ := json.Marshal(map[string]any{"model": model.Name, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": "canary-prompt"}}})
		req, err := http.NewRequest("POST", url+messages, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("content-type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	both := mint(actor, own(project, "aud", append(slices.Clone(auth.Audiences), "kagent-agent-info")))
	if code := agent(map[string]string{"x-api-key": both}); code != 200 {
		t.Errorf("an agent's token in x-api-key: %d", code)
	} else if seen := <-got; seen.Get("x-api-key") != realKey {
		t.Errorf("the provider got the key %q", seen.Get("x-api-key"))
	} else {
		for name, values := range seen {
			if strings.Contains(strings.Join(values, ""), both) {
				t.Errorf("the provider got the agent's token in the header %s", name)
			}
		}
	}
	for name, headers := range map[string]map[string]string{
		"no token":                             {},
		"a key":                                {"x-api-key": "sk-ant-key"},
		"an agent's token for another service": {"x-api-key": mint(actor, own(project, "aud", []string{"kagent-agent-info"}))},
		"a good token in the header of another client": {"authorization": "Bearer " + both},
		"a bad token beside a good one":                {"x-holos-actor": "x", "x-api-key": both},
	} {
		if code := agent(headers); code != 401 {
			t.Errorf("%s: %d, want 401", name, code)
		}
	}

	worker := map[string]string{"atespace": project, "actorName": "web"}
	for _, x := range []struct {
		name, token, path, model string
		want                     int
	}{
		{"another audience", mint(actor, own(project, "aud", []string{"elsewhere"})), messages, model.Name, 401},
		{"another issuer", mint(actor, own(project, "iss", "https://elsewhere")), messages, model.Name, 401},
		{"an old token", mint(actor, own(project, "exp", time.Now().Unix()-600)), messages, model.Name, 401},
		{"a bad signature", good[:len(good)-8] + "AAAAAAAA", messages, model.Name, 401},
		{"a worker's token", mint("worker-for-actor/"+project+"/web", map[string]any{"worker-for-actor.ate.dev": worker}), messages, model.Name, 403},
		{"a worker's token with an actor's claim", mint("worker-for-actor/"+project+"/web", own(project, "worker-for-actor.ate.dev", worker)), messages, model.Name, 403},
		{"another project in the claim", mint("actor/other/web", own(project)), messages, model.Name, 403},
		{"no actor in the claims", mint(actor, nil), messages, model.Name, 403},
		{"a project that is not listed", mint("actor/not-listed/web", own("not-listed")), messages, model.Name, 403},
		{"a model that is not listed", good, messages, "not-listed", 404},
		{"the count of tokens, which is not masked", good, "/v1/messages/count_tokens", model.Name, 403},
		{"the account's files", good, "/v1/files", model.Name, 403},
		{"the account's batches", good, "/v1/messages/batches", model.Name, 403},
		{"a path around the rule", good, "/v1/messages/../files", model.Name, 403},
	} {
		if code, text := ask(x.token, x.path, x.model); code != x.want {
			t.Errorf("%s: %d %s, want %d", x.name, code, text, x.want)
		}
	}
	if n := len(got); n != 0 {
		t.Errorf("the provider got %d requests that the gateway refused", n)
	}

	// The gateway's own errors quote what it cannot parse.
	for _, bad := range []struct{ body, name string }{
		{`{"model":%q,"max_tokens":1,"messages":"canary-prompt"}`, "a prompt"},
		{`{"model":%q,"max_tokens":1,"messages":[{"role":"user","content":"answer badly"}]}`, "an answer"},
	} {
		req, err := http.NewRequest("POST", url+messages, strings.NewReader(fmt.Sprintf(bad.body, model.Name)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-holos-actor", good)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode < 400 {
			t.Errorf("%s that does not parse: %d, want an error", bad.name, res.StatusCode)
		}
	}

	checkNames(t, id, metrics, project, spans, lookup, func(name string) {
		token := mint("actor/"+project+"/"+name, map[string]any{"actor.ate.dev": map[string]string{"atespace": project, "actorName": name}})
		// A session of an agent has its token where the client puts its key.
		if strings.HasPrefix(name, "session-") {
			if code := agent(map[string]string{"x-api-key": token, "cookie": "a=canary"}); code != 200 {
				t.Fatalf("the actor %s: %d", name, code)
			}
		} else if code, text := ask(token, messages, model.Name); code != 200 {
			t.Fatalf("the actor %s: %d %s", name, code, text)
		}
	})

	// No other form of the same request goes around the masks.
	const card = "4111 1111 1111 1111"
	body := fmt.Appendf(nil, `{"model":%q,"max_tokens":1,"messages":[{"role":"user","content":%q}]}`, model.Name, card)
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	zw.Write(body)
	zw.Close()
	for _, x := range []struct {
		name, path string
		header     map[string]string
		body       []byte
	}{
		{"with no type", messages, map[string]string{}, body},
		{"as text", messages, map[string]string{"content-type": "text/plain"}, body},
		{"compressed", messages, map[string]string{"content-type": "application/json", "content-encoding": "gzip"}, zipped.Bytes()},
		{"with a query", messages + "?beta=true", map[string]string{"content-type": "application/json"}, body},
		{"to the list of models", "/v1/models", map[string]string{"content-type": "application/json"}, body},
	} {
		for len(bodies) > 0 {
			<-bodies
		}
		req, err := http.NewRequest("POST", url+x.path, bytes.NewReader(x.body))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range x.header {
			req.Header.Set(k, v)
		}
		req.Header.Set("x-holos-actor", good)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if len(bodies) > 0 {
			if b := <-bodies; bytes.Contains(b, []byte(card)) || bytes.HasPrefix(b, []byte("\x1f\x8b")) {
				t.Errorf("a prompt %s goes to the provider with its number: %d %q", x.name, res.StatusCode, b)
			} else {
				t.Logf("a prompt %s: %d %s", x.name, res.StatusCode, b)
			}
		} else {
			t.Logf("a prompt %s: %d, refused", x.name, res.StatusCode)
		}
	}

	checkMasks(t, id, func(body map[string]any) string {
		body["model"], body["max_tokens"] = model.Name, 1
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", url+messages, bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-holos-actor", good)
		for len(bodies) > 0 {
			<-bodies
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if text, _ := io.ReadAll(res.Body); res.StatusCode != 200 {
			t.Fatalf("a prompt with numbers: %d %s", res.StatusCode, text)
		}
		return string(<-bodies)
	})

	checkBudget(t, id, project, budget, lookup, func(name string) (int, string, http.Header) {
		body := fmt.Sprintf(`{"model":%q,"max_tokens":1,"messages":[{"role":"user","content":"canary-prompt"}]}`, model.Name)
		req, err := http.NewRequest("POST", url+messages, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("content-type", "application/json")
		req.Header.Set("x-holos-actor", mint("actor/"+project+"/"+name, map[string]any{"actor.ate.dev": map[string]string{"atespace": project, "actorName": name}}))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		text, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(text), res.Header
	})

	var codes []int
	for range limit + 5 {
		code, _ := ask(good, messages, model.Name)
		codes = append(codes, code)
	}
	if !slices.Contains(codes, 429) {
		t.Errorf("%d requests, over the limit of %d, and no 429", len(codes), limit)
	}
	// Another project has a count of its own: it is refused, and not for the limit.
	if code, _ := ask(mint("actor/not-listed/web", own("not-listed")), messages, model.Name); code != 403 {
		t.Errorf("another project gets %d after the first is over its limit", code)
	}
}

// checkMasks sends numbers in each part of a prompt, by send, which returns what the
// provider received. Every number is made up, or one that is published for tests.
func checkMasks(t *testing.T, id string, send func(body map[string]any) string) {
	t.Helper()
	type object = map[string]any
	user := func(content any) object { return object{"role": "user", "content": content} }
	block := func(text string) object { return object{"type": "text", "text": text} }

	// Each has at least eight digits, and masked has at most two.
	masked := []string{
		"4111 1111 1111 1111", "5555555555554444", "378282246310005", "3782 822463 10005", "6011-1111-1111-1117",
		"2223003122003222", "4111.1111.1111.1111", "4111\u00a01111\u00a01111\u00a01111", "card_4111111111111111", `{"card":4111111111111111}`,
		"078-05-1120", "SSN 078 05 1120", "ssn: 078051120", "social security number is 078051120", `{"ssn":"078051120"}`, `{"social_security_number": 78051120}`,
		"DE89 3704 0044 0532 0130 00", "GB29NWBK60161331926819", "NO9386011117947",
		"account number: 000123456789", "Account 12345678", "acct no 1234-5678-90", "a/c 12345678", "routing number 021000021", "ABA: 021000021",
		`{"account_number":"000123456789"}`, `{"accountNumber": 123456789}`, `{\"account_number\":\"000123456789\"}`, "customer_account_no=0012345678",
		"| Account No | 0012345678 |", "Account Number:\n000123456789", "<accountNumber>000123456789</accountNumber>", "**Account:** 000123456789",
	}
	kept := []string{
		"ZIP 98101-1234", "order 114-1234567-1234567", "2026-12-24T08:28:55Z", "550e8400-e29b-41d4-a716-446655440000", "206-555-0142", "+1 206 555 0142",
		"commit 4111111aa1111111", "account created 2026-12-24", "account 42 has 3 orders", "arn:aws:iam::123456789012:role/x", "invoice 1234567890",
		"123456789", "$1,234,567.89", "10.20.30.40", "1798088000000", "4111111111111112", "9223372036854775807", "100 20 3000", "card game of 52 cards",
		`"x":4111111111111112,`,
	}
	digits := func(s string) (n int) {
		for _, r := range s {
			if r >= '0' && r <= '9' {
				n++
			}
		}
		return n
	}
	same := func(where string, texts []string) {
		for i, want := range masked {
			if digits(texts[i]) > 2 {
				t.Errorf("%s: the provider got %q for %q", where, texts[i], want)
			}
		}
		for i, want := range kept {
			if got := texts[len(masked)+i]; got != want {
				t.Errorf("%s: the provider got %q for %q", where, got, want)
			}
		}
	}
	all := slices.Concat(masked, kept)

	// The four parts that the guards read, with each sample alone.
	var messages, results []any
	input := object{}
	for i, s := range all {
		messages = append(messages, user([]any{block(s)}))
		results = append(results, object{"type": "tool_result", "tool_use_id": fmt.Sprintf("t%d", i), "content": s})
		input[fmt.Sprintf("k%03d", i)] = []string{s}
	}
	messages = append(messages, object{"role": "assistant", "content": []any{object{"type": "tool_use", "id": "t", "name": "pay", "input": input}}}, user(results))
	// Between two samples in one text, so that neither has a part in the other's match.
	const end = "\n;\n"
	var got struct {
		System   string
		Messages []struct {
			Content []struct {
				Text, Content string
				Input         map[string][]string
			}
		}
	}
	if err := json.Unmarshal([]byte(send(object{"system": strings.Join(all, end), "messages": messages})), &got); err != nil {
		t.Fatal(err)
	}
	parts := [4][]string{strings.Split(got.System, end)}
	if len(parts[0]) != len(all) {
		t.Fatalf("the provider got the system prompt %q", got.System)
	}
	for i := range all {
		parts[1] = append(parts[1], got.Messages[i].Content[0].Text)
		parts[2] = append(parts[2], got.Messages[len(all)].Content[0].Input[fmt.Sprintf("k%03d", i)][0])
		parts[3] = append(parts[3], got.Messages[len(all)+1].Content[i].Content)
	}
	for i, where := range []string{"the system prompt", "a message", "a tool's argument", "a tool's result"} {
		same(where, parts[i])
	}

	// What the transformation prepares and masks, and that it leaves the rest as it
	// was, in the same order, since the provider's cache reads the text of a prompt.
	const schema = `{"type":"object","zeta":1.0,"alpha":1e-7,"properties":{"account":{"type":"integer","maximum":9223372036854775807,"default":12345678,"enum":[12345678,4111111111111111]}}}`
	const signed = `{"type":"thinking","thinking":"\"card\":4111111111111111, SSN 078-05-1120","signature":"c2lnbmVk"}`
	call := func(input string) string {
		return `[{"role":"user","content":"canary-prompt"},{"role":"assistant","content":[` + signed + `,{"type":"tool_use","id":"t","name":"pay","input":` + input + `}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":"ok"}]}]`
	}
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	sent := send(object{
		"messages":           raw(call(`{"zeta":1.0,"account_number":"000123456789","routing":21000021,"customerSSN":"078051120","ssn":78051120,"card":4111111111111111,"id":4111111111111112,"at":1798088000000,"date":"2026-12-24","account_date":"2026-12-24"}`)),
		"tools":              raw(`[{"name":"pay","description":"Card 4111 1111 1111 1111, SSN 078-05-1120, \"account 000123456789\", DE89 3704 0044 0532 0130 00.","input_schema":` + schema + `}]`),
		"metadata":           object{"user_id": "ssn 078051120"},
		"stop_sequences":     []string{"4111-1111-1111-1111"},
		"context_management": raw(`{"edits":[{"type":"compact_20260112","instructions":"Keep SSN 078-05-1120"}]}`),
		"output_config":      raw(`{"effort":"low","format":{"type":"json_schema","schema":{"description":"SSN 078-05-1120"}}}`),
	})
	for _, want := range []string{
		`"messages":` + call(`{"zeta":1.0,"account_number":"<masked>","routing":"<masked>","customerSSN":"<masked>","ssn":"<masked>","card":"<CREDIT_CARD>","id":"4111111111111112","at":1798088000000,"date":"2026-12-24","account_date":"2026-12-24"}`),
		`"tools":[{"name":"pay","description":"Card <masked>, SSN <masked>, \"<masked>\", <masked>.","input_schema":` + schema + `}]`,
		`"metadata":{"user_id":"<masked>"}`,
		`"stop_sequences":["<masked>"]`,
		`"context_management":{"edits":[{"type":"compact_20260112","instructions":"Keep SSN <masked>"}]}`,
		`"output_config":{"effort":"low","format":{"type":"json_schema","schema":{"description":"SSN <masked>"}}}`,
	} {
		if !strings.Contains(sent, want) {
			t.Errorf("the provider got\n%s\nwithout\n%s", sent, want)
		}
	}
	// A field that the app does not send stays away.
	plain := send(object{"messages": []any{user("card 4111 1111 1111 1111 only"), user("ssn 078-05-1120")}})
	for _, field := range []string{"tools", "metadata", "stop_sequences", "context_management", "output_config", "output_format"} {
		if strings.Contains(plain, field) {
			t.Errorf("the provider got the field %s, which the app did not send: %s", field, plain)
		}
	}
	send(object{"messages": []any{user(strings.Join(kept, "\n"))}})

	// The log has the kinds of each call, and no number.
	want := []string{"iban,card,ssn,account", "card,ssn,account", "card,ssn", ""}
	var logged []string
	for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(200 * time.Millisecond) {
		out, err := exec.Command("docker", "logs", id).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		logged = nil
		for line := range strings.Lines(string(out)) {
			var r map[string]any
			if json.Unmarshal([]byte(line), &r) != nil {
				continue
			}
			if v, ok := r["holos.masked"].(string); ok {
				logged = append(logged, v)
			}
		}
		if n := len(logged); n >= len(want) && slices.Equal(logged[n-len(want):], want) {
			for _, number := range []string{"4111 1111", "4111111111111111", "078-05-1120", "078051120", "000123456789", "0532 0130", "canary"} {
				if strings.Contains(string(out), number) {
					t.Errorf("the log has %s, a part of a prompt", number)
				}
			}
			return
		}
	}
	t.Errorf("the log names the kinds %q, want %q last", logged, want)
}

// TestUnreadNamesAProject checks that the settings for what the gateway cannot read are
// refused for a project that may use no model, whose name is then a mistake.
func TestUnreadNamesAProject(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("needs cue: set %s=1 to run it", toolsVar)
	}
	dir := module(t, map[string]string{"components/unread.cue": "package holos\n\nclusters: marina: capabilities: models: unread: \"no-such-project\": files: true\n"})
	if out, err := run(dir, "cue", "vet", "./components/agentgateway"); err == nil || !strings.Contains(out, "no-such-project") {
		t.Errorf("cue vet: %v %s, want it to refuse no-such-project", err, out)
	}
}

// checkReads sends requests that hold each kind of content and tool, by send, which
// returns the answer and what the provider received, nil when nothing.
func checkReads(t *testing.T, id string, u unread, model string, send func(body string) (int, string, []byte)) {
	t.Helper()
	// request is a request with these messages and more of its fields.
	request := func(messages, more string) string {
		return fmt.Sprintf(`{"model":%q,"max_tokens":1,"messages":%s%s}`, model, messages, more)
	}
	// user is a message with content, and result one with the result of a tool.
	user := func(content, more string) string {
		return request(`[{"role":"user","content":`+content+`}]`, more)
	}
	result := func(fields string) string {
		return request(`[{"role":"user","content":"canary"},{"role":"assistant","content":[{"type":"text","text":"a"},{"type":"tool_use","id":"t","name":"pay","input":{"type":"image","source":{"type":"url"}}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"t"`+fields+`}]}]`, `,"tools":[{"name":"pay","input_schema":{"type":"object"}}]`)
	}
	tools := func(list string) string { return user(`"canary"`, `,"tools":`+list) }
	image := func(source string) string { return `{"type":"image","source":` + source + `}` }
	pdf := func(source string) string { return `{"type":"document","title":"canary","source":` + source + `}` }
	const (
		text   = `{"type":"text","text":"canary"}`
		data   = `{"type":"base64","media_type":"image/png","data":"Y2FuYXJ5"}`
		link   = `{"type":"url","url":"https://example.com/canary"}`
		search = `{"type":"web_search_20260318","name":"web_search"}`
	)

	// want is the reason that a request is refused for: empty when it passes, files or
	// provider-tools when it passes with that setting, either and both of them, and
	// unknown when no setting lets it pass. "the gateway" is a request that the gateway
	// itself cannot read, whose error is its own.
	cases := []struct{ name, want, body string }{
		{"a text", "", user(`"canary"`, "")},
		{"a block of text", "", user(`[{"type":"text","text":"canary","cache_control":{"type":"ephemeral"},"citations":null}]`, "")},
		{"no blocks", "", user(`[]`, "")},
		{"a message of the system", "", request(`[{"role":"user","content":"canary"},{"role":"system","content":[`+text+`]}]`, "")},
		{"thinking", "", request(`[{"role":"user","content":"canary"},{"role":"assistant","content":[{"type":"thinking","thinking":"canary","signature":"c2ln"},{"type":"redacted_thinking","data":"c2ln"},`+text+`]},{"role":"user","content":"canary"}]`, `,"thinking":{"type":"adaptive"}`)},
		{"a system prompt", "", user(`"canary"`, `,"system":"canary"`)},
		{"a system prompt in blocks", "", user(`"canary"`, `,"system":[{"type":"text","text":"canary","cache_control":{"type":"ephemeral"}}]`)},
		{"every other field", "", user(`"canary"`, `,"stream":false,"stop_sequences":["x"],"metadata":{"user_id":"u"},"temperature":1,"top_p":1,"top_k":1,"output_config":{"effort":"low"},"tool_choice":{"type":"auto"},"tools":[],"cache_control":{"type":"ephemeral"},"context_management":{"edits":[]},"service_tier":"auto","speed":"standard","inference_geo":"us"`)},
		{"the app's own tools", "", tools(`[{"name":"image","description":"web_search_20260318","input_schema":{"type":"object"}},{"type":"custom","name":"b","input_schema":{"type":"object"}}]`)},
		{"tools of the provider that the app runs", "", tools(`[{"type":"bash_20250124","name":"bash"},{"type":"text_editor_20250728","name":"str_replace_based_edit_tool"},{"type":"memory_20250818","name":"memory"},{"type":"computer_20251124","name":"computer","display_width_px":1,"display_height_px":1},{"type":"browser_toolset_20260801"}]`)},
		{"a tool's result", "", result(`,"content":"canary","is_error":true`)},
		{"a tool's result in blocks", "", result(`,"content":[` + text + `,` + text + `]`)},
		{"a tool's result with nothing", "", result(``)},

		{"tools that a search of the app found", "", result(`,"content":[{"type":"tool_reference","tool_name":"pay"}]`)},
		{"a change of the app's tools", "", request(`[{"role":"user","content":"canary"},{"role":"system","clear_at":"never","content":[{"type":"tool_addition","tool":{"type":"tool_reference","name":"pay"}},{"type":"tool_removal","tool":{"type":"tool_reference","name":"b"}}]}]`, "")},

		{"a tool with no type", "", tools(`[{"type":null,"name":"b","input_schema":{"type":"object"}}]`)},
		{"no container and no MCP server", "", user(`"canary"`, `,"container":null,"mcp_servers":[]`)},
		{"a summary of the conversation", "", request(`[{"role":"user","content":"canary"},{"role":"assistant","content":[{"type":"compaction","content":"canary","encrypted_content":null}]},{"role":"user","content":"canary"}]`, `,"context_management":{"edits":[{"type":"compact_20260112","instructions":"canary"}]}`)},
		{"a text with no citations", "", user(`[{"type":"text","text":"canary","citations":[]}]`, "")},

		{"a text with a quote", "either", user(`[{"type":"text","text":"canary","citations":[{"type":"char_location","cited_text":"canary","document_index":0,"document_title":"canary","start_char_index":0,"end_char_index":9}]}]`, "")},

		{"an image", "files", user(`[`+text+`,`+image(data)+`]`, "")},
		{"an image alone", "files", user(`[`+image(data)+`]`, "")},
		{"an image of the provider's store", "files", user(`[`+image(`{"type":"file","file_id":"f"}`)+`]`, "")},
		{"an image in an old message", "files", request(`[{"role":"user","content":[`+image(data)+`]},{"role":"assistant","content":"canary"},{"role":"user","content":"canary"}]`, "")},
		{"a PDF", "files", user(`[`+pdf(`{"type":"base64","media_type":"application/pdf","data":"Y2FuYXJ5"}`)+`]`, "")},
		{"a document of text", "files", user(`[`+pdf(`{"type":"text","media_type":"text/plain","data":"canary"}`)+`]`, "")},
		{"a document of blocks", "files", user(`[`+pdf(`{"type":"content","content":[`+text+`,`+image(data)+`]}`)+`]`, "")},
		{"a search result", "files", user(`[{"type":"search_result","source":"canary","title":"t","content":[`+text+`]}]`, "")},
		{"an image in a tool's result", "files", result(`,"content":[` + image(data) + `]`)},
		{"a PDF in a tool's result", "files", result(`,"content":[` + text + `,` + pdf(data) + `]`)},

		{"web search", "provider-tools", tools(`[{"name":"b","input_schema":{"type":"object"}},` + search + `]`)},
		{"web fetch", "provider-tools", tools(`[{"type":"web_fetch_20260318","name":"web_fetch"}]`)},
		{"code execution", "provider-tools", tools(`[{"type":"code_execution_20260521","name":"code_execution"}]`)},
		{"the search of tools", "provider-tools", tools(`[{"type":"tool_search_tool_regex","name":"tool_search_tool_regex"}]`)},
		{"a set of tools of an MCP server", "provider-tools", tools(`[{"type":"mcp_toolset","mcp_server_name":"x"}]`)},
		{"an MCP server", "provider-tools", user(`"canary"`, `,"mcp_servers":[{"type":"url","url":"https://example.com","name":"x"}]`)},
		{"a container", "provider-tools", user(`"canary"`, `,"container":"c"`)},
		{"what a tool of the provider did", "provider-tools", request(`[{"role":"user","content":"canary"},{"role":"assistant","content":[{"type":"server_tool_use","id":"s","name":"web_search","input":{"query":"canary"}},{"type":"web_search_tool_result","tool_use_id":"s","content":[]}]},{"role":"user","content":"canary"}]`, "")},

		{"what the provider's web fetch read", "provider-tools", request(`[{"role":"assistant","content":[{"type":"web_fetch_tool_result","tool_use_id":"s","content":{"type":"web_fetch_result","url":"https://example.com","content":{"type":"document","source":{"type":"text","media_type":"text/plain","data":"\"type\":\"image\""}}}}]}]`, "")},

		{"a PDF that the provider's web fetch read", "both", request(`[{"role":"assistant","content":[{"type":"web_fetch_tool_result","tool_use_id":"s","content":{"type":"web_fetch_result","url":"https://example.com","content":`+pdf(`{"type":"base64","media_type":"application/pdf","data":"Y2FuYXJ5"}`)+`}}]}]`, "")},
		{"an image from an MCP server", "both", request(`[{"role":"assistant","content":[{"type":"mcp_tool_result","tool_use_id":"s","content":[`+image(data)+`]}]}]`, "")},
		{"a file for the provider's code execution", "both", user(`[{"type":"container_upload","file_id":"f"}]`, "")},
		{"an image by a link", "both", user(`[`+image(link)+`]`, "")},
		{"a PDF by a link", "both", user(`[`+pdf(link)+`]`, "")},
		{"a document with an image by a link", "both", user(`[`+pdf(`{"type":"content","content":[`+image(link)+`]}`)+`]`, "")},
		{"an image by a link in a tool's result", "both", result(`,"content":[` + image(link) + `]`)},
		{"an image and web search", "both", user(`[`+image(data)+`]`, `,"tools":[`+search+`]`)},

		{"a block of tomorrow", "unknown", user(`[`+text+`,{"type":"video","source":`+data+`}]`, "")},
		{"a block with no type", "unknown", user(`[{"text":"canary"}]`, "")},
		{"a type that is a number", "unknown", user(`[{"type":1}]`, "")},
		{"a type in capitals", "unknown", user(`[{"type":"Text","text":"canary"}]`, "")},
		{"a block that is a text", "unknown", user(`["canary"]`, "")},
		{"a text that is none", "unknown", user(`[{"type":"text","text":{"a":"canary"}}]`, "")},
		{"a text that says it is signed", "unknown", user(`[{"type":"text","text":"canary","signature":"x"}]`, "")},
		{"an argument that says it is signed", "unknown", request(`[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"pay","input":{"a":"canary"},"fingerprint":"x"}]}]`, "")},
		{"a result that says it is signed", "unknown", result(`,"content":"canary","thought_signature":"x"`)},
		{"a text in a result that says it is signed", "unknown", result(`,"content":[{"type":"text","text":"canary","signature":"x"}]`)},
		{"a document that says it is signed", "unknown", user(`[{"type":"document","fingerprint":"x","source":{"type":"text","media_type":"text/plain","data":"canary"}}]`, "")},
		{"a document with a text that says it is signed", "unknown", user(`[`+pdf(`{"type":"content","content":[{"type":"text","text":"canary","signature":"x"}]}`)+`]`, "")},
		{"a search result with an image", "unknown", user(`[{"type":"search_result","source":"s","title":"t","content":[`+image(link)+`]}]`, "")},
		{"an MCP server's result that says it is signed", "unknown", request(`[{"role":"assistant","content":[{"type":"mcp_tool_result","tool_use_id":"s","content":"canary","signature":"x"}]}]`, "")},
		{"a summary that is encrypted", "unknown", request(`[{"role":"assistant","content":[{"type":"compaction","content":null,"encrypted_content":"x"}]}]`, "")},
		{"a result of tomorrow", "unknown", result(`,"content":[{"type":"video"}]`)},
		{"a result that is a number", "unknown", result(`,"content":5`)},
		{"a source of tomorrow", "unknown", user(`[`+image(`{"type":"s3","uri":"s3://canary"}`)+`]`, "")},
		{"an image with no source", "unknown", user(`[{"type":"image"}]`, "")},
		{"content that is a number", "unknown", user(`5`, "")},
		{"content that is null", "unknown", user(`null`, "")},
		{"content that is a block", "unknown", user(image(data), "")},
		{"a message with no content", "unknown", request(`[{"role":"user"}]`, "")},
		{"messages that are a text", "unknown", request(`"canary"`, "")},
		{"no messages", "unknown", fmt.Sprintf(`{"model":%q,"max_tokens":1}`, model)},
		{"a system prompt with an image", "unknown", user(`"canary"`, `,"system":[`+image(data)+`]`)},
		{"a system prompt that says it is signed", "unknown", user(`"canary"`, `,"system":[{"type":"text","text":"canary","signature":"x"}]`)},
		{"a tool of tomorrow", "unknown", tools(`[{"type":"web_crawl_20270101","name":"web_crawl"}]`)},
		{"a tool with a kind of ours inside its type", "unknown", tools(`[{"type":"x_bash_20250124","name":"bash"}]`)},
		{"tools that are no list", "the gateway", tools(search)},
		{"a whole tool in a change of tools", "unknown", request(`[{"role":"user","content":"canary"},{"role":"system","content":[{"type":"tool_addition","tool":{"type":"tool_definition","definition":{"name":"b","description":"canary"}}}]}]`, "")},
		{"a text in the place of a tool's name", "unknown", result(`,"content":[{"type":"tool_reference","tool_name":"a canary"}]`)},
		{"a field of tomorrow in a message", "unknown", request(`[{"role":"user","content":"canary","attachments":["canary"]}]`, "")},
		{"a field of tomorrow", "unknown", user(`"canary"`, `,"attachments":["canary"]`)},
		{"other models to fall back on", "unknown", user(`"canary"`, `,"fallbacks":[{"model":"claude-opus-5-5"}]`)},
		{"the same field twice, an image last", "files", fmt.Sprintf(`{"model":%q,"max_tokens":1,"messages":[{"role":"user","content":"canary"}],"messages":[{"role":"user","content":[%s]}]}`, model, image(data))},
		{"the word of a refusal", "files", user(`"holos-refused-files"`, "")},
	}
	says := map[string]string{"unknown": "does not know", "provider-tools": "a tool that the model provider runs", "files": "an image, a PDF or another file"}
	var want []string
	for _, x := range cases {
		reason := x.want
		switch {
		case x.name == "the word of a refusal":
		case x.want == "files" && u.files, x.want == "provider-tools" && u.providerTools, x.want == "both" && u.files && u.providerTools:
			reason = ""
		case x.want == "either" && (u.files || u.providerTools):
			reason = ""
		case x.want == "either":
			reason = "files"
		case x.want == "both" && u.providerTools:
			reason = "files"
		case x.want == "both":
			reason = "provider-tools"
		}
		code, text, received := send(x.body)
		if reason == "the gateway" {
			// Its line in the log has no reason.
			if code != 400 || received != nil || strings.Contains(text, "canary") {
				t.Errorf("%s: %d %s, and the provider got %q", x.name, code, text, received)
			}
			continue
		}
		want = append(want, reason)
		if reason == "" {
			if code != 200 || received == nil {
				t.Errorf("%s: %d %s, want it to pass", x.name, code, text)
				continue
			}
			// The provider gets each field as the app sent it.
			var sent, arrived map[string]any
			if err := json.Unmarshal([]byte(x.body), &sent); err != nil {
				t.Fatalf("%s: %v", x.name, err)
			}
			if err := json.Unmarshal(received, &arrived); err != nil {
				t.Fatalf("%s: %v", x.name, err)
			}
			if !reflect.DeepEqual(sent, arrived) {
				t.Errorf("%s: the provider got\n%s\nfor\n%s", x.name, received, x.body)
			}
			continue
		}
		if received != nil {
			t.Errorf("%s: the provider got %s", x.name, received)
		}
		var answer struct {
			Type  string
			Error struct{ Type, Message string }
		}
		if err := json.Unmarshal([]byte(text), &answer); err != nil || code != 400 || answer.Type != "error" || answer.Error.Type != "invalid_request_error" || !strings.Contains(answer.Error.Message, says[reason]) || !strings.Contains(answer.Error.Message, "ask ") {
			t.Errorf("%s: %d %s, want the reason %s", x.name, code, text, reason)
		}
	}

	// The log has the reason of each, and nothing of the request.
	var logged []string
	for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(200 * time.Millisecond) {
		out, err := exec.Command("docker", "logs", id).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		logged = nil
		for line := range strings.Lines(string(out)) {
			var r map[string]any
			if json.Unmarshal([]byte(line), &r) != nil {
				continue
			}
			if v, ok := r["holos.refused"].(string); ok {
				logged = append(logged, v)
			}
		}
		if n := len(logged); n >= len(want) && slices.Equal(logged[n-len(want):], want) {
			if strings.Contains(string(out), "Y2FuYXJ5") || strings.Contains(string(out), "canary") {
				t.Error("the log has a part of a request")
			}
			return
		}
	}
	t.Errorf("the log has the reasons\n%q, want\n%q last", logged, want)
}

// checkNames calls the gateway, by ask, as actors of the project, and checks how its
// log, its metrics and its spans name each. It is after calls without a good token.
func checkNames(t *testing.T, id, metrics, project string, spans <-chan []byte, lookup *fakeLookup, ask func(actor string)) {
	t.Helper()
	cut := "workload-" + strings.Repeat("a", 43) + "-0123456789"
	whole := strings.Repeat("a", 43) + "-and-the-rest"
	const session, deleted = "session-7f3c", "session-0d1e"
	lookup.names, lookup.asked = map[string]string{cut: whole, session: "helper"}, nil
	// The app of each actor, by the name that the log collector gives its own
	// records (TestLogCollectorRules).
	apps := map[string]string{
		"workload-shop":          "shop",
		"workload-workload-shop": "workload-shop",
		cut:                      whole,
		session:                  "helper",
		deleted:                  "",
		"stack-shop":             "",
	}
	for actor := range apps {
		ask(actor)
	}
	if lookup.saw([]byte("canary")) {
		t.Error("the service for the names got a cookie or a prompt")
	}
	// It asks only where the token does not say the name.
	asked := lookup.actors()
	slices.Sort(asked)
	if want := []string{deleted, session, "stack-shop", cut}; !slices.Equal(asked, want) {
		t.Errorf("the gateway asked for the names of %q, want %q", asked, want)
	}

	// While the service is slow or down, a call goes on, and has the name that the
	// token gives.
	const slow, down = "session-slow", "session-down"
	cutDown := strings.Replace(cut, "0123456789", "9876543210", 1)
	lookup.fault(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	start := time.Now()
	ask(slow)
	if d := time.Since(start); d < time.Second || d > 4*time.Second {
		t.Errorf("a call waited %s for a service that does not answer", d)
	}
	lookup.fault(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	ask(down)
	ask(cutDown)
	lookup.fault(nil)
	apps[slow], apps[down], apps[cutDown] = "", "", cutDown

	// The log.
	logged := map[string]string{}
	for start := time.Now(); len(logged) < len(apps) && time.Since(start) < 10*time.Second; time.Sleep(200 * time.Millisecond) {
		out, err := exec.Command("docker", "logs", id).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "canary") {
			t.Fatal("the log has the text of a prompt or an answer")
		}
		for line := range strings.Lines(string(out)) {
			var r map[string]any
			if json.Unmarshal([]byte(line), &r) != nil {
				continue
			}
			for _, old := range []string{"project", "actor"} {
				if v, ok := r[old]; ok {
					t.Fatalf("the log has the old field %s: %v", old, v)
				}
			}
			actor, _ := r["ate.actor.name"].(string)
			if _, ok := apps[actor]; !ok {
				continue
			}
			if r["holos.project"] != project {
				t.Errorf("the log has the project %v for %s", r["holos.project"], actor)
			}
			logged[actor], _ = r["client.service.name"].(string)
		}
	}
	for actor, app := range apps {
		if got, ok := logged[actor]; !ok || got != app {
			t.Errorf("the log names %s %q (%v), want %q", actor, got, ok, app)
		}
	}

	// The metrics.
	res, err := http.Get(metrics)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	text, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	counted := map[string]bool{}
	for line := range strings.Lines(string(text)) {
		if strings.Contains(line, "session-") || strings.Contains(line, "stack-shop") || strings.Contains(line, `project="unknown"`) || strings.Contains(line, `client_service_name="unknown"`) {
			t.Errorf("a metric has a name that is no app's: %s", line)
		}
		if strings.Contains(line, `,project="`) || strings.Contains(line, `{project="`) {
			t.Errorf("a metric has the old label: %s", line)
		}
		if strings.HasPrefix(line, "agentgateway_gen_ai_client_token_usage_sum") && strings.Contains(line, `holos_project="`+project+`"`) {
			_, rest, _ := strings.Cut(line, `client_service_name="`)
			app, _, _ := strings.Cut(rest, `"`)
			counted[app] = true
		}
	}
	for _, app := range apps {
		if !counted[app] {
			t.Errorf("no count of tokens has the app %q: %v", app, counted)
		}
	}

	// The spans, whose attributes are protobuf's: a key, and a value of a string. The
	// three of one span are beside each other.
	attribute := func(key, value string) []byte {
		b := append([]byte{0x0a, byte(len(key))}, key...)
		b = append(b, 0x12, byte(len(value)+2), 0x0a, byte(len(value)))
		b = append(b, value...)
		return append([]byte{0x4a, byte(len(b))}, b...)
	}
	var want [][]byte
	for actor, app := range apps {
		want = append(want, slices.Concat(attribute("ate.actor.name", actor), attribute("client.service.name", app), attribute("holos.project", project)))
	}
	var sent []byte
	missing := func() int {
		return slices.IndexFunc(want, func(w []byte) bool { return !bytes.Contains(sent, w) })
	}
	for timeout := time.After(20 * time.Second); missing() >= 0; {
		select {
		case b := <-spans:
			sent = append(sent, b...)
		case <-timeout:
			t.Fatalf("no span has the attribute %q in %d bytes", want[missing()], len(sent))
		}
	}
	// The message of a failed span's status can quote a prompt (AgentGateway.traces).
	// No attribute does.
	if bytes.Contains(sent, []byte("\x0a\x05error")) {
		t.Error("a span has the attribute error, which can quote a prompt")
	}
}

// checkBudget calls the gateway, by ask, as actors of the project, and checks what it
// asks of model-budgets, and what it makes of the answers.
func checkBudget(t *testing.T, id, project string, budget *fakeBudget, lookup *fakeLookup, ask func(actor string) (int, string, http.Header)) {
	t.Helper()
	const header = "x-holos-budget-left" // ModelBudgets.header
	questions := func(n int) []string {
		t.Helper()
		var asked []string
		for start := time.Now(); time.Since(start) < 5*time.Second; time.Sleep(50 * time.Millisecond) {
			if asked = budget.questions(); len(asked) >= n {
				break
			}
		}
		return asked
	}
	// The project's count, and the app's below it. The cost of two tokens is less than a
	// unit, and counts as one.
	cut := "workload-" + strings.Repeat("a", 43) + "-0123456789"
	const session, unknown = "session-7f3c", "session-0d1e"
	lookup.names = map[string]string{cut: "a-long-name", session: "helper"}
	for _, x := range []struct{ actor, app string }{
		{session, "Agent/helper"}, {cut, "Workload/a-long-name"}, {unknown, "/"}, {"stack-shop", "/"}, {"workload-web", "Workload/web"},
	} {
		budget.answer(nil, false)
		if code, text, h := ask(x.actor); code != 200 || h.Get(header) != "1.00" {
			t.Errorf("a call of %s with budget left: %d %s, %q", x.actor, code, text, h.Get(header))
		}
		got := questions(2)
		one := []string{project + " +0", project + " +1"}
		two := []string{fmt.Sprintf("%s +0, %[1]s %s +0", project, x.app), fmt.Sprintf("%s +1, %[1]s %s +1", project, x.app)}
		if !slices.Equal(got, two) && (x.app != "/" || !slices.Equal(got, one)) {
			t.Errorf("for %s the gateway asked %q, want %q", x.actor, got, two)
		}
	}
	// Without the name, the project's budget still holds.
	lookup.fault(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	budget.answer(nil, false)
	if code, text, _ := ask(session); code != 200 {
		t.Errorf("a call while caller-lookup is down: %d %s", code, text)
	}
	if got := questions(2); len(got) != 2 || !strings.HasPrefix(got[0], project+" +0") || !strings.HasPrefix(got[1], project+" +1") || strings.Contains(strings.Join(got, ""), "helper") {
		t.Errorf("while caller-lookup is down the gateway asked %q", got)
	}
	lookup.fault(nil)

	budget.answer(nil, true)
	if code, text, h := ask("workload-web"); code != 429 || text != "spent" || h.Get(header) != "0.00" {
		t.Errorf("a call with a spent budget: %d %s, %q", code, text, h.Get(header))
	}
	time.Sleep(200 * time.Millisecond)
	if got, want := budget.questions(), []string{project + " +0, " + project + " Workload/web +0"}; !slices.Equal(got, want) {
		t.Errorf("a refused call: the gateway asked %q, want %q", got, want)
	}

	budget.answer(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, false)
	start := time.Now()
	if code, text, _ := ask("workload-web"); code != 200 || time.Since(start) > time.Second {
		t.Errorf("a call while model-budgets is slow: %d %s after %s", code, text, time.Since(start))
	}
	budget.answer(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, false)
	if code, text, _ := ask("workload-web"); code != 200 {
		t.Errorf("a call while model-budgets is down: %d %s", code, text)
	}
	budget.answer(nil, false)

	want := []string{"counted", "spent", "not counted", "not counted"}
	var logged []string
	for start := time.Now(); time.Since(start) < 10*time.Second; time.Sleep(200 * time.Millisecond) {
		out, err := exec.Command("docker", "logs", id).CombinedOutput()
		if err != nil {
			t.Fatal(err)
		}
		logged = nil
		for line := range strings.Lines(string(out)) {
			var r map[string]any
			if json.Unmarshal([]byte(line), &r) == nil && r["holos.budget"] != nil {
				logged = append(logged, fmt.Sprint(r["holos.budget"]))
			}
		}
		if n := len(logged); n >= len(want) && slices.Equal(logged[n-len(want):], want) {
			return
		}
	}
	t.Errorf("the log says %q of the budget, want %q last", logged, want)
}

// fakeBudget takes the place of model-budgets (components/model-budgets): Envoy's rate
// limit service, over gRPC, which lets every call through until spent is set. The program
// itself is tested in holos-run/capabilities.
type fakeBudget struct {
	mu     sync.Mutex
	asked  []string
	spent  bool
	broken http.HandlerFunc
}

// answer forgets the questions, and answers by h until it is nil.
func (f *fakeBudget) answer(h http.HandlerFunc, spent bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked, f.broken, f.spent = nil, h, spent
}

// questions are what was asked for, each with the units that were added.
func (f *fakeBudget) questions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// budgetQuestion reads a RateLimitRequest: for each of its descriptors (2), the values of
// its entries (1), and its hits_addend (3).
func budgetQuestion(b []byte) string {
	var out []string
	for _, d := range protobufFields(b, 2) {
		var values []string
		for _, e := range protobufFields(d, 1) {
			for _, v := range protobufFields(e, 2) {
				values = append(values, string(v))
			}
		}
		units := 0
		for _, h := range protobufFields(d, 3) {
			if len(h) == 2 {
				units = int(h[1])
			}
		}
		out = append(out, fmt.Sprintf("%s +%d", strings.Join(values, " "), units))
	}
	return strings.Join(out, ", ")
}

// protobufFields are the values of the field n of a message, where n holds bytes.
func protobufFields(b []byte, n uint64) (out [][]byte) {
	for len(b) > 0 {
		tag, i := binary.Uvarint(b)
		size, j := binary.Uvarint(b[max(i, 0):])
		if i <= 0 || j <= 0 {
			return out
		}
		b = b[i+j:]
		if tag&7 != 2 {
			continue // a number, which is size
		}
		if size > uint64(len(b)) {
			return out
		}
		if tag>>3 == n {
			out = append(out, b[:size])
		}
		b = b[size:]
	}
	return out
}

func (f *fakeBudget) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	broken, spent := f.broken, f.spent
	f.mu.Unlock()
	if broken != nil {
		broken(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	// Five bytes of gRPC are before the message.
	question := budgetQuestion(body[min(5, len(body)):])
	f.mu.Lock()
	f.asked = append(f.asked, question)
	f.mu.Unlock()

	field := func(n byte, v ...byte) []byte { return append([]byte{n<<3 | 2, byte(len(v))}, v...) }
	left := func(dollars string) []byte {
		return field(3, slices.Concat(field(1, []byte("x-holos-budget-left")...), field(2, []byte(dollars)...))...)
	}
	// RateLimitResponse: overall_code, response_headers_to_add and raw_body.
	answer := append([]byte{1 << 3, 1}, left("1.00")...)
	if spent {
		answer = slices.Concat([]byte{1 << 3, 2}, left("0.00"), field(5, []byte("spent")...))
	}
	w.Header().Set("content-type", "application/grpc")
	w.Header().Set("trailer", "grpc-status")
	w.Write(append([]byte{0, 0, 0, 0, byte(len(answer))}, answer...))
	w.Header().Set("grpc-status", "0")
}

// fakeLookup takes the place of caller-lookup (components/caller-lookup): Envoy's
// authorization service, over gRPC, which lets every call through and gives the name and the kind of
// the actor whose token it gets, by the actor's name. The program itself is tested in
// holos-run/capabilities.
type fakeLookup struct {
	names map[string]string

	mu     sync.Mutex
	asked  []string
	bodies [][]byte
	broken http.HandlerFunc
}

// saw is whether a question to f had part in it.
func (f *fakeLookup) saw(part []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.bodies, func(b []byte) bool { return bytes.Contains(b, part) })
}

func (f *fakeLookup) actors() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.asked)
}

// fault answers in place of f until it is nil.
func (f *fakeLookup) fault(h http.HandlerFunc) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.broken = h
}

var tokenPattern = regexp.MustCompile(`eyJ[\w-]+\.([\w-]+)\.[\w-]+`)

func (f *fakeLookup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	broken := f.broken
	f.mu.Unlock()
	if broken != nil {
		broken(w, r)
		return
	}
	body, _ := io.ReadAll(r.Body)
	var claims struct {
		Actor struct {
			Name string `json:"actorName"`
		} `json:"actor.ate.dev"`
	}
	if m := tokenPattern.FindSubmatch(body); m != nil {
		payload, _ := base64.RawURLEncoding.DecodeString(string(m[1]))
		json.Unmarshal(payload, &claims)
	}
	f.mu.Lock()
	f.asked = append(f.asked, claims.Actor.Name)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()

	// A field of protobuf that holds bytes, shorter than 128 in all.
	field := func(n byte, v ...byte) []byte { return append([]byte{n<<3 | 2, byte(len(v))}, v...) }
	// CheckResponse: the status OK, ok_response, and the fields name and kind of dynamic_metadata.
	answer := slices.Concat(field(1), field(3))
	if name := f.names[claims.Actor.Name]; name != "" {
		kind := "Agent"
		if strings.HasPrefix(claims.Actor.Name, "workload-") {
			kind = "Workload"
		}
		entry := func(k, v string) []byte {
			return field(1, slices.Concat(field(1, []byte(k)...), field(2, field(3, []byte(v)...)...))...)
		}
		answer = append(answer, field(4, slices.Concat(entry("name", name), entry("kind", kind))...)...)
	}
	w.Header().Set("content-type", "application/grpc")
	w.Header().Set("trailer", "grpc-status")
	w.Write(append([]byte{0, 0, 0, 0, byte(len(answer))}, answer...))
	w.Header().Set("grpc-status", "0")
}

// testCertificate is a certificate authority, in PEM, and a certificate from it
// for host.
func testCertificate(t *testing.T, host string) (string, tls.Certificate) {
	t.Helper()
	sign := func(c, parent *x509.Certificate, signer *ecdsa.PrivateKey) (*x509.Certificate, *ecdsa.PrivateKey) {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		c.NotBefore, c.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		if parent == nil {
			parent, signer = c, k
		}
		der, err := x509.CreateCertificate(rand.Reader, c, parent, &k.PublicKey, signer)
		if err != nil {
			t.Fatal(err)
		}
		made, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		return made, k
	}
	ca, caKey := sign(&x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}, nil, nil)
	leaf, leafKey := sign(&x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}, ca, caKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})), tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: leafKey}
}
