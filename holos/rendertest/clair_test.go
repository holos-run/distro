package rendertest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// clairNS is the scanner's namespace, and the name of its component
// (components/clair.cue).
const clairNS = "clair"

// TestClairReaders checks the committed render of each cluster with Clair: that
// Quay's ServiceAccount alone may reach it, since a report says what is wrong with
// a private image, and no route leads to it; that Quay sends its images to the
// Service that is there; and that the database is not on the default class, whose
// disks the control plane's etcd may share.
func TestClairReaders(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", clairNS))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no cluster renders clair")
	}
	for _, dir := range dirs {
		components := filepath.Dir(dir)
		t.Run(filepath.Base(filepath.Dir(components)), func(t *testing.T) {
			objects := decodeAll(t, dir)
			policies := ofKind(objects, "AuthorizationPolicy")
			if len(policies) != 1 {
				t.Fatalf("%d AuthorizationPolicies, want one", len(policies))
			}
			var principals []string
			rules, _ := tdig(policies[0], "spec", "rules").([]any)
			for _, r := range rules {
				from, _ := tdig(r, "from").([]any)
				if len(from) == 0 {
					principals = append(principals, "anything")
				}
				for _, f := range from {
					principals = append(principals, strs(tdig(f, "source", "principals"))...)
				}
			}
			if got := strings.Join(principals, " "); got != "cluster.local/ns/quay/sa/quay" {
				t.Errorf("Clair admits %q, want Quay alone", got)
			}
			if a := tstr(tdig(policies[0], "spec", "action")); a != "ALLOW" {
				t.Errorf("the policy's action is %q, want ALLOW", a)
			}
			selector, _ := tdig(policies[0], "spec", "selector", "matchLabels").(map[string]any)
			labels, _ := tdig(findKind(t, objects, "Deployment", "clair"), "spec", "template", "metadata", "labels").(map[string]any)
			for k, v := range selector {
				if labels[k] != v {
					t.Errorf("the policy selects %v, and the pod has %v", selector, labels)
				}
			}
			if l := tstr(tdig(findKind(t, objects, "Namespace", clairNS), "metadata", "labels", "istio.io/dataplane-mode")); l != "ambient" {
				t.Errorf("the namespace is not in the mesh, which checks the policy: %q", l)
			}
			for _, o := range objects {
				if strings.HasSuffix(tstr(o["kind"]), "Route") {
					t.Errorf("%s leads to Clair", objectKey(o))
				}
			}

			if class := tstr(tdig(findKind(t, objects, "Cluster", "clair-db"), "spec", "storage", "storageClass")); class != "local-path" {
				t.Errorf("the database is on %q, want local-path", class)
			}

			// Clair writes each layer to TMPDIR, or else to /var/tmp, on a root that is
			// read-only.
			containers, _ := tdig(findKind(t, objects, "Deployment", "clair"), "spec", "template", "spec", "containers").([]any)
			env, _ := tdig(containers[0], "env").([]any)
			mounts, _ := tdig(containers[0], "volumeMounts").([]any)
			writable := false
			for _, e := range env {
				for _, m := range mounts {
					if tstr(tdig(e, "name")) == "TMPDIR" && tdig(e, "value") == tdig(m, "mountPath") && tdig(m, "readOnly") != true {
						writable = true
					}
				}
			}
			if !writable {
				t.Error("Clair has nowhere to write a layer: TMPDIR is no volume")
			}

			findKind(t, objects, "Service", "clair")
			var config map[string]any
			template := findKind(t, decodeAll(t, filepath.Join(components, "quay")), "ConfigMap", "quay-config-template")
			if err := yaml.Unmarshal([]byte(tstr(tdig(template, "data", "config.yaml"))), &config); err != nil {
				t.Fatal(err)
			}
			if config["FEATURE_SECURITY_SCANNER"] != true || config["SECURITY_SCANNER_V4_ENDPOINT"] != "http://clair.clair.svc.cluster.local:6060" {
				t.Errorf("Quay's scanner is %v at %v", config["FEATURE_SECURITY_SCANNER"], config["SECURITY_SCANNER_V4_ENDPOINT"])
			}
		})
	}
}

// TestClairSettings checks, in a copy of the module, that cue vet refuses a cluster
// that names Clair with no pin or with no Quay, and that a cluster that imports
// Clair's data from a file makes it call nothing outside.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestClairSettings(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	read := func(t *testing.T, path string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", path))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	block := regexp.MustCompile(`(?s)\n\tclair: \{\n.*?\n\t\}\n`).FindString(read(t, filepath.Join("pins", exampleCluster+".cue")))
	if block == "" {
		t.Fatalf("pins/%s.cue has no clair block", exampleCluster)
	}
	refused := func(name, want string, files map[string]string) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out, err := run(module(t, files), "cue", "vet", ".")
			if err == nil {
				t.Fatal("cue vet passes; want a refusal")
			}
			if !strings.Contains(out, want) {
				t.Errorf("cue vet says:\n%s\nwant %q", out, want)
			}
		})
	}
	refused("no pin", "sets no pins.clair", withoutPin(t, exampleCluster, "clair"))

	tidepool := filepath.Join("pins", "tidepool.cue")
	clusters := read(t, "clusters.cue")
	at := strings.Index(clusters, "\nclusters: tidepool: {")
	if at < 0 {
		t.Fatal("clusters.cue has no tidepool")
	}
	named := clusters[:at] + strings.Replace(clusters[at:], "\tcomponents: [\n", "\tcomponents: [\n\t\t\"clair\",\n", 1)
	if named == clusters {
		t.Fatal("tidepool names no components")
	}
	pins := strings.TrimRight(read(t, tidepool), "\n")
	refused("no Quay", "runs no Quay, whose images it scans", map[string]string{
		"clusters.cue": named,
		tidepool:       strings.TrimSuffix(pins, "}") + block[1:] + "}\n",
	})

	refused("Red Hat's data from a file", "lacks Red Hat's map", map[string]string{
		"offline.cue": "package holos\n\nclusters: " + exampleCluster + ": clair: {updates: \"import\", sources: [\"rhel-vex\"]}\n",
	})

	t.Run("the data from a file", func(t *testing.T) {
		t.Parallel()
		dir := module(t, map[string]string{"offline.cue": "package holos\n\nclusters: " + exampleCluster + ": clair: updates: \"import\"\n"})
		if out, err := run(dir, "holos", "render", "component", "./components/clair",
			"-t", "clusterName="+exampleCluster, "-t", "holos_component_name=clair", "--write-to", "rendered"); err != nil {
			t.Fatalf("holos render component clair: %v:\n%s", err, out)
		}
		objects := decodeAll(t, filepath.Join(dir, "rendered", "clusters", exampleCluster, "components", "clair"))
		var config map[string]any
		if err := yaml.Unmarshal([]byte(tstr(tdig(findKind(t, objects, "ConfigMap", "clair"), "data", "config.yaml"))), &config); err != nil {
			t.Fatal(err)
		}
		if tdig(config, "matcher", "disable_updaters") != true || tdig(config, "indexer", "airgap") != true {
			t.Errorf("Clair calls out: matcher %v, indexer %v", config["matcher"], config["indexer"])
		}
		// Without a map of Red Hat's repositories no image is indexed, and airgap
		// refuses to fetch it.
		for _, path := range [][]string{
			{"repo", "rhel-repository-scanner", "repo2cpe_mapping_file"},
			{"package", "rhel_containerscanner", "name2repos_mapping_file"},
		} {
			file := filepath.Base(tstr(tdig(config, append([]string{"indexer", "scanner"}, path...)...)))
			if tstr(tdig(findKind(t, objects, "ConfigMap", "clair"), "data", file)) != `{"data":{}}` {
				t.Errorf("%v is %q, which is not in the ConfigMap", path, file)
			}
		}
	})
}

// TestClairData runs clair-data.sh import with a stand-in for kubectl, and checks
// that Clair gets the file as it is and each source the date that the file gives
// it, and that a file whose text could reach the SQL, or that is older than what
// Clair has, is refused before anything is imported.
func TestClairData(t *testing.T) {
	if _, err := exec.LookPath("zstd"); err != nil {
		t.Skip("zstd is not on PATH")
	}
	line := func(updater, date string) string {
		return `{"Updater":"` + updater + `","Fingerprint":"\"a\"","Date":"` + date + `","Kind":"vulnerability","Ref":"r","Vuln":{"name":"CVE-1","description":"\"Date\":\"2001-01-01T00:00:00Z\""}}` + "\n"
	}
	for _, tc := range []struct{ name, data, values, older string }{
		{"two sources", line("osv/red hat lightwell", "2026-12-24T06:56:08.913Z") + line("osv/red hat lightwell", "2026-12-24T06:56:08.913Z") + line("debian/updater", "2026-12-23T01:02:03Z"),
			`('osv/red hat lightwell','2026-12-24T06:56:08.913Z'),('debian/updater','2026-12-23T01:02:03Z')`, ""},
		{"an older file", line("debian/updater", "2026-12-23T01:02:03Z"), "", "debian/updater"},
		{"a quote in a name", line("debian/updater", "2026-12-23T01:02:03Z") + line("x'); DROP TABLE vuln; --", "2026-12-23T01:02:03Z"), "", ""},
		{"a quote in a date", line("debian/updater", "2026-12-23' 01:02:03Z"), "", ""},
		{"no data", "\n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			calls := filepath.Join(dir, "calls")
			stub := "#!/bin/sh\necho \"$*\" >>" + calls + "\ncat >" + dir + "/in\ncat " + dir + "/in >>" + calls +
				"\nif grep -q string_agg " + dir + "/in; then echo '" + tc.older + "'; fi\n"
			if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(dir, "data.zst")
			zstd := exec.Command("zstd", "-q", "-o", file)
			zstd.Stdin = strings.NewReader(tc.data)
			if out, err := zstd.CombinedOutput(); err != nil {
				t.Fatalf("zstd: %v: %s", err, out)
			}
			cmd := exec.Command(filepath.Join("..", "clair-data.sh"), "import", file)
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			made, _ := os.ReadFile(calls)
			if tc.values == "" {
				if err == nil || strings.Contains(string(made), "clairctl") || strings.Contains(string(made), "INSERT") || (tc.older == "" && len(made) > 0) {
					t.Fatalf("the import ran: %v\n%s\n%s", err, out, made)
				}
				return
			}
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			sent, readErr := os.ReadFile(file)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !strings.Contains(string(made), string(sent)) {
				t.Error("Clair did not get the file")
			}
			if !strings.Contains(string(made), "VALUES "+tc.values+")") {
				t.Errorf("the dates are not %s in\n%q", tc.values, made)
			}
		})
	}
}
