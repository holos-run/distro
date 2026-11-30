package talos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// The system stores the printed trust commands install a cluster's root in,
// by the cluster's name, and the bundles each system builds from its
// anchors, which every program that reads the system store reads.
const (
	debianAnchorDir = "/usr/local/share/ca-certificates"
	fedoraAnchorDir = "/etc/pki/ca-trust/source/anchors"
	debianBundle    = "/etc/ssl/certs/ca-certificates.crt"
	fedoraBundle    = "/etc/pki/tls/certs/ca-bundle.crt"
)

func debianAnchor(cluster string) string { return debianAnchorDir + "/" + cluster + "-root-ca.crt" }
func fedoraAnchor(cluster string) string { return fedoraAnchorDir + "/" + cluster + "-root-ca.pem" }

// Store kinds of a TrustedCopy.
const (
	// StoreNSS is an NSS database, ~/.pki/nssdb or a Firefox profile's.
	StoreNSS = "nss"
	// StoreAnchor is a file the system store is built from, such as
	// /usr/local/share/ca-certificates/<cluster>-root-ca.crt.
	StoreAnchor = "anchor"
	// StoreBundle is the bundle the system builds from its anchors.
	StoreBundle = "bundle"
)

// TrustedCopy is one copy of a CA certificate in a trust store of this
// machine.
type TrustedCopy struct {
	Kind string
	// Store is the NSS database's directory, or the anchor's or bundle's
	// file.
	Store string
	// Nicknames are the nicknames an NSS copy may be under. certutil -L -n
	// lists every certificate of the nickname's subject, whichever nickname
	// each was added under, so these are every nickname of the subject's
	// certificates in the store. Trust is the first's trust flags, such as
	// C,,.
	Nicknames []string
	Trust     string
	Cert      *x509.Certificate
}

// Fingerprint is the certificate's SHA-256, as Root.Fingerprint prints it.
func (c TrustedCopy) Fingerprint() string { return fingerprint(c.Cert) }

func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	parts := make([]string, len(sum))
	for i, b := range sum {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, ":")
}

// NormalizeFingerprint reads a SHA-256 fingerprint as openssl or this
// package prints it, with or without colons, in either case, and with
// openssl's "sha256 Fingerprint=" in front, and returns it as Fingerprint
// prints it.
func NormalizeFingerprint(s string) (string, error) {
	s = strings.TrimSpace(s)
	if _, v, ok := strings.Cut(s, "="); ok {
		s = v
	}
	hex := strings.ToUpper(strings.ReplaceAll(s, ":", ""))
	if len(hex) != 64 || strings.Trim(hex, "0123456789ABCDEF") != "" {
		return "", fmt.Errorf("%q is not a SHA-256 fingerprint: want 32 bytes in hex, such as openssl x509 -noout -fingerprint -sha256 prints", s)
	}
	parts := make([]string, 32)
	for i := range parts {
		parts[i] = hex[2*i : 2*i+2]
	}
	return strings.Join(parts, ":"), nil
}

// HostStores reads the trust stores of this machine that the commands
// WriteHostTrust prints add a root to. It changes nothing: reading a store
// needs no sudo, the NSS stores being in the person's home directory and the
// system's readable by all.
type HostStores struct {
	// Home is the person's home directory, where the NSS stores are.
	Home string
	// Certutil runs certutil with args and returns what it prints; nil
	// when certutil is not installed, and then no NSS store is read.
	Certutil func(ctx context.Context, args ...string) ([]byte, error)
	// Files are the system's anchors and bundles to read, by kind; nil is
	// SystemFiles(cluster).
	Files map[string]string
}

// RunCertutil is a HostStores.Certutil that runs the certutil at path.
func RunCertutil(path string) func(ctx context.Context, args ...string) ([]byte, error) {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		return execTool(ctx, path, args, nil, nil)
	}
}

// SystemFiles are the anchors the printed commands write for cluster and the
// bundles they rebuild, Debian's and Fedora's, by path, each with its kind.
func SystemFiles(cluster string) map[string]string {
	return map[string]string{
		debianAnchor(cluster): StoreAnchor,
		fedoraAnchor(cluster): StoreAnchor,
		debianBundle:          StoreBundle,
		fedoraBundle:          StoreBundle,
	}
}

// NSSStores are the NSS databases under home that the printed commands
// add a root to: ~/.pki/nssdb, when it holds a cert9.db, and each Firefox
// profile's, found as the printed find finds them.
func NSSStores(home string) []string {
	var out []string
	if home == "" {
		return nil
	}
	if fileExists(filepath.Join(home, ".pki", "nssdb", "cert9.db")) {
		out = append(out, filepath.Join(home, ".pki", "nssdb"))
	}
	for _, base := range strings.Fields(firefoxProfiles) {
		base = filepath.Join(home, strings.TrimPrefix(base, "~/"))
		if fileExists(filepath.Join(base, "cert9.db")) {
			out = append(out, base)
		}
		entries, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range entries {
			dir := filepath.Join(base, e.Name())
			if e.IsDir() && fileExists(filepath.Join(dir, "cert9.db")) {
				out = append(out, dir)
			}
		}
	}
	return out
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

// Find returns every CA certificate in the stores that match accepts, and
// notes on what it could not read. A store that is not there is no note.
func (h HostStores) Find(ctx context.Context, cluster string, match func(*x509.Certificate) bool) ([]TrustedCopy, []string) {
	var out []TrustedCopy
	var notes []string
	files := h.Files
	if files == nil {
		files = SystemFiles(cluster)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			notes = append(notes, fmt.Sprintf("cannot read %s: %v", p, err))
			continue
		}
		for _, c := range PEMCertificates(data) {
			if c.IsCA && match(c) {
				out = append(out, TrustedCopy{Kind: files[p], Store: p, Cert: c})
			}
		}
	}
	stores := NSSStores(h.Home)
	if len(stores) > 0 && h.Certutil == nil {
		notes = append(notes, fmt.Sprintf("certutil is not installed, so the NSS stores %s were not read", strings.Join(stores, ", ")))
		return out, notes
	}
	for _, dir := range stores {
		list, err := h.Certutil(ctx, "-d", "sql:"+dir, "-L")
		if err != nil {
			notes = append(notes, fmt.Sprintf("cannot list %s: %v", dir, err))
			continue
		}
		var found []TrustedCopy
		for _, e := range nssList(list) {
			data, err := h.Certutil(ctx, "-d", "sql:"+dir, "-L", "-n", e.nickname, "-a")
			if err != nil {
				notes = append(notes, fmt.Sprintf("cannot read %q in %s: %v", e.nickname, dir, err))
				continue
			}
			for _, c := range PEMCertificates(data) {
				if !c.IsCA || !match(c) {
					continue
				}
				i := slices.IndexFunc(found, func(f TrustedCopy) bool { return bytes.Equal(f.Cert.Raw, c.Raw) })
				if i < 0 {
					found = append(found, TrustedCopy{Kind: StoreNSS, Store: dir, Trust: e.trust, Cert: c})
					i = len(found) - 1
				}
				if !slices.Contains(found[i].Nicknames, e.nickname) {
					found[i].Nicknames = append(found[i].Nicknames, e.nickname)
				}
			}
		}
		out = append(out, found...)
	}
	return out, notes
}

// PEMCertificates parses every certificate block in data, passing over what is not
// one.
func PEMCertificates(data []byte) []*x509.Certificate {
	var out []*x509.Certificate
	for rest := data; len(rest) > 0; {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if c, err := x509.ParseCertificate(block.Bytes); err == nil {
			out = append(out, c)
		}
	}
	return out
}

type nssEntry struct{ nickname, trust string }

// nssList reads certutil -L's listing: a heading, then a nickname and its
// trust flags, such as C,, or CT,C,C, a line.
func nssList(data []byte) []nssEntry {
	var out []nssEntry
	seen := map[string]bool{}
	body := false
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if !body {
			body = strings.Contains(line, "SSL,S/MIME,JAR/XPI")
			continue
		}
		if line == "" {
			continue
		}
		i := strings.LastIndexAny(line, " \t")
		if i < 0 {
			continue
		}
		trust := line[i+1:]
		if strings.Count(trust, ",") != 2 {
			continue
		}
		nick := strings.TrimSpace(line[:i])
		if nick == "" || seen[nick] {
			continue
		}
		seen[nick] = true
		out = append(out, nssEntry{nick, trust})
	}
	return out
}

// RootOf reports whether c is a root of the cluster whose names are under
// one of domains: a CA certificate whose name constraints permit one of
// them, as every root the platform mints for the cluster does, whatever its
// key.
func RootOf(domains []string) func(*x509.Certificate) bool {
	return func(c *x509.Certificate) bool {
		if !c.IsCA {
			return false
		}
		for _, d := range c.PermittedDNSDomains {
			if slices.Contains(domains, d) {
				return true
			}
		}
		return false
	}
}

// OldRoots is the copies of a cluster's roots in this machine's stores that
// are not current, by fingerprint, in the order found.
func OldRoots(copies []TrustedCopy, current string) []string {
	var out []string
	for _, c := range copies {
		if fp := c.Fingerprint(); fp != current && !slices.Contains(out, fp) {
			out = append(out, fp)
		}
	}
	return out
}

// Printable drops control characters from s, such as a newline in a
// certificate's name, which would end a printed comment and start a command.
func Printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// oldCopies is the copies whose fingerprint is one of fps.
func oldCopies(copies []TrustedCopy, fps []string) []TrustedCopy {
	var out []TrustedCopy
	for _, c := range copies {
		if slices.Contains(fps, c.Fingerprint()) {
			out = append(out, c)
		}
	}
	return out
}

// Places names where each copy is, once each, for a sentence.
func Places(copies []TrustedCopy) string {
	var out []string
	for _, c := range copies {
		if !slices.Contains(out, c.Store) {
			out = append(out, c.Store)
		}
	}
	return strings.Join(out, ", ")
}

// UntrustCommand is the command that prints how to remove the roots of
// cluster with these fingerprints from this machine.
func UntrustCommand(cluster string, fps []string) string {
	return "talosvm untrust -cluster " + cluster + " -sha256 " + strings.Join(fps, ",")
}

// WriteHostUntrust prints the commands that remove the roots with the
// fingerprints fps from this machine's trust stores, where copies, as Find
// read them, say each is. It runs none of them. An NSS store keeps every
// certificate of one subject under one nickname, and certutil -D removes one
// certificate of a nickname a run, whichever it finds first, so where a
// nickname also holds a certificate that stays, the commands remove every
// certificate of the nickname and add back the ones that stay, with their
// trust. A root found in none of the stores is said to be, and needs no
// command.
func WriteHostUntrust(w io.Writer, fps []string, copies []TrustedCopy, notes []string) error {
	var b strings.Builder
	p := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	remove := func(fp string) bool { return slices.Contains(fps, fp) }
	var found []TrustedCopy
	for _, c := range copies {
		if remove(c.Fingerprint()) {
			found = append(found, c)
		}
	}
	for _, fp := range fps {
		var where []TrustedCopy
		for _, c := range found {
			if c.Fingerprint() == fp {
				where = append(where, c)
			}
		}
		if len(where) == 0 {
			p("The root with sha256 %s is in none of the trust stores read here.", fp)
			continue
		}
		p("The root with sha256 %s (%s) is trusted in %s.", fp, Printable(where[0].Cert.Subject.CommonName), Printable(Places(where)))
	}
	for _, n := range notes {
		p("Note: %s.", n)
	}
	if len(found) == 0 {
		_, err := io.WriteString(w, b.String())
		return err
	}
	p("")
	p("Nothing on this machine was changed. To stop trusting it, run:")

	// The system store: an anchor file holding the root goes, and the
	// bundle is built again. A bundle holding it from an anchor not found
	// is named.
	anchors := map[string]bool{}
	for _, c := range found {
		if c.Kind == StoreAnchor && !anchors[c.Store] {
			anchors[c.Store] = true
			p("")
			if strings.HasPrefix(c.Store, fedoraAnchorDir+"/") {
				p("# The system store, Fedora's.")
				p("sudo rm -f %s && sudo update-ca-trust", ShellQuote(c.Store))
			} else {
				p("# The system store, Debian's or Ubuntu's.")
				p("sudo rm -f %s && sudo update-ca-certificates --fresh", ShellQuote(c.Store))
			}
		}
	}
	for _, c := range found {
		if c.Kind != StoreBundle {
			continue
		}
		dir := debianAnchorDir
		if c.Store == fedoraBundle {
			dir = fedoraAnchorDir
		}
		fromAnchor := false
		for a := range anchors {
			fromAnchor = fromAnchor || strings.HasPrefix(a, dir+"/")
		}
		if !fromAnchor {
			p("")
			p("# %s holds it, from a file of another name under %s:", c.Store, dir)
			p("# find that file, remove it, and run sudo update-ca-certificates --fresh,")
			p("# or sudo update-ca-trust on Fedora.")
		}
	}

	// The NSS stores, as yourself. certutil -D removes one certificate of a
	// nickname a run, so each nickname a root may be under is emptied, and
	// whatever else of the same subject that took with it is added back.
	var nssStores []string
	for _, c := range found {
		if c.Kind == StoreNSS && !slices.Contains(nssStores, c.Store) {
			nssStores = append(nssStores, c.Store)
		}
	}
	if len(nssStores) > 0 {
		p("")
		p("# The NSS stores Chromium, Chrome and Firefox read, as yourself, not with")
		p("# sudo; restart the browser after.")
	}
	for _, store := range nssStores {
		db := ShellQuote("sql:" + store)
		var nicks []string
		for _, c := range found {
			if c.Kind == StoreNSS && c.Store == store {
				for _, n := range c.Nicknames {
					if !slices.Contains(nicks, n) {
						nicks = append(nicks, n)
					}
				}
			}
		}
		for _, n := range nicks {
			p("while certutil -d %s -D -n %s 2>/dev/null; do :; done", db, ShellQuote(n))
		}
		for _, c := range copies {
			if c.Kind != StoreNSS || c.Store != store || remove(c.Fingerprint()) || !slices.ContainsFunc(c.Nicknames, func(n string) bool { return slices.Contains(nicks, n) }) {
				continue
			}
			p("# Adds back %s, sha256 %s, which shares its subject.", Printable(c.Cert.Subject.CommonName), c.Fingerprint())
			p("certutil -d %s -A -t %s -n %s -a <<'EOF'", db, ShellQuote(c.Trust), ShellQuote(c.Nicknames[0]))
			b.Write(bytes.TrimSpace(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Cert.Raw})))
			p("")
			p("EOF")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
