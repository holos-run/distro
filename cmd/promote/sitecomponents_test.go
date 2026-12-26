package main

import (
	"maps"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestSiteComponents(t *testing.T) {
	dir := map[string][]byte{
		"cue/components/api/api.cue":                         []byte("package holos\n"),
		"cue/components/api/typemeta.yaml":                   []byte("kind: BuildPlan\n"),
		"deploy/clusters/estuary/components/api/svc.yaml":    []byte("kind: Service\n"),
		"deploy/clusters/tidepool/components/api/svc.yaml":   []byte("kind: Pod\n"),
		"deploy/clusters/estuary/components/other/svc.yaml":  []byte("kind: Pod\n"),
		"deploy/clusters/estuary/components/apiary/svc.yaml": []byte("kind: Pod\n"),
	}
	with := func(files map[string]string) map[string][]byte {
		out := maps.Clone(dir)
		for p, s := range files {
			if strings.HasSuffix(p, ".cue") && s != "" && !strings.HasPrefix(s, "package ") {
				s = "package holos\n" + s
			}
			out[p] = []byte(s)
			if s == "" {
				delete(out, p)
			}
		}
		return out
	}
	for name, tc := range map[string]struct {
		files map[string]string
		want  []string
		err   string
	}{
		"in a file of another package": {files: map[string]string{"cue/site.cue": "package pins\nsite: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n"}},
		"in a subdirectory of cue":     {files: map[string]string{"cue/more/site.cue": "site: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n"}},
		"in a raw multi-line string":   {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nx: #\"\"\"\n\"\"\"\nsite: components: [\"api\"]\n\"\"\"#\n"}, err: "raw string"},
		"listed with the cluster":      {files: map[string]string{"cue/site.cue": "package holos\n\nsite: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n"}, want: []string{"api"}},
		"in two files": {files: map[string]string{
			"cue/site.cue":    "package holos\nsite: clusters: [\"estuary\"]\n",
			"cue/estuary.cue": "package holos\nsite: components: [\"api\"] // the API\n",
		}, want: []string{"api"}},
		"another cluster":                           {files: map[string]string{"cue/site.cue": "site: clusters: [\"tidepool\"]\nsite: components: [\"api\"]\n"}},
		"no directory":                              {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nsite: components: [\"web\"]\n"}},
		"in a comment":                              {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\n// site: components: [\"api\"]\n"}},
		"in another form":                           {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nsite: {\n\tcomponents: [\"api\"]\n}\n"}},
		"not at the top level":                      {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nx: {\n\tsite: components: [\"api\"]\n}\n"}},
		"in a file that is not CUE":                 {files: map[string]string{"cue/README.md": "site: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n"}},
		"a name that is not quoted":                 {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nsite: components: [api]\n"}, err: "not a name in quotes"},
		"in a multi-line string":                    {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nx: \"\"\"\nsite: components: [\"api\"]\n\"\"\"\n"}},
		"in a multi-line string before the cluster": {files: map[string]string{"cue/site.cue": "x: \"\"\"\nsite: clusters: [\"estuary\"]\n\"\"\"\nsite: components: [\"api\"]\n"}},
		"inside a block at the first column":        {files: map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nx: {\nsite: components: [\"api\"]\n}\n"}, err: "inside a block"},
		"inside a list at the first column":         {files: map[string]string{"cue/site.cue": "x: [\nsite: clusters: [\"estuary\"]\n]\n"}, err: "inside a block"},
		"a brace in a string does not open a block": {files: map[string]string{"cue/site.cue": "x: \"{[(\"\nsite: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n"}, want: []string{"api"}},
		"a directory with no CUE file": {files: map[string]string{
			"cue/site.cue":               "site: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n",
			"cue/components/api/api.cue": "",
		}, err: "holds no CUE file"},
	} {
		got, err := siteComponents(with(tc.files), "estuary")
		switch {
		case tc.err != "":
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: %v, want an error that says %q", name, err, tc.err)
			}
		case err != nil:
			t.Errorf("%s: %v", name, err)
		case strings.Join(sortedKeys(got), ",") != strings.Join(tc.want, ","):
			t.Errorf("%s: %v, want %v", name, sortedKeys(got), tc.want)
		}
	}

	// The component's render is the site commit's for the cluster, below
	// its own directory alone.
	got, err := siteComponents(with(map[string]string{"cue/site.cue": "site: clusters: [\"estuary\"]\nsite: components: [\"api\"]\n"}), "estuary")
	if err != nil {
		t.Fatal(err)
	}
	if files := got["api"].files; len(files) != 1 || string(files["components/api/svc.yaml"]) != "kind: Service\n" {
		t.Errorf("the render of api: %q", files)
	}
}

func TestCueStringsBlanksMultiLineStrings(t *testing.T) {
	src := "a: \"\"\"\n\tsite: x\n\t\"\"\"\nb: '''\n\ty\n\t'''\nc: \"z\"\n"
	strs, code := cueStrings(src)
	if len(code) != len(src) || strings.Count(code, "\n") != strings.Count(src, "\n") {
		t.Fatalf("the code %q does not keep the source's length and lines", code)
	}
	if strings.Contains(code, "site") || strings.Contains(code, "y") {
		t.Errorf("the code %q holds a multi-line string's content", code)
	}
	if !strings.Contains(code, `c: "z"`) {
		t.Errorf("the code %q lost a one-line string", code)
	}
	if strings.Join(strs, "|") != "\n\tsite: x\n\t|z" {
		t.Errorf("strings %q", strs)
	}
}

const testRegistry = `package holos

registry: [
	{name: "hello", priority: "required"},
	// {name: "web", priority: "optional", siteOnly: true},
	{name: "api", priority: "optional", siteOnly: true},
	{name: "late", priority: "optional", siteOnly: true},
	{
		name:     "multi"
		siteOnly: true
	},
	{name: "twice", priority: "optional", siteOnly: true},
	{name: "twice", priority: "optional"},
	{name: "public", priority: "optional", siteOnly: true},
	{name: "notsite", priority: "optional", siteOnly: false},
]
`

// The gate refuses a site's component whose entry it cannot read, and with it
// every promotion, so each siteOnly entry of the distro's own registry must be in
// the form it reads.
func TestRegistrySiteOnlyEntries(t *testing.T) {
	registry, err := os.ReadFile("../../holos/registry.cue")
	if err != nil {
		t.Fatal(err)
	}
	_, code := cueStrings(string(registry))
	marked := len(regexp.MustCompile(`siteOnly:[ \t]*true`).FindAllString(code, -1))
	if got := siteOnlyEntries(registry); marked == 0 || len(got) != marked {
		t.Errorf("registry.cue marks %d entries siteOnly, and the gate reads %v: write each on a line of its own", marked, got)
	}
}

func TestSiteOnlyEntries(t *testing.T) {
	if got := strings.Join(siteOnlyEntries([]byte(testRegistry)), ","); got != "api,late,twice,public" {
		t.Errorf("siteOnly entries %s", got)
	}
}

func TestCheckSiteNames(t *testing.T) {
	committed := map[string][]byte{
		"components/argocd-apps/application-hello.yaml": nil,
		"components/hello/svc.yaml":                     nil,
		"components/public/svc.yaml":                    nil,
	}
	for name, tc := range map[string]struct {
		component string
		module    map[string][]byte
		err       string
	}{
		"a siteOnly entry":                {component: "api"},
		"a public component":              {component: "hello", err: "does not mark siteOnly"},
		"an entry in a comment":           {component: "web", err: "does not mark siteOnly"},
		"siteOnly over several lines":     {component: "multi", err: "does not mark siteOnly"},
		"siteOnly: false":                 {component: "notsite", err: "does not mark siteOnly"},
		"an entry of the name twice":      {component: "twice", err: "names 2 times"},
		"the module has its directory":    {component: "api", module: map[string][]byte{"components/api/api.cue": nil}, err: "the distro has holos/components/api/"},
		"the committed render has a file": {component: "public", err: "the distro's committed render holds components/public/svc.yaml"},
	} {
		own := map[string]*siteComponent{tc.component: {name: tc.component}}
		err := checkSiteNames(own, []byte(testRegistry), tc.module, committed)
		switch {
		case tc.err == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)):
			t.Errorf("%s: %v, want an error that says %q", name, err, tc.err)
		}
	}
	own := map[string]*siteComponent{"api": {name: "api"}, "late": {name: "late"}}
	if err := checkSiteNames(own, []byte(testRegistry), nil, committed); err != nil || own["api"].order != 0 || own["late"].order != 1 {
		t.Errorf("the order: %v, %d, %d", err, own["api"].order, own["late"].order)
	}
	err := checkSiteNames(map[string]*siteComponent{"hello": {name: "hello"}}, []byte(strings.Replace(testRegistry, `{name: "hello", priority: "required"}`, `{name: "hello", priority: "required", siteOnly: true}`, 1)), nil, committed)
	if err == nil || !strings.Contains(err.Error(), "committed render holds components/argocd-apps/application-hello.yaml") {
		t.Errorf("a public component's Application: %v", err)
	}
}

// TestSiteComponentFiles checks the files a site's own component adds, which
// the committed render lacks: taken below its directory, each the site
// commit's render of it byte for byte, and its Application the committed
// render's template at the wave the registry keeps for it; refused anywhere
// else, and refused for a component the site commit does not declare and for
// a render with no site.
func TestSiteComponentFiles(t *testing.T) {
	const prefix = "holos/deploy/clusters/estuary/"
	app := func(name, wave, path, repo, rev, project string) string {
		return "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n    annotations:\n        argocd.argoproj.io/sync-wave: \"" + wave + "\"\n    name: " + name +
			"\n    namespace: argocd\nspec:\n    destination:\n        server: https://kubernetes.default.svc\n    project: " + project + "\n    source:\n        path: " + path +
			"\n        repoURL: " + repo + "\n        targetRevision: " + rev +
			"\n    syncPolicy:\n        automated:\n            prune: true\n            selfHeal: true\n        syncOptions:\n            - ServerSideApply=true\n"
	}
	t0 := renderTarget{cluster: "estuary", source: "https://example.invalid/distro", deployPrefix: prefix,
		componentsURL: "oci://quay.example/trusted/components", appsURL: "oci://quay.example/trusted/apps", digest: "sha256:abc"}
	gitApp := func(name, wave string) []byte {
		return []byte(app(name, wave, prefix+"components/"+name, t0.source, "main", "platform"))
	}
	ociApp := func(name, wave string) string {
		return app(name, wave, "components/"+name, t0.componentsURL, t0.digest, "platform")
	}
	// Waves 0 to 4, with 2 unused: api's place in the registry.
	committed := map[string][]byte{
		"components/argocd-apps/application-argocd-apps.yaml": gitApp("argocd-apps", "0"),
		"components/argocd-apps/application-hello.yaml":       gitApp("hello", "1"),
		"components/argocd-apps/application-web.yaml":         gitApp("web", "3"),
		"components/argocd-apps/application-odd.yaml": []byte(strings.Replace(string(gitApp("odd", "4")), "spec:\n",
			"spec:\n    ignoreDifferences:\n        - kind: Secret\n", 1)),
		"components/argocd-apps/svc.yaml": []byte("kind: Service\n"),
		"components/hello/svc.yaml":       []byte("kind: Service\n"),
		"components/web/svc.yaml":         []byte("kind: Service\n"),
		"components/odd/svc.yaml":         []byte("kind: Service\n"),
	}
	// The root syncs argocd-apps' own directory.
	committed["components/argocd-apps/application-argocd-apps.yaml"] = gitApp("argocd-apps", "0")
	siteRender := map[string][]byte{
		"components/api/deployment.yaml":    []byte("kind: Deployment\n"),
		"components/api/crd/buckets.yaml":   []byte("kind: CustomResourceDefinition\n"),
		"components/api/namespace-api.yaml": []byte("kind: Namespace\n"),
	}
	baseComps := map[string][]byte{
		"components/argocd-apps/svc.yaml": []byte("kind: Service\n"),
		"components/hello/svc.yaml":       []byte("kind: Service\n"),
		"components/web/svc.yaml":         []byte("kind: Service\n"),
		"components/odd/svc.yaml":         []byte("kind: Service\n"),
	}
	maps.Copy(baseComps, siteRender)
	baseApps := map[string][]byte{
		"components/argocd-apps/application-hello.yaml": []byte(ociApp("hello", "1")),
		"components/argocd-apps/application-web.yaml":   []byte(ociApp("web", "3")),
		"components/argocd-apps/application-odd.yaml": []byte(strings.Replace(ociApp("odd", "4"), "spec:\n",
			"spec:\n    ignoreDifferences:\n        - kind: Secret\n", 1)),
		"components/argocd-apps/application-api.yaml": []byte(ociApp("api", "2")),
	}
	apiApp := "components/argocd-apps/application-api.yaml"
	for name, tc := range map[string]struct {
		components []string // the site commit's own components; nil for a render with no site
		comps      map[string]string
		apps       map[string]string
		render     map[string]string // changes to the site commit's render of api
		fails      string
		added      int
	}{
		"the component's files and Application":       {components: []string{"api"}, added: 4},
		"a component the site does not declare":       {components: []string{"web2"}, fails: "components/api/deployment.yaml is in the components artifact but not committed"},
		"a render with no site":                       {fails: "but not committed"},
		"a file of another component":                 {components: []string{"api"}, comps: map[string]string{"components/hello/extra.yaml": "kind: ConfigMap\n"}, fails: "components/hello/extra.yaml is in the components artifact but not committed"},
		"a file beside the components":                {components: []string{"api"}, comps: map[string]string{"api/x.yaml": "kind: ConfigMap\n"}, fails: "api/x.yaml is in the components artifact but not committed"},
		"a tampered file":                             {components: []string{"api"}, comps: map[string]string{"components/api/deployment.yaml": "kind: Deployment\nspec: {replicas: 9}\n"}, fails: "components/api/deployment.yaml, a file of the site's component api, is not the site commit's render of it"},
		"an extra file":                               {components: []string{"api"}, comps: map[string]string{"components/api/extra.yaml": "kind: ConfigMap\n"}, fails: "components/api/extra.yaml, a file of the site's component api, is not in the site commit's"},
		"a missing file":                              {components: []string{"api"}, comps: map[string]string{"components/api/crd/buckets.yaml": ""}, fails: "components/api/crd/buckets.yaml, a file of the site commit's render of its component api, is not in the components artifact"},
		"a stale site render":                         {components: []string{"api"}, render: map[string]string{"components/api/deployment.yaml": "kind: Deployment\nold: true\n"}, fails: "is not the site commit's render of it"},
		"an Application in the component's directory": {components: []string{"api"}, comps: map[string]string{"components/api/app.yaml": ociApp("x", "9")}, render: map[string]string{"components/api/app.yaml": ociApp("x", "9")}, fails: "is not YAML or holds an Application"},
		"its Application syncs another directory":     {components: []string{"api"}, apps: map[string]string{apiApp: strings.Replace(ociApp("api", "2"), "path: components/api", "path: components/hello", 1)}, fails: "differs from the committed one"},
		"its Application syncs git":                   {components: []string{"api"}, apps: map[string]string{apiApp: app("api", "2", "components/api", t0.source, "main", "platform")}, fails: "differs from the committed one"},
		"its Application in another project":          {components: []string{"api"}, apps: map[string]string{apiApp: app("api", "2", "components/api", t0.componentsURL, t0.digest, "other")}, fails: "differs from the committed one"},
		"its Application under another name":          {components: []string{"api"}, apps: map[string]string{apiApp: ociApp("hello", "2")}, fails: "Application hello in place of the committed Application api"},
		"its Application at another wave":             {components: []string{"api"}, apps: map[string]string{apiApp: ociApp("api", "5")}, fails: "differs from the committed one"},
		"its Application with no automated sync": {components: []string{"api"}, apps: map[string]string{apiApp: strings.Replace(ociApp("api", "2"),
			"        automated:\n            prune: true\n            selfHeal: true\n", "", 1)}, fails: "differs from the committed one"},
		"its Application with another sync option": {components: []string{"api"}, apps: map[string]string{apiApp: strings.Replace(ociApp("api", "2"),
			"ServerSideApply=true", "Replace=true", 1)}, fails: "differs from the committed one"},
		"its Application with an annotation": {components: []string{"api"}, apps: map[string]string{apiApp: strings.Replace(ociApp("api", "2"),
			"    annotations:\n", "    annotations:\n        argocd.argoproj.io/compare-options: IgnoreExtraneous\n", 1)}, fails: "differs from the committed one"},
		"its Application with ignoreDifferences": {components: []string{"api"}, apps: map[string]string{apiApp: strings.Replace(ociApp("api", "2"), "spec:\n",
			"spec:\n    ignoreDifferences:\n        - kind: Secret\n", 1)}, fails: "differs from the committed one"},
		"its Application with a finalizer": {components: []string{"api"}, apps: map[string]string{apiApp: strings.Replace(ociApp("api", "2"), "    name: api\n",
			"    name: api\n    finalizers:\n        - resources-finalizer.argocd.argoproj.io\n", 1)}, fails: "differs from the committed one"},
		"no Application": {components: []string{"api"}, apps: map[string]string{apiApp: ""}, fails: "has files in the components artifact but no Application"},
		"its Application in another directory": {components: []string{"api"}, apps: map[string]string{
			apiApp:                                "",
			"components/api/application-api.yaml": ociApp("api", "2"),
		}, fails: "components/api/application-api.yaml is in the apps artifact but is no committed Application"},
		"its Application syncing a directory the artifact lacks": {components: []string{"api"}, comps: map[string]string{
			"components/api/deployment.yaml": "", "components/api/crd/buckets.yaml": "", "components/api/namespace-api.yaml": "",
		}, render: map[string]string{
			"components/api/deployment.yaml": "", "components/api/crd/buckets.yaml": "", "components/api/namespace-api.yaml": "",
		}, fails: "no directory of the components artifact"},
		"neither files nor an Application leaves its wave unused": {components: []string{"api"}, apps: map[string]string{apiApp: ""}, comps: map[string]string{
			"components/api/deployment.yaml": "", "components/api/crd/buckets.yaml": "", "components/api/namespace-api.yaml": "",
		}, render: map[string]string{
			"components/api/deployment.yaml": "", "components/api/crd/buckets.yaml": "", "components/api/namespace-api.yaml": "",
		}, fails: "no Application holds sync wave 2"},
		"a committed file still differs": {components: []string{"api"}, comps: map[string]string{"components/hello/svc.yaml": "kind: Pod\n"}, fails: "components/hello/svc.yaml"},
	} {
		comps, apps, render := maps.Clone(baseComps), maps.Clone(baseApps), maps.Clone(siteRender)
		for _, c := range []struct {
			m  map[string][]byte
			to map[string]string
		}{{comps, tc.comps}, {apps, tc.apps}, {render, tc.render}} {
			for p, s := range c.to {
				c.m[p] = []byte(s)
				if s == "" {
					delete(c.m, p)
				}
			}
		}
		var sub *substitution
		if tc.components != nil {
			sub = newSubstitution()
			for i, c := range tc.components {
				sub.components[c] = &siteComponent{name: c, order: i, files: map[string][]byte{}}
				if c == "api" {
					sub.components[c].files = render
				}
			}
		}
		err := checkRender(committed, comps, apps, t0, sub)
		switch {
		case tc.fails == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
			t.Errorf("%s: %v, want a refusal that says %q", name, err, tc.fails)
		case tc.fails == "" && sub.added != tc.added:
			t.Errorf("%s: %d files added, want %d", name, sub.added, tc.added)
		}
	}
	// A site component the distro does not render on the cluster has no
	// unused wave below the last to fill: the worker cannot add it after
	// the last.
	full := maps.Clone(committed)
	full["components/argocd-apps/application-mid.yaml"] = gitApp("mid", "2")
	full["components/mid/svc.yaml"] = []byte("kind: Service\n")
	comps, apps := maps.Clone(baseComps), maps.Clone(baseApps)
	comps["components/mid/svc.yaml"] = []byte("kind: Service\n")
	apps["components/argocd-apps/application-mid.yaml"] = []byte(ociApp("mid", "2"))
	apps[apiApp] = []byte(ociApp("api", "5"))
	sub := newSubstitution()
	sub.components["api"] = &siteComponent{name: "api", files: maps.Clone(siteRender)}
	if err := checkRender(full, comps, apps, t0, sub); err == nil || !strings.Contains(err.Error(), "no unused sync wave") {
		t.Errorf("a site component past the last wave: %v, want a refusal that says %q", err, "no unused sync wave")
	}
}
