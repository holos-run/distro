package rendertest

import (
	"encoding/json"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// siteName, siteCluster and siteClaim are a site, a cluster on it and a claim
// on that cluster, with a binding of Planboard, which TestSiteData adds to a
// copy of the module, never to the tree: a second site in clusters.cue would
// render a cluster nobody runs.
const (
	siteName    = "site-test"
	siteCluster = "site-test-cluster"
	siteClaim   = "site-test-claim"
)

// siteFields are the fields of the test's site, in the order it states them.
// It shares nothing with the garage: a zone of localhost, as a laptop's is, an
// email domain that is not the zone, two owners, the second with a username
// that is not a valid environment variable's name, the rewrite DNS variant,
// and a Ceph cluster of its own, which its cluster's storage, ceph, needs
// (#Cluster.cephCluster, clusters.cue). The addresses are RFC 5737's and the
// domains RFC 2606's.
var siteFields = []struct{ name, cue string }{
	{"privateDomain", `privateDomain: "localhost"`},
	{"emailDomain", `emailDomain: "example.com"`},
	{"owners", `owners: {
		"admin@example.com": {firstName: "Sample", lastName: "Admin"}
		"second.owner@example.net": {firstName: "Second", lastName: "Owner"}
	}`},
	{"dns", `dns: rewrite: {}`},
	{"ceph", `ceph: {
		fsid: "00000000-0000-4000-8000-000000000000"
		monitors: ["192.0.2.1:6789"]
	}`},
}

// siteData is the test's site and its cluster, a file of package holos at the
// module's root. A field named in with is stated as it is there, and left out
// where that is empty. The cluster takes the four optional components
// Planboard needs and a registry of quay (products/planboard.cue), so the
// claim's binding lands on it, and its storage is ceph and its ingress
// loadBalancer, the garage's arms. TestClusterVariants renders the others.
func siteData(with map[string]string) string {
	var b strings.Builder
	b.WriteString("package holos\n\nsites: \"" + siteName + "\": {\n")
	for _, f := range siteFields {
		cue, ok := with[f.name]
		if !ok {
			cue = f.cue
		}
		if cue != "" {
			b.WriteString("\t" + cue + "\n")
		}
	}
	b.WriteString(`}

clusters: "` + siteCluster + `": {
	site: sites."` + siteName + `"
	source: upstream
	components: ["substrate", "substrate-shim", "kagent-crds", "kagent"]
	storage: ceph: {pool: "` + siteCluster + `-rbd", user: "` + siteCluster + `"}
	registry: quay: {}
	ingress: loadBalancer: {start: "192.0.2.30", stop: "192.0.2.33"}
	serviceAccountIssuer: "https://192.0.2.50:6443"
	apiServer: address: "192.0.2.50"
}
`)
	return b.String()
}

// sitePins is the test cluster's file of pins, which every cluster has
// (pinFiles, clusters.cue): marina's, under the test cluster's name.
func sitePins(t *testing.T) string {
	t.Helper()
	return clusterPins(t, siteCluster)
}

// clusterPins is a file of pins for a test's cluster, named cluster: marina's,
// under that name.
func clusterPins(t *testing.T, cluster string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", "marina.cue"))
	if err != nil {
		t.Fatal(err)
	}
	const entry = "pins: marina: {"
	if strings.Count(string(data), entry) != 1 {
		t.Fatalf("holos/pins/marina.cue: want one %q", entry)
	}
	pins := strings.Replace(string(data), entry, `pins: "`+cluster+`": {`, 1)
	// The test's cluster takes marina's pins but not marina's components,
	// and a cluster names holos-api and pr-previews exactly where it pins
	// them (clusters.cue), so the copy leaves both pins out: a cluster that
	// runs neither need not pin them.
	pins = reHolosAPIPin.ReplaceAllString(pins, "\n")
	return rePRPreviewsPin.ReplaceAllString(pins, "\n")
}

// reHolosAPIPin is a cluster file's holosAPI pin, the block and its end.
var reHolosAPIPin = regexp.MustCompile(`(?s)\n\tholosAPI: \{\n.*?\n\t\}\n`)

// rePRPreviewsPin is a cluster file's prPreviews pin, the block and its end.
var rePRPreviewsPin = regexp.MustCompile(`(?s)\n\tprPreviews: \{\n.*?\n\t\}\n`)

// siteClaimData is a claim on the test's cluster, whose Quay organization's
// email the platform derives.
const siteClaimData = `package projects

projects: "` + siteClaim + `": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "` + siteCluster + `"
	owners: "tenant@example.org": _
}
`

// siteBindingData binds Planboard to the claim, whose planning agent's email
// the platform derives.
const siteBindingData = `package bindings

bindings: "` + siteClaim + `-planboard": {
	project: "` + siteClaim + `"
	productRefs: [{name: "planboard"}]
}
`

// siteModule is a copy of the module with the test's site, cluster, pins,
// claim and binding, the site's fields as siteData takes them.
func siteModule(t *testing.T, with map[string]string) string {
	t.Helper()
	return module(t, map[string]string{
		"site-test.cue":                            siteData(with),
		filepath.Join("pins", "site-test.cue"):     sitePins(t),
		filepath.Join("projects", "site-test.cue"): siteClaimData,
		filepath.Join("bindings", "site-test.cue"): siteBindingData,
		testPeopleFile:                             testPerson("tenant@example.org"),
	})
}

// garageValues are the strings of the garage's site, sites.garage of the
// module in dir, that a cluster on another site must not render: its zone and
// email domain, each owner's email, the email's local part, which a render
// makes the username, and the owner's names, its resolvers and its Ceph
// cluster's fsid and monitors, each with and without its port. They are read from the module, not written
// here, so the test follows the garage's values wherever they are set.
func garageValues(t *testing.T, dir string) []string {
	t.Helper()
	out, err := run(dir, "cue", "export", ".", "--out", "json", "-e", "sites.garage")
	if err != nil {
		t.Fatalf("cue export sites.garage: %v:\n%s", err, out)
	}
	var g struct {
		PrivateDomain string `json:"privateDomain"`
		EmailDomain   string `json:"emailDomain"`
		Owners        map[string]struct {
			FirstName string `json:"firstName"`
			LastName  string `json:"lastName"`
		} `json:"owners"`
		DNS struct {
			Forward struct {
				Resolvers []string `json:"resolvers"`
			} `json:"forward"`
		} `json:"dns"`
		Ceph struct {
			FSID     string   `json:"fsid"`
			Monitors []string `json:"monitors"`
		} `json:"ceph"`
	}
	if err := json.Unmarshal([]byte(out), &g); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if len(g.Owners) == 0 || len(g.DNS.Forward.Resolvers) == 0 || g.Ceph.FSID == "" || len(g.Ceph.Monitors) == 0 {
		t.Fatalf("sites.garage has no owner, resolver, Ceph fsid or monitor:\n%s", out)
	}
	values := []string{g.PrivateDomain, g.EmailDomain, g.Ceph.FSID}
	for email, o := range g.Owners {
		local, _, _ := strings.Cut(email, "@")
		values = append(values, email, local, o.FirstName, o.LastName)
	}
	values = append(values, g.DNS.Forward.Resolvers...)
	for _, m := range g.Ceph.Monitors {
		values = append(values, m)
		if host, _, err := net.SplitHostPort(m); err == nil {
			values = append(values, host)
		}
	}
	seen := map[string]bool{}
	var unique []string
	for _, v := range values {
		if v != "" && !seen[v] {
			seen[v] = true
			unique = append(unique, v)
		}
	}
	return unique
}

// TestSiteData checks that a site's people, its email domain and its DNS are
// its own data (#Site, clusters.cue) and no component's: a cluster on a site
// that shares nothing with the garage renders, whole, with that site's values
// and none of the garage's.
//
//   - No file of the cluster's tree names the garage's owner, its zone and
//     email domain, its resolver or its Ceph cluster (garageValues).
//   - Each owner is a User with a generated password, and none is in the
//     realm import, a member of the platform's owner group, on
//     holos-authenticator's allowlist and a Quay superuser.
//   - The emails the platform derives on this cluster are in the site's
//     emailDomain: Quay's controller user's, a claim's Quay organization's
//     and the claim's planning agent's, which is its git author and
//     committer and is not in the claim's zone.
//   - The Corefile rewrites the names under the cluster's ingressDomain to
//     the ingress Gateway's Service and has no server block for the zone.
//
// It then checks what a site must state: one without an email domain, an
// owner or a DNS variant, or with both variants, fails cue vet, and a cluster
// whose storage is ceph on a site with no Ceph cluster fails cue vet and the
// render of ceph-csi-rbd with a sentence naming the cluster and the site
// (#Cluster.cephCluster).
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does and for
// the same reason; the render runs helm and kubectl too, which holos reports
// missing itself.
func TestSiteData(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue, holos, helm and kubectl on PATH", toolsVar)
	}
	requireTools(t)

	t.Run("renders its own values", func(t *testing.T) {
		dir := siteModule(t, nil)
		for _, args := range [][]string{
			{"cue", "vet", "."},
			{"holos", "render", "platform", "--selector", "cluster=" + siteCluster},
		} {
			if out, err := run(dir, args...); err != nil {
				t.Fatalf("%s: %v:\n%s", strings.Join(args, " "), err, out)
			}
		}
		tree := filepath.Join(dir, "deploy", "clusters", siteCluster)

		garage := garageValues(t, dir)
		files := 0
		err := filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			files++
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, s := range garage {
				if strings.Contains(string(data), s) {
					t.Errorf("%s: holds the garage's %q", strings.TrimPrefix(path, tree), s)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files == 0 {
			t.Fatalf("%s: the render wrote no file", tree)
		}

		authDirs, err := filepath.Glob(filepath.Join(tree, "components", "*-authenticator"))
		if err != nil || len(authDirs) != 1 {
			t.Fatalf("%s: authenticator components %v, want one: %v", tree, authDirs, err)
		}
		names := renderOIDCNames(t, authDirs[0])
		for _, tc := range []struct {
			file string
			want []string
			not  []string
		}{
			{
				file: "components/keycloak-realm/keycloakrealmimport-default.yaml",
				not:  []string{"admin@example.com", "second.owner@example.net", "svc-quay-controller", "_PASSWORD"},
			},
			{
				file: "components/keycloak-realm/user-admin.yaml",
				want: []string{
					"email: admin@example.com", "username: admin", "firstName: Sample", "lastName: Admin",
					"passwordSecretRef:\n        name: seabank-user-admin\n",
				},
			},
			{
				file: "components/keycloak-realm/user-second-owner.yaml",
				want: []string{
					"email: second.owner@example.net", "username: second-owner", "firstName: Second", "lastName: Owner",
					"passwordSecretRef:\n        name: seabank-user-second-owner\n",
				},
			},
			{
				file: "components/keycloak-realm/user-svc-quay-controller.yaml",
				want: []string{"email: svc-quay-controller@example.com", "passwordSecretRef:\n        name: svc-quay-controller\n"},
			},
			{
				file: "components/keycloak-realm/password-*-user-admin.yaml",
				want: []string{"kind: Password"},
			},
			{
				file: "components/keycloak-realm/password-*-user-second-owner.yaml",
				want: []string{"kind: Password"},
			},
			{
				file: "components/keycloak-realm/groupmembership-platform-owners.yaml",
				want: []string{"- email: admin@example.com", "- email: second.owner@example.net"},
			},
			{
				file: "components/*-authenticator/clusterrole-*-authenticator-impersonator.yaml",
				want: []string{"- " + names.user("admin", "admin@example.com") + "\n", "- " + names.user("second-owner", "second.owner@example.net") + "\n"},
			},
			{
				file: "components/quay/configmap-quay-config-template.yaml",
				want: []string{"- svc-quay-controller\n", "- admin\n", "- second-owner\n"},
			},
			{
				file: "components/project-" + siteClaim + "/organization-" + siteClaim + ".yaml",
				want: []string{"email: quay+" + siteClaim + "@example.com"},
			},
			{
				file: "components/product-planboard-" + siteClaim + "/harness-claude.yaml",
				want: []string{
					"- name: GIT_AUTHOR_EMAIL\n          value: planboard-agent@example.com\n",
					"- name: GIT_COMMITTER_EMAIL\n          value: planboard-agent@example.com\n",
				},
				not: []string{"@" + siteClaim + "."},
			},
			{
				file: "components/coredns/configmap-coredns.yaml",
				want: []string{`rewrite name regex \.site-test-cluster\.localhost\.$ ingress-istio.istio-ingress.svc.cluster.local answer auto` + "\n"},
				not:  []string{"localhost.:53"},
			},
		} {
			matches, err := filepath.Glob(filepath.Join(tree, filepath.FromSlash(tc.file)))
			if err != nil {
				t.Fatal(err)
			}
			if len(matches) != 1 {
				t.Errorf("%s: %d files, want 1", tc.file, len(matches))
				continue
			}
			data, err := os.ReadFile(matches[0])
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range tc.want {
				if !strings.Contains(string(data), s) {
					t.Errorf("%s: no %q", tc.file, s)
				}
			}
			for _, s := range tc.not {
				if strings.Contains(string(data), s) {
					t.Errorf("%s: has %q", tc.file, s)
				}
			}
		}
	})

	const noCeph = `cluster ` + siteCluster + ` provisions its volumes from Ceph, which its site ` + siteName + ` does not have: sites.` + siteName + ` states no ceph (clusters.cue)`
	for _, tc := range []struct {
		name    string
		with    map[string]string
		message string
		// component is one whose render fails with the message too.
		component string
	}{
		{name: "no email domain", with: map[string]string{"emailDomain": ""}, message: "emailDomain: field is required but not present"},
		{name: "no owner", with: map[string]string{"owners": ""}, message: "owners: invalid value {} (does not satisfy struct.MinFields(1))"},
		{name: "no dns", with: map[string]string{"dns": ""}, message: "dns: field is required but not present"},
		{name: "both dns variants", with: map[string]string{"dns": `dns: {forward: resolvers: ["192.0.2.53"], rewrite: {}}`}, message: "dns: 2 errors in empty disjunction"},
		{name: "no ceph", with: map[string]string{"ceph": ""}, message: noCeph, component: "ceph-csi-rbd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := siteModule(t, tc.with)
			commands := [][]string{{"cue", "vet", "-c", "."}}
			if tc.component != "" {
				commands = append(commands, []string{
					"holos", "render", "component", "./components/" + tc.component,
					"-t", "clusterName=" + siteCluster, "-t", "holos_component_name=" + tc.component,
				})
			}
			for _, args := range commands {
				out, err := run(dir, args...)
				command := strings.Join(args[:min(len(args), 4)], " ")
				switch {
				case err == nil:
					t.Errorf("%s: passed, want it to fail with %q", command, tc.message)
				case !strings.Contains(out, tc.message):
					t.Errorf("%s: failed without %q:\n%s", command, tc.message, out)
				}
			}
		})
	}
}
