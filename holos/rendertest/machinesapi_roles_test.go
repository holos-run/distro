package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The names the app plane renders for machines-api (MachinesAPI.appRoles,
// components/machines-api.cue).
const (
	rolesWaypoint   = "machines-api-waypoint"
	rolesWaypointID = "cluster.local/ns/machines-api/sa/machines-api-waypoint"
)

// rolesApps are the claims on marina that opt in.
var rolesApps = []string{"hello-app", "hello-two"}

// pinsAppRoles reports whether pins/<cluster>.cue sets machinesAPI.appRoles.
func pinsAppRoles(t *testing.T, cluster string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		if os.IsNotExist(err) {
			return false
		}
		t.Fatal(err)
	}
	block := reMachinesBlock.FindString(string(data))
	return regexp.MustCompile(`\n\t\tappRoles: +true\n`).MatchString(block)
}

// TestMachinesAPIAppRolesPin checks that machinesAPI.appRoles moves with the
// version and the request path: cue vet refuses it on a release before
// 0.11.0, which answers an app's name only with the app's token; refuses it
// without requestPath, which it stands in front of; and from 0.11.0 requires
// it with requestPath, since that release refuses an app's name on the API's
// port.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestMachinesAPIAppRolesPin(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, tc := range []struct {
		version string
		roles   bool
		noPath  bool
		message string
	}{
		{"0.10.0", true, false, "machinesAPI.appRoles is set, but machines-api 0.10.0 is before 0.11.0"},
		{"0.11.0", false, false, "machines-api 0.11.0 serves each app's name only on its app plane, behind sign-in, and needs machinesAPI.appRoles"},
		{"0.11.0", true, true, "machinesAPI.appRoles needs requestPath"},
		{"0.11.0", true, false, ""},
		{"0.11.0", false, true, ""},
		{"0.10.0", false, false, ""},
	} {
		t.Run(fmt.Sprintf("%s roles %v no path %v", tc.version, tc.roles, tc.noPath), func(t *testing.T) {
			pins := marinaPinsWith(t, machinesPin{version: tc.version, pools: true, secrets: true, front: true, roles: tc.roles, noPath: tc.noPath}, "")
			dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): pins})
			got, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case tc.message == "" && err != nil:
				t.Errorf("cue vet: %v:\n%s", err, got)
			case tc.message != "" && err == nil:
				t.Errorf("cue vet passed, want it to fail with %q", tc.message)
			case tc.message != "" && !strings.Contains(got, tc.message):
				t.Errorf("cue vet failed without %q:\n%s", tc.message, got)
			}
		})
	}
}

// TestMachinesAPIAppRolesWiring checks that each cluster renders the sign-in
// and the role check in front of the app plane exactly when its pins set
// machinesAPI.appRoles. Then it renders machines-api for marina in a copy of
// the module, at 0.11.0 with the pin and at 0.10.0 without it, and checks
// the whole wiring with it and none of it without (checkRolesRender).
//
// The scratch renders run only with RENDERTEST_TOOLS=1.
func TestMachinesAPIAppRolesWiring(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		var gateway bool
		for _, o := range readRenderedObjects(t, dir) {
			if o.Kind == "Gateway" && o.Metadata.Name == rolesWaypoint {
				gateway = true
			}
		}
		if pinned := pinsAppRoles(t, cluster); gateway != pinned {
			t.Errorf("%s: machines-api renders the apps' waypoint %v; its pins set appRoles %v", cluster, gateway, pinned)
		}
	}
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render with the pin and without it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	for _, on := range []bool{true, false} {
		t.Run(fmt.Sprintf("roles %v", on), func(t *testing.T) {
			checkRolesRender(t, on)
		})
	}
}

// rolesFiles are the files the app plane's wiring renders in machines-api:
// the shared ones, and each opted-in claim's.
func rolesFiles() []string {
	files := []string{
		"service-machines-api-apps.yaml",
		"gateway-machines-api-waypoint.yaml",
		"requestauthentication-machines-api-waypoint.yaml",
		"authorizationpolicy-machines-api-waypoint.yaml",
		"authorizationpolicy-machines-api-apps.yaml",
		"authorizationpolicy-signin.yaml",
		"envoyfilter-machines-api-waypoint-local-reply.yaml",
		"referencegrant-machines-api-clients.yaml",
	}
	for _, app := range rolesApps {
		files = append(files,
			"httproute-signin-"+app+".yaml",
			"client-machines-api-"+app+".yaml",
			"serviceaccount-signin-"+app+".yaml",
			"deployment-signin-"+app+".yaml",
			"service-signin-"+app+".yaml",
			"externalsecret-signin-"+app+"-cookie.yaml",
		)
	}
	return files
}

// checkRolesRender renders machines-api for marina in a copy of the module,
// with machinesAPI.appRoles at 0.11.0 when on and at 0.10.0 without it
// otherwise, and checks:
//
//   - without it, the wildcard route to the server's API port; with it, no
//     wildcard route, and each app's own route, for its host alone, to its
//     own sign-in proxy, removing a client's identity headers, also spelled
//     with underscores;
//   - the server's app plane, its env and its container port, and the second
//     Service, with the waypoint, on that port;
//   - the waypoint's RequestAuthentication, the realm for every app's client
//     and kubectl, and its AuthorizationPolicy: for each opted-in claim, on
//     its host bare and with :443, from its own proxy alone, with a verified
//     token for its own client or kubectl and no other, the reads for its
//     three groups and every other method for owners and editors, and
//     /platform/owners nowhere;
//   - ztunnel's policies: the app plane's port from the waypoint alone, the
//     proxies' from the ingress gateway alone;
//   - the refusal's request ID and the access log, with no path (the
//     EnvoyFilter), and no Telemetry;
//   - each app's public client, with its own callback alone, and its
//     proxy's arguments.
//
// Without the pin none of these files renders.
func checkRolesRender(t *testing.T, on bool) {
	t.Helper()
	version := "0.10.0"
	if on {
		version = "0.11.0"
	}
	pins := marinaPinsWith(t, machinesPin{version: version, pools: true, secrets: true, front: true, roles: on}, "")
	dir := module(t, map[string]string{filepath.Join("pins", "marina.cue"): pins})
	vendorAs(t, dir, version)
	if got, err := run(dir, "holos", "render", "component", "./components/machines-api",
		"-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", "rendered"); err != nil {
		t.Fatalf("holos render component machines-api: %v:\n%s", err, got)
	}
	rendered := filepath.Join(dir, "rendered", "clusters", "marina", "components", "machines-api")
	for _, f := range rolesFiles() {
		if _, err := os.Stat(filepath.Join(rendered, f)); (err == nil) != on {
			t.Errorf("%s rendered %v, want %v", f, err == nil, on)
		}
	}
	if _, err := os.Stat(filepath.Join(rendered, "httproute-machines-api-apps.yaml")); (err == nil) == on {
		t.Errorf("the wildcard route rendered %v, want %v", err == nil, !on)
	}
	if matches, _ := filepath.Glob(filepath.Join(rendered, "telemetry-*.yaml")); len(matches) > 0 {
		t.Errorf("a Telemetry rendered: %v", matches)
	}

	var listen string
	var port bool
	for _, o := range readRenderedObjects(t, rendered) {
		if o.Kind != "Deployment" || o.Metadata.Name != "machines-api" {
			continue
		}
		for _, c := range o.Spec.Template.Spec.Containers {
			for _, e := range c.Env {
				if e.Name == "MACHINES_API_APP_LISTEN" {
					listen = e.Value
				}
			}
			for _, p := range c.Ports {
				if p.Name == "apps" && p.ContainerPort == 8082 {
					port = true
				}
			}
		}
	}
	if (listen == ":8082") != on || port != on || (!on && listen != "") {
		t.Errorf("the server's app plane: MACHINES_API_APP_LISTEN %q, container port %v; want it %v", listen, port, on)
	}
	if !on {
		route := readYAMLMap(t, filepath.Join(rendered, "httproute-machines-api-apps.yaml"))
		spec := route["spec"].(map[string]any)
		backend := spec["rules"].([]any)[0].(map[string]any)["backendRefs"].([]any)[0]
		if !reflect.DeepEqual(backend, map[string]any{"name": "machines-api", "port": 8080}) {
			t.Errorf("the apps' route goes to %v", backend)
		}
		if !reflect.DeepEqual(spec["hostnames"], []any{"*.app.marina.bank.internal"}) {
			t.Errorf("the apps' route names %v, want the apps' zone alone", spec["hostnames"])
		}
		checkAppsListener(t, "the apps' route", spec)
		return
	}

	for _, app := range rolesApps {
		route := readYAMLMap(t, filepath.Join(rendered, "httproute-signin-"+app+".yaml"))
		spec := route["spec"].(map[string]any)
		if !reflect.DeepEqual(spec["hostnames"], []any{app + ".app.marina.bank.internal"}) {
			t.Errorf("%s's route names %v", app, spec["hostnames"])
		}
		checkAppsListener(t, app+"'s route", spec)
		rule := spec["rules"].([]any)[0].(map[string]any)
		if b := rule["backendRefs"].([]any)[0]; !reflect.DeepEqual(b, map[string]any{"name": "signin-" + app, "port": 4180}) {
			t.Errorf("%s's route goes to %v", app, b)
		}
		removed := fmt.Sprint(rule["filters"])
		for _, h := range []string{"X-Forwarded-Email", "X_Forwarded_Email", "X-Auth-Request-Access-Token", "X_Forwarded_Groups", "X_Forwarded_Preferred_Username"} {
			if !strings.Contains(removed, h) {
				t.Errorf("%s's route does not remove %s: %s", app, h, removed)
			}
		}

		client := readYAMLMap(t, filepath.Join(rendered, "client-machines-api-"+app+".yaml"))
		cs := client["spec"].(map[string]any)
		if cs["type"] != "public" || cs["clientId"] != "machines-api-"+app ||
			!reflect.DeepEqual(cs["redirectUris"], []any{"https://" + app + ".app.marina.bank.internal/oauth2/callback"}) {
			t.Errorf("%s's client %v, want public with its own callback alone", app, cs)
		}

		deploy := readYAMLMap(t, filepath.Join(rendered, "deployment-signin-"+app+".yaml"))
		c := deploy["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
		args := strs(c["args"])
		for _, want := range []string{
			"--upstream=http://machines-api-apps.machines-api.svc.cluster.local:8082",
			"--client-id=machines-api-" + app,
			"--redirect-url=https://" + app + ".app.marina.bank.internal/oauth2/callback",
			"--pass-host-header=true",
			"--pass-user-headers=true",
			"--pass-access-token=false",
			"--code-challenge-method=S256",
			"--skip-jwt-bearer-tokens=true",
		} {
			if !slices.Contains(args, want) {
				t.Errorf("%s's proxy args %v have no %s", app, args, want)
			}
		}
		for _, a := range args {
			if strings.HasPrefix(a, "--extra-jwt-issuers=") && !strings.HasSuffix(a, "=kubectl") {
				t.Errorf("%s's proxy takes bearers for %s", app, a)
			}
			if strings.HasPrefix(a, "--reverse-proxy") || strings.HasPrefix(a, "--allowed-group") {
				t.Errorf("%s's proxy has %s", app, a)
			}
		}
	}

	svc := readYAMLMap(t, filepath.Join(rendered, "service-machines-api-apps.yaml"))
	if l := svc["metadata"].(map[string]any)["labels"].(map[string]any)["istio.io/use-waypoint"]; l != rolesWaypoint {
		t.Errorf("the app plane's Service uses waypoint %v", l)
	}
	if ports := fmt.Sprint(svc["spec"].(map[string]any)["ports"]); !strings.Contains(ports, "port:8082") || !strings.Contains(ports, "targetPort:apps") {
		t.Errorf("the app plane's Service ports %s", ports)
	}

	ra := readYAMLMap(t, filepath.Join(rendered, "requestauthentication-machines-api-waypoint.yaml"))
	jwt := ra["spec"].(map[string]any)["jwtRules"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(jwt["audiences"], []any{"kubectl", "machines-api-hello-app", "machines-api-hello-two"}) || !strings.Contains(fmt.Sprint(jwt["issuer"]), "/realms/") {
		t.Errorf("the RequestAuthentication's rule %v", jwt)
	}

	// Two rules for each opted-in claim on marina, each naming that claim's
	// host, proxy and client alone.
	policy := readYAMLMap(t, filepath.Join(rendered, "authorizationpolicy-machines-api-waypoint.yaml"))
	spec := policy["spec"].(map[string]any)
	if spec["action"] != "ALLOW" {
		t.Errorf("the waypoint's policy action %v", spec["action"])
	}
	type got struct{ principal, methods, notMethods, audiences, groups []string }
	byHost := map[string][]got{}
	for _, r := range spec["rules"].([]any) {
		r := r.(map[string]any)
		src := r["from"].([]any)[0].(map[string]any)["source"].(map[string]any)
		if rp := strs(src["requestPrincipals"]); len(rp) != 1 || !strings.HasSuffix(rp[0], "/*") {
			t.Errorf("a rule's request principals %v, want the realm's", rp)
		}
		op := r["to"].([]any)[0].(map[string]any)["operation"].(map[string]any)
		hosts := strs(op["hosts"])
		if len(hosts) != 2 || hosts[1] != hosts[0]+":443" {
			t.Fatalf("a rule names hosts %v, want one host bare and with :443", hosts)
		}
		g := got{principal: strs(src["principals"]), methods: strs(op["methods"]), notMethods: strs(op["notMethods"])}
		for _, w := range r["when"].([]any) {
			w := w.(map[string]any)
			switch w["key"] {
			case "request.auth.audiences":
				g.audiences = strs(w["values"])
			case "request.auth.claims[groups]":
				g.groups = strs(w["values"])
			default:
				t.Errorf("a rule's condition %v", w)
			}
		}
		byHost[hosts[0]] = append(byHost[hosts[0]], g)
		for _, v := range g.groups {
			if v == "/platform/owners" {
				t.Errorf("the waypoint admits /platform/owners on %s", hosts[0])
			}
		}
	}
	if len(byHost) != len(rolesApps) {
		t.Errorf("the waypoint's rules name hosts %v", byHost)
	}
	for _, app := range rolesApps {
		host := app + ".app.marina.bank.internal"
		role := func(r string) string { return "/projects/" + app + "/roles/" + r }
		proxy := []string{"cluster.local/ns/machines-api/sa/signin-" + app}
		auds := []string{"machines-api-" + app, "kubectl"}
		want := []got{
			{principal: proxy, methods: []string{"GET", "HEAD", "OPTIONS"}, audiences: auds, groups: []string{role("editor"), role("owner"), role("viewer")}},
			{principal: proxy, notMethods: []string{"GET", "HEAD", "OPTIONS"}, audiences: auds, groups: []string{role("editor"), role("owner")}},
		}
		if !reflect.DeepEqual(byHost[host], want) {
			t.Errorf("the rules for %s = %+v, want %+v", host, byHost[host], want)
		}
	}

	deny := readYAMLMap(t, filepath.Join(rendered, "authorizationpolicy-machines-api-apps.yaml"))
	wantDeny := map[string]any{
		"action": "DENY",
		"rules": []any{map[string]any{
			"from": []any{map[string]any{"source": map[string]any{"notPrincipals": []any{rolesWaypointID}}}},
			"to":   []any{map[string]any{"operation": map[string]any{"ports": []any{"8082"}}}},
		}},
		"selector": map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "machines-api"}},
	}
	if !reflect.DeepEqual(deny["spec"], wantDeny) {
		t.Errorf("the app plane's port policy = %v, want %v", deny["spec"], wantDeny)
	}
	proxyPolicy := readYAMLMap(t, filepath.Join(rendered, "authorizationpolicy-signin.yaml"))["spec"].(map[string]any)
	if s := fmt.Sprint(proxyPolicy); !strings.Contains(s, "istio-ingress/sa/") || !strings.Contains(s, "4180") || proxyPolicy["action"] != "ALLOW" ||
		!reflect.DeepEqual(proxyPolicy["selector"], map[string]any{"matchLabels": map[string]any{"app.kubernetes.io/name": "oauth2-proxy", "app.kubernetes.io/part-of": "machines-api"}}) {
		t.Errorf("the proxies' policy = %v", proxyPolicy)
	}

	filter, err := os.ReadFile(filepath.Join(rendered, "envoyfilter-machines-api-waypoint-local-reply.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"local_reply_config", "Request ID: %REQ(X-REQUEST-ID)%", "%LOCAL_REPLY_BODY%", "x-request-id",
		"name: " + rolesWaypoint, "envoy.filters.network.http_connection_manager", "access_log", "request_id=%REQ(X-REQUEST-ID)%"} {
		if !strings.Contains(string(filter), want) {
			t.Errorf("the EnvoyFilter has no %q:\n%s", want, filter)
		}
	}
	for _, never := range []string{":PATH", "%PATH", "COOKIE", "AUTHORIZATION", "%REQ(X-FORWARDED"} {
		if strings.Contains(strings.ToUpper(string(filter)), never) {
			t.Errorf("the EnvoyFilter's log has %q:\n%s", never, filter)
		}
	}
}

// strs is a YAML list of strings, or nil.
func strs(v any) []string {
	l, _ := v.([]any)
	var out []string
	for _, x := range l {
		out = append(out, fmt.Sprint(x))
	}
	return out
}

// checkAppsListener fails unless the route's one parent is the ingress
// Gateway's apps listener, the apps' zone's (MachinesAPI.parentRef), and not
// the shared HTTPS listener.
func checkAppsListener(t *testing.T, what string, spec map[string]any) {
	t.Helper()
	want := []any{map[string]any{
		"group":       "gateway.networking.k8s.io",
		"kind":        "Gateway",
		"namespace":   "istio-ingress",
		"name":        "ingress",
		"sectionName": "apps",
	}}
	if !reflect.DeepEqual(spec["parentRefs"], want) {
		t.Errorf("%s attaches to %v, want the apps listener", what, spec["parentRefs"])
	}
}
