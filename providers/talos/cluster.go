package talos

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"go.holos.run/distro/providers/infra"
)

// DefaultKubernetesVersion is the Kubernetes release a cluster is generated
// with when its config sets no kubernetesVersion.
const DefaultKubernetesVersion = "1.37.1"

// The machine configuration patches every cluster is generated with. They
// are embedded so that gen needs no path to the repository; a cluster that
// needs a control plane patch of its own names it in ClusterOptions.
//
//go:embed patches/all.yaml patches/controlplane.yaml patches/worker.yaml
var patches embed.FS

// Cluster steps: how long gen, apply, bootstrap and labels wait.
const (
	clusterPoll = 5 * time.Second
	// clusterTries bounds each wait of bootstrap and labels, at one try
	// every clusterPoll.
	clusterTries = 120
	// joinTimeout is how long labels waits for nodes to join.
	joinTimeout = 10 * time.Minute
)

// ClusterOptions are what gen, apply, bootstrap and labels need beside the
// Runner, which the command line fills.
type ClusterOptions struct {
	// StateDir is the cluster's own state directory, outside the
	// repository: its secrets, machine configs, talosconfig and kubeconfig.
	// Directories are 0700 and files 0600.
	StateDir string
	// ConfigPath names the cluster's config file in messages.
	ConfigPath string
	// OwnPatch, when the file exists, is a control plane patch of the
	// cluster's own, applied after the shared ones, OwnWorkerPatch the
	// same for the workers, and OwnAllPatch the same for every node.
	OwnPatch       string
	OwnWorkerPatch string
	OwnAllPatch    string
	// Installer, when set, is the installer image, in place of the one gen
	// works out from the schematic the control plane booted with.
	Installer string
	// Talosctl names the talosctl Tools runs, for the refusal of one that
	// is not the cluster's version.
	Talosctl string
	// Tools runs talosctl, with TALOSCONFIG naming the talosconfig in
	// StateDir, and kubectl.
	Tools Tools
	// Sleep waits between tries. Nil is the real one.
	Sleep func(context.Context, time.Duration) error
}

func (o ClusterOptions) state(elem ...string) string {
	return filepath.Join(append([]string{o.StateDir}, elem...)...)
}

// Talosconfig and Kubeconfig are where the cluster's admin credentials are
// kept.
func (o ClusterOptions) Talosconfig() string { return o.state("talosconfig") }
func (o ClusterOptions) Kubeconfig() string  { return o.state("kubeconfig") }

func (o ClusterOptions) sleep(ctx context.Context, d time.Duration) error {
	if o.Sleep != nil {
		return o.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// node is one machine of the cluster in gen's inventory, which apply,
// bootstrap and labels read back from the state directory.
type node struct {
	Name    string `json:"name"`
	Region  string `json:"region"`
	Zone    string `json:"zone"`
	Role    string `json:"role"`
	Pool    string `json:"pool,omitempty"`
	Address string `json:"address"`
}

// prepare is what every cluster step starts with: a valid config, a talosctl
// of the cluster's Talos version, and the state directory.
func (r *Runner) prepare(ctx context.Context, o ClusterOptions) error {
	if o.Tools == nil {
		return errors.New("no kubectl and talosctl to run")
	}
	var check func(netip.Addr) error
	if r.Compute != nil {
		check = r.Compute.CheckAddress
	}
	if err := r.Config.Validate(check); err != nil {
		return err
	}
	if r.Compute != nil {
		if _, err := r.options(); err != nil {
			return err
		}
	}
	if err := CheckTalosctl(ctx, o.Tools, o.Talosctl, r.Config.TalosVersion); err != nil {
		return err
	}
	for _, dir := range []string{o.StateDir, o.state("nodes")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// CheckTalosctl refuses a talosctl that is not the cluster's Talos version,
// or that does not run, and says how to install the one that is. name is the
// program as the refusal names it.
func CheckTalosctl(ctx context.Context, tools Tools, name, version string) error {
	var have []string
	if out, err := tools.Talosctl(ctx, "version", "--client", "--short"); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			if f := strings.Fields(line); strings.Contains(line, "Talos") && len(f) >= 2 {
				have = append(have, f[1])
			}
		}
	}
	if len(have) == 1 && have[0] == version {
		return nil
	}
	got := strings.Join(have, " ")
	if got == "" {
		got = "unknown"
	}
	arch := runtime.GOARCH
	asset := "talosctl-" + runtime.GOOS + "-" + arch
	return fmt.Errorf(`%s is %s, want %s; to install it:

cd "$(mktemp -d)"
gh release download %s -R siderolabs/talos -p %s -p sha256sum.txt
grep ' %s$' sha256sum.txt | shasum -a 256 -c -
mkdir -p ~/.local/bin
install -m 0755 %s ~/.local/bin/talosctl-%s`, name, got, version, version, asset, asset, asset, version)
}

// inventory is the cluster's machines as compute lists them now. It refuses
// one a cluster cannot be built from: a machine whose address compute cannot
// tell, an unknown role, or anything but one control plane and at least one
// worker.
func (r *Runner) inventory(ctx context.Context) ([]node, error) {
	machines, err := r.Compute.List(ctx, r.Config.Cluster)
	if err != nil {
		return nil, err
	}
	nodes := []node{}
	cps, workers := 0, 0
	for _, m := range machines {
		n := node{Name: m.Name, Region: m.Region, Zone: m.Zone, Role: m.Label(LabelRole), Pool: m.Label(LabelPool)}
		if !m.Address.IsValid() {
			return nil, fmt.Errorf("%s lists %s without its address, so its config cannot be applied to it", r.Compute, m.Name)
		}
		n.Address = m.Address.String()
		switch n.Role {
		case RoleControlPlane:
			cps++
		case RoleWorker:
			workers++
		default:
			return nil, fmt.Errorf("%s lists %s with the role %q, which is neither %s nor %s", r.Compute, m.Name, n.Role, RoleControlPlane, RoleWorker)
		}
		nodes = append(nodes, n)
	}
	if cps != 1 {
		return nil, fmt.Errorf("want exactly one control plane machine in cluster %s, found %d", r.Config.Cluster, cps)
	}
	if workers < 1 {
		return nil, fmt.Errorf("want at least one worker machine in cluster %s", r.Config.Cluster)
	}
	return nodes, nil
}

// pooled refuses an inventory with a worker in no pool of the config, as it
// has when the config is another checkout's: the node would register without
// its pool's taints, and it cannot be given them afterwards.
func (r *Runner) pooled(o ClusterOptions, nodes []node) error {
	var stray []string
	for _, n := range nodes {
		if n.Role != RoleWorker {
			continue
		}
		if !slices.ContainsFunc(r.Config.Pools, func(p Pool) bool { return p.Name == n.Pool }) {
			pool := n.Pool
			if pool == "" {
				pool = "none"
			}
			stray = append(stray, fmt.Sprintf("%s (%s)", n.Name, pool))
		}
	}
	if len(stray) > 0 {
		return fmt.Errorf("workers whose pool %s does not have: %s", o.ConfigPath, strings.Join(stray, ", "))
	}
	return nil
}

// pool is the config's pool of that name.
func (c Config) pool(name string) (Pool, bool) {
	for _, p := range c.Pools {
		if p.Name == name {
			return p, true
		}
	}
	return Pool{}, false
}

// saved reads the inventory gen wrote.
func (r *Runner) saved(o ClusterOptions) ([]node, error) {
	data, err := os.ReadFile(o.state("nodes.json"))
	if errors.Is(err, os.ErrNotExist) || err == nil && len(data) == 0 {
		return nil, fmt.Errorf("no inventory; run: talosvm gen -cluster %s", r.Config.Cluster)
	}
	if err != nil {
		return nil, err
	}
	var nodes []node
	if err := json.Unmarshal(data, &nodes); err != nil {
		return nil, fmt.Errorf("%s: %w", o.state("nodes.json"), err)
	}
	return nodes, nil
}

func controlPlaneAddress(nodes []node) (string, error) {
	for _, n := range nodes {
		if n.Role == RoleControlPlane {
			return n.Address, nil
		}
	}
	return "", errors.New("the inventory has no control plane")
}

// nonEmpty reports whether path is a file that holds something.
func nonEmpty(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Size() > 0
}

// writeFile writes a file of the state directory, 0600, through a rename.
func writeFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var schematicID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// installer is the installer image for machines that install Talos to their
// disk: o.Installer, or else the one of the schematic the control plane booted
// with, so the installed system keeps the extensions and the platform. The
// schematic is read from the node, in maintenance mode or with the
// talosconfig of an earlier gen, and gen stops without it.
func (r *Runner) installer(ctx context.Context, o ClusterOptions, cp string) (string, error) {
	if o.Installer != "" {
		return o.Installer, nil
	}
	read := func(args ...string) string {
		out, err := o.Tools.Talosctl(ctx, args...)
		if err != nil {
			return ""
		}
		dec := json.NewDecoder(bytes.NewReader(out))
		for {
			var ext struct {
				Spec struct {
					Metadata struct{ Name, Version string } `json:"metadata"`
				} `json:"spec"`
			}
			if err := dec.Decode(&ext); err != nil {
				return ""
			}
			if ext.Spec.Metadata.Name == "schematic" {
				return ext.Spec.Metadata.Version
			}
		}
	}
	id := read("get", "extensions", "-n", cp, "--insecure", "-o", "json")
	if id == "" && nonEmpty(o.Talosconfig()) {
		id = read("get", "extensions", "-n", cp, "-e", cp, "-o", "json")
	}
	if !schematicID.MatchString(id) {
		return "", fmt.Errorf("cannot read the schematic from %s; set INSTALLER to the image talosvm create printed", cp)
	}
	return Image{FactoryURL: r.Factory.BaseURL, SchematicID: id, TalosVersion: r.Config.TalosVersion}.Installer(), nil
}

// keyValue is a label or taint of a pool, as the config writes it:
// key[=value] and, for a taint, :Effect.
type keyValue struct{ key, value, effect string }

func parseKeyValue(entry string, taint bool) keyValue {
	var kv keyValue
	if i := strings.LastIndexByte(entry, ':'); taint && i >= 0 {
		entry, kv.effect = entry[:i], entry[i+1:]
	}
	kv.key, kv.value, _ = strings.Cut(entry, "=")
	return kv
}

// quote is a string as a YAML double-quoted scalar, which JSON's is.
func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

// containerOmits are the kernel parameters of patches/all.yaml that a
// machine sharing its host's kernel leaves out: the neighbor table's, whose
// files a container's network namespace does not have, so Talos would fail
// on them in a loop. The parameters it keeps, inotify's and
// user.max_user_namespaces, are set on the host itself
// (providers/talos/README.md, Patches).
var containerOmits = []string{
	"net.ipv4.neigh.default.gc_thresh1",
	"net.ipv4.neigh.default.gc_thresh2",
	"net.ipv4.neigh.default.gc_thresh3",
}

// omitParams returns a patch without the lines that set the named
// parameters, and fails unless each is set once, so a change to the shared
// patch cannot leave one in unnoticed.
func omitParams(patch []byte, params []string) ([]byte, error) {
	var out []string
	found := map[string]int{}
	for _, line := range strings.SplitAfter(string(patch), "\n") {
		key, _, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && slices.Contains(params, key) {
			found[key]++
			continue
		}
		out = append(out, line)
	}
	for _, p := range params {
		if found[p] != 1 {
			return nil, fmt.Errorf("the shared patch sets %s %d times, want once", p, found[p])
		}
	}
	return []byte(strings.Join(out, "")), nil
}

// evictionDefaults are the kubelet's own hard eviction signals on Linux, but
// memory.available, which evictionHard restates: a kubelet given any
// evictionHard sets every signal it leaves out to zero.
var evictionDefaults = [][2]string{
	{"imagefs.available", "15%"},
	{"imagefs.inodesFree", "5%"},
	{"nodefs.available", "10%"},
	{"nodefs.inodesFree", "5%"},
}

// evictionThreshold is the kubelet's memory.available threshold, in MiB, of
// a machine that shares its host's kernel. Its kubelet reads the host's
// memory as its capacity, and measures memory.available as that less its own
// working set, so to evict at margin below the machine's limit the threshold
// is the host's memory less the limit, plus the margin. It refuses a host
// with less memory than the machine evicts at.
func evictionThreshold(hostMiB, limitMiB, marginMiB int) (int, error) {
	evictAt := limitMiB - marginMiB
	if hostMiB <= evictAt {
		return 0, fmt.Errorf("the host has %d MiB of memory, and a machine with a %d MiB limit and a %d MiB eviction margin evicts at %d MiB", hostMiB, limitMiB, marginMiB, evictAt)
	}
	return hostMiB - evictAt, nil
}

// nodeEviction is the memory.available threshold of a node, in MiB, from its
// group's limit and margin and the host's memory, or 0 for a node whose
// group sets no margin.
func (c Config) nodeEviction(n node, hostMiB int) (int, error) {
	limit, margin := c.ControlPlane.MemoryMiB, c.ControlPlane.EvictionMarginMiB
	if n.Role == RoleWorker {
		p, ok := c.pool(n.Pool)
		if !ok {
			return 0, fmt.Errorf("%s: its pool %q is not in the config, so its memory limit and eviction margin are unknown", n.Name, n.Pool)
		}
		limit, margin = p.MemoryMiB, p.EvictionMarginMiB
	}
	if margin == 0 {
		return 0, nil
	}
	t, err := evictionThreshold(hostMiB, limit, margin)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", n.Name, err)
	}
	return t, nil
}

// nodePatch is the machine config patch of one node. Standard topology
// labels: region and zone are where compute runs the machine, on Proxmox the
// cluster and the host. A worker also carries its pool and what the pool
// sets. A taint goes in the kubelet configuration, as registerWithTaints: a
// KubeNodeConfig taint would also have Talos keep it up with the node's own
// credentials, which may not change the node's taints. evictMiB, when it is
// not 0, is the node's memory.available hard eviction threshold, set with the
// kubelet's other default signals.
func (c Config) nodePatch(n node, evictMiB int, cp string) string {
	var b strings.Builder
	b.WriteString("apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n")
	fmt.Fprintf(&b, "  topology.kubernetes.io/region: %s\n", quote(n.Region))
	fmt.Fprintf(&b, "  topology.kubernetes.io/zone: %s\n", quote(n.Zone))
	if n.Pool != "" {
		fmt.Fprintf(&b, "  %s: %s\n", nodePoolLabel, quote(n.Pool))
	}
	pool, _ := c.pool(n.Pool)
	for _, l := range pool.Labels {
		kv := parseKeyValue(l, false)
		fmt.Fprintf(&b, "  %s: %s\n", quote(kv.key), quote(kv.value))
	}
	if len(pool.Taints) > 0 || evictMiB > 0 {
		b.WriteString("---\napiVersion: v1alpha1\nkind: KubeletConfig\nconfig:\n")
	}
	if len(pool.Taints) > 0 {
		b.WriteString("  registerWithTaints:\n")
		for _, t := range pool.Taints {
			kv := parseKeyValue(t, true)
			fmt.Fprintf(&b, "    - key: %s\n      value: %s\n      effect: %s\n", quote(kv.key), quote(kv.value), quote(kv.effect))
		}
	}
	if evictMiB > 0 {
		b.WriteString("  evictionHard:\n")
		for _, d := range evictionDefaults {
			fmt.Fprintf(&b, "    %s: %s\n", d[0], quote(d[1]))
		}
		fmt.Fprintf(&b, "    memory.available: %s\n", quote(fmt.Sprintf("%dMi", evictMiB)))
	}
	// A cluster with a named endpoint resolves it on every node from the
	// machine config, so a node that boots while the router's resolver is
	// down can still find the API server. The name maps to the control
	// plane's address.
	if c.Endpoint != nil {
		fmt.Fprintf(&b, "---\napiVersion: v1alpha1\nkind: StaticHostConfig\nname: %s\nhostnames:\n  - %s\n", quote(cp), quote(*c.Endpoint))
	}
	return b.String()
}

// Gen generates the cluster's secrets, once, and every node's machine
// config, from the machines compute lists, which talosvm create left in
// maintenance mode. It refuses an inventory a cluster cannot be built from,
// and a worker in no pool of the config, before it writes anything.
//
// Two things depend on what compute's machines are. Where they install Talos
// to a disk and upgrade in place (infra.InstallableImage), the config names
// the installer image and the disk; where they run from their image, it
// names neither, and an installer image given all the same is refused, naming
// the capability. And talosctl validates each config in the mode of the image
// kind compute states.
func (r *Runner) Gen(ctx context.Context, o ClusterOptions) error {
	if err := r.prepare(ctx, o); err != nil {
		return err
	}
	return r.gen(ctx, o)
}

func (r *Runner) gen(ctx context.Context, o ClusterOptions) error {
	c := r.Config
	mode, err := validateMode(r.Compute.ImageKind())
	if err != nil {
		return fmt.Errorf("%s: %w", r.Compute, err)
	}
	// An installer image is for machines that install Talos to a disk.
	inst, installs := r.Compute.(infra.InstallableImage)
	if o.Installer != "" && !installs {
		return &infra.LacksError{Provider: r.Compute.String(), Capability: infra.CapInstallableImage, For: "INSTALLER"}
	}
	// The cluster's own patches for every node, the control plane and the
	// workers, if it has them, committed beside its config. The platform's CUE writes nothing there:
	// the base does not reach into the Kubernetes layer (ADR 0003).
	ownPatch := func(path string) (bool, error) {
		if path == "" {
			return false, nil
		}
		fi, err := os.Stat(path)
		if err != nil {
			return false, nil
		}
		if fi.Size() == 0 {
			return false, fmt.Errorf("%s is empty", path)
		}
		return true, nil
	}
	own, err := ownPatch(o.OwnPatch)
	if err != nil {
		return err
	}
	ownWorker, err := ownPatch(o.OwnWorkerPatch)
	if err != nil {
		return err
	}
	ownAll, err := ownPatch(o.OwnAllPatch)
	if err != nil {
		return err
	}
	// A machine that shares its host's kernel runs only on a kernel its
	// Talos release can, and its kubelet's eviction threshold depends on
	// the host's memory.
	host, err := r.host(ctx)
	if err != nil {
		return err
	}
	_, shares := r.Compute.(infra.SharedKernel)

	nodes, err := r.inventory(ctx)
	if err != nil {
		return err
	}
	if err := r.pooled(o, nodes); err != nil {
		return err
	}
	// Refuse an endpoint name that does not resolve to the control plane
	// before anything is written or generated.
	if err := r.checkEndpoint(ctx, nodes); err != nil {
		return err
	}
	data, err := json.MarshalIndent(nodes, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(o.state("nodes.json"), append(data, '\n')); err != nil {
		return err
	}

	secrets := o.state("secrets.yaml")
	if !nonEmpty(secrets) {
		r.logf("generating secrets in %s", secrets)
		if _, err := o.Tools.Talosctl(ctx, "gen", "secrets", "-o", secrets); err != nil {
			return err
		}
		if err := os.Chmod(secrets, 0o600); err != nil {
			return err
		}
	}

	cp, err := controlPlaneAddress(nodes)
	if err != nil {
		return err
	}
	endpoint := cp
	if c.Endpoint != nil {
		endpoint = *c.Endpoint
	}
	endpoint = "https://" + endpoint + ":6443"
	kubernetes := DefaultKubernetesVersion
	if c.KubernetesVersion != nil {
		kubernetes = *c.KubernetesVersion
	}
	base, err := os.MkdirTemp(o.StateDir, "gen.")
	if err != nil {
		return err
	}
	defer os.RemoveAll(base)
	for _, name := range []string{"all.yaml", "controlplane.yaml", "worker.yaml"} {
		data, err := patches.ReadFile("patches/" + name)
		if err != nil {
			return err
		}
		if name == "all.yaml" && shares {
			if data, err = omitParams(data, containerOmits); err != nil {
				return err
			}
		}
		if err := os.WriteFile(filepath.Join(base, "patch-"+name), data, 0o600); err != nil {
			return err
		}
	}
	// The minor release, v1.14 of v1.14.4, which is what talosctl takes.
	minor := c.TalosVersion
	if i := strings.LastIndexByte(minor, '.'); i >= 0 {
		minor = minor[:i]
	}
	args := []string{"gen", "config", c.Cluster, endpoint,
		"--with-secrets", secrets,
		"--talos-version", minor,
		"--kubernetes-version", kubernetes,
	}
	if installs {
		image, err := r.installer(ctx, o, cp)
		if err != nil {
			return err
		}
		r.logf("endpoint %s, Kubernetes %s, installer %s", endpoint, kubernetes, image)
		args = append(args, "--install-image", image, "--install-disk", inst.InstallDisk())
	} else {
		r.logf("endpoint %s, Kubernetes %s, no installer: a machine of %s runs from its image", endpoint, kubernetes, r.Compute)
	}
	args = append(args,
		"--config-patch", "@"+filepath.Join(base, "patch-all.yaml"),
		"--config-patch-control-plane", "@"+filepath.Join(base, "patch-controlplane.yaml"),
		"--config-patch-worker", "@"+filepath.Join(base, "patch-worker.yaml"))
	if ownAll {
		args = append(args, "--config-patch", "@"+o.OwnAllPatch)
	}
	if own {
		args = append(args, "--config-patch-control-plane", "@"+o.OwnPatch)
	}
	if ownWorker {
		args = append(args, "--config-patch-worker", "@"+o.OwnWorkerPatch)
	}
	// The cluster's private root, once talosvm trust has read it from the
	// running cluster, so that an apply of these configs keeps it on the
	// nodes. It is not committed: the root is minted in the cluster.
	if trusted := o.state(trustedRootsFile); nonEmpty(trusted) {
		fp, err := trustedRootsFingerprint(trusted)
		if err != nil {
			return err
		}
		r.logf("every node takes the private root in %s, sha256 %s; after a rebuild or a new root, run: talosvm trust -cluster %s", trusted, fp, c.Cluster)
		args = append(args, "--config-patch", "@"+trusted)
	}
	args = append(args, "--output", base, "--force")
	if _, err := o.Tools.Talosctl(ctx, args...); err != nil {
		return err
	}

	// talosctl stays on the address, so it works when the endpoint's name
	// does not resolve.
	generated := filepath.Join(base, "talosconfig")
	for _, what := range []string{"endpoint", "node"} {
		if _, err := o.Tools.Talosctl(ctx, "--talosconfig", generated, "config", what, cp); err != nil {
			return err
		}
	}
	if err := os.Chmod(generated, 0o600); err != nil {
		return err
	}
	if err := os.Rename(generated, o.Talosconfig()); err != nil {
		return err
	}

	for _, n := range nodes {
		patch, config := o.state("nodes", n.Name+".patch.yaml"), o.state("nodes", n.Name+".yaml")
		evict := 0
		if shares {
			if evict, err = c.nodeEviction(n, host.MemoryMiB); err != nil {
				return err
			}
			if evict > 0 {
				r.logf("%s: evicts when less than %d MiB of the host's %d MiB is available, at %d MiB used, its limit less its margin", n.Name, evict, host.MemoryMiB, host.MemoryMiB-evict)
			}
		}
		if err := os.WriteFile(patch, []byte(c.nodePatch(n, evict, cp)), 0o600); err != nil {
			return err
		}
		if _, err := o.Tools.Talosctl(ctx, "machineconfig", "patch", filepath.Join(base, n.Role+".yaml"),
			"--patch", "@"+patch, "--output", config); err != nil {
			return err
		}
		if err := os.Chmod(config, 0o600); err != nil {
			return err
		}
		if _, err := o.Tools.Talosctl(ctx, "validate", "--mode", mode, "--config", config); err != nil {
			return err
		}
		r.logf("wrote %s", config)
	}
	return nil
}

// Apply applies each node's config. The first apply goes to nodes in
// maintenance mode without credentials, carrying the cluster's CA keys, so the
// configs go only to the machines this cluster has now: an inventory that has
// drifted since gen, such as another cluster's machines now holding these
// addresses, is refused.
func (r *Runner) Apply(ctx context.Context, o ClusterOptions) error {
	if err := r.prepare(ctx, o); err != nil {
		return err
	}
	return r.apply(ctx, o)
}

func (r *Runner) apply(ctx context.Context, o ClusterOptions) error {
	cluster := r.Config.Cluster
	nodes, err := r.saved(o)
	if err != nil {
		return err
	}
	now, err := r.inventory(ctx)
	if err != nil {
		return err
	}
	where := func(nodes []node) []string {
		var out []string
		for _, n := range nodes {
			out = append(out, n.Name+" "+n.Address)
		}
		sort.Strings(out)
		return out
	}
	if !slices.Equal(where(nodes), where(now)) {
		return fmt.Errorf("cluster %s's machines changed since gen; run: talosvm gen -cluster %s", cluster, cluster)
	}
	_, installs := r.Compute.(infra.InstallableImage)
	for _, n := range nodes {
		config := o.state("nodes", n.Name+".yaml")
		if !nonEmpty(config) {
			return fmt.Errorf("no config for %s; run: talosvm gen -cluster %s", n.Name, cluster)
		}
		// A node in maintenance mode answers without credentials and takes
		// its first config, which on a machine with an installable image
		// installs Talos to its disk; a configured node takes the update in
		// place.
		var out []byte
		if _, err := o.Tools.Talosctl(ctx, "get", "machinestatus", "-n", n.Address, "--insecure"); err == nil {
			if installs {
				r.logf("%s (%s): maintenance mode, installing", n.Name, n.Address)
			} else {
				r.logf("%s (%s): maintenance mode, configuring", n.Name, n.Address)
			}
			out, err = o.Tools.Talosctl(ctx, "apply-config", "-n", n.Address, "--insecure", "--file", config)
			if err != nil {
				return err
			}
		} else {
			r.logf("%s (%s): configured, applying", n.Name, n.Address)
			out, err = o.Tools.Talosctl(ctx, "apply-config", "-n", n.Address, "-e", n.Address, "--file", config)
			if err != nil {
				return err
			}
		}
		if text := strings.TrimSpace(string(out)); text != "" {
			r.logf("%s", text)
		}
	}
	return nil
}

// toolOutput is what a failed tool wrote, for the errors bootstrap tells
// apart.
func toolOutput(err error) string {
	var te *toolError
	if errors.As(err, &te) {
		return strings.TrimSpace(te.stderr)
	}
	return err.Error()
}

var bootstrapRetry = regexp.MustCompile(`not available yet|Unavailable|connection refused|deadline`)

// Bootstrap bootstraps etcd on the control plane and writes the admin
// kubeconfig. It needs no compute: it reads gen's inventory.
func (r *Runner) Bootstrap(ctx context.Context, o ClusterOptions) error {
	if err := r.prepare(ctx, o); err != nil {
		return err
	}
	return r.bootstrap(ctx, o)
}

func (r *Runner) bootstrap(ctx context.Context, o ClusterOptions) error {
	nodes, err := r.saved(o)
	if err != nil {
		return err
	}
	cp, err := controlPlaneAddress(nodes)
	if err != nil {
		return err
	}
	// try runs step until it says done, at most clusterTries times.
	try := func(step func() (done bool, err error), gaveUp func() error) error {
		for i := 1; ; i++ {
			done, err := step()
			if err != nil || done {
				return err
			}
			if i >= clusterTries {
				return gaveUp()
			}
			if err := o.sleep(ctx, clusterPoll); err != nil {
				return err
			}
		}
	}

	r.logf("waiting for the Talos API on %s", cp)
	if err := try(func() (bool, error) {
		_, err := o.Tools.Talosctl(ctx, "version", "-n", cp)
		return err == nil, nil
	}, func() error { return fmt.Errorf("Talos API on %s did not come up", cp) }); err != nil {
		return err
	}
	// The API answers while Talos is still installing and rebooting, and
	// bootstrap says "not available yet" until etcd waits for it. It refuses
	// a second time with AlreadyExists, which is success here.
	var last string
	if err := try(func() (bool, error) {
		_, err := o.Tools.Talosctl(ctx, "bootstrap", "-n", cp)
		if err == nil {
			return true, nil
		}
		last = toolOutput(err)
		if strings.Contains(last, "AlreadyExists") {
			r.logf("etcd already bootstrapped")
			return true, nil
		}
		if !bootstrapRetry.MatchString(last) {
			return false, fmt.Errorf("bootstrap: %s", last)
		}
		return false, nil
	}, func() error { return fmt.Errorf("bootstrap: %s", last) }); err != nil {
		return err
	}
	r.logf("waiting for the Kubernetes API on %s", cp)
	if err := try(func() (bool, error) {
		if _, err := o.Tools.Talosctl(ctx, "kubeconfig", o.Kubeconfig(), "-n", cp, "--force"); err != nil {
			return false, nil
		}
		_, err := o.Tools.Kubectl(ctx, "--kubeconfig", o.Kubeconfig(), "get", "--raw", "/readyz")
		return err == nil, nil
	}, func() error { return fmt.Errorf("Kubernetes API on %s did not come up", cp) }); err != nil {
		return err
	}
	if err := os.Chmod(o.Kubeconfig(), 0o600); err != nil {
		return err
	}
	r.logf("export TALOSCONFIG=%s KUBECONFIG=%s", o.Talosconfig(), o.Kubeconfig())
	return nil
}

// labelled is a node that a pool's adminLabels are for.
type labelled struct {
	node
	labels map[string]string
}

// pairs is the labels of want that have does not hold with that value, as
// key=value in key order.
func pairs(want, have map[string]string) []string {
	var out []string
	for k, v := range want {
		if got, ok := have[k]; !ok || got != v {
			out = append(out, k+"="+v)
		}
	}
	sort.Strings(out)
	return out
}

// joinedNode is a Kubernetes node that has an address yet.
type joinedNode struct {
	labels    map[string]string
	addresses []string
}

// Labels sets the adminLabels of each pool on the pool's nodes, as the
// cluster's admin, since no node may set them on itself. A node that registers
// again comes back without them, and this sets them again. It removes none. A
// node that has not joined after ten minutes does not keep the others from
// theirs, and fails the run at the end. It needs no compute: it reads gen's
// inventory.
func (r *Runner) Labels(ctx context.Context, o ClusterOptions) error {
	if err := r.prepare(ctx, o); err != nil {
		return err
	}
	return r.labels(ctx, o)
}

func (r *Runner) labels(ctx context.Context, o ClusterOptions) error {
	c := r.Config
	nodes, err := r.saved(o)
	if err != nil {
		return err
	}
	if err := r.pooled(o, nodes); err != nil {
		return err
	}
	var short []string
	for _, p := range c.Pools {
		if len(p.AdminLabels) == 0 {
			continue
		}
		have := 0
		for _, n := range nodes {
			if n.Pool == p.Name {
				have++
			}
		}
		if have < p.Count {
			short = append(short, p.Name)
		}
	}
	if len(short) > 0 {
		return fmt.Errorf("the inventory lacks nodes of pool %s; run: talosvm gen -cluster %s", strings.Join(short, ", "), c.Cluster)
	}
	var want []labelled
	for _, n := range nodes {
		p, _ := c.pool(n.Pool)
		if len(p.AdminLabels) == 0 {
			continue
		}
		l := labelled{node: n, labels: map[string]string{}}
		for _, e := range p.AdminLabels {
			kv := parseKeyValue(e, false)
			l.labels[kv.key] = kv.value
		}
		want = append(want, l)
	}
	if len(want) == 0 {
		r.logf("no pool sets adminLabels")
		return nil
	}
	if !nonEmpty(o.Kubeconfig()) {
		return fmt.Errorf("no kubeconfig; run: talosvm bootstrap -cluster %s", c.Cluster)
	}

	// kube is kubectl as this cluster's admin, whatever KUBECONFIG says.
	kube := func(args ...string) ([]byte, error) {
		return o.Tools.Kubectl(ctx, append([]string{"--kubeconfig", o.Kubeconfig(), kubectlTimeout}, args...)...)
	}
	// joined is the nodes that have an address yet, by name.
	joined := func() (map[string]joinedNode, error) {
		out, err := kube("get", "nodes", "-o", "json")
		if err != nil {
			return nil, err
		}
		var list kubeList[kubeNode]
		if err := json.Unmarshal(out, &list); err != nil {
			return nil, err
		}
		have := map[string]joinedNode{}
		for _, n := range list.Items {
			j := joinedNode{labels: n.Metadata.Labels}
			for _, a := range n.Status.Addresses {
				if a.Type == "InternalIP" {
					j.addresses = append(j.addresses, a.Address)
				}
			}
			if len(j.addresses) > 0 {
				have[n.Metadata.Name] = j
			}
		}
		return have, nil
	}
	missing := func(have map[string]joinedNode) []string {
		var out []string
		for _, n := range want {
			if _, ok := have[n.Name]; !ok {
				out = append(out, n.Name)
			}
		}
		return out
	}

	var have map[string]joinedNode
	end := time.Now().Add(joinTimeout)
	for i := 1; i <= clusterTries; i++ {
		if have, err = joined(); err != nil {
			have = map[string]joinedNode{}
		}
		left := missing(have)
		if len(left) == 0 || !time.Now().Before(end) {
			break
		}
		if i == 1 {
			r.logf("waiting for nodes to join: %s", strings.Join(left, ", "))
		}
		if i < clusterTries {
			if err := o.sleep(ctx, clusterPoll); err != nil {
				return err
			}
		}
	}

	// A node of this name at another address is not the machine gen found,
	// so the kubeconfig may be another cluster's: nothing is labelled.
	var other []string
	for _, n := range want {
		if j, ok := have[n.Name]; ok && !slices.Contains(j.addresses, n.Address) {
			other = append(other, fmt.Sprintf("%s is at %s, not %s", n.Name, strings.Join(j.addresses, " "), n.Address))
		}
	}
	if len(other) > 0 {
		return fmt.Errorf("%s; run: talosvm gen -cluster %s, if this is the right cluster", strings.Join(other, ", "), c.Cluster)
	}

	for _, n := range want {
		j, ok := have[n.Name]
		if !ok {
			continue
		}
		set := pairs(n.labels, j.labels)
		if len(set) == 0 {
			continue
		}
		r.logf("%s: setting %s", n.Name, strings.Join(set, " "))
		if _, err := kube(append([]string{"label", "node", n.Name, "--overwrite"}, set...)...); err != nil {
			r.logf("%s: kubectl label failed", n.Name)
		}
	}

	// What counts is what the API server has now.
	if have, err = joined(); err != nil {
		return fmt.Errorf("cannot read the nodes back: %w", err)
	}
	var left []string
	for _, name := range missing(have) {
		left = append(left, name+" has not joined")
	}
	for _, n := range want {
		if j, ok := have[n.Name]; ok {
			if lacks := pairs(n.labels, j.labels); len(lacks) > 0 {
				left = append(left, n.Name+" lacks "+strings.Join(lacks, " "))
			}
		}
	}
	if len(left) > 0 {
		for _, l := range left {
			r.logf("%s", l)
		}
		return fmt.Errorf("nodes are without their admin labels; run: talosvm labels -cluster %s", c.Cluster)
	}
	var has []string
	for _, n := range want {
		has = append(has, n.Name+" has "+strings.Join(pairs(n.labels, nil), " "))
	}
	r.logf("admin labels: %s", strings.Join(has, ", "))
	return nil
}

// Up is gen, apply, bootstrap and labels, in that order: it turns the
// machines talosvm create made into a cluster.
func (r *Runner) Up(ctx context.Context, o ClusterOptions) error {
	if err := r.prepare(ctx, o); err != nil {
		return err
	}
	for _, step := range []func(context.Context, ClusterOptions) error{r.gen, r.apply, r.bootstrap, r.labels} {
		if err := step(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

// NodeNameserver is the LAN resolver the nodes use, the router's dnsmasq
// (providers/proxmox/README.md, DNS). It is the nameserver default of the
// Proxmox provider's config. The check uses it for every provider, so a
// cluster whose nodes use another nameserver, and a run off the LAN, are
// refused.
const NodeNameserver = "192.168.2.1"

// Resolver answers a DNS name as a list of addresses from one nameserver, as
// host:port or an address alone, or from the local resolver when server is
// empty. A name with no answer is an error or an empty list.
type Resolver func(ctx context.Context, server, name string) ([]netip.Addr, error)

func netResolve(ctx context.Context, server, name string) ([]netip.Addr, error) {
	res := net.DefaultResolver
	if server != "" {
		if _, _, err := net.SplitHostPort(server); err != nil {
			server = net.JoinHostPort(server, "53")
		}
		res = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server)
		}}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return res.LookupNetIP(ctx, "ip4", name)
}

// checkEndpoint refuses an endpoint name that the nodes' nameserver or the
// local resolver does not answer with the control plane's address. A router
// without a line for the name answers it from the cluster's wildcard line
// with the Gateway address, where nothing listens on 6443, and bring-up then
// waits on /readyz and blames the control plane. It does nothing when the
// config sets no endpoint.
func (r *Runner) checkEndpoint(ctx context.Context, nodes []node) error {
	if r.Config.Endpoint == nil {
		return nil
	}
	name := *r.Config.Endpoint
	cp, err := controlPlaneAddress(nodes)
	if err != nil {
		return err
	}
	want, err := netip.ParseAddr(cp)
	if err != nil {
		return fmt.Errorf("the control plane address %q: %w", cp, err)
	}
	resolve := r.Resolve
	if resolve == nil {
		resolve = netResolve
	}
	var bad []string
	for _, who := range []struct{ label, server string }{
		{"the nodes' nameserver " + NodeNameserver, NodeNameserver},
		{"the local resolver", ""},
	} {
		got, err := resolve(ctx, who.server, name)
		var as []string
		found := false
		for _, a := range got {
			// The Go resolver gives an /etc/hosts answer as an IPv4-mapped
			// IPv6 address, which is not equal to the plain IPv4 one.
			a = a.Unmap()
			as = append(as, a.String())
			found = found || a == want
		}
		switch {
		case err != nil:
			bad = append(bad, fmt.Sprintf("%s gives no answer: %v", who.label, err))
		case len(got) == 0:
			bad = append(bad, who.label+" gives no answer")
		case !found:
			bad = append(bad, fmt.Sprintf("%s answers %s", who.label, strings.Join(as, ", ")))
		}
	}
	if len(bad) == 0 {
		return nil
	}
	return fmt.Errorf("endpoint %s must resolve to the control plane address %s, and does not: %s. "+
		"Add this line to the router's dnsmasq (the DNS section of providers/proxmox/README.md): address=/%s/%s",
		name, cp, strings.Join(bad, "; "), name, cp)
}
