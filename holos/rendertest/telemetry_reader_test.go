package rendertest

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestTelemetryReader checks the committed render of each cluster with the reader
// (components/telemetry-reader.cue), which answers with a project's telemetry
// whoever Kubernetes lets read it:
//
//   - that the two roles of people read the reader's API and nothing else, and
//     aggregate into no role of Kubernetes, whose holders are not the project's
//     people alone;
//   - that each claim binds its three groups to them, a viewer to the metrics
//     and the logs, by a subject of its own project;
//   - that nothing else binds either role, and no binding of the whole cluster does;
//   - that the reader may write one ConfigMap and read no Secret.
func TestTelemetryReader(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*", "components", telemetryReader))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no cluster renders %s", telemetryReader)
	}
	for _, dir := range dirs {
		cluster := filepath.Base(filepath.Dir(filepath.Dir(dir)))
		t.Run(cluster, func(t *testing.T) {
			objects := decodeAll(t, dir)
			rules := func(o map[string]any) []string {
				var out []string
				rs, _ := o["rules"].([]any)
				for _, r := range rs {
					for _, res := range strs(tdig(r, "resources")) {
						line := fmt.Sprintf("%s %s", res, strings.Join(strs(tdig(r, "verbs")), ","))
						if n := strs(tdig(r, "resourceNames")); len(n) > 0 {
							line += " " + strings.Join(n, ",")
						}
						out = append(out, line)
					}
				}
				slices.Sort(out)
				return out
			}
			for name, want := range map[string][]string{
				"telemetry-member":              {"logs/query get", "metrics/query get", "persesdashboards get", "persesdatasources get", "traces/query get"},
				"telemetry-viewer":              {"logs/query get", "metrics/query get", "persesdashboards get", "persesdatasources get"},
				telemetryReader:                 {"namespaces get,list,watch", "subjectaccessreviews create", "tokenreviews create"},
				telemetryReader + "-keys":       {"configmaps get,patch token-keys"},
				telemetryReader + "-capability": {"capabilities get telemetry"},
			} {
				kind := "ClusterRole"
				if strings.HasPrefix(name, telemetryReader+"-") {
					kind = "Role"
				}
				role := findKind(t, objects, kind, name)
				if got := rules(role); !slices.Equal(got, want) {
					t.Errorf("%s %s allows %v, want %v", kind, name, got, want)
				}
				if l, _ := meta(role)["labels"].(map[string]any); len(l) > 0 {
					t.Errorf("%s %s has the labels %v, want none, which could aggregate it", kind, name, l)
				}
			}

			names := clusterOIDCNames(t, cluster)
			components, err := filepath.Glob(filepath.Join(filepath.Dir(dir), "*"))
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range components {
				component := filepath.Base(c)
				claim, isClaim := strings.CutPrefix(component, "project-")
				var got []string
				for _, o := range decodeAll(t, c) {
					role := tstr(tdig(o, "roleRef", "name"))
					if role != "telemetry-member" && role != "telemetry-viewer" {
						continue
					}
					subjects, _ := o["subjects"].([]any)
					var to []string
					for _, s := range subjects {
						to = append(to, tstr(tdig(s, "kind"))+" "+tstr(tdig(s, "name")))
					}
					got = append(got, fmt.Sprintf("%s %s/%s: %s to %s", tstr(o["kind"]), tstr(meta(o)["namespace"]), tstr(meta(o)["name"]), role, strings.Join(to, ",")))
				}
				var want []string
				if isClaim {
					for project, role := range map[string]string{"editor": "telemetry-member", "owner": "telemetry-member", "viewer": "telemetry-viewer"} {
						want = append(want, fmt.Sprintf("RoleBinding %s/%s-%ss-telemetry: %s to Group %s", claim, claim, project, role, names.group("/projects/"+claim+"/roles/"+project)))
					}
				}
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Errorf("%s binds the roles of the telemetry:\n%s\nwant\n%s", component, strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			}
		})
	}
}
