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

site: clusters: ["marina"]

clusters: marina: apiServer: host: "api.alpha.test"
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
	writeFile(f.t, f.siteDir+"/clusters/marina/"+name+".txt", name+"\n")
	f.siteGit("add", "-A")
	if key == "" {
		f.siteGit("commit", "-q", "--no-gpg-sign", "-m", name)
	} else {
		f.siteGit("-c", "user.signingkey="+key, "commit", "-q", "-S", "-m", name)
	}
	f.siteCommits[name] = f.siteGit("rev-parse", "HEAD")
}

// addSite gives the fixture a site repository, s1 to s3 on its main, s3
// unsigned, and off-main on a branch, and a commit cex on the distro's main
// whose committed render holds example values.
func (f *fixture) addSite() {
	f.t.Helper()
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

	f.write(deployDir+"components/hello/service.yaml", committedService)
	f.commit("cex", f.trusted)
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
	if !gates[gateSiteSigned] || !gates[gateSiteOnMain] {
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
	f.refused(res, err, c, gateCommitted, "not in the site's files")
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
	if r, err := p.checkSource(ctx, f.commits["cex"], f.siteCommits["s2"]); err != nil || !r.Passed || len(r.Gates) != 5 || r.Site != f.siteCommits["s2"] {
		t.Errorf("check-source of cex and s2: %v %+v", err, r)
	}
	if _, err := p.checkSource(ctx, f.commits["cex"], f.siteCommits["s3"]); err == nil || !strings.Contains(err.Error(), gateSiteSigned) {
		t.Errorf("check-source of an unsigned site commit: %v", err)
	}
	if _, err := p.checkSource(ctx, f.commits["cex"], f.siteCommits["off-main"]); err == nil || !strings.Contains(err.Error(), gateSiteOnMain) {
		t.Errorf("check-source of a site commit off main: %v", err)
	}
}

func TestSubstitution(t *testing.T) {
	values := readSiteValues(map[string][]byte{
		"network.json":     []byte(siteNetwork),
		"cue/site.cue":     []byte(siteCUE),
		"cue/README.md":    []byte("203.0.113.99 is not read: only CUE files under cue/\n"),
		"other/values.txt": []byte("203.0.113.98 is not read either\n"),
	})
	committed := map[string]string{"a.yaml": committedService, "b.yaml": "server: 192.0.2.70\nname: www.example.com\n"}
	for _, tc := range []struct {
		name  string
		edit  func(map[string]string)
		fails string
	}{
		{"unchanged", func(map[string]string) {}, ""},
		{"the site's values", substituted(siteValuesFor), ""},
		{"an example value kept", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.38", "203.0.113.15")
		}, ""},
		{"a name for an address", func(m map[string]string) {
			m["b.yaml"] = strings.ReplaceAll(m["b.yaml"], "192.0.2.70", "api.alpha.test")
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.70", "api.alpha.test")
		}, ""},
		{"inconsistent", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.70", "198.51.100.70")
			m["b.yaml"] = strings.ReplaceAll(m["b.yaml"], "192.0.2.70", "198.51.100.71")
		}, "another value"},
		{"kept in one place alone", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.70", "198.51.100.70")
		}, "another value"},
		{"not the site's", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.38", "203.0.113.99")
		}, "not in the site's files"},
		{"a value only a README names", func(m map[string]string) {
			m["b.yaml"] = strings.ReplaceAll(m["b.yaml"], "www.example.com", "readme.test")
		}, "not in the site's files"},
		{"outside the range", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.38", "203.0.113.21")
		}, "not in the site's files"},
		{"another prefix length", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.0/24", "198.51.100.0/16")
		}, "outside its example values"},
		{"a change outside the examples", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "hello", "hullo")
		}, "outside its example values"},
		{"more after a value", func(m map[string]string) {
			m["a.yaml"] = strings.ReplaceAll(m["a.yaml"], "192.0.2.38", "203.0.113.15 # 203.0.113.16")
		}, "outside its example values"},
		{"nothing in place of a value", func(m map[string]string) {
			m["b.yaml"] = strings.ReplaceAll(m["b.yaml"], "www.example.com", "")
		}, "holds no name or address"},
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
				if err = sub.match(f, committed[f], got[f]); err != nil {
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
