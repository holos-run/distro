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

// toyProviders is a cluster of toy providers and toy kinds checked against
// the provider interface (providers/apps): toy, which owns a closed
// definition with a field of its own and its own #Kind, and has a listener,
// a zone, a namespace, app namespaces with a prefix, a Substrate principal
// and identity and an app kind type of its own; other, whose app
// namespaces have no prefix, as machines-api's do; and heroku, which uses
// nothing of the platform but a login audience, narrows its apps' names
// with #AppName, and has a kind with no definition and no record, whose
// apps run outside the cluster. selects is what apps.#Select names. The test
// adds it to a copy of the module, never to the tree, and each case adds a
// file to the same package.
const toyProviders = `package toy

import (
	"strings"

	"go.holos.run/distro/holos/providers/apps"
)

#Toy: {
	apps.#Provider
	replicas: int | *1
	#Kind: {size: "small" | "large"}
}

#Other: {
	apps.#Provider
}

#Heroku: {
	apps.#Provider
	#AppName: strings.MaxRunes(25)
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
				appKindType: {apiVersion: "toy.holos.run/v1alpha1", kind: "ToyKind", plural: "toykinds"}
			}
		}
		other: #Other & {
			platform: appNamespaces: {label: "other.holos.run/app", prefix: ""}
		}
		heroku: #Heroku
	}
	kinds: {
		web: {
			provider:    "toy"
			description: "A web app."
			default:     true
			definition:  "toy-web"
			record: {apiVersion: "toy.holos.run/v1alpha1", kind: "Web", plural: "webs"}
			parameters: [{name: "branch", type: "string", description: "The branch."}]
			labels: "capability.holos.run/sets": "true"
			providers: toy: size: "small"
		}
		worker: {
			provider:    "toy"
			description: "A worker."
			definition:  "toy-worker"
			record: {apiVersion: "toy.holos.run/v1alpha1", kind: "Worker", plural: "workers"}
			labels: {
				"capability.holos.run/sets":   "true"
				"capability.holos.run/queues": "true"
			}
			providers: toy: size: "large"
		}
		job: {
			provider:    "other"
			description: "A job."
			default:     true
			definition:  "other-job"
			record: {apiVersion: "other.holos.run/v1", kind: "Job", plural: "jobs"}
		}
		dyno: {
			provider:    "heroku"
			description: "A dyno."
			creators: ["heroku-ci"]
		}
	}
}

hello: cluster.#App & {
	name: "hello"
	org:  "bank"
	creator: {username: "jeff", issuer: "https://keycloak.example/realms/bank"}
	kind:     "web"
	provider: "toy"
}

hi: cluster.#App & {
	name: "hi"
	org:  "bank"
	creator: username: "jeff"
	kind:     "dyno"
	provider: "heroku"
}

selects: {
	setsKinds: (apps.#Select & {from: cluster.kinds, keys: ["capability.holos.run/sets"]}).out
	setsAndQueues: (apps.#Select & {from: cluster.kinds, keys: ["capability.holos.run/sets", "capability.holos.run/queues"]}).out
	setsProviders: (apps.#Select & {from: cluster.providers, keys: ["capability.holos.run/sets"]}).out
	byProvider: (apps.#Select & {from: cluster.kinds, keys: ["provider.holos.run/name"]}).out
	none: (apps.#Select & {from: cluster.kinds, keys: ["capability.holos.run/nope"]}).out
	defaults: [for P, K in cluster.defaults {"\(P)=\(K)"}]
	prefixes: cluster.prefixes
	reserved: cluster.reserved
}
`

// toyKind is the core of a kind the test adds, with no provider.
const toyKind = `description: "A bad kind.", definition: "bad", record: {apiVersion: "bad.holos.run/v1", kind: "Bad", plural: "bads"}`

// TestProviderInterface vets toy providers and toy kinds against the
// provider interface in providers/apps, which the root package imports
// (components/providers.cue): the cluster above vets, and
// #Select names the members whose labels hold every key it is given, on the
// key existing. Each refusal the interface makes is a case that adds one
// file to the toy package and fails cue vet with the message given: a kind
// that names a provider the cluster has not got; a misspelled key in a
// provider's struct, in a kind's provider part, or a part under another
// provider's name; two default kinds for one provider; two providers that
// share a platform fact; app namespace prefixes where one starts the other;
// two providers with no prefix; a provider's namespace that starts with an
// app namespace prefix, its own or another's; two providers that share a
// Substrate principal, a Substrate identity or an app kind type; kinds of
// two providers whose records share an API group, or a provider's app kind
// type in another's records' group; any part in a kind of a provider with
// no #Kind; a parameter named org or creator, which come from the verified
// token alone, namespace, which the provider makes, or root, or one whose
// name holds image, since an image never comes from a parameter; a label
// key with no domain prefix; an app whose provider is not its kind's; and
// an app whose name leaves no room for its provider's prefix in a
// namespace's 63 characters; an app whose name its provider's #AppName
// refuses; a kind with a definition and no record; and a kind that names
// creators where its provider has no login audience. #Check.reserved, every provider's own
// namespace, is what the root package must reserve as a name.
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
			"setsKinds":     {"web", "worker"},
			"setsAndQueues": {"worker"},
			"setsProviders": {"toy"},
			"byProvider":    {"web", "worker", "job", "dyno"},
			"none":          {},
			"defaults":      {"toy=web", "other=job"},
			"prefixes":      {"toy-"},
			"reserved":      {"toy"},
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
			name:     "misspelled provider on a kind",
			cue:      `cluster: kinds: bad: {provider: "tyo", ` + toyKind + `}`,
			messages: []string{`cluster.kinds.bad.`, `"tyo"`},
		},
		{
			name:     "misspelled key in a provider struct",
			cue:      `cluster: providers: toy: replicaz: 2`,
			messages: []string{`cluster.providers.toy.replicaz: field not allowed`},
		},
		{
			name:     "misspelled key in a kind's provider part",
			cue:      `cluster: kinds: web: providers: toy: sise: "small"`,
			messages: []string{`cluster.kinds.web.providers.toy.sise: field not allowed`},
		},
		{
			name:     "provider part under another provider",
			cue:      `cluster: kinds: bad: {provider: "other", ` + toyKind + `, providers: toy: size: "small"}`,
			messages: []string{`cluster.kinds.bad.providers.toy: field not allowed`},
		},
		{
			name:     "part of a kind of a provider with no #Kind",
			cue:      `cluster: kinds: dyno: providers: heroku: anything: 1`,
			messages: []string{`cluster.kinds.dyno.providers.heroku.anything: field not allowed`},
		},
		{
			name:     "two default kinds for one provider",
			cue:      `cluster: kinds: bad: {provider: "toy", default: true, ` + toyKind + `, providers: toy: size: "small"}`,
			messages: []string{`provider toy has 2 default kinds, bad and web: a provider has at most one`},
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
			name:     "two providers share an app kind type",
			cue:      `cluster: providers: heroku: platform: appKindType: {apiVersion: "toy.holos.run/v1alpha1", kind: "ToyKind", plural: "toykinds"}`,
			messages: []string{`providers heroku and toy share the app kind type toykinds.toy.holos.run`},
		},
		{
			name:     "kinds of two providers share a record API group",
			cue:      `cluster: kinds: bad: {provider: "heroku", description: "A bad kind.", definition: "bad", record: {apiVersion: "toy.holos.run/v1", kind: "Bad", plural: "bads"}}`,
			messages: []string{`providers heroku and toy share the API group toy.holos.run of their records or app kind types`},
		},
		{
			name:     "app kind type in another provider's record group",
			cue:      `cluster: providers: heroku: platform: appKindType: {apiVersion: "other.holos.run/v1", kind: "HerokuKind", plural: "herokukinds"}`,
			messages: []string{`providers heroku and other share the API group other.holos.run of their records or app kind types`},
		},
		{
			name:     "app name with no room for its provider's prefix",
			cue:      `bad: cluster.#App & {name: "a23456789-123456789-123456789-123456789-123456789-1234567890", org: "bank", creator: username: "jeff", kind: "web", provider: "toy"}`,
			messages: []string{`bad.name: invalid value "a23456789-123456789-123456789-123456789-123456789-1234567890" (does not satisfy strings.MaxRunes(59))`},
		},
		{
			name:     "parameter named namespace",
			cue:      `cluster: kinds: bad: {provider: "heroku", ` + toyKind + `, parameters: [{name: "namespace", type: "string", description: "The namespace."}]}`,
			messages: []string{`cluster.kinds.bad.parameters.0.name: invalid value "namespace" (out of bound !="namespace")`},
		},
		{
			name:     "parameter named root",
			cue:      `cluster: kinds: bad: {provider: "heroku", ` + toyKind + `, parameters: [{name: "root", type: "string", description: "The root."}]}`,
			messages: []string{`cluster.kinds.bad.parameters.0.name: invalid value "root" (out of bound !="root")`},
		},
		{
			name:     "parameter named for an image",
			cue:      `cluster: kinds: bad: {provider: "heroku", ` + toyKind + `, parameters: [{name: "baseImageRef", type: "string", description: "The image."}]}`,
			messages: []string{`cluster.kinds.bad.parameters.0.name: invalid value "baseImageRef" (out of bound !~"(?i)image")`},
		},
		{
			name:     "parameter named org",
			cue:      `cluster: kinds: bad: {provider: "heroku", ` + toyKind + `, parameters: [{name: "org", type: "string", description: "The org."}]}`,
			messages: []string{`cluster.kinds.bad.parameters.0.name: invalid value "org" (out of bound !="org")`},
		},
		{
			name:     "parameter named creator",
			cue:      `cluster: kinds: bad: {provider: "heroku", ` + toyKind + `, parameters: [{name: "creator", type: "string", description: "The creator."}]}`,
			messages: []string{`cluster.kinds.bad.parameters.0.name: invalid value "creator" (out of bound !="creator")`},
		},
		{
			name:     "provider label key without a domain prefix",
			cue:      `cluster: providers: toy: labels: sets: "true"`,
			messages: []string{`cluster.providers.toy.labels.sets: field not allowed`},
		},
		{
			name:     "kind label key without a domain prefix",
			cue:      `cluster: kinds: web: labels: sets: "true"`,
			messages: []string{`cluster.kinds.web.labels.sets: field not allowed`},
		},
		{
			name:     "app name its provider's #AppName refuses",
			cue:      `bad: cluster.#App & {name: "a23456789-123456789-123456", org: "bank", creator: username: "jeff", kind: "dyno", provider: "heroku"}`,
			messages: []string{`bad.name: invalid value "a23456789-123456789-123456" (does not satisfy strings.MaxRunes(25))`},
		},
		{
			name:     "kind with a definition and no record",
			cue:      `cluster: kinds: bad: {provider: "heroku", description: "A bad kind.", definition: "bad"}`,
			messages: []string{`cluster.kinds.bad.record: field is required but not present`},
		},
		{
			name:     "creators on a kind of a provider with no login audience",
			cue:      `cluster: kinds: bad: {provider: "other", description: "A bad kind.", creators: ["ci"]}`,
			messages: []string{`kind bad names creators, but its provider other has no login audience`},
		},
		{
			name:     "app whose provider is not its kind's",
			cue:      `bad: cluster.#App & {name: "bad", org: "bank", creator: username: "jeff", kind: "web", provider: "other"}`,
			messages: []string{`bad.provider: conflicting values "toy" and "other"`},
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
