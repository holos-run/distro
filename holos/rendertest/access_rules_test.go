package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const (
	accessRulesPolicy = "capability-access-rules-authorizationpolicies.security.istio.io"
	accessRulesGuard  = "platform-access-rules"
)

// accessRulesExamples are the policies in the instructions of the capability
// access-rules, by name.
func accessRulesExamples(t *testing.T) map[string]map[string]any {
	t.Helper()
	// The instructions hold no address, since a site's render may hold no example value.
	b, err := os.ReadFile("../access-rules/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(b), "<the office's block>", "198.51.100.0/24")
	out := map[string]map[string]any{}
	for i, part := range strings.Split(text, "```yaml\n") {
		if i == 0 {
			continue
		}
		block, _, _ := strings.Cut(part, "```")
		var o map[string]any
		if err := yaml.Unmarshal([]byte(block), &o); err != nil || o["kind"] != "AuthorizationPolicy" {
			t.Fatalf("an example of SKILL.md is no AuthorizationPolicy: %v\n%s", err, block)
		}
		out[meta(o)["name"].(string)] = o
	}
	return out
}

// TestAccessRules loads the rules of what an owner may write in Istio's
// AuthorizationPolicy, the rule of who may use the capability access-rules, and the
// guard of the platform's own policies
// (holos/components/ingress-gateway/access-rules.cue) into a real API server with
// Istio's own definition, and writes policies as an owner, as Argo CD for a
// repository of the project, and as those who write the platform's.
func TestAccessRules(t *testing.T) {
	needsCue(t)
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	// hello-two has a route behind the platform's sign-in, to its Service web.
	const signedIn, narrow = "hello-two", "narrow"
	out, err := projectAccess(t, `{widest: {ipv4: 22, ipv6: 48}, projects: narrow: widest: ipv4: 26}`, "_OwnerRules.resources")
	if err != nil {
		t.Fatal(err)
	}
	var rules map[string]map[string]map[string]any
	if err := json.Unmarshal(out, &rules); err != nil {
		t.Fatal(err)
	}

	s := startAPIServer(t, assets)
	s.create(findKind(t, committed(t, "istio-base"), "CustomResourceDefinition", "authorizationpolicies.security.istio.io"))
	s.create(capabilityKind())
	for _, p := range []string{"/apis/security.istio.io/v1/authorizationpolicies", "/apis/api.holos.run/v1alpha1/capabilities"} {
		waitFor(t, p+" to be served", func() bool {
			code, _ := s.call("GET", p, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for name, project := range map[string]string{"holos-api": "", "my-project": "my-project", signedIn: signedIn, narrow: narrow, "platform": ""} {
		ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if project != "" {
			setLabel(ns, "holos.run/project", project)
		}
		s.create(ns)
	}
	capability := map[string]any{"apiVersion": "api.holos.run/v1alpha1", "kind": "Capability", "metadata": map[string]any{"name": "access-rules", "namespace": "holos-api"}, "spec": map[string]any{"access": "Open"}}
	s.create(capability)

	examples := accessRulesExamples(t)
	allow := asJSON(examples["allow-billing-invoices"])
	deny := asJSON(examples["only-the-office"])
	from := func(base string, change map[string]string) map[string]any {
		t.Helper()
		return withFields(t, base, change).(map[string]any)
	}
	const track = "argocd.argoproj.io/tracking-id"
	named := func(o map[string]any, name string) map[string]any {
		o = copyObject(o)
		meta(o)["name"] = name
		return o
	}
	tracked := func(o map[string]any, app string) map[string]any {
		o = copyObject(o)
		setAnnotation(o, track, fmt.Sprintf("%s:security.istio.io/AuthorizationPolicy:%s/%s", app, meta(o)["namespace"], meta(o)["name"]))
		return o
	}
	labelled := func(o map[string]any, k, v string) map[string]any {
		o = copyObject(o)
		setLabel(o, k, v)
		return o
	}
	// closed is the policy that closes a project, as the platform writes it.
	closed := map[string]any{
		"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy",
		"metadata": map[string]any{"name": "refuse-other-projects", "namespace": "my-project"},
		"spec":     map[string]any{"action": "ALLOW", "rules": []any{map[string]any{"from": []any{map[string]any{"source": map[string]any{"namespaces": []any{"my-project"}}}}}}},
	}

	// What is there from before the rules.
	s.create(tracked(closed, "project-my-project"))
	s.create(labelled(named(closed, "made-by-kro"), "kro.run/owned", "true"))
	s.create(labelled(named(closed, "platform-waypoint"), "app.kubernetes.io/managed-by", "capabilities-access-waypoint"))
	before := named(from(allow, map[string]string{"spec/targetRefs": "", "spec/selector": `{"matchLabels":{"app":"web"}}`}), "before")
	s.create(before)
	s.create(named(from(allow, nil), "mine"))

	for kind, byName := range rules {
		if !strings.HasPrefix(kind, "ValidatingAdmissionPolicy") {
			continue
		}
		for name, o := range byName {
			// The component adds these (holos/resources.cue).
			o["apiVersion"], o["kind"] = "admissionregistration.k8s.io/v1", kind
			meta(o)["name"] = name
			s.create(o)
		}
	}
	user := func(ns, name string) identity {
		return identity{user: "system:serviceaccount:" + ns + ":" + name, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	}
	ann := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	siteOwner := identity{user: "oidc:jeff@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}
	argoCD, kro, program := user("argocd", "argocd-application-controller"), user("kro", "kro"), user("capabilities-access", "capabilities-access")

	// write sends a dry run and holds the answer to want, a part of the refusal, empty
	// when it is to be admitted. The parts between " | " are of several policies that refuse
	// it: the API server says one of them, and which one differs from start to start.
	write := func(t *testing.T, method string, o map[string]any, id identity, want string) {
		t.Helper()
		var body any = o
		if method == "DELETE" {
			body = nil
		}
		code, got := s.call(method, objectPath(o, method != "POST"), body, &id, true)
		switch {
		case want == "" && code >= 300:
			t.Errorf("%s as %s: %d %s, want it admitted", method, id.user, code, got)
		case want != "" && (code != 403 || !slices.ContainsFunc(strings.Split(want, " | "), func(w string) bool { return strings.Contains(got, w) })):
			t.Errorf("%s as %s: %d %s, want it refused with %q", method, id.user, code, got, want)
		}
	}
	waitFor(t, "the rules", func() bool {
		bad, reserved, good := from(allow, map[string]string{"spec/targetRefs": ""}), named(from(deny, nil), "platform-x"), from(allow, nil)
		a, _ := s.call("POST", objectPath(bad, false), bad, &ann, true)
		_, b := s.call("POST", objectPath(reserved, false), reserved, &ann, true)
		c, _ := s.call("POST", objectPath(good, false), good, &ann, true)
		return a == 403 && strings.Contains(b, "is the platform's") && c == 201
	})

	const (
		source    = "spec/rules/0/from/0/source"
		principal = source + "/principals"
		target    = "spec.targetRefs[] may only be"
		callers   = "an ALLOW names its callers"
		full      = "in full and with no *"
		apps      = "is an app of a project, and not of the platform"
		address   = "an ALLOW by address has a source with the one principal"
		block     = "a block in remoteIpBlocks of an ALLOW is an address, or the start of a block"
		behind    = "opens no service behind the platform's sign-in to another project"
		header    = "may only be request.headers[<name>]"
		gateway   = `["cluster.local/ns/istio-ingress/sa/ingress-gateway"]`
	)
	at := func(blocks string) map[string]string {
		return map[string]string{principal: gateway, source + "/remoteIpBlocks": blocks}
	}
	with := func(a map[string]string, k, v string) map[string]string { a[k] = v; return a }
	in := func(ns string, a map[string]string) map[string]string {
		if a == nil {
			a = map[string]string{}
		}
		a["metadata/namespace"] = asJSON(ns)
		return a
	}
	waypoint := `[{"group":"gateway.networking.k8s.io","kind":"Gateway","name":"waypoint"}]`
	for _, c := range []struct {
		name   string
		base   string
		change map[string]string
		want   string
	}{
		{"every path", allow, map[string]string{"spec/rules/0/to": ""}, ""},
		{"no action", allow, map[string]string{"spec/action": ""}, ""},
		{"the waypoint", allow, map[string]string{"spec/targetRefs": waypoint}, ""},
		{"the group core", allow, map[string]string{"spec/targetRefs/0/group": `"core"`}, ""},
		{"no group", allow, map[string]string{"spec/targetRefs/0/group": ""}, ""},
		{"two callers", allow, map[string]string{principal: `["cluster.local/ns/billing/sa/invoices","cluster.local/ns/shop/sa/web.front"]`}, ""},
		{"an app of the project itself", allow, map[string]string{principal: `["cluster.local/ns/my-project/sa/web"]`}, ""},
		{"a header", allow, map[string]string{"spec/rules/0/when": `[{"key":"request.headers[x-team]","values":["a"]}]`}, ""},
		{"a rule made narrower", allow, map[string]string{source + "/notNamespaces": `["billing-old"]`, source + "/namespaces": `["billing"]`}, ""},

		{"the pods", allow, map[string]string{"spec/targetRefs": "", "spec/selector": `{"matchLabels":{"app":"web"}}`}, "a project may not set spec.selector; spec.targetRefs is required, and spec.selector is not for a project"},
		{"the whole project", allow, map[string]string{"spec/targetRefs": ""}, "spec.targetRefs is required"},
		{"no target", allow, map[string]string{"spec/targetRefs": "[]"}, "spec.targetRefs is required"},
		{"the old field of one target", allow, map[string]string{"spec/targetRefs": "", "spec/targetRef": `{"group":"","kind":"Service","name":"web"}`}, "a project may not set spec.targetRef;"},
		{"no spec", allow, map[string]string{"spec": ""}, "spec.targetRefs is required"},
		{"another Gateway", allow, map[string]string{"spec/targetRefs": `[{"group":"gateway.networking.k8s.io","kind":"Gateway","name":"other"}]`}, target},
		{"a class of Gateways", allow, map[string]string{"spec/targetRefs": `[{"group":"gateway.networking.k8s.io","kind":"GatewayClass","name":"istio-waypoint"}]`}, target},
		{"a host outside", allow, map[string]string{"spec/targetRefs": `[{"group":"networking.istio.io","kind":"ServiceEntry","name":"a"}]`}, target},
		{"a second target", allow, map[string]string{"spec/targetRefs": `[{"kind":"Service","name":"web"},{"kind":"Pod","name":"web"}]`}, target},
		{"only a log", allow, map[string]string{"spec/action": `"AUDIT"`}, "spec.action may only be one of: ALLOW, DENY"},
		{"another decider", allow, map[string]string{"spec/action": `"CUSTOM"`, "spec/provider": `{"name":"ext"}`}, "a project may not set spec.provider; spec.action may only be one of: ALLOW, DENY"},
		{"a dry run", allow, map[string]string{"metadata/annotations": `{"istio.io/dry-run":"true"}`}, "a project may not set the annotation istio.io/dry-run"},
		{"a revision", allow, map[string]string{"metadata/labels": `{"istio.io/rev":"x"}`}, "a project may not set the label istio.io/rev"},
		{"an old version", allow, map[string]string{"apiVersion": `"security.istio.io/v1beta1"`}, "a project writes it as security.istio.io/v1"},

		{"everybody", allow, map[string]string{"spec/rules": "[{}]"}, callers},
		{"no rule", allow, map[string]string{"spec/rules": ""}, callers},
		{"everybody at a path", allow, map[string]string{"spec/rules/0/from": ""}, callers},
		{"everybody in a second rule", allow, map[string]string{"spec/rules": `[{"from":[{"source":{"principals":["cluster.local/ns/billing/sa/invoices"]}}]},{"to":[{"operation":{"ports":["80"]}}]}]`}, callers},
		{"everybody in a second source", allow, map[string]string{"spec/rules/0/from": `[{"source":{"principals":["cluster.local/ns/billing/sa/invoices"]}},{"source":{"notNamespaces":["x"]}}]`}, callers},
		{"no caller", allow, map[string]string{principal: "[]"}, callers},
		{"a whole project", allow, map[string]string{source: `{"namespaces":["billing"]}`}, callers},
		{"all but one", allow, map[string]string{source: `{"notPrincipals":["cluster.local/ns/billing/sa/invoices"]}`}, callers},
		{"everybody and no action", allow, map[string]string{"spec/action": "", "spec/rules": "[{}]"}, callers},
		{"a ServiceAccount by its short name", allow, map[string]string{source: `{"serviceAccounts":["billing/invoices"]}`}, "a project may not set spec.rules[].from[].source.serviceAccounts"},
		{"any identity", allow, map[string]string{principal: `["*"]`}, full},
		{"a project by a star", allow, map[string]string{principal: `["cluster.local/ns/billing/*"]`}, full},
		{"a ServiceAccount in each project", allow, map[string]string{principal: `["*/sa/invoices"]`}, full},
		{"a shared ServiceAccount", allow, map[string]string{principal: `["cluster.local/ns/billing/sa/default"]`}, full},
		{"another mesh", allow, map[string]string{principal: `["example.com/ns/billing/sa/invoices"]`}, full},
		{"a principal with a scheme", allow, map[string]string{principal: `["spiffe://cluster.local/ns/billing/sa/invoices"]`}, full},
		{"a service of the platform", allow, map[string]string{principal: `["cluster.local/ns/ate-system/sa/atenet-egress"]`}, apps},
		{"a system namespace", allow, map[string]string{principal: `["cluster.local/ns/kube-system/sa/x"]`}, apps},
		{"a person's token", allow, map[string]string{source + "/requestPrincipals": `["*"]`}, "a project may not set spec.rules[].from[].source.requestPrincipals"},

		{"the Gateway for everybody", allow, map[string]string{principal: gateway}, address},
		{"the Gateway with no block", allow, at("[]"), address},
		{"the Gateway and an app", allow, with(at(`["198.51.100.0/24"]`), principal, `["cluster.local/ns/istio-ingress/sa/ingress-gateway","cluster.local/ns/billing/sa/invoices"]`), address},
		{"an address of an app", allow, map[string]string{source + "/remoteIpBlocks": `["198.51.100.0/24"]`}, address},
		{"the Gateway for all but a block", allow, map[string]string{principal: gateway, source + "/notRemoteIpBlocks": `["198.51.100.0/24"]`}, address},
		{"the address of the last proxy", allow, map[string]string{principal: gateway, source + "/ipBlocks": `["198.51.100.0/24"]`}, "a project may not set spec.rules[].from[].source.ipBlocks"},
		{"the widest blocks", allow, at(`["198.51.100.0/22","2001:db8:1::/48","192.0.2.1","2001:db8::1"]`), ""},
		{"a wide block", allow, at(`["192.0.2.0/24","198.51.96.0/21"]`), "a block of /22 or smaller for IPv4 and /48 or smaller for IPv6, with other limits for narrow"},
		{"a wide block of IPv6", allow, at(`["2001:db8::/47"]`), block},
		{"every address", allow, at(`["0.0.0.0/0"]`), block},
		{"a block nobody filled in", allow, at(`["<the office's block>"]`), block},
		{"bits after the length", allow, at(`["198.51.100.1/24"]`), block},
		{"no address", allow, at(`["office"]`), block},
		{"IPv4 in IPv6", allow, at(`["::ffff:198.51.100.0/120"]`), block},
		{"a smaller limit", allow, in(narrow, at(`["198.51.100.0/25"]`)), block},
		{"within a smaller limit", allow, in(narrow, at(`["198.51.100.0/26","2001:db8:1::/48"]`)), ""},

		{"the sign-in proxy", allow, in(signedIn, map[string]string{"spec/targetRefs/0/name": `"signin"`}), behind},
		{"the app behind the sign-in", allow, in(signedIn, nil), behind},
		{"the waypoint before the sign-in", allow, in(signedIn, map[string]string{"spec/targetRefs": waypoint}), behind},
		{"one of two Services behind the sign-in", allow, in(signedIn, map[string]string{"spec/targetRefs": `[{"kind":"Service","name":"api"},{"kind":"Service","name":"web"}]`}), behind},
		{"another Service of that project", allow, in(signedIn, map[string]string{"spec/targetRefs/0/name": `"api"`}), ""},
		{"addresses at the sign-in proxy", allow, in(signedIn, with(at(`["198.51.100.0/24"]`), "spec/targetRefs/0/name", `"signin"`)), ""},
		{"a deny at the sign-in proxy", deny, in(signedIn, nil), ""},

		{"a claim of a token", allow, map[string]string{"spec/rules/0/when": `[{"key":"request.auth.claims[groups]","values":["a"]}]`}, header},
		{"a filter of Envoy", allow, map[string]string{"spec/rules/0/when": `[{"key":"experimental.envoy.filters.a[b]","values":["a"]}]`}, header},

		{"a deny of everybody", deny, map[string]string{"spec/rules": "[{}]"}, ""},
		{"a deny by stars", deny, map[string]string{source: `{"principals":["cluster.local/ns/billing/*"],"namespaces":["shop*"]}`}, ""},
		{"a deny of a path", deny, map[string]string{"spec/rules": `[{"to":[{"operation":{"paths":["/admin*"],"notMethods":["GET"]}}]}]`}, ""},
		{"a deny of every address", deny, map[string]string{source: `{"remoteIpBlocks":["0.0.0.0/0"]}`}, ""},
		{"a deny at the pods", deny, map[string]string{"spec/targetRefs": "", "spec/selector": `{"matchLabels":{"app":"web"}}`}, "a project may not set spec.selector"},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := from(c.base, c.change)
			write(t, "POST", o, ann, c.want)
			write(t, "POST", o, siteOwner, c.want)
			write(t, "POST", o, user("my-project", "web"), c.want)
			ns := meta(o)["namespace"].(string)
			write(t, "POST", tracked(o, ns+"_resources"), argoCD, c.want)
			write(t, "POST", tracked(o, ns), argoCD, c.want)
			write(t, "POST", o, argoCD, c.want)
		})
	}
	t.Run("the examples", func(t *testing.T) {
		if len(examples) != 3 {
			t.Errorf("SKILL.md has %d examples, want 3", len(examples))
		}
		for _, o := range examples {
			write(t, "POST", o, ann, "")
		}
	})

	// The platform's own, by who writes them.
	const platforms, mark = "is the platform's, or has a name that the platform keeps", "they mark the platform's own"
	t.Run("the platform's own", func(t *testing.T) {
		write(t, "POST", tracked(named(closed, "signin"), "project-my-project"), argoCD, "")
		write(t, "POST", labelled(named(closed, "kv-1-callers"), "kro.run/owned", "true"), kro, "")
		write(t, "POST", named(closed, "platform-waypoint-callers-web"), program, "")
		write(t, "POST", named(closed, "platform-tool-servers-closed"), user("capabilities-projects", "capabilities-projects"), "")
		write(t, "POST", named(closed, "by-hand"), identity{user: "admin", groups: []string{"system:masters", "system:authenticated"}}, "")
		// Its namespaces are no projects.
		o := named(closed, "platform-x")
		meta(o)["namespace"] = "platform"
		write(t, "POST", o, argoCD, "")
	})
	t.Run("names and marks", func(t *testing.T) {
		for _, name := range []string{"platform-x", "platform-callers-databases", "platform-waypoint", "refuse-other-projects", "signin", "signin-upstream"} {
			o := named(from(deny, nil), name)
			if name != "platform-waypoint" && name != "refuse-other-projects" {
				write(t, "POST", o, ann, platforms)
				write(t, "POST", tracked(o, "my-project_resources"), argoCD, platforms)
				write(t, "POST", tracked(o, "my-project"), argoCD, platforms)
			}
		}
		o := from(allow, nil)
		for k, v := range map[string]string{"kro.run/owned": "", "app.kubernetes.io/managed-by": "capabilities-access"} {
			write(t, "POST", labelled(o, k, v), ann, mark)
		}
		write(t, "POST", labelled(o, "app.kubernetes.io/managed-by", "Helm"), ann, "")
		write(t, "POST", tracked(o, "project-my-project"), ann, mark)
		// The name of another project's is no mark, and gives nothing.
		write(t, "POST", tracked(from(allow, map[string]string{"spec/rules": "[{}]"}), "project-billing"), argoCD, callers)
		generated := from(allow, nil)
		delete(meta(generated), "name")
		meta(generated)["generateName"] = "platform-"
		write(t, "POST", generated, ann, platforms)
	})
	for _, name := range []string{"refuse-other-projects", "made-by-kro", "platform-waypoint"} {
		t.Run("change "+name, func(t *testing.T) {
			live := s.get(named(closed, name))
			open := copyObject(live)
			open["spec"].(map[string]any)["rules"] = []any{map[string]any{}}
			bare := copyObject(live)
			delete(meta(bare), "labels")
			delete(meta(bare), "annotations")
			for _, id := range []identity{ann, user("my-project", "web")} {
				// The rules of an owner's policy refuse these too.
				write(t, "PUT", open, id, platforms+" | spec.targetRefs is required")
				write(t, "PUT", bare, id, platforms+" | spec.targetRefs is required")
				write(t, "DELETE", live, id, platforms)
			}
			write(t, "PUT", tracked(live, "my-project_resources"), argoCD, platforms)
			write(t, "PUT", open, kro, "")
			write(t, "PUT", open, program, "")
			for _, id := range []identity{kro, program, siteOwner, user("kube-system", "namespace-controller"), user("kube-system", "generic-garbage-collector")} {
				write(t, "DELETE", live, id, "")
			}
		})
	}
	t.Run("Argo CD and the platform's", func(t *testing.T) {
		live := s.get(closed)
		live["spec"].(map[string]any)["rules"] = []any{}
		write(t, "PUT", live, argoCD, "")
		write(t, "DELETE", live, argoCD, "")
		write(t, "DELETE", s.get(named(closed, "made-by-kro")), argoCD, platforms)
	})
	t.Run("every policy at once", func(t *testing.T) {
		if code, got := s.call("DELETE", "/apis/security.istio.io/v1/namespaces/my-project/authorizationpolicies", nil, &ann, true); code != 403 || !strings.Contains(got, platforms) {
			t.Errorf("%d %s, want it refused with %q", code, got, platforms)
		}
	})
	t.Run("one of the owner's", func(t *testing.T) {
		live := s.get(named(from(allow, nil), "mine"))
		changed := copyObject(live)
		changed["spec"].(map[string]any)["rules"] = []any{map[string]any{}}
		write(t, "PUT", changed, ann, callers)
		write(t, "PUT", labelled(live, "kro.run/owned", "true"), ann, mark)
		write(t, "PUT", labelled(live, "team", "a"), ann, "")
		write(t, "DELETE", live, ann, "")
	})
	t.Run("one from before the rules", func(t *testing.T) {
		live := s.get(before)
		write(t, "PUT", labelled(live, "team", "a"), ann, "")
		live["spec"].(map[string]any)["action"] = "DENY"
		write(t, "PUT", live, ann, "a project may not set spec.selector")
		write(t, "DELETE", live, ann, "")
	})

	// A project that may not use the capability is still closed by the platform.
	got := s.get(capability)
	got["spec"] = map[string]any{"access": "Withdrawn"}
	if code, msg := s.call("PUT", objectPath(got, true), got, nil, false); code != 200 {
		t.Fatalf("withdraw the capability: %d %s", code, msg)
	}
	waitFor(t, "the capability to be withdrawn", func() bool {
		o := from(allow, nil)
		_, msg := s.call("POST", objectPath(o, false), o, &ann, true)
		return strings.Contains(msg, "the platform team is taking it away")
	})
	write(t, "POST", tracked(named(closed, "signin"), "project-my-project"), argoCD, "")
	write(t, "POST", named(closed, "other"), kro, "")
	write(t, "POST", named(closed, "platform-waypoint-x"), program, "")
	write(t, "POST", tracked(from(allow, nil), "my-project_resources"), argoCD, "the platform team is taking it away")
}

// TestAccessRulesOffer checks that the parts of the capability access-rules go
// together on each cluster, and that marina has them: its rules, the rule of who may use
// it, the guard of the platform's own policies, and its leave to come from a project's
// repository. And that an editor of a project does not write the kind.
func TestAccessRulesOffer(t *testing.T) {
	clusters, err := os.ReadDir("../deploy/clusters")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		have := map[string]bool{}
		parts := map[string]func(o map[string]any) bool{
			"the rules": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicyBinding" && meta(o)["name"] == accessRulesPolicy
			},
			"who may use it": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicyBinding" && meta(o)["name"] == "capability-access-rules-create"
			},
			"the guard": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicyBinding" && meta(o)["name"] == accessRulesGuard
			},
			"the owners' role": func(o map[string]any) bool {
				return o["kind"] == "ClusterRole" && meta(o)["name"] == "capability-access-rules-edit"
			},
			"Git": func(o map[string]any) bool {
				return o["kind"] == "ValidatingAdmissionPolicy" && meta(o)["name"] == "kro-argocd-namespace-guard" && strings.Contains(asJSON(o["spec"]), "security.istio.io/authorizationpolicies")
			},
		}
		for _, o := range decodeAll(t, "../deploy/clusters/"+c.Name()) {
			for name, is := range parts {
				if is(o) {
					have[name] = true
				}
			}
			// Whatever role has the kind's writes, a project's editors do not have it.
			if o["kind"] == "ClusterRole" && field(o, "metadata", "labels", "rbac.authorization.k8s.io/aggregate-to-edit") == "true" {
				rules, _ := o["rules"].([]any)
				for _, r := range rules {
					r := r.(map[string]any)
					if s := asJSON(r["apiGroups"]) + asJSON(r["verbs"]); strings.Contains(s, "security.istio.io") && (strings.Contains(s, "create") || strings.Contains(s, "*")) {
						t.Errorf("%s: editors write Istio's policies by the ClusterRole %v", c.Name(), meta(o)["name"])
					}
				}
			}
		}
		if len(have) != 0 && len(have) != len(parts) || c.Name() == "marina" && len(have) == 0 {
			t.Errorf("%s has %v, want all %d parts or none", c.Name(), have, len(parts))
		}
	}
}

// capabilityKind is a stand-in for the definition of the Capability, which is
// holos-api's and private, with any spec.
func capabilityKind() map[string]any {
	o := kindCRD("Capability", "capabilities")
	meta(o)["name"] = "capabilities.api.holos.run"
	spec := o["spec"].(map[string]any)
	spec["group"], spec["scope"] = "api.holos.run", "Namespaced"
	spec["versions"].([]any)[0].(map[string]any)["schema"] = map[string]any{"openAPIV3Schema": map[string]any{
		"type": "object", "properties": map[string]any{"spec": map[string]any{"type": "object", "x-kubernetes-preserve-unknown-fields": true}},
	}}
	return o
}
