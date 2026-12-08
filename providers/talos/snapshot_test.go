package talos

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A cluster's etcd snapshot drop-in repeats its Talos version and its control
// plane's address, and a Talos upgrade that changed only talosvm.json would
// leave the timer on the old talosctl. The drop-ins and the configs are a
// site's, in its site directory (clusters/<cluster>/talosvm.json and
// clusters/<cluster>/systemd/etcd-snapshot@<cluster>.service.d), so the test
// checks a fixture site in testdata, and the site HOLOS_SITE_DIR names when it
// is set.
func TestEtcdSnapshotDropIns(t *testing.T) {
	sites := []string{"testdata"}
	if dir := os.Getenv("HOLOS_SITE_DIR"); dir != "" {
		sites = append(sites, dir)
	}
	for _, site := range sites {
		t.Run(site, func(t *testing.T) {
			pattern := filepath.Join(site, "clusters", "*", "systemd", "etcd-snapshot@*.service.d")
			dirs, err := filepath.Glob(pattern)
			if err != nil || len(dirs) == 0 {
				t.Fatalf("%s: %v, %v", pattern, dirs, err)
			}
			checkSnapshotDropIns(t, site, dirs)
		})
	}
}

func checkSnapshotDropIns(t *testing.T, site string, dirs []string) {
	name := regexp.MustCompile(`@(.+)\.service\.d$`)
	for _, dir := range dirs {
		cluster := name.FindStringSubmatch(dir)[1]
		if own := filepath.Base(filepath.Dir(filepath.Dir(dir))); own != cluster {
			t.Errorf("%s is the drop-in of %s, under cluster %s", dir, cluster, own)
		}
		dropIn, err := os.ReadFile(filepath.Join(dir, "cluster.conf"))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(site, "clusters", cluster, "talosvm.json"))
		if err != nil {
			t.Fatal(err)
		}
		c := Default()
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(dropIn), "\n")
		for _, want := range []string{
			"Environment=ETCD_SNAPSHOT_TALOSCTL=%h/.local/bin/talosctl-" + c.TalosVersion,
			"Environment=ETCD_SNAPSHOT_NODE=" + c.FirstAddress,
		} {
			if !slices.Contains(lines, want) {
				t.Errorf("%s/cluster.conf does not set %q", dir, want)
			}
		}
		// The mount the snapshots go to is the site's: the unit and the
		// script have no default for it.
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Environment=ETCD_SNAPSHOT_MOUNT=/") }) {
			t.Errorf("%s/cluster.conf does not set ETCD_SNAPSHOT_MOUNT to an absolute path", dir)
		}
	}
}
