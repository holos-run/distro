package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"go.holos.run/distro/providers/talos"
)

// down tears the cluster down, every part this command or the person's use
// of it made on this machine, and is done when there is nothing left: the
// plain registry's container and volume, the Talos containers, their volumes
// and their network, the kube contexts and kubelogin's cached tokens for
// the cluster, and its state directory, whose secrets.yaml a later up would
// otherwise reuse. It changes no trust store, /etc/hosts or kernel
// parameter, which take sudo: it prints the commands that put each back.
func (u *up) down(ctx context.Context) error {
	u.start = u.now()
	d, err := u.docker()
	if err != nil {
		return err
	}
	if err := d.Check(ctx); err != nil {
		return err
	}
	if err := u.build(ctx, false); err != nil {
		return err
	}
	domains, err := u.rootDomains()
	if err != nil {
		return err
	}
	// What has to be read before the state directory goes: the cluster's
	// roots, its API server's address, and the host's kernel parameters as
	// they were before the cluster.
	roots := u.knownRoots(ctx)
	servers := []string{"https://k8s." + domains[0]}
	if s := kubeconfigServer(u.kubeconfig()); s != "" {
		servers = append(servers, s)
	}
	sysctls, _ := readSysctls(filepath.Join(u.stateDir, sysctlsFile))

	u.logf("the plain registry, and the images in it")
	if err := u.x.Run(ctx, Cmd{Name: u.plainRegistry, Args: []string{"down", "-cluster", u.cluster, "-volume"}}); err != nil {
		return err
	}
	u.logf("the machines, their volumes and their network")
	if err := u.x.Run(ctx, Cmd{Name: u.talosvm, Args: []string{"destroy", "-cluster", u.cluster, "-yes"}}); err != nil {
		return err
	}
	if err := u.leftOnDocker(ctx); err != nil {
		return err
	}
	if err := u.forgetLogins(ctx, domains[0], servers); err != nil {
		return err
	}
	switch _, err := os.Stat(u.stateDir); {
	case errors.Is(err, fs.ErrNotExist):
		u.logf("no state directory %s", u.stateDir)
	case err != nil:
		return err
	default:
		if err := os.RemoveAll(u.stateDir); err != nil {
			return err
		}
		u.logf("removed the state directory %s, with the cluster's secrets", u.stateDir)
	}
	return u.downEnding(ctx, domains, roots, sysctls)
}

// rootDomains are the names the cluster's root may sign outside its
// Services, read from its committed render, the root's Certificate's
// permitted DNS domains, so down needs no cue: tidepool's are
// tidepool.localhost.
func (u *up) rootDomains() ([]string, error) {
	path := filepath.Join(u.componentDir("private-ca"), "certificate-private-ca-root.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("the cluster's root's names: %w", err)
	}
	var c struct {
		Spec struct {
			NameConstraints struct {
				Permitted struct {
					DNSDomains []string `yaml:"dnsDomains"`
				} `yaml:"permitted"`
			} `yaml:"nameConstraints"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var out []string
	for _, d := range c.Spec.NameConstraints.Permitted.DNSDomains {
		if d != "svc" && !strings.HasPrefix(d, "svc.") {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s permits no domain but the Service names", path)
	}
	return out, nil
}

// knownRoots are the fingerprints of the roots the cluster is known to have
// had: the one it serves, when it answers, and those root and trust wrote
// to its state directory.
func (u *up) knownRoots(ctx context.Context) []string {
	var out []string
	add := func(data []byte) {
		var lines []string
		for _, l := range strings.Split(string(data), "\n") {
			lines = append(lines, strings.TrimSpace(l))
		}
		for _, c := range pemCerts([]byte(strings.Join(lines, "\n"))) {
			if fp := fingerprintOf(c); !slices.Contains(out, fp) {
				out = append(out, fp)
			}
		}
	}
	if r, err := u.servedRoot(ctx); err == nil {
		add(r.PEM)
	}
	for _, f := range []string{"root-ca.pem", "trusted-roots.yaml"} {
		if data, err := os.ReadFile(filepath.Join(u.stateDir, f)); err == nil {
			add(data)
		}
	}
	return out
}

// servedRoot is the root the running cluster publishes, as its admin.
func (u *up) servedRoot(ctx context.Context) (*talos.Root, error) {
	if _, err := os.Stat(u.kubeconfig()); err != nil {
		return nil, err
	}
	out, err := u.output(ctx, u.kubectl("-n", "default", "get", "configmap", "private-ca", "-o", "jsonpath={.data.ca\\.crt}", "--request-timeout=10s"))
	if err != nil {
		return nil, err
	}
	return talos.ParseRoot([]byte(out), time.Now())
}

// leftOnDocker fails when anything carrying the cluster's labels, the
// machines' or the registry's, is still on Docker.
func (u *up) leftOnDocker(ctx context.Context) error {
	var left []string
	for _, l := range []string{"run.holos.distro.group=" + u.cluster, "run.holos.distro.registry=" + u.cluster} {
		for _, kind := range []struct{ name, format string }{
			{"container", "{{.Names}}"}, {"volume", "{{.Name}}"}, {"network", "{{.Name}}"},
		} {
			args := []string{kind.name, "ls", "-q", "--filter", "label=" + l, "--format", kind.format}
			if kind.name == "container" {
				args = []string{"ps", "-a", "--filter", "label=" + l, "--format", kind.format}
			}
			out, err := u.output(ctx, Cmd{Name: "docker", Args: args})
			if err != nil {
				return err
			}
			for _, n := range strings.Fields(out) {
				left = append(left, kind.name+" "+n)
			}
		}
	}
	if len(left) > 0 {
		return fmt.Errorf("still on Docker after the tear down: %s; run tidepool.sh down again", strings.Join(left, ", "))
	}
	u.logf("no container, volume or network of %s is left on Docker", u.cluster)
	return nil
}

// kubeconfigServer is the server of the first cluster in a kubeconfig, or
// "".
func kubeconfigServer(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var kc struct {
		Clusters []struct {
			Cluster struct {
				Server string `yaml:"server"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
	}
	if yaml.Unmarshal(data, &kc) != nil || len(kc.Clusters) == 0 {
		return ""
	}
	return kc.Clusters[0].Cluster.Server
}

// userKubeconfigs are the kubeconfig files the person's kubectl reads, which
// a login to the cluster was added to: $KUBECONFIG's, or ~/.kube/config,
// but never the cluster's own admin kubeconfig, which goes with the state
// directory.
func (u *up) userKubeconfigs() []string {
	var out []string
	if kc := u.getenv("KUBECONFIG"); kc != "" {
		for _, f := range filepath.SplitList(kc) {
			if f != "" && !strings.HasPrefix(filepath.Clean(f), u.stateDir+string(filepath.Separator)) {
				out = append(out, f)
			}
		}
	}
	if home := u.getenv("HOME"); home != "" {
		if f := filepath.Join(home, ".kube", "config"); !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// forgetLogins removes, from each kubeconfig the person's kubectl reads,
// every context whose cluster is the platform's API at k8s.<domain> or the
// API server's own address, with that cluster and user when no other context
// uses them, and the context <cluster>-oidc the README's login block makes;
// then kubelogin's cached tokens whose issuer is the cluster's Keycloak, and
// kubectl's discovery cache for those servers.
func (u *up) forgetLogins(ctx context.Context, domain string, servers []string) error {
	hosts := map[string]bool{}
	for _, s := range servers {
		if p, err := url.Parse(s); err == nil && p.Host != "" {
			hosts[p.Host] = true
			hosts[p.Hostname()] = true
		}
	}
	// kubectl merges the files by name, so which contexts go, and which
	// users and clusters another context still uses, are worked out over
	// every file together.
	type kubeconfig struct {
		path           string
		CurrentContext string `json:"current-context"`
		Clusters       []struct {
			Name    string `json:"name"`
			Cluster struct {
				Server string `json:"server"`
			} `json:"cluster"`
		} `json:"clusters"`
		Users []struct {
			Name string `json:"name"`
		} `json:"users"`
		Contexts []struct {
			Name    string `json:"name"`
			Context struct {
				Cluster string `json:"cluster"`
				User    string `json:"user"`
			} `json:"context"`
		} `json:"contexts"`
	}
	var files []kubeconfig
	for _, f := range u.userKubeconfigs() {
		if _, err := os.Stat(f); err != nil {
			continue
		}
		out, err := u.x.Output(ctx, Cmd{Name: "kubectl", Args: []string{"config", "view", "--kubeconfig", f, "-o", "json"}})
		if err != nil {
			return fmt.Errorf("reading %s: %w", f, err)
		}
		kc := kubeconfig{path: f}
		if err := json.Unmarshal(out, &kc); err != nil {
			return fmt.Errorf("reading %s: %w", f, err)
		}
		files = append(files, kc)
	}
	ours := map[string]bool{}
	for _, kc := range files {
		for _, c := range kc.Clusters {
			if p, err := url.Parse(c.Cluster.Server); err == nil && hosts[p.Host] {
				ours[c.Name] = true
			}
		}
	}
	gone := map[string]bool{}
	users, clusters := map[string]bool{}, map[string]bool{}
	for n := range ours {
		clusters[n] = true
	}
	for _, kc := range files {
		for _, c := range kc.Contexts {
			if ours[c.Context.Cluster] || c.Name == u.cluster+"-oidc" {
				gone[c.Name] = true
				users[c.Context.User] = true
				clusters[c.Context.Cluster] = true
			}
		}
	}
	// A user or cluster a context that stays uses, in any file, stays.
	for _, kc := range files {
		for _, c := range kc.Contexts {
			if !gone[c.Name] {
				delete(users, c.Context.User)
				delete(clusters, c.Context.Cluster)
			}
		}
	}
	for _, kc := range files {
		var contexts, us, cs []string
		for _, c := range kc.Contexts {
			if gone[c.Name] {
				contexts = append(contexts, c.Name)
			}
		}
		for _, x := range kc.Users {
			if users[x.Name] {
				us = append(us, x.Name)
			}
		}
		for _, x := range kc.Clusters {
			if clusters[x.Name] {
				cs = append(cs, x.Name)
			}
		}
		for _, verb := range []struct {
			what  string
			names []string
		}{{"delete-context", contexts}, {"delete-user", us}, {"delete-cluster", cs}} {
			for _, n := range verb.names {
				if n == "" {
					continue
				}
				if _, err := u.x.Output(ctx, Cmd{Name: "kubectl", Args: []string{"config", verb.what, n, "--kubeconfig", kc.path}}); err != nil {
					return fmt.Errorf("removing %s from %s: %w", n, kc.path, err)
				}
				u.logf("kubectl config %s %s, in %s", verb.what, n, kc.path)
			}
		}
		if gone[kc.CurrentContext] {
			if _, err := u.x.Output(ctx, Cmd{Name: "kubectl", Args: []string{"config", "unset", "current-context", "--kubeconfig", kc.path}}); err != nil {
				return fmt.Errorf("unsetting the current context of %s: %w", kc.path, err)
			}
			u.logf("%s's current context was %s, which is gone: unset it; choose another with kubectl config use-context", kc.path, kc.CurrentContext)
		}
	}
	home := u.getenv("HOME")
	if home == "" {
		return nil
	}
	cache := filepath.Join(home, ".kube", "cache")
	tokens, _ := filepath.Glob(filepath.Join(cache, "oidc-login", "*"))
	for _, f := range tokens {
		if strings.HasSuffix(f, ".lock") {
			continue
		}
		if iss := cachedIssuer(f); iss != "" {
			if p, err := url.Parse(iss); err == nil && p.Hostname() == "keycloak."+domain {
				if err := os.Remove(f); err != nil {
					return err
				}
				os.Remove(f + ".lock")
				u.logf("removed kubelogin's cached token from %s, %s", iss, f)
			}
		}
	}
	for h := range hosts {
		// kubectl names a server's discovery cache by its host, with a
		// port as _<port>.
		dir := filepath.Join(cache, "discovery", strings.ReplaceAll(h, ":", "_"))
		if _, err := os.Stat(dir); err == nil {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
			u.logf("removed kubectl's discovery cache %s", dir)
		}
	}
	return nil
}

// cachedIssuer is the issuer of the ID token in a kubelogin token cache
// file, a JSON object with id_token and refresh_token, or "".
func cachedIssuer(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var c struct {
		IDToken string `json:"id_token"`
	}
	if json.Unmarshal(data, &c) != nil {
		return ""
	}
	parts := strings.Split(c.IDToken, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims struct {
		Iss string `json:"iss"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Iss
}

// downEnding prints what is left for the person: the commands that stop
// this machine trusting every root of the cluster still trusted here, that
// remove the cluster's /etc/hosts line, and that put back the kernel
// parameters the cluster changed. Each takes sudo, or is in the person's own
// browser stores, so none is run here.
func (u *up) downEnding(ctx context.Context, domains, known []string, sysctls map[string]string) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "\n%s is torn down: no container, volume or network of it is left on Docker, and its state directory is gone.\n", u.cluster)
	stores := u.hostStores()
	copies, notes := stores.Find(ctx, u.cluster, talos.RootOf(domains))
	trusted := talos.OldRoots(copies, "")
	for _, fp := range known {
		if !slices.Contains(trusted, fp) {
			fmt.Fprintf(&b, "\nIts root, sha256 %s, is not trusted in any store read here.\n", fp)
		}
	}
	if len(trusted) > 0 {
		fmt.Fprintf(&b, "\nThis machine still trusts %d root(s) of %s, which nothing will sign for again. The\ncommands that remove them, named by fingerprint (also: %s):\n\n",
			len(trusted), u.cluster, talos.UntrustCommand(u.cluster, trusted))
		if err := talos.WriteHostUntrust(&b, trusted, copies, notes); err != nil {
			return err
		}
	} else {
		for _, n := range notes {
			fmt.Fprintf(&b, "Note: %s.\n", n)
		}
	}
	if data, err := os.ReadFile(u.hostsFile()); err == nil && talos.HasHostLine(data, u.cluster) {
		fmt.Fprintf(&b, "\n# /etc/hosts names %s's platform hosts, which no longer answer:\nsudo sed -i %s /etc/hosts\n", u.cluster, talos.HostsSed(u.cluster))
	}
	if lines := sysctlRestore(sysctls, u.readSysctl); len(lines) > 0 {
		fmt.Fprintf(&b, "\n# The kernel parameters the cluster's Talos changed on this host, as they were\n# before it; a reboot puts them back too:\n")
		for _, l := range lines {
			fmt.Fprintln(&b, l)
		}
	} else if left := talosSysctls(u.readSysctl); len(sysctls) == 0 && len(left) > 0 {
		fmt.Fprintf(&b, "\nThese kernel parameters of this host hold the values Talos gives them, and stay so\nuntil the host reboots; their values from before the cluster were not recorded:\n%s\n", strings.Join(left, " "))
	}
	fmt.Fprintf(&b, "\nBring a new %s up with ./tidepool.sh up; it mints a new root.\n", u.cluster)
	_, err := u.out.Write(b.Bytes())
	return err
}

func pemCerts(data []byte) []*x509.Certificate { return talos.PEMCertificates(data) }

func fingerprintOf(c *x509.Certificate) string { return talos.TrustedCopy{Cert: c}.Fingerprint() }
