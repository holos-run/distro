package rendertest

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
	"go.yaml.in/yaml/v3"
)

// requestLog is the provider of the request log of the gateways and the
// waypoints (RequestLog, components/istio.cue).
const requestLog = "request-log"

// requestLogFields returns the fields of a line of the log of a provider, from the
// mesh configuration among objs, or nil when there is no such provider.
func requestLogFields(t *testing.T, objs []map[string]any, provider string) map[string]any {
	t.Helper()
	var mesh map[string]any
	if err := yaml.Unmarshal([]byte(tstr(tdig(findObject(objs, "ConfigMap", "istio"), "data", "mesh"))), &mesh); err != nil {
		t.Fatal(err)
	}
	providers, _ := mesh["extensionProviders"].([]any)
	for _, p := range providers {
		if tdig(p, "name") == provider {
			fields, _ := tdig(p, "envoyFileAccessLog", "logFormat", "labels").(map[string]any)
			return fields
		}
	}
	return nil
}

// evalCEL evaluates an expression of Envoy's attributes.
func evalCEL(t *testing.T, expr string, vars map[string]any) any {
	t.Helper()
	env, err := cel.NewEnv(cel.Variable("request", cel.DynType), cel.Variable("response", cel.DynType), cel.Variable("filter_state", cel.DynType))
	if err != nil {
		t.Fatal(err)
	}
	ast, issues := env.Compile(expr)
	if issues.Err() != nil {
		t.Fatalf("%s: %v", expr, issues.Err())
	}
	program, err := env.Program(ast)
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := program.Eval(vars)
	if err != nil {
		t.Fatal(err)
	}
	return out.Value()
}

// TestRequestLogPath checks, on each cluster, that the request log has the path
// of a request without its query, and none where the path holds the secret of an
// upload, whatever way the request is written. No field has a query, a token or a
// cookie.
func TestRequestLogPath(t *testing.T) {
	path := regexp.MustCompile(`^%CEL\((.*)\)%$`)
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "istiod"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders istiod: %v", err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(dir))), func(t *testing.T) {
			objs := decodeAll(t, dir)
			fields := requestLogFields(t, objs, requestLog)
			if fields == nil {
				t.Fatalf("the mesh configuration has no provider %s", requestLog)
			}
			// A waypoint has a second one, whose source is not what a caller wrote.
			if direct := requestLogFields(t, objs, requestLog+"-direct"); direct != nil {
				if got := direct["source"]; got != "%FILTER_STATE(envoy.filters.listener.original_dst.remote_ip:FIELD:ip)%" {
					t.Errorf("the log of a waypoint has the source %v, which a caller can write", got)
				}
				direct["source"] = fields["source"]
				if !maps.Equal(direct, fields) {
					t.Errorf("the log of a waypoint has the fields %v, want %v", direct, fields)
				}
			}
			// Only these say anything that the client wrote. A sign-in callback has
			// a code in its query, and a request can have a token or a session in
			// Authorization or Cookie, so a new field is added here on purpose.
			for name, value := range fields {
				if v := tstr(value); name != "path" && !slices.Contains([]string{
					"%START_TIME%", "%REQ(X-REQUEST-ID)%", "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%",
					"%FILTER_STATE(io.istio.peer_principal:PLAIN)%", "%REQ(:AUTHORITY)%", "%REQ(:METHOD)%",
					"%RESPONSE_CODE%", "%RESPONSE_CODE_DETAILS%", "%BYTES_RECEIVED%", "%BYTES_SENT%",
					"%DURATION%", "%REQ(USER-AGENT)%",
				}, v) {
					t.Errorf("the field %s is %s, which is not known to hold no secret", name, v)
				}
			}
			for _, attribute := range regexp.MustCompile(`(request|response|connection|metadata|filter_state)[.\[][\w.]*`).FindAllString(tstr(fields["path"]), -1) {
				if attribute != "request.host.matches" && attribute != "request.url_path.matches" && attribute != "request.url_path" {
					t.Errorf("the path reads %s, and only the path without its query is known to hold no secret", attribute)
				}
			}
			m := path.FindStringSubmatch(strings.ReplaceAll(tstr(fields["path"]), "\n", " "))
			if m == nil {
				t.Fatalf("the path is %v, want an expression", fields["path"])
			}
			for _, tc := range []struct{ host, path, want string }{
				{"web.shop.example.org", "/api/v1", "/api/v1"},
				{"web.shop.example.org", "/uploads/1", "/uploads/1"},
				{"holos-api.example.org", "/upload/SECRET/x", ""},
				{"holos-api.example.org", "//upload/SECRET", ""},
				{"upload.example.org", "/upload/SECRET", ""},
				{"UPLOAD.example.org:443", "/x/%75pload/SECRET", ""},
			} {
				vars := map[string]any{"request": map[string]any{"host": tc.host, "url_path": tc.path}, "response": map[string]any{}}
				if got := evalCEL(t, m[1], vars); got != tc.want {
					t.Errorf("the path of %s%s is logged as %q, want %q", tc.host, tc.path, got, tc.want)
				}
			}
		})
	}
}

// TestGatewayRefusals checks, on each cluster, that every Gateway of the
// platform's ingress has the request log and puts the request's ID in its
// answers, and that the ingress Gateway logs what a policy refused and nothing
// else.
func TestGatewayRefusals(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "ingress-gateway"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders ingress-gateway: %v", err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(filepath.Dir(filepath.Dir(dir))), func(t *testing.T) {
			objs := decodeAll(t, dir)
			targets := map[string][]string{}
			for _, o := range objs {
				kind := tstr(o["kind"])
				refs, _ := tdig(o, "spec", "targetRefs").([]any)
				for _, r := range refs {
					// The waypoints of the projects have theirs by their class
					// (TestWaypointRefusals).
					if tdig(r, "kind") == "Gateway" {
						targets[kind] = append(targets[kind], tstr(tdig(r, "name")))
					}
				}
				if kind == "Gateway" {
					targets[kind] = append(targets[kind], tstr(meta(o)["name"]))
				}
			}
			slices.Sort(targets["Gateway"])
			for _, kind := range []string{"Telemetry", "EnvoyFilter"} {
				slices.Sort(targets[kind])
				if !slices.Equal(targets[kind], targets["Gateway"]) {
					t.Errorf("a %s is for the Gateways %v, want %v", kind, targets[kind], targets["Gateway"])
				}
			}
			logging, _ := tdig(findObject(objs, "Telemetry", "ingress"), "spec", "accessLogging").([]any)
			if len(logging) != 1 {
				t.Fatalf("the ingress Gateway logs with %v", logging)
			}
			expr := tstr(tdig(logging[0], "filter", "expression"))
			for details, want := range map[string]bool{
				"rbac_access_denied_matched_policy[none]":                 true,
				"rbac_access_denied_matched_policy[ns[a]-policy[b]-r[0]]": true,
				"jwt_authn_access_denied{Jwt_is_missing}":                 true,
				"ext_authz_denied": true,
				"via_upstream":     false,
				"route_not_found":  false,
				"direct_response":  false,
			} {
				vars := map[string]any{"request": map[string]any{}, "response": map[string]any{"code_details": details}}
				if got := evalCEL(t, expr, vars); got != want {
					t.Errorf("a request that ended with %s is logged: %v, want %v", details, got, want)
				}
			}
		})
	}
}

// TestIngressClientAddress checks that a cluster whose network keeps the
// client's address has a gateway Service that does too, and that the render
// fails where a rule on that address would read a node's.
func TestIngressClientAddress(t *testing.T) {
	if os.Getenv(toolsVar) == "" {
		t.Skipf("set %s=1 to render with cue and holos", toolsVar)
	}
	requireTools(t)
	const component = "ingress-gateway"
	rules := map[string]string{filepath.Join("components", "address-rules-test.cue"): "package holos\n\nIngressGateway: addressRules: true\n"}
	keeps := map[string]string{"client-address-test.cue": "package holos\n\nclusters: treasury: ingress: loadBalancer: keepsClientAddress: true\n"}
	both := map[string]string{}
	for _, m := range []map[string]string{rules, keeps} {
		for k, v := range m {
			both[k] = v
		}
	}
	for _, tc := range []struct {
		name, cluster string
		files         map[string]string
		local, fails  bool
	}{
		{"kept", "treasury", keeps, true, false},
		{"kept, with rules", "treasury", both, true, false},
		{"not kept", "tidepool", nil, false, false},
		{"not kept, with rules", "tidepool", rules, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := module(t, tc.files)
			out, err := run(dir, "holos", "render", "component", "./components/"+component,
				"-t", "clusterName="+tc.cluster, "-t", "holos_component_name="+component, "--write-to", "rendered")
			if tc.fails {
				if err == nil || !strings.Contains(out, "_addressRulesNeedClientAddress") {
					t.Errorf("the render accepts a rule on an address it does not see: %v\n%s", err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v:\n%s", err, out)
			}
			service := tstr(tdig(findObject(decodeAll(t, filepath.Join(dir, "rendered")), "ConfigMap", component), "data", "service"))
			if got := strings.Contains(service, "externalTrafficPolicy: Local"); got != tc.local {
				t.Errorf("the gateway's Service keeps the address: %v, want %v:\n%s", got, tc.local, service)
			}
		})
	}
}

// passedThrough returns the hosts of a Gateway's listeners that pass TLS
// through, whose requests the Gateway cannot read.
func passedThrough(gateway map[string]any) []string {
	var hosts []string
	listeners, _ := tdig(gateway, "spec", "listeners").([]any)
	for _, l := range listeners {
		if tdig(l, "tls", "mode") == "Passthrough" {
			hosts = append(hosts, tstr(tdig(l, "hostname")))
		}
	}
	return hosts
}

// deniesPassedThrough returns the rules of an AuthorizationPolicy that would
// refuse connections to one of hosts, which a Gateway passes through. Istio
// drops a host, a path and a method from a DENY there, so a rule has to leave
// the hosts out by the name in TLS.
func deniesPassedThrough(policy map[string]any, hosts []string) []any {
	if tdig(policy, "spec", "action") != "DENY" {
		return nil
	}
	var found []any
	rules, _ := tdig(policy, "spec", "rules").([]any)
	for _, r := range rules {
		conditions, _ := tdig(r, "when").([]any)
		if !slices.ContainsFunc(conditions, func(c any) bool {
			left := strs(tdig(c, "notValues"))
			return tdig(c, "key") == "connection.sni" && !slices.ContainsFunc(hosts, func(h string) bool { return !slices.Contains(left, h) })
		}) {
			found = append(found, r)
		}
	}
	return found
}

// TestGatewayDenies checks, on each cluster, that no DENY on a Gateway refuses
// the hosts that it passes through, such as the Kubernetes API's.
func TestGatewayDenies(t *testing.T) {
	const host = "k8s.example.org"
	rule := func(when ...any) map[string]any {
		return map[string]any{"spec": map[string]any{"action": "DENY", "rules": []any{map[string]any{
			"to":   []any{map[string]any{"operation": map[string]any{"hosts": []any{"web.example.org"}}}},
			"when": when,
		}}}}
	}
	for name, tc := range map[string]struct {
		policy map[string]any
		want   int
	}{
		"by host alone":              {rule(), 1},
		"by host and name in TLS":    {rule(map[string]any{"key": "connection.sni", "notValues": []any{host}}), 0},
		"by host, leaves out others": {rule(map[string]any{"key": "connection.sni", "notValues": []any{"x.example.org"}}), 1},
	} {
		if got := deniesPassedThrough(tc.policy, []string{host}); len(got) != tc.want {
			t.Errorf("a DENY %s: %d rules refuse the passed-through host, want %d", name, len(got), tc.want)
		}
	}

	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster is rendered: %v", err)
	}
	for _, dir := range dirs {
		t.Run(filepath.Base(filepath.Dir(dir)), func(t *testing.T) {
			hosts := map[string][]string{}
			var policies []map[string]any
			for _, o := range decodeAll(t, dir) {
				switch tstr(o["kind"]) {
				case "Gateway":
					if h := passedThrough(o); len(h) > 0 {
						hosts[tstr(meta(o)["namespace"])+"/"+tstr(meta(o)["name"])] = h
					}
				case "AuthorizationPolicy":
					policies = append(policies, o)
				}
			}
			if len(hosts["istio-ingress/ingress"]) == 0 {
				t.Error("the ingress Gateway passes no host through, so this test checks nothing")
			}
			for _, p := range policies {
				refs, _ := tdig(p, "spec", "targetRefs").([]any)
				for _, r := range refs {
					gateway := tstr(meta(p)["namespace"]) + "/" + tstr(tdig(r, "name"))
					if tdig(r, "kind") != "Gateway" || len(hosts[gateway]) == 0 {
						continue
					}
					for _, rule := range deniesPassedThrough(p, hosts[gateway]) {
						t.Errorf("%s refuses %v on the Gateway %s with the rule %v", objectKey(p), hosts[gateway], gateway, rule)
					}
				}
			}
		})
	}
}
