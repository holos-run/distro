package rendertest

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// metaPackageExample is a copy of the module in which the example cluster takes the
// Holos API, actors and static sites from one call of the metapackage, as
// docs/packages.md and docs/static-sites.md say it. packages is CUE for the field
// packages of the call, or empty. With ownServer the cluster serves static sites with a
// program of its own: it names neither actors nor static-sites, and offers no capability.
func metaPackageExample(t *testing.T, packages string, ownServer bool) string {
	t.Helper()
	files := map[string]string{
		filepath.Join("cue.mod", "module.cue"): `module: "go.holos.run/distro/holos"
language: version: "v0.11.1"
deps: {
	"packages.holos.run/actors@v0": v:       "v0.5.0"
	"packages.holos.run/api@v0": v:          "v0.4.0"
	"packages.holos.run/artifacts@v0": v:    "v0.11.0"
	"packages.holos.run/static-sites@v0": v: "v0.4.0"
}
`,
		"metapackage-test.cue": `package holos

import "packages.holos.run/artifacts"

site: components: ["holos-api"]
site: registry: actors: {priority: "optional", after: "holos-api"}
site: registry: "static-sites": {priority: "optional", after: "actors"}

clusters: ` + exampleCluster + `: providers: holosAPI: {
	siteServer: artifacts.#MetaPackage.components.actors.platform.siteServer
	capabilities: "static-sites": (artifacts.#MetaPackage & {
		config: {
			clusterID: "` + exampleCluster + `"
			packages: actors: config: routes: uploads: hostnames: ["upload.` + exampleDomain + `"]
		}
	}).components."static-sites".platform.capabilities["static-sites"]
}
`,
		filepath.Join("components", "metapackage-test.cue"): `package holos

import "packages.holos.run/artifacts"

_Artifacts: {
	if HolosAPI.enabled {
		artifacts.#MetaPackage & {config: Packages.artifacts & {packages: {` + packages + `}}}
	}
}

if Takes["static-sites"] {
	KRO: artifacts.#MetaPackage.components."static-sites".platform.kro
}
`,
	}
	names := "\t\t\"holos-api\",\n\t\t\"actors\",\n\t\t\"static-sites\",\n"
	if ownServer {
		names = "\t\t\"holos-api\",\n"
		files["metapackage-test.cue"] = `package holos

site: components: ["holos-api"]
site: registry: actors: {priority: "optional", after: "holos-api"}
site: registry: "static-sites": {priority: "optional", after: "actors"}

clusters: ` + exampleCluster + `: providers: holosAPI: siteServer: {
	namespace:      "pages"
	serviceAccount: "pages-server"
	service:        "pages-gate"
	actorHosts: ["page-*"]
}
`
	}
	for component, pkg := range map[string]string{"holos-api": "api", "actors": "actors", "static-sites": "static-sites"} {
		dir := filepath.Join("components", component)
		files[filepath.Join(dir, "typemeta.yaml")] = "apiVersion: v1beta1\nkind: TaskSet\n"
		files[filepath.Join(dir, "typemeta.cue")] = "@extern(embed)\npackage holos\n\n_TypeMeta: _ @embed(file=typemeta.yaml)\nComponentAPIVersion: _TypeMeta.apiVersion\n"
		files[filepath.Join(dir, "component.cue")] = "package holos\n\nif Takes[\"" + component + "\"] {\n\tholos: spec: tasks: _Artifacts.taskSets.\"" + pkg + "\".spec.tasks\n}\n"
	}
	for name, edit := range map[string][2]string{
		"clusters.cue": {"\nclusters: " + exampleCluster + ": {\n\tsite: sites.coast\n\tcomponents: [\n", names},
		filepath.Join("pins", exampleCluster+".cue"): {"\npins: " + exampleCluster + ": {\n", "\tholosAPI: enabled: true\n"},
	} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		before, after, found := strings.Cut(string(data), edit[0])
		if !found {
			t.Fatalf("%s has no %q", name, edit[0])
		}
		files[name] = before + edit[0] + edit[1] + after
	}
	return module(t, files)
}

// artifactsExample is a copy of the module with the files of examples/artifacts and the
// two changes that docs/install-packages.md has a fork make by hand for tidepool-large.
// With broker it has the files of the guide's step for the broker too.
func artifactsExample(t *testing.T, broker bool) string {
	t.Helper()
	files := exampleOverlay(t, "artifacts")
	names, pins := "\t\t\"holos-api\",\n\t\t\"actors\",\n\t\t\"static-sites\",\n", "\tholosAPI: {enabled: true, impersonation: true}\n"
	if broker {
		names += "\t\t\"holos-broker\",\n"
		pins += "\tholosBroker: {\n\t\tversion: \"0.42.0\"\n\t\tdigest:  \"sha256:6a56e585be2d03caa890939773621577776f1712c75494a97a04c949a741e211\"\n\t}\n"
		files["packages-broker.cue"] = `package holos

clusters: "tidepool-large": {
	delegatedWrites: {
		enabled:  true
		issuer:   "https://console.holos.build"
		audience: "organizations/example-bank/clusters/tidepool-large"
	}
	broker: claimPolicy: {
		allowedDomains: ["example.com"]
		maxProjectsPerPerson: 3
		maxProjects:          10
	}
}
`
	}
	last := "\t\t\"console-project-root\",\n"
	for name, edit := range map[string][3]string{
		"clusters.cue": {"\nclusters: \"tidepool-large\": {\n", last, last + names},
		filepath.Join("pins", "tidepool-large.cue"): {"\npins: \"tidepool-large\": {\n", "", pins},
	} {
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		before, after, found := strings.Cut(string(data), edit[0])
		if !found || !strings.Contains(after, edit[1]) {
			t.Fatalf("%s has no %q with %q", name, edit[0], edit[1])
		}
		files[name] = before + edit[0] + strings.Replace(after, edit[1], edit[2], 1)
	}
	return module(t, files)
}

// TestPackageOff checks that one field in the call of the metapackage turns the
// package static-sites off: its component, Application, Capability and KRO's rights for
// it leave the render, with the cluster's lists as they were, and the other objects of
// these components stay as they are (docs/packages.md, Turn one package off).
//
// It checks too that the files of examples/artifacts render tidepool-large with the
// packages, as docs/install-packages.md says.
//
// It gets the packages from their registry. A site's own tests run in a tree that has
// its own cue.mod/, so they skip it.
func TestPackageOff(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	if site.cluster != "" {
		t.Skip("the site pins its own modules")
	}
	requireTools(t)
	if os.Getenv("CUE_REGISTRY") == "" {
		t.Setenv("CUE_REGISTRY", packageRegistry)
	}
	component := func(dir, name, out string) (string, error) {
		return run(dir, "holos", "render", "component", "./components/"+name,
			"-t", "clusterName="+exampleCluster, "-t", "holos_component_name="+name, "--write-to", out)
	}
	// render is every object of the components that name the package, by key.
	render := func(t *testing.T, packages string) map[string]string {
		t.Helper()
		dir, out := metaPackageExample(t, packages, false), t.TempDir()
		for _, name := range []string{"holos-api", "actors", "static-sites", "kro", "argocd-apps"} {
			if o, err := component(dir, name, out); err != nil {
				t.Fatalf("holos render component %s: %v:\n%s", name, err, o)
			}
		}
		objects := map[string]string{}
		for _, o := range decodeAll(t, out) {
			objects[objectKey(o)] = mustJSON(t, o)
		}
		return objects
	}

	// The files that docs/install-packages.md gives a reader render as they are.
	t.Run("the install guide", func(t *testing.T) {
		for _, broker := range []bool{false, true} {
			dir := artifactsExample(t, broker)
			for _, args := range [][]string{
				{"cue", "vet", "-c", "."},
				{"holos", "render", "platform", "--selector", "cluster=tidepool-large"},
			} {
				if o, err := run(dir, args...); err != nil {
					t.Fatalf("broker %t: %s: %v:\n%s", broker, strings.Join(args, " "), err, o)
				}
			}
			tree := filepath.Join(dir, "deploy", "clusters", "tidepool-large", "components")
			for name, want := range map[string]bool{"holos-api": true, "actors": true, "static-sites": true, "holos-broker": broker} {
				application := fileExists(filepath.Join(tree, "argocd-apps", "application-"+name+".yaml"))
				if component := fileExists(filepath.Join(tree, name)); component != want || application != want {
					t.Errorf("broker %t: the render has the component %s: %t, and its Application: %t, want %t", broker, name, component, application, want)
				}
			}

			// cert-manager signs nothing that no policy allows, and the program
			// does not start without its certificate.
			objects := decodeAll(t, tree)
			certificate := findKind(t, objects, "Certificate", "actors-storage-tls")
			policy := findKind(t, objects, "CertificateRequestPolicy", "actors-storage")
			if got, want := mustJSON(t, field(policy, "spec", "allowed")), mustJSON(t, map[string]any{
				"commonName": map[string]any{"required": true, "value": field(certificate, "spec", "commonName")},
				"dnsNames":   map[string]any{"required": true, "values": field(certificate, "spec", "dnsNames")},
				"isCA":       false,
			}); got != want {
				t.Errorf("broker %t: the policy of the certificate actors-storage-tls allows %s, want %s", broker, got, want)
			}
			if got, want := mustJSON(t, field(policy, "spec", "selector")), mustJSON(t, map[string]any{
				"issuerRef": field(certificate, "spec", "issuerRef"),
				"namespace": map[string]any{"matchNames": []any{meta(certificate)["namespace"]}},
			}); got != want {
				t.Errorf("broker %t: the policy of the certificate actors-storage-tls selects %s, want %s", broker, got, want)
			}
			// The program reads the key that lists the bucket under the name that it has
			// in RustFS's namespace.
			keys := map[string]bool{}
			for _, o := range ofKind(objects, "ExternalSecret") {
				if meta(o)["name"] == "rustfs-substrate-list" {
					keys[tstr(meta(o)["namespace"])] = true
				}
			}
			if !keys["rustfs"] || !keys["actors"] {
				t.Errorf("broker %t: the key that lists the bucket is in %v, want rustfs and actors", broker, keys)
			}
		}
	})

	// An upgrade of the package that forgets the pin stops, with what to set.
	t.Run("the install guide, broker with another pin", func(t *testing.T) {
		dir := artifactsExample(t, true)
		pins := filepath.Join(dir, "pins", "tidepool-large.cue")
		data, err := os.ReadFile(pins)
		if err != nil {
			t.Fatal(err)
		}
		for _, change := range [][2]string{
			{`version: "0.42.0"`, `version: "0.37.0"`},
			{"sha256:6a56e5", "sha256:55d649"},
		} {
			if !strings.Contains(string(data), change[0]) {
				t.Fatalf("no %s in %s", change[0], pins)
			}
			if err := os.WriteFile(pins, []byte(strings.Replace(string(data), change[0], change[1], 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			o, err := run(dir, "holos", "render", "component", "./components/holos-broker",
				"-t", "clusterName=tidepool-large", "-t", "holos_component_name=holos-broker", "--write-to", t.TempDir())
			if err == nil || !strings.Contains(o, "and the package installs v0.42.0") {
				t.Errorf("the render with %s: %v, want a refusal:\n%s", change[1], err, o)
			}
		}
	})

	t.Run("static-sites", func(t *testing.T) {
		on, off := render(t, ""), render(t, `"static-sites": enabled: false`)
		var gone, changed []string
		for key, o := range on {
			switch got, ok := off[key]; {
			case !ok:
				gone = append(gone, key)
			case got != o:
				changed = append(changed, key)
			}
		}
		for key := range off {
			if _, ok := on[key]; !ok {
				t.Errorf("%s is new", key)
			}
		}
		slices.Sort(gone)
		slices.Sort(changed)
		if len(gone) != 11 {
			t.Errorf("%d objects go, want 11: %s", len(gone), strings.Join(gone, ", "))
		}
		for _, key := range []string{"Application/static-sites", "Capability/static-sites", "ResourceGraphDefinition/static-sites"} {
			if !slices.Contains(gone, key) {
				t.Errorf("%s does not go: %s", key, strings.Join(gone, ", "))
			}
		}
		want := []string{"ClusterRole/kro:children", "ValidatingAdmissionPolicy/kro-child-guard", "ValidatingAdmissionPolicy/kro-crd-guard"}
		if !slices.Equal(changed, want) {
			t.Errorf("changed: %s, want %s", strings.Join(changed, ", "), strings.Join(want, ", "))
		}
	})

	// A cluster with a server of its own takes only the Holos API from the call.
	t.Run("own server", func(t *testing.T) {
		dir, out := metaPackageExample(t, "", true), t.TempDir()
		for _, name := range []string{"holos-api", "kro", "argocd-apps"} {
			if o, err := component(dir, name, out); err != nil {
				t.Errorf("holos render component %s: %v:\n%s", name, err, o)
			}
		}
	})

	t.Run("actors alone", func(t *testing.T) {
		out, err := component(metaPackageExample(t, "actors: enabled: false", false), "static-sites", t.TempDir())
		// The packages artifacts and static-sites both refuse it, each in its words.
		if err == nil || !regexp.MustCompile(`static-sites needs (actors|the package packages\.holos\.run/actors)`).MatchString(out) {
			t.Errorf("the render with actors off and static-sites on: %v, want a refusal:\n%s", err, out)
		}
	})
}
