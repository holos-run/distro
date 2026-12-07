package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The sets of related claims (MachinesAPI.sets): the server's flags, its
// grant in its own namespace and the admission policy over it, and the
// policy that keeps a record's root.
const (
	setsPolicy = "machines-api-sets"
	rootPolicy = "app-record-root"
)

// setsEnv are the server's variables a cluster with sets on renders, by name,
// as marina would with sets on.
var setsEnv = map[string]string{
	"MACHINES_API_SETS_NAMESPACE":        "machines-api",
	"MACHINES_API_SETS_WAYPOINT":         "machines-api-waypoint",
	"MACHINES_API_SETS_APPS_SERVICE":     "machines-api-apps",
	"MACHINES_API_SETS_EGRESS_PRINCIPAL": "cluster.local/ns/ate-system/sa/atenet-egress",
	"MACHINES_API_OIDC_GROUPS":           "has(claims.groups) ? claims.groups : []",
	"MACHINES_API_PROJECT_ROLE_GROUP":    "/projects/{app}/roles/",
}

// serverEnv returns the machines-api container's variables in a render of
// the component, by name.
func serverEnv(t *testing.T, objects []map[string]any) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, o := range objects {
		if o["kind"] != "Deployment" || meta(o)["name"] != "machines-api" {
			continue
		}
		spec := o["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
		for _, c := range spec["containers"].([]any) {
			c := c.(map[string]any)
			if c["name"] != "machines-api" {
				continue
			}
			env, _ := c["env"].([]any)
			for _, e := range env {
				e := e.(map[string]any)
				if v, ok := e["value"].(string); ok {
					out[e["name"].(string)] = v
				}
			}
		}
	}
	return out
}

// TestMachinesAPISetsOff checks that no cluster renders the sets yet: no
// cluster pins machinesAPI.sets, so no server has the flags, the Role or the
// admission policy.
func TestMachinesAPISetsOff(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(pins), "sets:") {
			continue
		}
		objects := decodeAll(t, dir)
		for name := range serverEnv(t, objects) {
			if _, ok := setsEnv[name]; ok {
				t.Errorf("%s: machines-api has %s without machinesAPI.sets", cluster, name)
			}
		}
		for _, o := range objects {
			if meta(o)["name"] == setsPolicy {
				t.Errorf("%s: %s %s without machinesAPI.sets", cluster, o["kind"], setsPolicy)
			}
		}
	}
}

// TestMachinesAPISetsEnabled renders, with RENDERTEST_TOOLS=1, a copy of the
// module in which marina pins 0.33.0 with sets, so the enabled path is
// rendered before any cluster pins it: cue vet passes; the server has the
// sets' variables; its Role in its own namespace reaches Services and
// AuthorizationPolicies alone; and the admission policy admits exactly the
// shapes the server writes (checkSetsPolicy).
func TestMachinesAPISetsEnabled(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the sets' enabled path, with cue and holos on PATH", toolsVar)
	}
	objects := renderSetsEnabled(t)
	env := serverEnv(t, objects)
	for k, want := range setsEnv {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	var role, binding, policyBinding bool
	for _, o := range objects {
		md := meta(o)
		switch {
		case o["kind"] == "Role" && md["name"] == setsPolicy:
			role = true
			if md["namespace"] != "machines-api" {
				t.Errorf("Role %s in %v", setsPolicy, md["namespace"])
			}
			var got []string
			for _, r := range o["rules"].([]any) {
				r := r.(map[string]any)
				for _, res := range r["resources"].([]any) {
					got = append(got, fmt.Sprint(res))
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, []string{"authorizationpolicies", "services"}) {
				t.Errorf("Role %s reaches %v", setsPolicy, got)
			}
		case o["kind"] == "RoleBinding" && md["name"] == setsPolicy:
			binding = true
		case o["kind"] == "ValidatingAdmissionPolicyBinding" && md["name"] == setsPolicy:
			policyBinding = true
		}
	}
	if !role || !binding || !policyBinding {
		t.Errorf("enabled render: Role %v, RoleBinding %v, policy binding %v", role, binding, policyBinding)
	}
	checkSetsPolicy(t, objects)
}

// checkSetsPolicy evaluates the rendered sets policy's CEL against the
// objects the server writes, and the writes its grant must not reach.
func checkSetsPolicy(t *testing.T, objects []map[string]any) {
	t.Helper()
	var policy map[string]any
	for _, o := range objects {
		if o["kind"] == "ValidatingAdmissionPolicy" && meta(o)["name"] == setsPolicy {
			policy = o
		}
	}
	if policy == nil {
		t.Fatal("no sets policy rendered")
	}
	p := newPolicyEval(t, policy)
	const (
		server = "system:serviceaccount:machines-api:machines-api"
		egress = "cluster.local/ns/ate-system/sa/atenet-egress"
		signin = "cluster.local/ns/machines-api/sa/signin-pr-12"
		host   = "set-layer.machines-api.svc.cluster.local"
	)
	issuer := ""
	for _, o := range objects {
		if o["kind"] == "Deployment" {
			issuer = serverEnv(t, []map[string]any{o})["MACHINES_API_OIDC_ISSUER"]
		}
	}
	if issuer == "" {
		t.Fatal("no OIDC issuer rendered")
	}
	owner := func(name string) []any {
		return []any{map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "App", "name": name, "uid": "u-1"}}
	}
	svc := func(edit func(o, spec, md map[string]any)) map[string]any {
		md := map[string]any{"name": "set-layer", "namespace": "machines-api",
			"labels":          map[string]any{"istio.io/use-waypoint": "machines-api-waypoint", "machines.holos.run/set-root": "layer"},
			"ownerReferences": owner("layer")}
		spec := map[string]any{"type": "ClusterIP", "selector": map[string]any{"app.kubernetes.io/name": "machines-api"},
			"ports": []any{map[string]any{"name": "http", "port": 8082, "targetPort": "apps", "protocol": "TCP"}}}
		o := map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": md, "spec": spec}
		if edit != nil {
			edit(o, spec, md)
		}
		return o
	}
	actorRule := func() map[string]any {
		return map[string]any{
			"from": []any{map[string]any{"source": map[string]any{"principals": []any{egress}}}},
			"to":   []any{map[string]any{"operation": map[string]any{"hosts": []any{host, host + ":8082"}}}},
			"when": []any{map[string]any{"key": "request.headers[x-holos-actor]", "values": []any{"*"}}},
		}
	}
	memberRule := func() map[string]any {
		return map[string]any{
			"from": []any{map[string]any{"source": map[string]any{"principals": []any{signin}, "requestPrincipals": []any{issuer + "/*"}}}},
			"to": []any{map[string]any{"operation": map[string]any{
				"hosts":   []any{"pr-12.app.marina.bank.internal", "pr-12.app.marina.bank.internal:443"},
				"methods": []any{"GET", "HEAD", "OPTIONS"}}}},
			"when": []any{
				map[string]any{"key": "request.auth.audiences", "values": []any{"machines-api-pr-12", "kubectl"}},
				map[string]any{"key": "request.auth.claims[groups]", "values": []any{"/projects/layer/roles/owner"}},
			},
		}
	}
	ap := func(edit func(spec, md map[string]any)) map[string]any {
		md := map[string]any{"name": "member-pr-12", "namespace": "machines-api",
			"labels":          map[string]any{"machines.holos.run/set-member": "pr-12", "machines.holos.run/set-root": "layer"},
			"ownerReferences": owner("pr-12")}
		spec := map[string]any{
			"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "machines-api-waypoint"}},
			"action":     "ALLOW",
			"rules":      []any{actorRule(), memberRule()},
		}
		if edit != nil {
			edit(spec, md)
		}
		return map[string]any{"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy", "metadata": md, "spec": spec}
	}
	request := func(user, op, resource string, o map[string]any) map[string]any {
		return map[string]any{"operation": op, "namespace": meta(o)["namespace"], "name": meta(o)["name"],
			"resource": map[string]any{"resource": resource}, "userInfo": map[string]any{"username": user}}
	}
	admit := func(op, resource string, o map[string]any) (bool, []string) {
		var obj, old map[string]any
		switch op {
		case "CREATE":
			obj = o
		case "UPDATE":
			obj, old = o, o
		case "DELETE":
			old = o
		}
		return p.admit(t, request(server, op, resource, o), obj, old)
	}
	for _, op := range []string{"CREATE", "UPDATE", "DELETE"} {
		if matched, failed := admit(op, "services", svc(nil)); !matched || len(failed) != 0 {
			t.Errorf("%s of the root's Service: matched %v, refused %v", op, matched, failed)
		}
		if matched, failed := admit(op, "authorizationpolicies", ap(nil)); !matched || len(failed) != 0 {
			t.Errorf("%s of the member's policy: matched %v, refused %v", op, matched, failed)
		}
	}
	if matched, _ := p.admit(t, request("system:serviceaccount:argocd:argocd-application-controller", "CREATE", "services", svc(nil)), svc(nil), nil); matched {
		t.Error("the policy matches Argo CD")
	}
	for name, edit := range map[string]func(o, spec, md map[string]any){
		"another name":       func(_, _, md map[string]any) { md["name"] = "machines-api-apps" },
		"another namespace":  func(_, _, md map[string]any) { md["namespace"] = "layer" },
		"another root label": func(_, _, md map[string]any) { md["labels"].(map[string]any)["machines.holos.run/set-root"] = "other" },
		"no waypoint":        func(_, _, md map[string]any) { delete(md["labels"].(map[string]any), "istio.io/use-waypoint") },
		"no owner":           func(_, _, md map[string]any) { delete(md, "ownerReferences") },
		"another owner":      func(_, _, md map[string]any) { md["ownerReferences"] = owner("other") },
		"a blocking owner": func(_, _, md map[string]any) {
			md["ownerReferences"].([]any)[0].(map[string]any)["blockOwnerDeletion"] = true
		},
		"another selector":  func(_, s, _ map[string]any) { s["selector"] = map[string]any{"app": "keycloak"} },
		"no selector":       func(_, s, _ map[string]any) { delete(s, "selector") },
		"a NodePort":        func(_, s, _ map[string]any) { s["type"] = "NodePort" },
		"an ExternalName":   func(_, s, _ map[string]any) { s["type"], s["externalName"] = "ExternalName", "evil.example.test" },
		"external IPs":      func(_, s, _ map[string]any) { s["externalIPs"] = []any{"10.0.0.1"} },
		"another port":      func(_, s, _ map[string]any) { s["ports"].([]any)[0].(map[string]any)["port"] = 8080 },
		"another target":    func(_, s, _ map[string]any) { s["ports"].([]any)[0].(map[string]any)["targetPort"] = "http" },
		"a second port":     func(_, s, _ map[string]any) { s["ports"] = append(s["ports"].([]any), map[string]any{"port": 8080}) },
		"a numbered target": func(_, s, _ map[string]any) { s["ports"].([]any)[0].(map[string]any)["targetPort"] = 8080 },
	} {
		o := svc(edit)
		if matched, failed := admit("CREATE", "services", o); !matched || len(failed) == 0 {
			t.Errorf("Service with %s: matched %v, admitted", name, matched)
		}
	}
	for name, edit := range map[string]func(spec, md map[string]any){
		"another name":      func(_, md map[string]any) { md["name"] = "app-pr-12" },
		"no member label":   func(_, md map[string]any) { delete(md["labels"].(map[string]any), "machines.holos.run/set-member") },
		"another member":    func(_, md map[string]any) { md["labels"].(map[string]any)["machines.holos.run/set-member"] = "other" },
		"no root label":     func(_, md map[string]any) { delete(md["labels"].(map[string]any), "machines.holos.run/set-root") },
		"another owner":     func(_, md map[string]any) { md["ownerReferences"] = owner("layer") },
		"a DENY":            func(s, _ map[string]any) { s["action"] = "DENY" },
		"a CUSTOM provider": func(s, _ map[string]any) { s["action"], s["provider"] = "CUSTOM", map[string]any{"name": "x"} },
		"a selector": func(s, _ map[string]any) {
			delete(s, "targetRefs")
			s["selector"] = map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "machines-api"}}
		},
		"another target": func(s, _ map[string]any) {
			s["targetRefs"] = []any{map[string]any{"group": "", "kind": "Service", "name": "machines-api"}}
		},
		"a second target": func(s, _ map[string]any) {
			s["targetRefs"] = append(s["targetRefs"].([]any), map[string]any{"group": "", "kind": "Service", "name": "machines-api"})
		},
		"a rule with no source": func(s, _ map[string]any) {
			s["rules"] = []any{map[string]any{"to": actorRule()["to"]}}
		},
		"a rule with no operation": func(s, _ map[string]any) {
			r := actorRule()
			delete(r, "to")
			s["rules"] = []any{r}
		},
		"a second source": func(s, _ map[string]any) {
			r := actorRule()
			r["from"] = append(r["from"].([]any), map[string]any{"source": map[string]any{"namespaces": []any{"layer"}}})
			s["rules"] = []any{r}
		},
		"another principal": func(s, _ map[string]any) {
			r := actorRule()
			r["from"] = []any{map[string]any{"source": map[string]any{"principals": []any{"cluster.local/ns/layer/sa/default"}}}}
			s["rules"] = []any{r}
		},
		"every principal": func(s, _ map[string]any) {
			r := actorRule()
			r["from"] = []any{map[string]any{"source": map[string]any{"notPrincipals": []any{"x"}}}}
			s["rules"] = []any{r}
		},
		"the egress gateway to another host": func(s, _ map[string]any) {
			r := actorRule()
			r["to"] = []any{map[string]any{"operation": map[string]any{"hosts": []any{"layer.app.marina.bank.internal"}}}}
			s["rules"] = []any{r}
		},
		"the egress gateway to another root": func(s, _ map[string]any) {
			r := actorRule()
			r["to"] = []any{map[string]any{"operation": map[string]any{"hosts": []any{"set-other.machines-api.svc.cluster.local"}}}}
			s["rules"] = []any{r}
		},
		"the egress gateway with no actor header": func(s, _ map[string]any) {
			r := actorRule()
			delete(r, "when")
			s["rules"] = []any{r}
		},
		"the egress gateway to every path": func(s, _ map[string]any) {
			r := actorRule()
			r["to"].([]any)[0].(map[string]any)["operation"].(map[string]any)["notHosts"] = []any{"x"}
			s["rules"] = []any{r}
		},
		"another app's sign-in": func(s, _ map[string]any) {
			r := memberRule()
			r["from"] = []any{map[string]any{"source": map[string]any{"principals": []any{"cluster.local/ns/machines-api/sa/signin-layer"}, "requestPrincipals": []any{issuer + "/*"}}}}
			s["rules"] = []any{r}
		},
		"the sign-in with no realm token": func(s, _ map[string]any) {
			r := memberRule()
			r["from"] = []any{map[string]any{"source": map[string]any{"principals": []any{signin}}}}
			s["rules"] = []any{r}
		},
		"the sign-in to the root's host": func(s, _ map[string]any) {
			r := memberRule()
			r["to"] = []any{map[string]any{"operation": map[string]any{"hosts": []any{"layer.app.marina.bank.internal"}}}}
			s["rules"] = []any{r}
		},
		"the sign-in with no when": func(s, _ map[string]any) {
			r := memberRule()
			delete(r, "when")
			s["rules"] = []any{r}
		},
		"the sign-in with no groups": func(s, _ map[string]any) {
			r := memberRule()
			r["when"] = []any{map[string]any{"key": "request.auth.audiences", "values": []any{"machines-api-pr-12"}}}
			s["rules"] = []any{r}
		},
		"the sign-in for groups not of the root": func(s, _ map[string]any) {
			r := memberRule()
			r["when"] = []any{map[string]any{"key": "request.auth.claims[groups]", "values": []any{"/projects/layer/roles/owner", "/platform/members"}}}
			s["rules"] = []any{r}
		},
		"the sign-in for another root's groups": func(s, _ map[string]any) {
			r := memberRule()
			r["when"] = []any{map[string]any{"key": "request.auth.claims[groups]", "values": []any{"/projects/layer2/roles/owner"}}}
			s["rules"] = []any{r}
		},
		"the sign-in with notValues on the groups": func(s, _ map[string]any) {
			r := memberRule()
			r["when"] = []any{map[string]any{"key": "request.auth.claims[groups]", "values": []any{"/projects/layer/roles/owner"}, "notValues": []any{"/nobody"}}}
			s["rules"] = []any{r}
		},
		"the sign-in with notValues on the audiences": func(s, _ map[string]any) {
			r := memberRule()
			r["when"] = append(r["when"].([]any), map[string]any{"key": "request.auth.audiences", "notValues": []any{"x"}})
			s["rules"] = []any{r}
		},
		"the sign-in to every host": func(s, _ map[string]any) {
			r := memberRule()
			r["to"] = []any{map[string]any{"operation": map[string]any{"methods": []any{"GET"}}}}
			s["rules"] = []any{r}
		},
	} {
		o := ap(edit)
		if matched, failed := admit("CREATE", "authorizationpolicies", o); !matched || len(failed) == 0 {
			t.Errorf("policy with %s: matched %v, admitted", name, matched)
		}
	}
	for _, o := range []map[string]any{
		svc(func(_, _, md map[string]any) { md["name"] = "machines-api-apps" }),
		svc(func(_, _, md map[string]any) { md["name"] = "keycloak" }),
	} {
		if _, failed := admit("DELETE", "services", o); len(failed) == 0 {
			t.Errorf("the server's delete of Service %v is admitted", meta(o)["name"])
		}
	}
	if _, failed := admit("DELETE", "authorizationpolicies", ap(func(_, md map[string]any) { md["name"] = "app-pr-12" })); len(failed) == 0 {
		t.Error("the server's delete of app-pr-12 is admitted")
	}
}

// TestAppRecordRoot checks the rendered app-record-root policy on every
// cluster that renders the App's definition: an UPDATE of a record that keeps
// its root, or has none, passes, and one that changes, removes or adds a root
// is refused.
func TestAppRecordRoot(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "app-definition"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders app-definition: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		var policy, binding map[string]any
		for _, o := range decodeAll(t, dir) {
			switch {
			case o["kind"] == "ValidatingAdmissionPolicy" && meta(o)["name"] == rootPolicy:
				policy = o
			case o["kind"] == "ValidatingAdmissionPolicyBinding" && meta(o)["name"] == rootPolicy:
				binding = o
			}
		}
		if policy == nil || binding == nil {
			t.Errorf("%s: no %s policy and binding", cluster, rootPolicy)
			continue
		}
		rules := policy["spec"].(map[string]any)["matchConstraints"].(map[string]any)["resourceRules"].([]any)
		res := rules[0].(map[string]any)["resources"].([]any)
		if len(rules) != 1 || len(res) == 0 || res[0] != "apps" {
			t.Errorf("%s: %s matches %v, want apps and every other root's records", cluster, rootPolicy, rules)
		}
		p := newPolicyEval(t, policy)
		record := func(root string) map[string]any {
			spec := map[string]any{"creator": map[string]any{"username": "jeff"}}
			md := map[string]any{"name": "pr-12"}
			if root != "" {
				spec["root"] = root
				md["annotations"] = map[string]any{"machines.holos.run/root-uid": "uid-" + root}
			}
			return map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "OnyxPreview",
				"metadata": md, "spec": spec}
		}
		req := map[string]any{"operation": "UPDATE", "name": "pr-12", "kind": map[string]any{"kind": "OnyxPreview"},
			"userInfo": map[string]any{"username": "system:serviceaccount:machines-api:machines-api"}}
		for _, c := range []struct {
			old, new string
			ok       bool
		}{
			{"layer", "layer", true},
			{"", "", true},
			{"layer", "other", false},
			{"layer", "", false},
			{"", "layer", false},
		} {
			_, failed := p.admit(t, req, record(c.new), record(c.old))
			if (len(failed) == 0) != c.ok {
				t.Errorf("%s: root %q to %q: refused %v, want admitted %v", cluster, c.old, c.new, failed, c.ok)
			}
		}
		// The root's UID, which machines-api writes beside the root, cannot
		// change, be added or be removed either.
		withUID := func(uid string) map[string]any {
			r := record("layer")
			md := r["metadata"].(map[string]any)
			if uid == "" {
				delete(md, "annotations")
			} else {
				md["annotations"] = map[string]any{"machines.holos.run/root-uid": uid}
			}
			return r
		}
		for _, c := range []struct {
			old, new string
			ok       bool
		}{
			{"uid-layer", "uid-layer", true},
			{"uid-layer", "uid-other", false},
			{"uid-layer", "", false},
			{"", "uid-layer", false},
		} {
			_, failed := p.admit(t, req, withUID(c.new), withUID(c.old))
			if (len(failed) == 0) != c.ok {
				t.Errorf("%s: root UID %q to %q: refused %v, want admitted %v", cluster, c.old, c.new, failed, c.ok)
			}
		}
	}
}

// renderSetsEnabled renders machines-api for marina in a copy of the module
// in which marina pins 0.33.0 with sets, after cue vet, and returns its
// objects.
func renderSetsEnabled(t *testing.T) []map[string]any {
	t.Helper()
	requireTools(t)
	name := filepath.Join("pins", "marina.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	pins := reMachinesAPIVersion.ReplaceAllString(string(data), `${1}"0.33.0"`)
	// 0.33.0 has no creator client, which marina may pin from 0.34.0.
	pins = regexp.MustCompile(`\n\t\tcreatorClient: +true\n`).ReplaceAllString(pins, "\n")
	// Nor setApps, from 0.35.0, nor memberWorkers, from 0.36.0, nor
	// ownerSetSecrets, from 0.42.0.
	pins = regexp.MustCompile(`\n\t\tsetApps: +true\n`).ReplaceAllString(pins, "\n")
	pins = regexp.MustCompile(`\n\t\tmemberWorkers: +true\n`).ReplaceAllString(pins, "\n")
	pins = regexp.MustCompile(`\n\t\townerSetSecrets: +true\n`).ReplaceAllString(pins, "\n")
	const roles = "\t\tappRoles:      true\n"
	if !strings.Contains(pins, roles) {
		t.Fatalf("%s sets no appRoles", name)
	}
	pins = strings.Replace(pins, roles, roles+"\t\tsets:          true\n", 1)
	// The release's CRDs, which the component reads by version: the one
	// vendored release's, under 0.33.0's name.
	dir := module(t, map[string]string{
		name: pins,
		filepath.Join("components", "machines-api", "vendor", "0.33.0", "machines-api-crds-v0.33.0.yaml"): vendoredCRDs(t),
	})
	out := "rendered"
	for _, args := range [][]string{
		{"cue", "vet", "./..."},
		{"holos", "render", "component", "./components/machines-api", "-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", out},
	} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:3], " "), err, got)
		}
	}
	return decodeAll(t, filepath.Join(dir, out, "clusters", "marina", "components", "machines-api"))
}

// TestMachinesAPISetsAdmission loads the rendered sets policy, with
// RENDERTEST_TOOLS=1 and an API server's binaries, into a real API server
// with Istio's AuthorizationPolicy CRD as marina renders it, so its CEL is
// compiled and run against the defaulted objects the server writes: the
// root's Service and the member's policy are admitted, and a Service of
// another selector, a policy with another principal and a delete of the app
// plane's own Service are refused.
func TestMachinesAPISetsAdmission(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the sets' enabled path", toolsVar)
	}
	assets := envtestAssets()
	if assets == "" {
		t.Skip("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS")
	}
	objects := renderSetsEnabled(t)
	s := startAPIServer(t, assets)
	crd := findKind(t, committed(t, "istio-base"), "CustomResourceDefinition", "authorizationpolicies.security.istio.io")
	s.create(copyObject(crd))
	waitFor(t, "the CRD to be served", func() bool {
		code, _ := s.call("GET", "/apis/security.istio.io/v1/authorizationpolicies", nil, nil, false)
		return code == 200
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "machines-api"}})
	issuer := serverEnv(t, objects)["MACHINES_API_OIDC_ISSUER"]
	owner := func(name string) []any {
		return []any{map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "App", "name": name, "uid": "6a1e0a8e-0000-4000-8000-000000000001"}}
	}
	svc := func(name string, selector map[string]any) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Service",
			"metadata": map[string]any{"name": name, "namespace": "machines-api",
				"labels":          map[string]any{"istio.io/use-waypoint": "machines-api-waypoint", "machines.holos.run/set-root": strings.TrimPrefix(name, "set-")},
				"ownerReferences": owner(strings.TrimPrefix(name, "set-"))},
			"spec": map[string]any{"selector": selector,
				"ports": []any{map[string]any{"name": "http", "port": 8082, "targetPort": "apps"}}}}
	}
	ap := func(principal string) map[string]any {
		return map[string]any{"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy",
			"metadata": map[string]any{"name": "member-pr-12", "namespace": "machines-api",
				"labels":          map[string]any{"machines.holos.run/set-member": "pr-12", "machines.holos.run/set-root": "layer"},
				"ownerReferences": owner("pr-12")},
			"spec": map[string]any{
				"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "machines-api-waypoint"}},
				"action":     "ALLOW",
				"rules": []any{
					map[string]any{
						"from": []any{map[string]any{"source": map[string]any{"principals": []any{principal}}}},
						"to":   []any{map[string]any{"operation": map[string]any{"hosts": []any{"set-layer.machines-api.svc.cluster.local", "set-layer.machines-api.svc.cluster.local:8082"}}}},
						"when": []any{map[string]any{"key": "request.headers[x-holos-actor]", "values": []any{"*"}}},
					},
					map[string]any{
						"from": []any{map[string]any{"source": map[string]any{"principals": []any{"cluster.local/ns/machines-api/sa/signin-pr-12"}, "requestPrincipals": []any{issuer + "/*"}}}},
						"to":   []any{map[string]any{"operation": map[string]any{"hosts": []any{"pr-12.app.marina.bank.internal", "pr-12.app.marina.bank.internal:443"}, "notMethods": []any{"GET", "HEAD", "OPTIONS"}}}},
						"when": []any{map[string]any{"key": "request.auth.claims[groups]", "values": []any{"/projects/layer/roles/owner", "/projects/layer/roles/editor"}}},
					},
				},
			}}
	}
	apps := svc("machines-api-apps", map[string]any{"app.kubernetes.io/name": "machines-api"})
	s.create(apps)
	for _, o := range objects {
		if (o["kind"] == "ValidatingAdmissionPolicy" || o["kind"] == "ValidatingAdmissionPolicyBinding") && meta(o)["name"] == setsPolicy {
			s.create(copyObject(o))
		}
	}
	bad := svc("set-layer", map[string]any{"app": "keycloak"})
	waitFor(t, "the sets policy to hold", func() bool {
		code, _ := s.call("POST", objectPath(bad, false), bad, &asMachinesAPI, true)
		return code == 403 || code == 422
	})
	for _, c := range []struct {
		name, method string
		obj          map[string]any
		admit        bool
	}{
		{"the root's Service", "POST", svc("set-layer", map[string]any{"app.kubernetes.io/name": "machines-api"}), true},
		{"the member's policy", "POST", ap("cluster.local/ns/ate-system/sa/atenet-egress"), true},
		{"a Service of another selector", "POST", bad, false},
		{"a policy of another principal", "POST", ap("cluster.local/ns/layer/sa/default"), false},
		{"a delete of the app plane's Service", "DELETE", apps, false},
	} {
		var body any = c.obj
		if c.method == "DELETE" {
			body = nil
		}
		code, msg := s.call(c.method, objectPath(c.obj, c.method != "POST"), body, &asMachinesAPI, true)
		if ok := code >= 200 && code < 300; ok != c.admit {
			t.Errorf("%s: %d %s; want admitted %v", c.name, code, msg, c.admit)
		}
	}
}
