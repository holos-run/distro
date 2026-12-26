package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The fixture's site: every value here is an example value, as every value
// of a test in this repository is. The committed render holds the module's
// defaults from 192.0.2.0/24 and example.com, and the site's render holds
// values from 198.51.100.0/24, 203.0.113.0/24 and .test in their place.
const (
	siteNetwork = `{
  "nodeSubnet": "198.51.100.0/24",
  "gateway": "198.51.100.1",
  "reservations": [
    {"name": "ingress", "first": "203.0.113.10", "last": "203.0.113.20"}
  ]
}
`
	siteCUE = `package holos

site: clusters: ["estuary"]

clusters: estuary: apiServer: host: "api.alpha.test"
`
	// committedService is a file of the committed render with example
	// values: an address in a URL, a name, an address, and a CIDR.
	committedService = `apiVersion: v1
kind: Service
metadata:
    annotations:
        endpoint: https://192.0.2.70:6443
        host: api.alpha.example.com
    name: hello
spec:
    loadBalancerIP: 192.0.2.38
    pool: 192.0.2.0/24
`
)

// siteValuesFor are the values the site's render holds in place of the
// examples: 198.51.100.70 and 198.51.100.0 are in the site's nodeSubnet,
// 203.0.113.15 in its ingress reservation, and api.alpha.test in its CUE.
var siteValuesFor = map[string]string{
	"192.0.2.70":            "198.51.100.70",
	"api.alpha.example.com": "api.alpha.test",
	"192.0.2.38":            "203.0.113.15",
	"192.0.2.0/24":          "198.51.100.0/24",
}

func (f *fixture) siteGit(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.siteDir
	cmd.Env = f.env()
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// siteCommit commits a change to the site, signed with key or unsigned.
func (f *fixture) siteCommit(name, key string) {
	f.t.Helper()
	writeFile(f.t, f.siteDir+"/clusters/estuary/"+name+".txt", name+"\n")
	pin := filepath.Join(f.siteDir, sitePinFile)
	if f.sitePin == "" {
		os.RemoveAll(pin)
	} else {
		writeFile(f.t, pin, f.sitePin)
	}
	f.siteGit("add", "-A")
	if key == "" {
		f.siteGit("commit", "-q", "--no-gpg-sign", "-m", name)
	} else {
		f.siteGit("-c", "user.signingkey="+key, "commit", "-q", "-S", "-m", name)
	}
	f.siteCommits[name] = f.siteGit("rev-parse", "HEAD")
}

// addSite gives the fixture a commit cex on the distro's main whose committed
// render holds example values, and a site repository, s1 to s3 on its main, s3
// unsigned, and off-main on a branch, each pinning cex.
func (f *fixture) addSite() {
	f.t.Helper()
	f.write(deployDir+"components/hello/service.yaml", committedService)
	f.commit("cex", f.trusted)
	f.sitePin = f.commits["cex"] + "\n"
	f.siteDir = f.t.TempDir()
	f.siteCommits = map[string]string{}
	f.siteGit("init", "-q", "-b", "main")
	f.siteGit("config", "user.name", "Test")
	f.siteGit("config", "user.email", "test@example.com")
	f.siteGit("config", "commit.gpgsign", "false")
	writeFile(f.t, f.siteDir+"/network.json", siteNetwork)
	writeFile(f.t, f.siteDir+"/cue/site.cue", siteCUE)
	f.siteCommit("s1", f.trusted)
	f.siteGit("branch", "side")
	f.siteCommit("s2", f.trusted)
	f.siteCommit("s3", "")
	f.siteGit("checkout", "-q", "side")
	f.siteCommit("off-main", f.trusted)
	f.siteGit("checkout", "-q", "main")
}

// siteFlags name the fixture's site repository.
func (f *fixture) siteFlags() []string {
	return []string{"--site-source", f.siteDir, "--site", f.siteDir, "--site-main", "refs/heads/main"}
}

// substituted replaces the examples of the components with the site's values.
func substituted(values map[string]string) func(map[string]string) {
	return func(files map[string]string) {
		for p, data := range files {
			for ex, v := range values {
				data = strings.ReplaceAll(data, ex, v)
			}
			files[p] = data
		}
	}
}

func TestPromoteSite(t *testing.T) {
	f := newFixture(t)
	f.addSite()
	site := func(name string, values map[string]string) pushOpts {
		return pushOpts{site: name, lieComponents: substituted(values)}
	}

	// The floor: cex with no site directory, by hand.
	plain := f.push("cex")
	if res, err := f.promote(plain, "worker", nil, "--allow-no-floor"); err != nil || !res.Promoted {
		t.Fatalf("the plain render: %v", err)
	}

	// A render with a site directory needs the site, and a cluster that
	// renders with one refuses a render without.
	s1 := f.pushWith("cex", site("s1", siteValuesFor))
	res, err := f.promote(s1, "worker", nil)
	f.refused(res, err, s1, gateCandidate, "--site-source")
	res, err = f.promote(plain, "worker", nil, f.siteFlags()...)
	f.gateFailed(res, gateCandidate, "no site directory")

	// The first render with the site follows the plain floor, at the same
	// distro commit.
	res, err = f.promote(s1, "worker", nil, f.siteFlags()...)
	if err != nil || !res.Promoted || res.AlreadyPromoted {
		t.Fatalf("the first render with the site: %v %+v", err, res)
	}
	for _, g := range res.Gates {
		if g.Gate == gateCommitted && !strings.Contains(g.Detail, "4 example values replaced") {
			t.Errorf("committed-render: %q", g.Detail)
		}
		for _, v := range siteValuesFor {
			if strings.Contains(g.Detail, v) {
				t.Errorf("gate %s names a site value: %q", g.Gate, g.Detail)
			}
		}
	}
	gates := map[string]bool{}
	for _, g := range res.Gates {
		gates[g.Gate] = g.Passed
	}
	if !gates[gateSiteSigned] || !gates[gateSiteOnMain] || !gates[gateSitePin] {
		t.Errorf("the site gates: %+v", res.Gates)
	}
	if !strings.Contains(s1.Tag, ".") || !strings.HasSuffix(s1.Tag, "-"+f.siteCommits["s1"][:12]) {
		t.Errorf("the tag %s does not name the site commit", s1.Tag)
	}
	for _, kind := range []string{"components", "apps"} {
		st := f.attestationOf(t, kind, f.inTrusted(kind, s1.Tag))
		ep := st.Predicate.BuildDefinition.ExternalParameters
		if ep.Site == nil || ep.Site.Revision != f.siteCommits["s1"] || ep.Site.Source != f.siteDir {
			t.Errorf("the %s attestation's site: %+v", kind, ep.Site)
		}
		if st.siteRevision() != f.siteCommits["s1"] {
			t.Errorf("the %s attestation names the site commit %q in its dependencies", kind, st.siteRevision())
		}
	}

	// The same pair again is already promoted.
	res, err = f.promote(s1, "worker", nil, f.siteFlags()...)
	if err != nil || !res.AlreadyPromoted {
		t.Fatalf("again: %v %+v", err, res)
	}
	if res.Last == nil || res.Last.SiteRevision != f.siteCommits["s1"] {
		t.Errorf("the floor: %+v", res.Last)
	}

	// A site render given to promote with no site, after a floor with a
	// site, or with a site revision that is no commit hash, is refused at
	// the floor, not ordered in a checkout promote does not have.
	other := f.pushWith("cex", site("s2", siteValuesFor))
	res, err = f.promote(other, "worker", nil)
	f.gateFailed(res, gateNewer, "cannot be ordered")
	other.Site.Revision = "not-a-commit"
	res, err = f.promote(other, "worker", nil, f.siteFlags()...)
	f.gateFailed(res, gateNewer, "not a full commit hash")

	// A render with no site directory cannot follow one with it.
	res, err = f.promote(plain, "worker", nil)
	f.gateFailed(res, gateNewer, "is a render with no site directory")

	// A newer site commit, at the same distro commit, is newer.
	s2 := f.pushWith("cex", site("s2", siteValuesFor))
	if res, err := f.promote(s2, "worker", nil, f.siteFlags()...); err != nil || !res.Promoted || res.AlreadyPromoted {
		t.Fatalf("s2: %v %+v", err, res)
	}

	// An older site commit is not, though its tag is new.
	res, err = f.promote(f.pushWith("cex", site("s1", siteValuesFor)), "worker", nil, f.siteFlags()...)
	f.gateFailed(res, gateNewer, "the site: ")

	// An unsigned site commit, and one off the site's main.
	s3 := f.pushWith("cex", site("s3", siteValuesFor))
	res, err = f.promote(s3, "worker", nil, f.siteFlags()...)
	f.refused(res, err, s3, gateSiteSigned, "not signed")
	off := f.pushWith("cex", site("off-main", siteValuesFor))
	res, err = f.promote(off, "worker", nil, f.siteFlags()...)
	f.refused(res, err, off, gateSiteOnMain, "not reachable")

	// A value the site does not hold, and a change outside the examples.
	f.siteGit("-c", "user.signingkey="+f.trusted, "commit", "-q", "-S", "--allow-empty", "-m", "s4")
	f.siteCommits["s4"] = f.siteGit("rev-parse", "HEAD")
	bad := map[string]string{}
	for k, v := range siteValuesFor {
		bad[k] = v
	}
	bad["192.0.2.38"] = "203.0.113.99"
	c := f.pushWith("cex", site("s4", bad))
	res, err = f.promote(c, "worker", nil, f.siteFlags()...)
	f.refused(res, err, c, gateCommitted, "not the site's values")
	if strings.Contains(res.Gates[2].Detail, "203.0.113.99") {
		t.Errorf("the refusal names the value: %q", res.Gates[2].Detail)
	}
	o := site("s4", siteValuesFor)
	o.lieComponents = func(files map[string]string) {
		substituted(siteValuesFor)(files)
		files["components/hello/service.yaml"] += "extra: true\n"
	}
	c = f.pushWith("cex", o)
	res, err = f.promote(c, "worker", nil, f.siteFlags()...)
	f.refused(res, err, c, gateCommitted, "outside its example values")

	// The site annotation must name the candidate's site commit.
	c = f.pushWith("cex", site("s4", siteValuesFor))
	c.Site.Revision = f.siteCommits["s2"]
	res, err = f.promote(c, "worker", nil, f.siteFlags()...)
	f.gateFailed(res, gateCandidate, siteAnnotation)

	// check-source checks the site commit too.
	ctx := context.Background()
	co, err := openCheckout(ctx, f.dir+"/holos")
	if err != nil {
		t.Fatal(err)
	}
	siteCo, err := openSiteCheckout(ctx, f.siteDir)
	if err != nil {
		t.Fatal(err)
	}
	p := &promoter{co: co, source: f.dir, mainRef: "refs/heads/main", stderr: &strings.Builder{},
		site: &siteRepo{co: siteCo, source: f.siteDir, mainRef: "refs/heads/main"}}
	if r, err := p.checkSource(ctx, f.commits["cex"], f.siteCommits["s2"]); err != nil || !r.Passed || len(r.Gates) != 6 || r.Site != f.siteCommits["s2"] {
		t.Errorf("check-source of cex and s2: %v %+v", err, r)
	}
	if _, err := p.checkSource(ctx, f.commits["cex"], f.siteCommits["s3"]); err == nil || !strings.Contains(err.Error(), gateSiteSigned) {
		t.Errorf("check-source of an unsigned site commit: %v", err)
	}
	if _, err := p.checkSource(ctx, f.commits["cex"], f.siteCommits["off-main"]); err == nil || !strings.Contains(err.Error(), gateSiteOnMain) {
		t.Errorf("check-source of a site commit off main: %v", err)
	}
	if _, err := p.checkSource(ctx, f.commits["c4"], f.siteCommits["s2"]); err == nil || !strings.Contains(err.Error(), gateSitePin+": the site commit "+f.siteCommits["s2"]+" pins") {
		t.Errorf("check-source of a commit the site does not pin: %v", err)
	}
}

// TestPromoteSitePin: a cluster that renders with a site promotes the distro
// commit that the site commit pins, and no other.
func TestPromoteSitePin(t *testing.T) {
	f := newFixture(t)
	f.addSite()
	f.commit("next", f.trusted)
	push := func(distro, site string) candidate {
		return f.pushWith(distro, pushOpts{site: site, lieComponents: substituted(siteValuesFor)})
	}
	if res, err := f.promote(push("cex", "s1"), "worker", nil, append(f.siteFlags(), "--allow-no-floor")...); err != nil || !res.Promoted {
		t.Fatalf("the pinned commit: %v", err)
	}

	next := f.commits["next"]
	for _, tc := range []struct{ name, pin, says string }{
		{"no pin", "", "holds no " + sitePinFile},
		{"an empty pin", "\n", "not one full commit hash"},
		{"a short hash", next[:12] + "\n", "not one full commit hash"},
		{"a branch", "main\n", "not one full commit hash"},
		{"two commits", next + "\n" + f.commits["cex"] + "\n", "not one full commit hash"},
		{"no line ending", next, "not one full commit hash"},
		{"a carriage return", next + "\r\n", "not one full commit hash"},
		{"an older commit", f.commits["cex"] + "\n", "pins the distro commit " + f.commits["cex"]},
		{"a commit off main", f.commits["off-main"] + "\n", "pins the distro commit " + f.commits["off-main"]},
	} {
		f.sitePin = tc.pin
		f.siteCommit(tc.name, f.trusted)
		c := push("next", tc.name)
		res, err := f.promote(c, "worker", nil, f.siteFlags()...)
		f.refused(res, err, c, gateSitePin, tc.says)
		if failed := err.(refusedError); len(failed) != 1 {
			t.Errorf("%s: refused by %v, want site-pin alone", tc.name, failed)
		}
	}

	// A pin to a commit that is not on main is still no way to run it.
	f.sitePin = f.commits["off-main"] + "\n"
	f.siteCommit("pins-off-main", f.trusted)
	c := f.pushWith("off-main", pushOpts{site: "pins-off-main"})
	res, err := f.promote(c, "worker", nil, f.siteFlags()...)
	f.refused(res, err, c, gateOnMain, "not reachable")

	f.sitePin = next + "\n"
	f.siteCommit("moved", f.trusted)
	if res, err := f.promote(push("next", "moved"), "worker", nil, f.siteFlags()...); err != nil || !res.Promoted || res.AlreadyPromoted {
		t.Fatalf("the pin moved: %v %+v", err, res)
	}

	// The pin cannot go back past the last promoted.
	f.sitePin = f.commits["cex"] + "\n"
	f.siteCommit("back", f.trusted)
	c = push("cex", "back")
	res, err = f.promote(c, "worker", nil, f.siteFlags()...)
	f.refused(res, err, c, gateNewer, "is not newer than")
}

func TestSubstitution(t *testing.T) {
	values := readSiteValues(map[string][]byte{
		"network.json":  []byte(siteNetwork),
		"cue/site.cue":  []byte(siteCUE + "\n// comment.alpha.test is a comment\nlabels: \"key.alpha.test\": \"x\"\n"),
		"cue/README.md": []byte("203.0.113.99 is not read: only CUE files under cue/\n"),
		// Prose and other clusters' files give no value.
		"clusters/README.md":              []byte("readme.alpha.test 203.0.113.99\n"),
		"clusters/estuary/systemd/x.conf": []byte("Environment=HOST=conf.alpha.test\n"),
		"clusters/other/talosvm.json":     []byte(`{"endpoint": "other.alpha.test"}`),
		"clusters/estuary/talosvm.json":   []byte(`{"endpoint": "cp.alpha.test", "nodes": ["203.0.113.60"]}`),
		"other/values.txt":                []byte("203.0.113.98 is not read either\n"),
	}, "estuary")
	committed := map[string]string{"a.yaml": committedService, "b.yaml": "server: 192.0.2.70\nname: www.example.com\nnode: 192.0.2.60\n"}
	replace := func(file, ex, v string) func(map[string]string) {
		return func(m map[string]string) { m[file] = strings.ReplaceAll(m[file], ex, v) }
	}
	both := func(ex, v string) func(map[string]string) {
		return func(m map[string]string) {
			for f := range m {
				m[f] = strings.ReplaceAll(m[f], ex, v)
			}
		}
	}
	for _, tc := range []struct {
		name  string
		edit  func(map[string]string)
		fails string
	}{
		{"unchanged", func(map[string]string) {}, ""},
		{"the site's values", substituted(siteValuesFor), ""},
		{"an example value kept", replace("a.yaml", "192.0.2.38", "203.0.113.15"), ""},
		{"the cluster's own talosvm.json", replace("b.yaml", "192.0.2.60", "203.0.113.60"), ""},
		{"the cluster's endpoint name", replace("b.yaml", "www.example.com", "cp.alpha.test"), ""},
		{"the last address of a range", replace("a.yaml", "192.0.2.38", "203.0.113.20"), ""},
		{"an address of the subnet", replace("a.yaml", "192.0.2.38", "198.51.100.254"), ""},
		{"a name for an address", both("192.0.2.70", "api.alpha.test"), "no value of the example value's kind"},
		{"an address for a name", replace("b.yaml", "www.example.com", "198.51.100.7"), "not the site's values"},
		{"null for an address", replace("a.yaml", "192.0.2.38", "null"), "no value of the example value's kind"},
		{"a bool for a name", replace("b.yaml", "www.example.com", "true"), "a document differs"},
		{"inconsistent", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.70", "198.51.100.70")
			m["b.yaml"] = strings.ReplaceAll(m["b.yaml"], "192.0.2.70", "198.51.100.71")
		}, "another value"},
		{"kept in one place alone", replace("a.yaml", "192.0.2.70", "198.51.100.70"), "another value"},
		{"two examples, one value", func(m map[string]string) {
			both("192.0.2.70", "198.51.100.70")(m)
			both("192.0.2.38", "198.51.100.70")(m)
		}, "more than one example value"},
		{"not the site's", replace("a.yaml", "192.0.2.38", "203.0.113.99"), "not the site's values"},
		{"the subnet's broadcast address", replace("a.yaml", "192.0.2.38", "198.51.100.255"), "not the site's values"},
		{"the subnet's network address", replace("a.yaml", "192.0.2.38", "198.51.100.0"), "not the site's values"},
		{"a name only prose gives", replace("b.yaml", "www.example.com", "readme.alpha.test"), "not the site's values"},
		{"a name only a drop-in gives", replace("b.yaml", "www.example.com", "conf.alpha.test"), "not the site's values"},
		{"a name of another cluster", replace("b.yaml", "www.example.com", "other.alpha.test"), "not the site's values"},
		{"a name only a comment gives", replace("b.yaml", "www.example.com", "comment.alpha.test"), "not the site's values"},
		{"a name only a key gives", replace("b.yaml", "www.example.com", "key.alpha.test"), "not the site's values"},
		{"a CUE keyword", replace("b.yaml", "www.example.com", "package"), "not the site's values"},
		{"outside the range", replace("a.yaml", "192.0.2.38", "203.0.113.21"), "not the site's values"},
		{"another prefix length", replace("a.yaml", "192.0.2.0/24", "198.51.100.0/16"), "not the site's values"},
		{"a CIDR not aligned", replace("a.yaml", "192.0.2.0/24", "198.51.100.5/24"), "not the site's values"},
		{"a change outside the examples", replace("a.yaml", "hello", "hullo"), "outside its example values"},
		{"more after a value", replace("a.yaml", "192.0.2.38", "203.0.113.15 # 203.0.113.16"), "outside its example values"},
		{"nothing in place of a value", replace("b.yaml", "www.example.com", ""), "no value of the example value's kind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string]string{}
			for k, v := range committed {
				got[k] = v
			}
			tc.edit(got)
			sub := newSubstitution()
			var err error
			for _, f := range sortedKeys(committed) {
				if err = sub.matchFile(f, []byte(committed[f]), []byte(got[f])); err != nil {
					break
				}
			}
			if err == nil {
				err = sub.check(values)
			}
			switch {
			case tc.fails == "" && err != nil:
				t.Errorf("refused: %v", err)
			case tc.fails != "" && err == nil:
				t.Errorf("passed, want a refusal that says %q", tc.fails)
			case tc.fails != "" && !strings.Contains(err.Error(), tc.fails):
				t.Errorf("refused with %q, want %q", err, tc.fails)
			}
		})
	}
}

// TestSubstitutionApps: an Application of the committed render holding an
// example value, its destination, may hold the site's value in the apps
// artifact, through checkRender, and nothing else may differ there.
func TestSubstitutionApps(t *testing.T) {
	const prefix = "holos/deploy/clusters/estuary/"
	app := func(name, path, repo, rev, server string) string {
		return "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n    name: " + name +
			"\nspec:\n    destination:\n        server: " + server + "\n    project: platform\n    source:\n        path: " + path +
			"\n        repoURL: " + repo + "\n        targetRevision: " + rev + "\n"
	}
	t0 := renderTarget{cluster: "estuary", source: "https://example.invalid/distro", deployPrefix: prefix,
		componentsURL: "oci://quay.example/trusted/components", appsURL: "oci://quay.example/trusted/apps", digest: "sha256:abc"}
	committed := map[string][]byte{
		"components/argocd-apps/application-root.yaml":  []byte(app("root", prefix+"components/argocd-apps", t0.source, "main", "https://kubernetes.default.svc")),
		"components/argocd-apps/application-hello.yaml": []byte(app("hello", prefix+"components/hello", t0.source, "main", "https://192.0.2.70:6443")),
		"components/hello/svc.yaml":                     []byte("ip: 192.0.2.70\n"),
	}
	comps := map[string][]byte{"components/hello/svc.yaml": []byte("ip: 198.51.100.70\n")}
	values := readSiteValues(map[string][]byte{"network.json": []byte(siteNetwork)}, "estuary")
	for name, tc := range map[string]struct {
		server, fails string
	}{
		"the site's value":                   {"https://198.51.100.70:6443", ""},
		"another value than the components'": {"https://198.51.100.71:6443", "the apps artifact"},
		"another port":                       {"https://198.51.100.70:6444", "the apps artifact"},
	} {
		apps := map[string][]byte{"components/argocd-apps/application-hello.yaml": []byte(app("hello", "components/hello", t0.componentsURL, t0.digest, tc.server))}
		sub := newSubstitution()
		err := checkRender(committed, comps, apps, t0, sub)
		if err == nil {
			err = sub.check(values)
		}
		switch {
		case tc.fails == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
			t.Errorf("%s: %v, want a refusal that says %q", name, err, tc.fails)
		}
	}
}

func TestSubstitutionDocs(t *testing.T) {
	want := map[string]any{"spec": map[string]any{"server": "https://192.0.2.70:6443", "port": 6443, "hosts": []any{"a.example.com"}}}
	ok := map[string]any{"spec": map[string]any{"server": "https://198.51.100.70:6443", "port": 6443, "hosts": []any{"api.alpha.test"}}}
	if err := newSubstitution().matchDoc("f", want, ok); err != nil {
		t.Errorf("the site's values: %v", err)
	}
	extra := map[string]any{"spec": map[string]any{"server": "https://198.51.100.70:6443", "port": 6443, "hosts": []any{"api.alpha.test"}, "more": true}}
	if err := newSubstitution().matchDoc("f", want, extra); err == nil {
		t.Error("a key more passed")
	}
	port := map[string]any{"spec": map[string]any{"server": "https://198.51.100.70:6443", "port": 6444, "hosts": []any{"api.alpha.test"}}}
	if err := newSubstitution().matchDoc("f", want, port); err == nil {
		t.Error("another port passed")
	}
}

func writeFile(t *testing.T, file, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestSubstitutionIPv6: an IPv6 address passes only whole, as the site
// gives it; one with a colon more after it is no address.
func TestSubstitutionIPv6(t *testing.T) {
	values := readSiteValues(map[string][]byte{"cue/site.cue": []byte("package holos\n\nv6: \"2001:db8:5::1\"\n")}, "estuary")
	committed := "v6: 2001:db8::1\nnext: true\n"
	for got, ok := range map[string]bool{
		"v6: 2001:db8:5::1\nnext: true\n":  true,
		"v6: 2001:db8:5::1:\nnext: true\n": false,
		"v6: 2001:db8:6::1\nnext: true\n":  false,
	} {
		sub := newSubstitution()
		err := sub.matchFile("a.yaml", []byte(committed), []byte(got))
		if err == nil {
			err = sub.check(values)
		}
		if (err == nil) != ok {
			t.Errorf("%q: %v, want passed %v", got, err, ok)
		}
	}
}

// TestSubstitutionUUID: a UUID, such as a Ceph fsid, passes in place of an
// example UUID only whole and only as a string of the site's CUE gives it,
// and a Ceph monitor's address passes before its port, as the ceph-csi
// config renders the site's monitors.
func TestSubstitutionUUID(t *testing.T) {
	values := readSiteValues(map[string][]byte{"cue/site.cue": []byte("package holos\n\n" +
		"// fsid: \"c0ffee00-0000-4000-8000-0000000000cc\" is a comment\n" +
		"ceph: {fsid: \"C0FFEE00-1B9D-4796-AFF3-1E6A0E994FF1\", monitors: [\"198.51.100.21:6789\"]}\n")}, "estuary")
	committed := "clusterID: 00000000-0000-0000-0000-000000000000\nmonitors: [\"192.0.2.21:6789\"]\nnext: true\n"
	for got, ok := range map[string]bool{
		"clusterID: c0ffee00-1b9d-4796-aff3-1e6a0e994ff1\nmonitors: [\"198.51.100.21:6789\"]\nnext: true\n":  true,
		"clusterID: c0ffee00-1b9d-4796-aff3-1e6a0e994ff1\nmonitors: [\"198.51.100.21:6790\"]\nnext: true\n":  false,
		"clusterID: c0ffee00-1b9d-4796-aff3-1e6a0e994ff2\nmonitors: [\"198.51.100.21:6789\"]\nnext: true\n":  false,
		"clusterID: c0ffee00-0000-4000-8000-0000000000cc\nmonitors: [\"198.51.100.21:6789\"]\nnext: true\n":  false,
		"clusterID: c0ffee00-1b9d-4796-aff3-1e6a0e994ff1a\nmonitors: [\"198.51.100.21:6789\"]\nnext: true\n": false,
		"clusterID: c0ffee00-1b9d-4796-aff3\nmonitors: [\"198.51.100.21:6789\"]\nnext: true\n":               false,
		"clusterID: 198.51.100.21\nmonitors: [\"198.51.100.21:6789\"]\nnext: true\n":                         false,
	} {
		sub := newSubstitution()
		err := sub.matchFile("a.yaml", []byte(committed), []byte(got))
		if err == nil {
			err = sub.check(values)
		}
		if (err == nil) != ok {
			t.Errorf("%q: %v, want passed %v", got, err, ok)
		}
	}
}

// TestCheckRenderNote: a markdown note in the committed render, such as the
// README.md of a tree of example values, which need not be YAML, is a file
// of the components artifact, compared unread, byte for byte, and Argo CD
// never reads it; anywhere else, changed or dropped, it is refused.
func TestCheckRenderNote(t *testing.T) {
	const prefix = "holos/deploy/clusters/estuary/"
	t0 := renderTarget{cluster: "estuary", source: "https://example.invalid/distro", deployPrefix: prefix,
		componentsURL: "oci://quay.example/trusted/components", appsURL: "oci://quay.example/trusted/apps", digest: "sha256:abc"}
	root := "apiVersion: argoproj.io/v1alpha1\nkind: Application\nmetadata:\n    name: root\nspec:\n    project: platform\n    source:\n        path: " +
		prefix + "components/argocd-apps\n        repoURL: " + t0.source + "\n        targetRevision: main\n"
	// Not YAML: a mapping, then a sequence.
	const note = "# This tree holds example values\n\nSee: docs/sites.md\n- and docs/render-worker.md\n"
	committed := map[string][]byte{
		"components/argocd-apps/application-root.yaml": []byte(root),
		"components/hello/svc.yaml":                    []byte("kind: Service\n"),
		"README.md":                                    []byte(note),
	}
	for name, tc := range map[string]struct {
		comps, apps map[string][]byte
		fails       string
	}{
		"the same note": {comps: map[string][]byte{"components/hello/svc.yaml": []byte("kind: Service\n"), "README.md": []byte(note)}},
		"a changed note": {comps: map[string][]byte{"components/hello/svc.yaml": []byte("kind: Service\n"), "README.md": []byte(note + "more\n")},
			fails: "README.md in the components artifact is not the committed file"},
		"a dropped note": {comps: map[string][]byte{"components/hello/svc.yaml": []byte("kind: Service\n")},
			fails: "README.md is committed but not in the components artifact"},
		"the note in apps": {comps: map[string][]byte{"components/hello/svc.yaml": []byte("kind: Service\n")}, apps: map[string][]byte{"README.md": []byte(note)},
			fails: "README.md is committed but not in the components artifact"},
		"a note not committed": {comps: map[string][]byte{"components/hello/svc.yaml": []byte("kind: Service\n"), "README.md": []byte(note), "components/hello/NOTES.md": []byte("x\n")},
			fails: "components/hello/NOTES.md is in the components artifact but not committed"},
	} {
		apps := tc.apps
		if apps == nil {
			apps = map[string][]byte{}
		}
		err := checkRender(committed, tc.comps, apps, t0, nil)
		switch {
		case tc.fails == "" && err != nil:
			t.Errorf("%s: refused: %v", name, err)
		case tc.fails != "" && (err == nil || !strings.Contains(err.Error(), tc.fails)):
			t.Errorf("%s: %v, want a refusal that says %q", name, err, tc.fails)
		}
	}
}
