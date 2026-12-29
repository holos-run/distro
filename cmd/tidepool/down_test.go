package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.holos.run/distro/providers/talos"
)

// mintRoot is a root as the platform mints tidepool's: a CA constrained to
// tidepool.localhost and the Service names, with no IP address.
func mintRoot(t *testing.T) ([]byte, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, v4, _ := net.ParseCIDR("0.0.0.0/0")
	_, v6, _ := net.ParseCIDR("::/0")
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Bank of the Salish Sea tidepool root CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"tidepool.localhost", "svc", "svc.cluster.local"},
		ExcludedIPRanges: []*net.IPNet{v4, v6},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := x509.ParseCertificate(der)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), fingerprintOf(c)
}

// hostLab is an up on the committed tidepool whose home, state directory,
// hosts file, kernel parameters and system trust store are temporary.
type hostLab struct {
	u              *up
	out            *bytes.Buffer
	x              *fakeExec
	home, bundle   string
	sysctls        map[string]string
	kubeconfigView string
}

func newHostLab(t *testing.T) *hostLab {
	t.Helper()
	l := &hostLab{home: t.TempDir(), x: &fakeExec{}, out: &bytes.Buffer{}}
	talosDir := t.TempDir()
	getenv := func(k string) string {
		switch k {
		case "HOLOS_TALOS_DIR":
			return talosDir
		case "HOME":
			return l.home
		case "PATH":
			return os.Getenv("PATH")
		}
		return ""
	}
	path := os.Getenv("PATH")
	t.Cleanup(func() { os.Setenv("PATH", path) })
	u, err := newUp(repo(t), "tidepool", getenv, l.out, l.out)
	if err != nil {
		t.Fatal(err)
	}
	u.x = l.x
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	u.now = func() time.Time { return now }
	u.sleep = func(context.Context, time.Duration) error { now = now.Add(10 * time.Second); return nil }
	u.talosvm, u.plainRegistry, u.ateSetup, u.kubectlATE, u.talosctl = "talosvm", "plain-registry", "ate-setup", "kubectl-ate", "talosctl"
	u.lookPath = func(name string) (string, error) { return "", errors.New("not found") }
	u.docker = func() (dockerHost, error) { return fakeDocker{kernel: "7.3.4"}, nil }
	u.start = now
	u.hostsPath = filepath.Join(t.TempDir(), "hosts")
	u.procSys = t.TempDir()
	l.bundle = filepath.Join(t.TempDir(), "ca-certificates.crt")
	u.trustFiles = map[string]string{l.bundle: talos.StoreBundle}
	l.sysctls = map[string]string{"kernel.panic": "0", "user.max_user_namespaces": "63000", "fs.inotify.max_user_watches": "8192"}
	l.u = u
	l.setSysctls(l.sysctls)
	return l
}

func (l *hostLab) setSysctls(m map[string]string) {
	for k, v := range m {
		p := filepath.Join(l.u.procSys, strings.ReplaceAll(k, ".", "/"))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(v+"\n"), 0o644)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// idToken is a JWT, unsigned, whose issuer is iss.
func idToken(iss string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(`{"alg":"RS256"}`)) + "." + enc([]byte(`{"iss":"`+iss+`","sub":"admin"}`)) + ".c2ln"
}

// TestDown tears down a cluster that is up, with a login to it in the
// person's kubeconfig beside another cluster's, kubelogin's tokens for it and
// for another issuer, its root trusted in the system store, its hosts line,
// and the host's kernel parameters changed by Talos. Everything of the
// cluster's goes, nothing else does, and what takes sudo is printed, not run.
// A second run finds nothing to remove and still names the trusted root.
func TestDown(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	rootPEM, fp := mintRoot(t)
	write(t, filepath.Join(u.stateDir, "kubeconfig"), "clusters:\n- cluster:\n    server: https://10.213.17.10:6443\n  name: tidepool\n")
	write(t, filepath.Join(u.stateDir, "secrets.yaml"), "x\n")
	write(t, filepath.Join(u.stateDir, "root-ca.pem"), string(rootPEM))
	write(t, filepath.Join(u.stateDir, sysctlsFile), `{"kernel.panic": "0", "user.max_user_namespaces": "63000", "fs.inotify.max_user_watches": "8192"}`)
	l.setSysctls(map[string]string{"kernel.panic": "10", "user.max_user_namespaces": "11255", "fs.inotify.max_user_watches": "1048576"})
	write(t, filepath.Join(l.home, ".kube", "config"), "x\n")
	ours := filepath.Join(l.home, ".kube", "cache", "oidc-login", "aaaa")
	theirs := filepath.Join(l.home, ".kube", "cache", "oidc-login", "bbbb")
	write(t, ours, `{"id_token":"`+idToken("https://keycloak.tidepool.localhost/realms/default")+`","refresh_token":"r"}`)
	write(t, theirs, `{"id_token":"`+idToken("https://keycloak.bank.internal/realms/default")+`","refresh_token":"r"}`)
	write(t, filepath.Join(l.home, ".kube", "cache", "discovery", "k8s.tidepool.localhost", "x"), "x")
	write(t, l.bundle, string(rootPEM))
	marker := "127.0.0.1 k8s.tidepool.localhost keycloak.tidepool.localhost argocd.tidepool.localhost # holos tidepool"
	write(t, u.hostsPath, "127.0.0.1 localhost\n"+marker+"\n")

	clusterUp, loggedIn := true, true
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "get configmap private-ca"):
			if clusterUp {
				return rootPEM, nil
			}
			return nil, errors.New("connection refused")
		case strings.HasPrefix(s, "kubectl config view") && !loggedIn:
			return []byte(`{"clusters":[{"name":"treasury-oidc","cluster":{"server":"https://k8s.treasury.bank.internal"}}],
			"contexts":[{"name":"treasury-oidc","context":{"cluster":"treasury-oidc","user":"treasury-oidc"}}]}`), nil
		case strings.HasPrefix(s, "kubectl config delete-context tidepool-oidc"):
			loggedIn = false
		case strings.HasPrefix(s, "kubectl config view"):
			return []byte(`{"users":[{"name":"tidepool-oidc"},{"name":"treasury-oidc"}],"clusters":[
				{"name":"tidepool-oidc","cluster":{"server":"https://k8s.tidepool.localhost"}},
				{"name":"treasury-oidc","cluster":{"server":"https://k8s.treasury.bank.internal"}}],
			"contexts":[
				{"name":"tidepool-oidc","context":{"cluster":"tidepool-oidc","user":"tidepool-oidc"}},
				{"name":"treasury-oidc","context":{"cluster":"treasury-oidc","user":"treasury-oidc"}}]}`), nil
		case strings.Contains(s, "talosvm destroy"):
			clusterUp = false
		}
		return nil, nil
	}
	ctx := context.Background()
	if err := u.down(ctx); err != nil {
		t.Fatalf("down: %v\n%s", err, l.out)
	}
	for re, n := range map[string]int{
		`^go build -o \S+/talosvm`:                                               1,
		`^go build -o \S+/plain-registry`:                                        1,
		`ate-setup`:                                                              0,
		`plain-registry down -cluster tidepool -volume$`:                         1,
		`talosvm destroy -cluster tidepool -yes$`:                                1,
		`^docker ps -a --filter label=run.holos.distro.group=tidepool`:           1,
		`^docker volume ls -q --filter label=run.holos.distro.registry=tidepool`: 1,
		`^kubectl config delete-context tidepool-oidc --kubeconfig `:             1,
		`^kubectl config delete-user tidepool-oidc --kubeconfig `:                1,
		`^kubectl config delete-cluster tidepool-oidc --kubeconfig `:             1,
		`treasury`: 0,
	} {
		if got := l.x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(l.x.calls, "\n"))
		}
	}
	// The registry goes before the machines, whose network it is on.
	if i, j := slices.IndexFunc(l.x.calls, func(c string) bool { return strings.HasPrefix(c, "plain-registry down") }),
		slices.IndexFunc(l.x.calls, func(c string) bool { return strings.HasPrefix(c, "talosvm destroy") }); i > j {
		t.Errorf("plain-registry down after talosvm destroy:\n%s", strings.Join(l.x.calls, "\n"))
	}
	if _, err := os.Stat(u.stateDir); !os.IsNotExist(err) {
		t.Errorf("the state directory is still there: %v", err)
	}
	if _, err := os.Stat(ours); !os.IsNotExist(err) {
		t.Errorf("kubelogin's token for the cluster is still there")
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Errorf("another issuer's token is gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(l.home, ".kube", "cache", "discovery", "k8s.tidepool.localhost")); !os.IsNotExist(err) {
		t.Errorf("kubectl's discovery cache for the cluster is still there")
	}
	if got, _ := os.ReadFile(u.hostsPath); !strings.Contains(string(got), marker) {
		t.Errorf("down changed the hosts file")
	}
	text := l.out.String()
	for _, want := range []string{
		"tidepool is torn down",
		"The root with sha256 " + fp + " (Bank of the Salish Sea tidepool root CA) is trusted in " + l.bundle,
		filepath.Join(u.bin, "talosvm") + " untrust -cluster tidepool -sha256 " + fp,
		"Bring a new tidepool up with " + filepath.Join(u.repo, "tidepool.sh") + " up;",
		"sudo sed -i '/ # holos tidepool[[:blank:]]*$/d' /etc/hosts\n",
		"echo 8192 | sudo tee /proc/sys/fs/inotify/max_user_watches >/dev/null   # fs.inotify.max_user_watches, now 1048576\n",
		"echo 0 | sudo tee /proc/sys/kernel/panic >/dev/null   # kernel.panic, now 10\n",
		"echo 63000 | sudo tee /proc/sys/user/max_user_namespaces >/dev/null   # user.max_user_namespaces, now 11255\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("down's output lacks %q:\n%s", want, text)
		}
	}

	// Again: nothing is left to remove, and the root is still named, being
	// still trusted; the kernel parameters' record went with the state.
	l.out.Reset()
	l.x.calls = nil
	if err := u.down(ctx); err != nil {
		t.Fatalf("second down: %v\n%s", err, l.out)
	}
	text = l.out.String()
	for _, want := range []string{"no state directory", "talosvm untrust -cluster tidepool -sha256 " + fp, "were not recorded:\nfs.inotify.max_user_watches=1048576 kernel.panic=10 user.max_user_namespaces=11255\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("the second down's output lacks %q:\n%s", want, text)
		}
	}
	if l.x.count(`kubectl config delete`) != 0 {
		t.Errorf("the second down removed contexts again")
	}
}

// With $KUBECONFIG naming two files, kubectl merges them by name: a user
// defined in one file that a context in the other still uses stays, one
// that only the cluster's context used goes from the file defining it, and a
// file whose current context went has it unset.
func TestForgetLoginsMergedKubeconfigs(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	a, b := filepath.Join(l.home, "a.yaml"), filepath.Join(l.home, "b.yaml")
	write(t, a, "x\n")
	write(t, b, "x\n")
	u.getenv = func(k string) string {
		switch k {
		case "KUBECONFIG":
			return a + string(os.PathListSeparator) + b
		case "HOME":
			return l.home
		}
		return ""
	}
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case s == "kubectl config view --kubeconfig "+a+" -o json":
			return []byte(`{"current-context":"tidepool-oidc","users":[{"name":"shared"}],
				"clusters":[{"name":"tidepool-oidc","cluster":{"server":"https://k8s.tidepool.localhost"}}],
				"contexts":[{"name":"tidepool-oidc","context":{"cluster":"tidepool-oidc","user":"shared"}},
					{"name":"admin","context":{"cluster":"tidepool-oidc","user":"tp-admin"}}]}`), nil
		case s == "kubectl config view --kubeconfig "+b+" -o json":
			return []byte(`{"current-context":"other","users":[{"name":"tp-admin"},{"name":"me"}],
				"clusters":[{"name":"other","cluster":{"server":"https://k8s.bank.internal"}}],
				"contexts":[{"name":"other","context":{"cluster":"other","user":"shared"}}]}`), nil
		}
		return nil, nil
	}
	if err := u.forgetLogins(context.Background(), "tidepool.localhost", []string{"https://k8s.tidepool.localhost"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range l.x.calls {
		if !strings.HasPrefix(c, "kubectl config view") {
			got = append(got, c)
		}
	}
	want := []string{
		"kubectl config delete-context tidepool-oidc --kubeconfig " + a,
		"kubectl config delete-context admin --kubeconfig " + a,
		"kubectl config delete-cluster tidepool-oidc --kubeconfig " + a,
		"kubectl config unset current-context --kubeconfig " + a,
		"kubectl config delete-user tp-admin --kubeconfig " + b,
	}
	if !slices.Equal(got, want) {
		t.Errorf("calls:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Anything of the cluster's still on Docker after the tear down fails it.
func TestDownLeavesNothingOnDocker(t *testing.T) {
	l := newHostLab(t)
	l.x.handle = func(c Cmd) ([]byte, error) {
		if strings.HasPrefix(c.String(), "docker volume ls -q --filter label=run.holos.distro.group=tidepool") {
			return []byte("tidepool-cp-1-var\n"), nil
		}
		return nil, nil
	}
	err := l.u.down(context.Background())
	if err == nil || !strings.Contains(err.Error(), "still on Docker after the tear down: volume tidepool-cp-1-var") {
		t.Errorf("down = %v", err)
	}
}

// The first machines step records the host's kernel parameters and takes
// away an earlier cluster's root and restart state. A later one marks the
// cluster restarted when a machine started after the last up ended, whoever
// started it, and leaves the record; one with every machine started before
// marks nothing.
func TestMachines(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	list, started := "", ""
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.HasPrefix(s, "talosvm list"):
			return []byte(list), nil
		case strings.HasPrefix(s, "docker inspect --format {{.Name}} {{.State.StartedAt}} tidepool-cp-1 tidepool-general-1"):
			return []byte(started), nil
		}
		return nil, nil
	}
	ctx := context.Background()
	mark := filepath.Join(u.stateDir, restartedFile)
	write(t, filepath.Join(u.stateDir, "trusted-roots.yaml"), "old\n")
	write(t, filepath.Join(u.stateDir, "secrets.yaml"), "kept\n")
	write(t, filepath.Join(u.stateDir, upDoneFile), "2026-11-01T00:00:00Z\n")
	write(t, mark, "{}\n")
	list = "[]"
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	rec, err := readSysctls(filepath.Join(u.stateDir, sysctlsFile))
	if err != nil || rec["kernel.panic"] != "0" || rec["user.max_user_namespaces"] != "63000" {
		t.Errorf("record = %v, %v", rec, err)
	}
	for _, f := range []string{"trusted-roots.yaml", upDoneFile, restartedFile} {
		if _, err := os.Stat(filepath.Join(u.stateDir, f)); !os.IsNotExist(err) {
			t.Errorf("an earlier cluster's %s is still there", f)
		}
	}
	if _, err := os.Stat(filepath.Join(u.stateDir, "secrets.yaml")); err != nil {
		t.Errorf("secrets.yaml went: %v", err)
	}
	if l.x.count(`^talosvm create -cluster tidepool$`) != 1 || l.x.count(`docker inspect`) != 0 {
		t.Errorf("calls:\n%s", strings.Join(l.x.calls, "\n"))
	}

	// The last up ended at noon; both machines started before it, running.
	write(t, u.talosconfig(), "x\n")
	write(t, filepath.Join(u.stateDir, upDoneFile), "2026-11-29T12:00:00Z\n")
	list = `[{"name":"tidepool-cp-1","address":"10.213.17.10","status":"running"},{"name":"tidepool-general-1","address":"10.213.17.11","status":"running"}]`
	started = "/tidepool-cp-1 2026-11-29T11:00:00.5Z\n/tidepool-general-1 2026-11-29T11:00:01Z\n"
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mark); !os.IsNotExist(err) {
		t.Errorf("a restart marked with every machine started before the last up ended")
	}

	// Started again by someone else, docker start or talosvm create: they
	// run, and started after the last up ended. The record stays.
	l.setSysctls(map[string]string{"kernel.panic": "10"})
	started = "/tidepool-cp-1 2026-11-29T13:00:00.5Z\n/tidepool-general-1 2026-11-29T13:00:02Z\n"
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	// The restart is the first machine's start; the mark keeps the last's
	// too, to know the same restart again.
	m, err := u.readMark()
	if err != nil || m == nil || !m.Started.Equal(time.Date(2026, 11, 29, 13, 0, 0, 5e8, time.UTC)) || !m.Last.Equal(time.Date(2026, 11, 29, 13, 0, 2, 0, time.UTC)) || m.Repaired != nil {
		t.Errorf("mark = %+v, %v", m, err)
	}
	if rec, _ := readSysctls(filepath.Join(u.stateDir, sysctlsFile)); rec["kernel.panic"] != "0" {
		t.Errorf("the record changed: %v", rec)
	}
	if !strings.Contains(l.out.String(), "tidepool-cp-1 and tidepool-general-1 started from 2026-11-29T13:00:00Z, after the last up ended") {
		t.Errorf("output:\n%s", l.out)
	}
	// A mark with a repair is kept until a machine starts after it.
	at := time.Date(2026, 11, 29, 13, 5, 0, 0, time.UTC)
	u.writeMark(restartMark{Started: m.Started, Last: m.Last, Repaired: &at})
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := u.readMark(); m == nil || m.Repaired == nil {
		t.Errorf("the same restart marked again: %+v", m)
	}
	// A docker restart of the worker alone, after an up that ended: a new
	// restart, from the worker's start.
	write(t, filepath.Join(u.stateDir, upDoneFile), "2026-11-29T13:10:00Z\n")
	started = "/tidepool-cp-1 2026-11-29T13:00:00.5Z\n/tidepool-general-1 2026-11-29T14:00:00Z\n"
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := u.readMark(); m == nil || m.Repaired != nil || !m.Started.Equal(time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)) {
		t.Errorf("mark after the worker's restart = %+v", m)
	}

	// An up that did not end, its wait stopped after the repair, then a
	// docker restart of the worker alone: a new restart, from the worker's
	// start, not the first restart's, so the wait repairs again.
	first := time.Date(2026, 11, 29, 13, 0, 0, 5e8, time.UTC)
	write(t, filepath.Join(u.stateDir, upDoneFile), "2026-11-29T12:00:00Z\n")
	u.writeMark(restartMark{Started: first, Last: time.Date(2026, 11, 29, 13, 0, 2, 0, time.UTC), Repaired: &at})
	started = "/tidepool-cp-1 2026-11-29T13:00:00.5Z\n/tidepool-general-1 2026-11-29T14:00:00Z\n"
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := u.readMark(); m == nil || m.Repaired != nil || !m.Started.Equal(time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)) {
		t.Errorf("mark after the worker's restart in an unfinished up = %+v", m)
	}

	// A mark without Last, from before the mark held it, is the same
	// restart while no machine started after its Started.
	u.writeMark(restartMark{Started: time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC), Repaired: &at})
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := u.readMark(); m == nil || m.Repaired == nil {
		t.Errorf("a mark without Last marked again: %+v", m)
	}

	// A mark from before it held JSON is given the machines' starts.
	write(t, mark, "\n")
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := u.readMark(); m == nil || !m.Started.Equal(first) || !m.Last.Equal(time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)) {
		t.Errorf("a mark with no time = %+v", m)
	}
	if !strings.Contains(l.out.String(), "the restart mark holds no time: marking the restart from the machines' earliest start, 2026-11-29T13:00:00Z") {
		t.Errorf("output:\n%s", l.out)
	}

	// Stopped, with no up ended to compare with: up's own start marks it.
	os.Remove(filepath.Join(u.stateDir, upDoneFile))
	os.Remove(mark)
	list = strings.ReplaceAll(list, "running", "stopped")
	if err := u.machines(ctx); err != nil {
		t.Fatal(err)
	}
	if m, _ := u.readMark(); m == nil {
		t.Errorf("no mark after starting stopped machines")
	}
	if !strings.Contains(l.out.String(), "tidepool-cp-1 and tidepool-general-1 stopped") {
		t.Errorf("output:\n%s", l.out)
	}
}

// After a restart the machines keep their config: the step waits for the
// API server to come back by itself and does not run talosvm up.
func TestTalosAfterARestart(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	write(t, u.talosconfig(), "x\n")
	write(t, u.kubeconfig(), "x\n")
	reads := 0
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.HasPrefix(s, "talosvm list"):
			return []byte(`[{"name":"tidepool-cp-1","address":"10.213.17.10","status":"running"},{"name":"tidepool-general-1","address":"10.213.17.11","status":"running"}]`), nil
		case strings.Contains(s, "--insecure"):
			return nil, errors.New("tls: certificate required")
		case strings.Contains(s, "get --raw /readyz"):
			reads++
			if reads < 4 {
				return nil, errors.New("connection refused")
			}
		case strings.Contains(s, "get nodes -o name"):
			return []byte("node/tidepool-cp-1\nnode/tidepool-general-1\n"), nil
		}
		return nil, nil
	}
	if err := u.talos(context.Background()); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	if l.x.count(`^talosvm up`) != 0 {
		t.Errorf("talosvm up ran:\n%s", strings.Join(l.x.calls, "\n"))
	}
	if !strings.Contains(l.out.String(), "from the machines' own state") {
		t.Errorf("output:\n%s", l.out)
	}
}

// fakeKeycloak is Keycloak's realm default behind the ingress gateway, on a
// TLS server whose certificate for keycloak.tidepool.localhost a root
// constrained as tidepool's is vouches for, and the root's PEM. It answers
// 503, as the gateway does with no healthy upstream, while down is true.
func fakeKeycloak(t *testing.T, down *bool) (*httptest.Server, string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Bank of the Salish Sea tidepool root CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		PermittedDNSDomainsCritical: true, PermittedDNSDomains: []string{"tidepool.localhost"},
		ExcludedIPRanges: []*net.IPNet{{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)}, {IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)}},
	}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "keycloak.tidepool.localhost"},
		DNSNames:  []string{"keycloak.tidepool.localhost"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case *down:
			http.Error(w, "no healthy upstream", http.StatusServiceUnavailable)
		case r.Host == "keycloak.tidepool.localhost" && r.URL.Path == "/realms/default/.well-known/openid-configuration":
			w.Write([]byte(`{"jwks_uri":"https://keycloak.tidepool.localhost/realms/default/protocol/openid-connect/certs"}`))
		case r.Host == "keycloak.tidepool.localhost" && r.URL.Path == "/realms/default/protocol/openid-connect/certs":
			w.Write([]byte(`{"keys":[{"kid":"k"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{leafDER}, PrivateKey: key}}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
}

// oidcAnswers reaches the issuer's discovery and JWKS at the gateway's
// address under the issuer's name, trusting the cluster's root alone, and
// fails while the gateway has no healthy upstream, or with another root.
func TestOIDCAnswers(t *testing.T) {
	down := false
	srv, root := fakeKeycloak(t, &down)
	addr := srv.Listener.Addr().String()
	ctx := context.Background()
	iss := "https://keycloak.tidepool.localhost/realms/default"
	if err := oidcAnswers(ctx, addr, []byte(root), iss); err != nil {
		t.Errorf("up: %v", err)
	}
	if err := oidcAnswers(ctx, addr, []byte(root), "https://keycloak.tidepool.localhost/realms/nope"); err == nil {
		t.Errorf("a realm that is not there answered")
	}
	other, _ := mintRoot(t)
	if err := oidcAnswers(ctx, addr, other, iss); err == nil {
		t.Errorf("answered under another root")
	}
	down = true
	if err := oidcAnswers(ctx, addr, []byte(root), iss); err == nil || !strings.Contains(err.Error(), "503") {
		t.Errorf("down: %v", err)
	}
}

// meshPods is a pod list of a cluster restarted at 12:00:00: istio-cni Ready
// on both nodes at 12:00:25, ztunnel on the worker started at ztunnel, and
// the mesh's pods. hello-before, keycloak-0 and hello-after were created
// before the restart, and their containers started again before, at the
// same second as, and after istio-cni turned Ready, as the milestone saw; a
// claim pod labelled ambient in a namespace that is not, from before too.
// hello-new was created after the restart. bare is a pod from before with no
// controller, then a pod opted out with none, a finished Job's, a Failed pod
// with a controller and one without, and a pod in a namespace outside the
// mesh.
func meshPods(ztunnel string) []byte {
	ds := func(name, node, at string) string {
		return `{"metadata":{"name":"` + name + `-` + node + `","namespace":"istio-system","creationTimestamp":"2026-11-29T10:00:00Z","ownerReferences":[{"kind":"DaemonSet","name":"` + name + `","controller":true}]},"spec":{"nodeName":"` + node + `"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True","lastTransitionTime":"2026-11-29T12:00:25Z"}],"containerStatuses":[{"ready":true,"state":{"running":{"startedAt":"` + at + `"}}}]}}`
	}
	pod := func(ns, name, labels, owner, phase, created, at string) string {
		run := ""
		if at != "" {
			run = `,"containerStatuses":[{"ready":true,"state":{"running":{"startedAt":"` + at + `"}}}]`
		}
		return `{"metadata":{"name":"` + name + `","namespace":"` + ns + `","creationTimestamp":"` + created + `","labels":{` + labels + `},"ownerReferences":[` + owner + `]},"spec":{"nodeName":"tidepool-general-1"},"status":{"phase":"` + phase + `"` + run + `}}`
	}
	rs := `{"kind":"ReplicaSet","name":"x","controller":true}`
	before := "2026-11-29T11:00:00Z"
	return []byte(`{"items":[` + strings.Join([]string{
		ds("istio-cni-node", "tidepool-cp-1", "2026-11-29T12:00:20Z"), ds("istio-cni-node", "tidepool-general-1", "2026-11-29T12:00:20Z"),
		ds("ztunnel", "tidepool-cp-1", "2026-11-29T12:00:20Z"), ds("ztunnel", "tidepool-general-1", ztunnel),
		pod("hello", "hello-before", "", rs, "Running", before, "2026-11-29T12:00:10Z"),
		pod("hello", "hello-after", "", rs, "Running", before, "2026-11-29T12:00:40Z"),
		pod("hello", "hello-new", "", rs, "Running", "2026-11-29T12:00:50Z", "2026-11-29T12:01:00Z"),
		pod("hello", "bare", "", "", "Running", before, "2026-11-29T12:00:10Z"),
		pod("hello", "opted-out", `"istio.io/dataplane-mode":"none"`, rs, "Running", before, "2026-11-29T12:00:10Z"),
		pod("hello", "job", "", `{"kind":"Job","name":"j","controller":true}`, "Succeeded", before, ""),
		pod("hello", "failed", "", rs, "Failed", before, ""),
		pod("hello", "bare-failed", "", "", "Failed", before, ""),
		pod("keycloak", "keycloak-0", "", `{"kind":"StatefulSet","name":"keycloak","controller":true}`, "Running", before, "2026-11-29T12:00:25Z"),
		pod("claim", "web-1", `"istio.io/dataplane-mode":"ambient"`, rs, "Running", before, "2026-11-29T12:00:11Z"),
		pod("claim", "web-pending", `"istio.io/dataplane-mode":"ambient"`, rs, "Pending", before, ""),
		pod("other", "web-2", "", rs, "Running", before, "2026-11-29T12:00:11Z"),
	}, ",") + `]}`)
}

// The repair selects the mesh's pods by when they were created, not by when
// their containers started: every pod from before the restart, whether its
// containers started before, at the same second as or after istio-cni turned
// Ready, and none created since. A bare pod is named apart.
func TestStaleMeshPods(t *testing.T) {
	restart := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	stale, bare, err := staleMeshPods(meshPods("2026-11-29T12:00:30Z"), []string{"hello", "keycloak"}, restart)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"hello":    {"hello-after", "hello-before"},
		"keycloak": {"keycloak-0"},
		"claim":    {"web-1", "web-pending"},
	}
	if len(stale) != len(want) {
		t.Errorf("stale = %v, want %v", stale, want)
	}
	for ns, names := range want {
		if !slices.Equal(stale[ns], names) {
			t.Errorf("stale[%s] = %v, want %v", ns, stale[ns], names)
		}
	}
	if !slices.Equal(bare, []string{"hello/bare"}) {
		t.Errorf("bare = %v", bare)
	}
	// A restart before every pod was created finds none.
	stale, bare, err = staleMeshPods(meshPods("2026-11-29T12:00:30Z"), []string{"hello", "keycloak"}, restart.Add(-2*time.Hour))
	if err != nil || len(stale) != 0 || len(bare) != 0 {
		t.Errorf("before every pod: %v, %v, %v", stale, bare, err)
	}
}

// The wait on a restarted cluster makes the mesh's pods from before the
// restart again, once istio-cni and ztunnel run with containers started since
// the restart, once, and names the bare pod it does not delete. Once Keycloak
// answers through the gateway, which it does only a little after its
// Application is Healthy, it restarts istiod, which started before that, and
// the authenticator, by name, whose Backend is not Ready, once each, and
// waits until istiod runs from since and the Backend turned Ready since the
// repair.
func TestWaitRepairsTheMesh(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	u.timeout = time.Hour
	u.writeMark(restartMark{Started: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)})
	ready := readyCluster(t, func() error { return nil })
	polls := 0
	var repaired restartMark
	// istiod started before the repair, and the authenticator's Backend is
	// not Ready, its condition from before the restart; each is so until
	// the second read after its restart. Keycloak's Application is Healthy
	// before the gateway routes to it, for the first two reads of its
	// discovery.
	istiodReads, backendReads := -1, -1
	kcDown := true
	kc, root := fakeKeycloak(t, &kcDown)
	u.ingressAddr = kc.Listener.Addr().String()
	write(t, u.kubeconfig(), "x\n")
	rootReads := 0
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "-n default get configmap private-ca -o jsonpath={.data.ca\\.crt}"):
			if rootReads++; rootReads > 2 {
				kcDown = false
			}
			return []byte(root), nil
		case strings.Contains(s, "-n istio-system get pods -l app=istiod -o json"):
			at := "2026-11-29T12:00:05Z"
			if istiodReads >= 0 {
				if istiodReads++; istiodReads > 1 {
					at = "2027-01-01T00:00:00Z"
				}
			}
			return []byte(`{"items":[{"status":{"containerStatuses":[{"state":{"running":{"startedAt":"` + at + `"}}}]}}]}`), nil
		case strings.Contains(s, "-n istio-system rollout restart deploy/istiod"):
			if m, _ := u.readMark(); m == nil || m.Repaired == nil || m.Answered == nil || kcDown {
				t.Errorf("istiod restarted before the repair, or before Keycloak answered")
			}
			istiodReads = 0
			return nil, nil
		case strings.Contains(s, "get backends.authenticator.holos.run -A -o json"):
			cond := `"status":"True","lastTransitionTime":"2026-11-29T10:00:00Z"`
			if backendReads >= 0 {
				if backendReads++; backendReads > 1 {
					cond = `"status":"True","lastTransitionTime":"` + u.now().UTC().Format(time.RFC3339) + `"`
				}
			}
			return []byte(`{"items":[{"metadata":{"name":"kubernetes","namespace":"seabank-authenticator"},"status":{"conditions":[{"type":"Accepted","status":"True"},{"type":"Ready",` + cond + `}]}}]}`), nil
		case strings.Contains(s, "-n seabank-authenticator rollout restart deploy/seabank-authenticator"):
			backendReads = 0
			return nil, nil
		case strings.Contains(s, "-n istio-system get daemonsets -o json istio-cni-node ztunnel"):
			return []byte(`{"items":[{"metadata":{"name":"istio-cni-node"},"status":{"desiredNumberScheduled":2}},{"metadata":{"name":"ztunnel"},"status":{"desiredNumberScheduled":2}}]}`), nil
		case strings.Contains(s, "get pods -A -o json"):
			// ztunnel on the worker shows its start from before the
			// restart for two reads, then its start after it.
			polls++
			if polls > 2 {
				return meshPods("2026-11-29T12:00:30Z"), nil
			}
			return meshPods("2026-11-29T11:00:00Z"), nil
		case strings.Contains(s, "get namespaces -l istio.io/dataplane-mode=ambient"):
			return []byte("hello keycloak"), nil
		case strings.Contains(s, "get applications.argoproj.io -o json"):
			if m, _ := u.readMark(); m != nil && m.Repaired != nil {
				repaired = *m
			}
			// Argo CD reads each Application again as the fake clock
			// moves.
			out, err := ready.handle(c)
			return []byte(strings.ReplaceAll(string(out), `"status":{"sync"`, `"status":{"reconciledAt":"`+u.now().Format(time.RFC3339)+`","sync"`)), err
		}
		return ready.handle(c)
	}
	if err := u.wait(context.Background()); err != nil {
		t.Fatalf("wait: %v\n%s", err, l.out)
	}
	for re, n := range map[string]int{
		`^kubectl --kubeconfig \S+ -n claim delete pod --wait=false web-1 web-pending$`:        1,
		`^kubectl --kubeconfig \S+ -n hello delete pod --wait=false hello-after hello-before$`: 1,
		`^kubectl --kubeconfig \S+ -n keycloak delete pod --wait=false keycloak-0$`:            1,
		`delete pod`:                    3,
		`bare|failed`:                   0,
		`rollout restart deploy/istiod`: 1,
		`^kubectl --kubeconfig \S+ -n seabank-authenticator rollout restart deploy/seabank-authenticator$`: 1,
		`rollout restart`: 2,
	} {
		if got := l.x.count(re); got != n {
			t.Errorf("%s ran %d times, want %d\n%s", re, got, n, strings.Join(l.x.calls, "\n"))
		}
	}
	if polls < 3 {
		t.Errorf("the repair ran on a ztunnel that started before the restart, at poll %d", polls)
	}
	if repaired.Repaired == nil || repaired.Answered == nil {
		t.Errorf("the mark never recorded the repair and Keycloak's answer while the wait went on: %+v", repaired)
	}
	if _, err := os.Stat(filepath.Join(u.stateDir, restartedFile)); !os.IsNotExist(err) {
		t.Errorf("the restarted mark is still there")
	}
	if u.readUpDone().IsZero() {
		t.Errorf("the end of the up is not recorded")
	}
	text := l.out.String()
	if !strings.Contains(text, "made by no controller, so not made again: hello/bare; delete each and create it again yourself") {
		t.Errorf("the bare pod is not named:\n%s", text)
	}
	// Statuses from before the repair counted for nothing: the wait read
	// the Applications again after it.
	if i, j := strings.Index(text, "made the mesh's pods from before the restart again"), strings.LastIndex(text, "Synced and Healthy"); i < 0 || j < i {
		t.Errorf("the wait ended before reading the Applications after the repair:\n%s", text)
	}
	if !strings.Contains(text, "not reconciled since the restart") {
		t.Errorf("the statuses from before the restart counted:\n%s", text)
	}
	// It said why it waited on Keycloak, then waited for the readers after
	// their restarts.
	order := []string{
		"waiting for Keycloak through the ingress gateway",
		"Keycloak answers through the ingress gateway again",
		"restarting istiod, which started before Keycloak answered",
		"restarting the authenticator in seabank-authenticator, whose Backend seabank-authenticator/kubernetes is not Ready",
		"istiod and the authenticator hold Keycloak's keys again",
	}
	at := -1
	for _, o := range order {
		i := strings.Index(text, o)
		if i <= at {
			t.Errorf("%q is missing or out of order:\n%s", o, text)
			break
		}
		at = i
	}
	if n := strings.Count(text, "waiting for Keycloak through the ingress gateway"); n != 1 {
		t.Errorf("the wait for Keycloak was said %d times, want once while it did not change", n)
	}

	// A rerun of an up stopped after the repair and Keycloak's answer, the
	// mark holding both, deletes nothing and restarts nothing again, and
	// waits for statuses read since the repair.
	u.writeMark(repaired)
	os.Remove(filepath.Join(u.stateDir, upDoneFile))
	l.x.calls = nil
	l.out.Reset()
	if err := u.wait(context.Background()); err != nil {
		t.Fatalf("second wait: %v\n%s", err, l.out)
	}
	if l.x.count(`delete pod`) != 0 || l.x.count(`rollout restart`) != 0 || l.x.count(`get pods -A`) != 0 {
		t.Errorf("the rerun repaired or restarted again:\n%s", strings.Join(l.x.calls, "\n"))
	}
	if !strings.Contains(l.out.String(), "istiod and the authenticator hold Keycloak's keys again") || u.readUpDone().IsZero() {
		t.Errorf("the rerun did not end with the readers checked:\n%s", l.out)
	}
}

// keysLab is an up whose wait has repaired the mesh at meshAt and found
// Keycloak answering, on the committed tidepool's render.
func keysLab(t *testing.T) (*hostLab, *handSteps) {
	l := newHostLab(t)
	meshAt := l.u.now().Add(-time.Minute)
	hs := &handSteps{needMesh: true, mesh: true, meshAt: meshAt}
	hs.restart = restartMark{Started: meshAt.Add(-5 * time.Minute), Repaired: &meshAt, Answered: &meshAt}
	return l, hs
}

// Without the Backend CRD the step reads no Backend and waits on istiod
// alone; a Backend that never turns Ready after the authenticator's restart
// is named after backendGrace, and the step goes on.
func TestKeycloakReaders(t *testing.T) {
	ctx := context.Background()
	istiod := `{"items":[{"status":{"containerStatuses":[{"state":{"running":{"startedAt":"2027-01-01T00:00:00Z"}}}]}}]}`

	l, hs := keysLab(t)
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "get pods -l app=istiod"):
			return []byte(istiod), nil
		case strings.Contains(s, "get backends"):
			return nil, errors.New(`error: the server doesn't have a resource type "backends"`)
		}
		return nil, nil
	}
	if done, err := l.u.keycloakReaders(ctx, hs); err != nil || !done {
		t.Errorf("no Backend CRD: %v, %v\n%s", done, err, l.out)
	}

	l, hs = keysLab(t)
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case strings.Contains(s, "get pods -l app=istiod"):
			return []byte(istiod), nil
		case strings.Contains(s, "get backends"):
			return []byte(`{"items":[{"metadata":{"name":"kubernetes","namespace":"seabank-authenticator"},"status":{"conditions":[{"type":"Ready","status":"False","lastTransitionTime":"2027-01-01T00:00:00Z"}]}}]}`), nil
		}
		return nil, nil
	}
	for i := 0; ; i++ {
		done, err := l.u.keycloakReaders(ctx, hs)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		if i > 40 {
			t.Fatalf("the step never gave up on the Backend:\n%s", l.out)
		}
		l.u.sleep(ctx, l.u.poll)
	}
	if l.x.count(`rollout restart deploy/seabank-authenticator$`) != 1 {
		t.Errorf("calls:\n%s", strings.Join(l.x.calls, "\n"))
	}
	if !strings.Contains(l.out.String(), "WARNING: Backend seabank-authenticator/kubernetes is still not Ready 5m after the authenticator's restart") {
		t.Errorf("output:\n%s", l.out)
	}
}

// The render names the issuers istiod and the authenticator read, and the
// authenticator's Deployment by name.
func TestReadRenderReaders(t *testing.T) {
	r, err := readRenderReaders(filepath.Join(repo(t), "holos", "deploy", "clusters", "tidepool", "components"))
	if err != nil {
		t.Fatal(err)
	}
	iss := "https://keycloak.tidepool.localhost/realms/default"
	if !slices.Equal(r.jwtIssuers, []string{iss}) || !slices.Equal(r.backendIssuers, []string{iss}) || !slices.Equal(r.issuers(), []string{iss}) {
		t.Errorf("issuers = %v, %v", r.jwtIssuers, r.backendIssuers)
	}
	if len(r.authenticators) != 1 || !slices.Equal(r.authenticators["seabank-authenticator"], []string{"seabank-authenticator"}) {
		t.Errorf("authenticators = %v", r.authenticators)
	}

	// A cluster with delegated writes has Backends of the console's issuer too,
	// which its gateway does not serve.
	r.backendIssuers = append(r.backendIssuers, "https://console.example.com")
	if got := r.issuers(); !slices.Equal(got, []string{iss}) {
		t.Errorf("issuers with a console's = %v, want %s alone", got, iss)
	}
}

// The ingress address is the port published on the host's 443, at its host
// address, the loopback for every address or none.
func TestIngressAddr(t *testing.T) {
	for _, tc := range []struct{ cfg, want string }{
		{`{"pools":[{"publishedPorts":[{"hostPort":80,"port":30080},{"hostPort":443,"port":30443}]}]}`, "127.0.0.1:443"},
		{`{"controlPlane":{"publishedPorts":[{"hostAddress":"10.0.0.2","hostPort":443,"port":30443}]}}`, "10.0.0.2:443"},
		{`{"pools":[{"publishedPorts":[{"hostAddress":"0.0.0.0","hostPort":443,"port":30443}]}]}`, "127.0.0.1:443"},
		{`{"pools":[{"publishedPorts":[{"hostPort":8443,"port":30443}]}]}`, ""},
	} {
		var c clusterConfig
		if err := json.Unmarshal([]byte(tc.cfg), &c); err != nil {
			t.Fatal(err)
		}
		if got := c.ingressAddr(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.cfg, got, tc.want)
		}
	}
	l := newHostLab(t)
	if l.u.ingressAddr != "127.0.0.1:443" {
		t.Errorf("tidepool's ingress address is %q", l.u.ingressAddr)
	}
}

// The ending's trust step: refused, naming untrust, while an older root of
// the cluster is trusted; skipped when the cluster's own root is trusted and
// its hosts are named; given otherwise.
func TestEndingTrust(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	write(t, u.kubeconfig(), "x\n")
	current, fp := mintRoot(t)
	old, oldFP := mintRoot(t)
	l.x.handle = func(c Cmd) ([]byte, error) {
		s := c.String()
		switch {
		case c.Name == "cue":
			return []byte("tidepool.localhost\n"), nil
		case strings.Contains(s, "get configmap private-ca"):
			return current, nil
		}
		return nil, nil
	}
	ctx := context.Background()
	end := func() string {
		l.out.Reset()
		if err := u.ending(ctx); err != nil {
			t.Fatal(err)
		}
		return l.out.String()
	}

	write(t, l.bundle, string(old))
	text := end()
	talosvm := filepath.Join(u.bin, "talosvm")
	if strings.Contains(text, "talosvm root -cluster tidepool)\n") || !strings.Contains(text, "  "+talosvm+" untrust -cluster tidepool -sha256 "+oldFP+"\n") ||
		!strings.Contains(text, "This machine still trusts an older root of tidepool") || !strings.Contains(text, "then run "+filepath.Join(u.repo, "tidepool.sh")+" up again") {
		t.Errorf("with an old root trusted:\n%s", text)
	}

	write(t, l.bundle, string(current))
	if text := end(); !strings.Contains(text, " talosvm root -cluster tidepool)\n") {
		t.Errorf("without the hosts line:\n%s", text)
	}
	write(t, u.hostsPath, "127.0.0.1 localhost\n"+talos.HostLine("tidepool", "tidepool.localhost")+"\n")
	if text := end(); strings.Contains(text, "talosvm root") || !strings.Contains(text, "This machine trusts its private root already, sha256 "+fp) {
		t.Errorf("with the root trusted and the hosts named:\n%s", text)
	}
}

func TestSysctlRestore(t *testing.T) {
	now := map[string]string{"kernel.panic": "10", "fs.aio-max-nr": "1048576", "vm.overcommit_memory": "1", "evil.key": "1"}
	read := func(n string) (string, error) {
		v, ok := now[n]
		if !ok {
			return "", os.ErrNotExist
		}
		return v, nil
	}
	// Only the parameters Talos changes are written back, and a value is
	// quoted for the shell.
	got := sysctlRestore(map[string]string{"kernel.panic": "0", "fs.aio-max-nr": "65536 $(reboot)", "vm.overcommit_memory": "1", "evil.key": "0", "user.max_user_namespaces": "1"}, read)
	want := []string{
		"echo '65536 $(reboot)' | sudo tee /proc/sys/fs/aio-max-nr >/dev/null   # fs.aio-max-nr, now 1048576",
		"echo 0 | sudo tee /proc/sys/kernel/panic >/dev/null   # kernel.panic, now 10",
	}
	if !slices.Equal(got, want) {
		t.Errorf("sysctlRestore = %q, want %q", got, want)
	}
}

// A host whose parameters all hold Talos's values already, from an earlier
// cluster with no reboot since, gets an empty record, and down says their
// own values are not known rather than printing nothing.
func TestSysctlsAlreadyTalos(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	l.setSysctls(hostSysctls)
	if err := u.recordSysctls(); err != nil {
		t.Fatal(err)
	}
	rec, err := readSysctls(filepath.Join(u.stateDir, sysctlsFile))
	if err != nil || rec == nil || len(rec) != 0 {
		t.Fatalf("record = %v, %v; want an empty one", rec, err)
	}
	if !strings.Contains(l.out.String(), "their own values are not known") {
		t.Errorf("output:\n%s", l.out)
	}
	l.out.Reset()
	if err := u.downEnding(context.Background(), []string{"tidepool.localhost"}, nil, rec); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.out.String(), "were not recorded:\nfs.aio-max-nr=1048576 ") || strings.Contains(l.out.String(), "sudo tee") {
		t.Errorf("down's ending:\n%s", l.out)
	}
}

// A hosts line with blanks after its marker is found, and the printed sed,
// run, removes it and nothing else.
func TestDownHostsLine(t *testing.T) {
	l := newHostLab(t)
	u := l.u
	before := "127.0.0.1 localhost\n10.0.0.1 x # holos tidepoolx\n"
	write(t, u.hostsPath, before+"127.0.0.1 k8s.tidepool.localhost # holos tidepool \t\n")
	if err := u.downEnding(context.Background(), []string{"tidepool.localhost"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(l.out.String(), "sudo sed -i ")
	if !ok {
		t.Fatalf("no sed:\n%s", l.out)
	}
	expr, _, _ := strings.Cut(rest, " /etc/hosts")
	if out, err := exec.Command("sh", "-c", "sed -i "+expr+" "+u.hostsPath).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got, _ := os.ReadFile(u.hostsPath); string(got) != before {
		t.Errorf("after the sed: %q", got)
	}
}

// -cluster is a DNS label before anything reads it.
func TestRunRefusesABadCluster(t *testing.T) {
	for _, name := range []string{"../x", "a/b", "x y", ".*"} {
		err := run(context.Background(), []string{"down", "-cluster", name}, io.Discard, io.Discard, func(string) string { return "" })
		if err == nil || !strings.Contains(err.Error(), "not a valid cluster name") {
			t.Errorf("down -cluster %q: %v", name, err)
		}
	}
}
