package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"go.holos.run/distro/internal/substratesrc"
	"go.holos.run/distro/providers/docker"
	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/talos"
)

const (
	// repoModule is the module line of the repository's go.mod, which is how
	// the program knows the repository root.
	repoModule = "go.holos.run/distro"

	// demoSource is the demo actor's image, traefik/whoami v1.12.0 by its
	// index digest, the one the garage copies into Quay (holos/README.md,
	// Bringing Substrate up), and demoRepository and demoTag where it goes
	// in the plain registry.
	demoSource     = "docker.io/traefik/whoami:v1.12.0@" + demoDigest
	demoDigest     = "sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44"
	demoRepository = "demo/echo"
	demoTag        = "v1.12.0"
	// demoAtespace is the demo's atespace, and demoActors its templates and
	// actors, which differ only in WHOAMI_NAME.
	demoAtespace = "demo"
)

var demoActors = []string{"echo", "other"}

// clusterConfig is what up reads of the cluster's talosvm.json.
type clusterConfig struct {
	Provider     string `json:"provider"`
	Cluster      string `json:"cluster"`
	TalosVersion string `json:"talosVersion"`
	ControlPlane struct {
		Count          int                   `json:"count"`
		PublishedPorts []talos.PublishedPort `json:"publishedPorts"`
	} `json:"controlPlane"`
	Pools []struct {
		Name           string                `json:"name"`
		Count          int                   `json:"count"`
		PublishedPorts []talos.PublishedPort `json:"publishedPorts"`
	} `json:"pools"`
}

// ingressAddr is where the host reaches the port the config publishes on
// the host's 443, the ingress gateway's HTTPS port, or "" when none is: at
// its host address, or the loopback when that is every address or none.
func (c clusterConfig) ingressAddr() string {
	ports := c.ControlPlane.PublishedPorts
	for _, p := range c.Pools {
		ports = append(ports, p.PublishedPorts...)
	}
	for _, p := range ports {
		if p.HostPort != 443 || (p.Protocol != "" && p.Protocol != "tcp") {
			continue
		}
		host := p.HostAddress
		if a, err := netip.ParseAddr(host); err != nil || a.IsUnspecified() {
			host = "127.0.0.1"
		}
		return net.JoinHostPort(host, "443")
	}
	return ""
}

func (c clusterConfig) nodes() int {
	n := c.ControlPlane.Count
	for _, p := range c.Pools {
		n += p.Count
	}
	return n
}

// dockerHost is what the preflight asks of the Docker provider.
type dockerHost interface {
	Check(ctx context.Context) error
	Host(ctx context.Context) (infra.Host, error)
}

// up is one run of tidepool.sh up.
type up struct {
	repo, cluster string
	cfg           clusterConfig
	stateDir      string
	bin           string
	revision      string
	timeout       time.Duration
	// registry is the plain registry's name, as the host pushes to it, and
	// registryURL where the host reaches it.
	registry, registryURL string
	// ingressAddr is where the host reaches the ingress gateway's HTTPS
	// port, which every name of the cluster's resolves to: the port the
	// config publishes on the host's 443, at its host address.
	ingressAddr string

	x        Exec
	out      io.Writer
	getenv   func(string) string
	lookPath func(string) (string, error)
	docker   func() (dockerHost, error)
	http     *http.Client
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error
	poll     time.Duration

	// procSys is where the host's kernel parameters are read, /proc/sys,
	// and hostsPath its hosts file, /etc/hosts; tests change both.
	procSys, hostsPath string
	// trustFiles, when set, are the system trust files hostStores reads
	// in place of talos.SystemFiles; tests set it.
	trustFiles map[string]string

	// set by build: the programs up runs.
	talosvm, plainRegistry, ateSetup, kubectlATE string
	// set by tools: the talosctl of the cluster's Talos version.
	talosctl string
	start    time.Time
}

func newUp(repo, cluster string, getenv func(string) string, stdout, stderr io.Writer) (*up, error) {
	if !talos.ValidClusterName(cluster) {
		return nil, fmt.Errorf("cluster %q is not a valid name", cluster)
	}
	u := &up{repo: repo, cluster: cluster, out: stdout, getenv: getenv,
		bin: filepath.Join(repo, ".tools", "bin"), lookPath: exec.LookPath,
		http: &http.Client{Timeout: 30 * time.Second}, now: time.Now, sleep: sleepCtx, poll: 10 * time.Second,
		procSys: "/proc/sys", hostsPath: "/etc/hosts"}
	cfgPath := filepath.Join(repo, "providers", "talos", "clusters", cluster, "talosvm.json")
	data, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("cluster %s has no config: %w", cluster, err)
	}
	if err := json.Unmarshal(data, &u.cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", cfgPath, err)
	}
	if u.cfg.Provider != "docker" {
		return nil, fmt.Errorf("%s names provider %q; tidepool.sh up builds a cluster on this machine's Docker, provider \"docker\"", cfgPath, u.cfg.Provider)
	}
	u.ingressAddr = u.cfg.ingressAddr()
	if u.cfg.TalosVersion == "" {
		return nil, fmt.Errorf("%s sets no talosVersion", cfgPath)
	}
	if u.registry, err = mirrorName(filepath.Join(filepath.Dir(cfgPath), "all.yaml")); err != nil {
		return nil, err
	}
	_, port, _ := strings.Cut(u.registry, ":")
	u.registryURL = "http://127.0.0.1:" + port

	dir := getenv("HOLOS_TALOS_DIR")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			return nil, errors.New("HOLOS_TALOS_DIR and HOME are both unset: nowhere to keep the cluster's secrets")
		}
		dir = filepath.Join(home, ".config", "holos", "talos")
	}
	u.stateDir = filepath.Join(dir, cluster)

	// The programs up runs, and what they run, find the tools in .tools/bin
	// first, and act on this cluster alone.
	path := u.bin + string(os.PathListSeparator) + getenv("PATH")
	if err := os.Setenv("PATH", path); err != nil {
		return nil, err
	}
	// Where the packages a fork adds are, as holos/render.sh has it: cue export
	// reads their modules too.
	registry := getenv("CUE_REGISTRY")
	if registry == "" {
		registry = "packages.holos.run=quay.io/holos-run"
	}
	u.x = osExec{dir: repo, out: stdout, err: stderr, env: []string{
		"PATH=" + path,
		"KUBECONFIG=" + u.kubeconfig(),
		"TALOSCONFIG=" + u.talosconfig(),
		"CUE_REGISTRY=" + registry,
	}}
	u.docker = func() (dockerHost, error) {
		socket, err := docker.SocketHost(getenv("DOCKER_HOST"))
		if err != nil {
			return nil, err
		}
		return docker.New(socket), nil
	}
	return u, nil
}

// clusterPath is the CUE path of field in the cluster's entry of clusters.cue. The
// name is quoted, since a cluster's name may have a dash.
func (u *up) clusterPath(field string) string {
	return fmt.Sprintf("clusters.%q.%s", u.cluster, field)
}

func (u *up) kubeconfig() string  { return filepath.Join(u.stateDir, "kubeconfig") }
func (u *up) talosconfig() string { return filepath.Join(u.stateDir, "talosconfig") }
func (u *up) hostsFile() string   { return u.hostsPath }

// hostStores reads this machine's trust stores, the NSS ones with the
// certutil on PATH, when there is one.
func (u *up) hostStores() talos.HostStores {
	h := talos.HostStores{Home: u.getenv("HOME"), Files: u.trustFiles}
	if certutil, err := u.lookPath("certutil"); err == nil {
		h.Certutil = talos.RunCertutil(certutil)
	}
	return h
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// mirrorName is the plain registry's name, the one RegistryMirrorConfig in
// the cluster's all.yaml, as plain-registry reads it.
func mirrorName(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the cluster's registry mirror: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var names []string
	for {
		var d struct {
			Kind string `yaml:"kind"`
			Name string `yaml:"name"`
		}
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		if d.Kind == "RegistryMirrorConfig" {
			names = append(names, d.Name)
		}
	}
	if len(names) != 1 || !strings.HasPrefix(names[0], "localhost:") {
		return "", fmt.Errorf("%s: want one RegistryMirrorConfig for localhost:<port>, the plain registry's, got %q", path, names)
	}
	return names[0], nil
}

func (u *up) logf(format string, a ...any) {
	fmt.Fprintf(u.out, "tidepool: "+format+"\n", a...)
}

// output runs c and returns its standard output, trimmed.
func (u *up) output(ctx context.Context, c Cmd) (string, error) {
	out, err := u.x.Output(ctx, c)
	return strings.TrimSpace(string(out)), err
}

func (u *up) kubectl(args ...string) Cmd {
	return Cmd{Name: "kubectl", Args: append([]string{"--kubeconfig", u.kubeconfig()}, args...)}
}

type step struct {
	title string
	run   func(context.Context) error
}

func (u *up) run(ctx context.Context) error {
	u.start = u.now()
	steps := []step{
		{"Docker and its kernel", u.dockerCheck},
		{"the tools", u.tools},
		{"the programs this command runs", func(ctx context.Context) error { return u.build(ctx, true) }},
		{"the host's memory, CPUs, subnet and ports", u.talosvmCheck},
		{"the fork Argo CD syncs", u.fork},
		{"the machines", u.machines},
		{"the plain registry and the demo image", u.registryStep},
		{"Talos", u.talos},
		{"the first applies", u.firstApplies},
		{"every Application Synced and Healthy", u.wait},
		{"the demo atespace and its actors", u.demo},
	}
	for i, s := range steps {
		fmt.Fprintf(u.out, "\n==> %d/%d %s [%s]\n", i+1, len(steps), s.title, roundDuration(u.now().Sub(u.start)))
		if err := s.run(ctx); err != nil {
			return err
		}
	}
	return u.ending(ctx)
}

// dockerCheck is the first thing up does, before any download or container:
// Docker answers as the provider needs, and its kernel, which Talos runs on,
// is at Talos's floor. A host that fails it is left as it was.
func (u *up) dockerCheck(ctx context.Context) error {
	d, err := u.docker()
	if err != nil {
		return err
	}
	if err := d.Check(ctx); err != nil {
		return err
	}
	h, err := d.Host(ctx)
	if err != nil {
		return err
	}
	if err := talos.CheckContainerKernel(u.cfg.TalosVersion, h.KernelRelease); err != nil {
		return err
	}
	u.logf("Docker answers, rootful, with cgroup v2, and its kernel, %s, runs Talos %s as a container", h.KernelRelease, u.cfg.TalosVersion)
	return nil
}

// tools checks every tool up runs and prints, for each one missing, the
// command that fixes it. It installs nothing.
func (u *up) tools(ctx context.Context) error {
	var fixes []string
	if _, err := u.x.Output(ctx, Cmd{Name: filepath.Join(u.repo, "holos", "tools.sh"), Args: []string{"check"}}); err != nil {
		fixes = append(fixes, fmt.Sprintf("holos, cue, helm or kubectl (%v):\n    holos/tools.sh", strings.TrimPrefix(err.Error(), filepath.Join(u.repo, "holos")+"/")))
	}
	u.talosctl = u.getenv("TALOSCTL")
	if u.talosctl == "" {
		u.talosctl = "talosctl"
		if _, err := u.lookPath("talosctl-" + u.cfg.TalosVersion); err == nil {
			u.talosctl = "talosctl-" + u.cfg.TalosVersion
		}
	}
	if err := talos.CheckTalosctl(ctx, talosctlTool{u}, u.talosctl, u.cfg.TalosVersion); err != nil {
		have, _, _ := strings.Cut(err.Error(), ";")
		fixes = append(fixes, fmt.Sprintf("talosctl %s (%s):\n    holos/tools.sh talosctl", u.cfg.TalosVersion, have))
	}
	for _, t := range []struct{ name, fix string }{
		{"git", "git, from your distribution: sudo apt install git"},
		{"docker", "the Docker CLI, with the engine: https://docs.docker.com/engine/install/"},
	} {
		if _, err := u.lookPath(t.name); err != nil {
			fixes = append(fixes, t.fix)
		}
	}
	if _, err := u.lookPath("docker"); err == nil {
		if _, err := u.x.Output(ctx, Cmd{Name: "docker", Args: []string{"buildx", "version"}}); err != nil {
			fixes = append(fixes, "docker buildx, which copies the demo image whole: sudo apt install docker-buildx-plugin")
		}
	}
	if len(fixes) > 0 {
		u.logf("missing, and the command that installs each (none needs sudo but the system packages):")
		for _, f := range fixes {
			fmt.Fprintf(u.out, "  - %s\n", f)
		}
		return fmt.Errorf("%d missing; install them and run %s again", len(fixes), u.upCommand())
	}
	u.logf("holos, cue, helm, kubectl, %s, git, docker and buildx are here", u.talosctl)
	return nil
}

// talosctlTool runs talosctl for talos.CheckTalosctl through up's Exec.
type talosctlTool struct{ u *up }

func (t talosctlTool) Kubectl(ctx context.Context, args ...string) ([]byte, error) {
	return t.u.x.Output(ctx, Cmd{Name: "kubectl", Args: args})
}

func (t talosctlTool) Talosctl(ctx context.Context, args ...string) ([]byte, error) {
	return t.u.x.Output(ctx, Cmd{Name: t.u.talosctl, Args: args})
}

// build builds the programs up runs into .tools/bin: talosvm and
// plain-registry from this module, and, with substrate, ate-setup and
// kubectl-ate from the Substrate fork's source at the cluster's pin, early,
// since the key pools are due within ten minutes of their namespaces' sync.
// down needs only the first two. holos/vendor/substrate/<commit> holds only
// the files a render reads, so the source is GitHub's archive of the fork at
// the commit, extracted once into the user's cache and reused
// (substratesrc.Cache): the fork's module path, go.ate.dev/substrate,
// resolves to upstream, so go cannot fetch the fork itself.
func (u *up) build(ctx context.Context, substrate bool) error {
	u.talosvm = filepath.Join(u.bin, "talosvm")
	u.plainRegistry = filepath.Join(u.bin, "plain-registry")
	builds := []struct{ dir, out, pkg string }{
		{u.repo, u.talosvm, "./providers/talos/cmd/talosvm"},
		{u.repo, u.plainRegistry, "./providers/plainregistry/cmd/plain-registry"},
	}
	if substrate {
		commit, err := u.output(ctx, Cmd{Dir: filepath.Join(u.repo, "holos"), Name: "cue", Args: []string{"export", ".", "-e", u.clusterPath("pins.substrate.commit"), "--out", "text"}})
		if err != nil {
			return fmt.Errorf("the cluster's Substrate pin: %w", err)
		}
		// No client timeout: the archive is tens of megabytes, and ctx
		// bounds the download.
		u.logf("the Substrate fork's source at %s, from GitHub unless it is in the cache", commit)
		sub, err := substratesrc.Cache(ctx, nil, commit)
		if err != nil {
			return fmt.Errorf("the Substrate fork's source at %s: %w", commit, err)
		}
		u.ateSetup = filepath.Join(u.bin, "ate-setup-"+commit)
		u.kubectlATE = filepath.Join(u.bin, "kubectl-ate-"+commit)
		builds = append(builds, struct{ dir, out, pkg string }{sub, u.ateSetup, "./cmd/ate-setup"},
			struct{ dir, out, pkg string }{sub, u.kubectlATE, "./cmd/kubectl-ate"})
	}
	for _, b := range builds {
		u.logf("go build -o %s %s", strings.TrimPrefix(b.out, u.repo+"/"), b.pkg)
		if err := u.x.Run(ctx, Cmd{Dir: b.dir, Name: "go", Args: []string{"build", "-o", b.out, b.pkg}}); err != nil {
			return err
		}
	}
	return nil
}

func (u *up) talosvmCheck(ctx context.Context) error {
	return u.x.Run(ctx, Cmd{Name: u.talosvm, Args: []string{"check", "-cluster", u.cluster}})
}

// machines makes the cluster's Talos containers, or starts them, which
// create does only for what is missing or stopped. Before the first
// container it records the host's kernel parameters Talos changes, for down,
// and takes away what a cluster before this one left in the state
// directory: its root, which gen would otherwise give the new nodes, and its
// restart state. After create it marks the cluster restarted when a machine
// started since the last up ended, for the wait's repair of the mesh.
func (u *up) machines(ctx context.Context) error {
	ms, err := u.listMachines(ctx)
	if err != nil {
		return err
	}
	var stopped, names []string
	for _, m := range ms {
		names = append(names, m.Name)
		if m.Status != "running" {
			stopped = append(stopped, m.Name)
		}
	}
	switch {
	case len(ms) == 0:
		if err := u.recordSysctls(); err != nil {
			return err
		}
		for _, f := range []string{"trusted-roots.yaml", "root-ca.pem", restartedFile, upDoneFile} {
			path := filepath.Join(u.stateDir, f)
			if _, err := os.Stat(path); err == nil {
				if err := os.Remove(path); err != nil {
					return err
				}
				u.logf("removed %s, an earlier cluster's", path)
			}
		}
	case len(stopped) > 0:
		u.logf("%s stopped, as after a reboot or a restart of Docker: starting them; the cluster comes back as it was", strings.Join(stopped, " and "))
	}
	if err := u.x.Run(ctx, Cmd{Name: u.talosvm, Args: []string{"create", "-cluster", u.cluster}}); err != nil {
		return err
	}
	if len(stopped) > 0 && u.readUpDone().IsZero() {
		// A cluster whose wait never ended, or from before up recorded
		// one, restarted by this run.
		if _, err := os.Stat(u.talosconfig()); err == nil {
			if m, err := u.readMark(); err == nil && m == nil {
				return u.writeMark(restartMark{Started: u.now().UTC()})
			}
		}
	}
	return u.detectRestart(ctx, names)
}

// machine is a machine as talosvm list -json prints it.
type machine struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Status  string `json:"status"`
}

func (u *up) listMachines(ctx context.Context) ([]machine, error) {
	out, err := u.x.Output(ctx, Cmd{Name: u.talosvm, Args: []string{"list", "-cluster", u.cluster, "-json"}})
	if err != nil {
		return nil, err
	}
	var ms []machine
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(out, &ms); err != nil {
		return nil, fmt.Errorf("talosvm list: %w", err)
	}
	return ms, nil
}

// registryStep runs the plain registry on the network create made, and
// copies the demo actor's image into it whole, by its index digest, so the
// digest is the one the garage pins whatever this host's platform. A copy
// that is there already is left alone.
func (u *up) registryStep(ctx context.Context) error {
	if err := u.x.Run(ctx, Cmd{Name: u.plainRegistry, Args: []string{"up", "-cluster", u.cluster}}); err != nil {
		return err
	}
	ref := u.registry + "/" + demoRepository + ":" + demoTag
	if got, err := u.registryDigest(ctx); err == nil && got == demoDigest {
		u.logf("%s is in the plain registry, at %s", ref, demoDigest)
		return nil
	}
	u.logf("copying %s to %s, every platform", demoSource, ref)
	if err := u.x.Run(ctx, Cmd{Name: "docker", Args: []string{"buildx", "imagetools", "create", "-t", ref, demoSource}}); err != nil {
		return err
	}
	got, err := u.registryDigest(ctx)
	if err != nil {
		return err
	}
	if got != demoDigest {
		return fmt.Errorf("%s is %s after the copy, want %s", ref, got, demoDigest)
	}
	u.logf("%s is %s", ref, got)
	return nil
}

// registryDigest is the digest the plain registry serves for the demo tag.
func (u *up) registryDigest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.registryURL+"/v2/"+demoRepository+"/manifests/"+demoTag, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", strings.Join([]string{
		"application/vnd.oci.image.index.v1+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.oci.image.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.v2+json",
	}, ", "))
	resp, err := u.http.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", req.URL, resp.Status)
	}
	return resp.Header.Get("Docker-Content-Digest"), nil
}

// talos turns the machines into a cluster with talosvm up, unless the API
// server answers with every node registered. It waits first for each node to
// answer, in maintenance mode or, once configured, with the cluster's
// talosconfig.
func (u *up) talos(ctx context.Context) error {
	if u.apiUp(ctx) {
		u.logf("the API server answers, with the cluster's %d nodes registered", u.cfg.nodes())
		return nil
	}
	machines, err := u.listMachines(ctx)
	if err != nil {
		return err
	}
	if len(machines) != u.cfg.nodes() {
		return fmt.Errorf("talosvm list shows %d machines, want %d", len(machines), u.cfg.nodes())
	}
	configured := 0
	for _, m := range machines {
		if err := u.until(ctx, 5*time.Minute, m.Name+" to answer the Talos API", func() (bool, string) {
			if _, err := u.x.Output(ctx, Cmd{Name: u.talosctl, Args: []string{"get", "machinestatus", "-n", m.Address, "--insecure"}}); err == nil {
				return true, "maintenance mode"
			}
			if _, err := os.Stat(u.talosconfig()); err == nil {
				if _, err := u.x.Output(ctx, Cmd{Name: u.talosctl, Args: []string{"--talosconfig", u.talosconfig(), "-n", m.Address, "-e", m.Address, "version"}}); err == nil {
					configured++
					return true, "configured"
				}
			}
			return false, ""
		}); err != nil {
			return err
		}
	}
	// Machines that kept their config, as after a restart, bring the
	// cluster back themselves: etcd and the API server start from their
	// volumes. talosvm up is for machines in maintenance mode.
	if configured == len(machines) {
		if _, err := os.Stat(u.kubeconfig()); err == nil {
			if err := u.until(ctx, 10*time.Minute, "the API server to answer with every node registered", func() (bool, string) {
				return u.apiUp(ctx), "it does, from the machines' own state"
			}); err == nil {
				return nil
			}
			u.logf("the API server did not come back by itself; running talosvm up")
		}
	}
	return u.x.Run(ctx, Cmd{Name: u.talosvm, Args: []string{"up", "-cluster", u.cluster}})
}

// apiUp reports whether the cluster's API server answers with every node
// registered, which is where talosvm up ends.
func (u *up) apiUp(ctx context.Context) bool {
	if _, err := os.Stat(u.kubeconfig()); err != nil {
		return false
	}
	if _, err := u.x.Output(ctx, u.kubectl("get", "--raw", "/readyz", "--request-timeout=10s")); err != nil {
		return false
	}
	out, err := u.output(ctx, u.kubectl("get", "nodes", "-o", "name", "--request-timeout=10s"))
	return err == nil && len(strings.Fields(out)) == u.cfg.nodes()
}

// until polls check every few seconds until it is true, saying what it waits
// for, and fails after limit.
func (u *up) until(ctx context.Context, limit time.Duration, what string, check func() (bool, string)) error {
	start := u.now()
	said := false
	for {
		if ok, how := check(); ok {
			if how != "" {
				u.logf("%s: %s", what, how)
			}
			return nil
		}
		if u.now().Sub(start) > limit {
			return fmt.Errorf("gave up after %s waiting for %s", roundDuration(limit), what)
		}
		if !said {
			u.logf("waiting for %s", what)
			said = true
		}
		if err := u.sleep(ctx, 2*time.Second); err != nil {
			return err
		}
	}
}

// componentDir is a component's directory in the committed render.
func (u *up) componentDir(name string) string {
	return filepath.Join(u.repo, "holos", "deploy", "clusters", u.cluster, "components", name)
}

// firstApplies is Bootstrap Argo CD: the components Argo CD needs before it
// can sync anything, applied by hand with Argo CD's own field manager, then
// the AppProject and the root alone, which creates every other Application
// wave by wave. A cluster that has the root has had them, and is left to
// Argo CD.
func (u *up) firstApplies(ctx context.Context) error {
	if _, err := u.x.Output(ctx, u.kubectl("-n", "argocd", "get", "applications.argoproj.io", rootApp, "-o", "name")); err == nil {
		u.logf("the root Application is there; Argo CD has the rest")
		return nil
	}
	applyWith := func(flags, paths []string) error {
		args := append([]string{"apply", "--server-side", "--field-manager=argocd-controller"}, flags...)
		for _, p := range paths {
			args = append(args, "-f", p)
		}
		return u.x.Run(ctx, u.kubectl(args...))
	}
	apply := func(paths ...string) error { return applyWith(nil, paths) }
	rollout := func(ns, what, note string) error {
		u.logf("waiting for %s/%s to roll out%s", ns, what, note)
		return u.x.Run(ctx, u.kubectl("-n", ns, "rollout", "status", what, "--timeout=30m"))
	}
	d := u.componentDir
	if err := apply(d("cilium")); err != nil {
		return err
	}
	if err := rollout("kube-system", "ds/cilium", ", which pulls Cilium's images first: a few minutes on a first boot"); err != nil {
		return err
	}
	if err := rollout("kube-system", "deploy/cilium-operator", ""); err != nil {
		return err
	}
	if err := apply(d("coredns")); err != nil {
		return err
	}
	if err := rollout("kube-system", "deploy/coredns", ""); err != nil {
		return err
	}
	// The namespace and the CRDs first: kubectl applies a directory's files in
	// name order, and the directory holds an AppProject, default, whose kind
	// must be established before it is applied.
	first := []string{filepath.Join(d("argocd"), "namespace-argocd.yaml")}
	crds, err := filepath.Glob(filepath.Join(d("argocd"), "customresourcedefinition-*.yaml"))
	if err != nil {
		return err
	}
	if err := apply(append(first, crds...)...); err != nil {
		return err
	}
	// kubectl wait fails at once on a CRD so new that it has no conditions yet
	// (".status.conditions accessor error"), so a failed wait is tried again.
	if err := u.until(ctx, 5*time.Minute, "Argo CD's CRDs to be established", func() (bool, string) {
		_, err := u.x.Output(ctx, u.kubectl("wait", "--for=condition=Established", "--timeout=30s", "crd/applications.argoproj.io", "crd/appprojects.argoproj.io"))
		return err == nil, ""
	}); err != nil {
		return err
	}
	// Argo CD's server makes the default AppProject itself where it finds
	// none, so on a run that resumes after it started the apply takes the
	// fields over, as Argo CD's own sync does.
	if err := applyWith([]string{"--force-conflicts"}, []string{d("argocd")}); err != nil {
		return err
	}
	if err := rollout("argocd", "deploy/argocd-repo-server", ""); err != nil {
		return err
	}
	if err := rollout("argocd", "sts/argocd-application-controller", ""); err != nil {
		return err
	}
	if err := apply(d("management-namespaces")); err != nil {
		return err
	}
	return apply(filepath.Join(d("argocd-apps"), "appproject-platform.yaml"), filepath.Join(d("argocd-apps"), "application-"+rootApp+".yaml"))
}

// handSteps are the steps the root waits on that have no declarative form,
// which the wait runs once their condition is met, each at most once a run.
type handSteps struct {
	// needKeyPools is whether the cluster takes substrate, whose key pools
	// ate-setup makes.
	needKeyPools            bool
	keyPools, trust, server bool
	// needMesh is whether up started the machines again this run or an
	// earlier one, as the mark records, and mesh whether the ambient pods
	// have been made again since.
	needMesh, mesh bool
	restart        restartMark
	// keys is whether istiod and the authenticator hold Keycloak's keys
	// again since the repair, and readers the step's own state.
	keys    bool
	readers keyReaders
	// needActors is whether the cluster takes substrate and restarted, and
	// actors whether its crashed actors have been seen to since the repair:
	// the demo's reverted and the rest named, and actorStep the step's own
	// state.
	needActors, actors bool
	actorStep          actorStep
	// meshAt is when the ambient pods were made again. Until every
	// Application has been reconciled since, its status is from before the
	// restart, or from before the pods were made again, and counts for
	// nothing.
	meshAt time.Time
	synced map[string]time.Time
}

// stale marks every Application Argo CD has not reconciled since the
// restart's repair of the mesh as not ready, so the wait after a restart
// ends on statuses read since: right after the machines start, Argo CD
// still reports what it saw before they stopped.
func (hs *handSteps) stale(apps map[string]app) {
	if !hs.needMesh {
		return
	}
	for n, a := range apps {
		if !hs.mesh || a.ReconciledAt.Before(hs.meshAt) {
			a.Health, a.HealthMsg = "Unknown", "not reconciled since the restart"
			apps[n] = a
		}
	}
}

// pending names the hand steps not yet confirmed done.
func (hs *handSteps) pending() []string {
	var out []string
	if hs.needKeyPools && !hs.keyPools {
		out = append(out, "Substrate's key pools (ate-setup)")
	}
	if !hs.trust {
		out = append(out, "the nodes' trust of the private root (talosvm trust)")
	}
	if !hs.server {
		out = append(out, "argocd-server's restart")
	}
	if hs.needMesh && !hs.mesh {
		out = append(out, "the ambient pods made again after the restart")
	}
	if hs.needMesh && !hs.keys {
		out = append(out, "istiod and the authenticator reading Keycloak again after the restart")
	}
	if hs.needActors && !hs.actors {
		out = append(out, hs.actorStep.pending())
	}
	return out
}

// wait waits until every Application the render has is Synced and Healthy,
// saying what it waits on, and runs the hand steps on the way.
func (u *up) wait(ctx context.Context) error {
	wanted, err := wantedApps(u.componentDir("argocd-apps"))
	if err != nil {
		return err
	}
	hs := handSteps{synced: map[string]time.Time{}}
	mark, err := u.readMark()
	if err != nil {
		return err
	}
	if mark != nil {
		hs.needMesh, hs.restart = true, *mark
		if mark.Repaired != nil {
			hs.mesh, hs.meshAt = true, *mark.Repaired
		}
	}
	for _, w := range wanted {
		if w.Name == "substrate" {
			hs.needKeyPools = true
		}
	}
	hs.needActors = hs.needMesh && hs.needKeyPools
	start := u.now()
	var last string
	var lastSaid time.Time
	// ready is the wanted Applications seen Synced and Healthy, nil before
	// the first read, and since when the last one turned so.
	var ready map[string]bool
	since := start
	for {
		out, err := u.x.Output(ctx, u.kubectl("-n", "argocd", "get", "applications.argoproj.io", "-o", "json", "--request-timeout=20s"))
		var apps map[string]app
		if err == nil {
			apps, err = parseApps(out)
		}
		if err != nil {
			u.logf("reading the Applications: %v", err)
		} else {
			hs.stale(apps)
			p := summarize(wanted, apps)
			now := u.now()
			at := roundDuration(now.Sub(u.start))
			if ready == nil {
				ready = map[string]bool{}
				for _, w := range wanted {
					ready[w.Name] = apps[w.Name].ready()
				}
				if p.Ready > 0 {
					u.logf("[%s] %d of %d Applications are Synced and Healthy already", at, p.Ready, p.Total)
				}
			}
			for _, w := range wanted {
				if a := apps[w.Name]; a.ready() && !ready[w.Name] {
					ready[w.Name] = true
					u.logf("[%s] %s is Synced and Healthy, %s after the one before", at, w.Name, roundDuration(now.Sub(since)))
					since = now
				}
			}
			key := ""
			if p.Waiting != nil {
				key = p.Waiting.Name
			}
			if key != last || now.Sub(lastSaid) >= time.Minute {
				u.logf("[%s] %d of %d Applications Synced and Healthy; %s", at, p.Ready, p.Total, p.describe(now))
				last, lastSaid = key, now
			}
			// The hand steps run before the check for the end, so a run
			// that finds every Application ready still makes sure of each,
			// as an earlier run that stopped part way may not have. The
			// wait ends only when every Application is ready and every
			// hand step is done.
			u.handSteps(ctx, &hs, apps)
			if p.done() {
				pending := hs.pending()
				if len(pending) == 0 {
					return u.finishWait()
				}
				if last != "done" || now.Sub(lastSaid) >= time.Minute {
					u.logf("[%s] every Application is Synced and Healthy; still to do: %s", at, strings.Join(pending, ", "))
					last, lastSaid = "done", now
				}
			}
		}
		if u.now().Sub(start) > u.timeout {
			if pending := hs.pending(); apps != nil && summarize(wanted, apps).done() && len(pending) > 0 {
				return fmt.Errorf("every Application is Synced and Healthy, but after %s these are not done (see above): %s; run %s again to try them again", roundDuration(u.timeout), strings.Join(pending, "; "), u.upCommand())
			}
			return fmt.Errorf("not every Application was Synced and Healthy after %s; run %s again to carry on waiting, and see holos/README.md, Bootstrap Argo CD", roundDuration(u.timeout), u.upCommand())
		}
		if err := u.sleep(ctx, u.poll); err != nil {
			return err
		}
	}
}

// handSteps runs what the root waits on by hand, each once its condition
// holds: Substrate's key pools once their namespaces exist, the nodes' trust
// of the private root and argocd-server's restart once private-ca-bundle is
// Healthy, and a sync of any Application whose retries ran out.
func (u *up) handSteps(ctx context.Context, hs *handSteps, apps map[string]app) {
	now := u.now()
	if hs.needKeyPools && !hs.keyPools && u.namespacesExist(ctx, "ate-system", "podcertificate-controller-system") {
		if err := u.keyPools(ctx); err != nil {
			u.logf("Substrate's key pools: %v; trying again", err)
		} else {
			hs.keyPools = true
		}
	}
	if a, ok := apps["private-ca-bundle"]; ok && a.Health == "Healthy" {
		if !hs.trust {
			u.logf("private-ca-bundle is Healthy: giving the nodes the cluster's private root")
			if err := u.x.Run(ctx, Cmd{Name: u.talosvm, Args: []string{"trust", "-cluster", u.cluster}}); err != nil {
				u.logf("talosvm trust: %v; trying again", err)
			} else {
				hs.trust = true
			}
		}
		if !hs.server {
			if done, err := u.restartServer(ctx); err != nil {
				u.logf("argocd-server's restart: %v; trying again", err)
			} else {
				hs.server = done
			}
		}
	}
	if hs.needMesh && !hs.mesh {
		if done, err := u.repairMesh(ctx, hs.restart.Started); err != nil {
			u.logf("the ambient pods after the restart: %v; trying again", err)
		} else if done {
			at := u.now().UTC()
			hs.restart.Repaired = &at
			if err := u.writeMark(hs.restart); err != nil {
				u.logf("recording the repair: %v", err)
			}
			hs.mesh, hs.meshAt = true, at
			u.logf("waiting for Argo CD to read every Application again, since the restart")
		}
	}
	if hs.needMesh && hs.mesh && !hs.keys {
		if a, ok := apps["keycloak"]; !ok || a.ready() {
			if done, err := u.keycloakReaders(ctx, hs); err != nil {
				u.say(&hs.readers.said, "istiod and the authenticator after the restart: %v; trying again", err)
			} else {
				hs.keys = done
			}
		}
	}
	// The actors after the repair, which may make a worker pod from before
	// the restart again, so no actor reverted here crashes again with it.
	if hs.needActors && hs.mesh && !hs.actors {
		if done, err := u.restartActors(ctx, hs); err != nil {
			u.say(&hs.actorStep.said, "Substrate's actors after the restart: %v; trying again", err)
		} else {
			hs.actors = done
		}
	}
	for _, a := range apps {
		if !needsSync(a, now, 30*time.Second) {
			continue
		}
		if t, ok := hs.synced[a.Name]; ok && now.Sub(t) < 2*time.Minute {
			continue
		}
		u.logf("%s's sync ended %s with its retries spent (%s); syncing it again", a.Name, a.Phase, firstLine(a.OpMessage))
		if err := u.x.Run(ctx, u.kubectl("-n", "argocd", "patch", "applications.argoproj.io", a.Name, "--type", "merge", "-p", syncPatch)); err != nil {
			u.logf("syncing %s: %v", a.Name, err)
		}
		hs.synced[a.Name] = now
	}
}

// repairMesh makes the mesh's pods from before the restart again, once
// istio-cni and ztunnel run again on every node, started since the restart,
// at since. A pod object from before the restart keeps its ambient
// redirection annotation, but the sandbox the kubelet gives it after the
// restart is not in the mesh: the CNI add fails while ztunnel is not ready,
// and istio-cni then finds the old pod without a network namespace and
// leaves it. So every such pod is out of the mesh, whenever its containers
// started, and its traffic, and traffic to it, fails until it is made again.
// The repair deletes the Running and Pending pods created before since that
// a controller owns, in a namespace labelled istio.io/dataplane-mode=ambient
// or carrying the label themselves, and not opted out with none. A bare pod
// is not deleted, since nothing would make it again: it names each one, for
// the person to delete and create again. It reports whether it has done so.
func (u *up) repairMesh(ctx context.Context, since time.Time) (bool, error) {
	daemonSets := []string{"istio-cni-node", "ztunnel"}
	out, err := u.x.Output(ctx, u.kubectl(append([]string{"-n", "istio-system", "get", "daemonsets", "-o", "json"}, daemonSets...)...))
	if err != nil {
		return false, err
	}
	desired, err := daemonSetsDesired(out)
	if err != nil {
		return false, err
	}
	pods, err := u.x.Output(ctx, u.kubectl("get", "pods", "-A", "-o", "json"))
	if err != nil {
		return false, err
	}
	ready, err := daemonPodsReady(pods, desired, since)
	if err != nil || !ready {
		return false, err
	}
	names, err := u.output(ctx, u.kubectl("get", "namespaces", "-l", "istio.io/dataplane-mode=ambient", "-o", "jsonpath={.items[*].metadata.name}"))
	if err != nil {
		return false, err
	}
	stale, bare, err := staleMeshPods(pods, strings.Fields(names), since)
	if err != nil {
		return false, err
	}
	var nss []string
	for ns := range stale {
		nss = append(nss, ns)
	}
	slices.Sort(nss)
	var made []string
	for _, ns := range nss {
		if err := u.x.Run(ctx, u.kubectl(append([]string{"-n", ns, "delete", "pod", "--wait=false"}, stale[ns]...)...)); err != nil {
			return false, err
		}
		for _, p := range stale[ns] {
			made = append(made, ns+"/"+p)
		}
	}
	if len(made) == 0 {
		u.logf("istio-cni and ztunnel are ready on every node again, and no pod of the mesh that a controller makes is from before the restart")
	} else {
		u.logf("istio-cni and ztunnel are ready on every node again: made the mesh's pods from before the restart again, so the mesh takes them in: %s", strings.Join(made, " "))
	}
	if len(bare) > 0 {
		u.logf("out of the mesh since the restart, and made by no controller, so not made again: %s; delete each and create it again yourself, and the mesh takes it in", strings.Join(bare, " "))
	}
	return true, nil
}

// meshPod is what the repair reads of a pod.
type meshPod struct {
	Metadata struct {
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		CreationTimestamp time.Time         `json:"creationTimestamp"`
		Labels            map[string]string `json:"labels"`
		OwnerReferences   []struct {
			Controller bool `json:"controller"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Status struct {
		Phase string `json:"phase"`
	} `json:"status"`
}

func (p meshPod) controlled() bool {
	for _, o := range p.Metadata.OwnerReferences {
		if o.Controller {
			return true
		}
	}
	return false
}

func parsePods(data []byte) ([]meshPod, error) {
	var list struct {
		Items []meshPod `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	return list.Items, nil
}

// staleMeshPods are the Running and Pending pods of the mesh created before
// the restart, at restart: by namespace those that a controller makes again,
// and as namespace/name the bare ones, which nothing makes again.
func staleMeshPods(data []byte, ambient []string, restart time.Time) (map[string][]string, []string, error) {
	pods, err := parsePods(data)
	if err != nil {
		return nil, nil, err
	}
	out := map[string][]string{}
	var bare []string
	for _, p := range pods {
		mode, labelled := p.Metadata.Labels["istio.io/dataplane-mode"]
		inMesh := (slices.Contains(ambient, p.Metadata.Namespace) && !labelled) || mode == "ambient"
		if !inMesh || (p.Status.Phase != "Running" && p.Status.Phase != "Pending") || !p.Metadata.CreationTimestamp.Before(restart) {
			continue
		}
		if !p.controlled() {
			bare = append(bare, p.Metadata.Namespace+"/"+p.Metadata.Name)
			continue
		}
		out[p.Metadata.Namespace] = append(out[p.Metadata.Namespace], p.Metadata.Name)
	}
	for ns := range out {
		slices.Sort(out[ns])
	}
	slices.Sort(bare)
	return out, bare, nil
}

// daemonSetsDesired is how many pods each DaemonSet in the list wants, one a
// node it runs on.
func daemonSetsDesired(data []byte) (map[string]int, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Status struct {
				Desired int `json:"desiredNumberScheduled"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, err
	}
	out := map[string]int{}
	for _, d := range list.Items {
		out[d.Metadata.Name] = d.Status.Desired
	}
	return out, nil
}

// daemonPodsReady reports whether each DaemonSet has as many pods as it
// wants, each on its own node, with every container ready and running since
// since: a status read right after a restart is the one from before it.
func daemonPodsReady(data []byte, desired map[string]int, since time.Time) (bool, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				OwnerReferences []struct {
					Kind string `json:"kind"`
					Name string `json:"name"`
				} `json:"ownerReferences"`
			} `json:"metadata"`
			Spec struct {
				NodeName string `json:"nodeName"`
			} `json:"spec"`
			Status struct {
				ContainerStatuses []struct {
					Ready bool `json:"ready"`
					State struct {
						Running *struct {
							StartedAt time.Time `json:"startedAt"`
						} `json:"running"`
					} `json:"state"`
				} `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return false, err
	}
	fresh := map[string]map[string]bool{}
	for _, p := range list.Items {
		owner := ""
		for _, o := range p.Metadata.OwnerReferences {
			if _, ok := desired[o.Name]; ok && o.Kind == "DaemonSet" {
				owner = o.Name
			}
		}
		if owner == "" || len(p.Status.ContainerStatuses) == 0 {
			continue
		}
		ok := true
		for _, c := range p.Status.ContainerStatuses {
			ok = ok && c.Ready && c.State.Running != nil && !c.State.Running.StartedAt.Before(since)
		}
		if ok {
			if fresh[owner] == nil {
				fresh[owner] = map[string]bool{}
			}
			fresh[owner][p.Spec.NodeName] = true
		}
	}
	if len(desired) == 0 {
		return false, nil
	}
	for d, n := range desired {
		if n == 0 || len(fresh[d]) < n {
			return false, nil
		}
	}
	return true, nil
}

func (u *up) namespacesExist(ctx context.Context, names ...string) bool {
	_, err := u.x.Output(ctx, u.kubectl(append([]string{"get", "namespace", "-o", "name"}, names...)...))
	return err == nil
}

// keyPools makes Substrate's key pools with ate-setup, which creates only
// what is missing, in the order holos/README.md's Bringing Substrate up
// gives: actor-id-ca-certs is made from actor-id-ca-pool.
func (u *up) keyPools(ctx context.Context) error {
	u.logf("Substrate's namespaces exist: making its key pools with ate-setup, which makes only what is missing")
	for _, what := range []string{"podcertificate-controller-cas", "jwt-authority-pool", "actor-id-ca-pool", "actor-id-ca-certs", "egress-mitm-ca-pool"} {
		// ate-setup prints its whole configuration each run, so its output
		// is shown only when it fails.
		if _, err := u.x.Output(ctx, Cmd{Name: u.ateSetup, Args: []string{"create", what}}); err != nil {
			return err
		}
		u.logf("ate-setup create %s", what)
	}
	return nil
}

// restartServer restarts argocd-server when a pod of it started before the
// private root's ConfigMap in its namespace was written, since Go reads the
// trust pool only at start and the server needs the root to log in through
// Keycloak. It reports whether the server reads the root.
func (u *up) restartServer(ctx context.Context) (bool, error) {
	out, err := u.output(ctx, u.kubectl("-n", "argocd", "get", "configmap", "private-ca", "-o", "jsonpath={.metadata.creationTimestamp}"))
	if err != nil || out == "" {
		return false, nil
	}
	written, err := time.Parse(time.RFC3339, out)
	if err != nil {
		return false, err
	}
	data, err := u.x.Output(ctx, u.kubectl("-n", "argocd", "get", "pods", "-l", "app.kubernetes.io/name=argocd-server", "-o", "json"))
	if err != nil {
		return false, err
	}
	stale, err := startedBefore(data, written)
	if err != nil {
		return false, err
	}
	if !stale {
		u.logf("argocd-server started after the private root was written")
		return true, nil
	}
	u.logf("restarting argocd-server, which started before the private root was written")
	return true, u.x.Run(ctx, u.kubectl("-n", "argocd", "rollout", "restart", "deploy/argocd-server"))
}

// startedBefore reports whether any pod in the list, or any of its
// containers, started before t, or has not started.
func startedBefore(data []byte, t time.Time) (bool, error) {
	var list struct {
		Items []struct {
			Status struct {
				ContainerStatuses []struct {
					State struct {
						Running *struct {
							StartedAt time.Time `json:"startedAt"`
						} `json:"running"`
					} `json:"state"`
				} `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return false, err
	}
	if len(list.Items) == 0 {
		return true, nil
	}
	for _, p := range list.Items {
		if len(p.Status.ContainerStatuses) == 0 {
			return true, nil
		}
		for _, c := range p.Status.ContainerStatuses {
			if c.State.Running == nil || c.State.Running.StartedAt.Before(t) {
				return true, nil
			}
		}
	}
	return false, nil
}

// demo makes the demo atespace and an actor of each template through
// Substrate's API, from the image in the plain registry by its digest, as
// holos/README.md's Bringing Substrate up does with Quay. What exists is left
// alone: templates are immutable.
func (u *up) demo(ctx context.Context) error {
	ate := func(args ...string) Cmd {
		return Cmd{Name: u.kubectlATE, Args: args}
	}
	names := func(args ...string) (map[string]bool, error) {
		out, err := u.x.Output(ctx, ate(append(args, "-o", "json")...))
		if err != nil {
			return nil, err
		}
		return metadataNames(out)
	}
	// Substrate's API answers a few minutes after a restart, later than
	// the Applications turn Healthy.
	var spaces map[string]bool
	var last error
	if err := u.until(ctx, 5*time.Minute, "Substrate's API", func() (bool, string) {
		spaces, last = names("get", "atespaces")
		return last == nil, ""
	}); err != nil {
		return fmt.Errorf("%w: %v", err, last)
	}
	if !spaces[demoAtespace] {
		if err := u.x.Run(ctx, ate("create", "atespace", demoAtespace)); err != nil {
			return err
		}
	}
	templates, err := names("get", "actor-templates", "-a", demoAtespace)
	if err != nil {
		return err
	}
	image := u.registry + "/" + demoRepository + "@" + demoDigest
	for _, a := range demoActors {
		if templates[a] {
			continue
		}
		c := ate("create", "actor-template", "-f", "-")
		c.Stdin = strings.NewReader(actorTemplate(a, image))
		if err := u.x.Run(ctx, c); err != nil {
			return err
		}
	}
	for _, a := range demoActors {
		// A template takes a minute to get its golden tag, before which
		// an actor of it is refused. The actors are read again each time,
		// so a create that failed after it made the actor, as one that
		// then reports AlreadyExists, counts as done.
		var last error
		if err := u.until(ctx, 5*time.Minute, "actor "+a, func() (bool, string) {
			actors, err := names("get", "actors", "-a", demoAtespace)
			if err != nil {
				last = err
				return false, ""
			}
			if actors[a] {
				return true, "actor " + a + " exists"
			}
			last = u.x.Run(ctx, ate("create", "actor", a, "-a", demoAtespace, "--template", a))
			return last == nil, "created actor " + a
		}); err != nil {
			return fmt.Errorf("%w: %v", err, last)
		}
	}
	u.logf("atespace %s has actors %s, from %s", demoAtespace, strings.Join(demoActors, " and "), image)
	return nil
}

// actorTemplate is a demo template, holos/README.md's.
func actorTemplate(name, image string) string {
	return fmt.Sprintf(`metadata: {atespace: %s, name: %s}
workerSelector:
  matchLabels: {kagent.dev/worker-pool-name: gvisor}
containers:
- name: whoami
  image: %s
  env: [{name: WHOAMI_NAME, value: %s}]
  wakeupProbe: {httpGet: {path: /health, port: 80}}
resources:
  limits: {cpuMillicores: 250, memoryBytes: 134217728}
`, demoAtespace, name, image, name)
}

// metadataNames is the metadata.name of every object in kubectl ate's JSON,
// wherever it is nested.
func metadataNames(data []byte) (map[string]bool, error) {
	var v any
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]bool{}, nil
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if m, ok := v["metadata"].(map[string]any); ok {
				if n, ok := m["name"].(string); ok {
					out[n] = true
				}
			}
			for _, e := range v {
				walk(e)
			}
		case []any:
			for _, e := range v {
				walk(e)
			}
		}
	}
	walk(v)
	return out, nil
}

// owner is a person the platform makes in Keycloak, and the Secret their
// generated password is in.
type owner struct {
	Username, Email, Secret string
}

// owners reads the realm's users from the render, keycloak-realm's User
// objects, so the ending names whoever the site's owners are.
func owners(dir string) ([]owner, error) {
	files, err := filepath.Glob(filepath.Join(dir, "user-*.yaml"))
	if err != nil {
		return nil, err
	}
	var out []owner
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var o struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Namespace string `yaml:"namespace"`
			} `yaml:"metadata"`
			Spec struct {
				Username          string `yaml:"username"`
				Email             string `yaml:"email"`
				PasswordSecretRef struct {
					Name string `yaml:"name"`
				} `yaml:"passwordSecretRef"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(data, &o); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		if o.Kind != "User" || o.Spec.PasswordSecretRef.Name == "" {
			continue
		}
		out = append(out, owner{Username: o.Spec.Username, Email: o.Spec.Email, Secret: o.Metadata.Namespace + "/" + o.Spec.PasswordSecretRef.Name})
	}
	return out, nil
}

// trustStep is what the ending says of trusting the cluster's root on this
// machine: that it is trusted already, as after a restart; that an older
// root of the cluster is still trusted, which has to go first, with the
// command that removes it, in place of the trust step; or the trust step,
// talosvm root, which prints commands that need sudo.
func (u *up) trustStep(ctx context.Context, domain string) string {
	step := fmt.Sprintf("Trust its private root and name its platform hosts on this machine, once, by\nrunning this, from any directory, and then the commands it prints, which need\nsudo:\n\n  %s\n\n", u.rootCommand())
	root, err := u.servedRoot(ctx)
	if err != nil {
		return step
	}
	fp := root.Fingerprint()
	stores := u.hostStores()
	copies, _ := stores.Find(ctx, u.cluster, talos.RootOf(root.Domains))
	if old := talos.OldRoots(copies, fp); len(old) > 0 {
		var where []talos.TrustedCopy
		for _, c := range copies {
			if slices.Contains(old, c.Fingerprint()) {
				where = append(where, c)
			}
		}
		return fmt.Sprintf("This machine still trusts an older root of %s, which this cluster did not\nmint (sha256 %s), in %s.\nThe trust step waits until it is gone: remove it by running this and then the\ncommands it prints,\n\n  %s\n\nthen run %s again, which gives the trust step for this root,\nsha256 %s.\n\n",
			u.cluster, strings.Join(old, ", "), talos.Printable(talos.Places(where)), u.untrustCommand(old), u.upCommand(), fp)
	}
	inBundle, inNSS := false, false
	nssdb := filepath.Join(u.getenv("HOME"), ".pki", "nssdb")
	for _, c := range copies {
		inBundle = inBundle || c.Kind == talos.StoreBundle
		inNSS = inNSS || (c.Kind == talos.StoreNSS && c.Store == nssdb)
	}
	needNSS := slices.Contains(talos.NSSStores(u.getenv("HOME")), nssdb)
	hosts := true
	if line := talos.HostLine(u.cluster, domain); line != "" {
		data, _ := os.ReadFile(u.hostsFile())
		hosts = slices.ContainsFunc(strings.Split(string(data), "\n"), func(l string) bool { return strings.TrimRight(l, " \t\r") == line })
	}
	if inBundle && (inNSS || !needNSS) && hosts {
		return fmt.Sprintf("This machine trusts its private root already, sha256 %s, in %s,\nand names its platform hosts.\n\n", fp, talos.Printable(talos.Places(copies)))
	}
	return step
}

// The commands the ending and down print for the person to run, each of
// which works as printed from any directory, the home directory too: talosvm
// finds the cluster's talosvm.json from the working directory, and the
// tools are in the clone's .tools/bin, which need not be on PATH.

// rootCommand is the trust step, talosvm root, run in the clone with its
// tools first on PATH, kubectl among them, on the state directory up used.
func (u *up) rootCommand() string {
	env := ""
	if u.getenv("HOLOS_TALOS_DIR") != "" {
		env = "HOLOS_TALOS_DIR=" + shellQuote(filepath.Dir(u.stateDir)) + " "
	}
	return fmt.Sprintf("(cd %s && %s%s talosvm root -cluster %s)", shellQuote(u.repo), env, u.toolsPath(), u.cluster)
}

// exports are the lines that put the clone's tools first on PATH and set
// the cluster's admin credentials, in the person's shell.
func (u *up) exports() string {
	return fmt.Sprintf("  export PATH=%s:\"$PATH\"\n  export KUBECONFIG=%s\n  export TALOSCONFIG=%s\n", shellQuote(u.bin), shellQuote(u.kubeconfig()), shellQuote(u.talosconfig()))
}

// toolsPath puts the clone's tools first on PATH for one command, as up
// does for the programs it runs.
func (u *up) toolsPath() string { return "PATH=" + shellQuote(u.bin) + `:"$PATH"` }

// passwordCommand prints a person's generated password from its Secret, by
// the cluster's kubeconfig and the clone's kubectl.
func (u *up) passwordCommand(ns, name string) string {
	return fmt.Sprintf("%s kubectl --kubeconfig %s -n %s get secret %s -o jsonpath='{.data.password}' | base64 -d; echo", u.toolsPath(), shellQuote(u.kubeconfig()), ns, name)
}

// untrustCommand is talosvm untrust for the roots with the fingerprints
// fps, by the binary's path: it reads the trust stores alone, and needs
// neither the clone nor the cluster.
func (u *up) untrustCommand(fps []string) string {
	return shellQuote(filepath.Join(u.bin, "talosvm")) + strings.TrimPrefix(talos.UntrustCommand(u.cluster, fps), "talosvm")
}

// upCommand and downCommand are tidepool.sh up and down by its path, which
// runs in the clone wherever it is run from.
func (u *up) upCommand() string   { return u.tidepoolCommand("up") }
func (u *up) downCommand() string { return u.tidepoolCommand("down") }

func (u *up) tidepoolCommand(verb string) string {
	cmd := shellQuote(filepath.Join(u.repo, "tidepool.sh")) + " " + verb
	if u.cluster != "tidepool" {
		cmd += " -cluster " + u.cluster
	}
	return cmd
}

// ending prints where everything is, who to sign in as, and the trust step,
// which is the newcomer's to run.
func (u *up) ending(ctx context.Context) error {
	domain, err := u.output(ctx, Cmd{Dir: filepath.Join(u.repo, "holos"), Name: "cue", Args: []string{"export", ".", "-e", u.clusterPath("ingressDomain"), "--out", "text"}})
	if err != nil {
		return err
	}
	people, err := owners(u.componentDir("keycloak-realm"))
	if err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n%s is up, every Application Synced and Healthy, in %s.\n\n", u.cluster, roundDuration(u.now().Sub(u.start)))
	fmt.Fprintf(&b, "The tools this command used, and the cluster's admin credentials, in your shell:\n\n")
	fmt.Fprintf(&b, "%s\n", u.exports())
	b.WriteString(u.trustStep(ctx, domain))
	fmt.Fprintf(&b, "Then, in a browser on this machine:\n\n")
	for _, s := range []struct{ host, what string }{
		{"start", "the start page: a link to each of the cluster's services"},
		{"argocd", "Argo CD: Log in via Keycloak"},
		{"keycloak", "Keycloak"},
		{"hello", "a sample page behind the gateway"},
	} {
		fmt.Fprintf(&b, "  https://%s.%s/  %s\n", s.host, domain, s.what)
	}
	for _, p := range people {
		ns, name, _ := strings.Cut(p.Secret, "/")
		fmt.Fprintf(&b, "\nSign in as %s (%s), with the password this prints:\n\n", p.Username, p.Email)
		fmt.Fprintf(&b, "  %s\n", u.passwordCommand(ns, name))
	}
	fmt.Fprintf(&b, "\nImages for a claim go to the plain registry beside it, as %s/<claim>/<image>;\nthe demo actors run %s/%s@%s.\n", u.registry, u.registry, demoRepository, demoDigest)
	fmt.Fprint(u.out, b.String())
	return nil
}
