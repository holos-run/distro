package rendertest

import (
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

// persesQueries are the kinds of a query that a dashboard of the platform may make,
// each with the kind of the data source that answers it (Perses,
// components/perses.cue).
var persesQueries = map[string]string{
	"PrometheusTimeSeriesQuery":   "PrometheusDatasource",
	"VictoriaLogsTimeSeriesQuery": "VictoriaLogsDatasource",
	"VictoriaLogsLogQuery":        "VictoriaLogsDatasource",
}

// persesObjects returns the data sources and dashboards that marina's render makes in
// each project, from the settings of capabilities-projects, and those of the platform.
func persesObjects(t *testing.T) (project, platform []map[string]any) {
	t.Helper()
	const deploy = "../deploy/clusters/marina/components/"
	for _, o := range decodeAll(t, deploy+"perses") {
		if o["kind"] == "PersesDashboard" || o["kind"] == "PersesDatasource" {
			platform = append(platform, o)
		}
	}
	for _, o := range marinaKits(t, nil).Settings.Kits["telemetry"].Objects {
		if o.Object["kind"] == "PersesDashboard" || o.Object["kind"] == "PersesDatasource" {
			project = append(project, o.Object)
		}
	}
	return project, platform
}

// TestPersesRender holds the dashboards to the one way that leads to the telemetry: a
// data source is the reader's, with the project in its path, Perses may name no other
// host, and no dashboard brings a data source or asks for one that is not there.
func TestPersesRender(t *testing.T) {
	needsCue(t)
	const deploy = "../deploy/clusters/marina/components/"
	server := findObject(decodeAll(t, deploy+"perses"), "Perses", "perses")
	if server == nil {
		t.Fatal("marina's render has no Perses")
	}
	source := tdig(server, "spec", "config", "datasource")
	hosts := strs(tdig(source, "proxy", "allowed_hosts"))
	if len(hosts) != 1 || tdig(source, "disable_local") != true || tdig(source, "global", "disable") != true {
		t.Errorf("Perses' data sources: %v, want one host, and none of a dashboard or of all projects", source)
	}
	if tdig(server, "spec", "config", "security", "enable_auth") != true {
		t.Error("Perses asks nobody who they are")
	}

	project, platform := persesObjects(t)
	for name, c := range map[string]struct {
		objects []map[string]any
		in      string
		want    []string
	}{
		"a project":    {project, "$(project)", []string{"PersesDashboard/app", "PersesDashboard/project", "PersesDatasource/logs", "PersesDatasource/metrics"}},
		"the platform": {platform, "monitoring", []string{"PersesDashboard/platform", "PersesDatasource/metrics"}},
	} {
		var names []string
		sources := map[string]bool{}
		for _, o := range c.objects {
			name := tstr(meta(o)["name"])
			names = append(names, tstr(o["kind"])+"/"+name)
			if o["kind"] != "PersesDatasource" {
				continue
			}
			sources[tstr(tdig(o, "spec", "config", "plugin", "kind"))] = true
			at := tstr(tdig(o, "spec", "config", "plugin", "spec", "proxy", "spec", "url"))
			u, err := url.Parse(at)
			if err != nil || u.Scheme != "https" || !slices.Contains(hosts, u.Hostname()) || u.Path != "/projects/"+c.in+"/"+name {
				t.Errorf("%s: the data source %s is at %q, want the reader (%v) with the project in the path", c.in, name, at, hosts)
			}
		}
		slices.Sort(names)
		if !slices.Equal(names, c.want) {
			t.Errorf("%s has %v, want %v", name, names, c.want)
		}
		for _, o := range c.objects {
			if o["kind"] != "PersesDashboard" {
				continue
			}
			spec := tdig(o, "spec", "config")
			if tdig(spec, "datasources") != nil {
				t.Errorf("the dashboard %s has a data source of its own", meta(o)["name"])
			}
			variables, _ := tdig(spec, "variables").([]any)
			for _, v := range variables {
				source := tdig(v, "spec", "plugin", "spec", "datasource")
				if source != nil && (!sources[tstr(tdig(source, "kind"))] || tdig(source, "name") != nil) {
					t.Errorf("the dashboard %s: the variable %v asks %v, which is not the default data source of its kind in %s", meta(o)["name"], tdig(v, "spec", "name"), source, c.in)
				}
			}
			panels, _ := tdig(spec, "panels").(map[string]any)
			for key, p := range panels {
				queries, _ := tdig(p, "spec", "queries").([]any)
				for _, q := range queries {
					kind := tstr(tdig(q, "spec", "plugin", "kind"))
					if persesQueries[kind] == "" || !sources[persesQueries[kind]] {
						t.Errorf("the dashboard %s, panel %s: %s has no data source in %s", meta(o)["name"], key, kind, c.in)
					}
					if tdig(q, "spec", "plugin", "spec", "datasource") != nil {
						t.Errorf("the dashboard %s, panel %s names a data source, and the default is the platform's", meta(o)["name"], key)
					}
				}
			}
		}
	}
}

// TestPersesDatasourceWriters checks that no role of marina's render but the
// operator's and the kits' program's lets anybody write a data source.
func TestPersesDatasourceWriters(t *testing.T) {
	const clusters = "../deploy/clusters/marina/components/"
	dirs, err := os.ReadDir(clusters)
	if err != nil {
		t.Fatal(err)
	}
	writers := map[string]bool{}
	for _, d := range dirs {
		for _, o := range decodeAll(t, clusters+d.Name()) {
			if o["kind"] != "ClusterRole" && o["kind"] != "Role" {
				continue
			}
			rules, _ := o["rules"].([]any)
			for _, r := range rules {
				groups, resources, verbs := strs(tdig(r, "apiGroups")), strs(tdig(r, "resources")), strs(tdig(r, "verbs"))
				if slices.Contains(groups, "perses.dev") && (slices.Contains(resources, "persesdatasources") || slices.Contains(resources, "*")) &&
					slices.ContainsFunc(verbs, func(v string) bool { return v != "get" && v != "list" && v != "watch" }) {
					writers[tstr(meta(o)["name"])] = true
				}
			}
		}
	}
	if got := slices.Sorted(maps.Keys(writers)); !slices.Equal(got, []string{"perses-operator"}) {
		t.Errorf("these roles write data sources: %v, want the operator's alone", got)
	}
}

// TestPersesDashboardRules writes dashboards to a real API server with the operator's
// definitions and the platform's rules, from marina's render: the platform's own and a
// project's are admitted, and one with a data source is refused.
func TestPersesDashboardRules(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1, and etcd or kube-apiserver is missing: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	needsCue(t)
	const deploy = "../deploy/clusters/marina/components/"
	s := startAPIServer(t, assets)
	for _, o := range decodeAll(t, deploy+"perses-operator") {
		if o["kind"] == "CustomResourceDefinition" {
			s.create(o)
		}
	}
	for _, r := range []string{"persesdashboards", "persesdatasources"} {
		waitFor(t, r+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/perses.dev/v1alpha2/"+r, nil, nil, false)
			return code == 200
		})
	}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "all"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "proj-a"}}
	setLabel(ns, "holos.run/project", "proj-a")
	s.create(ns)
	rules := 0
	for _, o := range decodeAll(t, deploy+projectMetrics) {
		if strings.HasPrefix(tstr(o["kind"]), "ValidatingAdmissionPolicy") && strings.HasSuffix(tstr(meta(o)["name"]), ".perses.dev") {
			s.create(o)
			rules++
		}
	}
	if rules != 2 {
		t.Fatalf("the render has %d policies and bindings of the dashboards, want 2", rules)
	}

	ann := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	try := func(config any) string {
		t.Helper()
		spec := map[string]any{}
		if config != nil {
			spec["config"] = config
		}
		o := map[string]any{"apiVersion": "perses.dev/v1alpha2", "kind": "PersesDashboard", "metadata": map[string]any{"name": "case", "namespace": "proj-a"}, "spec": spec}
		code, msg := s.call("POST", objectPath(o, false), o, &ann, true)
		switch code {
		case 201:
			return ""
		case 403, 422:
			return msg
		}
		t.Fatalf("%d %s", code, msg)
		return ""
	}
	panel := func(queries int) map[string]any {
		var q []any
		for range queries {
			q = append(q, map[string]any{"kind": "TimeSeriesQuery", "spec": map[string]any{"plugin": map[string]any{"kind": "PrometheusTimeSeriesQuery", "spec": map[string]any{"query": "up"}}}})
		}
		return map[string]any{"kind": "Panel", "spec": map[string]any{
			"display": map[string]any{"name": "a"}, "plugin": map[string]any{"kind": "TimeSeriesChart", "spec": map[string]any{}}, "queries": q,
		}}
	}
	dashboard := func(panels, queries int, more map[string]any) map[string]any {
		all, items := map[string]any{}, []any{}
		for i := range panels {
			key := fmt.Sprintf("p%d", i)
			all[key] = panel(queries)
			items = append(items, map[string]any{"x": 0, "y": i, "width": 24, "height": 1, "content": map[string]any{"$ref": "#/spec/panels/" + key}})
		}
		out := map[string]any{"duration": "1h", "panels": all, "layouts": []any{map[string]any{"kind": "Grid", "spec": map[string]any{"items": items}}}}
		maps.Copy(out, more)
		return out
	}
	local := map[string]any{"datasources": map[string]any{"mine": map[string]any{"default": true, "plugin": map[string]any{
		"kind": "PrometheusDatasource", "spec": map[string]any{"directUrl": "https://example.com"},
	}}}}
	waitFor(t, "the rules", func() bool { return try(dashboard(1, 1, local)) != "" })

	project, platform := persesObjects(t)
	for _, o := range append(project, platform...) {
		if o["kind"] == "PersesDashboard" {
			if got := try(tdig(o, "spec", "config")); got != "" {
				t.Errorf("the platform's dashboard %s: refused with %s", meta(o)["name"], got)
			}
		}
	}
	many := func(n int) []any {
		var out []any
		for i := range n {
			out = append(out, map[string]any{"kind": "TextVariable", "spec": map[string]any{"name": fmt.Sprintf("v%d", i), "value": "a"}})
		}
		return out
	}
	for name, c := range map[string]struct {
		config any
		want   string
	}{
		"many variables":     {dashboard(1, 1, map[string]any{"variables": many(20)}), ""},
		"too many variables": {dashboard(1, 1, map[string]any{"variables": many(21)}), "20 variables"},
		"a small one":        {dashboard(1, 1, nil), ""},
		"a large one":        {dashboard(60, 10, nil), ""},
		"none":               {nil, "spec.config"},
		"a data source":      {dashboard(1, 1, local), "spec.config.datasources"},
		"too many panels":    {dashboard(61, 1, nil), "at most 60 panels"},
		"too many queries":   {dashboard(1, 11, nil), "at most 10 entries"},
	} {
		if got := try(c.config); (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: refused with %q, want %q", name, got, c.want)
		}
	}

	// A change is held as a new one is, and nothing stands beside config.
	kept := map[string]any{"apiVersion": "perses.dev/v1alpha2", "kind": "PersesDashboard", "metadata": map[string]any{"name": "kept", "namespace": "proj-a"}, "spec": map[string]any{"config": dashboard(1, 1, nil)}}
	s.create(kept)
	for name, c := range map[string]struct {
		spec map[string]any
		want string
	}{
		"a change that adds a data source": {map[string]any{"config": local}, "spec.config.datasources"},
		"a change that adds a selector":    {map[string]any{"instanceSelector": map[string]any{"matchLabels": map[string]any{"a": "b"}}}, "spec.instanceSelector"},
	} {
		patch := map[string]any{"apiVersion": "perses.dev/v1alpha2", "kind": "PersesDashboard", "metadata": map[string]any{"name": "kept", "namespace": "proj-a"}, "spec": c.spec}
		code, msg := s.call("PATCH", objectPath(kept, true)+"?fieldManager=ann&force=true", patch, &ann, true)
		if (code != 403 && code != 422) || !strings.Contains(msg, c.want) {
			t.Errorf("%s: %d %q, want a refusal with %q", name, code, msg, c.want)
		}
	}
}
