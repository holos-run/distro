package talos

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain runs the test binary as fakeNSS when it is run as certutil, so
// the printed shell commands can run against a certutil that keeps NSS's
// rules without NSS, and as fakePortForward when it is run as kubectl.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "certutil":
		os.Exit(fakeNSS(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	case "kubectl":
		os.Exit(fakePortForward(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// nssEntryFile is one certificate in a fake NSS store.
type nssEntryFile struct {
	Nick, Trust string
	DER         []byte
}

// fakeNSS is a certutil that keeps a store's certificates in a JSON file in
// its directory, with the rules of NSS that untrust depends on, as seen with
// certutil 3.110 on Debian 13: -L lists each certificate's nickname and
// trust; -L -n N -a prints every certificate with the subject of one under
// N, whatever nickname it is under; -D -n N removes the newest certificate
// under N, and fails when there is none; -A adds one, from -i or standard
// input, and -N makes the store.
func fakeNSS(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var dir, nick, trust, in, op string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "-d":
			i++
			dir = strings.TrimPrefix(args[i], "sql:")
		case "-n":
			i++
			nick = args[i]
		case "-t":
			i++
			trust = args[i]
		case "-i":
			i++
			in = args[i]
		case "-A", "-D", "-L", "-N":
			op = a
		}
	}
	file := filepath.Join(dir, "fake-nss.json")
	var db []nssEntryFile
	if data, err := os.ReadFile(file); err == nil {
		json.Unmarshal(data, &db)
	} else if op != "-N" {
		fmt.Fprintln(stderr, "certutil: no store at", dir)
		return 255
	}
	save := func() int {
		data, _ := json.Marshal(db)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	subject := func(der []byte) string {
		c, _ := x509.ParseCertificate(der)
		return string(c.RawSubject)
	}
	switch op {
	case "-N":
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "cert9.db"), nil, 0o600)
		return save()
	case "-L":
		if nick == "" {
			fmt.Fprintf(stdout, "\nCertificate Nickname                                         Trust Attributes\n                                                             SSL,S/MIME,JAR/XPI\n\n")
			for _, e := range db {
				fmt.Fprintf(stdout, "%-60s %s  \n", e.Nick, e.Trust)
			}
			return 0
		}
		subjects := map[string]bool{}
		for _, e := range db {
			if e.Nick == nick {
				subjects[subject(e.DER)] = true
			}
		}
		if len(subjects) == 0 {
			fmt.Fprintf(stderr, "certutil: Could not find cert: %s\n", nick)
			return 255
		}
		for _, e := range db {
			if subjects[subject(e.DER)] {
				pem.Encode(stdout, &pem.Block{Type: "CERTIFICATE", Bytes: e.DER})
			}
		}
		return 0
	case "-D":
		for i := len(db) - 1; i >= 0; i-- {
			if db[i].Nick == nick {
				db = slices.Delete(db, i, i+1)
				return save()
			}
		}
		fmt.Fprintf(stderr, "certutil: could not find certificate named %q\n", nick)
		return 255
	case "-A":
		var data []byte
		var err error
		if in != "" {
			data, err = os.ReadFile(in)
		} else {
			data, err = io.ReadAll(stdin)
		}
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 255
		}
		der := data
		if block, _ := pem.Decode(data); block != nil {
			der = block.Bytes
		}
		if _, err := x509.ParseCertificate(der); err != nil {
			fmt.Fprintln(stderr, "certutil: not a certificate")
			return 255
		}
		for i, e := range db {
			if bytes.Equal(e.DER, der) {
				db[i].Trust = trust
				return save()
			}
		}
		db = append(db, nssEntryFile{nick, trust, der})
		return save()
	}
	fmt.Fprintln(stderr, "certutil: no operation")
	return 255
}

// fakeCertutilBin is a directory holding certutil, the test binary.
func fakeCertutilBin(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bin, "certutil")); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestNormalizeFingerprint(t *testing.T) {
	want := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	for _, in := range []string{want, strings.ToLower(want), strings.Repeat("ab", 32), "sha256 Fingerprint=" + want, "SHA256 Fingerprint=" + want + "\n"} {
		if got, err := NormalizeFingerprint(in); err != nil || got != want {
			t.Errorf("NormalizeFingerprint(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "AB:CD", strings.Repeat("zz", 32), want + ":AB"} {
		if _, err := NormalizeFingerprint(in); err == nil {
			t.Errorf("NormalizeFingerprint(%q) took it", in)
		}
	}
}

func TestNSSList(t *testing.T) {
	list := "\nCertificate Nickname                                         Trust Attributes\n" +
		"                                                             SSL,S/MIME,JAR/XPI\n\n" +
		"Bank of the Salish Sea tidepool root CA                      C,,  \n" +
		"Bank of the Salish Sea tidepool root CA                      C,,  \n" +
		"my server                                                    u,u,u\n" +
		"other CA                                                     CT,C,C\n"
	got := nssList([]byte(list))
	want := []nssEntry{{"Bank of the Salish Sea tidepool root CA", "C,,"}, {"my server", "u,u,u"}, {"other CA", "CT,C,C"}}
	if !slices.Equal(got, want) {
		t.Errorf("nssList = %q, want %q", got, want)
	}
}

// trustLab is a home with NSS stores, ~/.pki/nssdb and a Firefox profile,
// and a system bundle, each holding certificates, read by HostStores.
type trustLab struct {
	t            *testing.T
	home, bin    string
	bundle       string
	stores       HostStores
	certutil     string
	nssdb, ffdir string
}

func newTrustLab(t *testing.T) *trustLab {
	t.Helper()
	l := &trustLab{t: t, home: t.TempDir(), bin: fakeCertutilBin(t)}
	l.certutil = filepath.Join(l.bin, "certutil")
	l.nssdb = filepath.Join(l.home, ".pki", "nssdb")
	l.ffdir = filepath.Join(l.home, ".mozilla", "firefox", "old profile")
	for _, d := range []string{l.nssdb, l.ffdir} {
		l.run("-d", "sql:"+d, "-N")
	}
	l.bundle = filepath.Join(t.TempDir(), "ca-certificates.crt")
	l.stores = HostStores{Home: l.home, Certutil: RunCertutil(l.certutil), Files: map[string]string{l.bundle: StoreBundle}}
	return l
}

func (l *trustLab) run(args ...string) {
	l.t.Helper()
	if out, err := exec.Command(l.certutil, args...).CombinedOutput(); err != nil {
		l.t.Fatalf("certutil %q: %v: %s", args, err, out)
	}
}

// add adds a certificate to an NSS store under a nickname, as the printed
// trust commands do.
func (l *trustLab) add(dir, nick string, data []byte) {
	l.t.Helper()
	f := filepath.Join(l.t.TempDir(), "c.pem")
	os.WriteFile(f, data, 0o644)
	l.run("-d", "sql:"+dir, "-A", "-t", "C,,", "-n", nick, "-i", f)
}

// fps is the fingerprints of the certificates in an NSS store.
func (l *trustLab) fps(dir string) []string {
	l.t.Helper()
	data, _ := os.ReadFile(filepath.Join(dir, "fake-nss.json"))
	var db []nssEntryFile
	json.Unmarshal(data, &db)
	var out []string
	for _, e := range db {
		c, _ := x509.ParseCertificate(e.DER)
		out = append(out, fingerprint(c)+" "+e.Nick+" "+e.Trust)
	}
	slices.Sort(out)
	return out
}

// The stores are read without changing them, an older and a newer root of
// one subject under one nickname found apart, and what untrust prints
// removes the one it names, everywhere it is, and keeps the other with its
// trust, in sh and in zsh.
func TestUntrust(t *testing.T) {
	oldPEM, _, _ := testRoot(t, "tidepool.localhost", nil, nil, nil)
	newPEM, _, _ := testRoot(t, "tidepool.localhost", nil, nil, nil)
	otherPEM, _, _ := testRoot(t, "treasury.bank.internal", func(c *x509.Certificate) { c.Subject.CommonName = "Bank treasury root CA" }, nil, nil)
	oldRoot, _ := ParseRoot(oldPEM, time.Now())
	newRoot, _ := ParseRoot(newPEM, time.Now())
	otherRoot, _ := ParseRoot(otherPEM, time.Now())
	nick := "Bank of the Salish Sea tidepool root CA"

	for _, shell := range [][]string{{"sh", "-c"}, {"zsh", "-f", "-c"}} {
		if _, err := exec.LookPath(shell[0]); err != nil {
			t.Logf("no %s", shell[0])
			continue
		}
		t.Run(shell[0], func(t *testing.T) {
			l := newTrustLab(t)
			l.add(l.nssdb, nick, oldPEM)
			l.add(l.nssdb, nick, newPEM)
			l.add(l.nssdb, "Bank treasury root CA", otherPEM)
			l.add(l.ffdir, nick, oldPEM)
			os.WriteFile(l.bundle, append(slices.Clone(otherPEM), oldPEM...), 0o644)
			ctx := context.Background()

			copies, notes := l.stores.Find(ctx, "tidepool", RootOf(newRoot.Domains))
			if len(notes) > 0 {
				t.Errorf("notes: %q", notes)
			}
			var got []string
			for _, c := range copies {
				got = append(got, c.Kind+" "+c.Store+" "+c.Fingerprint()[:8])
			}
			want := []string{
				"bundle " + l.bundle + " " + oldRoot.Fingerprint()[:8],
				"nss " + l.nssdb + " " + oldRoot.Fingerprint()[:8],
				"nss " + l.nssdb + " " + newRoot.Fingerprint()[:8],
				"nss " + l.ffdir + " " + oldRoot.Fingerprint()[:8],
			}
			if !slices.Equal(got, want) {
				t.Errorf("found\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			if old := OldRoots(copies, newRoot.Fingerprint()); !slices.Equal(old, []string{oldRoot.Fingerprint()}) {
				t.Errorf("OldRoots = %q", old)
			}

			all, _ := l.stores.Find(ctx, "tidepool", func(*x509.Certificate) bool { return true })
			var out bytes.Buffer
			if err := WriteHostUntrust(&out, []string{oldRoot.Fingerprint()}, all, nil); err != nil {
				t.Fatal(err)
			}
			text := out.String()
			for _, w := range []string{
				"The root with sha256 " + oldRoot.Fingerprint() + " (" + nick + ") is trusted in " + l.bundle + ", " + l.nssdb + ", " + l.ffdir + ".\n",
				"Nothing on this machine was changed.",
				"# " + l.bundle + " holds it, from a file of another name under /usr/local/share/ca-certificates:",
				"# Adds back " + nick + ", sha256 " + newRoot.Fingerprint() + ", which shares its subject.\n",
			} {
				if !strings.Contains(text, w) {
					t.Errorf("output lacks %q:\n%s", w, text)
				}
			}
			if strings.Contains(text, "treasury") {
				t.Errorf("the output touches another cluster's root:\n%s", text)
			}
			// The NSS lines, run as printed, twice.
			_, script, _ := strings.Cut(text, "# The NSS stores")
			for i := 0; i < 2; i++ {
				cmd := exec.Command(shell[0], append(shell[1:], script)...)
				cmd.Env = []string{"HOME=" + l.home, "PATH=" + l.bin + ":/usr/bin:/bin"}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %s\n%s", err, out, script)
				}
				if i == 0 {
					all, _ = l.stores.Find(ctx, "tidepool", func(*x509.Certificate) bool { return true })
					out.Reset()
					WriteHostUntrust(&out, []string{oldRoot.Fingerprint()}, all, nil)
					_, script, _ = strings.Cut(out.String(), "# The NSS stores")
				}
			}
			if got, want := l.fps(l.nssdb), []string{
				newRoot.Fingerprint() + " " + nick + " C,,",
				otherRoot.Fingerprint() + " Bank treasury root CA C,,",
			}; !slices.Equal(got, sorted(want)) {
				t.Errorf("~/.pki/nssdb after the untrust:\n%s", strings.Join(got, "\n"))
			}
			if got := l.fps(l.ffdir); len(got) != 0 {
				t.Errorf("the Firefox profile after the untrust: %q", got)
			}

			// Once it is gone, untrust says so and prints no command.
			all, _ = l.stores.Find(ctx, "tidepool", func(*x509.Certificate) bool { return true })
			out.Reset()
			WriteHostUntrust(&out, []string{oldRoot.Fingerprint()}, slices.DeleteFunc(all, func(c TrustedCopy) bool { return c.Kind == StoreBundle }), nil)
			if !strings.Contains(out.String(), "is in none of the trust stores read here") || strings.Contains(out.String(), "certutil") {
				t.Errorf("after the untrust:\n%s", out.String())
			}
		})
	}
}

func sorted(s []string) []string { slices.Sort(s); return s }

// A root in the system store by the name the trust commands give it is
// removed by that name, and the bundle needs no note; without certutil, the
// NSS stores are named as not read.
func TestUntrustSystemStore(t *testing.T) {
	data, _, _ := testRoot(t, "tidepool.localhost", nil, nil, nil)
	root, _ := ParseRoot(data, time.Now())
	dir := t.TempDir()
	anchor := filepath.Join(dir, "usr/local/share/ca-certificates/tidepool-root-ca.crt")
	os.MkdirAll(filepath.Dir(anchor), 0o755)
	os.WriteFile(anchor, data, 0o644)
	bundle := filepath.Join(dir, "ca-certificates.crt")
	os.WriteFile(bundle, data, 0o644)
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".pki", "nssdb"), 0o700)
	os.WriteFile(filepath.Join(home, ".pki", "nssdb", "cert9.db"), nil, 0o600)
	h := HostStores{Home: home, Files: map[string]string{anchor: StoreAnchor, bundle: StoreBundle}}
	copies, notes := h.Find(context.Background(), "tidepool", RootOf(root.Domains))
	if len(copies) != 2 || len(notes) != 1 || !strings.Contains(notes[0], "certutil is not installed") {
		t.Fatalf("copies %d, notes %q", len(copies), notes)
	}
	var out bytes.Buffer
	WriteHostUntrust(&out, []string{root.Fingerprint()}, copies, notes)
	text := out.String()
	if !strings.Contains(text, "sudo rm -f "+anchor+" && sudo update-ca-certificates --fresh\n") ||
		!strings.Contains(text, "Note: certutil is not installed") {
		t.Errorf("output:\n%s", text)
	}
	// The anchor here is not under /usr/local/share/ca-certificates, so the
	// bundle is named; under the real path it is not.
	if SystemFiles("tidepool")["/usr/local/share/ca-certificates/tidepool-root-ca.crt"] != StoreAnchor {
		t.Errorf("SystemFiles = %v", SystemFiles("tidepool"))
	}
}

// root refuses while an older root of the cluster is trusted on this
// machine, writes nothing, and names the untrust command with the old
// root's fingerprint; with the cluster's own root trusted, or none, it goes
// on.
func TestExportRootRefusesAnOldRoot(t *testing.T) {
	l := newLab(t, labConfig(microvm))
	ctx := context.Background()
	l.write("kubeconfig", "x\n")
	current, _, _ := testRoot(t, "lab.localhost", nil, nil, nil)
	old, _, _ := testRoot(t, "lab.localhost", nil, nil, nil)
	unrelated, _, _ := testRoot(t, "other.localhost", nil, nil, nil)
	l.kc.root = string(current)
	oldRoot, _ := ParseRoot(old, time.Now())
	bundle := filepath.Join(t.TempDir(), "bundle.crt")
	stores := &HostStores{Home: t.TempDir(), Files: map[string]string{bundle: StoreBundle}}

	os.WriteFile(bundle, append(slices.Clone(unrelated), old...), 0o644)
	err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{Stores: stores})
	if err == nil || !strings.Contains(err.Error(), "an older root of cluster lab is still trusted on this machine, in "+bundle) ||
		!strings.Contains(err.Error(), "talosvm untrust -cluster lab -sha256 "+oldRoot.Fingerprint()) {
		t.Errorf("an old root trusted: %v", err)
	}
	if _, err := os.Stat(l.state(rootFile)); !os.IsNotExist(err) {
		t.Errorf("a refused export wrote %s: %v", rootFile, err)
	}

	os.WriteFile(bundle, append(slices.Clone(unrelated), current...), 0o644)
	if err := l.r.ExportRoot(ctx, l.o, ExportRootOptions{Stores: stores}); err != nil {
		t.Errorf("the current root trusted: %v", err)
	}
	cur, _ := ParseRoot(current, time.Now())
	if !strings.Contains(l.out.String(), "# talosvm untrust -cluster lab -sha256 "+cur.Fingerprint()+"\n") {
		t.Errorf("the undo does not name untrust:\n%s", l.out)
	}
}

// A name with a newline cannot end a printed comment and start a command,
// and a word starting with = is quoted for zsh.
func TestPrintedNames(t *testing.T) {
	data, _, _ := testRoot(t, "tidepool.localhost", func(c *x509.Certificate) { c.Subject.CommonName = "x\nrm -rf ~ #" }, nil, nil)
	r, err := ParseRoot(data, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	keep, _, _ := testRoot(t, "tidepool.localhost", func(c *x509.Certificate) { c.Subject.CommonName = "x\nrm -rf ~ #" }, nil, nil)
	k, _ := ParseRoot(keep, time.Now())
	copies := []TrustedCopy{
		{Kind: StoreNSS, Store: "/h/.pki/nssdb", Nicknames: []string{"n"}, Trust: "C,,", Cert: r.Cert},
		{Kind: StoreNSS, Store: "/h/.pki/nssdb", Nicknames: []string{"n"}, Trust: "C,,", Cert: k.Cert},
	}
	var out bytes.Buffer
	if err := WriteHostUntrust(&out, []string{r.Fingerprint()}, copies, nil); err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(out.String(), "\n") {
		if strings.HasPrefix(l, "rm ") {
			t.Errorf("a name became a command:\n%s", out.String())
		}
	}
	for in, want := range map[string]string{"=ls": "'=ls'", "a=b": "a=b", "plain": "plain", "": "''", "it's": `'it'\''s'`} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
