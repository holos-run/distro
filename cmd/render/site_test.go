package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// toolsVar is the environment variable that runs TestSiteRender, which CI's
// Site render job sets, as its Render tests job does for holos/rendertest: they have cue, holos,
// helm and kubectl, which the test needs and the Go job does not have.
const toolsVar = "RENDERTEST_TOOLS"

// pullVar runs TestSiteRender's pull of a chart the module has not vendored,
// which needs the network, and pulledChart is the version it pins.
const (
	pullVar     = "RENDERTEST_PULL"
	pulledChart = "1.50.1"
)

// siteCluster is the cluster of the test's site, which no file of the module
// defines.
const siteCluster = "render-test"

// siteClaim is a claim of the test's site, and siteClaimManifest its own
// manifest. The module reads a claim's manifests with globs that allow no
// match, so a site's manifest that did not reach the module would vanish from
// the render with no error.
const (
	siteClaim         = "render-claim"
	siteClaimManifest = `apiVersion: v1
kind: Service
metadata:
  name: site-service
spec:
  selector:
    app: site-service
  ports:
    - port: 80
`
)

// siteClusterCUE is the test's site and cluster, as clusters.cue will hold a
// public example: each value a site sets is a default, an RFC 5737 address or
// an RFC 2606 name, which the site overrides. The cluster takes Substrate and
// its shim, as tidepool does, so its render holds the registry's address and
// the issuer.
const siteClusterCUE = `package holos

// The clusters whose values this site sets.
site: clusters: ["` + siteCluster + `"]

sites: "` + siteCluster + `": {
	privateDomain: "localhost"
	emailDomain:   *"example.com" | string
	dns: rewrite: {}
}

clusters: "` + siteCluster + `": {
	site:   sites."` + siteCluster + `"
	source: upstream
	components: ["substrate", "substrate-shim"]
	storage: localPath: {}
	registry: plain: {host: "localhost:5001", address: *"192.0.2.5" | string}
	ingress: hostPort: {}
	serviceAccountIssuer: *"https://192.0.2.60:6443" | string
	apiServer: address:   *"192.0.2.60" | string
}
`

// siteValues are the lines of the site's own values, by name. The addresses
// are in 198.18.0.0/15, RFC 2544's benchmarking network, which is neither an
// example nor anyone's site.
var siteValues = []struct{ name, cue string }{
	{"emailDomain", `sites: "` + siteCluster + `": emailDomain: "render-test.localhost"`},
	{"owners", `sites: "` + siteCluster + `": owners: "admin@render-test.localhost": {firstName: "Render", lastName: "Test"}`},
	{"registry", `clusters: "` + siteCluster + `": registry: plain: address: "198.18.0.5"`},
	{"serviceAccountIssuer", `clusters: "` + siteCluster + `": serviceAccountIssuer: "https://198.18.0.60:6443"`},
	{"apiServer", `clusters: "` + siteCluster + `": apiServer: address: "198.18.0.60"`},
}

// siteDir is a site directory: cue/cluster.cue, cue/values.cue with each of
// siteValues but those named in without, and extra, and the cluster's pins,
// marina's under its name, in cue/pins/. It holds a cue/README.md, a path the
// module has, and a cue/pins/README.md too, which the render leaves out, and a
// claim, siteClaim, with a manifest of its own, a file that is not CUE.
func siteDir(t *testing.T, without, extra string) string {
	t.Helper()
	return siteDirPins(t, without, extra, func(pins string) string { return pins })
}

// reComponentPin is a cluster file's holosAPI, capabilities or agentgateway
// pin, the block and its end. The test's cluster takes marina's pins but not
// marina's components, and a cluster names holos-api and
// capabilities exactly where it pins them (holos/clusters.cue), so the copy
// leaves these pins out, as holos/rendertest's clusterPins does.
var reComponentPin = regexp.MustCompile(`(?s)\n\t(?:holosAPI|capabilities|agentgateway): \{\n.*?\n\t\}\n`)

// siteDirPins is siteDir with the cluster's pins as edit makes them.
func siteDirPins(t *testing.T, without, extra string, edit func(string) string) string {
	t.Helper()
	var values strings.Builder
	values.WriteString("package holos\n\n")
	for _, v := range siteValues {
		if v.name != without {
			values.WriteString(v.cue + "\n")
		}
	}
	values.WriteString(extra)
	pins, err := os.ReadFile(filepath.Join("..", "..", "holos", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	const entry = "pins: marina: {"
	if strings.Count(string(pins), entry) != 1 {
		t.Fatalf("holos/pins/marina.cue: want one %q", entry)
	}
	return testSite(t, map[string]string{
		"cluster.cue":                  siteClusterCUE,
		"values.cue":                   values.String(),
		"pins/" + siteCluster + ".cue": edit(reComponentPin.ReplaceAllString(strings.Replace(string(pins), entry, `pins: "`+siteCluster+`": {`, 1), "\n")),
		"projects/" + siteClaim + ".cue": `package projects

projects: "` + siteClaim + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + siteCluster + `"
	owners: "admin@render-test.localhost": _
}
`,
		"projects/" + siteClaim + "/service.yaml": siteClaimManifest,
		"README.md":      "# The render-test site\n",
		"pins/README.md": "The pins of the render-test cluster.\n",
	})
}

func gitStatus(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "-C", filepath.Join("..", ".."), "status", "--porcelain", "--untracked-files=all").CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v:\n%s", err, out)
	}
	return string(out)
}

// TestSiteRender renders a site directory with --site-dir, as a person runs
// go run ./cmd/render from the repository's root.
//
//   - A site that sets every value renders its cluster, and only it, into
//     --out, outside the checkout, and leaves git status as it was: nothing
//     is written into holos/, holos/deploy among it. Its cue/README.md, a
//     path the module has, is left out by name, not refused, and its claim's
//     own manifest is in the render.
//   - An --out in the checkout is refused, and nothing is rendered.
//   - A site that leaves its issuer out fails, naming the file of the render
//     and the line that holds the example address.
//   - A CUE conflict in a site's file names the file in the site directory,
//     not in the temporary module.
//   - With RENDERTEST_PULL=1 too, a site that pins a chart version the
//     module has not vendored renders with it, and holos's pull of it lands
//     in the temporary module, not in holos/.
//
// Each checks that git status is as it was.
//
// It runs only with RENDERTEST_TOOLS=1, which CI's Site render job sets, with the
// tools tools.sh installed; without it, it is skipped, as in CI's Go job.
func TestSiteRender(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with the tools holos/tools.sh installs", toolsVar)
	}
	t.Parallel()
	before := gitStatus(t)
	holos := filepath.Join("..", "..", "holos")
	render := func(t *testing.T, site, out string) (string, error) {
		t.Helper()
		var stderr bytes.Buffer
		err := run(context.Background(), []string{"--holos", holos, "--site-dir", site, "--out", out}, io.Discard,
			&stderr, func(string) string { return "" })
		return stderr.String(), err
	}

	t.Run("renders outside the checkout", func(t *testing.T) {
		t.Parallel()
		out := filepath.Join(t.TempDir(), "out")
		log, err := render(t, siteDir(t, "", ""), out)
		if err != nil {
			t.Fatalf("%v:\n%s", err, log)
		}
		clusters, err := os.ReadDir(filepath.Join(out, "clusters"))
		if err != nil {
			t.Fatal(err)
		}
		if len(clusters) != 1 || clusters[0].Name() != siteCluster {
			t.Errorf("%s/clusters holds %v, want %s alone", out, clusters, siteCluster)
		}
		cm, err := os.ReadFile(filepath.Join(out, "clusters", siteCluster, "components", "substrate", "configmap-ate-api-authentication.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(cm), "issuer: https://198.18.0.60:6443") {
			t.Errorf("the issuer is not the site's:\n%s", cm)
		}
		claim, err := os.ReadFile(filepath.Join(out, "clusters", siteCluster, "projects", siteClaim, "service-site-service.yaml"))
		if err != nil {
			t.Errorf("the claim's own manifest is not in the render: %v", err)
		} else if !strings.Contains(string(claim), "name: site-service") {
			t.Errorf("the claim's own manifest is not the site's:\n%s", claim)
		}
		if !strings.Contains(log, filepath.Join("cue", "pins", "README.md")+", a README") {
			t.Errorf("the render does not name the README it left out:\n%s", log)
		}
		if after := gitStatus(t); after != before {
			t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})

	t.Run("refuses an out in the checkout", func(t *testing.T) {
		t.Parallel()
		out := filepath.Join(holos, "deploy", "site")
		log, err := render(t, siteDir(t, "", ""), out)
		if err == nil || !strings.Contains(err.Error(), "is in the git checkout") {
			t.Fatalf("err = %v, want it refused:\n%s", err, log)
		}
		if strings.Contains(log, "holos render platform") {
			t.Errorf("rendered:\n%s", log)
		}
		if after := gitStatus(t); after != before {
			t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})

	t.Run("fails on a value left out", func(t *testing.T) {
		t.Parallel()
		out := filepath.Join(t.TempDir(), "out")
		log, err := render(t, siteDir(t, "serviceAccountIssuer", ""), out)
		if err == nil || !strings.Contains(err.Error(), "1 example value in the render of "+siteCluster) {
			t.Fatalf("err = %v, want 1 example value:\n%s", err, log)
		}
		want := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(filepath.Join(out, "clusters", siteCluster, "components", "substrate", "configmap-ate-api-authentication.yaml")) + `:[0-9]+: 192\.0\.2\.60 is an example value$`)
		if !want.MatchString(log) {
			t.Errorf("no line matching %s:\n%s", want, log)
		}
		if after := gitStatus(t); after != before {
			t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})

	t.Run("maps a conflict to the site's file", func(t *testing.T) {
		t.Parallel()
		site := siteDir(t, "", `clusters: "`+siteCluster+`": production: "yes"`+"\n")
		log, err := render(t, site, filepath.Join(t.TempDir(), "out"))
		if err == nil {
			t.Fatalf("passed, want a conflict:\n%s", log)
		}
		values, err := filepath.EvalSymlinks(filepath.Join(site, siteCUE, "values.cue"))
		if err != nil {
			t.Fatal(err)
		}
		want := regexp.MustCompile(`(?m)^\s+` + regexp.QuoteMeta(values) + `:[0-9]+:[0-9]+$`)
		if !want.MatchString(log) {
			t.Errorf("no line matching %s:\n%s", want, log)
		}
		if strings.Contains(log, "holos-render-") {
			t.Errorf("names the temporary module:\n%s", log)
		}
		if after := gitStatus(t); after != before {
			t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})

	// A site that pins a chart version the module has not vendored makes
	// holos pull it into the component's vendor/, which is in the temporary
	// module, a copy, and never in holos/. It pulls from the chart's
	// repository, so it runs only with RENDERTEST_PULL=1 too.
	t.Run("pulls a chart outside the checkout", func(t *testing.T) {
		t.Parallel()
		if os.Getenv(pullVar) != "1" {
			t.Skipf("set %s=1 to run it, with the network", pullVar)
		}
		vendored := filepath.Join(holos, "components", "coredns", "vendor", pulledChart)
		if _, err := os.Stat(vendored); err == nil {
			t.Fatalf("%s is vendored; pick a version that is not", vendored)
		}
		pinned := regexp.MustCompile(`(coredns: \{\s*chart:\s*)"[^"]+"`)
		site := siteDirPins(t, "", "", func(pins string) string {
			if !pinned.MatchString(pins) {
				t.Fatalf("no coredns chart pin in the pins:\n%s", pins)
			}
			return pinned.ReplaceAllString(pins, `${1}"`+pulledChart+`"`)
		})
		out := filepath.Join(t.TempDir(), "out")
		log, err := render(t, site, out)
		if err != nil {
			t.Fatalf("%v:\n%s", err, log)
		}
		if _, err := os.Stat(vendored); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want nothing pulled into holos/", vendored, err)
		}
		cm, err := os.ReadFile(filepath.Join(out, "clusters", siteCluster, "components", "coredns", "serviceaccount-coredns.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(cm), `helm.sh/chart: "coredns-`+pulledChart+`"`) {
			t.Errorf("the render is not chart %s's:\n%s", pulledChart, cm)
		}
		if after := gitStatus(t); after != before {
			t.Errorf("git status changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	})
}
