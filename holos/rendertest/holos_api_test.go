package rendertest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// siteRenderVar names a site's render, the --out of go run ./cmd/render
// --site-dir, for the tests of a site's own component (siteOnly,
// registry.cue), such as holos-api, which the committed render does not hold.
const siteRenderVar = "RENDERTEST_SITE_RENDER"

// holosAPITrees is the directory of the cluster trees the holos-api tests
// read: clusters/ of the site's render RENDERTEST_SITE_RENDER names. holos-api
// is the garage site's own component (registry.cue), so the committed render
// holds none of it, and without a site's render the tests skip. Render one as
// docs/sites.md says, with the garage's site directory:
//
//	go run ./cmd/render --site-dir <site directory> --out <render directory>
//	RENDERTEST_SITE_RENDER=<render directory> go test -run 'TestHolosAPI|TestClaude' ./holos/rendertest
func holosAPITrees(t *testing.T) string {
	t.Helper()
	dir := os.Getenv(siteRenderVar)
	if dir == "" {
		t.Skipf("holos-api is a site's own component, which the committed render does not hold: set %s to a site's render (go run ./cmd/render --site-dir <dir> --out <dir>)", siteRenderVar)
	}
	trees := filepath.Join(dir, "clusters")
	if fi, err := os.Stat(trees); err != nil || !fi.IsDir() {
		t.Fatalf("%s=%s holds no clusters/: not a site's render", siteRenderVar, dir)
	}
	return trees
}

// TestSiteOnlyNotCommitted checks that the committed render holds no file of
// a site's own component (siteOnly, registry.cue), holos-api: neither its
// directory nor its Application, on any cluster, so the public tree carries
// none of it and the site's render adds both (cmd/promote, A site's own
// components).
func TestSiteOnlyNotCommitted(t *testing.T) {
	for _, pattern := range []string{
		filepath.Join("..", "deploy", "clusters", "*", "components", "holos-api"),
		filepath.Join("..", "deploy", "clusters", "*", "components", "argocd-apps", "application-holos-api.yaml"),
	} {
		found, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range found {
			t.Errorf("%s is in the committed render, but holos-api is the site's own component", f)
		}
	}
	if _, err := os.Stat(filepath.Join("..", "components", "holos-api")); err == nil {
		t.Error("holos/components/holos-api is in the module, but holos-api is the site's own component, whose directory the site adds")
	}
}

// TestHolosAPIRoles checks the Holos API's ClusterRoles, holos-api-viewer,
// -editor and -admin (HolosAPI.roles, components/holos-api.cue), on every
// cluster that renders holos-api: each grants verbs on the API's virtual
// subresources alone, <resource>/api in api.holos.run, which no object has,
// so binding one to a claim's viewer or editor group (components/project)
// gives the group nothing in Kubernetes, which TestClaimMachinesAPIRender
// takes as given. Each lets a member read the capabilities for their project,
// and none reads a Capability itself, which holds the list of the projects it is
// limited to. A cluster that renders no holos-api has nothing to check.
//
// Where the server writes a request's records as the caller
// (--kubernetes-backend-url, PlatformAuthenticator.holosAPI), the editor and
// the admin also hold create, update and delete on the records themselves,
// since the API server then checks the caller's own rights: an editor's
// layers, stacks, buckets, postgresinstances and valkeyinstances, and an
// admin's organizations too, and nothing else. The API's writers' policy
// refuses those writes to a person without the user extra the API's Backend
// alone stamps, so they still give the group nothing with kubectl.
// The server's own ClusterRoles from holos-api's config/rbac, holos-api and
// holos-api-project-secrets, are bound to its ServiceAccount alone and are
// not checked here.
func TestHolosAPIRoles(t *testing.T) {
	roles := map[string]bool{"holos-api-viewer": true, "holos-api-editor": true, "holos-api-admin": true}
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*", "components", "holos-api"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		objs := readRenderedObjects(t, dir)
		deploy, err := os.ReadFile(filepath.Join(dir, "deployment-holos-api.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		asCaller := strings.Contains(string(deploy), "--kubernetes-backend-url=")
		records := map[string][]string{
			"holos-api-editor": {"layers", "stacks", "buckets", "postgresinstances", "valkeyinstances"},
			"holos-api-admin":  {"layers", "stacks", "buckets", "postgresinstances", "valkeyinstances", "organizations"},
		}
		// Where the server serves static sites, an editor publishes them.
		sites := strings.Contains(string(deploy), "--serve-sites")
		if sites {
			for name := range records {
				records[name] = append(records[name], "staticsites")
			}
		}
		found := map[string]bool{}
		for _, o := range objs {
			if o.Kind != "ClusterRole" || !roles[o.Metadata.Name] {
				continue
			}
			found[o.Metadata.Name] = true
			var direct []string
			reads := false
			var capabilities []string
			for _, r := range o.Rules {
				if slices.Contains(r.Resources, "staticsites/api") && slices.Contains(r.Verbs, "get") {
					reads = true
				}
				if slices.Contains(r.Resources, "capabilities/api") {
					capabilities = append(capabilities, r.Verbs...)
				}
				if slices.Contains(r.Resources, "capabilities") || slices.Contains(r.Resources, "*") {
					t.Errorf("%s: ClusterRole %s grants %v on %v, which lets a member read the projects a capability is limited to", cluster, o.Metadata.Name, r.Verbs, r.Resources)
				}
				if len(r.APIGroups) != 1 || r.APIGroups[0] != "api.holos.run" {
					t.Errorf("%s: ClusterRole %s grants on API groups %v, want api.holos.run alone", cluster, o.Metadata.Name, r.APIGroups)
				}
				for _, res := range r.Resources {
					if strings.HasSuffix(res, "/api") {
						continue
					}
					if !asCaller {
						t.Errorf("%s: ClusterRole %s grants on %s, which is no virtual subresource <resource>/api", cluster, o.Metadata.Name, res)
						continue
					}
					if !slices.Equal(r.Verbs, []string{"create", "update", "delete"}) {
						t.Errorf("%s: ClusterRole %s grants %v on %s, want create, update and delete alone", cluster, o.Metadata.Name, r.Verbs, res)
					}
					direct = append(direct, res)
				}
			}
			if slices.Sort(capabilities); !slices.Equal(capabilities, []string{"get", "list"}) {
				t.Errorf("%s: ClusterRole %s grants %v on capabilities/api, want get and list", cluster, o.Metadata.Name, capabilities)
			}
			if reads != sites {
				t.Errorf("%s: ClusterRole %s gets staticsites/api: %v, and the server serves static sites: %v", cluster, o.Metadata.Name, reads, sites)
			}
			if asCaller {
				want := slices.Clone(records[o.Metadata.Name])
				slices.Sort(want)
				slices.Sort(direct)
				if !slices.Equal(direct, want) {
					t.Errorf("%s: ClusterRole %s grants the records %v, want %v", cluster, o.Metadata.Name, direct, want)
				}
			}
		}
		for name := range roles {
			if !found[name] {
				t.Errorf("%s: holos-api renders no ClusterRole %s", cluster, name)
			}
		}
	}
}

// TestHolosAPIActorPlane checks holos-api's actor plane and credential
// provider (HolosAPI.actors, components/holos-api.cue) on every cluster
// whose server takes --actor-listen: the egress gateway names the server as
// the credential provider of its URIs, at its Service and with its serving
// name; each --credential the server takes is a copy rendered in its
// namespace; and each bucket endpoint's route is on the provider zone's
// listener alone, for one s3-<claim> host, to the plane's Service. A cluster
// whose server takes no --actor-listen renders none of it, and its gateway
// names no such provider.
func TestHolosAPIActorPlane(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	args := func(o map[string]any, container string) []string {
		var out []string
		for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
			if str(obj(c)["name"]) == container {
				for _, a := range list(obj(c)["args"]) {
					out = append(out, str(a))
				}
			}
		}
		return out
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(api); err != nil {
			continue
		}
		objects := decodeAll(t, api)
		var serverArgs []string
		kinds := map[string]map[string]map[string]any{}
		for _, o := range objects {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			if kinds[kind] == nil {
				kinds[kind] = map[string]map[string]any{}
			}
			kinds[kind][name] = o
			if kind == "Deployment" && name == "holos-api" {
				serverArgs = args(o, "holos-api")
			}
		}
		on := slices.Contains(serverArgs, "--actor-listen=:8081")

		var gatewayArgs []string
		for _, o := range decodeAll(t, filepath.Join(dir, "components", "substrate")) {
			if str(o["kind"]) == "Deployment" && str(obj(o["metadata"])["name"]) == "atenet-egress" {
				gatewayArgs = args(o, "ext-proc")
			}
		}
		named := slices.Contains(gatewayArgs, "--credential-provider-name=holos-api")
		if on != named {
			t.Errorf("%s: the server's actor plane is %v but the egress gateway names holos-api as a provider: %v", cluster, on, named)
		}
		if !on {
			for _, kind := range []string{"HTTPRoute", "ExternalSecret"} {
				for name := range kinds[kind] {
					if strings.HasPrefix(name, "s3-") || strings.HasPrefix(name, "credential-") {
						t.Errorf("%s: %s %s renders without the actor plane", cluster, kind, name)
					}
				}
			}
			continue
		}
		// The gateway pairs each provider's name, address and server name
		// by their order.
		var names, addrs, servers []string
		for _, a := range gatewayArgs {
			if v, ok := strings.CutPrefix(a, "--credential-provider-name="); ok {
				names = append(names, v)
			}
			if v, ok := strings.CutPrefix(a, "--credential-provider-address="); ok {
				addrs = append(addrs, v)
			}
			if v, ok := strings.CutPrefix(a, "--credential-provider-server-name="); ok {
				servers = append(servers, v)
			}
		}
		i := slices.Index(names, "holos-api")
		if len(addrs) != len(names) || len(servers) != len(names) || i < 0 ||
			addrs[i] != "holos-api-credentials.holos-api.svc:8443" || servers[i] != "holos-api-credentials.holos-api.svc" {
			t.Errorf("%s: the egress gateway's providers %v at %v as %v do not pair holos-api with its Service", cluster, names, addrs, servers)
		}
		if kinds["Service"]["holos-api-credentials"] == nil || kinds["Service"]["holos-api-actors"] == nil {
			t.Errorf("%s: no Service of the credential provider or of the actor plane", cluster)
		}
		// No policy depends on the shared egress gateway's mesh identity
		// (components/holos-api.cue, HolosAPI.actors).
		if kinds["AuthorizationPolicy"]["holos-api-actors"] != nil {
			t.Errorf("%s: an AuthorizationPolicy holos-api-actors renders", cluster)
		}
		for _, a := range serverArgs {
			v, ok := strings.CutPrefix(a, "--credential=")
			if !ok {
				continue
			}
			if !strings.Contains(v, ",projects=") {
				t.Errorf("%s: the credential %s names no projects", cluster, v)
			}
			for _, kv := range strings.Split(v, ",") {
				if secret, ok := strings.CutPrefix(kv, "secret="); ok && kinds["ExternalSecret"][secret] == nil {
					t.Errorf("%s: the credential %s has no copy %s", cluster, v, secret)
				}
			}
		}
		routes := 0
		for name, o := range kinds["HTTPRoute"] {
			if !strings.HasPrefix(name, "s3-") {
				continue
			}
			routes++
			spec := obj(o["spec"])
			hosts := list(spec["hostnames"])
			parents := list(spec["parentRefs"])
			rules := list(spec["rules"])
			if len(hosts) != 1 || !strings.HasPrefix(str(hosts[0]), name+".stacks.") {
				t.Errorf("%s: HTTPRoute %s names hosts %v, want %s.stacks.<domain> alone", cluster, name, hosts, name)
			}
			if len(parents) != 1 || str(obj(parents[0])["sectionName"]) != "stacks" {
				t.Errorf("%s: HTTPRoute %s attaches to %v, want the stacks listener alone", cluster, name, parents)
			}
			if len(rules) != 1 || str(obj(list(obj(rules[0])["backendRefs"])[0])["name"]) != "holos-api-actors" {
				t.Errorf("%s: HTTPRoute %s sends to %v, want holos-api-actors", cluster, name, rules)
			}
		}
		if routes == 0 {
			t.Errorf("%s: the actor plane is on but no bucket endpoint is routed", cluster)
		}
		t.Logf("%s: the actor plane, %d bucket endpoints", cluster, routes)
	}
}

// TestHolosAPILayers checks holos-api's layers (HolosAPI.layers,
// components/holos-api.cue) on every cluster whose server takes
// --serve-layers: the server takes the actor plane too, which a layer's
// in-project name and egress go through; every image of the platform's
// layer kinds, Kinds in holos-api's namespace, is pinned by digest and under
// a --layer-image-registry prefix, as the server checks a layer's images
// (but a stack kind's container that takes the stack's image, which names
// none);
// every credential a kind names is a --credential of the server; and the
// worker pods' logs are granted by a RoleBinding in Substrate's workers'
// namespace alone, never a ClusterRoleBinding. A cluster whose server takes
// no --serve-layers renders no Kind and no such grant.
func TestHolosAPILayers(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(api); err != nil {
			continue
		}
		var serverArgs []string
		var kinds []map[string]any
		var bindings []map[string]any
		for _, o := range decodeAll(t, api) {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			switch {
			case kind == "Deployment" && name == "holos-api":
				for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
					if str(obj(c)["name"]) == "holos-api" {
						for _, a := range list(obj(c)["args"]) {
							serverArgs = append(serverArgs, str(a))
						}
					}
				}
			case kind == "Kind":
				kinds = append(kinds, o)
			case (kind == "RoleBinding" || kind == "ClusterRoleBinding") && str(obj(o["roleRef"])["name"]) == "holos-api-worker-logs":
				bindings = append(bindings, o)
			}
		}
		on := slices.Contains(serverArgs, "--serve-layers")
		if !on {
			if len(kinds) > 0 || len(bindings) > 0 {
				t.Errorf("%s: %d Kinds and %d worker log grants render without --serve-layers", cluster, len(kinds), len(bindings))
			}
			continue
		}
		if !slices.Contains(serverArgs, "--actor-listen=:8081") {
			t.Errorf("%s: the server serves layers without the actor plane", cluster)
		}
		var registries []string
		credentials := map[string]bool{}
		for _, a := range serverArgs {
			if v, ok := strings.CutPrefix(a, "--layer-image-registry="); ok {
				registries = append(registries, strings.Split(v, ",")...)
			}
			if v, ok := strings.CutPrefix(a, "--credential="); ok {
				for _, kv := range strings.Split(v, ",") {
					if n, ok := strings.CutPrefix(kv, "name="); ok {
						credentials[n] = true
					}
				}
			}
		}
		if len(registries) == 0 {
			t.Errorf("%s: the server serves layers with no --layer-image-registry", cluster)
		}
		// Every actor the server makes runs on a gVisor pool, the
		// platform's or holos-api's own (Substrate.holosAPIPool): on a
		// microVM pool a durable directory is a virtio-fs share, which
		// breaks the lock files of an onyx-data layer's OpenSearch. holos-api's
		// own pool must render, labeled as the selector names it, with the
		// gvisor class alone.
		switch {
		case slices.Contains(serverArgs, "--worker-selector=kagent.dev/worker-pool-name=gvisor"):
		case slices.Contains(serverArgs, "--worker-selector=holos.run/worker-pool=gvisor-holos-api"):
			pools := 0
			for _, o := range decodeAll(t, filepath.Join(dir, "components", "substrate")) {
				md := obj(o["metadata"])
				if str(o["kind"]) != "WorkerPool" || str(obj(md["labels"])["holos.run/worker-pool"]) != "gvisor-holos-api" {
					continue
				}
				pools++
				classes := list(obj(o["spec"])["sandboxClasses"])
				if len(classes) != 1 || str(obj(classes[0])["name"]) != "gvisor" {
					t.Errorf("%s: holos-api's pool %s has sandbox classes %v, not gvisor alone", cluster, str(md["name"]), classes)
				}
			}
			if pools != 1 {
				t.Errorf("%s: the server selects holos.run/worker-pool=gvisor-holos-api, and %d WorkerPools carry the label, not 1", cluster, pools)
			}
		default:
			t.Errorf("%s: the server serves layers without --worker-selector naming a gVisor pool, so Substrate may put an actor on any pool", cluster)
		}
		if len(kinds) == 0 {
			t.Errorf("%s: the server serves layers but no platform Kind renders", cluster)
		}
		for _, k := range kinds {
			name := str(obj(k["metadata"])["name"])
			if ns := str(obj(k["metadata"])["namespace"]); ns != "holos-api" {
				t.Errorf("%s: Kind %s is in namespace %q, want holos-api", cluster, name, ns)
			}
			spec := obj(k["spec"])
			for _, c := range list(spec["containers"]) {
				image := str(obj(c)["image"])
				// A stack kind's container that takes the stack's image
				// names none of its own.
				if take, _ := obj(c)["takesStackImage"].(bool); take && image == "" && str(spec["type"]) == "Stack" {
					continue
				}
				if !strings.Contains(image, "@sha256:") {
					t.Errorf("%s: Kind %s runs %s, which is not pinned by digest", cluster, name, image)
				}
				if !slices.ContainsFunc(registries, func(r string) bool { return strings.HasPrefix(image, r) }) {
					t.Errorf("%s: Kind %s runs %s, under none of the server's registries %v", cluster, name, image, registries)
				}
			}
			for _, c := range list(spec["credentials"]) {
				if n := str(obj(c)["name"]); !credentials[n] {
					t.Errorf("%s: Kind %s names the credential %s, which the server does not give", cluster, name, n)
				}
			}
		}
		if len(bindings) != 1 {
			t.Errorf("%s: %d grants of holos-api-worker-logs, want one RoleBinding", cluster, len(bindings))
		}
		for _, b := range bindings {
			if str(b["kind"]) != "RoleBinding" || str(obj(b["metadata"])["namespace"]) != "ate-workers" {
				t.Errorf("%s: holos-api-worker-logs is bound by a %s in %q, want a RoleBinding in ate-workers", cluster, str(b["kind"]), str(obj(b["metadata"])["namespace"]))
			}
		}
		t.Logf("%s: layers, %d platform Kinds, registries %v", cluster, len(kinds), registries)
	}
}

// TestHolosAPIStacks checks holos-api's stacks (HolosAPI.stacks,
// components/holos-api.cue) on every cluster that renders holos-api: a
// server that takes --serve-stacks takes --serve-layers too, and a
// --stack-domain of the stacks zone; one HTTPRoute, holos-api-stacks, takes
// the zone's wildcard, *.<stack domain>, on the zone's listener, stacks, to
// the actor plane's Service; and a stack Kind renders only where the server
// serves stacks. A server without --serve-stacks renders no such route and
// no stack Kind.
func TestHolosAPIStacks(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(api); err != nil {
			continue
		}
		var serverArgs []string
		var stackKinds []string
		var route map[string]any
		for _, o := range decodeAll(t, api) {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			switch {
			case kind == "Deployment" && name == "holos-api":
				for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
					if str(obj(c)["name"]) == "holos-api" {
						for _, a := range list(obj(c)["args"]) {
							serverArgs = append(serverArgs, str(a))
						}
					}
				}
			case kind == "Kind" && str(obj(o["spec"])["type"]) == "Stack":
				stackKinds = append(stackKinds, name)
			case kind == "HTTPRoute" && name == "holos-api-stacks":
				route = o
			}
		}
		if !slices.Contains(serverArgs, "--serve-stacks") {
			if route != nil || len(stackKinds) > 0 {
				t.Errorf("%s: the stacks route or %d stack Kinds render without --serve-stacks", cluster, len(stackKinds))
			}
			continue
		}
		if !slices.Contains(serverArgs, "--serve-layers") {
			t.Errorf("%s: the server serves stacks without --serve-layers", cluster)
		}
		var domain string
		for _, a := range serverArgs {
			if v, ok := strings.CutPrefix(a, "--stack-domain="); ok {
				domain = v
			}
		}
		if !strings.HasPrefix(domain, "stacks.") {
			t.Errorf("%s: --stack-domain is %q, want the stacks zone", cluster, domain)
		}
		if len(stackKinds) == 0 {
			t.Errorf("%s: the server serves stacks but no stack Kind renders", cluster)
		}
		if route == nil {
			t.Errorf("%s: the server serves stacks but no route holos-api-stacks renders", cluster)
			continue
		}
		spec := obj(route["spec"])
		if h := list(spec["hostnames"]); len(h) != 1 || str(h[0]) != "*."+domain {
			t.Errorf("%s: holos-api-stacks names %v, want [*.%s]", cluster, h, domain)
		}
		parents := list(spec["parentRefs"])
		if len(parents) != 1 || str(obj(parents[0])["sectionName"]) != "stacks" {
			t.Errorf("%s: holos-api-stacks attaches to %v, want the stacks listener alone", cluster, parents)
		}
		rules := list(spec["rules"])
		if len(rules) != 1 {
			t.Fatalf("%s: holos-api-stacks has %d rules, want one", cluster, len(rules))
		}
		refs := list(obj(rules[0])["backendRefs"])
		if len(refs) != 1 || str(obj(refs[0])["name"]) != "holos-api-actors" {
			t.Errorf("%s: holos-api-stacks sends to %v, want holos-api-actors", cluster, refs)
		}
		t.Logf("%s: stacks at *.%s, kinds %v", cluster, domain, stackKinds)
	}
}

// TestHolosAPIGate checks the stacks' request path (HolosAPI.gate,
// components/holos-api.cue) on every cluster that renders holos-api: a
// server that takes --gate-client-id serves stacks; its client,
// holos-api-gate, is confidential, takes the authorization code flow alone,
// carries its own ID as its tokens' audience with full scope off, and has
// one redirect URI, the sign-in host's callback, one label with no dash
// under the stack domain, which the stacks' wildcard route covers; the
// client's secret goes to a Secret the pod mounts read-only and optional,
// at the file --gate-client-secret-file names. A server without
// --gate-client-id renders no gate client and takes no gate flag.
func TestHolosAPIGate(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(api); err != nil {
			continue
		}
		var args []string
		var mounts, volumes []any
		var client map[string]any
		keysGenerated := false
		for _, o := range decodeAll(t, api) {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			switch {
			case kind == "ExternalSecret" && name == "holos-api-gate-session-keys":
				keysGenerated = true
			case kind == "Deployment" && name == "holos-api":
				pod := obj(obj(obj(o["spec"])["template"])["spec"])
				volumes = list(pod["volumes"])
				for _, c := range list(pod["containers"]) {
					if str(obj(c)["name"]) == "holos-api" {
						for _, a := range list(obj(c)["args"]) {
							args = append(args, str(a))
						}
						mounts = list(obj(c)["volumeMounts"])
					}
				}
			case kind == "Client" && name == "holos-api-gate":
				client = o
			}
		}
		flag := func(name string) string {
			for _, a := range args {
				if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
					return v
				}
			}
			return ""
		}
		id := flag("gate-client-id")
		if id == "" {
			for _, a := range args {
				if strings.HasPrefix(a, "--gate-") || strings.HasPrefix(a, "--idle-timeout") || strings.HasPrefix(a, "--wake-timeout") {
					t.Errorf("%s: the server takes %s without --gate-client-id", cluster, a)
				}
			}
			if client != nil {
				t.Errorf("%s: the gate's client renders without --gate-client-id", cluster)
			}
			continue
		}
		if !slices.Contains(args, "--serve-stacks") || flag("stack-domain") == "" || flag("actor-listen") == "" {
			t.Errorf("%s: the gate is on without --serve-stacks, --stack-domain and --actor-listen", cluster)
		}
		if client == nil {
			t.Errorf("%s: the server takes --gate-client-id=%s but no Client holos-api-gate renders", cluster, id)
			continue
		}
		spec := obj(client["spec"])
		label := flag("gate-signin-label")
		callback := "https://" + label + "." + flag("stack-domain") + "/oauth2/callback"
		if label == "" || strings.ContainsAny(label, "-.") {
			t.Errorf("%s: the sign-in label %q is not one label with no dash", cluster, label)
		}
		if str(spec["clientId"]) != id || str(spec["type"]) != "confidential" || spec["standardFlow"] != true ||
			spec["deviceAuthorizationGrant"] == true || spec["ownAudience"] != true || spec["fullScopeAllowed"] != false {
			t.Errorf("%s: the gate's client is %v", cluster, spec)
		}
		callbacks := []string{callback}
		if d := flag("site-domain"); d != "" {
			callbacks = append(callbacks, "https://"+flag("gate-site-signin-label")+"."+d+"/oauth2/callback")
		}
		var redirects []string
		for _, r := range list(spec["redirectUris"]) {
			redirects = append(redirects, str(r))
		}
		if !slices.Equal(redirects, callbacks) {
			t.Errorf("%s: the gate's redirect URIs are %v, want %v", cluster, redirects, callbacks)
		}
		if len(list(spec["audiences"])) != 0 {
			t.Errorf("%s: the gate's client adds audiences %v: its tokens must carry its own alone", cluster, spec["audiences"])
		}
		secret := obj(spec["secretRef"])
		file := flag("gate-client-secret-file")
		var vol map[string]any
		for _, v := range volumes {
			if s := obj(obj(v)["secret"]); str(s["secretName"]) == str(secret["name"]) {
				vol = obj(v)
			}
		}
		if vol == nil {
			t.Errorf("%s: no volume of the gate's Secret %s", cluster, str(secret["name"]))
			continue
		}
		if obj(vol["secret"])["optional"] != true {
			t.Errorf("%s: the gate's Secret volume is not optional, so the pod waits for holos-controller", cluster)
		}
		found := false
		for _, m := range mounts {
			m := obj(m)
			if str(m["name"]) == str(vol["name"]) && m["readOnly"] == true && file == str(m["mountPath"])+"/"+str(secret["key"]) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: --gate-client-secret-file=%s is not the key %s of the mounted Secret", cluster, file, str(secret["key"]))
		}
		// The session keys are a Secret of their own, generated here and
		// mounted at --gate-session-keys-dir, never the client's secret.
		keysDir := flag("gate-session-keys-dir")
		keysMounted := false
		for _, v := range volumes {
			if s := obj(obj(v)["secret"]); str(s["secretName"]) == "holos-api-gate-session-keys" {
				for _, m := range mounts {
					if str(obj(m)["name"]) == str(obj(v)["name"]) && str(obj(m)["mountPath"]) == keysDir && keysDir != "" {
						keysMounted = true
					}
				}
			}
		}
		if !keysGenerated || !keysMounted {
			t.Errorf("%s: the session keys are generated %v and mounted at --gate-session-keys-dir=%q %v", cluster, keysGenerated, keysDir, keysMounted)
		}
		t.Logf("%s: gate client %s, callback %s", cluster, id, callback)
	}
}

// TestHolosAPIShim checks that Substrate's shim reaches none of holos-api's
// actors (HolosAPI.shim, components/holos-api.cue) on every cluster whose
// holos-api serves stacks and that renders the shim's Gateway ate: a DENY
// on the Gateway of the hosts stack-*, layer-* and site-*, and, in every
// claim whose Atespace names holos-api as an editor, an ALLOW rule whose
// operations name all three as notHosts. Without the gate, a person with a
// token the claim's rule admits could reach a stack's app port with any
// X-Auth-Request-Email, a layer that holds the owner's credentials, or a
// static site's page past its isolation.
func TestHolosAPIShim(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	want := []string{"stack-*", "layer-*", "site-*"}
	strs := func(v any) []string {
		var out []string
		for _, x := range list(v) {
			out = append(out, str(x))
		}
		return out
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		api := filepath.Join(dir, "components", "holos-api")
		if _, err := os.Stat(filepath.Join(dir, "components", "substrate-shim")); err != nil {
			continue
		}
		if _, err := os.Stat(api); err != nil {
			continue
		}
		stacks := false
		var deny map[string]any
		for _, o := range decodeAll(t, api) {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			if kind == "Deployment" && name == "holos-api" {
				for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
					stacks = stacks || slices.Contains(strs(obj(c)["args"]), "--serve-stacks")
				}
			}
			if kind == "AuthorizationPolicy" && name == "holos-api-actors-deny" {
				deny = o
			}
		}
		if !stacks {
			continue
		}
		if deny == nil {
			t.Errorf("%s: holos-api serves stacks but no DENY holos-api-actors-deny renders on the shim", cluster)
		} else {
			spec := obj(deny["spec"])
			refs := list(spec["targetRefs"])
			rules := list(spec["rules"])
			if str(obj(deny["metadata"])["namespace"]) != "substrate-shim" || str(spec["action"]) != "DENY" ||
				len(refs) != 1 || str(obj(refs[0])["kind"]) != "Gateway" || str(obj(refs[0])["name"]) != "ate" || len(rules) != 1 {
				t.Errorf("%s: holos-api-actors-deny is %v", cluster, spec)
			} else if to := list(obj(rules[0])["to"]); len(to) != 1 || !slices.Equal(strs(obj(obj(to[0])["operation"])["hosts"]), want) ||
				obj(rules[0])["from"] != nil || obj(rules[0])["when"] != nil {
				t.Errorf("%s: holos-api-actors-deny's rule is %v, want hosts %v alone", cluster, rules[0], want)
			}
		}
		claims, err := filepath.Glob(filepath.Join(dir, "components", "project-*"))
		if err != nil {
			t.Fatal(err)
		}
		opted := 0
		for _, c := range claims {
			name := strings.TrimPrefix(filepath.Base(c), "project-")
			in := false
			want := want
			var allow map[string]any
			for _, o := range decodeAll(t, c) {
				if str(o["kind"]) == "Atespace" && slices.Contains(strs(obj(o["spec"])["editors"]), "user:system:serviceaccount:holos-api:holos-api") {
					in = true
				}
				// A claim that may make workloads leaves their actors out too
				// (TestHolosAPIWorkloads).
				if str(o["kind"]) == "Atespace" && slices.Contains(strs(obj(o["spec"])["editors"]), workloadsPrincipal) {
					want = append(slices.Clone(want), "workload-*")
				}
				if str(o["kind"]) == "AuthorizationPolicy" && str(obj(o["metadata"])["name"]) == "project-"+name &&
					str(obj(o["metadata"])["namespace"]) == "substrate-shim" {
					allow = o
				}
			}
			if !in || allow == nil {
				continue
			}
			opted++
			for _, r := range list(obj(allow["spec"])["rules"]) {
				for _, to := range list(obj(r)["to"]) {
					if got := strs(obj(obj(to)["operation"])["notHosts"]); !slices.Equal(got, want) {
						t.Errorf("%s: project-%s admits holos-api's actors on the shim: notHosts %v, want %v", cluster, name, got, want)
					}
				}
			}
		}
		t.Logf("%s: the shim denies %v; %d claims whose atespace holos-api edits exclude them", cluster, want, opted)
	}
}
