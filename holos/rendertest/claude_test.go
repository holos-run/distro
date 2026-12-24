package rendertest

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The platform's Claude kinds (HolosAPI.claude, components/holos-api.cue;
// components/holos-api/claude.cue): three graph-backed Kinds, the KRO
// definitions of their graph kinds, the write guard of the graphs' children,
// and kagent's watch of the claims that opt in (Kagent.claims).

// claudeKinds are the Kinds, by name: their type, their role, the graph kind
// and its plural, which holos-api's ClusterRole lists, and the definition.
var claudeKinds = map[string]struct {
	typ, role, graph, plural, definition string
}{
	"claude-tools":     {"Layer", "tools", "ClaudeToolsGraph", "claudetoolsgraphs", "holos-api-claude-tools"},
	"claude-workspace": {"Layer", "workspace", "ClaudeWorkspaceGraph", "claudeworkspacegraphs", "holos-api-claude-workspace"},
	"claude-agent":     {"Stack", "agent", "ClaudeAgentGraph", "claudeagentgraphs", "holos-api-claude-agent"},
}

// claudeGraphFixture is a graph's name as holos-api makes one, and
// claudeProject the project's namespace.
const (
	claudeGraphFixture = "lg-0123456789abcdef"
	claudeProject      = "tax-assistant"
)

// TestClaudeKinds checks the Kinds on marina, the one cluster that pins
// holosAPI.claude: each is graph-backed with a graph kind of api.holos.run
// that holos-api's ClusterRole may write, and has no containers, data
// services, egress, credentials or readiness; the layers have their roles;
// the agent stack gives no secret to stacks. Every other cluster
// renders none of them, nor their definitions.
func TestClaudeKinds(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		kinds := map[string]map[string]any{}
		defs := map[string]bool{}
		var clusterRole map[string]any
		if !exists(api) {
			continue
		}
		for _, o := range decodeAll(t, api) {
			name := fmt.Sprint(meta(o)["name"])
			switch o["kind"] {
			case "Kind":
				if _, ok := claudeKinds[name]; ok {
					kinds[name] = o
				}
			case "ResourceGraphDefinition":
				defs[name] = true
			case "ClusterRole":
				if name == "holos-api" {
					clusterRole = o
				}
			}
		}
		if cluster != "marina" {
			for name, k := range claudeKinds {
				if kinds[name] != nil || defs[k.definition] {
					t.Errorf("%s: the Claude kind %s or its definition renders, and only marina pins holosAPI.claude", cluster, name)
				}
			}
			continue
		}
		var plurals []string
		for _, r := range clusterRole["rules"].([]any) {
			for _, res := range r.(map[string]any)["resources"].([]any) {
				plurals = append(plurals, fmt.Sprint(res))
			}
		}
		for name, want := range claudeKinds {
			k := kinds[name]
			if k == nil {
				t.Errorf("%s: no Kind %s", cluster, name)
				continue
			}
			if !defs[want.definition] {
				t.Errorf("%s: no definition %s of %s", cluster, want.definition, want.graph)
			}
			spec := k["spec"].(map[string]any)
			if spec["type"] != want.typ || spec["role"] != want.role {
				t.Errorf("%s: %s is a %v of role %v, want a %s of role %s", cluster, name, spec["type"], spec["role"], want.typ, want.role)
			}
			g, _ := spec["graph"].(map[string]any)
			if g["apiVersion"] != "api.holos.run/v1alpha1" || g["kind"] != want.graph {
				t.Errorf("%s: %s's graph is %v, want api.holos.run/v1alpha1 %s", cluster, name, g, want.graph)
			}
			for _, f := range []string{"containers", "dataServices", "egress", "credentials", "readiness"} {
				if _, ok := spec[f]; ok {
					t.Errorf("%s: %s is graph-backed and sets %s", cluster, name, f)
				}
			}
			if !slices.Contains(plurals, want.plural) {
				t.Errorf("%s: holos-api's ClusterRole does not list %s, so it cannot write the graph of %s", cluster, want.plural, name)
			}
		}
		// A dependent stack would get the endpoint and no token kagent
		// accepts, so the agent gives none yet.
		if k := kinds["claude-agent"]; k != nil {
			if given, ok := k["spec"].(map[string]any)["secretsGiven"]; ok {
				t.Errorf("%s: claude-agent gives %v, and no dependent can call its endpoint yet", cluster, given)
			}
		}
	}
}

// TestClaudeGraphDefinitions checks the definitions on marina: each makes a
// namespaced kind of api.holos.run whose schema has the fields holos-api
// writes (project and instance, the parameters by the Kind's names, the
// agent's layers by role); every child is named for the graph in its own
// namespace; the agent's endpoint is its A2A Service in the namespace; the
// tools layer's ModelConfig names the model gateway and no key, and its Role gets
// the one Secret that the graph uses; and the guard's children are exactly the
// definitions'.
func TestClaudeGraphDefinitions(t *testing.T) {
	dir := filepath.Join(holosAPITrees(t), "marina", "components", "holos-api")
	kinds := map[string]map[string]any{}
	for _, o := range decodeAll(t, dir) {
		if o["kind"] == "Kind" {
			kinds[fmt.Sprint(meta(o)["name"])] = o
		}
	}
	guard := readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-holos-api-guard.yaml"))
	children := guardVariable(t, guard, "children")
	for name, want := range claudeKinds {
		rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+want.definition+".yaml"))
		spec := rgd["spec"].(map[string]any)
		schema := spec["schema"].(map[string]any)
		if schema["group"] != "api.holos.run" || schema["kind"] != want.graph || schema["plural"] != want.plural {
			t.Errorf("%s: the definition makes %v %v %v", name, schema["group"], schema["kind"], schema["plural"])
		}
		if s, ok := schema["scope"]; ok && s != "Namespaced" {
			t.Errorf("%s: the definition's scope is %v, want namespaced", name, s)
		}
		fields := schema["spec"].(map[string]any)
		// Every field holos-api writes is declared, so that what it writes
		// is what is stored and it writes no instance again at each poll
		// (graphSpec, holos-run/holos-api).
		for _, f := range []string{"parameters", "secrets", "layers"} {
			if _, ok := fields[f]; !ok {
				t.Errorf("%s: spec.%s, which holos-api writes, is not in the schema", name, f)
			}
		}
		if s := fmt.Sprint(fields["secrets"]); s != "map[string]string" {
			t.Errorf("%s: spec.secrets is %s, want map[string]string", name, s)
		}
		for _, f := range []string{"project", "instance"} {
			if !strings.Contains(fmt.Sprint(fields[f]), "required=true") {
				t.Errorf("%s: spec.%s is %v, want required", name, f, fields[f])
			}
		}
		params, _ := fields["parameters"].(map[string]any)
		if params == nil {
			params = map[string]any{}
		}
		kindParams, _ := kinds[name]["spec"].(map[string]any)["parameters"].([]any)
		var have, wantParams []string
		for p := range params {
			have = append(have, p)
		}
		for _, p := range kindParams {
			wantParams = append(wantParams, fmt.Sprint(p.(map[string]any)["name"]))
		}
		sort.Strings(have)
		sort.Strings(wantParams)
		if !slices.Equal(have, wantParams) {
			t.Errorf("%s: the schema's parameters are %v, the Kind's %v", name, have, wantParams)
		}
		for _, p := range kindParams {
			m := p.(map[string]any)
			marker := fmt.Sprint(params[fmt.Sprint(m["name"])])
			if m["required"] == true && !strings.Contains(marker, "required=true") {
				t.Errorf("%s: %v is required by the Kind and not by the schema: %s", name, m["name"], marker)
			}
			if d, ok := m["defaultValue"]; ok && !strings.Contains(marker, fmt.Sprintf("default=%q", d)) {
				t.Errorf("%s: %v defaults to %q in the Kind and not in the schema: %s", name, m["name"], d, marker)
			}
			if strings.Contains(marker, "pattern=") && strings.Contains(strings.SplitN(marker, "pattern=", 2)[1], "|") {
				t.Errorf("%s: %v's pattern holds a |, which KRO's markers split on: %s", name, m["name"], marker)
			}
		}
		for _, r := range spec["resources"].([]any) {
			tmpl := r.(map[string]any)["template"].(map[string]any)
			md := tmpl["metadata"].(map[string]any)
			if !strings.HasPrefix(fmt.Sprint(md["name"]), "${schema.metadata.name}") || md["namespace"] != "${schema.metadata.namespace}" {
				t.Errorf("%s: %v %v is not named for the graph in its namespace", name, tmpl["kind"], md)
			}
			if !strings.Contains(children, fmt.Sprintf(`"suffix":%q`, strings.TrimPrefix(fmt.Sprint(md["name"]), "${schema.metadata.name}"))) {
				t.Errorf("%s: the guard holds no child of the suffix of %v", name, md["name"])
			}
		}
	}
	if !strings.Contains(children, `"ClaudeToolsGraph"`) || !strings.Contains(children, `"ClaudeAgentGraph"`) || !strings.Contains(children, `"ClaudeWorkspaceGraph"`) {
		t.Errorf("the guard's children name no Claude graph: %s", children)
	}

	agent := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-holos-api-claude-agent.yaml"))
	schema := agent["spec"].(map[string]any)["schema"].(map[string]any)
	endpoint := fmt.Sprint(schema["status"].(map[string]any)["endpoint"])
	if endpoint != "${'http://' + a2aService.metadata.name + '.' + schema.metadata.namespace + '.svc:80'}" {
		t.Errorf("the agent's endpoint is %s, want its A2A Service in the namespace", endpoint)
	}
	layers := schema["spec"].(map[string]any)["layers"].(map[string]any)
	for _, role := range []string{"tools", "workspace"} {
		l, _ := layers[role].(map[string]any)
		if !strings.Contains(fmt.Sprint(l["graph"]), "required=true") {
			t.Errorf("the agent's schema does not require the %s layer's graph: %v", role, l)
		}
	}
	agentChildren := claudeChildren(t, agent)
	a := agentChildren["agent"]
	harness := a["spec"].(map[string]any)["harnessRef"].(map[string]any)["name"]
	model := a["spec"].(map[string]any)["template"].(map[string]any)["inline"].(map[string]any)["modelConfig"].(map[string]any)["name"]
	if harness != "${schema.spec.layers.workspace.graph}" || model != "${schema.spec.layers.tools.graph}" {
		t.Errorf("the Agent runs on %v with %v, want the workspace's Harness and the tools' ModelConfig", harness, model)
	}
	if prompt := fmt.Sprint(a["spec"].(map[string]any)["template"].(map[string]any)["inline"].(map[string]any)["systemPrompt"]); strings.Count(prompt, "${") != strings.Count(prompt, "${schema.metadata.namespace}/${schema.spec.instance}")*2 {
		t.Errorf("the prompt holds a KRO expression beside the agent's name")
	}
	conf := fmt.Sprint(agentChildren["a2aConfig"]["data"].(map[string]any)["default.conf"])
	if !strings.Contains(conf, "proxy_pass http://kagent-controller.kagent.svc.cluster.local:8083/agents/${schema.metadata.namespace}/${schema.metadata.name}/;") {
		t.Errorf("the A2A front does not forward to kagent's route of the Agent:\n%s", conf)
	}
	pod := agentChildren["a2aDeployment"]["spec"].(map[string]any)["template"].(map[string]any)
	if fmt.Sprint(pod["metadata"].(map[string]any)["labels"].(map[string]any)["app.kubernetes.io/name"]) != "kagent-a2a" {
		t.Errorf("the A2A front's pods are not labelled for kagent's NetworkPolicy: %v", pod["metadata"])
	}

	tools := claudeChildren(t, readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-holos-api-claude-tools.yaml")))
	const gateway = "agentgateway.agentgateway.svc.cluster.local"
	if got, want := asJSON(tools["modelConfig"]["spec"]), `{"actorJwt":{"audiences":["`+gateway+`","kagent-agent-info"]},"anthropic":{"baseUrl":"http://`+gateway+`"},"model":"${schema.spec.parameters.model}","provider":"Anthropic"}`; got != want {
		t.Errorf("the ModelConfig is %s, want %s", got, want)
	}
	rule := tools["roleCredentialReader"]["rules"].([]any)[0].(map[string]any)
	if fmt.Sprint(rule["resourceNames"]) != "[${schema.spec.parameters.githubSecret}]" || fmt.Sprint(rule["verbs"]) != "[get]" {
		t.Errorf("the credential reader's rule is %v", rule)
	}
	subjects := tools["roleBindingCredentialReader"]["subjects"].([]any)
	if s := subjects[0].(map[string]any); len(subjects) != 1 || s["name"] != "k8s-credential-provider" || s["namespace"] != "ate-system" {
		t.Errorf("the credential reader binds %v, want Substrate's credential provider alone", subjects)
	}
}

// claudeChildren are a definition's child templates by id.
func claudeChildren(t *testing.T, rgd map[string]any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, r := range rgd["spec"].(map[string]any)["resources"].([]any) {
		m := r.(map[string]any)
		out[fmt.Sprint(m["id"])] = m["template"].(map[string]any)
	}
	return out
}

// claudeObject is a child template as KRO writes it for the graph
// claudeGraphFixture of kind in claudeProject: every reference to the
// graph's name and namespace, and to another child's name, evaluated, the
// two Secrets the tools' parameters name by default, and KRO's labels.
func claudeObject(t *testing.T, tmpl map[string]any, kind string, names map[string]string) map[string]any {
	t.Helper()
	ref := regexp.MustCompile(`\$\{([a-zA-Z0-9]+)\.metadata\.name\}`)
	o := walkStrings(t, deepCopy(t, tmpl), func(s string) string {
		s = strings.ReplaceAll(s, "${schema.metadata.name}", claudeGraphFixture)
		s = strings.ReplaceAll(s, "${schema.metadata.namespace}", claudeProject)
		s = strings.ReplaceAll(s, "${schema.spec.parameters.anthropicSecret}", "claude-anthropic")
		s = strings.ReplaceAll(s, "${schema.spec.parameters.githubSecret}", "claude-github")
		return ref.ReplaceAllStringFunc(s, func(e string) string {
			return names[ref.FindStringSubmatch(e)[1]]
		})
	}).(map[string]any)
	if md := o["metadata"].(map[string]any); fmt.Sprint(md["labels"]) != "" {
		delete(md, "labels")
	}
	o = asChild(o, kind, "api.holos.run", claudeGraphFixture)
	o["metadata"].(map[string]any)["labels"].(map[string]any)["kro.run/instance-namespace"] = claudeProject
	return o
}

// TestClaudeGuardCEL evaluates holos-api's graph guard against what KRO
// writes for the Claude graphs: every child as the definitions render it is
// admitted; the tools' Role with another verb or a second Secret, its
// RoleBinding to another subject, a child of another name, a Role written
// for a workspace graph, and a child in another namespace are refused.
func TestClaudeGuardCEL(t *testing.T) {
	dir := filepath.Join(holosAPITrees(t), "marina", "components", "holos-api")
	guard := newPolicyEval(t, readYAMLMap(t, filepath.Join(dir, "validatingadmissionpolicy-kro-holos-api-guard.yaml")))
	refused := func(what string, o map[string]any, want string) {
		t.Helper()
		matched, failed := guard.admit(t, kroRequest("CREATE", o), o, nil)
		if !matched {
			t.Errorf("%s: the guard does not match", what)
			return
		}
		if !strings.Contains(strings.Join(failed, "; "), want) {
			t.Errorf("%s: refused with %v, want %q", what, failed, want)
		}
	}
	objects := map[string]map[string]map[string]any{}
	for name, k := range claudeKinds {
		rgd := readYAMLMap(t, filepath.Join(dir, "resourcegraphdefinition-"+k.definition+".yaml"))
		tmpls := claudeChildren(t, rgd)
		names := map[string]string{}
		for id, tmpl := range tmpls {
			names[id] = strings.ReplaceAll(fmt.Sprint(tmpl["metadata"].(map[string]any)["name"]), "${schema.metadata.name}", claudeGraphFixture)
		}
		objects[name] = map[string]map[string]any{}
		for id, tmpl := range tmpls {
			o := claudeObject(t, tmpl, k.graph, names)
			objects[name][id] = o
			for _, op := range []string{"CREATE", "DELETE"} {
				obj, old := o, map[string]any(nil)
				if op == "DELETE" {
					obj, old = nil, o
				}
				matched, failed := guard.admit(t, kroRequest(op, o), obj, old)
				if !matched || len(failed) > 0 {
					t.Errorf("%s %s %s: matched %v, refused %v; want admitted", name, op, id, matched, failed)
				}
			}
		}
	}
	tools := objects["claude-tools"]
	role := deepCopy(t, tools["roleCredentialReader"])
	role["rules"].([]any)[0].(map[string]any)["verbs"] = []any{"get", "list"}
	refused("the credential reader that lists", role, "gets one Secret by name alone")
	role = deepCopy(t, tools["roleCredentialReader"])
	rule := role["rules"].([]any)[0].(map[string]any)
	rule["resourceNames"] = append(rule["resourceNames"].([]any), "another")
	refused("the credential reader of two Secrets", role, "gets one Secret by name alone")
	binding := deepCopy(t, tools["roleBindingCredentialReader"])
	binding["subjects"].([]any)[0].(map[string]any)["name"] = "default"
	refused("the credential reader bound to another ServiceAccount", binding, "binds its Role "+claudeGraphFixture+"-credential-reader to ate-system/k8s-credential-provider alone")
	agent := deepCopy(t, objects["claude-agent"]["agent"])
	agent["metadata"].(map[string]any)["name"] = "another"
	refused("an Agent of another name", agent, "it is no child the definition of ClaudeAgentGraph")
	wrong := claudeObject(t, tools["roleCredentialReader"], "ClaudeWorkspaceGraph", nil)
	refused("a Role written for a workspace graph", wrong, "it is no child the definition of ClaudeWorkspaceGraph")
	elsewhere := deepCopy(t, objects["claude-workspace"]["harness"])
	elsewhere["metadata"].(map[string]any)["namespace"] = "choria"
	refused("a Harness in another namespace", elsewhere, "a graph writes in its own namespace alone")
}

// TestKagentClaims checks marina's kagent against the claim that opts in
// with kagent: true, tax-assistant: the controller watches their
// namespaces, the authorization policy grants each one's owners and editors
// that namespace, the credential provider may resolve each one's references
// in its own namespace, the controller's NetworkPolicy admits the A2A fronts
// from those namespaces alone, and each has its placeholder pool and a pool
// of its class in ate-workers, with one worker. A claim that does not opt
// in, such as choria, has none of it.
func TestKagentClaims(t *testing.T) {
	claims := []string{"tax-assistant"}
	kagent := decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", "kagent"))
	substrate := decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", "substrate"))
	find := func(objs []map[string]any, kind, name, ns string) map[string]any {
		for _, o := range objs {
			md := meta(o)
			if o["kind"] == kind && md["name"] == name && (ns == "" || md["namespace"] == ns) {
				return o
			}
		}
		t.Fatalf("no %s %s/%s", kind, ns, name)
		return nil
	}
	data := func(o map[string]any, key string) string { return fmt.Sprint(o["data"].(map[string]any)[key]) }
	controller := data(find(kagent, "ConfigMap", "kagent-controller", "kagent"), "controller.yaml")
	authz := data(find(kagent, "ConfigMap", "kagent-authorization", "kagent"), "authorization.yaml")
	policy := data(find(substrate, "ConfigMap", "k8s-credential-provider-namespace-policy", ""), "namespace-policy.yaml")
	np := find(kagent, "NetworkPolicy", "kagent-controller", "kagent")
	from := fmt.Sprint(np["spec"].(map[string]any)["ingress"].([]any)[0].(map[string]any)["from"])
	for _, c := range claims {
		if !strings.Contains(controller, "- "+c+"\n") {
			t.Errorf("kagent's controller does not watch %s", c)
		}
		for _, role := range []string{"owner", "editor"} {
			if !strings.Contains(authz, "/projects/"+c+"/roles/"+role) {
				t.Errorf("kagent's authorization policy does not grant %s's %s group", c, role)
			}
		}
		if !strings.Contains(policy, "atespace: "+c+"\n    allowedNamespaces:\n      - "+c) {
			t.Errorf("the credential provider may not resolve %s's references in its namespace:\n%s", c, policy)
		}
		find(kagent, "WorkerPool", "agents", c)
		pool := find(kagent, "WorkerPool", "microvm-"+c, "ate-workers")
		if r := pool["spec"].(map[string]any)["replicas"]; fmt.Sprint(r) != "1" {
			t.Errorf("the pool of %s has %v workers, want 1", c, r)
		}
		labels := meta(pool)["labels"].(map[string]any)
		if labels["kagent.dev/worker-pool-name"] != "agents" || labels["kagent.dev/worker-pool-namespace"] != c {
			t.Errorf("the pool of %s carries %v", c, labels)
		}
	}
	if !strings.Contains(from, "values:[tax-assistant]") || !strings.Contains(from, "app.kubernetes.io/name:kagent-a2a") {
		t.Errorf("kagent's controller does not admit the claims' A2A fronts: %s", from)
	}
	for _, c := range []string{"choria", "practice-manager"} {
		if strings.Contains(authz, "/projects/"+c+"/") || strings.Contains(controller, "- "+c+"\n") || strings.Contains(policy, "atespace: "+c+"\n") {
			t.Errorf("kagent watches or authorizes %s, which does not opt in", c)
		}
	}
}
