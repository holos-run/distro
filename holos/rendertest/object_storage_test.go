package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dataStore is the store of projects' data, its namespace and the name of its
// component (components/object-storage.cue).
const dataStore = "data-store"

// TestDataStore checks the committed render of each cluster with a store of projects'
// data: that it is apart from the store of Quay and Agent Substrate, that a sync
// never takes its volume away, that its web console is off and no route leads to it,
// that its alerts come before the volume is full, and that each database's backup
// goes to it, with keys that open its own bucket.
func TestDataStore(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", dataStore))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no cluster renders data-store")
	}
	backedUp := false
	for _, dir := range dirs {
		components := filepath.Dir(dir)
		t.Run(filepath.Base(filepath.Dir(components)), func(t *testing.T) {
			objects := decodeAll(t, dir)
			for _, o := range objects {
				if ns := tstr(meta(o)["namespace"]); o["kind"] != "Namespace" && ns != dataStore {
					t.Errorf("%s is in the namespace %q", objectKey(o), ns)
				}
				if strings.HasSuffix(tstr(o["kind"]), "Route") {
					t.Errorf("%s leads to the store", objectKey(o))
				}
			}
			volume := findKind(t, objects, "PersistentVolumeClaim", dataStore+"-data")
			if a := tstr(tdig(volume, "metadata", "annotations", "argocd.argoproj.io/sync-options")); a != "Prune=false,Delete=false" {
				t.Errorf("the volume has the sync options %q", a)
			}
			if v := tstr(tdig(findKind(t, objects, "ConfigMap", dataStore+"-config"), "data", "RUSTFS_CONSOLE_ENABLE")); v != "false" {
				t.Errorf("RUSTFS_CONSOLE_ENABLE is %q", v)
			}
			var alerts []string
			for _, r := range ofKind(objects, "PrometheusRule") {
				groups, _ := tdig(r, "spec", "groups").([]any)
				for _, g := range groups {
					rules, _ := tdig(g, "rules").([]any)
					for _, a := range rules {
						alerts = append(alerts, tstr(tdig(a, "alert")))
						if !strings.Contains(tstr(tdig(a, "expr")), `persistentvolumeclaim="`+tstr(meta(volume)["name"])+`"`) {
							t.Errorf("the alert %v does not read the store's volume", tdig(a, "alert"))
						}
					}
				}
			}
			if got := strings.Join(alerts, " "); got != "DataStoreFilling DataStoreNearlyFull DataStoreDown" {
				t.Errorf("the alerts are %q", got)
			}

			// Each database that is backed up, on a cluster that has one.
			service := tstr(meta(ofKind(objects, "Service")[0])["name"])
			all, err := filepath.Glob(filepath.Join(components, "*", "objectstore-*.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			script := ""
			if len(all) > 0 {
				backedUp = true
				script = tstr(tdig(findKind(t, objects, "ConfigMap", dataStore+"-register"), "data", "register.sh"))
			}
			for _, file := range all {
				beside := decodeAll(t, filepath.Dir(file))
				for _, store := range ofKind(beside, "ObjectStore") {
					bucket := strings.Trim(strings.TrimPrefix(tstr(tdig(store, "spec", "configuration", "destinationPath")), "s3:"), "/")
					if e := tstr(tdig(store, "spec", "configuration", "endpointURL")); e != "http://"+service+"."+dataStore+".svc.cluster.local:9000" {
						t.Errorf("%s is at %q, want the store of projects' data", file, e)
					}
					keys := tstr(tdig(store, "spec", "configuration", "s3Credentials", "secretAccessKey", "name"))
					if keys != "bucket-"+bucket {
						t.Errorf("%s has the keys %q for the bucket %q", file, keys, bucket)
					}
					findKind(t, objects, "ExternalSecret", keys)
					if !strings.Contains(script, "\nregister "+bucket+" ") {
						t.Errorf("the Job does not register the bucket %q", bucket)
					}
				}
			}

			// The platform's own store holds no backup.
			for _, o := range decodeAll(t, filepath.Join(components, "rustfs")) {
				if strings.Contains(tstr(meta(o)["name"]), "backup") {
					t.Errorf("rustfs has %s", objectKey(o))
				}
			}
		})
	}
	if !backedUp {
		t.Error("no cluster backs up a database")
	}
}

// TestObjectStorageSettings checks, in a copy of the module, what cue vet refuses
// of a cluster's object storage, of which the render warns, and that a backup goes to
// a store outside the cluster when the cluster names one.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestObjectStorageSettings(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	const outside = `objectStorage: backups: {endpoint: "https://s3.us-west-2.amazonaws.com", region: "us-west-2"}`
	set := func(cluster, settings string) map[string]string {
		return map[string]string{"object_storage.cue": "package holos\n\nclusters: " + cluster + ": {" + settings + "}\n"}
	}
	read := func(path string) string {
		data, err := os.ReadFile(filepath.Join("..", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	pins := read(filepath.Join("pins", "marina.cue"))
	at := strings.Index(pins, "\tdataStore: {\n")
	if at < 0 {
		t.Fatal("pins/marina.cue has no dataStore block")
	}
	block := pins[at : at+strings.Index(pins[at:], "\n\t}\n")+len("\n\t}\n")]
	clusters := read("clusters.cue")
	if !strings.Contains(clusters, "\t\t\"data-store\",\n") {
		t.Fatal("no cluster names data-store")
	}
	for _, tc := range []struct {
		name, want string
		files      map[string]string
	}{
		{"production in its own store", "is a production cluster and keeps its backups in its own data-store", set("marina", "production: true")},
		{"production, by plain HTTP", "endpoint", set("marina", `production: true, objectStorage: backups: {endpoint: "http://s3.example.com", region: "x"}`)},
		{"production, in the cluster by another name", "endpoint", set("marina", `production: true, objectStorage: backups: {endpoint: "https://data-store-svc.data-store.svc:9000", region: "x"}`)},
		{"no pin", "sets no pins.dataStore", map[string]string{filepath.Join("pins", "marina.cue"): strings.Replace(pins, block, "", 1)}},
		{"nowhere for a backup", "has nowhere to keep a backup", map[string]string{"clusters.cue": strings.Replace(clusters, "\t\t\"data-store\",\n", "", 1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, tc.files), "cue", "vet", ".")
			if err == nil {
				t.Fatal("cue vet passes; want a refusal")
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("cue vet says:\n%s\nwant %q", out, tc.want)
			}
		})
	}
	const warning = "marina keeps its backups in the cluster itself"
	warnings := func(t *testing.T, dir string) string {
		out, err := run(dir, "cue", "export", ".", "--out", "text", "-e", `strings.Join(Warnings, "\n")`)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	t.Run("a development cluster", func(t *testing.T) {
		t.Parallel()
		if out := warnings(t, module(t, nil)); !strings.Contains(out, warning) {
			t.Errorf("the render warns %q, want %q", out, warning)
		}
	})
	t.Run("production with a store outside", func(t *testing.T) {
		t.Parallel()
		dir := module(t, set("marina", "production: true, "+outside))
		if out, err := run(dir, "cue", "vet", "."); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if out := warnings(t, dir); strings.Contains(out, warning) {
			t.Errorf("the render warns %q", out)
		}
		for component, args := range map[string][]string{
			"temporal-test": {"./components/temporal", "-t", "temporalInstance=test"},
			dataStore:       {"./components/data-store"},
		} {
			args = append([]string{"holos", "render", "component"}, append(args, "-t", "clusterName=marina", "-t", "holos_component_name="+component, "--write-to", "rendered")...)
			if out, err := run(dir, args...); err != nil {
				t.Fatalf("holos render component %s: %v:\n%s", component, err, out)
			}
		}
		rendered := filepath.Join(dir, "rendered", "clusters", "marina", "components")
		objects := decodeAll(t, filepath.Join(rendered, "temporal-test"))
		store := ofKind(objects, "ObjectStore")[0]
		for path, want := range map[string]string{"endpointURL": "https://s3.us-west-2.amazonaws.com", "s3AddressingStyle": "virtual"} {
			if got := tstr(tdig(store, "spec", "configuration", path)); got != want {
				t.Errorf("the backup's %s is %q, want %q", path, got, want)
			}
		}
		if ns := tstr(tdig(findKind(t, objects, "SecretStore", "backup-store"), "spec", "provider", "kubernetes", "remoteNamespace")); ns != "seabank-prj-platform" {
			t.Errorf("the keys come from the namespace %q, want the platform's management namespace", ns)
		}
		// The store for buckets stays, with no backup in it.
		for _, o := range decodeAll(t, filepath.Join(rendered, dataStore)) {
			if o["kind"] == "Job" || strings.HasPrefix(tstr(meta(o)["name"]), "bucket-") {
				t.Errorf("data-store has %s", objectKey(o))
			}
		}
	})
}
