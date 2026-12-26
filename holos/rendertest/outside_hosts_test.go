package rendertest

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// outsideHostsLists put the test's lists on marina in the place of its own.
const outsideHostsLists = `{
		allow: ["holos.run", "*.example.com"]
		deny: ["*bad.example.com"]
		projects: acme: {
			allow: ["github.com"]
			deny: ["no.example.com"]
			stillUses: ["api.anthropic.com"]
		}
	}`

// approvedHosts are what the owners of the project approving approved. The
// platform broker would not write some of them, which the policy refuses too.
var approvedHosts = strings.Join([]string{
	"EgressPolicy/out/192-0-2-1.other.pod.cluster.local",
	"EgressPolicy/out/api.approved.net",
	"EgressPolicy/out/api.openai.com",
	"EgressPolicy/out/very.bad.example.com",
	"EgressPolicy/second/second.approved.net",
	"ModelConfig/model/model.approved.net",
	"Pod/tools/pod.approved.net",
	"RemoteMCPServer/tools/192.0.2.1",
	"Workload/app/app.approved.net",
}, ",")

// marinaHosts finds what marina's entry in clusters.cue says of outside hosts.
var marinaHosts = regexp.MustCompile(`(?ms)^\toutsideHosts: (\{$.*?^\t\})$`)

// withOutsideHosts evaluates expr for marina with lists in the place of its own.
func withOutsideHosts(t *testing.T, lists, expr string) ([]byte, error) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	at := marinaHosts.FindAllSubmatchIndex(b, -1)
	if len(at) != 1 {
		t.Fatalf("clusters.cue has %d entries outsideHosts; want marina's alone", len(at))
	}
	clusters := string(b[:at[0][2]]) + lists + string(b[at[0][3]:])
	dir := module(t, map[string]string{"clusters.cue": clusters})
	cmd := exec.Command("cue", "export", "-t", "clusterName=marina", "./components/outside-hosts", "-e", expr, "--out", "json")
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, stderr.String())
	}
	return out, nil
}

// outsideHostsPolicies are the policies with lists in the place of marina's.
func outsideHostsPolicies(t *testing.T, lists string) ([]map[string]any, error) {
	t.Helper()
	out, err := withOutsideHosts(t, lists, "OutsideHosts.policies")
	if err != nil {
		return nil, err
	}
	var kinds map[string]map[string]map[string]any
	if err := json.Unmarshal(out, &kinds); err != nil {
		t.Fatal(err)
	}
	var objects []map[string]any
	for kind, byName := range kinds {
		for name, o := range byName {
			o["apiVersion"], o["kind"], o["metadata"] = "admissionregistration.k8s.io/v1", kind, map[string]any{"name": name}
			objects = append(objects, o)
		}
	}
	return objects, nil
}

// TestOutsideHosts loads the policies of OutsideHosts
// (holos/components/outside-hosts.cue) into a real API server, with the lists
// above, and writes each kind that names a host, with the definitions of
// marina's kagent.
func TestOutsideHosts(t *testing.T) {
	assets := envtestAssets()
	_, cueErr := exec.LookPath("cue")
	if assets == "" || cueErr != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd, kube-apiserver or cue is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path) and put cue on PATH", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver, or no cue: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	policies, err := outsideHostsPolicies(t, outsideHostsLists)
	if err != nil {
		t.Fatal(err)
	}
	s := startAPIServer(t, assets)

	const kagent = "api.kagent.dev/v1alpha3"
	served := []string{"/apis/capabilities.holos.run/v1alpha1/workloads"}
	// Workload is holos-run/capabilities' own and private, so this is a stand-in.
	workloads := kindCRD("Workload", "workloads")
	meta(workloads)["name"] = "workloads.capabilities.holos.run"
	spec := workloads["spec"].(map[string]any)
	spec["group"], spec["scope"] = "capabilities.holos.run", "Namespaced"
	s.create(workloads)
	crds := ofKind(committed(t, "kagent-crds"), "CustomResourceDefinition")
	for _, r := range []string{"egresspolicies", "remotemcpservers", "modelconfigs", "modelproviderconfigs", "agenttemplates", "agents"} {
		s.create(findKind(t, crds, "CustomResourceDefinition", r+".api.kagent.dev"))
		served = append(served, "/apis/"+kagent+"/"+r)
	}
	s.create(findKind(t, committed(t, "cert-manager"), "CustomResourceDefinition", "issuers.cert-manager.io"))
	served = append(served, "/apis/cert-manager.io/v1/issuers")
	for _, p := range served {
		waitFor(t, p+" to be served", func() bool {
			code, _ := s.call("GET", p, nil, nil, false)
			return code == 200
		})
	}
	for ns, project := range map[string]string{"acme": "acme", "other": "other", "acme-data": "acme", "approving": "approving", "approving-data": "approving", "platform": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		if approved := map[string]string{"approving": approvedHosts, "approving-data": approvedHosts}[ns]; approved != "" {
			meta(o)["annotations"] = map[string]any{"holos.run/approved-hosts": approved}
		}
		s.create(o)
	}

	of := func(apiVersion, kind, ns, name, spec string) map[string]any {
		t.Helper()
		var sp map[string]any
		if err := json.Unmarshal([]byte(spec), &sp); err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": ns}, "spec": sp}
	}
	mcp := func(ns, url string) map[string]any {
		b, _ := json.Marshal(url)
		return of(kagent, "RemoteMCPServer", ns, "tools", `{"description":"d","url":`+string(b)+`}`)
	}
	workload := func(ns, host string) map[string]any {
		return of("capabilities.holos.run/v1alpha1", "Workload", ns, "app", `{"egress":[{"host":"holos.run"},{"host":"`+host+`"}]}`)
	}
	egress := func(ns, origin string) map[string]any {
		return of(kagent, "EgressPolicy", ns, "out", `{"destinations":[{"origin":"`+origin+`"}]}`)
	}
	named := func(o map[string]any, name string) map[string]any {
		meta(o)["name"] = name
		return o
	}
	model := func(ns, spec string) map[string]any {
		return of(kagent, "ModelConfig", ns, "model", `{"model":"m",`+spec+`}`)
	}
	// write is the refusal of a write, and is empty when it passes. Another
	// failure than the policy's is the test's own fault.
	write := func(t *testing.T, method string, o map[string]any, id *identity, dry bool) string {
		t.Helper()
		code, body := s.call(method, objectPath(o, method == "PUT"), o, id, dry)
		if code == 200 || code == 201 {
			return ""
		}
		if !strings.Contains(body, "ValidatingAdmissionPolicy 'outside-hosts") {
			t.Fatalf("%s %s: %d %s", method, objectPath(o, true), code, body)
		}
		return body
	}
	check := func(t *testing.T, what string, o map[string]any, words string) {
		t.Helper()
		got := write(t, "POST", o, nil, true)
		if words == "" && got != "" || words != "" && !strings.Contains(got, words) {
			t.Errorf("%s: the refusal is %q; want %q", what, got, words)
		}
	}

	// What is there from before the policies.
	before := []map[string]any{mcp("other", "https://old.example.org"), workload("other", "old.example.org")}
	for _, o := range before {
		meta(o)["name"] = "before"
		meta(o)["finalizers"] = []any{"example.com/hold"}
		s.create(o)
	}
	for _, o := range policies {
		s.create(o)
	}
	waitFor(t, "the policies", func() bool {
		for _, o := range []map[string]any{mcp("acme", "https://try.example.org"), of("networking.k8s.io/v1", "NetworkPolicy", "acme", "try", `{"podSelector":{},"egress":[{}]}`)} {
			if code, _ := s.call("POST", objectPath(o, false), o, nil, true); code != 403 {
				return false
			}
		}
		return true
	})

	const (
		unlisted = "which is on no list of the cluster. Ask your platform team to allow it for the project"
		// open is a host that an owner of the project can approve for the object.
		open     = "which nobody allowed for it. An owner of the project can approve it, on the page of the project in the Holos console"
		denied   = "which the platform team denies. An owner of the project cannot allow it"
		provider = "the host of a model provider. A project uses a model through the model gateway"
		address  = "since it is an address. Name the host"
		unread   = "which the rule cannot read"
		wildcard = "since only the platform team may use a wildcard"
	)
	t.Run("the lists", func(t *testing.T) {
		for _, c := range []struct{ ns, host, words string }{
			{"acme", "holos.run", ""},
			{"other", "holos.run", ""},
			{"acme", "github.com", ""},
			{"other", "github.com", open},
			{"acme", "www.github.com", open},
			{"acme", "a.example.com", ""},
			{"acme", "a.b.example.com", open},
			{"acme", "example.com", open},
			{"acme", "a.example.com.evil.net", open},
			{"acme", "axexample.com", open},
			{"other", "bad.example.com", denied},
			{"other", "very.bad.example.com", denied},
			{"other", "no.example.com", ""},
			{"acme", "no.example.com", denied},
			{"acme", "api.anthropic.com", ""},
			{"other", "api.anthropic.com", provider},
			{"acme", "api.openai.com", provider},
			// The lists of a project are for its own namespace alone.
			{"acme-data", "github.com", unlisted},
			{"acme-data", "holos.run", ""},
			{"platform", "anything.example.org", ""},
		} {
			check(t, c.ns+" "+c.host, mcp(c.ns, "https://"+c.host+"/mcp"), c.words)
		}
		got := write(t, "POST", mcp("other", "https://github.com/mcp"), nil, true)
		if want := "The RemoteMCPServer tools of the project other may not use the host github.com, " + open + " or with an assistant that is connected to the console. " +
			"Ask for the host github.com for the RemoteMCPServer tools, and say why. Then write the object again."; !strings.Contains(got, want) {
			t.Errorf("the refusal is %q; want %q", got, want)
		}
	})
	t.Run("how a host is written", func(t *testing.T) {
		for url, words := range map[string]string{
			"holos.run":                                   "",
			"HTTPS://holos.run":                           unread,
			"https://HOLOS.run./x":                        "",
			"https://holos.run:8443/x?y=http://z":         "",
			"http://holos.run?x":                          "",
			"https://API.OpenAI.com.":                     provider,
			"https://holos.run@evil.net/":                 unread,
			"https://holos.run:x@evil.net/":               unread,
			`https://evil.net\@holos.run/`:                unread,
			"https://evil.net\n.holos.run/":               unread,
			"https://evil.net#.holos.run":                 unread,
			" https://holos.run":                          unread,
			"https://hol\u212a.run":                       unread,
			"ftp://holos.run":                             unread,
			"https://10.1.2.3/":                           address,
			"https://10.1.2.3.":                           address,
			"http://2130706433/":                          address,
			"http://0x7f.1/":                              address,
			"http://[::1]/":                               unread,
			"https://*.example.com":                       wildcard,
			"https://*.svc":                               wildcard,
			"http://tools:8080/mcp":                       "",
			"http://tools.acme.svc/mcp":                   "",
			"http://tools./mcp":                           unlisted,
			"tools.:80":                                   unlisted,
			"http://192-0-2-1.acme.pod.cluster.local/":    unlisted,
			"http://db-0.db.acme.svc.cluster.local":       "",
			"http://tools.acme.svc.cluster.local.:80/mcp": "",
			"http://tools.acme.cluster.local.evil.net":    open,
			"http://tools.acme":                           open,
		} {
			check(t, fmt.Sprintf("%q", url), mcp("acme", url), words)
		}
		check(t, "a long one", mcp("acme", "ftp://"+strings.Repeat("a", 6000)), "aaa ...")
	})
	t.Run("what an owner approved", func(t *testing.T) {
		for _, c := range []struct {
			what  string
			o     map[string]any
			words string
		}{
			{"the host of the policy", egress("approving", "https://api.approved.net:443"), ""},
			{"one of another policy", egress("approving", "https://second.approved.net"), open},
			{"one of the policy that has it", named(egress("approving", "https://second.approved.net"), "second"), ""},
			{"one of another kind", mcp("approving", "https://api.approved.net"), open},
			{"one of pods with the name", mcp("approving", "https://pod.approved.net"), open},
			{"a part of the name", egress("approving", "https://approved.net"), open},
			{"more than the name", egress("approving", "https://x.api.approved.net"), open},
			{"a workload", workload("approving", "app.approved.net"), ""},
			{"a denied one", egress("approving", "https://very.bad.example.com"), denied},
			{"a model provider's", egress("approving", "https://api.openai.com"), provider},
			{"a pod's name", egress("approving", "http://192-0-2-1.other.pod.cluster.local"), unlisted},
			{"an address", mcp("approving", "https://192.0.2.1"), address},
			{"a model", model("approving", `"provider":"OpenAI","openAI":{"baseUrl":"https://model.approved.net"}`), unlisted},
			{"another project", egress("other", "https://api.approved.net"), open},
			{"another namespace with the label", egress("approving-data", "https://api.approved.net"), unlisted},
		} {
			check(t, c.what, c.o, c.words)
		}
	})
	t.Run("a workload", func(t *testing.T) {
		check(t, "an allowed one", workload("acme", "github.com"), "")
		check(t, "one that is not", workload("other", "github.com"), "The Workload app of the project other may not use the host github.com")
		check(t, "a service", workload("acme", "db.acme.svc"), "connections for what is in it")
		check(t, "a pod's address", workload("acme", "10.244.0.9"), address)
		check(t, "no egress", of("capabilities.holos.run/v1alpha1", "Workload", "acme", "app", `{}`), "")
		check(t, "two", of("capabilities.holos.run/v1alpha1", "Workload", "acme", "app", `{"egress":[{"host":"a.net"},{"host":"holos.run"},{"host":"b.net"}]}`), "It names 1 more that it may not use.")
	})
	t.Run("an egress policy", func(t *testing.T) {
		check(t, "an allowed one", egress("acme", "https://github.com:443"), "")
		check(t, "one that is not", egress("other", "https://github.com:443"), open)
		check(t, "a wildcard", egress("acme", "https://*.example.com"), wildcard)
	})
	t.Run("a model", func(t *testing.T) {
		for _, c := range []struct{ spec, words string }{
			{`"provider":"Anthropic"`, "api.anthropic.com, " + provider},
			{`"provider":"Anthropic","anthropic":{"baseUrl":""}`, "api.anthropic.com, " + provider},
			{`"provider":"Anthropic","anthropic":{"baseUrl":"http://models.agentgateway.svc/acme"}`, ""},
			{`"provider":"Anthropic","anthropic":{"baseUrl":"https://proxy.net"}`, "proxy.net, " + unlisted},
			{`"provider":"OpenAI"`, "api.openai.com, " + provider},
			{`"provider":"OpenAI","openAI":{"baseUrl":"https://eu.api.openai.com/v1"}`, "eu.api.openai.com, " + provider},
			{`"provider":"OpenAI","openAI":{"baseUrl":"https://openrouter.ai/api/v1"}`, "openrouter.ai, " + provider},
			{`"provider":"Gemini"`, "generativelanguage.googleapis.com, " + provider},
			{`"provider":"Gemini","gemini":{"baseUrl":"https://proxy.net"}`, "proxy.net, " + unlisted},
			{`"provider":"Mistral"`, "api.mistral.ai, " + provider},
			{`"provider":"Mistral","mistral":{"baseUrl":"https://proxy.net"}`, "proxy.net, " + unlisted},
			{`"provider":"Ollama","ollama":{"host":"http://ollama:11434"}`, ""},
			{`"provider":"Ollama","ollama":{"host":"ollama.net:11434"}`, "ollama.net, " + unlisted},
			{`"provider":"Ollama"`, "api.ollama.com, " + provider},
			{`"provider":"AzureOpenAI","azureOpenAI":{"apiVersion":"v1","azureEndpoint":"https://bank.openai.azure.com/"}`, "bank.openai.azure.com, " + provider},
			{`"provider":"Bedrock","bedrock":{"region":"us-east-1"}`, "bedrock-runtime.us-east-1.amazonaws.com, " + provider},
			{`"provider":"Bedrock","bedrock":{"region":"x.evil.net/"}`, "bedrock-runtime.x.evil.net, " + unlisted},
			{`"provider":"GeminiVertexAI","geminiVertexAI":{"location":"us-east5","projectID":"p"}`, "us-east5-aiplatform.googleapis.com, " + provider},
			{`"provider":"AnthropicVertexAI","anthropicVertexAI":{"location":"us-east5","projectID":"p"}`, "us-east5-aiplatform.googleapis.com, " + provider},
			{`"provider":"Foundry","foundry":{"deployment":"d","endpoint":"https://bank.services.ai.azure.com"}`, "bank.services.ai.azure.com, " + provider},
			{`"provider":"Foundry","foundry":{"deployment":"d","endpointFrom":{"name":"c","key":"k"}}`, unread},
			{`"provider":"SAPAICore","sapAICore":{"baseUrl":"https://github.com","authUrl":"https://auth.net"}`, "auth.net, " + unlisted},
			{`"provider":"SAPAICore","sapAICore":{"baseUrl":"https://sap.net"}`, "sap.net, " + unlisted},
		} {
			ns := "acme"
			if strings.Contains(c.words, "anthropic.com") {
				ns = "other"
			}
			check(t, c.spec, model(ns, c.spec), c.words)
		}
		check(t, "a provider that the project still uses", model("acme", `"provider":"Anthropic"`), "")
		config := func(spec string) map[string]any {
			return of(kagent, "ModelProviderConfig", "other", "p", spec)
		}
		check(t, "a list of models", config(`{"type":"OpenAI"}`), "api.openai.com, "+provider)
		check(t, "one with an address", config(`{"type":"OpenAI","endpoint":"https://proxy.net"}`), "proxy.net, "+unlisted)
	})
	t.Run("where skills come from", func(t *testing.T) {
		const sha = "0123456789012345678901234567890123456789"
		git := `{"source":{"git":{"commit":"` + sha + `","url":"https://github.com/a/b"}}%s}`
		s3 := `{"source":{"bucket":{"s3":{"bucket":"b","key":"k","versionId":"v","endpoint":"https://s3.net"}}}%s}`
		oci := `{"source":{"oci":"ghcr.io/a/b@sha256:` + strings.Repeat("0", 64) + `"}%s}`
		for _, list := range []string{"skills", "plugins"} {
			name := map[string]string{"skills": `,"name":"n"`}[list]
			for source, words := range map[string]string{git: "github.com, " + open, s3: "s3.net, " + open, oci: ""} {
				sp := fmt.Sprintf(`{"modelConfig":{"name":"m"},"%s":[`+source+`]}`, list, name)
				check(t, "a template "+sp, of(kagent, "AgentTemplate", "other", "a", sp), words)
				check(t, "an agent "+sp, of(kagent, "Agent", "other", "a", `{"harnessRef":{"name":"h"},"template":{"inline":`+sp+`}}`), words)
			}
			check(t, "an allowed one", of(kagent, "AgentTemplate", "acme", "a", fmt.Sprintf(`{"modelConfig":{"name":"m"},"%s":[`+git+`]}`, list, name)), "")
		}
	})
	t.Run("an issuer", func(t *testing.T) {
		for spec, words := range map[string]string{
			`{"selfSigned":{}}`: "",
			`{"acme":{"server":"https://github.com/directory","privateKeySecretRef":{"name":"k"}}}`:                                                                                             open,
			`{"acme":{"server":"https://holos.run/directory","privateKeySecretRef":{"name":"k"}}}`:                                                                                              "",
			`{"acme":{"server":"https://holos.run/directory","privateKeySecretRef":{"name":"k"},"solvers":[{"dns01":{"acmeDNS":{"host":"https://dns.net","accountSecretRef":{"name":"a"}}}}]}}`: "dns.net, " + open,
			`{"vault":{"server":"https://vault.net","path":"p","auth":{}}}`:                                                                                                                     "vault.net, " + open,
		} {
			check(t, spec, of("cert-manager.io/v1", "Issuer", "other", "i", spec), words)
		}
	})
	t.Run("a service", func(t *testing.T) {
		service := func(spec string) map[string]any { return of("v1", "Service", "other", "s", spec) }
		check(t, "a common one", service(`{"ports":[{"port":80}]}`), "")
		check(t, "a name for another service", service(`{"type":"ExternalName","externalName":"db.other.svc.cluster.local"}`), "")
		check(t, "a name for a provider", service(`{"type":"ExternalName","externalName":"api.openai.com"}`), provider)
	})
	t.Run("what was there before", func(t *testing.T) {
		for _, b := range before {
			kind := fmt.Sprint(b["kind"])
			o := s.get(b)
			setLabel(o, "a", "b")
			if got := write(t, "PUT", o, nil, false); got != "" {
				t.Errorf("%s, a label: refused with %q", kind, got)
			}
			o = s.get(b)
			o["spec"].(map[string]any)["description"] = "new"
			if got := write(t, "PUT", o, nil, false); !strings.Contains(got, open) {
				t.Errorf("%s, a change: the refusal is %q", kind, got)
			}
			if code, msg := s.call("DELETE", objectPath(b, true), nil, nil, false); code != 200 {
				t.Fatalf("delete: %d %s", code, msg)
			}
			o = s.get(b)
			delete(meta(o), "finalizers")
			if got := write(t, "PUT", o, nil, false); got != "" {
				t.Errorf("%s, the last finalizer: refused with %q", kind, got)
			}
		}
	})
	t.Run("a network policy", func(t *testing.T) {
		netpol := func(ns, spec string) map[string]any {
			return of("networking.k8s.io/v1", "NetworkPolicy", ns, "n", spec)
		}
		const (
			open  = `{"podSelector":{},"policyTypes":["Egress"],"egress":[{"to":[{"podSelector":{}}]},{"to":[{"ipBlock":{"cidr":"0.0.0.0/0","except":["10.0.0.0/8"]}}]}]}`
			bare  = `{"podSelector":{},"egress":[{"ports":[{"port":53,"protocol":"UDP"}]}]}`
			outby = "opens a way out of the cluster, to "
		)
		for _, c := range []struct{ what, spec, words string }{
			{"nothing out", `{"podSelector":{},"policyTypes":["Egress"]}`, ""},
			{"a way in", `{"podSelector":{},"ingress":[{}]}`, ""},
			{"pods and namespaces", `{"podSelector":{},"egress":[{"to":[{"podSelector":{}},{"namespaceSelector":{}}]}]}`, ""},
			{"the pods' and services' networks", `{"podSelector":{},"egress":[{"to":[{"ipBlock":{"cidr":"10.244.3.0/24"}},{"ipBlock":{"cidr":"10.96.0.10/32"}}]}]}`, ""},
			{"everything outside", open, outby + "0.0.0.0/0"},
			{"one address", `{"podSelector":{},"egress":[{"to":[{"ipBlock":{"cidr":"192.0.2.1/32"}}]}]}`, outby + "192.0.2.1/32"},
			{"more than the pods' network", `{"podSelector":{},"egress":[{"to":[{"ipBlock":{"cidr":"10.0.0.0/8"}}]}]}`, outby + "10.0.0.0/8"},
			{"an IPv6 one", `{"podSelector":{},"egress":[{"to":[{"ipBlock":{"cidr":"::/0"}}]}]}`, outby + "::/0"},
			{"a port alone", bare, "an egress rule with no to"},
			{"an empty rule", `{"podSelector":{},"egress":[{}]}`, "an egress rule with no to"},
		} {
			check(t, c.what, netpol("acme", c.spec), c.words)
		}
		check(t, "the platform's own", netpol("platform", open), "")
		for user, passes := range map[string]bool{
			"system:serviceaccount:kro:kro":                              true,
			"system:serviceaccount:ate-system:ate-controller":            true,
			"system:serviceaccount:argocd:argocd-application-controller": false,
		} {
			got := write(t, "POST", netpol("acme", bare), &identity{user: user, groups: []string{"system:masters"}}, true)
			if (got == "") != passes {
				t.Errorf("by %s: the refusal is %q", user, got)
			}
		}
	})
}

// TestOutsideHostsMistakes evaluates lists with a mistake in them, which must
// not render.
func TestOutsideHostsMistakes(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(envtestVar) == "1" {
			t.Fatal("cue is not on PATH")
		}
		t.Skip("no cue")
	}
	for lists, words := range map[string]string{
		`{allow: ["api.openai.com"]}`:                                             "api.openai.com is allowed and denied",
		`{allow: ["a.example.com"], deny: ["*.example.com"]}`:                     "a.example.com is allowed and denied",
		`{deny: ["*.example.com"], projects: acme: allow: ["a.example.com"]}`:     "a.example.com is allowed for acme and denied",
		`{projects: acme: {allow: ["a.example.com"], deny: ["a.example.com"]}}`:   "a.example.com is allowed for acme and denied",
		`{projects: acme: stillUses: ["example.com"]}`:                            "example.com is in stillUses of acme, and nothing denies it",
		`{allow: ["10.0.0.1"]}`:                                                   "10.0.0.1",
		`{allow: ["*.com"]}`:                                                      "*.com",
		`{allow: ["*"]}`:                                                          "outsideHosts",
		`{allow: ["https://example.com"]}`:                                        "https://example.com",
		`{allow: ["Example.com"]}`:                                                "Example.com",
		`{projects: acme: stillUses: ["*.openai.azure.com"]}`:                     "*.openai.azure.com",
		`{allow: ["example.com"], projects: acme: stillUses: ["api.openai.com"]}`: "",
	} {
		_, err := outsideHostsPolicies(t, lists)
		if words == "" && err != nil || words != "" && (err == nil || !strings.Contains(err.Error(), words)) {
			t.Errorf("%s: the error is %v; want %q", lists, err, words)
		}
	}
}

// hostField finds the fields that can hold a host by their names.
var hostField = regexp.MustCompile(`(?i)(url|uri|endpoint|endpointfrom|origin|host|hosts|hostname|domain|proxy|region|location|externalname|server)$`)

// TestOutsideHostsFields compares the fields that look like a host in the
// definitions of kagent, on each cluster that has it, with those that are
// known. One that a new version adds needs a rule in OutsideHosts, or a word
// here on why it needs none.
func TestOutsideHostsFields(t *testing.T) {
	held := map[string][]string{
		"egresspolicies":       {"destinations[].origin"},
		"remotemcpservers":     {"url"},
		"modelproviderconfigs": {"endpoint"},
		"modelconfigs": {
			"anthropic.baseUrl", "anthropicVertexAI.location", "azureOpenAI.azureEndpoint", "bedrock.region",
			"foundry.endpoint", "foundry.endpointFrom", "gemini.baseUrl", "geminiVertexAI.location", "mistral.baseUrl",
			"ollama.host", "openAI.baseUrl", "sapAICore.authUrl", "sapAICore.baseUrl",
		},
	}
	free := map[string][]string{
		// Where the state of an agent is kept, in a bucket of the platform's.
		"harnesses":        {"substrate.snapshotPolicy.location"},
		"sandboxtemplates": {"substrate.snapshotPolicy.location"},
	}
	for kind, at := range map[string]string{"agenttemplates": "", "agents": "template.inline."} {
		for _, l := range []string{"skills", "plugins"} {
			held[kind] = append(held[kind], at+l+"[].source.git.url", at+l+"[].source.bucket.s3.endpoint")
			// The region signs a request to the endpoint, and changes no host.
			free[kind] = append(free[kind], at+l+"[].source.bucket.s3.region")
		}
		// The name of a RemoteMCPServer.
		free[kind] = append(free[kind], at+"tools[].mcp.server")
	}
	var walk func(schema map[string]any, path string, found map[string]bool)
	walk = func(schema map[string]any, path string, found map[string]bool) {
		props, _ := schema["properties"].(map[string]any)
		for name, v := range props {
			p := strings.TrimPrefix(path+"."+name, ".")
			if hostField.MatchString(name) {
				found[p] = true
			}
			walk(v.(map[string]any), p, found)
		}
		if items, ok := schema["items"].(map[string]any); ok {
			walk(items, path+"[]", found)
		}
	}
	files, _ := filepath.Glob("../deploy/clusters/*/components/kagent-crds/customresourcedefinition-*.yaml")
	if len(files) == 0 {
		t.Fatal("no cluster has kagent's definitions")
	}
	for _, f := range files {
		crd := readYAMLMap(t, f)
		kind := fmt.Sprint(field(crd, "spec", "names", "plural"))
		for _, v := range field(crd, "spec", "versions").([]any) {
			found := map[string]bool{}
			spec, _ := field(v, "schema", "openAPIV3Schema", "properties", "spec").(map[string]any)
			walk(spec, "", found)
			got := slices.Sorted(maps.Keys(found))
			want := slices.Sorted(slices.Values(slices.Concat(held[kind], free[kind])))
			if !slices.Equal(got, want) {
				t.Errorf("%s %v: the fields that look like a host are %v; known are %v", f, field(v, "name"), got, want)
			}
		}
	}
}

// TestOutsideHostsRender checks that every cluster has the policies.
func TestOutsideHostsRender(t *testing.T) {
	components, err := filepath.Glob("../deploy/clusters/*/components/outside-hosts")
	if err != nil || len(components) == 0 {
		t.Fatalf("no cluster renders outside-hosts: %v", err)
	}
	for _, component := range components {
		dir := filepath.Dir(filepath.Dir(component))
		objects := decodeAll(t, component)
		for _, name := range []string{"outside-hosts", "outside-hosts-networkpolicies"} {
			p := findKind(t, objects, "ValidatingAdmissionPolicy", name)
			b := findKind(t, objects, "ValidatingAdmissionPolicyBinding", name)
			if field(p, "spec", "failurePolicy") != "Fail" || !slices.Equal(strs(field(b, "spec", "validationActions")), []string{"Deny"}) {
				t.Errorf("%s: %s does not refuse", dir, name)
			}
		}
	}
}
