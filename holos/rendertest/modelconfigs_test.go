package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// modelConfigRules hands kagent's ModelConfig over as the capability model-access
// does, which the private component capabilities renders with its own kinds.
const modelConfigRules = `package holos

let H = ModelConfigs.handover["model-access"]
widgets: #Resources & (#CapabilityAdmission & {capability: "model-access", contact: "the platform team", H}).out
`

// TestModelConfigs loads the rules of ModelConfigs
// (holos/components/modelconfigs.cue) for marina into a real API server, beside the
// definition of marina's kagent, and writes a ModelConfig as a person, as kagent's
// controller, which writes for kagent's page, and as KRO.
func TestModelConfigs(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path) and put cue on PATH", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver, or no cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	objects, err := capabilityRule(t, modelConfigRules, "marina")
	if err != nil {
		t.Fatal(err)
	}
	crds := ofKind(committed(t, "kagent-crds"), "CustomResourceDefinition")
	if n, problems := checkKindFields(objects, crds); n != 1 || len(problems) > 0 {
		t.Fatalf("%d policies checked, want 1: %s", n, strings.Join(problems, "\n"))
	}

	s := startAPIServer(t, assets)
	s.create(findKind(t, crds, "CustomResourceDefinition", "modelconfigs.api.kagent.dev"))
	const path = "/apis/api.kagent.dev/v1alpha3/modelconfigs"
	waitFor(t, path+" to be served", func() bool {
		code, _ := s.call("GET", path, nil, nil, false)
		return code == 200
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "acme"}}
	setLabel(ns, "holos.run/project", "acme")
	s.create(ns)

	of := func(name, spec string) map[string]any {
		t.Helper()
		var sp map[string]any
		if err := json.Unmarshal([]byte(spec), &sp); err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		return map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "ModelConfig",
			"metadata": map[string]any{"name": name, "namespace": "acme"}, "spec": sp}
	}
	const keyed = `{"provider":"Anthropic","model":"m","apiKeySecret":"a","apiKeySecretKey":"k"}`
	s.create(of("before", keyed))

	// The rules of the kind alone, whose names have the group in them. Who may use
	// the capability is TestCapabilityAdmission's.
	for _, o := range objects {
		if strings.Contains(fmt.Sprint(meta(o)["name"]), ".") {
			s.create(o)
		}
	}
	as := func(user string) identity { return identity{user: user, groups: []string{"system:authenticated"}} }
	ann := as("oidc:ann@example.com")
	waitFor(t, "the rules", func() bool {
		o := of("new", keyed)
		code, _ := s.call("POST", objectPath(o, false), o, &ann, true)
		return code == 403
	})

	const (
		start    = "The project acme cannot use the capability model-access on the cluster marina in this way: "
		gateway  = "agentgateway.agentgateway.svc.cluster.local"
		url      = `"baseUrl":"http://` + gateway + `"`
		token    = `"actorJwt":{"audiences":["` + gateway + `","kagent-agent-info"]}`
		good     = `"provider":"Anthropic","model":"claude-sonnet-5-5",` + token
		audience = "spec.actorJwt.audiences has to be " + gateway + " and kagent-agent-info, and no other"
		address  = "spec.anthropic.baseUrl has to be http://" + gateway + ", the model gateway of the cluster"
	)
	for _, c := range []struct {
		name, spec string
		want       []string
	}{
		{"through the gateway", `{` + good + `,"anthropic":{` + url + `}}`, nil},
		{"with each number that tunes a call", `{` + good + `,"stream":false,"anthropic":{` + url + `,"cacheTTL":"1h","maxTokens":5,"promptCaching":true,"temperature":"0.5","topK":1,"topP":"0.5"}}`, nil},
		{"the audiences in the other order", `{"provider":"Anthropic","model":"m","actorJwt":{"audiences":["kagent-agent-info","` + gateway + `"],"expirationSeconds":300},"anthropic":{` + url + `}}`, nil},
		{"a key of its own", keyed, []string{start, "a project may not set spec.apiKeySecret, spec.apiKeySecretKey", audience, address, "take out spec.apiKeySecret and spec.apiKeySecretKey: the gateway has the key", "Ask the platform team."}},
		{"a key at the gateway", `{"provider":"Anthropic","model":"m","apiKeySecret":"a","apiKeySecretKey":"k","anthropic":{` + url + `}}`, []string{audience, "take out spec.apiKeySecret"}},
		{"the token of a person", `{"provider":"Anthropic","model":"m","tokenPassthrough":true,"anthropic":{` + url + `}}`, []string{audience, "take out spec.tokenPassthrough"}},
		{"no address", `{` + good + `}`, []string{address}},
		{"another address", `{` + good + `,"anthropic":{"baseUrl":"https://api.anthropic.com"}}`, []string{address}},
		{"an address that begins as the gateway's", `{` + good + `,"anthropic":{"baseUrl":"http://` + gateway + `.example.com"}}`, []string{address}},
		{"no token", `{"provider":"Anthropic","model":"m","anthropic":{` + url + `}}`, []string{audience}},
		{"one audience", `{"provider":"Anthropic","model":"m","actorJwt":{"audiences":["` + gateway + `"]},"anthropic":{` + url + `}}`, []string{audience}},
		{"another audience", `{"provider":"Anthropic","model":"m","actorJwt":{"audiences":["` + gateway + `","kagent-agent-info","x"]},"anthropic":{` + url + `}}`, []string{audience}},
		{"a long token", `{"provider":"Anthropic","model":"m","actorJwt":{"audiences":["` + gateway + `","kagent-agent-info"],"expirationSeconds":3600},"anthropic":{` + url + `}}`, []string{"spec.actorJwt.expirationSeconds may be at most 900"}},
		{"another provider", `{"provider":"OpenAI","model":"m",` + token + `,"openAI":{"baseUrl":"http://` + gateway + `/v1"}}`, []string{"spec.provider has to be Anthropic", "a project may not set spec.openAI"}},
		{"the provider that the kind fills in", `{"model":"m"}`, []string{"spec.provider has to be Anthropic"}},
		{"headers", `{` + good + `,"anthropic":{` + url + `},"defaultHeaders":{"a":"b"}}`, []string{"a project may not set spec.defaultHeaders", "take out spec.defaultHeaders"}},
		{"TLS", `{` + good + `,"anthropic":{` + url + `},"tls":{"disableVerify":true}}`, []string{"a project may not set spec.tls", "take out spec.tls"}},
		{"other projects", `{` + good + `,"anthropic":{` + url + `},"allowedNamespaces":{"from":"All"}}`, []string{"a project may not set spec.allowedNamespaces", "take out spec.allowedNamespaces"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, user := range []string{ann.user, "system:serviceaccount:kagent:kagent-controller", asKRO.user, asArgoCD.user} {
				id, o := as(user), of("new", c.spec)
				code, got := s.call("POST", objectPath(o, false), o, &id, true)
				if len(c.want) == 0 {
					if code != 201 {
						t.Errorf("%s: %d %s, want it admitted", user, code, got)
					}
					continue
				}
				if code != 403 {
					t.Errorf("%s: %d %s, want it refused", user, code, got)
				}
				// CEL walks the fields of an object in no fixed order.
				got = strings.ReplaceAll(got, "spec.apiKeySecretKey, spec.apiKeySecret;", "spec.apiKeySecret, spec.apiKeySecretKey;")
				for _, w := range c.want {
					if !strings.Contains(got, w) {
						t.Errorf("%s: refused with %q, want %q", user, got, w)
					}
				}
			}
		})
	}

	// What was there before the rules stays, and can only change to a good one.
	put := func(change func(map[string]any)) int {
		o := s.get(of("before", `{}`))
		change(o)
		code, _ := s.call("PUT", objectPath(o, true), o, &ann, true)
		return code
	}
	if code := put(func(o map[string]any) { setLabel(o, "a", "b") }); code != 200 {
		t.Errorf("a label on an old one: %d", code)
	}
	if code := put(func(o map[string]any) { o["spec"].(map[string]any)["model"] = "n" }); code != 403 {
		t.Errorf("another model on an old one: %d, want 403", code)
	}
	if code := put(func(o map[string]any) { o["spec"] = of("x", `{`+good+`,"anthropic":{`+url+`}}`)["spec"] }); code != 200 {
		t.Errorf("an old one moves to the gateway: %d", code)
	}
}
