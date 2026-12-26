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
func temporalProjectsPin(cluster, field, server string) string {
	digest := "sha256:" + strings.Repeat("a", 64)
	return fmt.Sprintf(`
pins: %s: %s: {
	chart: "1.8.0", version: "1.33.0", server: %q, ui: "2.58.1"
	digests: {server: %q, adminTools: %q, ui: %q}
	postgresql: "18.6-system-trixie"
}
`, cluster, field, server, digest, digest, digest)
}

// temporalProjectsFiles are the module's files with names among cluster's
// components and each of pins, the fields' servers, set.
func temporalProjectsFiles(t *testing.T, cluster string, names []string, pins map[string]string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	list := "clusters: " + cluster + ": {\n\tsite: sites."
	at := strings.Index(string(data), list)
	if at < 0 {
		t.Fatal("clusters.cue has no " + cluster + "; update the test")
	}
	added := ""
	for _, n := range names {
		added += fmt.Sprintf("\t\t%q,\n", n)
	}
	// The names and the pins that the cluster has already are taken out first,
	// so names and pins are all it has.
	head, rest := string(data[:at]), string(data[at:])
	end := strings.Index(rest, "\n}\n")
	if end < 0 {
		t.Fatal("clusters.cue: " + cluster + " does not end; update the test")
	}
	own, tail := rest[:end], rest[end:]
	for _, n := range temporalForProjects {
		own = strings.Replace(own, fmt.Sprintf("\t\t%q,\n", n), "", 1)
	}
	files := map[string]string{
		"clusters.cue": head + strings.Replace(own, "\tcomponents: [\n", "\tcomponents: [\n"+added, 1) + tail,
	}
	pinned := filepath.Join("pins", cluster+".cue")
	data, err = os.ReadFile(filepath.Join("..", pinned))
	if err != nil {
		t.Fatal(err)
	}
	files[pinned] = regexp.MustCompile(`(?ms)^\ttemporal(Test|Production): \{\n.*?^\t\}\n`).ReplaceAllString(string(data), "")
	pin := "package pins\n"
	for field, server := range pins {
		pin += temporalProjectsPin(cluster, field, server)
	}
	files[filepath.Join("pins", "temporal_instances.cue")] = pin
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
		// The right to read the backup's keys is given where the store has them.
		if ns := tstr(meta(o)["namespace"]); ns != "" && o["kind"] != "ReferenceGrant" &&
			!(ns == "data-store" && (o["kind"] == "Role" || o["kind"] == "RoleBinding")) {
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
// names one and no temporal renders it, with Agent Substrate or without it.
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
		{"a server of another release", []string{"temporal-test"}, map[string]string{"temporalTest": "1.33.1-holos.1"}, "the server 1.33.1-holos.1 and the version 1.33.0, which must be one release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, temporalProjectsFiles(t, temporalSystemCluster, tc.names, tc.pins)), "cue", "vet", ".")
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
		dir := module(t, temporalProjectsFiles(t, temporalSystemCluster, temporalForProjects, both))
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
			checkTemporalForProjects(t, id, objects, true)
			checkTemporalBackup(t, id, objects)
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

	// tidepool takes no temporal, and in the second case no Agent Substrate.
	for name, substrate := range map[string]bool{"no temporal": true, "no temporal and no Agent Substrate": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const cluster, id = "tidepool", "temporal-test"
			files := temporalProjectsFiles(t, cluster, []string{id}, map[string]string{"temporalTest": good})
			if !substrate {
				at := strings.Index(files["clusters.cue"], "clusters: "+cluster+": {")
				rest := files["clusters.cue"][at:]
				for _, c := range []string{"\t\t\"substrate\",\n", "\t\t\"substrate-shim\",\n"} {
					rest = strings.Replace(rest, c, "", 1)
				}
				files["clusters.cue"] = files["clusters.cue"][:at] + rest
			}
			dir := module(t, files)
			if out, err := run(dir, "holos", "render", "component", "./components/temporal", "-t", "clusterName="+cluster,
				"-t", "holos_component_name="+id, "-t", "temporalInstance=test", "--write-to", "rendered"); err != nil {
				t.Fatalf("holos render component: %v:\n%s", err, out)
			}
			objects := decodeAll(t, filepath.Join(dir, "rendered", "clusters", cluster, "components", id))
			if got := readTemporalIdentity(t, id, objects); got.audience != id || got.namespace != id {
				t.Errorf("%s checks the audience %q in the namespace %q, want its own name for both", id, got.audience, got.namespace)
			}
			checkTemporalForProjects(t, id, objects, substrate)
			// tidepool takes no barman-cloud and no kube-prometheus-stack.
			for _, kind := range []string{"ObjectStore", "ScheduledBackup", "PrometheusRule", "ServiceMonitor"} {
				if n := len(ofKind(objects, kind)); n != 0 {
					t.Errorf("%s has %d of %s on a cluster that takes neither the plugin nor the monitoring", id, n, kind)
				}
			}
			if v := tdig(ofKind(objects, "Cluster")[0], "spec", "plugins"); v != nil {
				t.Errorf("%s: the Cluster names the plugins %v, which the cluster does not take", id, v)
			}
		})
	}
}

// checkTemporalBackup checks that the database of an instance is backed up to
// a bucket and under a name of its own, with a key it may read.
func checkTemporalBackup(t *testing.T, id string, objects []map[string]any) {
	t.Helper()
	const plugin = "barman-cloud.cloudnative-pg.io"
	db := ofKind(objects, "Cluster")[0]
	name := tstr(meta(db)["name"])
	store := findKind(t, objects, "ObjectStore", id+"-db")
	if p := tstr(tdig(store, "spec", "configuration", "destinationPath")); p != "s3://"+id+"-backups/" {
		t.Errorf("%s: its backups go to %q, want its own bucket", id, p)
	}
	keys := tstr(tdig(store, "spec", "configuration", "s3Credentials", "accessKeyId", "name"))
	findKind(t, objects, "ExternalSecret", keys)
	plugins, _ := tdig(db, "spec", "plugins").([]any)
	if len(plugins) != 1 {
		t.Fatalf("%s: the Cluster has the plugins %v, want the backup's", id, plugins)
	}
	for path, want := range map[string]string{"name": plugin, "barmanObjectName": id + "-db", "serverName": name} {
		got := tstr(tdig(plugins[0], path))
		if path != "name" {
			got = tstr(tdig(plugins[0], "parameters", path))
		}
		if got != want {
			t.Errorf("%s: the plugin's %s is %q, want %q", id, path, got, want)
		}
	}
	if tdig(plugins[0], "isWALArchiver") != true {
		t.Errorf("%s: the plugin does not archive the log", id)
	}
	backup := findKind(t, objects, "ScheduledBackup", name)
	if tstr(tdig(backup, "spec", "cluster", "name")) != name || tdig(backup, "spec", "immediate") != true {
		t.Errorf("%s: the ScheduledBackup is %v, want one of %s that starts at once", id, backup["spec"], name)
	}
	// What a sync must never take away.
	for _, o := range []map[string]any{db, store} {
		if a := tstr(tdig(o, "metadata", "annotations", "argocd.argoproj.io/sync-options")); a != "Prune=false,Delete=false" {
			t.Errorf("%s: %v has the sync options %q", id, o["kind"], a)
		}
	}
	var alerts []string
	for _, r := range ofKind(objects, "PrometheusRule") {
		groups, _ := tdig(r, "spec", "groups").([]any)
		for _, g := range groups {
			rules, _ := tdig(g, "rules").([]any)
			for _, a := range rules {
				alerts = append(alerts, tstr(tdig(a, "alert")))
				if !strings.Contains(tstr(tdig(a, "expr")), `namespace="`+id+`"`) {
					t.Errorf("%s: the alert %v does not name its namespace", id, tdig(a, "alert"))
				}
			}
		}
	}
	if want := []string{"TemporalDown", "TemporalRefusesWork", "TemporalDatabaseNearlyFull", "BackupOld", "BackupLogNotArchived"}; !slices.Equal(alerts, want) {
		t.Errorf("%s has the alerts %v, want %v", id, alerts, want)
	}
}

// TestTemporalRestore renders the restore that holos/README.md, Restoring a
// Temporal, tells of: a second generation of the database, made from the first
// one's backup at a moment, to which the server moves. It checks too the
// settings that cue vet refuses.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestTemporalRestore(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	const id, moment = "temporal-test", "2026-12-24T18:30:00Z"
	files := func(t *testing.T, cluster, settings string) map[string]string {
		f := temporalProjectsFiles(t, cluster, []string{id}, map[string]string{"temporalTest": "1.33.0-holos.1"})
		f["temporal_restore.cue"] = fmt.Sprintf("package holos\n\nclusters: %s: temporal: databases: test: {%s}\n", cluster, settings)
		return f
	}
	for _, tc := range []struct{ name, cluster, settings, want string }{
		{"no restore", temporalSystemCluster, "generation: 2", "sets Temporal's test database to generation 2 with no restore"},
		{"from itself", temporalSystemCluster, "generation: 2, restore: generation: 2", "generation 2, from generation 2, which is not an older one"},
		{"into the first", temporalSystemCluster, "restore: generation: 1", "into generation 1, the first"},
		{"no backup", "tidepool", "generation: 2, restore: generation: 1", "does not name barman-cloud"},
		{"a moment with no zone", temporalSystemCluster, `generation: 2, restore: {generation: 1, moment: "2026-12-24 18:30:00"}`, "moment"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, files(t, tc.cluster, tc.settings)), "cue", "vet", ".")
			if err == nil {
				t.Fatal("cue vet passes; want a refusal")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("cue vet says:\n%s\nwant %q", out, tc.want)
			}
		})
	}
	t.Run("a second generation", func(t *testing.T) {
		t.Parallel()
		dir := module(t, files(t, temporalSystemCluster, fmt.Sprintf("generation: 2, restore: {generation: 1, moment: %q}", moment)))
		if out, err := run(dir, "holos", "render", "component", "./components/temporal", "-t", "clusterName="+temporalSystemCluster,
			"-t", "holos_component_name="+id, "-t", "temporalInstance=test", "--write-to", "rendered"); err != nil {
			t.Fatalf("holos render component: %v:\n%s", err, out)
		}
		objects := decodeAll(t, filepath.Join(dir, "rendered", "clusters", temporalSystemCluster, "components", id))
		checkTemporalBackup(t, id, objects)
		db := findKind(t, objects, "Cluster", id+"-db-2")
		if tdig(db, "spec", "bootstrap", "initdb") != nil {
			t.Error("the restored database starts empty")
		}
		if got := tstr(tdig(db, "spec", "bootstrap", "recovery", "recoveryTarget", "targetTime")); got != moment {
			t.Errorf("the database goes back to %q, want %q", got, moment)
		}
		sources, _ := tdig(db, "spec", "externalClusters").([]any)
		if len(sources) != 1 || tstr(tdig(sources[0], "name")) != tstr(tdig(db, "spec", "bootstrap", "recovery", "source")) ||
			tstr(tdig(sources[0], "plugin", "parameters", "serverName")) != id+"-db" {
			t.Errorf("the database is made from %v, want the first generation's backup", sources)
		}
		if got := tstr(tdig(findKind(t, objects, "Database", "temporal-visibility-2"), "spec", "cluster", "name")); got != id+"-db-2" {
			t.Errorf("the visibility store's Database is in %q", got)
		}
		if config := fmt.Sprint(findKind(t, objects, "ConfigMap", id+"-config")["data"]); strings.Contains(config, id+"-db-rw") || !strings.Contains(config, id+"-db-2-rw") {
			t.Error("the server does not read the second generation alone")
		}
	})
}

// checkTemporalForProjects checks, on a cluster with Agent Substrate or without
// it, what only an instance for projects has.
func checkTemporalForProjects(t *testing.T, id string, objects []map[string]any, substrate bool) {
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
			// The realm's certificate is a public one on marina, so a file of
			// roots for it would refuse it.
			if (i.CAFile == "") != (i.Kind == "permissions") {
				t.Errorf("%s: the issuer %s is checked with the roots %q, want the server's own for the realm alone", id, i.Issuer, i.CAFile)
			}
		}
		want := []string{"permissions", "kubernetes"}
		if substrate {
			want = append(want, "actor")
		}
		if !slices.Equal(kinds, want) {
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
// that names neither instance for projects: nothing in it has their names.
// CI's Render job checks that the committed render is what the CUE renders.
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
