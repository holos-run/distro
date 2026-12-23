package rendertest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// toyProviders is a cluster of toy providers checked against the provider
// interface (providers/apps): toy, which owns a closed definition with a
// field of its own, and has a listener, a zone, a namespace, app namespaces
// with a prefix, and a Substrate principal and identity; other, whose app
// namespaces have no prefix; and heroku, which uses nothing of the platform
// but a login audience. The test adds it to a copy of the module, never to
// the tree, and each case adds a file to the same package.
const toyProviders = `package toy

import "go.holos.run/distro/holos/providers/apps"

#Toy: {
	apps.#Provider
	replicas: int | *1
}

#Other: {
	apps.#Provider
}

#Heroku: {
	apps.#Provider
	platform: login: audience: "heroku"
}

cluster: apps.#Check & {
	providers: {
		toy: #Toy & {
			labels: "capability.holos.run/sets": "true"
			platform: {
				gateway: {listener: "toy", zone: "toy"}
				namespace: "toy"
				appNamespaces: {label: "toy.holos.run/app", prefix: "toy-"}
				substrate: {
					principal: "user:system:serviceaccount:toy:toy"
					identity:  "spiffe://cluster.local/ns/toy/sa/toy"
				}
			}
		}
		other: #Other & {
			platform: appNamespaces: {label: "other.holos.run/app", prefix: ""}
		}
		heroku: #Heroku
	}
}

selects: {
	prefixes: cluster.prefixes
	reserved: cluster.reserved
}
`

// TestProviderInterface vets toy providers against the provider interface in
// providers/apps, which the root package imports (components/providers.cue):
// the cluster above vets. Each refusal the interface makes is a case that
// adds one file to the toy package and fails cue vet with the message given:
// a misspelled key in a provider's struct; two providers that share a
// platform fact, a namespace, a zone, an app namespace label, a Substrate
// principal or a Substrate identity; app namespace prefixes where one starts
// the other; two providers with no prefix; a provider's namespace that starts
// with an app namespace prefix, its own or another's; and a label key with no
// domain prefix. #Check.reserved, every provider's own namespace, is what the
// root package must reserve as a name.
//
// It needs only cue. Without cue on PATH it is skipped, as in CI's Go job,
// which has none; with RENDERTEST_TOOLS=1, which CI's Render tests job sets for its
// rendertest step, where it runs, it fails instead.
func TestProviderInterface(t *testing.T) {
	if _, err := exec.LookPath("cue"); err != nil {
		if os.Getenv(toolsVar) == "1" {
			t.Fatalf("%s=1 but cue is not on PATH", toolsVar)
		}
		t.Skip("cue is not on PATH")
	}
	toyFile := filepath.Join("providers", "toy", "toy.cue")
	caseFile := filepath.Join("providers", "toy", "case.cue")

	t.Run("valid", func(t *testing.T) {
		dir := module(t, map[string]string{toyFile: toyProviders})
		if out, err := run(dir, "cue", "vet", "-c", "./providers/toy"); err != nil {
			t.Fatalf("cue vet: %v:\n%s", err, out)
		}
		out, err := run(dir, "cue", "export", "--out", "json", "-e", "selects", "./providers/toy")
		if err != nil {
			t.Fatalf("cue export: %v:\n%s", err, out)
		}
		var got map[string][]string
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("selects: %v:\n%s", err, out)
		}
		want := map[string][]string{
			"prefixes": {"toy-"},
			"reserved": {"toy"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("selects = %v, want %v", got, want)
		}
	})

	for _, tc := range []struct {
		name string
		cue  string
		// messages are each in cue vet's output.
		messages []string
	}{
		{
			name:     "misspelled key in a provider struct",
			cue:      `cluster: providers: toy: replicaz: 2`,
			messages: []string{`cluster.providers.toy.replicaz: field not allowed`},
		},
		{
			name:     "two providers share a namespace",
			cue:      `cluster: providers: other: platform: namespace: "toy"`,
			messages: []string{`providers other and toy share the namespace toy`},
		},
		{
			name:     "two providers share a zone",
			cue:      `cluster: providers: heroku: platform: gateway: {listener: "heroku", zone: "toy"}`,
			messages: []string{`providers heroku and toy share the zone toy`},
		},
		{
			name:     "two providers share an app namespace label",
			cue:      `cluster: providers: heroku: platform: appNamespaces: {label: "toy.holos.run/app", prefix: "heroku-"}`,
			messages: []string{`providers heroku and toy share the app namespace label toy.holos.run/app`},
		},
		{
			name:     "overlapping app namespace prefixes",
			cue:      `cluster: providers: heroku: platform: appNamespaces: {label: "heroku.holos.run/app", prefix: "toy-web-"}`,
			messages: []string{`providers heroku and toy have app namespace prefixes toy-web- and toy-, and one starts the other`},
		},
		{
			name:     "namespace that starts with another provider's prefix",
			cue:      `cluster: providers: heroku: platform: namespace: "toy-api"`,
			messages: []string{`provider heroku's namespace toy-api starts with provider toy's app namespace prefix toy-`},
		},
		{
			name:     "namespace that starts with the provider's own prefix",
			cue:      `cluster: providers: heroku: platform: {namespace: "heroku-api", appNamespaces: {label: "heroku.holos.run/app", prefix: "heroku-"}}`,
			messages: []string{`provider heroku's namespace heroku-api starts with provider heroku's app namespace prefix heroku-`},
		},
		{
			name:     "two providers with no prefix",
			cue:      `cluster: providers: heroku: platform: appNamespaces: {label: "heroku.holos.run/app", prefix: ""}`,
			messages: []string{`providers heroku and other both make app namespaces with no prefix`},
		},
		{
			name:     "two providers share a Substrate principal",
			cue:      `cluster: providers: heroku: platform: substrate: principal: "user:system:serviceaccount:toy:toy"`,
			messages: []string{`providers heroku and toy share the Substrate principal user:system:serviceaccount:toy:toy`},
		},
		{
			name:     "two providers share a Substrate identity",
			cue:      `cluster: providers: heroku: platform: substrate: identity: "spiffe://cluster.local/ns/toy/sa/toy"`,
			messages: []string{`providers heroku and toy share the Substrate identity spiffe://cluster.local/ns/toy/sa/toy`},
		},
		{
			name:     "provider label key without a domain prefix",
			cue:      `cluster: providers: toy: labels: sets: "true"`,
			messages: []string{`cluster.providers.toy.labels.sets: field not allowed`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, map[string]string{
				toyFile:  toyProviders,
				caseFile: "package toy\n\n" + tc.cue + "\n",
			})
			out, err := run(dir, "cue", "vet", "-c", "./providers/toy")
			if err == nil {
				t.Fatalf("cue vet passed, want it refused with %q", tc.messages)
			}
			for _, m := range tc.messages {
				if !strings.Contains(out, m) {
					t.Errorf("cue vet failed without %q:\n%s", m, out)
				}
			}
		})
	}
}
