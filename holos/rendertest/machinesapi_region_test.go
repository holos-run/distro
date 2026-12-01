package rendertest

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// regionEnv is machines-api's region env on its Deployment:
// MACHINES_API_REGION and MACHINES_API_REGION_NAME, by name.
func regionEnv(objects []renderedObject) map[string]string {
	env := map[string]string{}
	for _, o := range objects {
		if o.Kind != "Deployment" || o.Metadata.Name != "machines-api" {
			continue
		}
		for _, c := range o.Spec.Template.Spec.Containers {
			for _, e := range c.Env {
				if e.Name == "MACHINES_API_REGION" || e.Name == "MACHINES_API_REGION_NAME" {
					env[e.Name] = e.Value
				}
			}
		}
	}
	return env
}

// reClusterRegion is a cluster's region in clusters.cue, as a cluster's
// entry writes it.
var reClusterRegion = regexp.MustCompile(`\n\tregion: \{\n\t\tcode: "([^"]*)"\n\t\tname: "([^"]*)"\n\t\}\n`)

// clusterBlock is the entry clusters: <cluster>: {...} of clusters.cue,
// from its opening line to its closing brace at the start of a line.
func clusterBlock(t *testing.T, src, cluster string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)\nclusters: ` + regexp.QuoteMeta(cluster) + `: \{\n.*?\n\}\n`).FindString(src)
	if m == "" {
		t.Fatalf("clusters.cue has no entry for %s", cluster)
	}
	return m
}

// wantRegionEnv is the region env a cluster's entry in clusters.cue asks
// for: both variables with its region, or none without one.
func wantRegionEnv(t *testing.T, src, cluster string) map[string]string {
	t.Helper()
	m := reClusterRegion.FindStringSubmatch(clusterBlock(t, src, cluster))
	if m == nil {
		return map[string]string{}
	}
	return map[string]string{"MACHINES_API_REGION": m[1], "MACHINES_API_REGION_NAME": m[2]}
}

// TestMachinesAPIRegion checks machines-api's Deployment on each cluster
// sets MACHINES_API_REGION and MACHINES_API_REGION_NAME to the cluster's
// region (#Cluster.region) when it has one, and neither when it has none:
// in the committed render, where marina has a region and shipyard none; and,
// with RENDERTEST_TOOLS=1, in renders of a copy of the module with marina's
// region removed and with one added to shipyard.
func TestMachinesAPIRegion(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "clusters.cue"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", "machines-api"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no cluster renders machines-api: %v", err)
	}
	var some, none bool
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		want := wantRegionEnv(t, src, cluster)
		some, none = some || len(want) > 0, none || len(want) == 0
		if got := regionEnv(readRenderedObjects(t, dir)); !maps.Equal(got, want) {
			t.Errorf("%s: machines-api's region env = %v, want %v", cluster, got, want)
		}
	}
	if !some || !none {
		t.Errorf("the committed render has a cluster with a region %v and one without %v; want both", some, none)
	}
	if got := wantRegionEnv(t, src, "marina"); got["MACHINES_API_REGION"] != "mar" {
		t.Errorf("marina's region = %v, want mar", got)
	}

	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to render with marina's region removed and one added to shipyard, with cue and holos on PATH and the Substrate submodules checked out", toolsVar)
	}
	requireTools(t)
	marina := clusterBlock(t, src, "marina")
	shipyard := clusterBlock(t, src, "shipyard")
	edited := strings.Replace(src, marina, reClusterRegion.ReplaceAllString(marina, "\n"), 1)
	added := "\n\tregion: {\n\t\tcode: \"shp\"\n\t\tname: \"Shipyard, garage\"\n\t}\n"
	edited = strings.Replace(edited, shipyard, strings.Replace(shipyard, ": {\n", ": {"+added, 1), 1)
	dir := module(t, map[string]string{"clusters.cue": edited})
	for cluster, want := range map[string]map[string]string{
		"marina":   {},
		"shipyard": {"MACHINES_API_REGION": "shp", "MACHINES_API_REGION_NAME": "Shipyard, garage"},
	} {
		t.Run(cluster, func(t *testing.T) {
			if got, err := run(dir, "holos", "render", "component", "./components/machines-api",
				"-t", "clusterName="+cluster, "-t", "holos_component_name=machines-api", "--write-to", "rendered-"+cluster); err != nil {
				t.Fatalf("holos render component machines-api: %v:\n%s", err, got)
			}
			objects := readRenderedObjects(t, filepath.Join(dir, "rendered-"+cluster, "clusters", cluster, "components", "machines-api"))
			if !slices.ContainsFunc(objects, func(o renderedObject) bool { return o.Kind == "Deployment" && o.Metadata.Name == "machines-api" }) {
				t.Fatalf("%s: the render has no machines-api Deployment", cluster)
			}
			got := regionEnv(objects)
			if !maps.Equal(got, want) {
				t.Errorf("%s: region env = %v, want %v", cluster, got, want)
			}
		})
	}
}
