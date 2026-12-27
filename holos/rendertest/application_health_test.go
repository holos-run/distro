package rendertest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua"
)

// applicationHealthKey is the argocd-cm key of the health check the root
// Application runs on each child Application (components/argocd).
const applicationHealthKey = "resource.customizations.health.argoproj.io_Application"

// manualCluster reports whether a cluster's render, its components/ directory,
// syncs by hand (#Cluster.autoSync false): its root Application, argocd-apps, has no
// automated sync policy.
func manualCluster(t *testing.T, components string) bool {
	t.Helper()
	root := readYAMLMap(t, filepath.Join(components, "argocd-apps", "application-argocd-apps.yaml"))
	return dig(root, "spec", "syncPolicy", "automated") == nil
}

// toLua converts a decoded YAML value to Lua as Argo CD does for obj: maps to
// tables, lists to tables indexed from 1, and nil to nil.
func toLua(L *lua.LState, v any) lua.LValue {
	switch v := v.(type) {
	case nil:
		return lua.LNil
	case bool:
		return lua.LBool(v)
	case string:
		return lua.LString(v)
	case int:
		return lua.LNumber(v)
	case float64:
		return lua.LNumber(v)
	case map[string]any:
		tbl := L.NewTable()
		for k, e := range v {
			tbl.RawSetString(k, toLua(L, e))
		}
		return tbl
	case []any:
		tbl := L.NewTable()
		for _, e := range v {
			tbl.Append(toLua(L, e))
		}
		return tbl
	}
	panic("toLua: unexpected type")
}

// runHealth runs a health script on obj and returns its status and message.
func runHealth(t *testing.T, script string, obj map[string]any) (string, string) {
	t.Helper()
	L := lua.NewState()
	defer L.Close()
	L.SetGlobal("obj", toLua(L, obj))
	if err := L.DoString(script); err != nil {
		t.Fatalf("health script: %v", err)
	}
	hs, ok := L.Get(-1).(*lua.LTable)
	if !ok {
		t.Fatalf("health script returned %v, want a table", L.Get(-1))
	}
	return hs.RawGetString("status").String(), hs.RawGetString("message").String()
}

// healthChild is a component's Application as the root sees it: its source, the
// source it was compared to, its health and sync status, and its sync policy.
func healthChild(automated bool, health, sync string, compared string) map[string]any {
	spec := map[string]any{
		"source": map[string]any{
			"repoURL":        "https://github.com/holos-run/distro.git",
			"path":           "holos/deploy/clusters/c/components/x",
			"targetRevision": "main",
		},
		"syncPolicy": map[string]any{"syncOptions": []any{"ServerSideApply=true"}},
	}
	if automated {
		spec["syncPolicy"].(map[string]any)["automated"] = map[string]any{"prune": true, "selfHeal": true}
	}
	return map[string]any{
		"metadata": map[string]any{"name": "x"},
		"spec":     spec,
		"status": map[string]any{
			"health": map[string]any{"status": health},
			"sync": map[string]any{
				"status": sync,
				"comparedTo": map[string]any{"source": map[string]any{
					"repoURL":        "https://github.com/holos-run/distro.git",
					"path":           "holos/deploy/clusters/c/components/x",
					"targetRevision": compared,
				}},
			},
		},
	}
}

// TestApplicationHealthManualChild runs the committed Application health check
// of every cluster on sample children (checkApplicationHealth). TestClusterByHand
// runs that of a cluster that syncs by hand.
func TestApplicationHealthManualChild(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no cluster in the committed tree")
	}
	for _, path := range paths {
		checkApplicationHealth(t, filepath.Base(filepath.Dir(path)), path)
	}
}

// checkApplicationHealth runs the Application health check of a cluster's
// render, its components/ directory, on sample children. On a cluster that
// syncs by hand (#Cluster.autoSync false), a child with no automated sync
// policy that is compared to its current spec is Healthy to its parent when it
// is Healthy and OutOfSync, or Missing, OutOfSync and never synced, so a
// promotion's sync of the root does not wait on a child only a person syncs. A
// stale comparison, and a Missing child synced before, still hold the root.
// Everywhere else, and for every other child, the verdicts are as before: an
// automated child OutOfSync is Progressing, a Degraded one Degraded, one with
// a sync running Progressing.
func checkApplicationHealth(t *testing.T, cluster, components string) {
	t.Helper()
	path := filepath.Join(components, "argocd", "configmap-argocd-cm.yaml")
	script, _ := dig(readYAMLMap(t, path), "data", applicationHealthKey).(string)
	if script == "" {
		t.Errorf("%s: no %s", path, applicationHealthKey)
		return
	}
	manual := manualCluster(t, components)
	if got := strings.Contains(script, "waiting for a sync by hand"); got != manual {
		t.Errorf("%s: manual-child branch present = %v, want %v (the cluster syncs by hand: %v)", cluster, got, manual, manual)
	}

	running := healthChild(false, "Healthy", "OutOfSync", "main")
	running["status"].(map[string]any)["operationState"] = map[string]any{"phase": "Running", "message": "wave 1"}
	failed := healthChild(false, "Healthy", "OutOfSync", "main")
	failed["status"].(map[string]any)["operationState"] = map[string]any{"phase": "Failed", "message": "boom"}
	syncedBefore := healthChild(false, "Missing", "OutOfSync", "main")
	syncedBefore["status"].(map[string]any)["operationState"] = map[string]any{"phase": "Succeeded", "message": "done"}
	manualHealthy := "Progressing"
	if manual {
		manualHealthy = "Healthy"
	}
	for _, tc := range []struct {
		name string
		obj  map[string]any
		want string
	}{
		{"manual, Healthy, OutOfSync", healthChild(false, "Healthy", "OutOfSync", "main"), manualHealthy},
		{"manual, Healthy, OutOfSync, compared to an earlier spec", healthChild(false, "Healthy", "OutOfSync", "v1"), "Progressing"},
		{"manual, Healthy, Synced to an earlier spec", healthChild(false, "Healthy", "Synced", "v1"), "Progressing"},
		{"manual, Healthy, Synced, current", healthChild(false, "Healthy", "Synced", "main"), "Healthy"},
		{"manual, Degraded, OutOfSync", healthChild(false, "Degraded", "OutOfSync", "main"), "Degraded"},
		{"manual, Missing, OutOfSync, never synced", healthChild(false, "Missing", "OutOfSync", "main"), manualHealthy},
		{"manual, Missing, OutOfSync, never synced, compared to an earlier spec", healthChild(false, "Missing", "OutOfSync", "v1"), "Progressing"},
		{"manual, Missing, OutOfSync, synced before", syncedBefore, "Progressing"},
		{"automated, Missing, OutOfSync, never synced", healthChild(true, "Missing", "OutOfSync", "main"), "Progressing"},
		{"manual, Progressing, OutOfSync", healthChild(false, "Progressing", "OutOfSync", "main"), "Progressing"},
		{"manual, Healthy, sync Unknown", healthChild(false, "Healthy", "Unknown", "main"), "Progressing"},
		{"manual, sync running", running, "Progressing"},
		{"manual, sync failed", failed, "Degraded"},
		{"automated, Healthy, OutOfSync", healthChild(true, "Healthy", "OutOfSync", "main"), "Progressing"},
		{"automated, Healthy, Synced to an earlier spec", healthChild(true, "Healthy", "Synced", "v1"), "Progressing"},
		{"automated, Healthy, Synced, current", healthChild(true, "Healthy", "Synced", "main"), "Healthy"},
	} {
		got, msg := runHealth(t, script, tc.obj)
		if got != tc.want {
			t.Errorf("%s: %s: status %s (%q), want %s", cluster, tc.name, got, msg, tc.want)
		}
	}
}

// TestClusterByHand renders the example cluster as one that syncs and promotes
// by hand, with a check before the sync that only warns
// (#Cluster.autoSync, promotion.autoPromote and promotion.enforce false,
// holos/clusters.cue), which no cluster of this repository is. Its root does not
// wait on a child that only a person syncs, its Stage promotes only when
// someone asks, and its policies warn.
//
// It runs only with RENDERTEST_TOOLS=1.
func TestClusterByHand(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with holos and helm on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	dir := module(t, map[string]string{
		"by_hand.cue": "package holos\n\nclusters: " + exampleCluster + ": {autoSync: false, promotion: enforce: false}\n",
	})
	for _, c := range []string{"argocd", "argocd-apps", "kargo", "kyverno"} {
		if out, err := run(dir, "holos", "render", "component", "./components/"+c, "-t", "clusterName="+exampleCluster,
			"-t", "holos_component_name="+c, "--write-to", "rendered"); err != nil {
			t.Fatalf("holos render component %s: %v:\n%s", c, err, out)
		}
	}
	components := filepath.Join(dir, "rendered", "clusters", exampleCluster, "components")
	if !manualCluster(t, components) {
		t.Fatal("the root Application syncs on its own")
	}
	checkApplicationHealth(t, exampleCluster, components)
	checkPromotionPolicies(t, exampleCluster, components, false, false)
}
