package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	siteDeployDir = "deploy/clusters/estuary/"
	ownedCUE      = siteCUE + "\nsite: owns: [\"estuary\"]\n"
	ownedPins     = "package pins\n\npins: estuary: {owner: \"site\"}\n"
	pinsSchema    = "package pins\n\npins: [string]: {...}\n"
)

// siteComponentFiles is the site's committed render of estuary at rev but its
// Applications and AppProjects, as committedComponents is the distro's.
func (f *fixture) siteComponentFiles(rev string) map[string]string {
	files := map[string]string{}
	for _, p := range strings.Fields(f.siteGit("ls-tree", "-r", "--name-only", rev, "--", siteDeployDir)) {
		rel := strings.TrimPrefix(p, siteDeployDir)
		if !strings.HasPrefix(rel, "components/argocd-apps/") {
			files[rel] = f.siteGit("show", rev+":"+p) + "\n"
		}
	}
	return files
}

// siteCommitOf commits files as all the site has in cue/ and deploy/.
func (f *fixture) siteCommitOf(name, key string, files map[string]string) {
	f.t.Helper()
	for _, dir := range []string{"cue", "deploy"} {
		if err := os.RemoveAll(filepath.Join(f.siteDir, dir)); err != nil {
			f.t.Fatal(err)
		}
	}
	for p, data := range files {
		writeFile(f.t, filepath.Join(f.siteDir, p), data)
	}
	f.siteCommit(name, key)
}

// moveCommit commits the distro without the files at paths.
func (f *fixture) moveCommit(name string, paths ...string) {
	f.t.Helper()
	f.git(append([]string{"rm", "-q", "-r", "--"}, paths...)...)
	f.git("-c", "user.signingkey="+f.trusted, "commit", "-q", "-S", "-m", name)
	f.commits[name] = f.git("rev-parse", "HEAD")
}

// TestPromoteOwned moves estuary from the distro to a site that owns it.
func TestPromoteOwned(t *testing.T) {
	f := newFixture(t)
	f.addSite()
	f.write("holos/pins/pins.cue", pinsSchema)
	f.commit("before", f.trusted)
	f.sitePin = f.commits["before"] + "\n"
	f.siteCommit("pins-before", f.trusted)

	// The site's files once it owns estuary: its render is the distro's with
	// the site's values in place of the examples.
	owned := map[string]string{"cue/site.cue": ownedCUE, "cue/pins/estuary.cue": ownedPins, "cue/pins/README.md": "The pins.\n",
		// The CUE modules that the site pins, which promote has no use for.
		"cue/cue.mod/module.cue": "module: \"example.com/holos\"\ndeps: \"packages.example.com/note@v0\": v: \"v0.1.0\"\n",
		"cue/cue.mod/holos.sum":  "packages.example.com/note@v0 v0.1.0\n",
		"cue/cue.mod/holos.keys": "packages.example.com/... key\n",
	}
	for _, p := range strings.Fields(f.git("ls-tree", "-r", "--name-only", "HEAD", "--", deployDir)) {
		owned[strings.TrimPrefix(p, "holos/")] = f.git("show", "HEAD:"+p) + "\n"
	}
	service := siteDeployDir + "components/hello/service.yaml"
	for example, value := range siteValuesFor {
		owned[service] = strings.ReplaceAll(owned[service], example, value)
	}
	with := func(edit func(map[string]string)) map[string]string {
		files := maps.Clone(owned)
		edit(files)
		return files
	}

	// The distro still holds estuary while the site owns another cluster:
	// estuary promotes as before.
	f.siteCommitOf("owns-another-first", f.trusted, map[string]string{
		"cue/site.cue": strings.Replace(ownedCUE, `owns: ["estuary"]`, `owns: ["other"]`, 1),
	})

	const pins = "holos/pins/estuary.cue"
	f.moveCommit("render-left", pins)
	f.git("checkout", "-q", f.commits["before"], "--", pins)
	f.moveCommit("pins-left", deployDir)
	f.moveCommit("moved", pins)
	f.sitePin = f.commits["moved"] + "\n"

	f.siteCommitOf("not-owned", f.trusted, with(func(m map[string]string) { m["cue/site.cue"] = siteCUE }))
	f.siteCommitOf("owns-another", f.trusted, with(func(m map[string]string) {
		m["cue/site.cue"] = strings.Replace(ownedCUE, `owns: ["estuary"]`, `owns: ["other"]`, 1)
	}))
	f.siteCommitOf("in-a-struct", f.trusted, with(func(m map[string]string) {
		m["cue/site.cue"] = siteCUE + "\nsite: {\n\towns: [\"estuary\"]\n}\n"
	}))
	f.siteCommitOf("not-listed", f.trusted, with(func(m map[string]string) {
		m["cue/site.cue"] = strings.Replace(ownedCUE, `clusters: ["estuary"]`, `clusters: ["other"]`, 1)
	}))
	f.siteCommitOf("no-pins", f.trusted, with(func(m map[string]string) { delete(m, "cue/pins/estuary.cue") }))
	f.siteCommitOf("pins-schema", f.trusted, with(func(m map[string]string) { m["cue/pins/pins.cue"] = "package pins\n" }))
	f.siteCommitOf("no-render", f.trusted, with(func(m map[string]string) {
		maps.DeleteFunc(m, func(p, _ string) bool { return strings.HasPrefix(p, "deploy/") })
	}))
	f.siteCommitOf("part-render", f.trusted, with(func(m map[string]string) {
		maps.DeleteFunc(m, func(p, _ string) bool { return strings.HasPrefix(p, siteDeployDir+"components/argocd-apps/") })
	}))
	f.siteCommitOf("unsigned", "", owned)
	f.siteCommitOf("other-key", f.other, owned)
	f.siteCommitOf("owned", f.trusted, owned)

	// The floor: estuary rendered from the distro, with the site's values.
	floor := f.pushWith("before", pushOpts{site: "pins-before", lieComponents: substituted(siteValuesFor)})
	if res, err := f.promote(floor, "worker", nil, append(f.siteFlags(), "--allow-no-floor")...); err != nil || !res.Promoted {
		t.Fatalf("the floor: %v", err)
	}

	other := f.pushWith("before", pushOpts{site: "owns-another-first", lieComponents: substituted(siteValuesFor)})
	if res, err := f.promote(other, "worker", nil, f.siteFlags()...); err != nil || !res.Promoted || res.AlreadyPromoted {
		t.Fatalf("estuary, which the distro holds, with another cluster owned: %v", err)
	}

	full := func(m map[string]string) {
		clear(m)
		maps.Copy(m, f.siteComponentFiles(f.siteCommits["owned"]))
	}
	hello := "components/argocd-apps/application-hello.yaml"
	for _, tc := range []struct {
		name         string
		distro, site string
		opts         pushOpts
		gate, says   string
	}{
		{"a changed byte", "moved", "owned", pushOpts{lieComponents: func(m map[string]string) {
			m["components/hello/deployment.yaml"] += "#\n"
		}}, gateCommitted, "deployment.yaml in the components artifact is not the committed file"},
		{"an example value in place of the site's", "moved", "owned", pushOpts{lieComponents: func(m map[string]string) {
			m["components/hello/service.yaml"] = committedService
		}}, gateCommitted, "service.yaml in the components artifact is not the committed file"},
		{"another value of the site's", "moved", "owned", pushOpts{lieComponents: func(m map[string]string) {
			m["components/hello/service.yaml"] = strings.ReplaceAll(m["components/hello/service.yaml"], "203.0.113.15", "203.0.113.16")
		}}, gateCommitted, "service.yaml in the components artifact is not the committed file"},
		{"an added file", "moved", "owned", pushOpts{lieComponents: func(m map[string]string) {
			m["components/hello/role.yaml"] = "kind: ClusterRole\n"
		}}, gateCommitted, "role.yaml is in the components artifact but not committed"},
		{"a missing file", "moved", "owned", pushOpts{lieComponents: func(m map[string]string) {
			delete(m, "components/hello/service.yaml")
		}}, gateCommitted, "service.yaml is committed but not in the components artifact"},
		{"an added Application", "moved", "owned", pushOpts{lieApps: func(m map[string]string, _ string) {
			m["components/argocd-apps/application-more.yaml"] = strings.ReplaceAll(m[hello], "name: hello", "name: more")
		}}, gateCommitted, "application-more.yaml is in the apps artifact but is no committed Application"},
		{"an Application that syncs from elsewhere", "moved", "owned", pushOpts{lieApps: func(m map[string]string, digest string) {
			m[hello] = strings.ReplaceAll(m[hello], digest, "main")
		}}, gateCommitted, "Application hello differs from the committed one"},

		{"in both places", "before", "owned", pushOpts{}, gateCommitted, "never in both"},
		{"its render in both places", "render-left", "owned", pushOpts{}, gateCommitted, "never in both"},
		{"its pins in both places", "pins-left", "owned", pushOpts{}, gateCommitted, "never in both"},
		{"in neither place", "moved", "not-owned", pushOpts{}, gateCommitted, "does not list it in site: owns"},
		{"another cluster owned", "moved", "owns-another", pushOpts{}, gateCommitted, "does not list it in site: owns"},
		{"owned in another form", "moved", "in-a-struct", pushOpts{}, gateCommitted, "holds an owns: that is not a line"},
		{"owned in another form, and in the distro", "before", "in-a-struct", pushOpts{}, gateCommitted, "holds an owns: that is not a line"},
		{"owned and not a cluster of the site", "moved", "not-listed", pushOpts{}, gateCommitted, "site: clusters does not"},
		{"no render", "moved", "no-render", pushOpts{lieComponents: full}, gateCommitted, "holds no render of estuary"},
		{"a part of the render", "moved", "part-render", pushOpts{}, gateCommitted, "no root Application"},
		{"no pins", "moved", "no-pins", pushOpts{}, gateCommitted, "holds no cue/pins/estuary.cue"},
		{"pins in place of the distro's", "moved", "pins-schema", pushOpts{}, gatePins, "cue/pins/pins.cue is a file of the distro's pins too"},

		{"an unsigned site commit", "moved", "unsigned", pushOpts{}, gateSiteSigned, "not signed"},
		{"a site commit signed by a key not committed", "moved", "other-key", pushOpts{}, gateSiteSigned, "not in signing-keys/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.opts.site, tc.opts.owned = tc.site, true
			c := f.pushWith(tc.distro, tc.opts)
			res, err := f.promote(c, "worker", nil, f.siteFlags()...)
			f.refused(res, err, c, tc.gate, tc.says)
		})
	}

	c := f.pushWith("moved", pushOpts{site: "owned", owned: true})
	t.Run("pins of another cluster", func(t *testing.T) {
		f.pinned = []string{"other"}
		defer func() { f.pinned = []string{"estuary"} }()
		res, err := f.promote(c, "worker", nil, f.siteFlags()...)
		f.refused(res, err, c, gatePins, "hold no pins of estuary")
	})

	t.Run("pins that do not evaluate", func(t *testing.T) {
		res, err := f.promote(c, "worker", errPinsRead, f.siteFlags()...)
		f.refused(res, err, c, gatePins, "run it by hand for the cause")
		if strings.Contains(err.Error(), "api.alpha.test") {
			t.Errorf("the refusal names a value of the site: %v", err)
		}
	})
	t.Run("another form of the cluster's name", func(t *testing.T) {
		for _, name := range []string{"estuary/", "./estuary", "estuary/components", "../clusters/estuary", "MARINA", "estuary*"} {
			c := c
			c.Cluster = name
			res, err := f.promote(c, "worker", nil, f.siteFlags()...)
			f.refused(res, err, c, gateCandidate, "is not a cluster's name")
		}
	})

	// Until the site's own render is promoted, the last promoted is not owned.
	unchanged := func(site string) (*unchangedResult, error) {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), append([]string{"unchanged", "--cluster", "estuary", "--registry", f.host,
			"--holos", filepath.Join(f.dir, "holos"), "--main", f.mainRef(), "--site-revision", f.siteCommits[site]}, f.siteFlags()...),
			nil, &stdout, &stderr, func(string) string { return "" }, deps{plainHTTP: true})
		if err != nil {
			return nil, err
		}
		var res unchangedResult
		if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
			t.Fatalf("%v: %s", err, stdout.String())
		}
		return &res, nil
	}
	if res, err := unchanged("owned"); err != nil || res.Unchanged {
		t.Errorf("unchanged since a render the site does not own: %+v, %v", res, err)
	}

	// The honest render follows the floor the distro's render made.
	res, err := f.promote(c, "worker", nil, f.siteFlags()...)
	if err != nil || !res.Promoted || res.AlreadyPromoted {
		t.Fatalf("the owned cluster: %v %+v", err, res)
	}
	if want := map[string]string{"estuary.cue": ownedPins, "pins.cue": pinsSchema}; !maps.Equal(f.pinFiles, want) {
		t.Errorf("verify-pins read the pins %v, want %v", f.pinFiles, want)
	}
	for _, g := range res.Gates {
		if g.Gate == gateCommitted && !strings.Contains(g.Detail, "the site's committed render of estuary") {
			t.Errorf("committed-render: %q", g.Detail)
		}
	}
	siteRev := f.siteCommits["owned"]
	for _, d := range f.attestationOf(t, "apps", c.Apps.Digest).Predicate.BuildDefinition.ResolvedDependencies {
		if d.Name != depPins {
			continue
		}
		if want := "git+" + f.siteDir + "@" + siteRev + "#cue/pins/estuary.cue"; d.URI != want {
			t.Errorf("the attestation's pins are %s, want %s", d.URI, want)
		}
		if want := f.siteGit("rev-parse", siteRev+":cue/pins/estuary.cue"); d.Digest["gitBlob"] != want {
			t.Errorf("the attestation's pins have the blob %s, want %s", d.Digest["gitBlob"], want)
		}
	}

	// The next commits of the site change what estuary runs, or do not.
	f.siteCommitOf("elsewhere", f.trusted, with(func(m map[string]string) {
		m["cue/pins/other.cue"] = "package pins\n"
		m["deploy/clusters/other/a.yaml"] = "a: b\n"
	}))
	f.siteCommitOf("source-alone", f.trusted, with(func(m map[string]string) { m["cue/more.cue"] = "package holos\n" }))
	f.siteCommitOf("new-pins", f.trusted, with(func(m map[string]string) { m["cue/pins/estuary.cue"] += "// more\n" }))
	f.siteCommitOf("new-render", f.trusted, with(func(m map[string]string) { m[service] += "# more\n" }))
	f.siteCommitOf("new-file", f.trusted, with(func(m map[string]string) { m[siteDeployDir+"components/hello/more.yaml"] = "a: b\n" }))
	for site, want := range map[string]bool{"owned": true, "elsewhere": true, "source-alone": false, "new-pins": false, "new-render": false, "new-file": false} {
		if res, err := unchanged(site); err != nil || res.Unchanged != want || res.Last.SiteRevision != siteRev {
			t.Errorf("%s: unchanged says %+v, %v, want %v", site, res, err, want)
		}
	}
	// A commit from before the last promoted is not called unchanged.
	if res, err := unchanged("other-key"); err == nil {
		t.Errorf("an older commit: %+v, want an error", res)
	}

	// The site cannot give the cluster up: the distro holds no render of it.
	f.siteCommitOf("given-up", f.trusted, with(func(m map[string]string) { m["cue/site.cue"] = siteCUE }))
	if res, err := unchanged("given-up"); err != nil || res.Unchanged {
		t.Errorf("given up: %+v, %v", res, err)
	}
	c = f.pushWith("moved", pushOpts{site: "given-up", owned: true})
	res, err = f.promote(c, "worker", nil, f.siteFlags()...)
	f.refused(res, err, c, gateCommitted, "does not list it in site: owns")
}

func TestSiteOwns(t *testing.T) {
	const clusters = "package holos\n\nsite: clusters: [\"estuary\", \"other\"]\n"
	for name, tc := range map[string]struct {
		cue   string
		owned bool
		err   string
	}{
		"no list":          {cue: clusters},
		"listed":           {cue: clusters + "site: owns: [\"estuary\"] // ours\n", owned: true},
		"listed second":    {cue: clusters + "site: owns: [\"other\", \"estuary\"]\n", owned: true},
		"another":          {cue: clusters + "site: owns: [\"other\"]\n"},
		"empty":            {cue: clusters + "site: owns: []\n"},
		"in a comment":     {cue: clusters + "// site: owns: [\"estuary\"]\n"},
		"in a string":      {cue: clusters + "x: \"\"\"\nsite: owns: [\"estuary\"]\n\"\"\"\n"},
		"not a cluster":    {cue: "package holos\nsite: owns: [\"estuary\"]\n", err: "site: clusters does not"},
		"in a block":       {cue: clusters + "x: {\nsite: owns: [\"estuary\"]\n}\n", err: "inside a block"},
		"in a struct":      {cue: clusters + "site: {owns: [\"estuary\"]}\n", err: "not a line"},
		"on many lines":    {cue: clusters + "site: owns: [\n\t\"estuary\",\n]\n", err: "not a line"},
		"a quoted label":   {cue: clusters + "site: \"owns\": [\"estuary\"]\n", err: "not a line"},
		"an expression":    {cue: clusters + "site: owns: [for k, _ in clusters {k}]\n", err: "not a name in quotes"},
		"carriage returns": {cue: strings.ReplaceAll(clusters+"site: owns: [\"estuary\"]\n", "\n", "\r\n"), err: "carriage return"},
		"of another thing": {cue: "package holos\nteam: owns: [\"estuary\"]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			owned, err := siteOwns(map[string][]byte{"cue/site.cue": []byte(tc.cue)}, "estuary")
			if tc.err == "" && err != nil || tc.err != "" && (err == nil || !strings.Contains(err.Error(), tc.err)) {
				t.Fatalf("error %v, want %q", err, tc.err)
			}
			if owned != tc.owned {
				t.Errorf("owned %v, want %v", owned, tc.owned)
			}
		})
	}
}

// TestArgoDocs: neither a list nor a malformed file hides an Application, and
// no error quotes a value of the file.
func TestArgoDocs(t *testing.T) {
	const app = "{apiVersion: argoproj.io/v1alpha1, kind: Application}"
	for name, data := range map[string]string{
		"a list":           "apiVersion: v1\nkind: List\nitems: [" + app + "]\n",
		"a list in a list": "apiVersion: v1\nkind: List\nitems: [{kind: List, items: [" + app + "]}]\n",
		"a duplicate key":  "api.alpha.test: 1\napi.alpha.test: 2\n",
	} {
		if _, _, err := argoDocs([]byte(data)); err == nil || strings.Contains(err.Error(), "api.alpha.test") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, isArgo, err := argoDocs([]byte("apiVersion: v1\nkind: List\nitems: [{apiVersion: v1, kind: Service}]\n")); err != nil || isArgo {
		t.Errorf("a list of other objects: argo %v, %v", isArgo, err)
	}
}
