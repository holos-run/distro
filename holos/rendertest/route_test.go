package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// sharedListener is the ingress Gateway's HTTPS listener, which every
// platform service's route attaches to (IngressGateway.parentRef), and
// routesLabel the label of the namespaces whose routes it admits
// (IngressGateway.routes, components/ingress.cue).
const (
	gatewayNamespace = "istio-ingress"
	gatewayName      = "ingress"
	sharedListener   = "https"
	routesLabelKey   = "holos.run/ingress"
	routesLabelValue = "platform"
)

// routeKinds are the Gateway API's route kinds, any of which could name the
// shared listener.
var routeKinds = []string{"HTTPRoute", "GRPCRoute", "TLSRoute", "TCPRoute", "UDPRoute"}

// sharedListenerProblems returns what is wrong with the shared listener in
// the rendered tree under root, deploy/clusters, cluster by cluster:
//
//   - a route of any kind that names the shared listener, or the Gateway with
//     no listener, which the HTTPS listener would take too, from a namespace
//     whose Namespace the render does not label for it, or does not render at
//     all, since the listener would refuse it and its host would stop
//     answering;
//   - a claim's namespace, one the render labels holos.run/project, that
//     carries the label, since its owner's routes could then take a path on
//     any platform host;
//   - an ingress Gateway whose HTTPS listener admits routes from anything but
//     the label.
//
// Each route found is also returned, as <cluster> <namespace> <kind> <name>,
// so a test can show the inventory.
func sharedListenerProblems(t *testing.T, root string) (problems, routes []string) {
	t.Helper()
	clusters, err := filepath.Glob(filepath.Join(root, "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(clusters) == 0 {
		t.Fatalf("no cluster under %s", root)
	}
	for _, dir := range clusters {
		cluster := filepath.Base(dir)
		labels := map[string]map[string]any{} // namespace -> labels
		var gateways int
		type route struct{ namespace, kind, name string }
		var found []route
		for _, o := range decodeAll(t, dir) {
			kind, _ := o["kind"].(string)
			meta, _ := o["metadata"].(map[string]any)
			name, _ := meta["name"].(string)
			namespace, _ := meta["namespace"].(string)
			switch {
			case kind == "Namespace":
				l, _ := meta["labels"].(map[string]any)
				if l == nil {
					l = map[string]any{}
				}
				labels[name] = l
			case kind == "Gateway" && name == gatewayName && namespace == gatewayNamespace:
				gateways++
				problems = append(problems, gatewayProblems(cluster, o)...)
			case slices.Contains(routeKinds, kind):
				spec, _ := o["spec"].(map[string]any)
				refs, _ := spec["parentRefs"].([]any)
				for _, r := range refs {
					ref, _ := r.(map[string]any)
					refKind, _ := ref["kind"].(string)
					refNamespace, _ := ref["namespace"].(string)
					refName, _ := ref["name"].(string)
					section, _ := ref["sectionName"].(string)
					if refKind == "" {
						refKind = "Gateway"
					}
					if refNamespace == "" {
						refNamespace = namespace
					}
					if refKind == "Gateway" && refNamespace == gatewayNamespace && refName == gatewayName &&
						(section == "" || section == sharedListener) {
						found = append(found, route{namespace, kind, name})
					}
				}
			}
		}
		if gateways != 1 {
			problems = append(problems, fmt.Sprintf("%s: %d ingress Gateways %s/%s, want 1", cluster, gateways, gatewayNamespace, gatewayName))
		}
		for _, r := range found {
			routes = append(routes, fmt.Sprintf("%s %s %s %s", cluster, r.namespace, r.kind, r.name))
			l, rendered := labels[r.namespace]
			switch {
			case !rendered:
				problems = append(problems, fmt.Sprintf("%s: %s %s/%s is on the shared listener, and the render has no Namespace %s to label %s=%s",
					cluster, r.kind, r.namespace, r.name, r.namespace, routesLabelKey, routesLabelValue))
			case l[routesLabelKey] != routesLabelValue:
				problems = append(problems, fmt.Sprintf("%s: %s %s/%s is on the shared listener, and its Namespace is not labelled %s=%s, so the listener refuses it",
					cluster, r.kind, r.namespace, r.name, routesLabelKey, routesLabelValue))
			}
		}
		for ns, l := range labels {
			if _, claim := l["holos.run/project"]; claim && l[routesLabelKey] != nil {
				problems = append(problems, fmt.Sprintf("%s: the claim's namespace %s is labelled %s, so its routes could take the shared listener", cluster, ns, routesLabelKey))
			}
		}
	}
	sort.Strings(problems)
	sort.Strings(routes)
	return problems, routes
}

// gatewayProblems checks that the ingress Gateway's HTTPS listener admits
// routes only from the namespaces labelled for it.
func gatewayProblems(cluster string, gateway map[string]any) []string {
	spec, _ := gateway["spec"].(map[string]any)
	listeners, _ := spec["listeners"].([]any)
	for _, l := range listeners {
		listener, _ := l.(map[string]any)
		if listener["name"] != sharedListener {
			continue
		}
		allowed, _ := listener["allowedRoutes"].(map[string]any)
		namespaces, _ := allowed["namespaces"].(map[string]any)
		selector, _ := namespaces["selector"].(map[string]any)
		match, _ := selector["matchLabels"].(map[string]any)
		if namespaces["from"] != "Selector" || len(match) != 1 || match[routesLabelKey] != routesLabelValue || selector["matchExpressions"] != nil {
			return []string{fmt.Sprintf("%s: the ingress Gateway's %s listener admits %v, want the namespaces labelled %s=%s alone",
				cluster, sharedListener, namespaces, routesLabelKey, routesLabelValue)}
		}
		return nil
	}
	return []string{fmt.Sprintf("%s: the ingress Gateway has no %s listener", cluster, sharedListener)}
}

// TestSharedListenerNamespaces checks the committed tree: every route the
// platform renders on the ingress Gateway's shared listener is in a namespace
// the render labels for it, no claim's namespace carries the label, and the
// listener admits nothing else. A platform route in an unlabelled namespace
// would stop answering on the cluster at the next sync.
func TestSharedListenerNamespaces(t *testing.T) {
	problems, routes := sharedListenerProblems(t, filepath.Join("..", "deploy", "clusters"))
	for _, p := range problems {
		t.Error(p)
	}
	if len(routes) == 0 {
		t.Fatal("no route on the shared listener in the committed tree")
	}
	t.Logf("routes on the shared listener:\n%s", strings.Join(routes, "\n"))
}

// TestSharedListenerProblemsFindsAnUnlabelledRoute checks the check: a route
// on the shared listener in a namespace without the label, one in a namespace
// the render does not have, one that names the Gateway with no listener, a
// labelled claim's namespace and a listener open to every namespace are each
// reported, and a labelled route and a route on a claim's zone are not.
func TestSharedListenerProblemsFindsAnUnlabelledRoute(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "example", "components", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ns := func(name, labels string) string {
		return "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: " + name + "\n  labels: {" + labels + "}\n"
	}
	route := func(namespace, name, parent string) string {
		return "apiVersion: gateway.networking.k8s.io/v1\nkind: HTTPRoute\nmetadata:\n  name: " + name + "\n  namespace: " + namespace +
			"\nspec:\n  parentRefs: [" + parent + "]\n"
	}
	shared := "{name: ingress, namespace: istio-ingress, sectionName: https}"
	docs := []string{
		"apiVersion: gateway.networking.k8s.io/v1\nkind: Gateway\nmetadata: {name: ingress, namespace: istio-ingress}\n" +
			"spec:\n  listeners: [{name: https, allowedRoutes: {namespaces: {from: All}}}]\n",
		ns("platform", "holos.run/ingress: platform"),
		ns("bare", ""),
		ns("claim", "holos.run/project: claim, holos.run/ingress: platform"),
		route("platform", "ok", shared),
		route("bare", "unlabelled", shared),
		route("bare", "no-section", "{name: ingress, namespace: istio-ingress}"),
		route("missing", "no-namespace", shared),
		route("claim", "zone", "{kind: ListenerSet, name: ingress-project-claim, namespace: istio-ingress, sectionName: claim}"),
	}
	if err := os.WriteFile(filepath.Join(dir, "all.yaml"), []byte(strings.Join(docs, "---\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	problems, routes := sharedListenerProblems(t, root)
	got := strings.Join(problems, "\n")
	for _, want := range []string{
		"HTTPRoute bare/unlabelled is on the shared listener, and its Namespace is not labelled",
		"HTTPRoute bare/no-section is on the shared listener, and its Namespace is not labelled",
		"HTTPRoute missing/no-namespace is on the shared listener, and the render has no Namespace missing",
		"the claim's namespace claim is labelled holos.run/ingress",
		"the ingress Gateway's https listener admits map[from:All]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("problems %q lack %q", got, want)
		}
	}
	for _, unwanted := range []string{"platform/ok", "claim/zone"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("problems name %s: %q", unwanted, got)
		}
	}
	if want := 4; len(routes) != want {
		t.Errorf("found the routes %v, want %d", routes, want)
	}
}

// routeClaims are the committed tree's claims with a route, by cluster: the
// sample on tidepool and hello-two on marina, each with its hostname, its
// Service and port, and its owner's group.
var routeClaims = []struct {
	cluster, claim, host, service string
	port                          int
}{
	{"tidepool", "sample", "web.sample.tidepool.localhost", "sample", 80},
	{"marina", "hello-two", "web.hello-two.marina.bank.internal", "web", 80},
}

// TestClaimRouteRender checks the committed tree's claims with a route
// (routeClaims): the route is on the claim's own zone, to the sign-in proxy;
// the proxy admits the claim's three groups alone, sends the claim's Service
// the person's identity and no token, and logs in through the claim's public
// client, whose one redirect URI is the route's; ztunnel admits the gateway
// alone to the proxy, and the proxy's ServiceAccount alone to the pods the
// claim's Service selects; and the claim's ReferenceGrant lets its Client
// reach the realm. Every claim on every cluster has its zone, a ListenerSet
// with its own certificate.
func TestClaimRouteRender(t *testing.T) {
	for _, rc := range routeClaims {
		t.Run(rc.cluster+"/"+rc.claim, func(t *testing.T) {
			dir := filepath.Join("..", "deploy", "clusters", rc.cluster, "components", "project-"+rc.claim)
			objects := map[string]map[string]any{}
			for _, o := range decodeAll(t, dir) {
				meta, _ := o["metadata"].(map[string]any)
				objects[fmt.Sprint(o["kind"], "/", meta["name"])] = o
			}
			get := func(key string) map[string]any {
				o, ok := objects[key]
				if !ok {
					t.Fatalf("%s renders no %s", dir, key)
				}
				spec, _ := o["spec"].(map[string]any)
				return spec
			}

			route := get("HTTPRoute/signin")
			parent := route["parentRefs"].([]any)[0].(map[string]any)
			if parent["kind"] != "ListenerSet" || parent["name"] != "ingress-project-"+rc.claim || parent["sectionName"] != rc.claim {
				t.Errorf("the route's parent is %v, want the claim's zone", parent)
			}
			if h := route["hostnames"].([]any); len(h) != 1 || h[0] != rc.host {
				t.Errorf("the route's hostnames are %v, want [%s]", h, rc.host)
			}
			backend := route["rules"].([]any)[0].(map[string]any)["backendRefs"].([]any)[0].(map[string]any)
			if backend["name"] != "signin" || backend["port"] != 4180 {
				t.Errorf("the route's backend is %v, want signin:4180", backend)
			}

			// The sign-out reaches the proxy only same-origin or typed; any
			// other request for it is redirected to /, and the rest of the
			// paths go to the proxy, each proxy rule removing a client's
			// identity headers. Istio ranks the header match above the
			// same exact path without one, and both above the catch-all.
			rules := route["rules"].([]any)
			if len(rules) != 3 {
				t.Fatalf("the route has %d rules, want 3: the sign-out same-origin, the sign-out redirected, the rest", len(rules))
			}
			signOut := "map[type:Exact value:/oauth2/sign_out]"
			for i, want := range []struct {
				matches  string
				redirect bool
			}{
				{matches: "[map[headers:[map[name:Sec-Fetch-Site type:RegularExpression value:^(same-origin|none)$]] path:" + signOut + "]]"},
				{matches: "[map[path:" + signOut + "]]", redirect: true},
				{matches: "<nil>"},
			} {
				rule := rules[i].(map[string]any)
				if got := fmt.Sprint(rule["matches"]); got != want.matches {
					t.Errorf("rule %d matches %s, want %s", i, got, want.matches)
				}
				filters := fmt.Sprint(rule["filters"])
				switch {
				case want.redirect:
					if rule["backendRefs"] != nil || filters != "[map[requestRedirect:map[path:map[replaceFullPath:/ type:ReplaceFullPath] statusCode:302] type:RequestRedirect]]" {
						t.Errorf("rule %d is %v, want a redirect to / and no backend", i, rule)
					}
				default:
					b := fmt.Sprint(rule["backendRefs"])
					if b != "[map[name:signin port:4180]]" || !strings.Contains(filters, "RequestHeaderModifier") || !strings.Contains(filters, "X-Forwarded-User") {
						t.Errorf("rule %d is %v, want the proxy, with the identity headers removed", i, rule)
					}
				}
			}

			template := get("Deployment/signin")["template"].(map[string]any)["spec"].(map[string]any)
			if template["serviceAccountName"] != "signin" {
				t.Errorf("the proxy runs as %v, want signin", template["serviceAccountName"])
			}
			var args []string
			for _, a := range template["containers"].([]any)[0].(map[string]any)["args"].([]any) {
				args = append(args, a.(string))
			}
			for _, want := range []string{
				"--client-id=project-" + rc.claim,
				"--allowed-group=/projects/" + rc.claim + "/roles/owner",
				"--allowed-group=/projects/" + rc.claim + "/roles/editor",
				"--allowed-group=/projects/" + rc.claim + "/roles/viewer",
				"--redirect-url=https://" + rc.host + "/oauth2/callback",
				fmt.Sprintf("--upstream=http://%s.%s.svc.cluster.local:%d", rc.service, rc.claim, rc.port),
				"--pass-user-headers=true",
				"--pass-authorization-header=false",
				"--pass-access-token=false",
				"--pass-basic-auth=false",
				"--code-challenge-method=S256",
				"--client-secret-file=/dev/null",
				"--cookie-name=__Host-signin",
				"--cookie-secure=true",
				"--backend-logout-url=https://keycloak." + strings.SplitN(rc.host, ".", 3)[2] + "/realms/default/protocol/openid-connect/logout?id_token_hint={id_token}",
				"--whitelist-domain=" + rc.host,
			} {
				if !slices.Contains(args, want) {
					t.Errorf("the proxy's arguments %v lack %s", args, want)
				}
			}
			var groups int
			for _, a := range args {
				if strings.HasPrefix(a, "--allowed-group=") {
					groups++
				}
			}
			if groups != 3 {
				t.Errorf("the proxy admits %d groups, want the claim's 3", groups)
			}

			client := get("Client/project-" + rc.claim)
			if client["type"] != "public" || fmt.Sprint(client["redirectUris"]) != "[https://"+rc.host+"/oauth2/callback]" {
				t.Errorf("the client is %v, want a public one whose one redirect URI is the route's", client)
			}

			proxy := get("AuthorizationPolicy/signin")
			if fmt.Sprint(proxy["action"]) != "ALLOW" || !strings.Contains(fmt.Sprint(proxy["rules"]), "cluster.local/ns/istio-ingress/sa/ingress-gateway") {
				t.Errorf("the proxy's policy is %v, want an ALLOW of the gateway alone", proxy)
			}
			upstream := get("AuthorizationPolicy/signin-upstream")
			wantFrom := "[map[from:[map[source:map[notPrincipals:[cluster.local/ns/" + rc.claim + "/sa/signin]]]]]]"
			if upstream["action"] != "DENY" || fmt.Sprint(upstream["rules"]) != wantFrom {
				t.Errorf("the workload's policy is %v, want a DENY of everyone but the proxy's ServiceAccount", upstream)
			}
			selector := upstream["selector"].(map[string]any)["matchLabels"]
			var service map[string]any
			for _, o := range decodeAll(t, filepath.Join("..", "deploy", "clusters", rc.cluster, "projects", rc.claim)) {
				meta, _ := o["metadata"].(map[string]any)
				if o["kind"] == "Service" && meta["name"] == rc.service {
					service = o["spec"].(map[string]any)
				}
			}
			if service == nil {
				t.Fatalf("the claim's directory has no Service %s", rc.service)
			}
			if fmt.Sprint(selector) != fmt.Sprint(service["selector"]) {
				t.Errorf("the workload's policy selects %v, want the Service's selector %v", selector, service["selector"])
			}

			grant := get("ReferenceGrant/project-" + rc.claim)
			if !strings.Contains(fmt.Sprint(grant["from"]), "kind:Client") {
				t.Errorf("the claim's ReferenceGrant %v does not let its Client reach the realm", grant["from"])
			}
		})
	}

	// Every claim has its zone.
	paths, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "project-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range paths {
		claim := strings.TrimPrefix(filepath.Base(dir), "project-")
		for _, f := range []string{"listenerset-ingress-project-" + claim + ".yaml", "certificate-ingress-project-" + claim + ".yaml"} {
			if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
				t.Errorf("%s: %v", dir, err)
			}
		}
	}
}

// routeClaim is the claim TestClaimRoute adds, on tidepool, to a copy of the
// module, never to the tree, with a route of route, which is CUE.
const routeClaim = "route-test"

func routeClaimData(route string) string {
	return `package projects

projects: "` + routeClaim + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "tidepool"
	owners: "route-owner@example.org": _
	` + route + `
}
`
}

// TestClaimRoute checks a claim's route (ClaimRoute, components/project.cue):
// one to a Service of the claim's own manifests on one of its ports renders,
// with the workload's policy selecting the Service's pods, which are not
// refused for falling under it; and the render of the claim's component
// refuses a route whose host is a product's name, whose Service is not among
// the claim's manifests, selects no pods by label or selects the proxy's own,
// or whose port is not the Service's, and a claim workload that runs as the
// proxy's ServiceAccount or carries its labels. cue vet refuses a host that is
// not a DNS label.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does, for the
// same reasons.
func TestClaimRoute(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	const route = `route: {host: "web", service: "web", port: 80}`
	service := strings.ReplaceAll(manifestsService, "manifests-test", routeClaim)
	proxyLabelled := strings.ReplaceAll(strings.ReplaceAll(manifestsProxy, "instance: planboard", "instance: signin"), "name: proxy", "name: impostor")
	for _, tc := range []struct {
		name    string
		route   string
		files   map[string]string
		want    string // in the render's output, or "" where it passes
		vetOnly bool   // cue vet refuses it
	}{
		{
			name:  "renders",
			route: route,
			files: map[string]string{"deployment.yaml": manifestsDeployment, "service.yaml": service},
		},
		{
			name:  "product's host",
			route: `route: {host: "planboard", service: "web", port: 80}`,
			files: map[string]string{"service.yaml": service},
			want:  "its host planboard is the product planboard's",
		},
		{
			name:  "no such service",
			route: `route: {host: "web", service: "nothere", port: 80}`,
			files: map[string]string{"service.yaml": service},
			want:  "its Service nothere is not among the claim's own manifests",
		},
		{
			name:  "no selector",
			route: route,
			files: map[string]string{"service.yaml": doc("v1", "Service", "web", "spec: {ports: [{port: 80}]}\n")},
			want:  "its Service web selects no pods by label",
		},
		{
			name:  "wrong port",
			route: `route: {host: "web", service: "web", port: 8080}`,
			files: map[string]string{"service.yaml": service},
			want:  "its port 8080 is not a port of its Service web",
		},
		{
			name:  "selects the proxy",
			route: route,
			files: map[string]string{"service.yaml": doc("v1", "Service", "web", "spec: {selector: {app.kubernetes.io/name: oauth2-proxy}, ports: [{port: 80}]}\n")},
			want:  "its Service web selects the sign-in proxy's own pods",
		},
		{
			name:  "runs as the proxy",
			route: route,
			files: map[string]string{
				"service.yaml":    service,
				"deployment.yaml": strings.Replace(manifestsDeployment, "    spec:\n      containers:", "    spec:\n      serviceAccountName: signin\n      containers:", 1),
			},
			want: "deployment.yaml: Deployment web runs as the ServiceAccount signin, which is project-" + routeClaim + "'s",
		},
		{
			name:  "carries the proxy's labels",
			route: route,
			files: map[string]string{"service.yaml": service, "impostor.yaml": proxyLabelled},
			want:  "impostor.yaml: Deployment impostor's pods carry the labels",
		},
		{
			name:    "host not a label",
			route:   `route: {host: "a.b", service: "web", port: 80}`,
			files:   map[string]string{"service.yaml": service},
			want:    "route.host: invalid value",
			vetOnly: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				filepath.Join("projects", routeClaim+".cue"): routeClaimData(tc.route),
				testPeopleFile: testPerson("route-owner@example.org"),
			}
			for name, data := range tc.files {
				files[filepath.Join("projects", routeClaim, name)] = data
			}
			dir := module(t, files)

			out, err := run(dir, "cue", "vet", ".")
			switch {
			case tc.vetOnly && err == nil:
				t.Fatalf("cue vet passed, want it refused with %q", tc.want)
			case tc.vetOnly && !strings.Contains(out, tc.want):
				t.Fatalf("cue vet failed without %q:\n%s", tc.want, out)
			case tc.vetOnly:
				return
			case err != nil:
				t.Fatalf("cue vet: %v:\n%s", err, out)
			}

			out, err = run(dir, "holos", "render", "component", "./components/project",
				"-t", "project="+routeClaim, "-t", "clusterName=tidepool", "--write-to", "out")
			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("render: %v:\n%s", err, out)
			case tc.want != "" && err == nil:
				t.Fatalf("render passed, want it refused with %q", tc.want)
			case tc.want != "" && !strings.Contains(out, tc.want):
				t.Fatalf("render failed without %q:\n%s", tc.want, out)
			case tc.want != "":
				return
			}
			// holos render component names the component no-name, so the
			// platform artifact is the one directory under components.
			components, err := filepath.Glob(filepath.Join(dir, "out", "clusters", "tidepool", "components", "*"))
			if err != nil || len(components) != 1 {
				t.Fatalf("the render wrote the components %v (%v), want one", components, err)
			}
			rendered := components[0]
			var policy map[string]any
			for _, o := range decodeAll(t, rendered) {
				meta, _ := o["metadata"].(map[string]any)
				if o["kind"] == "AuthorizationPolicy" && meta["name"] == "signin-upstream" {
					policy = o["spec"].(map[string]any)
				}
			}
			if policy == nil {
				t.Fatalf("%s has no AuthorizationPolicy signin-upstream", rendered)
			}
			if got := fmt.Sprint(policy["selector"]); got != "map[matchLabels:map[app:web]]" {
				t.Errorf("the workload's policy selects %s, want the Service's app: web", got)
			}
		})
	}
}
