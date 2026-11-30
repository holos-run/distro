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
	rolesWaypoint      = "machines-api-waypoint"
	rolesProxy         = "machines-api-oauth2-proxy"
	rolesService       = "machines-api-apps"
	rolesProxyIdentity = "cluster.local/ns/machines-api/sa/machines-api-oauth2-proxy"
	rolesWaypointID    = "cluster.local/ns/machines-api/sa/machines-api-waypoint"
)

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

// rolesFiles are the files the app plane's wiring renders in machines-api,
// beside the route, which it changes.
var rolesFiles = []string{
	"service-machines-api-apps.yaml",
	"gateway-machines-api-waypoint.yaml",
	"requestauthentication-machines-api-waypoint.yaml",
	"authorizationpolicy-machines-api-waypoint.yaml",
	"authorizationpolicy-machines-api-apps.yaml",
	"authorizationpolicy-machines-api-oauth2-proxy.yaml",
	"envoyfilter-machines-api-waypoint-local-reply.yaml",
	"telemetry-machines-api-waypoint.yaml",
	"client-machines-api-apps.yaml",
	"referencegrant-machines-api-clients.yaml",
	"serviceaccount-machines-api-oauth2-proxy.yaml",
	"deployment-machines-api-oauth2-proxy.yaml",
	"service-machines-api-oauth2-proxy.yaml",
	"externalsecret-machines-api-oauth2-proxy-cookie.yaml",
}

// checkRolesRender renders machines-api for marina in a copy of the module,
// with machinesAPI.appRoles at 0.11.0 when on and at 0.10.0 without it
// otherwise, and checks:
//
//   - the apps' route goes to the sign-in proxy and removes a client's
//     identity headers with it, and to the server's API port without it;
//   - the server's app plane, its env and its container port, and the second
//     Service, with the waypoint, on that port;
//   - the waypoint's RequestAuthentication, the realm for the proxy's client
//     and kubectl, and its AuthorizationPolicy: for each opted-in claim the
//     reads for its three groups and every other method for owners and
//     editors, on its own host, from the proxy alone with a verified token,
//     and /platform/owners nowhere;
//   - ztunnel's policies: the app plane's port from the waypoint alone, the
//     proxy's from the ingress gateway alone;
//   - the refusal's request ID (the EnvoyFilter) and the waypoint's access
//     log;
//   - the public client listing each claim's callback, and the proxy's
//     arguments.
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
	for _, f := range rolesFiles {
		if _, err := os.Stat(filepath.Join(rendered, f)); (err == nil) != on {
			t.Errorf("%s rendered %v, want %v", f, err == nil, on)
		}
	}

	route := readYAMLMap(t, filepath.Join(rendered, "httproute-machines-api-apps.yaml"))
	rule := route["spec"].(map[string]any)["rules"].([]any)[0].(map[string]any)
	backend := rule["backendRefs"].([]any)[0].(map[string]any)
	wantBackend := map[string]any{"name": "machines-api", "port": 8080}
	if on {
		wantBackend = map[string]any{"name": rolesProxy, "port": 4180}
	}
	if !reflect.DeepEqual(backend, wantBackend) {
		t.Errorf("the apps' route goes to %v, want %v", backend, wantBackend)
	}
	removed := fmt.Sprint(rule["filters"])
	if strings.Contains(removed, "X-Forwarded-Email") != on || strings.Contains(removed, "X-Auth-Request-Access-Token") != on {
		t.Errorf("the apps' route filters %s, want the identity headers removed %v", removed, on)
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
		return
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
	if !reflect.DeepEqual(jwt["audiences"], []any{"machines-api-apps", "kubectl"}) || !strings.Contains(fmt.Sprint(jwt["issuer"]), "/realms/") {
		t.Errorf("the RequestAuthentication's rule %v", jwt)
	}

	// Two rules for each opted-in claim on marina.
	policy := readYAMLMap(t, filepath.Join(rendered, "authorizationpolicy-machines-api-waypoint.yaml"))
	spec := policy["spec"].(map[string]any)
	if spec["action"] != "ALLOW" {
		t.Errorf("the waypoint's policy action %v", spec["action"])
	}
	type got struct{ methods, notMethods, groups []string }
	byHost := map[string][]got{}
	for _, r := range spec["rules"].([]any) {
		r := r.(map[string]any)
		src := r["from"].([]any)[0].(map[string]any)["source"].(map[string]any)
		if !reflect.DeepEqual(src["principals"], []any{rolesProxyIdentity}) || len(src["requestPrincipals"].([]any)) != 1 ||
			!strings.HasSuffix(src["requestPrincipals"].([]any)[0].(string), "/*") {
			t.Errorf("a rule's source %v, want the proxy with a verified token", src)
		}
		op := r["to"].([]any)[0].(map[string]any)["operation"].(map[string]any)
		hosts := op["hosts"].([]any)
		if len(hosts) != 1 {
			t.Fatalf("a rule names hosts %v", hosts)
		}
		when := r["when"].([]any)[0].(map[string]any)
		if when["key"] != "request.auth.claims[groups]" {
			t.Errorf("a rule's condition %v", when)
		}
		g := got{methods: strs(op["methods"]), notMethods: strs(op["notMethods"]), groups: strs(when["values"])}
		byHost[hosts[0].(string)] = append(byHost[hosts[0].(string)], g)
		for _, v := range g.groups {
			if v == "/platform/owners" {
				t.Errorf("the waypoint admits /platform/owners on %s", hosts[0])
			}
		}
	}
	for _, app := range []string{"hello-app", "hello-two"} {
		host := app + ".marina.bank.internal"
		role := func(r string) string { return "/projects/" + app + "/roles/" + r }
		want := []got{
			{methods: []string{"GET", "HEAD", "OPTIONS"}, groups: []string{role("editor"), role("owner"), role("viewer")}},
			{notMethods: []string{"GET", "HEAD", "OPTIONS"}, groups: []string{role("editor"), role("owner")}},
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
	proxyPolicy := fmt.Sprint(readYAMLMap(t, filepath.Join(rendered, "authorizationpolicy-machines-api-oauth2-proxy.yaml"))["spec"])
	if !strings.Contains(proxyPolicy, "istio-ingress/sa/") || !strings.Contains(proxyPolicy, "4180") || !strings.Contains(proxyPolicy, "ALLOW") {
		t.Errorf("the proxy's policy = %s", proxyPolicy)
	}

	filter, err := os.ReadFile(filepath.Join(rendered, "envoyfilter-machines-api-waypoint-local-reply.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"local_reply_config", "Request ID: %REQ(X-REQUEST-ID)%", "%LOCAL_REPLY_BODY%", "x-request-id", "name: " + rolesWaypoint, "envoy.filters.network.http_connection_manager"} {
		if !strings.Contains(string(filter), want) {
			t.Errorf("the EnvoyFilter has no %q:\n%s", want, filter)
		}
	}

	client := readYAMLMap(t, filepath.Join(rendered, "client-machines-api-apps.yaml"))
	cs := client["spec"].(map[string]any)
	wantURIs := []any{"https://hello-app.marina.bank.internal/oauth2/callback", "https://hello-two.marina.bank.internal/oauth2/callback"}
	if cs["type"] != "public" || !reflect.DeepEqual(cs["redirectUris"], wantURIs) {
		t.Errorf("the client %v, want public with %v", cs, wantURIs)
	}

	deploy := readYAMLMap(t, filepath.Join(rendered, "deployment-machines-api-oauth2-proxy.yaml"))
	c := deploy["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	args := strs(c["args"])
	for _, want := range []string{
		"--upstream=http://machines-api-apps.machines-api.svc.cluster.local:8082",
		"--client-id=machines-api-apps",
		"--pass-host-header=true",
		"--pass-user-headers=true",
		"--pass-access-token=false",
		"--code-challenge-method=S256",
		"--skip-jwt-bearer-tokens=true",
	} {
		if !slices.Contains(args, want) {
			t.Errorf("the proxy's args %v have no %s", args, want)
		}
	}
	for _, a := range args {
		if strings.HasPrefix(a, "--redirect-url") || strings.HasPrefix(a, "--reverse-proxy") || strings.HasPrefix(a, "--allowed-group") {
			t.Errorf("the proxy has %s", a)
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
