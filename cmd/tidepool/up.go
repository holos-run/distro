package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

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
		Count int `json:"count"`
	} `json:"controlPlane"`
	Pools []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"pools"`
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

	x        Exec
	out      io.Writer
	getenv   func(string) string
	lookPath func(string) (string, error)
	docker   func() (dockerHost, error)
	http     *http.Client
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error
	poll     time.Duration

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
		http: &http.Client{Timeout: 30 * time.Second}, now: time.Now, sleep: sleepCtx, poll: 10 * time.Second}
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
	u.x = osExec{dir: repo, out: stdout, err: stderr, env: []string{
		"PATH=" + path,
		"KUBECONFIG=" + u.kubeconfig(),
		"TALOSCONFIG=" + u.talosconfig(),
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

func (u *up) kubeconfig() string  { return filepath.Join(u.stateDir, "kubeconfig") }
func (u *up) talosconfig() string { return filepath.Join(u.stateDir, "talosconfig") }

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
		{"the programs this command runs", u.build},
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
		fixes = append(fixes, fmt.Sprintf("holos, cue, helm, kubectl or the Substrate submodule (%v):\n    holos/tools.sh", strings.TrimPrefix(err.Error(), filepath.Join(u.repo, "holos")+"/")))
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
		return fmt.Errorf("%d missing; install them and run tidepool.sh up again", len(fixes))
	}
	u.logf("holos, cue, helm, kubectl, the Substrate submodule, %s, git, docker and buildx are here", u.talosctl)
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
// plain-registry from this module, and ate-setup and kubectl-ate from the
// Substrate submodule at the cluster's pin, early, since the key pools are
// due within ten minutes of their namespaces' sync.
func (u *up) build(ctx context.Context) error {
	commit, err := u.output(ctx, Cmd{Dir: filepath.Join(u.repo, "holos"), Name: "cue", Args: []string{"export", ".", "-e", "clusters." + u.cluster + ".pins.substrate.commit", "--out", "text"}})
	if err != nil {
		return fmt.Errorf("the cluster's Substrate pin: %w", err)
	}
	sub := filepath.Join(u.repo, "holos", "vendor", "substrate-"+commit)
	u.talosvm = filepath.Join(u.bin, "talosvm")
	u.plainRegistry = filepath.Join(u.bin, "plain-registry")
	u.ateSetup = filepath.Join(u.bin, "ate-setup-"+commit)
	u.kubectlATE = filepath.Join(u.bin, "kubectl-ate-"+commit)
	for _, b := range []struct{ dir, out, pkg string }{
		{u.repo, u.talosvm, "./providers/talos/cmd/talosvm"},
		{u.repo, u.plainRegistry, "./providers/plainregistry/cmd/plain-registry"},
		{sub, u.ateSetup, "./cmd/ate-setup"},
		{sub, u.kubectlATE, "./cmd/kubectl-ate"},
	} {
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
// create does only for what is missing or stopped.
func (u *up) machines(ctx context.Context) error {
	return u.x.Run(ctx, Cmd{Name: u.talosvm, Args: []string{"create", "-cluster", u.cluster}})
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
	out, err := u.x.Output(ctx, Cmd{Name: u.talosvm, Args: []string{"list", "-cluster", u.cluster, "-json"}})
	if err != nil {
		return err
	}
	var machines []struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	}
	if err := json.Unmarshal(out, &machines); err != nil {
		return fmt.Errorf("talosvm list: %w", err)
	}
	if len(machines) != u.cfg.nodes() {
		return fmt.Errorf("talosvm list shows %d machines, want %d", len(machines), u.cfg.nodes())
	}
	for _, m := range machines {
		if err := u.until(ctx, 5*time.Minute, m.Name+" to answer the Talos API", func() (bool, string) {
			if _, err := u.x.Output(ctx, Cmd{Name: u.talosctl, Args: []string{"get", "machinestatus", "-n", m.Address, "--insecure"}}); err == nil {
				return true, "maintenance mode"
			}
			if _, err := os.Stat(u.talosconfig()); err == nil {
				if _, err := u.x.Output(ctx, Cmd{Name: u.talosctl, Args: []string{"--talosconfig", u.talosconfig(), "-n", m.Address, "-e", m.Address, "version"}}); err == nil {
					return true, "configured"
				}
			}
			return false, ""
		}); err != nil {
			return err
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
	apply := func(paths ...string) error {
		args := []string{"apply", "--server-side", "--field-manager=argocd-controller"}
		for _, p := range paths {
			args = append(args, "-f", p)
		}
		return u.x.Run(ctx, u.kubectl(args...))
	}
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
	// The namespace first: kubectl applies a directory's files in name order.
	if err := apply(filepath.Join(d("argocd"), "namespace-argocd.yaml")); err != nil {
		return err
	}
	if err := apply(d("argocd")); err != nil {
		return err
	}
	if err := u.x.Run(ctx, u.kubectl("wait", "--for=condition=Established", "--timeout=5m", "crd/applications.argoproj.io", "crd/appprojects.argoproj.io")); err != nil {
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
	synced                  map[string]time.Time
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
	for _, w := range wanted {
		if w.Name == "substrate" {
			hs.needKeyPools = true
		}
	}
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
					return nil
				}
				if last != "done" || now.Sub(lastSaid) >= time.Minute {
					u.logf("[%s] every Application is Synced and Healthy; still to do: %s", at, strings.Join(pending, ", "))
					last, lastSaid = "done", now
				}
			}
		}
		if u.now().Sub(start) > u.timeout {
			if pending := hs.pending(); apps != nil && summarize(wanted, apps).done() && len(pending) > 0 {
				return fmt.Errorf("every Application is Synced and Healthy, but after %s %s still failed (see above); run tidepool.sh up again to try them again", roundDuration(u.timeout), strings.Join(pending, ", "))
			}
			return fmt.Errorf("not every Application was Synced and Healthy after %s; run tidepool.sh up again to carry on waiting, and see holos/README.md, Bootstrap Argo CD", roundDuration(u.timeout))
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
	spaces, err := names("get", "atespaces")
	if err != nil {
		return err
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

// ending prints where everything is, who to sign in as, and the trust step,
// which is the newcomer's to run.
func (u *up) ending(ctx context.Context) error {
	domain, err := u.output(ctx, Cmd{Dir: filepath.Join(u.repo, "holos"), Name: "cue", Args: []string{"export", ".", "-e", "clusters." + u.cluster + ".ingressDomain", "--out", "text"}})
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
	fmt.Fprintf(&b, "  export PATH=%s:$PATH\n  export KUBECONFIG=%s\n  export TALOSCONFIG=%s\n\n", u.bin, u.kubeconfig(), u.talosconfig())
	fmt.Fprintf(&b, "Trust its private root and name its platform hosts on this machine, once, by\nrunning this and then the commands it prints, which need sudo:\n\n")
	fmt.Fprintf(&b, "  talosvm root -cluster %s\n\n", u.cluster)
	fmt.Fprintf(&b, "Then, in a browser on this machine:\n\n")
	for _, s := range []struct{ host, what string }{
		{"argocd", "Argo CD: Log in via Keycloak"},
		{"keycloak", "Keycloak"},
		{"hello", "a sample page behind the gateway"},
	} {
		fmt.Fprintf(&b, "  https://%s.%s/  %s\n", s.host, domain, s.what)
	}
	for _, p := range people {
		ns, name, _ := strings.Cut(p.Secret, "/")
		fmt.Fprintf(&b, "\nSign in as %s (%s), with the password this prints:\n\n", p.Username, p.Email)
		fmt.Fprintf(&b, "  kubectl -n %s get secret %s -o jsonpath='{.data.password}' | base64 -d; echo\n", ns, name)
	}
	fmt.Fprintf(&b, "\nImages for a claim go to the plain registry beside it, as %s/<claim>/<image>;\nthe demo actors run %s/%s@%s.\n", u.registry, u.registry, demoRepository, demoDigest)
	fmt.Fprint(u.out, b.String())
	return nil
}
