package rendertest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// The kinds' credentials (MachinesAPI.credentials): machines-api writes an
// https rule for each host an AppKind has credentials for and is the
// credential provider machines.holos.run, which the egress gateway calls.
const (
	credentialsProvider = "machines.holos.run"
	credentialsService  = "machines-api-credentials"
	credentialsAddress  = "machines-api-credentials.machines-api.svc:8083"
	credentialsNSEnv    = "MACHINES_API_CREDENTIALS_NAMESPACE"
	credentialsGateway  = "spiffe://cluster.local/ns/ate-system/sa/atenet-egress"
	anthropicSecret     = "anthropic-api-key"
	anthropicKey        = "ANTHROPIC_API_KEY"
)

// The bound the credentials' settle must exceed: the egress gateway's
// policy cache TTL, upstream's default (DefaultPolicyCacheTTL), its policy
// fetch timeout (policyFetchTimeout) and a margin.
const (
	gatewayPolicyCacheTTL     = 10 * time.Second
	gatewayPolicyFetchTimeout = 4 * time.Second
	settleMargin              = 5 * time.Second
)

// TestEgressPolicyCacheTTLUnset fails if any cluster's atenet-egress sets
// --egress-policy-cache-ttl: machines-api's credential settle is held
// above upstream's default TTL, and a TTL set here could pass it.
func TestEgressPolicyCacheTTLUnset(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "substrate"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders substrate: %v", err)
	}
	for _, dir := range dirs {
		for _, o := range decodeAll(t, dir) {
			if o["kind"] != "Deployment" || meta(o)["name"] != "atenet-egress" {
				continue
			}
			b, _ := json.Marshal(dig(o, "spec", "template", "spec"))
			if strings.Contains(string(b), "egress-policy-cache-ttl") {
				t.Errorf("%s: atenet-egress sets --egress-policy-cache-ttl; machines-api's credential settle assumes upstream's default (MachinesAPI.credentials)", dir)
			}
		}
	}
}

// credentialsGate is the line of components/machines-api.cue that opens
// the credentials at the release that has them.
const credentialsGate = "released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= 29"

// writesCredentials reports whether a cluster's pins name a machines-api
// release that writes and resolves the kinds' credentials, 0.29.0 or
// later, with secrets on.
func writesCredentials(t *testing.T, pins string) bool {
	t.Helper()
	return pinnedAtLeast(t, pins, 29) && strings.Contains(pins, "secrets:       true")
}

// egressProviderArgs are the --credential-provider-name flags of
// atenet-egress's ext-proc container in a rendered substrate component.
func egressProviderArgs(t *testing.T, substrate string) []string {
	t.Helper()
	var names []string
	for _, o := range decodeAll(t, substrate) {
		if o["kind"] != "Deployment" || meta(o)["name"] != "atenet-egress" {
			continue
		}
		cs, _ := dig(o, "spec", "template", "spec", "containers").([]any)
		for _, c := range cs {
			if dig(c, "name") != "ext-proc" {
				continue
			}
			args, _ := dig(c, "args").([]any)
			for _, a := range args {
				if s, _ := a.(string); strings.HasPrefix(s, "--credential-provider-") {
					names = append(names, s)
				}
			}
		}
	}
	return names
}

// heldSecrets are the clusters whose providers.machinesAPI.apps.platformSecrets
// (clusters.cue) lists the Anthropic key, as the platform project holds it
// there.
var heldSecrets = demoClusters

// TestMachinesAPICredentials checks the committed render: the credentials
// follow the pinned release, so a cluster before 0.29.0 has no provider
// beside the bundled one, no Secret store and no grant.
func TestMachinesAPICredentials(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	for _, dir := range dirs {
		components := filepath.Dir(dir)
		cluster := filepath.Base(filepath.Dir(components))
		pins, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
		if err != nil {
			t.Fatal(err)
		}
		checkCredentialsRender(t, cluster, components, writesCredentials(t, string(pins)), heldSecrets[cluster])
	}
}

// checkCredentialsRender checks a cluster's rendered machines-api and
// substrate components for the credentials, on or off.
func checkCredentialsRender(t *testing.T, cluster, components string, on, held bool) {
	t.Helper()
	objects := decodeAll(t, filepath.Join(components, "machines-api"))
	env := map[string]string{}
	var volume map[string]any
	var ports []string
	for _, o := range objects {
		if o["kind"] != "Deployment" || meta(o)["name"] != "machines-api" {
			continue
		}
		cs, _ := dig(o, "spec", "template", "spec", "containers").([]any)
		for _, c := range cs {
			es, _ := dig(c, "env").([]any)
			for _, e := range es {
				if n, _ := dig(e, "name").(string); strings.HasPrefix(n, "MACHINES_API_CREDENTIAL") {
					env[n], _ = dig(e, "value").(string)
				}
			}
			ps, _ := dig(c, "ports").([]any)
			for _, p := range ps {
				if n, _ := dig(p, "name").(string); n != "" {
					ports = append(ports, n)
				}
			}
		}
		vs, _ := dig(o, "spec", "template", "spec", "volumes").([]any)
		for _, v := range vs {
			if dig(v, "name") == "credentials" {
				volume, _ = v.(map[string]any)
			}
		}
	}
	service := findObject(objects, "Service", credentialsService)
	policy := findObject(objects, "AuthorizationPolicy", credentialsService)
	role := findObject(objects, "Role", credentialsService)
	external := findObject(objects, "ExternalSecret", anthropicSecret)
	store := findObject(objects, "SecretStore", "platform")
	if !on {
		if len(env) != 0 || volume != nil || service != nil || policy != nil || role != nil || external != nil || store != nil {
			t.Errorf("%s: credentials rendered before 0.29.0: env %v, volume %v, Service %v, policy %v, Role %v, ExternalSecret %v, store %v",
				cluster, env, volume != nil, service != nil, policy != nil, role != nil, external != nil, store != nil)
		}
		if args := egressProviderArgs(t, filepath.Join(components, "substrate")); slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, credentialsProvider) }) {
			t.Errorf("%s: atenet-egress names machines-api's provider before 0.29.0: %v", cluster, args)
		}
		return
	}

	want := map[string]string{
		credentialsNSEnv:                           "machines-api",
		"MACHINES_API_CREDENTIALS_LISTEN":          ":8083",
		"MACHINES_API_CREDENTIALS_CREDENTIAL_FILE": "/var/run/ate/credentials/credential-bundle.pem",
		"MACHINES_API_CREDENTIALS_CLIENT_CA_FILE":  "/var/run/ate/credentials/client-ca.pem",
		"MACHINES_API_CREDENTIALS_GATEWAY_ID":      credentialsGateway,
	}
	settle, err := time.ParseDuration(env["MACHINES_API_CREDENTIAL_SETTLE"])
	if err != nil {
		t.Errorf("%s: machines-api MACHINES_API_CREDENTIAL_SETTLE = %q: %v", cluster, env["MACHINES_API_CREDENTIAL_SETTLE"], err)
	} else if settle < gatewayPolicyCacheTTL+gatewayPolicyFetchTimeout+settleMargin {
		t.Errorf("%s: machines-api MACHINES_API_CREDENTIAL_SETTLE %s is not above the gateway's policy cache TTL %s, its policy fetch timeout %s and a margin of %s",
			cluster, settle, gatewayPolicyCacheTTL, gatewayPolicyFetchTimeout, settleMargin)
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("%s: machines-api %s = %q, want %q", cluster, k, env[k], v)
		}
	}
	if !slices.Contains(ports, "credentials") {
		t.Errorf("%s: machines-api has no credentials port: %v", cluster, ports)
	}
	vb, _ := json.Marshal(volume)
	for _, s := range []string{`"signerName":"servicedns.podcert.ate.dev/identity"`, `"credentialBundlePath":"credential-bundle.pem"`,
		`"signerName":"podidentity.podcert.ate.dev/identity"`, `"path":"client-ca.pem"`} {
		if !strings.Contains(string(vb), s) {
			t.Errorf("%s: the credentials volume has no %s: %s", cluster, s, vb)
		}
	}
	if service == nil || dig(service, "spec", "selector", "app.kubernetes.io/name") != "machines-api" {
		t.Errorf("%s: Service %s = %v", cluster, credentialsService, service)
	}
	pb, _ := json.Marshal(dig(policy, "spec"))
	if policy == nil || dig(policy, "spec", "action") != "DENY" ||
		!strings.Contains(string(pb), `"notPrincipals":["cluster.local/ns/ate-system/sa/atenet-egress"]`) || !strings.Contains(string(pb), `"ports":["8083"]`) {
		t.Errorf("%s: AuthorizationPolicy %s = %s", cluster, credentialsService, pb)
	}
	// A cluster that holds no platform secret (providers.machinesAPI.apps.platformSecrets
	// in clusters.cue) renders no copy, no store and no Role, above all no
	// Role with no names, which would grant every Secret.
	if !held {
		if role != nil || external != nil || store != nil {
			t.Errorf("%s: holds no platform secret but renders Role %v, ExternalSecret %v, store %v", cluster, role != nil, external != nil, store != nil)
		}
		return
	}
	// The server gets the platform secrets by name, and nothing else.
	rb, _ := json.Marshal(dig(role, "rules"))
	if string(rb) != `[{"apiGroups":[""],"resourceNames":["`+anthropicSecret+`"],"resources":["secrets"],"verbs":["get"]}]` {
		t.Errorf("%s: Role %s rules = %s", cluster, credentialsService, rb)
	}
	eb, _ := json.Marshal(dig(external, "spec"))
	if external == nil || !strings.Contains(string(eb), `"remoteRef":{"key":"`+anthropicSecret+`","property":"`+anthropicKey+`"}`) ||
		!strings.Contains(string(eb), `"secretStoreRef":{"kind":"SecretStore","name":"platform"}`) {
		t.Errorf("%s: ExternalSecret %s = %s", cluster, anthropicSecret, eb)
	}
	if store == nil || dig(store, "spec", "provider", "kubernetes", "remoteNamespace") != "seabank-prj-platform" {
		t.Errorf("%s: SecretStore platform = %v", cluster, store)
	}
	// No value is rendered: no Secret of the key's name here.
	for _, o := range objects {
		if o["kind"] == "Secret" && meta(o)["name"] == anthropicSecret {
			t.Errorf("%s: a Secret %s is rendered", cluster, anthropicSecret)
		}
	}
	args := egressProviderArgs(t, filepath.Join(components, "substrate"))
	for _, a := range []string{
		"--credential-provider-name=k8s.io",
		"--credential-provider-name=" + credentialsProvider,
		"--credential-provider-address=" + credentialsAddress,
		"--credential-provider-server-name=machines-api-credentials.machines-api.svc",
	} {
		if !slices.Contains(args, a) {
			t.Errorf("%s: atenet-egress has no %s: %v", cluster, a, args)
		}
	}
	// The gateway pairs each provider's name, address and server name by
	// their order, so machines-api's are each the second. holos-api's may
	// follow (TestHolosAPIActorPlane).
	var names, addrs []string
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "--credential-provider-name="); ok {
			names = append(names, v)
		}
		if v, ok := strings.CutPrefix(a, "--credential-provider-address="); ok {
			addrs = append(addrs, v)
		}
	}
	if len(names) < 2 || names[1] != credentialsProvider || len(addrs) != len(names) || addrs[1] != credentialsAddress {
		t.Errorf("%s: atenet-egress providers %v at %v", cluster, names, addrs)
	}
}

// TestMachinesAPICredentialsEnabled renders, with RENDERTEST_TOOLS=1, a
// copy of the module whose credentials gate opens at the release marina
// pins, so the enabled path is rendered before any cluster pins 0.29.0:
// cue vet passes, with a kind that names the Anthropic credential; the
// server gets its provider's flags, volume, Service and DENY, the copy of
// the platform secret and get on it alone; the egress gateway names the
// provider; and the AppKind carries the credential.
func TestMachinesAPICredentialsEnabled(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render the credentials' enabled path, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	name := filepath.Join("components", "machines-api.cue")
	data, err := os.ReadFile(filepath.Join("..", name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), credentialsGate) {
		t.Fatalf("%s holds no credentials gate %q", name, credentialsGate)
	}
	pins, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	m := reMachinesAPIVersion.FindStringSubmatch(string(pins))
	if m == nil {
		t.Fatal("marina pins no machines-api version")
	}
	open := strings.Replace(string(data), credentialsGate, "released: strconv.Atoi(V[1]) > 0 || strconv.Atoi(V[2]) >= "+m[3], 1)
	// A kind that names the credential, as the onyx kinds will.
	kinds := filepath.Join("components", "app-kinds-credentials-test.cue")
	kind := `package holos

AppKinds: chat: {
	provider:    "machinesAPI"
	description: "A test kind with the Anthropic key."
	definition:  "chat"
	record: {apiVersion: "machines.holos.run/v1alpha1", kind: "Chat", plural: "chats"}
	labels: {
		"capability.holos.run/egress-credentials": "true"
		if MachinesAPI.requestPath {"capability.holos.run/sleep-wake": "true"}
	}
	providers: machinesAPI: {
		machines: Cluster.providers.machinesAPI.apps.machines
		quota: {
			requestsCPU:    Cluster.claimQuota.default["requests.cpu"]
			requestsMemory: Cluster.claimQuota.default["requests.memory"]
			limitsMemory:   Cluster.claimQuota.default["limits.memory"]
		}
		credentials: [{name: "anthropic", host: "api.anthropic.com", header: "x-api-key", secret: "` + anthropicSecret + `"}]
	}
}
`
	dir := module(t, map[string]string{name: open, kinds: kind})
	out := "rendered"
	for _, args := range [][]string{
		{"cue", "vet", "./..."},
		{"holos", "render", "component", "./components/machines-api", "-t", "clusterName=marina", "-t", "holos_component_name=machines-api", "--write-to", out},
		{"holos", "render", "component", "./components/substrate", "-t", "clusterName=marina", "-t", "holos_component_name=substrate", "--write-to", out},
	} {
		if got, err := run(dir, args...); err != nil {
			t.Fatalf("%s: %v:\n%s", strings.Join(args[:3], " "), err, got)
		}
	}
	components := filepath.Join(dir, out, "clusters", "marina", "components")
	checkCredentialsRender(t, "marina (enabled)", components, true, true)

	k := findObject(decodeAll(t, filepath.Join(components, "machines-api")), "AppKind", "chat")
	kb, _ := json.Marshal(dig(k, "spec", "credentials"))
	if string(kb) != `[{"header":"x-api-key","host":"api.anthropic.com","key":"`+anthropicKey+`","name":"anthropic","secret":"`+anthropicSecret+`"}]` {
		t.Errorf("AppKind chat credentials = %s", kb)
	}

	// With the gate closed, the same kind fails the kinds' checks with a
	// sentence, and a
	// kind naming a secret the platform does not list fails cue vet.
	// The gate is closed in the module itself, whatever release the
	// clusters pin today.
	shut := strings.Replace(string(data), credentialsGate, "released: strconv.Atoi(V[1]) < 0", 1)
	closed := module(t, map[string]string{name: shut, kinds: kind})
	if got, err := run(closed, "cue", "eval", "-t", "clusterName=marina", "-e", "AppKindsOK", "./components"); err == nil || !strings.Contains(got, "which need machines-api 0.29.0 or later") {
		t.Errorf("AppKindsOK with a kind's credentials before 0.29.0 = %q, %v; want the check's sentence", got, err)
	}
	// A settle at or below the gateway's TTL and fetch timeout and the
	// margin fails cue vet.
	low := module(t, map[string]string{name: strings.Replace(open, "int | *30", "int | *15", 1)})
	if !strings.Contains(open, "int | *30") {
		t.Fatal("components/machines-api.cue has no default settle of 30")
	}
	if got, err := run(low, "cue", "vet", "./..."); err == nil {
		t.Errorf("cue vet passed with a settle of 15s:\n%s", got)
	}
	other := module(t, map[string]string{name: open, kinds: strings.Replace(kind, `secret: "`+anthropicSecret+`"`, `secret: "keycloak-admin"`, 1)})
	if got, err := run(other, "cue", "vet", "./..."); err == nil {
		t.Errorf("cue vet passed with a kind naming a secret the platform does not list:\n%s", got)
	}
}
