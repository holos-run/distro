package rendertest

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// delegatedWritesFixture is a root file the test adds to a copy of the
// module: it turns on the delegated writes of treasury, which has them off,
// with the default audience, the example.
const delegatedWritesFixture = "package holos\n\nclusters: treasury: delegatedWrites: enabled: true\n"

// treasuryPins returns treasury's pins with holos-authenticator at version.
func treasuryPins(t *testing.T, version string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", "treasury.cue"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	i := strings.Index(s, "holosAuthenticator: {")
	if i < 0 {
		t.Fatal("pins/treasury.cue has no holosAuthenticator")
	}
	j := i + strings.Index(s[i:], "version:")
	k := j + strings.Index(s[j:], "\n")
	return s[:j] + `version: "` + version + `"` + s[k:]
}

// TestDelegatedWritesBackends renders the authenticator of marina, which has
// the delegated writes and the forms on (PlatformAuthenticator.delegatedWrites
// and formChanges, components/holos-authenticator), and checks the four
// Backends, their listeners, that each NetworkPolicy admits to its port only the
// pods of the one workload that presents records there, and that the Secrets
// Manager's leaves every port but the six restricted ones open.
// cue vet refuses the switch on an older pin and with the example audience,
// on a copy of treasury.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestDelegatedWritesBackends(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	const audience = "organizations/acme/clusters/marina"

	t.Run("refused on 0.25.1", func(t *testing.T) {
		dir := module(t, map[string]string{
			"delegated-writes-test.cue": delegatedWritesFixture,
		})
		out, err := run(dir, "cue", "vet", ".")
		if want := "treasury sets delegatedWrites.enabled but runs holos-authenticator 0.25.1"; err == nil || !strings.Contains(out, want) {
			t.Fatalf("cue vet = %v, want a refusal with %q:\n%s", err, want, out)
		}
	})

	t.Run("refused with the example audience", func(t *testing.T) {
		dir := module(t, map[string]string{
			"delegated-writes-test.cue":           delegatedWritesFixture,
			filepath.Join("pins", "treasury.cue"): treasuryPins(t, "0.26.0"),
		})
		out, err := run(dir, "cue", "vet", ".")
		if want := "treasury sets delegatedWrites.enabled with the example audience organizations/example/clusters/treasury"; err == nil || !strings.Contains(out, want) {
			t.Fatalf("cue vet = %v, want a refusal with %q:\n%s", err, want, out)
		}
	})

	t.Run("renders on marina", func(t *testing.T) {
		dir := module(t, nil)
		out := t.TempDir()
		for _, args := range [][]string{
			{"cue", "vet", "."},
			{"holos", "render", "component", "./components/holos-authenticator", "-t", "clusterName=marina", "--write-to", out},
		} {
			if o, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, o)
			}
		}
		docs := decodeAll(t, out)

		backends := map[string]struct {
			host     string
			port     int
			purposes []any
			// anyOf is nil for the forms' Backends alone: an empty list
			// forwards every group that a record names.
			anyOf any
			// from is the namespace, and the app name, of the pods that may
			// reach the Backend.
			from  string
			extra []string
		}{
			"delegated-writes":      {"k8s-delegated-writes.seabank-authenticator.svc", 8444, []any{"contract-write", "contract-delete"}, []any{"oidc:/platform/delegated/nobody"}, "holos-broker", nil},
			"delegated-first-write": {"k8s-delegated-first-write.seabank-authenticator.svc", 8445, []any{"first-write"}, []any{"oidc:/projects/claimers"}, "holos-broker", nil},
			"delegated-form-writes": {"k8s-delegated-form-writes.seabank-authenticator.svc", 8447, []any{"form-write", "object-delete"}, nil, "holos-broker", []string{"delegated.holos.run/purpose"}},
			"delegated-site-writes": {"k8s-delegated-site-writes.seabank-authenticator.svc", 8448, []any{"form-write", "object-delete"}, nil, "holos-api", []string{"api.holos.run/client", "delegated.holos.run/purpose"}},
		}
		gateway := findKind(t, docs, "Gateway", "k8s")
		listeners := map[string]map[string]any{}
		for _, l := range gateway["spec"].(map[string]any)["listeners"].([]any) {
			l := l.(map[string]any)
			listeners[l["name"].(string)] = l
		}
		for name, want := range backends {
			b := findKind(t, docs, "Backend", name)
			spec := b["spec"].(map[string]any)
			oidc := spec["oidc"].(map[string]any)
			if spec["host"] != want.host || oidc["clientID"] != audience || oidc["issuerURL"] != "https://console.stage.holos.run" {
				t.Errorf("Backend %s: host %v, clientID %v, issuerURL %v", name, spec["host"], oidc["clientID"], oidc["issuerURL"])
			}
			if spec["requirePrefix"] != true || oidc["requireEmailVerified"] != true || oidc["usernameClaim"] != "email" {
				t.Errorf("Backend %s: requirePrefix %v, requireEmailVerified %v, usernameClaim %v", name, spec["requirePrefix"], oidc["requireEmailVerified"], oidc["usernameClaim"])
			}
			rules := oidc["requiredClaims"].([]any)
			if len(rules) != 1 || rules[0].(map[string]any)["claim"] != "holos_purpose" || !reflect.DeepEqual(rules[0].(map[string]any)["values"], want.purposes) {
				t.Errorf("Backend %s: requiredClaims %v, want holos_purpose in %v", name, rules, want.purposes)
			}
			gm := spec["groupMapping"].(map[string]any)
			if !reflect.DeepEqual(gm["anyOf"], want.anyOf) {
				t.Errorf("Backend %s: anyOf %v, want %v", name, gm["anyOf"], want.anyOf)
			}
			if !contains(gm["noneOf"], "oidc:/platform/owners") {
				t.Errorf("Backend %s: noneOf %v, want oidc:/platform/owners in it", name, gm["noneOf"])
			}
			var keys []string
			for _, x := range oidc["extra"].([]any) {
				keys = append(keys, x.(map[string]any)["key"].(string))
			}
			sort.Strings(keys)
			wantKeys := append(append([]string{}, want.extra...), "delegated.holos.run/kind", "delegated.holos.run/name", "delegated.holos.run/project", "delegated.holos.run/request-id")
			sort.Strings(wantKeys)
			if !reflect.DeepEqual(keys, wantKeys) {
				t.Errorf("Backend %s: extra keys %v, want %v", name, keys, wantKeys)
			}

			l, ok := listeners[name]
			if !ok || l["hostname"] != want.host || l["port"] != want.port {
				t.Errorf("Gateway k8s: listener %s = %v, want %s on %d", name, l, want.host, want.port)
			}

			np := findKind(t, docs, "NetworkPolicy", name)
			ingress := np["spec"].(map[string]any)["ingress"].([]any)
			if len(ingress) != 1 {
				t.Fatalf("NetworkPolicy %s: %d ingress rules, want 1", name, len(ingress))
			}
			rule := ingress[0].(map[string]any)
			from := rule["from"].([]any)
			ports := rule["ports"].([]any)
			peer := from[0].(map[string]any)
			ns := peer["namespaceSelector"].(map[string]any)["matchLabels"].(map[string]any)["kubernetes.io/metadata.name"]
			pods := peer["podSelector"].(map[string]any)["matchLabels"].(map[string]any)["app.kubernetes.io/name"]
			if len(from) != 1 || ns != want.from || pods != want.from || len(ports) != 1 || ports[0].(map[string]any)["port"] != want.port {
				t.Errorf("NetworkPolicy %s: from %v ports %v, want the pods of %s to %d alone", name, from, ports, want.from, want.port)
			}
			findKind(t, docs, "AuthorizationPolicy", name)
			findKind(t, docs, "ServiceAccount", name)
		}

		// Every port but 8443 to 8448 open to every source.
		smb := findKind(t, docs, "NetworkPolicy", "secrets-manager")
		ingress := smb["spec"].(map[string]any)["ingress"].([]any)
		open := ingress[len(ingress)-1].(map[string]any)
		if _, ok := open["from"]; ok {
			t.Errorf("NetworkPolicy secrets-manager: the open rule has a from: %v", open)
		}
		want := []any{
			map[string]any{"port": 1, "endPort": 8442, "protocol": "TCP"},
			map[string]any{"port": 8449, "endPort": 65535, "protocol": "TCP"},
		}
		if !reflect.DeepEqual(open["ports"], want) {
			t.Errorf("NetworkPolicy secrets-manager: open ports %v, want %v", open["ports"], want)
		}

		// kubectl's and the Secrets Manager's Backends drop the claimers
		// group.
		for _, name := range []string{"kubernetes", "secrets-manager"} {
			gm := findKind(t, docs, "Backend", name)["spec"].(map[string]any)["groupMapping"].(map[string]any)
			if !contains(gm["noneOf"], "oidc:/projects/claimers") {
				t.Errorf("Backend %s: noneOf %v, want oidc:/projects/claimers in it", name, gm["noneOf"])
			}
		}
	})
}

func contains(list any, s string) bool {
	l, _ := list.([]any)
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
