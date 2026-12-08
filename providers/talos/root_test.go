package talos

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// testRoot mints a root as the platform's private-ca-root is minted
// (holos/components/private-ca): an ECDSA P-256 CA constrained, critically,
// to the cluster's ingressDomain and the Service names, with every IP address
// excluded. edit changes the template first; signer, when set, signs it in
// place of its own key.
func testRoot(t *testing.T, domain string, edit func(*x509.Certificate), signer *x509.Certificate, signerKey *ecdsa.PrivateKey) ([]byte, *x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, v4, _ := net.ParseCIDR("0.0.0.0/0")
	_, v6, _ := net.ParseCIDR("::/0")
	tmpl := &x509.Certificate{
		SerialNumber:                big.NewInt(1),
		Subject:                     pkix.Name{CommonName: "Bank of the Salish Sea tidepool root CA", Organization: []string{"Bank of the Salish Sea"}},
		NotBefore:                   time.Now().Add(-time.Hour),
		NotAfter:                    time.Now().Add(87600 * time.Hour),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{domain, "svc", "svc.cluster.local"},
		ExcludedIPRanges:            []*net.IPNet{v4, v6},
	}
	if edit != nil {
		edit(tmpl)
	}
	parent, parentKey := tmpl, key
	if signer != nil {
		parent, parentKey = signer, signerKey
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, parentKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), cert, key
}

func TestParseRoot(t *testing.T) {
	good, cert, key := testRoot(t, "tidepool.localhost", nil, nil, nil)
	r, err := ParseRoot(good, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.Domains, []string{"tidepool.localhost"}) {
		t.Errorf("domains = %q", r.Domains)
	}
	if !bytes.Equal(r.PEM, good) {
		t.Errorf("PEM = %q", r.PEM)
	}
	if len(strings.Split(r.Fingerprint(), ":")) != 32 {
		t.Errorf("fingerprint = %s", r.Fingerprint())
	}
	// Surrounding blank lines, as a ConfigMap may hold, are not a second
	// block.
	if _, err := ParseRoot(append(append([]byte("\n\n"), good...), "\n\n"...), time.Now()); err != nil {
		t.Errorf("padded: %v", err)
	}

	other, _, _ := testRoot(t, "other.localhost", nil, nil, nil)
	leaf, _, _ := testRoot(t, "tidepool.localhost", nil, cert, key)
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: []byte{1}})
	for _, tc := range []struct {
		name string
		data []byte
		now  time.Time
		want string
	}{
		{"empty", nil, time.Now(), "the root is empty"},
		{"not PEM", []byte("hello"), time.Now(), "not PEM"},
		{"a key", keyPEM, time.Now(), "EC PRIVATE KEY block"},
		{"two roots", append(slices.Clone(good), other...), time.Now(), "holds 2 certificates"},
		{"expired", good, time.Now().Add(87601 * time.Hour), "not now"},
		{"not yet", good, time.Now().Add(-2 * time.Hour), "not now"},
		{"signed by another", leaf, time.Now(), "not self-signed"},
		{"not a CA", mint(t, func(c *x509.Certificate) { c.IsCA = false; c.KeyUsage = x509.KeyUsageDigitalSignature }), time.Now(), "not a CA certificate"},
		{"no constraints", mint(t, func(c *x509.Certificate) { c.PermittedDNSDomains = nil }), time.Now(), "no critical name constraints"},
		{"not critical", mint(t, func(c *x509.Certificate) { c.PermittedDNSDomainsCritical = false }), time.Now(), "no critical name constraints"},
		{"IPs allowed", mint(t, func(c *x509.Certificate) { c.ExcludedIPRanges = c.ExcludedIPRanges[:1] }), time.Now(), "does not exclude every IP address"},
		{"no IPs excluded", mint(t, func(c *x509.Certificate) { c.ExcludedIPRanges = nil }), time.Now(), "does not exclude every IP address"},
		{"emails", mint(t, func(c *x509.Certificate) { c.PermittedEmailAddresses = []string{"example.com"} }), time.Now(), "permits names other than DNS names"},
		{"every name", mint(t, func(c *x509.Certificate) { c.PermittedDNSDomains = append(c.PermittedDNSDomains, "") }), time.Now(), "matches every name"},
		{"a leading dot", mint(t, func(c *x509.Certificate) { c.PermittedDNSDomains = []string{".tidepool.localhost", "svc"} }), time.Now(), "not a plain domain"},
		{"com", mint(t, func(c *x509.Certificate) { c.PermittedDNSDomains = []string{"com", "svc"} }), time.Now(), "a whole top-level domain"},
		{"localhost", mint(t, func(c *x509.Certificate) { c.PermittedDNSDomains = []string{"localhost", "svc"} }), time.Now(), "a whole top-level domain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRoot(tc.data, tc.now)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// mint is a tidepool root with the template edited.
func mint(t *testing.T, edit func(*x509.Certificate)) []byte {
	t.Helper()
	data, _, _ := testRoot(t, "tidepool.localhost", edit, nil, nil)
	return data
}

func TestHostLine(t *testing.T) {
	for domain, want := range map[string]string{
		"tidepool.localhost":     "127.0.0.1 k8s.tidepool.localhost keycloak.tidepool.localhost argocd.tidepool.localhost # holos tidepool",
		"localhost":              "127.0.0.1 k8s.localhost keycloak.localhost argocd.localhost # holos tidepool",
		"treasury.bank.internal": "",
		"notlocalhost":           "",
	} {
		if got := HostLine("tidepool", domain); got != want {
			t.Errorf("%s: %q, want %q", domain, got, want)
		}
	}
}

// What WriteHostTrust prints runs: the /etc/hosts lines replace the
// cluster's own lines, however often they run, and the undo takes off those
// and nothing else. The test runs them against a copy, with sudo dropped.
func TestWriteHostTrust(t *testing.T) {
	data, _, _ := testRoot(t, "tidepool.localhost", nil, nil, nil)
	root, err := ParseRoot(data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	path := "/home/a b/.config/holos/talos/tidepool/root-ca.pem"
	var out bytes.Buffer
	if err := WriteHostTrust(&out, "tidepool", path, root); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Wrote cluster tidepool's private root to " + path + "\n",
		"  it may sign  DNS names under tidepool.localhost, svc, svc.cluster.local, and no IP address\n",
		"Nothing on this machine was changed.",
		"sudo install -m 0644 '" + path + "' /usr/local/share/ca-certificates/tidepool-root-ca.crt\nsudo update-ca-certificates\n",
		"sudo install -m 0644 '" + path + "' /etc/pki/ca-trust/source/anchors/tidepool-root-ca.pem\nsudo update-ca-trust\n",
		"certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n 'Bank of the Salish Sea tidepool root CA' -i '" + path + "'\n",
		"find ~/.config/mozilla/firefox ~/.mozilla/firefox ~/snap/firefox/common/.mozilla/firefox ",
		"~/snap/chromium/current/.pki/nssdb",
		"echo '127.0.0.1 k8s.tidepool.localhost keycloak.tidepool.localhost argocd.tidepool.localhost # holos tidepool' | sudo tee -a /etc/hosts >/dev/null\n",
		"sudo rm -f /usr/local/share/ca-certificates/tidepool-root-ca.crt && sudo update-ca-certificates --fresh",
		"sudo rm -f /etc/pki/ca-trust/source/anchors/tidepool-root-ca.pem && sudo update-ca-trust",
		"while certutil -d sql:$HOME/.pki/nssdb -D -n 'Bank of the Salish Sea tidepool root CA' 2>/dev/null; do :; done\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("output lacks %q:\n%s", want, text)
		}
	}

	// The hosts lines and their undo, run against a copy of a hosts file.
	if _, err := exec.LookPath("sed"); err != nil {
		t.Skip("no sed")
	}
	hosts := filepath.Join(t.TempDir(), "hosts")
	before := "127.0.0.1 localhost\n::1 localhost ip6-localhost\n10.0.0.1 k8s.tidepool.localhost # holos tidepoolx\n"
	stale := "127.0.0.1 old.tidepool.localhost # holos tidepool\n"
	if err := os.WriteFile(hosts, []byte(before+stale), 0o644); err != nil {
		t.Fatal(err)
	}
	section := func(start string) string {
		_, rest, ok := strings.Cut(text, start)
		if !ok {
			t.Fatalf("no %q in:\n%s", start, text)
		}
		var lines []string
		for _, l := range strings.Split(strings.TrimPrefix(rest, "\n"), "\n") {
			if strings.Contains(l, "/etc/hosts") && !strings.HasPrefix(l, "#") {
				lines = append(lines, strings.ReplaceAll(strings.ReplaceAll(l, "sudo ", ""), "/etc/hosts", hosts))
			}
			if l == "" {
				break
			}
		}
		return strings.Join(lines, "\n")
	}
	sh := func(script string) {
		t.Helper()
		if out, err := exec.Command("sh", "-c", script).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", script, err, out)
		}
	}
	write := section("# /etc/hosts:")
	line := "127.0.0.1 k8s.tidepool.localhost keycloak.tidepool.localhost argocd.tidepool.localhost # holos tidepool\n"
	for i := 0; i < 2; i++ {
		sh(write)
		if got, _ := os.ReadFile(hosts); string(got) != before+line {
			t.Errorf("after %d runs:\n%s", i+1, got)
		}
	}
	sh(section("# To undo all of it:"))
	if got, _ := os.ReadFile(hosts); string(got) != before {
		t.Errorf("after the undo:\n%s", got)
	}
	// A hosts file whose last line is not ended keeps that line whole.
	if err := os.WriteFile(hosts, []byte(strings.TrimSuffix(before, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	sh(write)
	if got, _ := os.ReadFile(hosts); string(got) != before+line {
		t.Errorf("after a run on a file with no final newline:\n%q", got)
	}

	// A cluster whose names are in a zone gets no hosts lines.
	garage, _, _ := testRoot(t, "treasury.bank.internal", nil, nil, nil)
	if root, err = ParseRoot(garage, time.Now()); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	WriteHostTrust(&out, "treasury", "/tmp/root.pem", root)
	if strings.Contains(out.String(), "/etc/hosts") {
		t.Errorf("a garage cluster's output names /etc/hosts:\n%s", out.String())
	}
}

func TestExportRoot(t *testing.T) {
	l := newLab(t, labConfig(microvm))
	ctx := context.Background()
	// Before bootstrap there is no kubeconfig.
	if err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{}); err == nil || !strings.Contains(err.Error(), "run: talosvm bootstrap -cluster lab") {
		t.Errorf("no kubeconfig: %v", err)
	}
	l.write("kubeconfig", "x\n")
	// Before trust-manager has written the root.
	if err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{}); err == nil || !strings.Contains(err.Error(), "once private-ca-bundle is synced") {
		t.Errorf("no root: %v", err)
	}
	if _, err := os.Stat(l.state(rootFile)); !os.IsNotExist(err) {
		t.Errorf("a failed export wrote %s: %v", rootFile, err)
	}
	// A root that is not constrained is refused, and nothing is written.
	l.kc.root = string(mint(t, func(c *x509.Certificate) { c.PermittedDNSDomains = nil }))
	if err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{}); err == nil || !strings.Contains(err.Error(), "no critical name constraints") {
		t.Errorf("unconstrained root: %v", err)
	}
	if _, err := os.Stat(l.state(rootFile)); !os.IsNotExist(err) {
		t.Errorf("a refused root was written: %v", err)
	}

	data, _, _ := testRoot(t, "lab.localhost", nil, nil, nil)
	l.kc.root = string(data)
	l.out.Reset()
	if err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(l.state(rootFile))
	if err != nil || fi.Mode().Perm() != 0o644 {
		t.Fatalf("%s: %v, %v, want 0644", rootFile, fi, err)
	}
	if got := l.read(rootFile); got != string(data) {
		t.Errorf("wrote %q", got)
	}
	if !strings.Contains(l.out.String(), "Wrote cluster lab's private root to "+l.state(rootFile)) ||
		!strings.Contains(l.out.String(), "127.0.0.1 k8s.lab.localhost keycloak.lab.localhost argocd.lab.localhost # holos lab") {
		t.Errorf("output:\n%s", l.out)
	}
	// -out names another file; nothing ran talosctl.
	other := filepath.Join(t.TempDir(), "root.pem")
	if err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{Out: other}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(other); string(got) != string(data) {
		t.Errorf("-out wrote %q", got)
	}
	if got := l.talosctl(); len(got) != 0 {
		t.Errorf("talosctl calls: %q", got)
	}
}

func TestTrustRoot(t *testing.T) {
	l := newLab(t, labConfig(microvm))
	ctx := context.Background()
	if err := l.r.TrustRoot(ctx, l.o); err == nil || !strings.Contains(err.Error(), "no inventory") {
		t.Errorf("no inventory: %v", err)
	}
	l.write("nodes.json", labInventory)
	l.write("talosconfig", "x\n")
	l.write("kubeconfig", "x\n")
	data, _, _ := testRoot(t, "lab.localhost", nil, nil, nil)
	l.kc.root = string(data)
	system := "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"
	l.kc.stores = map[string]string{}
	addrs := []string{"192.0.2.90", "192.0.2.91", "192.0.2.92", "192.0.2.93"}
	for _, a := range addrs {
		l.kc.stores[a] = "system:\n" + system
	}
	// One node's patch fails: the others are patched, and the run fails
	// naming it.
	l.kc.patchFails = []string{"192.0.2.92"}
	err := l.r.TrustRoot(ctx, l.o)
	if err == nil || !strings.Contains(err.Error(), "nodes without the root: lab-microvm-1; run: talosvm trust -cluster lab") {
		t.Errorf("a failed patch: %v", err)
	}
	patches := func() []string {
		var out []string
		for _, c := range l.talosctl() {
			if strings.Contains(c, " patch ") {
				out = append(out, c)
			}
		}
		l.kc.calls = nil
		return out
	}
	want := []string{}
	for _, a := range addrs {
		want = append(want, "talosctl -n "+a+" patch machineconfig --mode no-reboot --patch @STATE/trusted-roots.yaml")
	}
	if got := patches(); !slices.Equal(got, want) {
		t.Errorf("patches =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	doc := l.read(trustedRootsFile)
	if !strings.Contains(doc, "kind: TrustedRootsConfig\nname: private-ca\ncertificates: |\n  -----BEGIN CERTIFICATE-----\n") {
		t.Errorf("document:\n%s", doc)
	}
	l.ownersAlone(trustedRootsFile)

	// Again: only the node without it is patched.
	l.kc.patchFails = nil
	l.out.Reset()
	if err := l.r.TrustRoot(ctx, l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	if got := patches(); !slices.Equal(got, want[2:3]) {
		t.Errorf("rerun patches = %q", got)
	}
	for _, a := range addrs {
		r, _ := ParseRoot(data, time.Now())
		if !trusts([]byte(l.kc.stores[a]), r) {
			t.Errorf("%s does not trust the root:\n%s", a, l.kc.stores[a])
		}
	}
	if !strings.Contains(l.out.String(), "lab-cp-1 (192.0.2.90): trusts the root\n") {
		t.Errorf("output:\n%s", l.out)
	}
	// And again: nothing to do.
	if err := l.r.TrustRoot(ctx, l.o); err != nil {
		t.Fatal(err)
	}
	if got := patches(); len(got) != 0 {
		t.Errorf("third run patched %q", got)
	}

	// A node that takes the patch but whose store never shows the root
	// fails the run, after waiting.
	other, _, _ := testRoot(t, "lab.localhost", nil, nil, nil)
	l.kc.root = string(other)
	l.kc.stale = []string{"192.0.2.93"}
	if err := l.r.TrustRoot(ctx, l.o); err == nil || !strings.Contains(err.Error(), "nodes without the root: lab-microvm-2;") {
		t.Errorf("a stale store: %v", err)
	}

	// From now on gen generates every node's config with the document.
	l.kc.calls = nil
	if err := l.r.Gen(ctx, l.o); err != nil {
		t.Fatal(err)
	}
	if got := l.talosctl(); !slices.ContainsFunc(got, func(c string) bool {
		return strings.HasPrefix(c, "talosctl gen config ") && strings.HasSuffix(c, " --config-patch @STATE/trusted-roots.yaml --output GEN --force")
	}) {
		t.Errorf("gen does not take the document:\n%s", strings.Join(got, "\n"))
	}
	// And says so, with the root's fingerprint, the one the last run wrote.
	r2, _ := ParseRoot(other, time.Now())
	if !strings.Contains(l.out.String(), "every node takes the private root in "+l.state(trustedRootsFile)+", sha256 "+r2.Fingerprint()+"; after a rebuild or a new root, run: talosvm trust -cluster lab") {
		t.Errorf("gen's output:\n%s", l.out)
	}
	// A document with no certificate stops gen.
	l.write(trustedRootsFile, "kind: TrustedRootsConfig\n")
	if err := l.r.Gen(ctx, l.o); err == nil || !strings.Contains(err.Error(), "holds no certificate") {
		t.Errorf("gen with a broken document: %v", err)
	}
}

// fakeCertutil is a certutil that keeps each store's certificates as lines
// of a file in the store's directory: -A adds one, -D removes one and fails
// when there is none, as certutil does, and -N makes the store.
const fakeCertutil = `#!/bin/sh
d= n= op=
while [ $# -gt 0 ]; do
  case $1 in
    -d) d=${2#sql:}; shift ;;
    -n) n=$2; shift ;;
    -A|-D|-N) op=$1 ;;
  esac
  shift
done
case $op in
  -N) mkdir -p "$d" && : > "$d/cert9.db" ;;
  -A) echo "$n" >> "$d/certs" ;;
  -D) [ -s "$d/certs" ] || exit 1; sed -i '1d' "$d/certs" ;;
esac
`

// The printed NSS commands, and their undo, run in sh and in zsh, which
// stops on a glob that matches nothing: they trust the root in ~/.pki/nssdb
// and in every Firefox profile that exists, wherever the others are missing,
// a profile whose path has a space included, and the undo takes off every
// certificate of the nickname, a second one added before included.
func TestWriteHostTrustNSS(t *testing.T) {
	data, _, _ := testRoot(t, "tidepool.localhost", nil, nil, nil)
	root, err := ParseRoot(data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := WriteHostTrust(&out, "tidepool", "/tmp/root.pem", root); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	block := func(start, end string) string {
		_, rest, _ := strings.Cut(text, start)
		_, rest, _ = strings.Cut(rest, "\n") // the rest of the heading's line
		rest, _, _ = strings.Cut(rest, end)
		var lines []string
		for _, l := range strings.Split(rest, "\n") {
			if l != "" && !strings.HasPrefix(l, "#") && !strings.Contains(l, "sudo ") {
				lines = append(lines, l)
			}
		}
		return strings.Join(lines, "\n")
	}
	add := block("# Chromium, Chrome and Firefox", "# What that misses")
	undo := block("# To undo all of it:", "\x00")
	if !strings.Contains(add, "certutil") || !strings.Contains(undo, "-D") {
		t.Fatalf("no NSS commands in:\n%s", text)
	}
	for _, shell := range [][]string{{"sh", "-c"}, {"zsh", "-f", "-c"}} {
		if _, err := exec.LookPath(shell[0]); err != nil {
			t.Logf("no %s", shell[0])
			continue
		}
		t.Run(shell[0], func(t *testing.T) {
			home, bin := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "certutil"), []byte(fakeCertutil), 0o755); err != nil {
				t.Fatal(err)
			}
			profiles := []string{".config/mozilla/firefox/abc.default-esr", ".mozilla/firefox/old profile"}
			for _, p := range profiles {
				dir := filepath.Join(home, p)
				os.MkdirAll(dir, 0o700)
				os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600)
			}
			// A directory with no store is passed over.
			os.MkdirAll(filepath.Join(home, ".mozilla/firefox/Crash Reports"), 0o700)
			run := func(script string) {
				t.Helper()
				cmd := exec.Command(shell[0], append(shell[1:], script)...)
				cmd.Env = []string{"HOME=" + home, "PATH=" + bin + ":/usr/bin:/bin"}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s\n%s", err, out, script)
				}
			}
			certs := func(dir string) string {
				b, _ := os.ReadFile(filepath.Join(home, dir, "certs"))
				return string(b)
			}
			want := "Bank of the Salish Sea tidepool root CA\n"
			run(add)
			for _, d := range append([]string{".pki/nssdb"}, profiles...) {
				if got := certs(d); got != want {
					t.Errorf("%s after adding: %q", d, got)
				}
			}
			if _, err := os.Stat(filepath.Join(home, ".mozilla/firefox/Crash Reports/certs")); err == nil {
				t.Errorf("a directory without a store was given a certificate")
			}
			run(add) // a second root under the same nickname
			run(undo)
			for _, d := range append([]string{".pki/nssdb"}, profiles...) {
				if got := certs(d); got != "" {
					t.Errorf("%s after the undo: %q", d, got)
				}
			}
		})
	}
}
