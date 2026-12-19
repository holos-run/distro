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
// module: it turns marina's delegated writes on with audience, which is CUE
// and may be empty for the default, the example.
func delegatedWritesFixture(audience string) string {
	s := "package holos\n\nclusters: marina: delegatedWrites: enabled: true\n"
	if audience != "" {
		s += "clusters: marina: delegatedWrites: audience: " + audience + "\n"
	}
	return s
}

// marinaPins returns marina's pins with holos-authenticator at version.
func marinaPins(t *testing.T, version string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	i := strings.Index(s, "holosAuthenticator: {")
	if i < 0 {
		t.Fatal("pins/marina.cue has no holosAuthenticator")
	}
	j := i + strings.Index(s[i:], "version:")
	k := j + strings.Index(s[j:], "\n")
	return s[:j] + `version: "` + version + `"` + s[k:]
}

// TestDelegatedWritesBackends turns on the delegated writes' Backends on a
// copy of marina with holos-authenticator 0.26.0 and a console audience
// (PlatformAuthenticator.delegatedWrites, components/holos-authenticator),
// renders the authenticator, and checks the two Backends, their listeners,
// that each NetworkPolicy admits only the broker's pods to its port, and that
// the Secrets Manager's leaves every port but the three restricted ones open.
// cue vet refuses the switch on an older pin and with the example audience.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestDelegatedWritesBackends(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	const audience = "organizations/fixture/clusters/marina"

	t.Run("refused on 0.25.1", func(t *testing.T) {
		dir := module(t, map[string]string{
			"delegated-writes-test.cue": delegatedWritesFixture(`"` + audience + `"`),
		})
		out, err := run(dir, "cue", "vet", ".")
		if want := "marina sets delegatedWrites.enabled but runs holos-authenticator 0.25.1"; err == nil || !strings.Contains(out, want) {
			t.Fatalf("cue vet = %v, want a refusal with %q:\n%s", err, want, out)
		}
	})

	t.Run("refused with the example audience", func(t *testing.T) {
		dir := module(t, map[string]string{
			"delegated-writes-test.cue":         delegatedWritesFixture(""),
			filepath.Join("pins", "marina.cue"): marinaPins(t, "0.26.0"),
		})
		out, err := run(dir, "cue", "vet", ".")
		if want := "marina sets delegatedWrites.enabled with the example audience organizations/example/clusters/marina"; err == nil || !strings.Contains(out, want) {
			t.Fatalf("cue vet = %v, want a refusal with %q:\n%s", err, want, out)
		}
	})

	t.Run("renders on 0.26.0", func(t *testing.T) {
		dir := module(t, map[string]string{
			"delegated-writes-test.cue":         delegatedWritesFixture(`"` + audience + `"`),
			filepath.Join("pins", "marina.cue"): marinaPins(t, "0.26.0"),
		})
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
			anyOf    []any
		}{
			"delegated-writes":      {"k8s-delegated-writes.seabank-authenticator.svc", 8444, []any{"contract-write", "contract-delete"}, []any{"oidc:/platform/delegated/nobody"}},
			"delegated-first-write": {"k8s-delegated-first-write.seabank-authenticator.svc", 8445, []any{"first-write"}, []any{"oidc:/projects/claimers"}},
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
			if spec["host"] != want.host || oidc["clientID"] != audience || oidc["issuerURL"] != "https://console.holos.build" {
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
			if want := []string{"delegated.holos.run/kind", "delegated.holos.run/name", "delegated.holos.run/project", "delegated.holos.run/request-id"}; !reflect.DeepEqual(keys, want) {
				t.Errorf("Backend %s: extra keys %v, want %v", name, keys, want)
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
			if len(from) != 1 || ns != "holos-broker" || pods != "holos-broker" || len(ports) != 1 || ports[0].(map[string]any)["port"] != want.port {
				t.Errorf("NetworkPolicy %s: from %v ports %v, want the broker's pods to %d alone", name, from, ports, want.port)
			}
			findKind(t, docs, "AuthorizationPolicy", name)
			findKind(t, docs, "ServiceAccount", name)
		}

		// Every port but 8443, 8444 and 8445 open to every source.
		smb := findKind(t, docs, "NetworkPolicy", "secrets-manager")
		ingress := smb["spec"].(map[string]any)["ingress"].([]any)
		open := ingress[len(ingress)-1].(map[string]any)
		if _, ok := open["from"]; ok {
			t.Errorf("NetworkPolicy secrets-manager: the open rule has a from: %v", open)
		}
		want := []any{
			map[string]any{"port": 1, "endPort": 8442, "protocol": "TCP"},
			map[string]any{"port": 8446, "endPort": 65535, "protocol": "TCP"},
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
