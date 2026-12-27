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
// and that its alerts come before the volume is full.
func TestDataStore(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", dataStore))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no cluster renders data-store")
	}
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
		})
	}
}

// TestObjectStorageSettings checks, in a copy of the module, what cue vet refuses
// of a cluster's object storage.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestObjectStorageSettings(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	set := func(cluster, settings string) map[string]string {
		return map[string]string{"object_storage.cue": "package holos\n\nclusters: " + cluster + ": {" + settings + "}\n"}
	}
	for _, tc := range []struct {
		name, want string
		files      map[string]string
	}{
		{"by plain HTTP", "endpoint", set(exampleCluster, `objectStorage: buckets: {endpoint: "http://s3.example.com", region: "x"}`)},
		{"in the cluster by another name", "endpoint", set(exampleCluster, `objectStorage: buckets: {endpoint: "https://data-store-svc.data-store.svc:9000", region: "x"}`)},
		{"no pin", "sets no pins.dataStore", withoutPin(t, exampleCluster, "dataStore")},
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
}
