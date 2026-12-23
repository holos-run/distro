package rendertest

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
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
//   - a project that is over its limit gets 429, and another does not.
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
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(dir))), func(t *testing.T) { checkAgentGateway(t, dir) })
	}
}

// gatewayConfig is what the test reads of the gateway's configuration.
type gatewayConfig struct {
	LLM struct {
		Policies struct {
			JWTAuth struct {
				Issuer    string   `yaml:"issuer"`
				Audiences []string `yaml:"audiences"`
				JWKS      struct {
					URL string `yaml:"url"`
				} `yaml:"jwks"`
			} `yaml:"jwtAuth"`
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

func checkAgentGateway(t *testing.T, dir string) {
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
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		io.WriteString(w, jwks)
	})
	mux.HandleFunc("POST /v1/", func(w http.ResponseWriter, r *http.Request) {
		got <- r.Header.Clone()
		w.Header().Set("content-type", "application/json")
		fmt.Fprintf(w, `{"id":"m","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`, model.Name)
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

	// The rendered configuration, with those two in place.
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
		"--add-host", host+":host-gateway", "-p", "127.0.0.1::8080",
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
	out, err = exec.Command("docker", "port", id, "8080/tcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	url := "http://" + strings.TrimSpace(string(out))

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
		body, _ := json.Marshal(map[string]any{"model": model, "max_tokens": 1, "messages": []map[string]string{{"role": "user", "content": "hi"}}})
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
