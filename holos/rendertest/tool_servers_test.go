package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const toolServersStart = "The project acme cannot use the capability tool-servers on the cluster marina in this way: "

// toolServersServer is a real API server with ToolHive's definitions, the project acme,
// and marina's rules of its tool servers.
func toolServersServer(t *testing.T) *apiServer {
	t.Helper()
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)
	crds := committed(t, "toolhive-crds")
	for _, kind := range []string{"mcpservers", "mcpauthzconfigs"} {
		s.create(findKind(t, crds, "CustomResourceDefinition", kind+".toolhive.stacklok.dev"))
	}
	for _, kind := range []string{"mcpservers", "mcpauthzconfigs"} {
		path := "/apis/toolhive.stacklok.dev/v1beta1/" + kind
		waitFor(t, path, func() bool {
			code, _ := s.call("GET", path, nil, nil, false)
			return code == 200
		})
	}
	for name, project := range map[string]string{"acme": "acme", "toolhive": ""} {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(o, "holos.run/project", project)
		}
		s.create(o)
	}
	rendered := committed(t, "toolhive-operator")
	for _, kind := range []string{"ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding", "MutatingAdmissionPolicy", "MutatingAdmissionPolicyBinding"} {
		for _, o := range ofKind(rendered, kind) {
			// The rule that needs the capability on would refuse everything here.
			name := fmt.Sprint(meta(o)["name"])
			if name == "toolhive-server-pods" || strings.HasPrefix(name, "capability-tool-servers-mcp") {
				s.create(o)
			}
		}
	}
	everyoneAdmin(s)
	return s
}

// toolServer is the MCPServer of the instructions, in the project acme.
func toolServer(t *testing.T, changes map[string]string) map[string]any {
	t.Helper()
	base := map[string]any{
		"apiVersion": "toolhive.stacklok.dev/v1beta1", "kind": "MCPServer",
		"metadata": map[string]any{"name": "orders", "namespace": "acme"},
		"spec": map[string]any{
			"image": "ghcr.io/acme/orders:1", "transport": "streamable-http", "mcpPort": 3001, "args": []any{"streamableHttp"},
			"oidcConfigRef":  map[string]any{"name": "agents", "audience": "orders.acme"},
			"authzConfigRef": map[string]any{"name": "orders"},
			"audit":          map[string]any{"enabled": true},
		},
	}
	return withFields(t, mustJSON(t, base), changes).(map[string]any)
}

// TestToolServerRules writes tool servers of a project under marina's rules
// (components/toolhive-operator/projects.cue) as a person and as Argo CD.
func TestToolServerRules(t *testing.T) {
	s := toolServersServer(t)
	ann := person("oidc:ann@example.com")
	waitFor(t, "the rules", func() bool {
		o := toolServer(t, map[string]string{"spec/audit": ""})
		code, _ := s.call("POST", objectPath(o, false), o, &ann, true)
		p := map[string]any{"apiVersion": "toolhive.stacklok.dev/v1beta1", "kind": "MCPAuthzConfig", "metadata": map[string]any{"name": "x", "namespace": "acme"},
			"spec": map[string]any{"type": "cedarv1", "config": map[string]any{}}}
		two, _ := s.call("POST", objectPath(p, false), p, &ann, true)
		return code == 403 && two == 403
	})
	try := func(t *testing.T, o map[string]any, want string) {
		t.Helper()
		for _, user := range []string{ann.user, asArgoCD.user} {
			id := person(user)
			code, got := s.call("POST", objectPath(o, false), o, &id, true)
			switch {
			case want == "" && code != 201:
				t.Errorf("%s: %d %s, want it admitted", user, code, got)
			case want != "" && (code != 403 || !strings.Contains(got, toolServersStart) || !strings.Contains(got, want)):
				t.Errorf("%s: %d %s, want it refused with %q", user, code, got, want)
			}
		}
	}

	rendered := findKind(t, committed(t, "toolhive"), "HTTPRoute", "everything")
	host := strs(field(rendered, "spec", "hostnames"))[0]
	people := `{"name":"people","audience":"tool-servers-acme","resourceUrl":"https://` + host + `/projects/acme/orders/mcp","scopes":["openid"]}`
	for name, c := range map[string]struct {
		changes map[string]string
		want    string
	}{
		"one for agents":           {nil, ""},
		"one for people":           {map[string]string{"spec/oidcConfigRef": people}, ""},
		"one that speaks stdio":    {map[string]string{"spec/transport": `"stdio"`, "spec/mcpPort": "", "spec/args": ""}, ""},
		"a password for the image": {map[string]string{"spec/resourceOverrides": `{"proxyDeployment":{"imagePullSecrets":[{"name":"a"}]}}`}, ""},
		"a key in a Secret":        {map[string]string{"spec/secrets": `[{"name":"a","key":"b","targetEnvName":"C"}]`}, ""},
		"resources and variables":  {map[string]string{"spec/resources": `{"limits":{"memory":"1Gi"},"requests":{"cpu":"10m"}}`, "spec/env": `[{"name":"PORT","value":"3001"}]`}, ""},

		"changes of the Service":     {map[string]string{"spec/resourceOverrides": `{"proxyService":{"annotations":{"a":"b"}}}`}, "spec.resourceOverrides may have"},
		"a pod template":             {map[string]string{"spec/podTemplateSpec": `{"spec":{"serviceAccountName":"x"}}`}, "take out spec.podTemplateSpec"},
		"an account":                 {map[string]string{"spec/serviceAccount": `"x"`}, "take out spec.serviceAccount"},
		"changes of the proxy":       {map[string]string{"spec/resourceOverrides": `{"proxyDeployment":{"podTemplateMetadataOverrides":{"labels":{"a":"b"}}}}`}, "spec.resourceOverrides may have proxyDeployment.imagePullSecrets alone"},
		"a directory of the node":    {map[string]string{"spec/volumes": `[{"name":"a","hostPath":"/","mountPath":"/host"}]`}, "take out spec.volumes"},
		"headers of another proxy":   {map[string]string{"spec/trustProxyHeaders": "true"}, "spec.trustProxyHeaders"},
		"no audit log":               {map[string]string{"spec/audit": ""}, "spec.audit"},
		"the audit log off":          {map[string]string{"spec/audit/enabled": "false"}, "spec.audit.enabled"},
		"no sign-in":                 {map[string]string{"spec/oidcConfigRef": ""}, "spec.oidcConfigRef"},
		"a sign-in of its own":       {map[string]string{"spec/oidcConfigRef/name": `"mine"`}, "spec.oidcConfigRef.name"},
		"no policy":                  {map[string]string{"spec/authzConfigRef": ""}, "spec.authzConfigRef"},
		"a policy in it":             {map[string]string{"spec/authzConfigRef": "", "spec/authzConfig": `{"type":"inline","inline":{"policies":["permit(principal,action,resource);"]}}`}, "take out spec.authzConfig"},
		"the audience of another":    {map[string]string{"spec/oidcConfigRef/audience": `"orders.other"`}, "<the name of the MCPServer>.<the project>"},
		"people with another's":      {map[string]string{"spec/oidcConfigRef": strings.ReplaceAll(people, "tool-servers-acme", "tool-servers-other")}, "the audience tool-servers-<the project>"},
		"people at another address":  {map[string]string{"spec/oidcConfigRef": strings.ReplaceAll(people, "projects/acme", "projects/other")}, "https://" + host + "/projects/<the project>/<the name of the MCPServer>/mcp"},
		"a package and no image":     {map[string]string{"spec/image": `"uvx://some-package"`}, "spec.image has to be an image"},
		"another port of the proxy":  {map[string]string{"spec/proxyPort": "9090"}, "spec.proxyPort"},
		"the name of a proxy":        {map[string]string{"metadata/name": `"a-proxy"`, "spec/oidcConfigRef/audience": `"a-proxy.acme"`}, "does not end in -proxy"},
		"the name of proxies' label": {map[string]string{"metadata/name": `"mcpserver"`, "spec/oidcConfigRef/audience": `"mcpserver.acme"`}, "is not mcpserver"},
		"a long name":                {map[string]string{"metadata/name": `"` + strings.Repeat("a", 51) + `"`, "spec/oidcConfigRef/audience": `"` + strings.Repeat("a", 51) + `.acme"`}, "at most 50"},
	} {
		t.Run(name, func(t *testing.T) { try(t, toolServer(t, c.changes), c.want) })
	}

	policy := func(spec string) map[string]any {
		var sp map[string]any
		if err := json.Unmarshal([]byte(spec), &sp); err != nil {
			t.Fatal(err)
		}
		return map[string]any{"apiVersion": "toolhive.stacklok.dev/v1beta1", "kind": "MCPAuthzConfig", "metadata": map[string]any{"name": "orders", "namespace": "acme"}, "spec": sp}
	}
	for name, c := range map[string]struct{ spec, want string }{
		"a policy in Cedar":  {`{"type":"cedarv1","config":{"entities_json":"[]","policies":["permit(principal, action, resource);"]}}`, ""},
		"no policy":          {`{"type":"cedarv1","config":{"policies":[]}}`, "spec.config.policies needs a policy"},
		"another authorizer": {`{"type":"httpv1","config":{"policies":["x"],"http":{"url":"http://x"}}}`, "spec.type"},
	} {
		t.Run(name, func(t *testing.T) { try(t, policy(c.spec), c.want) })
	}

	// The examples of the instructions, in the project acme and on this cluster.
	t.Run("the instructions", func(t *testing.T) {
		b, err := os.ReadFile("../tool-servers/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, block := range regexp.MustCompile("(?s)```yaml\n(apiVersion:.*?)```").FindAllStringSubmatch(string(b), -1) {
			for _, doc := range strings.Split(strings.ReplaceAll(block[1], "my-project", "acme"), "\n---\n") {
				var o map[string]any
				if err := yaml.Unmarshal([]byte(doc), &o); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(fmt.Sprint(o["apiVersion"]), "toolhive.stacklok.dev/") {
					try(t, o, "")
					n++
				}
			}
		}
		if n != 2 {
			t.Errorf("%d objects of ToolHive's in the instructions, want 2", n)
		}
	})

	// The pod of a tool server gets the labels by which the platform closes it and an
	// owner approves a host for it. No other pod does.
	pod := func(ns string, labels map[string]any) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Pod", "metadata": map[string]any{"name": "p", "namespace": ns, "labels": labels},
			"spec": map[string]any{"containers": []any{map[string]any{"name": "mcp", "image": "x"}}}}
	}
	server := map[string]any{"app": "orders", "toolhive": "true"}
	labels := func(o map[string]any) map[string]any {
		code, body := s.call("POST", objectPath(o, false), o, &ann, true)
		var got map[string]any
		if code != 201 || json.Unmarshal([]byte(body), &got) != nil {
			t.Fatalf("a pod: %d %s", code, body)
		}
		l, _ := meta(got)["labels"].(map[string]any)
		return l
	}
	waitFor(t, "the labels", func() bool { return labels(pod("acme", server))["holos.run/tool-server"] == "true" })
	for name, c := range map[string]struct {
		pod  map[string]any
		want string
	}{
		"a tool server":                   {pod("acme", server), `{"app":"orders","app.kubernetes.io/name":"orders","holos.run/tool-server":"true","toolhive":"true"}`},
		"its proxy":                       {pod("acme", map[string]any{"app": "mcpserver", "app.kubernetes.io/name": "mcpserver", "toolhive": "true"}), `{"app":"mcpserver","app.kubernetes.io/name":"mcpserver","toolhive":"true"}`},
		"another pod":                     {pod("acme", map[string]any{"app": "web"}), `{"app":"web"}`},
		"a tool server of the platform's": {pod("toolhive", server), `{"app":"orders","toolhive":"true"}`},
	} {
		if got := mustJSON(t, labels(c.pod)); got != c.want {
			t.Errorf("%s has the labels %s, want %s", name, got, c.want)
		}
	}
}
