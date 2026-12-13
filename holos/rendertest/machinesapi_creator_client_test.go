package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The creator client (MachinesAPI.creatorClient, the Preview_Environments
// item the-previews-worker-creator).
const (
	creatorClient        = "previews-worker"
	creatorClaim         = "previews"
	creatorProject       = "previews-team"
	creatorUsername      = "service-account-previews-worker"
	creatorLabel         = "machines.holos.run/creator-client"
	creatorIssuer        = "https://keycloak.shipyard.bank.internal/realms/default"
	creatorCAConfigMap   = "machines-api-creator-client-ca"
	creatorCAFile        = "/etc/creator-client-ca/ca.crt"
	creatorOwnerChildID  = "groupMembershipAppRolesOwner"
	creatorIncludeWhen   = "${schema.spec.creator.username != '" + creatorUsername + "'}"
	creatorClaimSelector = `clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"`
)

// TestCreatorClientCommitted checks the committed render: machines-api
// takes the creator client where the cluster's pins set it and nowhere
// else; no Client previews-worker is rendered until the workflows' claim
// previews exists; and the project of the client's people, previews-team,
// is on marina alone, with ownerAccess view.
func TestCreatorClientCommitted(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster render: %v", err)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(dir)
		for _, sub := range []string{"components", "projects"} {
			entries, _ := os.ReadDir(filepath.Join(dir, sub))
			for _, e := range entries {
				for _, o := range decodeAll(t, filepath.Join(dir, sub, e.Name())) {
					if o["kind"] == "Client" && meta(o)["name"] == creatorClient && !exists(filepath.Join("..", "projects", creatorClaim+".cue")) {
						t.Errorf("%s: %s/%s renders Client %s, and there is no claim %s", cluster, sub, e.Name(), creatorClient, creatorClaim)
					}
				}
			}
		}
		if ma := filepath.Join(dir, "components", "machines-api"); exists(ma) {
			pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
			if err != nil {
				t.Fatal(err)
			}
			pinned := creatorClientPinned(string(pins))
			if env := serverEnv(t, decodeAll(t, ma)); (env["MACHINES_API_CREATOR_CLIENT"] != "") != pinned {
				t.Errorf("%s: machines-api takes the creator client %v, want %v as its pins say", cluster, env["MACHINES_API_CREATOR_CLIENT"] != "", pinned)
			}
		}
		_, has := os.Stat(filepath.Join(dir, "components", "project-"+creatorProject))
		// The project lands on the demo clusters, where people join the
		// client's layers.
		if want := cluster == "marina" || cluster == "treasury"; (has == nil) != want {
			t.Errorf("%s: project %s rendered %v, want %v", cluster, creatorProject, has == nil, want)
		}
	}
	p := findKind(t, decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "projects", creatorProject)), "ConfigMap", "project")
	if dig(p, "data", "ownerAccess") != "view" {
		t.Errorf("project %s's ownerAccess = %v, want view", creatorProject, dig(p, "data", "ownerAccess"))
	}
	owners := findKind(t, decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", "project-"+creatorProject)), "RoleBinding", creatorProject+"-owners")
	if dig(owners, "roleRef", "name") != "view" {
		t.Errorf("project %s's owners are bound to %v, want view", creatorProject, dig(owners, "roleRef", "name"))
	}
}

// creatorClientPinned reports whether a cluster's pins set
// machinesAPI.creatorClient.
func creatorClientPinned(pins string) bool {
	return strings.Contains(pins, "creatorClient: true")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// creatorClientModule is a copy of the module in which marina pins
// machines-api version with the creator client, the claim previews lands on
// shipyard with Temporal and claim (its ownerAccess line), and kinds, if not
// empty, is a file of the root package.
func creatorClientModule(t *testing.T, version, claim, kinds string) string {
	t.Helper()
	name := filepath.Join("pins", "marina.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	pins := reMachinesAPIVersion.ReplaceAllString(string(data), `${1}"`+version+`"`)
	const roles = "\t\tappRoles:      true\n"
	if !strings.Contains(pins, roles) {
		t.Fatalf("%s sets no appRoles", name)
	}
	pins = strings.Replace(pins, roles, roles+"\t\tcreatorClient: true\n", 1)
	// The serving members and set secrets of 0.35.0 (setApps) go with a
	// release before it, and the persistence layer's kinds with them.
	if v := reMachinesAPIVersion.FindStringSubmatch(pins); v != nil && v[2] == "0" && v[3] < "35" && len(v[3]) == 2 {
		pins = regexp.MustCompile(`\n\t\tsetApps: true\n`).ReplaceAllString(pins, "\n")
	}
	// The workers of 0.36.0 (memberWorkers) go with a release before it.
	if v := reMachinesAPIVersion.FindStringSubmatch(pins); v != nil && v[2] == "0" && v[3] < "36" && len(v[3]) == 2 {
		pins = regexp.MustCompile(`\n\t\tmemberWorkers: true\n`).ReplaceAllString(pins, "\n")
	}
	// The owner set secrets of 0.42.0 (ownerSetSecrets) go with a release
	// before it.
	if v := reMachinesAPIVersion.FindStringSubmatch(pins); v != nil && v[2] == "0" && v[3] < "42" && len(v[3]) == 2 {
		pins = regexp.MustCompile(`\n\t\townerSetSecrets: +true\n`).ReplaceAllString(pins, "\n")
	}
	// The release's CRDs, which the component reads by version: the one
	// vendored release's, under version's name.
	crds := vendoredCRDs(t)
	if kinds == "" {
		kinds = "package holos\n"
	}
	return module(t, map[string]string{
		name: pins,
		filepath.Join("components", "machines-api", "vendor", version, "machines-api-crds-v"+version+".yaml"): crds,
		// The claim previews itself, which this test writes in its place.
		filepath.Join("projects", creatorClaim+".cue"): "package projects\n",
		filepath.Join("projects", "previews-claim-test.cue"): `package projects

projects: "` + creatorClaim + `": {
	` + creatorClaimSelector + `
	owners: "jeff@bank.internal": _
	temporal: true
	` + claim + `
}
`,
		filepath.Join("components", "app-kinds-creator-test.cue"): kinds,
	})
}

// TestMachinesAPICreatorClientEnabled renders, with RENDERTEST_TOOLS=1, the
// creator client's enabled path in a copy of the module: machines-api on
// marina takes the client of shipyard's realm with shipyard's root mounted;
// the Client previews-worker is in claim previews on shipyard and in no
// project on marina; the Claim's owner membership is left out for the
// client's records; the AppKind carries its creators; and cue vet refuses
// the claim with ownerAccess other than view, the pin before 0.34.0, and a
// kind with creators and no records.max, each with its sentence. It then
// loads the enabled app-record policy into a real API server, with an API
// server's binaries, and checks the client's records are admitted only of
// a kind that names the client, from its realm, by its service account
// user, with its label.
func TestMachinesAPICreatorClientEnabled(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the creator client's enabled path", toolsVar)
	}
	requireTools(t)
	// marina's pinned release, whose layer kinds name the client among
	// their creators (PersistenceLayer).
	pins, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`machinesAPI: \{\n\t\tversion: +"([^"]+)"`).FindStringSubmatch(string(pins))
	if m == nil {
		t.Fatal("marina pins no machines-api version")
	}
	dir := creatorClientModule(t, m[1], `ownerAccess: "view"`, "")
	out := "rendered"
	render := func(cluster, path, component string, tags ...string) {
		t.Helper()
		args := append([]string{"holos", "render", "component", path, "-t", "clusterName=" + cluster, "-t", "holos_component_name=" + component}, tags...)
		args = append(args, "--write-to", out)
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, got)
		}
	}
	if got, err := run(dir, "cue", "vet", "./..."); err != nil {
		t.Fatalf("cue vet: %v:\n%s", err, got)
	}
	render("marina", "./components/machines-api", "machines-api")
	render("marina", "./components/project", "project-"+creatorProject, "-t", "project="+creatorProject)
	render("shipyard", "./components/project", "project-"+creatorClaim, "-t", "project="+creatorClaim)
	definition := renderAppDefinition(t, dir)

	// The server's flags, the root and its mount.
	ma := decodeAll(t, filepath.Join(dir, out, "clusters", "marina", "components", "machines-api"))
	env := serverEnv(t, ma)
	for k, want := range map[string]string{
		"MACHINES_API_CREATOR_CLIENT":                creatorClient,
		"MACHINES_API_CREATOR_CLIENT_ISSUER":         creatorIssuer,
		"MACHINES_API_CREATOR_CLIENT_ISSUER_CA_FILE": creatorCAFile,
		"MACHINES_API_CREATOR_CLIENT_AUDIENCE":       "machines-api",
		"MACHINES_API_CREATOR_CLIENT_PROJECT":        creatorProject,
		"MACHINES_API_CREATOR_CLIENT_TITLE":          "the layer workflow",
		"MACHINES_API_OIDC_AUTHORIZED_PARTY":         "machines-api",
	} {
		if env[k] != want {
			t.Errorf("%s = %q, want %q", k, env[k], want)
		}
	}
	root, err := os.ReadFile(filepath.Join("..", "cluster-roots.cue"))
	if err != nil {
		t.Fatal(err)
	}
	cm := findKind(t, ma, "ConfigMap", creatorCAConfigMap)
	pem, _ := dig(cm, "data", "ca.crt").(string)
	if !strings.HasPrefix(pem, "-----BEGIN CERTIFICATE-----\n") || !strings.Contains(strings.ReplaceAll(string(root), "\t", ""), pem) || meta(cm)["namespace"] != "machines-api" {
		t.Errorf("ConfigMap %s holds %q, want shipyard's root from cluster-roots.cue", creatorCAConfigMap, pem)
	}
	dep := findKind(t, ma, "Deployment", "machines-api")
	b, _ := json.Marshal(dig(dep, "spec", "template", "spec"))
	for _, want := range []string{
		`{"mountPath":"/etc/creator-client-ca","name":"creator-client-ca","readOnly":true}`,
		`{"configMap":{"name":"` + creatorCAConfigMap + `"},"name":"creator-client-ca"}`,
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("the Deployment has no %s", want)
		}
	}
	k := findKind(t, ma, "AppKind", "onyx-data")
	if kb, _ := json.Marshal(dig(k, "spec", "creators")); string(kb) != `["`+creatorClient+`"]` {
		t.Errorf("AppKind onyx-data creators = %s", kb)
	}

	// The sets policy admits a member's sign-in rule for the creator
	// client's project's groups beside the root's own, and no other
	// project's; with the client off, as committed, it refuses them.
	creatorSetsRows(t, "enabled", findKind(t, ma, "ValidatingAdmissionPolicy", setsPolicy), true)
	marinaPins, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	creatorSetsRows(t, "committed", findKind(t, decodeAll(t, filepath.Join("..", "deploy", "clusters", "marina", "components", "machines-api")), "ValidatingAdmissionPolicy", setsPolicy), creatorClientPinned(string(marinaPins)))

	// The Client, in the workflows' claim on shipyard alone.
	shipyard := decodeAll(t, filepath.Join(dir, out, "clusters", "shipyard", "components", "project-"+creatorClaim))
	c := findKind(t, shipyard, "Client", creatorClient)
	cb, _ := json.Marshal(c["spec"])
	for _, want := range []string{`"type":"confidential"`, `"serviceAccounts":true`, `"standardFlow":false`, `"fullScopeAllowed":false`, `"audiences":["machines-api"]`, `"secretRef":{"key":"client-secret","name":"previews-worker-oidc"}`, `"accessTokenLifespan":"15m"`} {
		if !strings.Contains(string(cb), want) {
			t.Errorf("Client %s's spec %s has no %s", creatorClient, cb, want)
		}
	}
	if meta(c)["namespace"] != creatorClaim {
		t.Errorf("Client %s is in %v, want %s", creatorClient, meta(c)["namespace"], creatorClaim)
	}
	for _, o := range decodeAll(t, filepath.Join(dir, out, "clusters", "marina", "components", "project-"+creatorProject)) {
		if o["kind"] == "Client" && meta(o)["name"] == creatorClient {
			t.Errorf("project %s on marina renders Client %s", creatorProject, creatorClient)
		}
	}

	// The Claim's owner membership is left out for the client's records.
	claimDef := findKind(t, definition, "ResourceGraphDefinition", "claim")
	resources, _ := dig(claimDef, "spec", "resources").([]any)
	found := false
	for _, r := range resources {
		id := dig(r, "id")
		inc, has := dig(r, "includeWhen").([]any)
		switch {
		case id == creatorOwnerChildID:
			found = true
			if len(inc) != 1 || inc[0] != creatorIncludeWhen {
				t.Errorf("%s includeWhen = %v, want [%s]", id, inc, creatorIncludeWhen)
			}
		case has:
			t.Errorf("Claim child %v has includeWhen %v", id, inc)
		}
	}
	if !found {
		t.Errorf("the Claim's definition has no child %s", creatorOwnerChildID)
	}

	// cue vet refuses the claim with another ownerAccess, the pin before
	// 0.34.0, and a kind with creators and no cap, each with its sentence.
	for _, c := range []struct {
		name, version, claim, kinds, says string
	}{
		{"the claim's ownerAccess", "0.34.0", `ownerAccess: "edit"`, "", "so its ownerAccess must be view, not edit"},
		{"the pin before 0.34.0", "0.33.0", `ownerAccess: "view"`, "", "before 0.34.0, which takes a named client as a creator"},
		{"a kind with no cap", "0.34.0", `ownerAccess: "view"`, `package holos

AppKinds: layer: {
	provider:    "machinesAPI"
	description: "A test root kind the client creates."
	definition:  "layer"
	record: {apiVersion: "machines.holos.run/v1alpha1", kind: "Layer", plural: "layers"}
	creators: ["` + creatorClient + `"]
	labels: {
		"capability.holos.run/creator-clients": "true"
		if MachinesAPI.requestPath {"capability.holos.run/sleep-wake": "true"}
	}
	providers: machinesAPI: {
		machines: Cluster.providers.machinesAPI.apps.machines
		quota: {
			requestsCPU:    Cluster.claimQuota.default["requests.cpu"]
			requestsMemory: Cluster.claimQuota.default["requests.memory"]
			limitsMemory:   Cluster.claimQuota.default["limits.memory"]
		}
	}
}
`, "has creators and no records.max"},
	} {
		bad := creatorClientModule(t, c.version, c.claim, c.kinds)
		got, err := run(bad, "cue", "vet", "./...")
		if c.name == "a kind with no cap" {
			got, err = run(bad, "cue", "eval", "-t", "clusterName=marina", "-e", "AppKindsOK", "./components")
		}
		if err == nil || !strings.Contains(got, c.says) {
			t.Errorf("%s: %v, %q; want refused saying %q", c.name, err, tail(got, 400), c.says)
		}
	}

	creatorClientAdmission(t, definition)
}

// creatorClientAdmission loads the enabled app-record policy of definition
// into a real API server and sends it the client's records.
func creatorClientAdmission(t *testing.T, definition []map[string]any) {
	t.Helper()
	assets := envtestAssets()
	if assets == "" {
		t.Log("no etcd and kube-apiserver: the app-record policy's rows are not run")
		return
	}
	policy := findKind(t, definition, "ValidatingAdmissionPolicy", "app-record")
	b, _ := json.Marshal(policy)
	for _, want := range []string{creatorIssuer, creatorUsername, creatorLabel, `\"layerapps\"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("app-record holds no %s", want)
		}
	}
	s := startAPIServer(t, assets)
	s.create(appCRD)
	s.create(kindCRD("LayerApp", "layerapps"))
	waitFor(t, "the CRDs to be served", func() bool {
		for _, p := range []string{"/apis/machines.holos.run/v1alpha1/apps", "/apis/machines.holos.run/v1alpha1/layerapps"} {
			if code, _ := s.call("GET", p, nil, nil, false); code != 200 {
				return false
			}
		}
		return true
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "kro"}})
	for _, o := range definition {
		if n := meta(o)["name"]; (o["kind"] == "ValidatingAdmissionPolicy" || o["kind"] == "ValidatingAdmissionPolicyBinding") && n == "app-record" ||
			o["kind"] == "ConfigMap" && n == "app-admission" {
			s.create(o)
		}
	}
	record := func(kind, name, issuer, username string, label bool) map[string]any {
		md := map[string]any{"name": name}
		if label {
			md["labels"] = map[string]any{creatorLabel: creatorClient}
		}
		return map[string]any{
			"apiVersion": "machines.holos.run/v1alpha1", "kind": kind, "metadata": md,
			"spec": map[string]any{
				"org": "marina",
				"creator": map[string]any{
					"issuer": issuer, "subject": "0f0f0f0f-0000-4000-8000-000000000001",
					"username": username, "email": username + "@clients.invalid",
				},
			},
		}
	}
	waitFor(t, "app-record to hold", func() bool {
		o := record("App", "kube-probe", creatorIssuer, creatorUsername, true)
		code, msg := s.call("POST", objectPath(o, false), o, &asMachinesAPI, true)
		return (code == 403 || code == 422) && strings.Contains(msg, "'app-record'")
	})
	marinaIssuer := "https://keycloak.marina.bank.internal/realms/default"
	for _, c := range []struct {
		name string
		o    map[string]any
		ok   bool
	}{
		{"the client's record of a kind that names it", record("LayerApp", "onyx-layer-3f9a", creatorIssuer, creatorUsername, true), true},
		{"the client's record of a kind that does not name it", record("App", "onyx-layer-3f9a", creatorIssuer, creatorUsername, true), false},
		{"a record of shipyard's realm with no label", record("LayerApp", "onyx-layer-3f9a", creatorIssuer, creatorUsername, false), false},
		{"a person of shipyard's realm with the label", record("LayerApp", "onyx-layer-3f9a", creatorIssuer, "jeff", true), false},
		{"another client of shipyard's realm", record("LayerApp", "onyx-layer-3f9a", creatorIssuer, "service-account-other", true), false},
		{"a person of marina's realm", record("LayerApp", "pr-12", marinaIssuer, "jeff", false), true},
	} {
		code, msg := s.call("POST", objectPath(c.o, false), c.o, &asMachinesAPI, true)
		if ok := code == 201 || code == 200; ok != c.ok {
			t.Errorf("%s: %d %s; want admitted %v", c.name, code, tail(msg, 300), c.ok)
		}
	}
}

// creatorSetsRows runs a member's policy with the sign-in groups of the
// root's project, the creator client's project and another project through
// the sets policy, whose creator client is on or off.
func creatorSetsRows(t *testing.T, name string, policy map[string]any, on bool) {
	t.Helper()
	p := newPolicyEval(t, policy)
	member := func(groups ...any) map[string]any {
		return map[string]any{"apiVersion": "security.istio.io/v1", "kind": "AuthorizationPolicy",
			"metadata": map[string]any{"name": "member-pr-12", "namespace": "machines-api",
				"labels":          map[string]any{"machines.holos.run/set-member": "pr-12", "machines.holos.run/set-root": "onyx-layer-3f9a"},
				"ownerReferences": []any{map[string]any{"apiVersion": "machines.holos.run/v1alpha1", "kind": "App", "name": "pr-12", "uid": "6a1e0a8e-0000-4000-8000-000000000001"}}},
			"spec": map[string]any{
				"targetRefs": []any{map[string]any{"group": "gateway.networking.k8s.io", "kind": "Gateway", "name": "machines-api-waypoint"}},
				"action":     "ALLOW",
				"rules": []any{map[string]any{
					"from": []any{map[string]any{"source": map[string]any{"principals": []any{"cluster.local/ns/machines-api/sa/signin-pr-12"}, "requestPrincipals": []any{"https://keycloak.marina.bank.internal/realms/default/*"}}}},
					"to":   []any{map[string]any{"operation": map[string]any{"hosts": []any{"pr-12.app.marina.bank.internal", "pr-12.app.marina.bank.internal:443"}}}},
					"when": []any{map[string]any{"key": "request.auth.claims[groups]", "values": groups}},
				}},
			}}
	}
	req := map[string]any{"operation": "CREATE", "name": "member-pr-12", "namespace": "machines-api",
		"resource": map[string]any{"group": "security.istio.io", "resource": "authorizationpolicies"},
		"userInfo": map[string]any{"username": "system:serviceaccount:machines-api:machines-api"}}
	for _, c := range []struct {
		what   string
		groups []any
		admit  bool
	}{
		{"the root's own project", []any{"/projects/onyx-layer-3f9a/roles/owner"}, true},
		{"the creator client's project", []any{"/projects/" + creatorProject + "/roles/owner", "/projects/" + creatorProject + "/roles/viewer"}, on},
		{"another project", []any{"/projects/hello-app/roles/owner"}, false},
		{"the creator client's project and another", []any{"/projects/" + creatorProject + "/roles/owner", "/projects/hello-app/roles/owner"}, false},
		{"a platform group", []any{"/platform/owners"}, false},
	} {
		matched, failed := p.admit(t, req, member(c.groups...), nil)
		if !matched || (len(failed) == 0) != c.admit {
			t.Errorf("%s: a member's sign-in rule for %s: matched %v, refused %v; want admitted %v", name, c.what, matched, failed, c.admit)
		}
	}
}

// vendoredCRDs is the vendored machines-api release's CRDs, of whichever
// release the clusters pin, for a module copy that pins another version.
func vendoredCRDs(t *testing.T) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "components", "machines-api", "vendor", "*", "machines-api-crds-v*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no vendored machines-api CRDs: %v", err)
	}
	b, err := os.ReadFile(files[len(files)-1])
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
