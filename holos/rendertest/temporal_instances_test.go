package rendertest

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// temporalForProjects are the Temporal instances for projects, the components
// that render them and the names of what they render (Temporals,
// components/temporal.cue).
var temporalForProjects = []string{"temporal-test", "temporal-production"}

// temporalProjectsPin is a pin of an instance for projects, whose digests are
// no image's: only the render reads it.
func temporalProjectsPin(field, server string) string {
	digest := "sha256:" + strings.Repeat("a", 64)
	return fmt.Sprintf(`
pins: marina: %s: {
	chart: "1.8.0", version: "1.33.0", server: %q, ui: "2.58.1"
	digests: {server: %q, adminTools: %q, ui: %q}
	postgresql: "18.6-system-trixie"
}
`, field, server, digest, digest, digest)
}

// temporalProjectsFiles are marina's files with names among its components and
// each of pins, the fields' servers, set.
func temporalProjectsFiles(t *testing.T, names []string, pins map[string]string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	const list = "clusters: marina: {\n\tsite: sites.garage\n"
	at := strings.Index(string(data), list)
	if at < 0 {
		t.Fatal("clusters.cue has no marina; update the test")
	}
	added := ""
	for _, n := range names {
		added += fmt.Sprintf("\t\t%q,\n", n)
	}
	files := map[string]string{
		"clusters.cue": string(data[:at]) + strings.Replace(string(data[at:]), "\tcomponents: [\n", "\tcomponents: [\n"+added, 1),
	}
	pin := "package pins\n"
	for field, server := range pins {
		pin += temporalProjectsPin(field, server)
	}
	files[filepath.Join("pins", "marina_temporal_instances.cue")] = pin
	return files
}

// temporalIdentity is what tells an instance's tokens, objects and hosts from
// another's.
type temporalIdentity struct {
	namespace, audience, attribute string
	clients, hosts, databases      []string
}

func readTemporalIdentity(t *testing.T, id string, objects []map[string]any) temporalIdentity {
	t.Helper()
	var got temporalIdentity
	namespaces := map[string]bool{}
	for _, o := range objects {
		if ns := tstr(meta(o)["namespace"]); ns != "" && o["kind"] != "ReferenceGrant" {
			namespaces[ns] = true
		}
		switch o["kind"] {
		case "Client":
			got.clients = append(got.clients, tstr(tdig(o, "spec", "clientId")))
			if a := strs(tdig(o, "spec", "audiences")); !slices.Equal(a, []string{id}) {
				t.Errorf("%s: Client %v has the audiences %v, want its own instance's alone", id, meta(o)["name"], a)
			}
			claims, _ := tdig(o, "spec", "userAttributeClaims").([]any)
			for _, c := range claims {
				if a := tstr(tdig(c, "attribute")); a != id+"-permissions" {
					t.Errorf("%s: Client %v reads the attribute %q", id, meta(o)["name"], a)
				}
			}
		case "GroupAttribute":
			got.attribute = tstr(tdig(o, "spec", "key"))
		case "HTTPRoute", "GRPCRoute":
			got.hosts = append(got.hosts, strs(tdig(o, "spec", "hostnames"))...)
		case "Cluster":
			got.databases = append(got.databases, tstr(meta(o)["name"]))
		case "ConfigMap":
			if m := regexp.MustCompile(`(?m)^\s*audience: (\S+)$`).FindStringSubmatch(fmt.Sprint(o["data"])); m != nil {
				got.audience = m[1]
			}
		}
	}
	if len(namespaces) != 1 {
		t.Errorf("%s: its objects are in the namespaces %v, want one", id, namespaces)
	}
	for n := range namespaces {
		got.namespace = n
	}
	return got
}

// containerEnv is the value of the environment variable name of a Deployment's
// first container, and whether it has one.
func containerEnv(o map[string]any, name string) (string, bool) {
	containers, _ := tdig(o, "spec", "template", "spec", "containers").([]any)
	if len(containers) == 0 {
		return "", false
	}
	env, _ := tdig(containers[0], "env").([]any)
	for _, e := range env {
		if tstr(tdig(e, "name")) == name {
			return tstr(tdig(e, "value")), true
		}
	}
	return "", false
}

// TestTemporalInstances renders, in a copy of the module, a cluster that names
// the test and the production Temporal beside its system one, and checks that
// the three share no name, host, client, audience, attribute or database, so a
// token for one is refused by the others; that the system one is as it is in
// the committed render; that the frontend of an instance for projects, and
// nothing else, knows the issuers of workers' and apps' tokens; and that it
// reserves little. It checks too what cue vet refuses, and that a cluster that
// names one and no temporal renders it.
//
// images/temporal-server's TestInstancesRefuseEachOther checks the server's
// side of each pair, with tokens.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestTemporalInstances(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	const good = "1.33.0-holos.1"
	both := map[string]string{"temporalTest": good, "temporalProduction": good}

	for _, tc := range []struct {
		name  string
		names []string
		pins  map[string]string
		want  string
	}{
		{"no pin", []string{"temporal-test"}, nil, "marina names temporal-test but sets no pins.temporalTest"},
		{"the other one's pin", []string{"temporal-production"}, map[string]string{"temporalTest": good}, "marina names temporal-production but sets no pins.temporalProduction"},
		{"an older server", []string{"temporal-test"}, map[string]string{"temporalTest": "1.32.2-holos.2"}, "marina names temporal-test with the server 1.32.2-holos.2, which knows one issuer of tokens"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, temporalProjectsFiles(t, tc.names, tc.pins)), "cue", "vet", ".")
			if err == nil {
				t.Fatal("cue vet passes; want a refusal")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("cue vet says:\n%s\nwant %q", out, tc.want)
			}
		})
	}

	t.Run("three instances", func(t *testing.T) {
		t.Parallel()
		dir := module(t, temporalProjectsFiles(t, temporalForProjects, both))
		if out, err := run(dir, "cue", "vet", "."); err != nil {
			t.Fatalf("cue vet: %v:\n%s", err, out)
		}
		rendered := filepath.Join(dir, "rendered", "clusters", temporalSystemCluster, "components")
		seen := map[string]string{}
		for _, id := range append([]string{temporalSystem}, temporalForProjects...) {
			component, args := id, []string{"-t", "temporalInstance=" + strings.TrimPrefix(id, "temporal-")}
			if id == temporalSystem {
				component, args = "temporal", nil
			}
			args = append([]string{"holos", "render", "component", "./components/temporal",
				"-t", "clusterName=" + temporalSystemCluster, "-t", "holos_component_name=" + component, "--write-to", "rendered"}, args...)
			if out, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
			}
			objects := decodeAll(t, filepath.Join(rendered, component))
			got := readTemporalIdentity(t, id, objects)
			for what, values := range map[string][]string{
				"namespace": {got.namespace}, "audience": {got.audience}, "attribute": {got.attribute},
				"client": got.clients, "host": got.hosts, "database": got.databases,
			} {
				if len(values) == 0 || slices.Contains(values, "") {
					t.Errorf("%s has no %s", id, what)
				}
				for _, v := range values {
					if by, ok := seen[what+" "+v]; ok {
						t.Errorf("%s and %s share the %s %s", by, id, what, v)
					}
					seen[what+" "+v] = id
				}
			}
			if got.audience != id || got.namespace != id {
				t.Errorf("%s checks the audience %q in the namespace %q, want its own name for both", id, got.audience, got.namespace)
			}
			if id == temporalSystem {
				sameTree(t, filepath.Join("..", "deploy", "clusters", temporalSystemCluster, "components", "temporal"), filepath.Join(rendered, "temporal"))
				continue
			}
			checkTemporalForProjects(t, id, objects)
		}

		// The rest of the platform knows the two: the gateway's hosts are
		// checked by their routes above, and the start page lists the UIs.
		if out, err := run(dir, "holos", "render", "component", "./components/start",
			"-t", "clusterName="+temporalSystemCluster, "-t", "holos_component_name=start", "--write-to", "rendered"); err != nil {
			t.Fatalf("the start page: %v:\n%s", err, out)
		}
		page, err := os.ReadFile(filepath.Join(rendered, "start", "configmap-start.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range temporalForProjects {
			if !strings.Contains(string(page), "https://"+id+"."+temporalSystemCluster+".bank.internal") {
				t.Errorf("the start page does not list %s", id)
			}
			if strings.Contains(string(page), id+"-grpc.") {
				t.Errorf("the start page lists %s's gRPC, which is no page", id)
			}
		}
	})
}

// checkTemporalForProjects checks what only an instance for projects has.
func checkTemporalForProjects(t *testing.T, id string, objects []map[string]any) {
	t.Helper()
	if jobs := ofKind(objects, "Job"); len(jobs) != 1 || !strings.HasPrefix(tstr(meta(jobs[0])["name"]), id+"-schema-") {
		t.Errorf("%s has %d Jobs, want the schema's alone: it has no Temporal namespace yet", id, len(jobs))
	}
	for _, o := range ofKind(objects, "Deployment") {
		name := tstr(meta(o)["name"])
		value, ok := containerEnv(o, "HOLOS_TOKEN_ISSUERS")
		if ok != (name == id+"-frontend") {
			t.Errorf("%s: Deployment %s knows the issuers: %v, want the frontend alone", id, name, ok)
		}
		containers, _ := tdig(o, "spec", "template", "spec", "containers").([]any)
		for _, c := range containers {
			if cpu := tstr(tdig(c, "resources", "requests", "cpu")); cpu != "20m" && cpu != "10m" {
				t.Errorf("%s: Deployment %s reserves %q of CPU, want 20m or less", id, name, cpu)
			}
		}
		if !ok {
			continue
		}
		var issuers []struct{ Issuer, Kind, JWKS, TokenFile, CAFile string }
		if err := json.Unmarshal([]byte(value), &issuers); err != nil {
			t.Fatalf("%s: HOLOS_TOKEN_ISSUERS: %v", id, err)
		}
		mounts, _ := tdig(containers[0], "volumeMounts").([]any)
		dir := ""
		for _, m := range mounts {
			if tstr(tdig(m, "name")) == "token-issuers" {
				dir = tstr(tdig(m, "mountPath")) + "/"
			}
		}
		paths := projectedPaths(o, "token-issuers")
		var kinds []string
		for _, i := range issuers {
			kinds = append(kinds, i.Kind)
			for _, f := range []string{i.TokenFile, i.CAFile} {
				if f != "" && (dir == "" || !slices.Contains(paths, strings.TrimPrefix(f, dir))) {
					t.Errorf("%s: the issuer %s reads %s, which the volume does not have: %v in %q", id, i.Issuer, f, paths, dir)
				}
			}
			if (i.TokenFile != "") != (i.Kind == "kubernetes") {
				t.Errorf("%s: the issuer %s is sent the token %q, want the pod's own for the API server alone", id, i.Issuer, i.TokenFile)
			}
		}
		if want := []string{"permissions", "kubernetes", "actor"}; !slices.Equal(kinds, want) {
			t.Errorf("%s: the issuers are of the kinds %v, want %v", id, kinds, want)
		}
	}
}

// projectedPaths are the files of a Deployment's projected volume name.
func projectedPaths(o map[string]any, name string) []string {
	var paths []string
	volumes, _ := tdig(o, "spec", "template", "spec", "volumes").([]any)
	for _, v := range volumes {
		if tstr(tdig(v, "name")) != name {
			continue
		}
		sources, _ := tdig(v, "projected", "sources").([]any)
		for _, s := range sources {
			items, _ := tdig(s, "configMap", "items").([]any)
			for _, i := range items {
				paths = append(paths, tstr(tdig(i, "path")))
			}
			for _, k := range []string{"serviceAccountToken", "clusterTrustBundle"} {
				if p := tstr(tdig(s, k, "path")); p != "" {
					paths = append(paths, p)
				}
			}
		}
	}
	return paths
}

// sameTree checks that the files of got are those of want, byte for byte.
func sameTree(t *testing.T, want, got string) {
	t.Helper()
	read := func(root string) map[string]string {
		files := map[string]string{}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			rel, _ := filepath.Rel(root, path)
			files[rel] = string(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return files
	}
	w, g := read(want), read(got)
	for name := range w {
		if g[name] != w[name] {
			t.Errorf("%s differs from the committed render's", name)
		}
	}
	for name := range g {
		if _, ok := w[name]; !ok {
			t.Errorf("%s is not in the committed render", name)
		}
	}
}

// TestTemporalInstancesNotTaken checks the committed render of every cluster
// that names neither instance for projects: nothing in it has their names, so
// such a cluster renders what it did before there were any.
func TestTemporalInstancesNotTaken(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components"))
	if err != nil {
		t.Fatal(err)
	}
	if len(clusters) == 0 {
		t.Fatal("no cluster is rendered")
	}
	for _, components := range clusters {
		for _, id := range temporalForProjects {
			if dirExists(filepath.Join(components, id)) {
				continue
			}
			err := filepath.WalkDir(components, func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				data, err := os.ReadFile(path)
				if strings.Contains(string(data), id) {
					t.Errorf("%s names %s, which the cluster does not take", path, id)
				}
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}
