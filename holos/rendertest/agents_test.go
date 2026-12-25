package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	agentsPolicy   = "capability-agents-"
	refusedKinds   = "kagent-refused-kinds"
	kagentIdentity = "system:serviceaccount:kagent:kagent-controller"
	agentsStart    = "The project acme cannot use the capability agents on the cluster marina in this way: "
)

// kagentServer is a real API server with marina's definitions of the kinds, the
// project acme, and marina's policies whose name begins with one of names.
func kagentServer(t *testing.T, kinds []string, names ...string) *apiServer {
	t.Helper()
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	crds := committed(t, "kagent-crds")
	for _, kind := range kinds {
		s.create(findKind(t, crds, "CustomResourceDefinition", kind+".api.kagent.dev"))
	}
	for _, kind := range kinds {
		path := "/apis/api.kagent.dev/v1alpha3/" + kind
		waitFor(t, path+" to be served", func() bool {
			code, _ := s.call("GET", path, nil, nil, false)
			return code == 200
		})
	}
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "acme"}}
	setLabel(ns, "holos.run/project", "acme")
	s.create(ns)
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "platform"}})
	loaded := 0
	for _, kind := range []string{"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding"} {
		for _, o := range ofKind(committed(t, "kagent"), kind) {
			name := fmt.Sprint(meta(o)["name"])
			if slices.ContainsFunc(names, func(n string) bool {
				return strings.HasPrefix(name, n) && (n != agentsPolicy || strings.Contains(name, "."))
			}) {
				s.create(o)
				loaded++
			}
		}
	}
	if loaded == 0 {
		t.Fatalf("marina has no policy of %v", names)
	}
	return s
}

func kagentObject(t *testing.T, kind, name, spec string) map[string]any {
	t.Helper()
	var sp map[string]any
	if err := json.Unmarshal([]byte(spec), &sp); err != nil {
		t.Fatalf("%s: %v", spec, err)
	}
	return map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": kind,
		"metadata": map[string]any{"name": name, "namespace": "acme"}, "spec": sp}
}

// everyoneAdmin gives everyone the rights of a cluster admin, so that only the policies refuse.
func everyoneAdmin(s *apiServer) {
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
}

func person(user string) identity {
	return identity{user: user, groups: []string{"system:authenticated"}}
}

// TestAgentRules writes Agents, AgentTemplates and Harnesses of a project under
// marina's rules (components/kagent/agents.cue) as a person, as kagent's
// controller, which writes for kagent's page and API, as Argo CD and as KRO.
func TestAgentRules(t *testing.T) {
	s := kagentServer(t, []string{"agents", "agenttemplates", "harnesses", "remotemcpservers"}, agentsPolicy, harnessGuard)
	everyoneAdmin(s)
	ann := person("oidc:ann@example.com")
	waitFor(t, "the rules", func() bool {
		o := kagentObject(t, "Agent", "new", `{"harnessRef":{"name":"kagent"},"template":{"inline":{"systemPromptFrom":{"name":"a","key":"b"}}}}`)
		code, _ := s.call("POST", objectPath(o, false), o, &ann, true)
		h := kagentObject(t, "Harness", "new", `{"claude":{},"substrate":{"workerPoolRef":{"name":"agents"},"snapshotPolicy":{"location":"s3://substrate/acme/"}}}`)
		two, _ := s.call("POST", objectPath(h, false), h, &ann, true)
		g := kagentObject(t, "Harness", "kagent", `{"byo":{},"workload":{"image":"ghcr.io/holos-run/a`+harnessDigest+`","command":["/a"]},"substrate":{"workerPoolRef":{"name":"agents"},"snapshotPolicy":{"location":"s3://substrate/acme/"}}}`)
		three, _ := s.call("POST", objectPath(g, false), g, &ann, true)
		return code == 403 && two == 403 && three == 403
	})
	refused := func(t *testing.T, o map[string]any, want []string) {
		t.Helper()
		for _, user := range []string{ann.user, kagentIdentity, asKRO.user, asArgoCD.user} {
			id := person(user)
			code, got := s.call("POST", objectPath(o, false), o, &id, true)
			if len(want) == 0 {
				if code != 201 {
					t.Errorf("%s: %d %s, want it admitted", user, code, got)
				}
				continue
			}
			if code != 403 {
				t.Errorf("%s: %d %s, want it refused", user, code, got)
			}
			for _, w := range append([]string{agentsStart, "Ask the platform team."}, want...) {
				if !strings.Contains(got, w) {
					t.Errorf("%s: refused with %q, want %q", user, got, w)
				}
			}
		}
	}

	long := func(n int) string { return strings.Repeat("é", n) }
	tools := func(n int) string {
		return strings.TrimSuffix(strings.Repeat(`{"mcp":{"server":{"kind":"RemoteMCPServer","name":"a"}}},`, n), ",")
	}
	const (
		commit = "0123456789abcdef0123456789abcdef01234567"
		model  = `"modelConfig":{"name":"m"}`
		// AT stands for the path of the template in the object.
		source = "[].source has to be one that the platform approved: a git url that begins with https://github.com/holos-run/, or an oci image that begins with ghcr.io/holos-run/ or docker.io/onyxdotapp/, with its digest"
	)
	git := func(url string) string {
		return `{"skills":[{"name":"s","source":{"git":{"url":"` + url + `","commit":"` + commit + `"}}}]}`
	}
	oci := func(image string) string {
		return `{"plugins":[{"source":{"oci":"` + image + `"}}]}`
	}
	for _, c := range []struct {
		name, template string
		want           []string
	}{
		{"nothing but a model", `{` + model + `}`, nil},
		{"each field", `{` + model + `,"description":"d","systemPrompt":"p","outputSchema":{"type":"object"},"outputSchemaStrict":true,
			"tools":[{"mcp":{"server":{"kind":"RemoteMCPServer","name":"a"},"tools":["x"],"requireApproval":true}},{"subAgent":{"name":"b","description":"d","templateRef":{"name":"b"}}}],
			"skills":[{"name":"s","source":{"git":{"url":"https://github.com/holos-run/skills.git","commit":"` + commit + `"},"path":"a/b"}}],
			"plugins":[{"source":{"oci":"ghcr.io/holos-run/plugins/one:v1` + harnessDigest + `"},"skills":["x"]}]}`, nil},
		{"the longest prompt", `{"systemPrompt":"` + long(32768) + `"}`, nil},
		{"a longer prompt", `{"systemPrompt":"` + long(32769) + `"}`, []string{"AT.systemPrompt may have at most 32768 characters"}},
		{"a long description", `{"description":"` + long(1025) + `"}`, []string{"AT.description may have at most 1024 characters"}},
		{"a long description of a subagent", `{"tools":[{"subAgent":{"name":"b","description":"` + long(1025) + `","templateRef":{"name":"b"}}}]}`, []string{"AT.tools[].subAgent.description may have at most 1024 characters"}},
		{"the most tools", `{"tools":[` + tools(20) + `]}`, nil},
		{"more tools", `{"tools":[` + tools(21) + `]}`, []string{"AT.tools may have at most 20 entries"}},
		{"a prompt from a ConfigMap", `{"systemPromptFrom":{"name":"a","key":"b"}}`, []string{"a project may not set AT.systemPromptFrom", "write the instructions in AT.systemPrompt, and not in a ConfigMap"}},
		{"a schema from a ConfigMap", `{"outputSchemaFrom":{"name":"a","key":"b"}}`, []string{"a project may not set AT.outputSchemaFrom", "write the schema in AT.outputSchema, and not in a ConfigMap"}},
		{"a prompt template", `{"systemPrompt":"p","promptTemplate":{"dataSources":[{"name":"a"}]}}`, []string{"a project may not set AT.promptTemplate", "take out AT.promptTemplate"}},
		{"a model of another project", `{"modelConfig":{"name":"m","namespace":"other"}}`, []string{"a project may not set AT.modelConfig.namespace"}},
		{"a tool server of another project", `{"tools":[{"mcp":{"server":{"kind":"RemoteMCPServer","name":"a","namespace":"other"}}}]}`, []string{"a project may not set AT.tools[].mcp.server.namespace"}},
		{"a skill from another owner", git("https://github.com/someone/skills"), []string{"AT.skills" + source}},
		{"a skill from an owner whose name begins the same", git("https://github.com/holos-runner/skills"), []string{"AT.skills" + source}},
		{"a skill from a host whose name begins the same", git("https://github.com.example.com/holos-run/skills"), []string{"AT.skills" + source}},
		{"a skill up the path", git("https://github.com/holos-run/../someone/skills"), []string{"AT.skills" + source}},
		{"a skill up an escaped path", git("https://github.com/holos-run/%2e%2e/someone/skills"), []string{"AT.skills" + source}},
		{"a skill with a query", git("https://github.com/holos-run/skills?a=b"), []string{"AT.skills" + source}},
		{"a skill from a host with a user", git("https://github.com/holos-run/@example.com/skills"), []string{"AT.skills" + source}},
		{"a skill with no TLS", git("http://github.com/holos-run/skills"), []string{"AT.skills" + source}},
		{"a plugin from another registry", oci("docker.io/someone/plugin" + harnessDigest), []string{"AT.plugins" + source}},
		{"a skill from a bucket", `{"skills":[{"name":"s","source":{"bucket":{"s3":{"endpoint":"https://s3.example.com","bucket":"b","key":"k","region":"r","versionId":"v"}}}}]}`, []string{"a project may not set AT.skills[].source.bucket", "AT.skills" + source}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for at, o := range map[string]map[string]any{
				"spec.template.inline": kagentObject(t, "Agent", "new", `{"harnessRef":{"name":"kagent"},"egressPolicyRefs":[{"name":"telemetry"}],"template":{"inline":`+c.template+`}}`),
				"spec":                 kagentObject(t, "AgentTemplate", "new", c.template),
			} {
				var want []string
				for _, w := range c.want {
					want = append(want, strings.ReplaceAll(strings.ReplaceAll(w, "AT.", at+"."), "AT", at))
				}
				refused(t, o, want)
			}
		})
	}
	refused(t, kagentObject(t, "Agent", "new", `{"harnessRef":{"name":"own"},"template":{"ref":{"name":"shared"}}}`), nil)

	const (
		image     = `"image":"ghcr.io/holos-run/team/mine:v1` + harnessDigest + `"`
		command   = `"command":["/a"]`
		substrate = `"substrate":{"workerPoolRef":{"name":"agents"},"snapshotPolicy":{"location":"s3://substrate/acme/"}}`
		imageRule = "spec.workload.image has to be an image that begins with ghcr.io/holos-run/ or docker.io/onyxdotapp/, with its digest"
		kindRule  = "a harness of a project has spec.byo"
		place     = "spec.substrate.snapshotPolicy.location has to be s3://substrate/<the project>/"
	)
	own := `{"byo":{},"workload":{` + image + `,` + command + `,"args":["-x"]},"env":[{"name":"A","value":"b"}],` + substrate + `}`
	for _, c := range []struct {
		name, spec string
		want       []string
	}{
		{"a harness of the project's own", own, nil},
		{"one that kagent ships", `{"kagent":{},` + substrate + `}`, []string{"a project may not set spec.kagent", kindRule, "name one of the platform's harnesses in the Agent", "spec.workload.image is required"}},
		{"one that kagent ships, with an image of the project's", `{"claude":{},"workload":{` + image + `,` + command + `},` + substrate + `}`, []string{"a project may not set spec.claude", kindRule}},
		{"an image from elsewhere", strings.Replace(own, "ghcr.io/holos-run", "ghcr.io/someone", 1), []string{imageRule}},
		{"an image from a registry whose name ends the same", strings.Replace(own, "ghcr.io/holos-run", "example.com/ghcr.io/holos-run", 1), []string{imageRule}},
		{"an image up the path", strings.Replace(own, "team/mine", "../someone/mine", 1), []string{imageRule}},
		{"another worker pool", strings.Replace(own, `"name":"agents"`, `"name":"gvisor"`, 1), []string{"spec.substrate.workerPoolRef.name has to be agents"}},
		{"the snapshots of another project", strings.Replace(own, "/acme/", "/other/", 1), []string{place}},
		{"snapshots beside the project's", strings.Replace(own, "/acme/", "/acme/../other/", 1), []string{place}},
	} {
		t.Run(c.name, func(t *testing.T) { refused(t, kagentObject(t, "Harness", "new", c.spec), c.want) })
	}

	const (
		urlRule = "spec.url has to be http://<a Service of the project>.<the project>.svc."
		server  = `{"url":"http://mcp-orders-proxy.acme.svc.cluster.local:8080/mcp","actorJwt":{"audiences":["orders.acme"]}}`
	)
	at := func(url string) string { return `{"url":"` + url + `"}` }
	for _, c := range []struct {
		name, spec string
		want       []string
	}{
		{"a tool server of the project", server, nil},
		{"one by its short name", at("http://web.acme.svc/mcp"), nil},
		{"one of another project", at("http://mcp-orders-proxy.other.svc.cluster.local:8080/mcp"), []string{urlRule}},
		{"one of a project whose name ends the same", at("http://web.my.acme.svc.cluster.local/mcp"), []string{urlRule}},
		{"one whose host only begins so", at("http://web.acme.svc.cluster.local.example.com/mcp"), []string{urlRule}},
		{"one with a user in front of the host", at("http://web.acme.svc.cluster.local:80@example.com/mcp"), []string{urlRule}},
		{"one of the platform's over TLS", at("https://idp.ate-system.svc/mcp"), []string{urlRule}},
		{"a host outside", at("https://mcp.example.com/v1/mcp?a=b"), nil},
		{"a host outside with no TLS", at("http://mcp.example.com/mcp"), []string{urlRule}},
		{"an address", at("https://192.0.2.1/mcp"), []string{urlRule}},
		{"a token for a service of the platform", strings.Replace(server, "orders.acme", "https://kubernetes.default.svc", 1), []string{"spec.actorJwt.audiences[] has to be <the name of the MCPServer>.<the project>"}},
		{"a token for another project", strings.Replace(server, "orders.acme", "orders.other", 1), []string{"spec.actorJwt.audiences[] has to be"}},
		{"the token of the person", `{"url":"https://mcp.example.com/mcp","tokenPassthrough":true}`, []string{"take out spec.tokenPassthrough"}},
		{"no check of the certificate", `{"url":"https://mcp.example.com/mcp","tls":{"disableVerify":true}}`, []string{"spec.tls.disableVerify"}},
		{"open to other projects", `{"url":"https://mcp.example.com/mcp","allowedNamespaces":{"from":"All"}}`, []string{"spec.allowedNamespaces.from"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			refused(t, kagentObject(t, "RemoteMCPServer", "new", `{"description":"d",`+c.spec[1:]), c.want)
		})
	}

	// The platform's own are the guard's to hold: Argo CD and the program that sets
	// up a project write one as the list says, and nobody else may.
	platform := kagentObject(t, "Harness", "kagent", `{"kagent":{},"workload":{"image":"ghcr.io/kagent-dev/kagent/golang-adk:1`+harnessDigest+`"},`+substrate+`}`)
	setAnnotation(platform, harnessDomain+"approval", "true")
	program := person("system:serviceaccount:capabilities-projects:capabilities-projects")
	if code, got := s.call("POST", objectPath(platform, false), platform, &program, true); code != 201 {
		t.Errorf("the program makes a harness of the list: %d %s", code, got)
	}
	meta(platform)["name"] = "other"
	if code, got := s.call("POST", objectPath(platform, false), platform, &ann, true); code != 403 || !strings.Contains(got, "only the platform may write") {
		t.Errorf("a person writes the platform's annotation to leave the rules: %d %s", code, got)
	}
}

// TestKagentRefusedKinds checks that an editor of a project who writes a kind of
// kagent's that is the platform's reads what to use instead, and not that a right is
// missing, and that kagent's controller can still let such an object go.
func TestKagentRefusedKinds(t *testing.T) {
	s := kagentServer(t, []string{"modelproviderconfigs", "sandboxtemplates"}, refusedKinds)
	s.create(findKind(t, committed(t, "kagent"), "ClusterRole", refusedKinds))
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
		"metadata": map[string]any{"name": "ann", "namespace": "acme"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": refusedKinds},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "oidc:ann@example.com"}},
	})
	for _, to := range []string{"admin", "edit"} {
		if labels, _ := meta(findKind(t, committed(t, "kagent"), "ClusterRole", refusedKinds))["labels"].(map[string]any); labels["rbac.authorization.k8s.io/aggregate-to-"+to] != "true" {
			t.Errorf("the role is not added to %s", to)
		}
	}
	ann := person("oidc:ann@example.com")
	for _, c := range []struct{ kind, spec, want string }{
		{"ModelProviderConfig", `{"type":"OpenAI"}`, "A project may not write a ModelProviderConfig: it holds a provider's key, and the model gateway has the keys; write a ModelConfig"},
		{"SandboxTemplate", `{"workload":{"image":"ghcr.io/holos-run/a` + harnessDigest + `"},"substrate":{"workerPoolRef":{"name":"agents"},"snapshotPolicy":{"location":"s3://substrate/acme/"}}}`, "A project may not write a SandboxTemplate: it runs an image under no limit of the project; write a Workload"},
	} {
		o := kagentObject(t, c.kind, "x", c.spec)
		var got string
		waitFor(t, "the refusal of "+c.kind, func() bool {
			var code int
			code, got = s.call("POST", objectPath(o, false), o, &ann, true)
			return code == 403 && strings.Contains(got, c.want)
		})
		// A namespace that is no project's is the platform team's.
		elsewhere := copyObject(o)
		meta(elsewhere)["namespace"] = "platform"
		if code, msg := s.call("POST", objectPath(elsewhere, false), elsewhere, nil, true); code != 201 {
			t.Errorf("the platform team writes a %s: %d %s", c.kind, code, msg)
		}
	}
}
