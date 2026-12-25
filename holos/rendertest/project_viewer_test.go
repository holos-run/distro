package rendertest

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// projectViewerRole is the ClusterRole a project's viewer group is bound to
// (ProjectViewer, components/project-viewer.cue).
const projectViewerRole = "view"

// viewerRefused says why a project's viewers may not have the rules of a
// ClusterRole, or nothing where they may: they read, and read no Secret and
// nothing that opens a connection to a pod.
func viewerRefused(role map[string]any) string {
	rules, _ := role["rules"].([]any)
	for _, r := range rules {
		for _, v := range strs(field(r, "verbs")) {
			if !slices.Contains([]string{"get", "list", "watch"}, v) {
				return "the verb " + v
			}
		}
		if slices.Contains(strs(field(r, "apiGroups")), "*") {
			return "every API group"
		}
		for _, res := range strs(field(r, "resources")) {
			_, sub, _ := strings.Cut(res, "/")
			if strings.Contains(res, "*") || res == "secrets" || slices.Contains([]string{"exec", "attach", "portforward", "proxy", "token"}, sub) {
				return res
			}
		}
	}
	return ""
}

// TestProjectViewerRole holds what a project's viewers may read, on every
// cluster that pins holosAuthenticator.viewers: each ClusterRole the platform
// aggregates into view only reads, and reads no Secret.
func TestProjectViewerRole(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		if !pinFlag(t, cluster, "holosAuthenticator", "viewers") {
			continue
		}
		dirs, err := filepath.Glob(filepath.Join(cdir, "components", "*"))
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range dirs {
			for _, o := range readDocs(t, dir) {
				labels, _ := field(o, "metadata", "labels").(map[string]any)
				if o["kind"] != "ClusterRole" || labels["rbac.authorization.k8s.io/aggregate-to-view"] != "true" {
					continue
				}
				checked++
				if why := viewerRefused(o); why != "" {
					t.Errorf("%s: ClusterRole %s aggregates %s into view, which a project's viewers have", cluster, field(o, "metadata", "name"), why)
				}
			}
		}
	}
	if checked == 0 {
		t.Error("no ClusterRole aggregates into view on a cluster that pins holosAuthenticator.viewers")
	}
}
