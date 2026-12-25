package rendertest

import (
	"fmt"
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
//	RENDERTEST_SITE_RENDER=<render directory> go test -run TestHolosAPI ./holos/rendertest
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
// gives the group nothing in Kubernetes. Each lets a member read the capabilities for their project,
// and none reads a Capability itself, which holds the list of the projects it is
// limited to. A cluster that renders no holos-api has nothing to check.
//
// Where the server writes a request's records as the caller
// (--kubernetes-backend-url, PlatformAuthenticator.holosAPI), the editor and
// the admin also hold create, update and delete on the records themselves,
// since the API server then checks the caller's own rights: an editor's
// static sites, and an admin's organizations too, and nothing else. The API's writers' policy
// refuses those writes to a person without the user extra the API's Backend
// alone stamps, so they still give the group nothing with kubectl.
// The server's own ClusterRole from holos-api's config/rbac, holos-api, is bound
// to its ServiceAccount alone and is not checked here.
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
			"holos-api-editor": nil,
			"holos-api-admin":  {"organizations"},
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

// TestHolosAPIActors checks how holos-api makes the actors of the static sites on
// every cluster whose server serves them (HolosAPI.substrate and router,
// components/holos-api.cue): it selects a gVisor pool, the platform's or its own
// (Substrate.holosAPIPool), so that none of its actors lands on a microVM pool,
// and its own pool renders once, labelled as the selector names it, with the
// gvisor class alone. It is no credential provider of Substrate's egress gateway:
// a site has no egress. A server that serves no site takes no flag of Substrate's.
func TestHolosAPIActors(t *testing.T) {
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	args := func(objects []map[string]any, deployment, container string) []string {
		var out []string
		for _, o := range objects {
			if str(o["kind"]) != "Deployment" || str(obj(o["metadata"])["name"]) != deployment {
				continue
			}
			for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
				if str(obj(c)["name"]) == container {
					for _, a := range list(obj(c)["args"]) {
						out = append(out, str(a))
					}
				}
			}
		}
		return out
	}
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*", "components", "holos-api"))
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		server := args(decodeAll(t, dir), "holos-api", "holos-api")
		if !slices.Contains(server, "--serve-sites") {
			for _, a := range server {
				if strings.HasPrefix(a, "--substrate-") || strings.HasPrefix(a, "--router-") || strings.HasPrefix(a, "--worker-selector") {
					t.Errorf("%s: the server takes %s and serves no static site", cluster, a)
				}
			}
			continue
		}
		substrate := decodeAll(t, filepath.Join(filepath.Dir(dir), "substrate"))
		if slices.Contains(args(substrate, "atenet-egress", "ext-proc"), "--credential-provider-name=holos-api") {
			t.Errorf("%s: the egress gateway names holos-api as a credential provider, and it is none", cluster)
		}
		switch {
		case slices.Contains(server, "--worker-selector=kagent.dev/worker-pool-name=gvisor"):
		case slices.Contains(server, "--worker-selector=holos.run/worker-pool=gvisor-holos-api"):
			pools := 0
			for _, o := range substrate {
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
			t.Errorf("%s: the server serves static sites without --worker-selector naming a gVisor pool, so Substrate may put an actor on any pool", cluster)
		}
	}
}

// TestHolosAPIGate checks the static sites' request path (HolosAPI.gate,
// components/holos-api.cue) on every cluster that renders holos-api: a
// server that takes --gate-client-id serves static sites and listens for them on
// a port that the Service holos-api-actors sends to; its client,
// holos-api-gate, is confidential, takes the authorization code flow alone,
// carries its own ID as its tokens' audience with full scope off, and has
// one redirect URI, the callback on the zone's sign-in host, whose label has no
// dash; the client's secret goes to a Secret the pod mounts read-only and
// optional, at the file --gate-client-secret-file names. A server without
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
		var client, service map[string]any
		var ports []any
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
						ports = list(obj(c)["ports"])
					}
				}
			case kind == "Client" && name == "holos-api-gate":
				client = o
			case kind == "Service" && name == "holos-api-actors":
				service = o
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
		if !slices.Contains(args, "--serve-sites") || flag("site-domain") == "" || flag("gate-listen") == "" {
			t.Errorf("%s: the gate is on without --serve-sites, --site-domain and --gate-listen", cluster)
		}
		listens := slices.ContainsFunc(ports, func(p any) bool {
			return str(obj(p)["name"]) == "gate" && ":"+fmt.Sprint(obj(p)["containerPort"]) == flag("gate-listen")
		})
		sends := false
		if service != nil {
			for _, p := range list(obj(service["spec"])["ports"]) {
				sends = sends || fmt.Sprint(obj(p)["port"]) == "80" && str(obj(p)["targetPort"]) == "gate"
			}
		}
		if !listens || !sends {
			t.Errorf("%s: the port gate is --gate-listen %v, and the Service holos-api-actors sends port 80 to it %v, want both", cluster, listens, sends)
		}
		if client == nil {
			t.Errorf("%s: the server takes --gate-client-id=%s but no Client holos-api-gate renders", cluster, id)
			continue
		}
		spec := obj(client["spec"])
		label := flag("gate-site-signin-label")
		callback := "https://" + label + "." + flag("site-domain") + "/oauth2/callback"
		if label == "" || strings.ContainsAny(label, "-.") {
			t.Errorf("%s: the sign-in label %q is not one label with no dash", cluster, label)
		}
		if str(spec["clientId"]) != id || str(spec["type"]) != "confidential" || spec["standardFlow"] != true ||
			spec["deviceAuthorizationGrant"] == true || spec["ownAudience"] != true || spec["fullScopeAllowed"] != false {
			t.Errorf("%s: the gate's client is %v", cluster, spec)
		}
		var redirects []string
		for _, r := range list(spec["redirectUris"]) {
			redirects = append(redirects, str(r))
		}
		if !slices.Equal(redirects, []string{callback}) {
			t.Errorf("%s: the gate's redirect URIs are %v, want %s alone", cluster, redirects, callback)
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
// holos-api serves static sites and that renders the shim's Gateway ate: a DENY
// on the Gateway of the hosts site-*, and, in every claim whose Atespace names
// holos-api as an editor, an ALLOW rule whose operations name them as notHosts.
// Without the gate, a person with a token the claim's rule admits could reach a
// site's page past its isolation.
func TestHolosAPIShim(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(holosAPITrees(t), "*"))
	if err != nil {
		t.Fatal(err)
	}
	str := func(v any) string { s, _ := v.(string); return s }
	list := func(v any) []any { l, _ := v.([]any); return l }
	obj := func(v any) map[string]any { m, _ := v.(map[string]any); return m }
	want := []string{"site-*"}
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
		sites := false
		var deny map[string]any
		for _, o := range decodeAll(t, api) {
			kind, name := str(o["kind"]), str(obj(o["metadata"])["name"])
			if kind == "Deployment" && name == "holos-api" {
				for _, c := range list(obj(obj(obj(o["spec"])["template"])["spec"])["containers"]) {
					sites = sites || slices.Contains(strs(obj(c)["args"]), "--serve-sites")
				}
			}
			if kind == "AuthorizationPolicy" && name == "holos-api-actors-deny" {
				deny = o
			}
		}
		if !sites {
			continue
		}
		if deny == nil {
			t.Errorf("%s: holos-api serves static sites but no DENY holos-api-actors-deny renders on the shim", cluster)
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
					want = append(slices.Clone(want), "workload-*", "capability-*")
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
