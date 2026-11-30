package talos

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The cluster's private root, as the platform publishes it: trust-manager
// writes the root cert-manager minted in the cluster to this ConfigMap key in
// every namespace (holos/README.md, The private CA). Neither the root nor its
// key is in git, so the root is read from a running cluster.
const (
	rootNamespace = "default"
	rootConfigMap = "private-ca"
	rootKey       = "ca.crt"
	// rootFile is where ExportRoot writes the root, in the cluster's state
	// directory, beside its kubeconfig.
	rootFile = "root-ca.pem"
	// trustedRootsFile is the Talos TrustedRootsConfig document TrustRoot
	// patches onto the nodes, kept in the state directory so that gen
	// generates the nodes' configs with it and a later apply keeps it.
	trustedRootsFile = "trusted-roots.yaml"
	// trustedRootsName names the document, and is the header Talos writes
	// above its certificates in the node's trust store.
	trustedRootsName = "private-ca"
	// nodeTrustStore is the bundle Talos writes, the system roots and every
	// TrustedRootsConfig's certificates.
	nodeTrustStore = "/etc/ssl/certs/ca-certificates.crt"
)

// PlatformHosts are the labels under a cluster's ingressDomain of the
// platform names that programs which ask DNS for every name use. A browser,
// and curl, resolve every name under .localhost to the loopback address
// themselves; Go programs built without cgo, as kubectl, kubelogin, argocd and
// talosctl are released, ask the resolver, which on a host without
// systemd-resolved's stub does not answer .localhost. So on a cluster whose
// names are under .localhost, these go into /etc/hosts:
//
//   - k8s, the API server behind the platform authenticator, which kubectl
//     dials;
//   - keycloak, the OIDC issuer, which kubelogin dials for a token;
//   - argocd, which the argocd CLI dials.
//
// talosctl dials the nodes by address and needs no name. A tenant's names,
// and the platform's other names, are used in a browser and need no line.
// holos/rendertest's TestTidepoolNames holds each to a route in
// tidepool's committed render.
var PlatformHosts = []string{"k8s", "keycloak", "argocd"}

// Root is a cluster's private root, as it was read and checked.
type Root struct {
	// PEM is the certificate as the cluster publishes it.
	PEM  []byte
	Cert *x509.Certificate
	// Domains are the DNS subtrees the root may sign outside the
	// cluster's Service names: its ingressDomain.
	Domains []string
}

// ParseRoot reads a cluster's private root and refuses one it would be
// unreasonable to trust on a person's own machine: anything but one
// self-signed CA certificate, an expired one, or one that is not constrained
// to the cluster's names. The constraint is what makes trusting it
// reasonable (the Cluster_Qualified_Hostnames planning project): it may sign
// DNS names only in the permitted subtrees, critically, and no IP address.
func ParseRoot(data []byte, now time.Time) (*Root, error) {
	var certs []*x509.Certificate
	rest := bytes.TrimSpace(data)
	for len(rest) > 0 {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return nil, errors.New("the root is not PEM")
		}
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("the root holds a %s block, want CERTIFICATE alone", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("the root: %w", err)
		}
		certs = append(certs, c)
		rest = bytes.TrimSpace(rest)
	}
	switch len(certs) {
	case 0:
		return nil, errors.New("the root is empty")
	case 1:
	default:
		return nil, fmt.Errorf("the root holds %d certificates, want one", len(certs))
	}
	c := certs[0]
	name := c.Subject.CommonName
	if !c.IsCA || !c.BasicConstraintsValid {
		return nil, fmt.Errorf("%q is not a CA certificate", name)
	}
	if err := c.CheckSignatureFrom(c); err != nil {
		return nil, fmt.Errorf("%q is not self-signed: %w", name, err)
	}
	if now.Before(c.NotBefore) || now.After(c.NotAfter) {
		return nil, fmt.Errorf("%q is valid from %s to %s, not now", name, c.NotBefore.UTC().Format(time.RFC3339), c.NotAfter.UTC().Format(time.RFC3339))
	}
	if len(c.PermittedDNSDomains) == 0 || !c.PermittedDNSDomainsCritical {
		return nil, fmt.Errorf("%q carries no critical name constraints, so it could vouch for any name; refusing to have it trusted", name)
	}
	if !excludesEveryIP(c.ExcludedIPRanges) {
		return nil, fmt.Errorf("%q does not exclude every IP address, so it could vouch for one; refusing to have it trusted", name)
	}
	if len(c.PermittedIPRanges) > 0 || len(c.PermittedEmailAddresses) > 0 || len(c.PermittedURIDomains) > 0 {
		return nil, fmt.Errorf("%q permits names other than DNS names; refusing to have it trusted", name)
	}
	r := &Root{PEM: append(bytes.TrimSpace(data), '\n'), Cert: c}
	for _, d := range c.PermittedDNSDomains {
		if err := checkPermitted(d); err != nil {
			return nil, fmt.Errorf("%q permits %s; refusing to have it trusted", name, err)
		}
		if d != "svc" && !strings.HasPrefix(d, "svc.") {
			r.Domains = append(r.Domains, d)
		}
	}
	return r, nil
}

// checkPermitted refuses a permitted DNS subtree that is too wide to trust:
// an empty one, which matches every name, a leading dot, which Go and
// OpenSSL read differently, or a single label such as com or localhost,
// which is a whole top-level domain. svc, the Service names, is the one
// single label the platform's roots permit (holos/components/private-ca).
func checkPermitted(d string) error {
	switch {
	case d == "" || d == ".":
		return fmt.Errorf("the empty DNS subtree %q, which matches every name", d)
	case strings.HasPrefix(d, ".") || strings.HasSuffix(d, ".") || strings.Contains(d, ".."):
		return fmt.Errorf("the DNS subtree %q, which is not a plain domain", d)
	case d != "svc" && !strings.Contains(d, "."):
		return fmt.Errorf("the DNS subtree %q, a whole top-level domain", d)
	}
	return nil
}

// UnderLocalhost reports whether a domain is localhost or under it, which
// every host resolves to its own loopback (RFC 6761): such a cluster's
// gateway is on the host's 127.0.0.1. The istio-cni component uses the same
// predicate to turn ztunnel's DNS capture off.
func UnderLocalhost(domain string) bool {
	return domain == "localhost" || strings.HasSuffix(domain, ".localhost")
}

// excludesEveryIP reports whether the ranges hold 0.0.0.0/0 and ::/0.
func excludesEveryIP(ranges []*net.IPNet) bool {
	v4, v6 := false, false
	for _, n := range ranges {
		ones, _ := n.Mask.Size()
		if ones != 0 {
			continue
		}
		if n.IP.To4() != nil {
			v4 = true
		} else {
			v6 = true
		}
	}
	return v4 && v6
}

// Fingerprint is the root's SHA-256, as openssl x509 -fingerprint prints it.
func (r *Root) Fingerprint() string { return fingerprint(r.Cert) }

// readRoot reads the root the cluster publishes, as its admin.
func (r *Runner) readRoot(ctx context.Context, o ClusterOptions) (*Root, error) {
	if !nonEmpty(o.Kubeconfig()) {
		return nil, fmt.Errorf("no kubeconfig at %s; run: talosvm bootstrap -cluster %s", o.Kubeconfig(), r.Config.Cluster)
	}
	out, err := o.Tools.Kubectl(ctx, "--kubeconfig", o.Kubeconfig(), kubectlTimeout,
		"-n", rootNamespace, "get", "configmap", rootConfigMap, "-o", "json")
	if err != nil {
		return nil, fmt.Errorf("cannot read the cluster's private root, ConfigMap %s/%s, which trust-manager writes once private-ca-bundle is synced: %w", rootNamespace, rootConfigMap, err)
	}
	var cm struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(out, &cm); err != nil {
		return nil, fmt.Errorf("ConfigMap %s/%s: %w", rootNamespace, rootConfigMap, err)
	}
	data, ok := cm.Data[rootKey]
	if !ok || strings.TrimSpace(data) == "" {
		return nil, fmt.Errorf("ConfigMap %s/%s has no %s yet", rootNamespace, rootConfigMap, rootKey)
	}
	root, err := ParseRoot([]byte(data), time.Now())
	if err != nil {
		return nil, fmt.Errorf("ConfigMap %s/%s: %w", rootNamespace, rootConfigMap, err)
	}
	return root, nil
}

// ExportRootOptions are what ExportRoot needs beside the cluster's.
type ExportRootOptions struct {
	// Out is where the root is written; empty is root-ca.pem in the
	// cluster's state directory.
	Out string
	// Stores, when set, are this machine's trust stores, which ExportRoot
	// reads first: while an older root of the cluster is trusted in one of
	// them it refuses, and names the command that removes it, so that roots
	// named for the cluster do not pile up there, a rebuild after a rebuild.
	Stores *HostStores
}

// ExportRoot reads the cluster's private root, writes it to a file, and
// prints, without running any of them, the commands that trust it on this
// machine, the /etc/hosts line that names the platform for the programs that
// ask DNS, and the commands that undo both. It changes nothing but the file:
// trusting a root is the person's own decision, made once, with sudo, by them
// or their agent (Newcomer_Onboarding interview Q7).
func (r *Runner) ExportRoot(ctx context.Context, o ClusterOptions, eo ExportRootOptions) error {
	if o.Tools == nil {
		return errors.New("no kubectl to run")
	}
	root, err := r.readRoot(ctx, o)
	if err != nil {
		return err
	}
	if eo.Stores != nil {
		copies, notes := eo.Stores.Find(ctx, r.Config.Cluster, RootOf(root.Domains))
		for _, n := range notes {
			r.logf("%s", n)
		}
		if old := OldRoots(copies, root.Fingerprint()); len(old) > 0 {
			return fmt.Errorf("an older root of cluster %s is still trusted on this machine, in %s; remove it before trusting the cluster's root, %s, by running this and then the commands it prints:\n\n  %s",
				r.Config.Cluster, Places(oldCopies(copies, old)), root.Fingerprint(), UntrustCommand(r.Config.Cluster, old))
		}
	}
	out := eo.Out
	if out == "" {
		if err := os.MkdirAll(o.StateDir, 0o700); err != nil {
			return err
		}
		out = o.state(rootFile)
	}
	if out, err = filepath.Abs(out); err != nil {
		return err
	}
	// The root is public: 0644, so a sudo install copies a file anyone may
	// read, though the state directory it is in is the owner's alone.
	if err := os.WriteFile(out, root.PEM, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(out, 0o644); err != nil {
		return err
	}
	return WriteHostTrust(r.Out, r.Config.Cluster, out, root)
}

// firefoxProfiles are where Firefox keeps its profiles, each with an NSS
// store of its own, which the printed commands search with find rather than
// a glob, so a directory that is not there is no error in any shell (zsh
// stops on a glob that matches nothing): ~/.config/mozilla/firefox, where Firefox makes new
// profiles since it moved to the XDG directories (Debian 13's firefox-esr
// 153 does), ~/.mozilla/firefox, where older profiles stay, and the snap's
// and the Flatpak's.
const firefoxProfiles = "~/.config/mozilla/firefox ~/.mozilla/firefox ~/snap/firefox/common/.mozilla/firefox ~/.var/app/org.mozilla.firefox/.mozilla/firefox"

// hostsMarker ends every /etc/hosts line written for the cluster, so the
// undo removes those lines and nothing else.
func hostsMarker(cluster string) string { return "# holos " + cluster }

// ShellQuote quotes s for a POSIX shell, and for zsh, which expands a word
// that starts with = as a command's path.
func ShellQuote(s string) string {
	if s != "" && s[0] != '=' && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=@%+,") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// HostsSed is the sed expression, quoted, that deletes the cluster's lines
// from /etc/hosts: those that end in its marker, with any blanks after it.
func HostsSed(cluster string) string {
	return "'/ " + hostsMarker(cluster) + "[[:blank:]]*$/d'"
}

// HasHostLine reports whether the hosts file's content has a line that
// HostsSed deletes.
func HasHostLine(hosts []byte, cluster string) bool {
	for _, l := range strings.Split(string(hosts), "\n") {
		if strings.HasSuffix(strings.TrimRight(l, " \t\r"), " "+hostsMarker(cluster)) {
			return true
		}
	}
	return false
}

// HostLine is the /etc/hosts line for the platform names of a cluster whose
// names are under domain, or "" when domain is not under .localhost: the
// gateway of such a cluster is on this machine's loopback, and the names of
// any other are in a DNS zone that answers them.
func HostLine(cluster, domain string) string {
	if !UnderLocalhost(domain) {
		return ""
	}
	names := make([]string, len(PlatformHosts))
	for i, h := range PlatformHosts {
		names[i] = h + "." + domain
	}
	return "127.0.0.1 " + strings.Join(names, " ") + " " + hostsMarker(cluster)
}

// WriteHostTrust prints what trusts the root at path on this machine and
// names the platform, and what undoes it. It runs nothing.
func WriteHostTrust(w io.Writer, cluster, path string, root *Root) error {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	file := ShellQuote(path)
	nick := ShellQuote(root.Cert.Subject.CommonName)
	debian := "/usr/local/share/ca-certificates/" + cluster + "-root-ca.crt"
	fedora := "/etc/pki/ca-trust/source/anchors/" + cluster + "-root-ca.pem"
	permitted := slices.Clone(root.Cert.PermittedDNSDomains)

	p("Wrote cluster %s's private root to %s", cluster, path)
	p("  subject      %s", Printable(root.Cert.Subject.String()))
	p("  sha256       %s", root.Fingerprint())
	p("  valid until  %s", root.Cert.NotAfter.UTC().Format(time.RFC3339))
	p("  it may sign  DNS names under %s, and no IP address", strings.Join(permitted, ", "))
	p("")
	p("Nothing on this machine was changed. Trusting the root is yours to decide: it")
	p("lets the cluster vouch for the names above to every program that trusts it.")
	p("To trust it, run the commands for your system, then those for your browsers.")
	p("")
	p("# Debian or Ubuntu: the system store, which curl, Go programs such as")
	p("# kubectl, kubelogin and argocd, and most other programs read.")
	p("sudo install -m 0644 %s %s", file, debian)
	p("sudo update-ca-certificates")
	p("")
	p("# Fedora: the system store, which Firefox reads as well.")
	p("sudo install -m 0644 %s %s", file, fedora)
	p("sudo update-ca-trust")
	p("")
	p("# Chromium, Chrome and Firefox read NSS stores of their own, in your home")
	p("# directory, not the system store. certutil is in libnss3-tools on Debian")
	p("# and Ubuntu and in nss-tools on Fedora. Run as yourself, not with sudo,")
	p("# and restart the browser after.")
	p("[ -f ~/.pki/nssdb/cert9.db ] || { mkdir -p ~/.pki/nssdb && certutil -d sql:$HOME/.pki/nssdb -N --empty-password; }")
	p("certutil -d sql:$HOME/.pki/nssdb -A -t C,, -n %s -i %s", nick, file)
	p("find %s -maxdepth 2 -name cert9.db 2>/dev/null | while IFS= read -r db; do", firefoxProfiles)
	p("  certutil -d \"sql:${db%%/cert9.db}\" -A -t C,, -n %s -i %s </dev/null", nick, file)
	p("done")
	p("# What that misses: a Firefox profile made after it runs, which takes the")
	p("# loop again; Chromium installed as a snap, whose store is")
	p("# ~/snap/chromium/current/.pki/nssdb, and a Flatpak Chromium or Chrome, under")
	p("# ~/.var/app/<app>/.pki/nssdb, each given the certutil -A line with that -d;")
	p("# and any other program that bundles its own roots, such as Python's")
	p("# certifi or a Node.js program, which takes the file by its own setting, such")
	p("# as SSL_CERT_FILE, REQUESTS_CA_BUNDLE or NODE_EXTRA_CA_CERTS. curl and")
	p("# kubectl also take it without any of this, by --cacert and")
	p("# --certificate-authority.")

	domainLines := []string{}
	for _, d := range root.Domains {
		if l := HostLine(cluster, d); l != "" {
			domainLines = append(domainLines, l)
		}
	}
	if len(domainLines) > 0 {
		p("")
		p("# /etc/hosts: browsers and curl resolve every name under .localhost to this")
		p("# machine themselves, but kubectl, kubelogin, argocd and other Go programs")
		p("# ask DNS, which answers .localhost only on a host with systemd-resolved's")
		p("# stub. These lines name the platform names they use, and replace any")
		p("# written for %s before. A tenant's names need no line.", cluster)
		p("sudo sed -i %s /etc/hosts", HostsSed(cluster))
		p("sudo sed -i -e '$a\\' /etc/hosts   # ends the last line, if it is not ended")
		for _, l := range domainLines {
			p("echo %s | sudo tee -a /etc/hosts >/dev/null", ShellQuote(l))
		}
	}

	p("")
	p("# To undo all of it:")
	p("sudo rm -f %s && sudo update-ca-certificates --fresh   # Debian or Ubuntu", debian)
	p("sudo rm -f %s && sudo update-ca-trust                  # Fedora", fedora)
	p("# certutil -D removes one certificate a run; the loops remove every one of")
	p("# that nickname, such as an older root added under it before.")
	p("while certutil -d sql:$HOME/.pki/nssdb -D -n %s 2>/dev/null; do :; done", nick)
	p("find %s -maxdepth 2 -name cert9.db 2>/dev/null | while IFS= read -r db; do", firefoxProfiles)
	p("  while certutil -d \"sql:${db%%/cert9.db}\" -D -n %s </dev/null 2>/dev/null; do :; done", nick)
	p("done")
	if len(domainLines) > 0 {
		p("sudo sed -i %s /etc/hosts", HostsSed(cluster))
	}
	p("# Or this root alone, by its fingerprint, wherever it is trusted here: run")
	p("# this, and then the commands it prints.")
	p("# %s", UntrustCommand(cluster, []string{root.Fingerprint()}))
	_, err := io.WriteString(w, b.String())
	return err
}

// TrustedRootsConfig is the Talos document that adds the root to a node's
// trust store. Talos rewrites the store with it without a reboot.
func TrustedRootsConfig(root *Root) []byte {
	var b strings.Builder
	b.WriteString("# The cluster's private root, which talosvm trust read from the cluster and\n")
	b.WriteString("# patched onto every node; gen generates the nodes' configs with it.\n")
	b.WriteString("apiVersion: v1alpha1\nkind: TrustedRootsConfig\nname: " + trustedRootsName + "\ncertificates: |\n")
	for _, line := range strings.Split(strings.TrimSpace(string(root.PEM)), "\n") {
		b.WriteString("  " + line + "\n")
	}
	return []byte(b.String())
}

// trustedRootsFingerprint is the SHA-256 of the certificate in a
// TrustedRootsConfig that TrustRoot wrote, whose PEM lines are indented
// under certificates.
func trustedRootsFingerprint(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		lines = append(lines, strings.TrimSpace(l))
	}
	block, _ := pem.Decode([]byte(strings.Join(lines, "\n")))
	if block == nil || block.Type != "CERTIFICATE" {
		return "", fmt.Errorf("%s holds no certificate; remove it, or run: talosvm trust", path)
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return (&Root{Cert: c}).Fingerprint(), nil
}

// trusts reports whether a node's trust store holds the root. pem.Decode
// passes over the text between blocks, such as the header Talos writes above
// a TrustedRootsConfig's certificates.
func trusts(store []byte, root *Root) bool {
	for rest := store; len(rest) > 0; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			return false
		}
		if bytes.Equal(block.Bytes, root.Cert.Raw) {
			return true
		}
	}
	return false
}

// TrustRoot gives every node of the cluster the cluster's private root, the
// step the garage does by hand after bootstrap (holos/README.md, Trusting the
// root on the workers): it reads the root from the running cluster, writes it
// as a TrustedRootsConfig into the state directory, patches it onto each node
// that does not trust it yet, without a reboot, and reads each node's trust
// store back. A node that already trusts it is left alone, so it is harmless
// to run again. From then on gen generates the nodes' configs with the
// document, so an apply keeps it. containerd reads the store when it starts:
// a node's pulls trust the root after its next restart.
func (r *Runner) TrustRoot(ctx context.Context, o ClusterOptions) error {
	if err := r.prepare(ctx, o); err != nil {
		return err
	}
	nodes, err := r.saved(o)
	if err != nil {
		return err
	}
	if !nonEmpty(o.Talosconfig()) {
		return fmt.Errorf("no talosconfig; run: talosvm gen -cluster %s", r.Config.Cluster)
	}
	root, err := r.readRoot(ctx, o)
	if err != nil {
		return err
	}
	doc := o.state(trustedRootsFile)
	if err := writeFile(doc, TrustedRootsConfig(root)); err != nil {
		return err
	}
	r.logf("root %s, sha256 %s, in %s", Printable(root.Cert.Subject.CommonName), root.Fingerprint(), doc)
	var failed []string
	for _, n := range nodes {
		read := func() ([]byte, error) {
			return o.Tools.Talosctl(ctx, "-n", n.Address, "read", nodeTrustStore)
		}
		store, err := read()
		if err == nil && trusts(store, root) {
			r.logf("%s (%s): trusts the root", n.Name, n.Address)
			continue
		}
		r.logf("%s (%s): patching", n.Name, n.Address)
		if _, err := o.Tools.Talosctl(ctx, "-n", n.Address, "patch", "machineconfig", "--mode", "no-reboot", "--patch", "@"+doc); err != nil {
			r.logf("%s: %s", n.Name, toolOutput(err))
			failed = append(failed, n.Name)
			continue
		}
		// Talos writes the store a moment after it takes the config.
		ok := false
		for i := 0; i < 12; i++ {
			if store, err = read(); err == nil && trusts(store, root) {
				ok = true
				break
			}
			if err := o.sleep(ctx, clusterPoll); err != nil {
				return err
			}
		}
		if !ok {
			r.logf("%s: %s does not hold the root after the patch", n.Name, nodeTrustStore)
			failed = append(failed, n.Name)
			continue
		}
		r.logf("%s (%s): trusts the root", n.Name, n.Address)
	}
	if len(failed) > 0 {
		return fmt.Errorf("nodes without the root: %s; run: talosvm trust -cluster %s", strings.Join(failed, ", "), r.Config.Cluster)
	}
	return nil
}
