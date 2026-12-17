// Command talosvm creates, lists, resizes, restarts and destroys the Talos
// machines of one cluster, which on Proxmox VE are VMs, and turns them into a
// Talos Kubernetes cluster.
//
//	go run ./providers/talos/cmd/talosvm create    -cluster <name> [-site-dir dir] [-config file] [-workers n] [-first-address a] [-snippets-dir dir] [-dry-run]
//	go run ./providers/talos/cmd/talosvm list      -cluster <name> [-site-dir dir] [-config file] [-json]
//	go run ./providers/talos/cmd/talosvm gen       -cluster <name> [-config file]
//	go run ./providers/talos/cmd/talosvm apply     -cluster <name> [-config file]
//	go run ./providers/talos/cmd/talosvm bootstrap -cluster <name> [-config file]
//	go run ./providers/talos/cmd/talosvm labels    -cluster <name> [-config file]
//	go run ./providers/talos/cmd/talosvm up        -cluster <name> [-config file]
//	go run ./providers/talos/cmd/talosvm trust     -cluster <name> [-config file]
//	go run ./providers/talos/cmd/talosvm root      -cluster <name> [-config file] [-out file]
//	go run ./providers/talos/cmd/talosvm untrust   -cluster <name> -sha256 <fingerprint>[,<fingerprint>...]
//	go run ./providers/talos/cmd/talosvm resize    -cluster <name> [-config file] [-workers n] [-nodes a,b] [-shrink] [-dry-run]
//	go run ./providers/talos/cmd/talosvm restart   -cluster <name> [-config file] [-mode reboot|power-cycle] [-nodes a,b] [-timeout 15m] [-dry-run]
//	go run ./providers/talos/cmd/talosvm mesh      -cluster <name> [-repair] [-kubeconfig file]
//	go run ./providers/talos/cmd/talosvm destroy   -cluster <name> [-config file] [-yes]
//	go run ./providers/talos/cmd/talosvm check     [-cluster <name>] [-config file]
//
// It is the one place that wires the two layers together: the Talos layer,
// providers/talos, decides what the machines are, and a compute provider makes
// them through the infra.Compute contract and the optional capabilities beside
// it, each of which the Talos layer asserts where it needs one. The provider is
// the config's: the Proxmox provider, providers/proxmox, whose machines are
// VMs, or the Docker provider, providers/docker, whose machines are Talos
// containers on the machine talosvm runs on.
//
// The VMs boot an Image Factory nocloud ISO carrying the qemu-guest-agent,
// gvisor and kata-containers extensions, take a static /32 address from a
// cloud-init network snippet the Proxmox provider renders, and wait in Talos
// maintenance mode. The snippets are files written into the garage NFS
// export, mounted at -snippets-dir on the machine that runs talosvm (default
// /mnt/pve/<snippetStorage>/snippets, the path Proxmox mounts it at), because
// the Proxmox API cannot upload them. See providers/talos/README.md and
// providers/proxmox/README.md.
//
// gen, apply, bootstrap and labels, or up for all four, turn those machines
// into a cluster with talosctl and the patches in providers/talos/patches:
// gen writes the cluster's secrets, once, and every node's machine config;
// apply applies each node's config; bootstrap bootstraps etcd and writes the
// admin kubeconfig; labels sets each pool's adminLabels on its nodes. Once the
// platform has minted the cluster's private root, trust patches it onto every
// node as a TrustedRootsConfig, which gen keeps from then on, and root writes
// it to a file and prints, without running them, the commands that trust it
// on this machine and the /etc/hosts line that names the platform. root
// refuses while an older root of the cluster is still trusted here, and names
// the untrust command, which reads this machine's trust stores and prints,
// without running them, the commands that remove the roots it names by their
// SHA-256 fingerprints. The
// cluster's Talos version is talosVersion in its committed config, for the
// client check, the machine configs and the installer tag. The client is
// $TALOSCTL when it is set, else talosctl-<version> on PATH, else talosctl,
// and it must be that version; the refusal prints how to install it.
// $INSTALLER, when set, is the installer image, in place of the one gen reads
// from the schematic the control plane booted with. Secrets, machine configs,
// talosconfig and kubeconfig live outside the repository in
// $HOLOS_TALOS_DIR/<cluster> (default ~/.config/holos/talos), directories 0700
// and files 0600. bootstrap and labels read gen's inventory there and need no
// Proxmox credentials.
//
// A cluster's config is its talosvm.json. A site's clusters are in its site
// directory, which -site-dir names, or else HOLOS_SITE_DIR: the directory
// holds network.json, the site's node network, and
// clusters/<cluster>/talosvm.json for each cluster. -cluster finds a cluster's
// file there, and otherwise at providers/talos/clusters/<cluster>/talosvm.json
// from the repository root, wherever under the repository the program runs,
// which is where the distro's own clusters, such as tidepool, are. -config
// names another file instead. create, resize and the cluster steps refuse a
// cluster with no file, since building from the defaults would put a mistyped
// name at another cluster's addresses. list, restart and destroy use the file
// when it is there and go on without it, with a warning that names
// -site-dir, since they act on a cluster's machines by name. A cluster that needs a patch of its
// own puts it beside its config, as all.yaml for every node,
// controlplane.yaml or worker.yaml, as tidepool's registry mirror and kubelet
// reservations are.
//
// The node network of a Proxmox cluster is its site's: network.json in the
// site directory gives the node subnet, its gateway, the nodes' nameserver and
// the reserved ranges no node may take, and every command that builds or
// restarts a Proxmox cluster refuses to run without it. The addresses of every
// cluster in the site directory are checked against it, and against each
// other, before create, resize and the cluster steps. A Docker cluster's
// network is its own file's subnet, and needs no site directory.
//
// A config may name its compute provider, "provider": "proxmox", the default,
// or "docker", as tidepool's does. The Docker provider reaches the Docker
// daemon at $DOCKER_HOST, which must be a unix:// socket of this machine, or
// else /var/run/docker.sock, and takes its network's subnet from the config's
// subnet key. It lacks resize with a power cycle, so resize and restart -mode
// power-cycle refuse it, naming the capability, and Talos refuses a reboot in
// a container, so restart -mode reboot refuses it too; destroy prints the calls it
// would send, and -yes sends them, as on Proxmox. See
// providers/docker/README.md.
//
// resize sets the cores and memory of the cluster's existing VMs to the sizes
// the config gives them, with PUT /nodes/{node}/qemu/{vmid}/config. Proxmox
// holds the change to a running VM as pending until the VM is stopped and
// started, so resize ends by printing the restart -mode power-cycle command
// that applies it. It refuses to shrink a VM without -shrink, so a config that
// has fallen behind the VMs cannot take memory from a running cluster.
//
// restart restarts the cluster's workers one at a time, or the nodes -nodes
// names: it cordons each, reboots Talos (-mode reboot, the default) or shuts
// the VM down and starts it through Proxmox (-mode power-cycle, which a
// changed VM config such as new memory needs), waits until the node is back
// and Ready with its Cilium and ztunnel pods, uncordons it, deletes the
// Failed pods the restart left on it, checks that the node's ztunnel holds
// every pod of the mesh there, evicting each pod outside the mesh that its
// controller makes again, and waits until every Deployment and StatefulSet that had
// a pod there is available again before the next node. It drives kubectl and
// talosctl, which act with the kubeconfig and talosconfig KUBECONFIG and
// TALOSCONFIG name.
//
// mesh is that check on every node, for a reboot restart did not drive, such
// as the hosts' power coming back: each pod Istio's ambient mesh enrols must
// be held by its node's ztunnel, read through kubectl port-forward. It names
// each pod outside the mesh and exits 1. With -repair it evicts, one at a
// time and at most -max-repairs, each one whose controller makes it again,
// waiting for its workload to be available before the next, and exits 1 for
// a pod it left or a node it could not judge. It evicts nothing on a node
// whose ztunnel holds no pod or not half the node's pods of the mesh. It needs no Proxmox credentials: it reads the cluster's admin
// kubeconfig, $HOLOS_TALOS_DIR/<cluster>/kubeconfig, or -kubeconfig.
//
// The Proxmox endpoint and API token come from the environment, never from
// the config file or a flag, so the secret stays out of shell history and out
// of git:
//
//	PROXMOX_URL           https://<proxmox host>:8006
//	PROXMOX_TOKEN_ID      holos@pve!distro
//	PROXMOX_TOKEN_SECRET  the token's secret
package main

import (
	"context"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"time"

	"go.holos.run/distro/providers/docker"
	"go.holos.run/distro/providers/infra"
	"go.holos.run/distro/providers/proxmox"
	"go.holos.run/distro/providers/talos"
)

const usage = `usage: talosvm <command> [flags]

commands:
  create     create and start the machines the config asks for that do not exist yet
  list       list this cluster's machines, their addresses and where they run
  gen        generate the cluster's secrets, once, and every node's machine config
  apply      apply each node's machine config
  bootstrap  bootstrap etcd and write the admin kubeconfig
  labels     set each pool's adminLabels on its nodes
  up         gen, apply, bootstrap, labels
  trust      give every node the cluster's private root, once the platform has minted it
  root       write the cluster's private root to a file and print how to trust it here
  untrust    print how to stop trusting a root of the cluster here, named by its fingerprint
  resize     set the cores and memory of this cluster's VMs to the config's sizes
  restart    restart the workers, or -nodes, one at a time, and wait for each to be back
  mesh       name, or with -repair evict, the pods outside Istio's ambient mesh
  destroy    print, or with -yes send, the calls that delete this cluster's machines
  check      check the Proxmox API token, or with -cluster a Docker cluster's host

Run talosvm <command> -h for the flags of one command.
`

// workersUsage describes -workers, which create and resize share, so that
// resize sees the same pool as the create that made the cluster.
const workersUsage = "worker count of the first pool; overrides the config"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv)
	stop()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "talosvm:", err)
		os.Exit(1)
	}
}

// TalosConfig, ProxmoxConfig and DockerConfig are the parts of the config
// file: the cluster's shape, which the Talos layer reads, and each provider's
// settings. They are aliases so that config can embed them, which keeps the
// file's keys flat, as they were before the split.
type (
	TalosConfig   = talos.Config
	ProxmoxConfig = proxmox.Config
	DockerConfig  = docker.Config
)

// config is the config file.
type config struct {
	// Provider names the compute provider that makes the cluster's machines:
	// proxmox, which a file that leaves it out means, or docker, Talos
	// containers on one machine's Docker, which tidepool names. A file sets
	// the settings of its own provider alone.
	Provider string `json:"provider,omitempty"`
	TalosConfig
	ProxmoxConfig
	DockerConfig
}

// Providers talosvm knows by name.
const (
	providerProxmox = "proxmox"
	providerDocker  = "docker"
)

// docker reports whether the config names the Docker provider.
func (c config) docker() bool { return c.Provider == providerDocker }

// checkProvider refuses a config whose provider talosvm does not know, and
// one that sets another provider's settings, which its own would ignore.
func (c config) checkProvider(path string) error {
	where := path
	if where == "" {
		where = "the config"
	}
	switch c.Provider {
	case "", providerProxmox:
		if c.DockerConfig != (docker.Config{}) {
			return fmt.Errorf("%s sets subnet, a setting of the Docker provider, and its provider is Proxmox", where)
		}
		return nil
	case providerDocker:
		if !reflect.DeepEqual(c.ProxmoxConfig, proxmox.Default()) {
			return fmt.Errorf("%s names provider %q and sets Proxmox's settings (nodes, the storages, diskSSD or searchDomain), which Docker has no use for", where, c.Provider)
		}
		return nil
	default:
		return fmt.Errorf("%s: provider %q: want %s or %s", where, c.Provider, providerProxmox, providerDocker)
	}
}

// validate checks the config of a command that builds from it, by its
// provider's rules, before anything reads credentials or talks to the
// provider. A Proxmox cluster's addresses are checked against the site's
// node network, when there is one: create, resize, restart, gen, apply and up
// refuse to run without it before they get here.
func (c config) validate(network proxmox.Network) error {
	if c.docker() {
		if err := c.DockerConfig.Validate(); err != nil {
			return errors.Join(c.TalosConfig.Validate(nil), err)
		}
		subnet := netip.MustParsePrefix(c.Subnet)
		return c.TalosConfig.Validate(func(a netip.Addr) error { return docker.CheckAddress(subnet, a) })
	}
	// The steps that only read gen's inventory have no network, and check
	// what the config itself says.
	var check func(netip.Addr) error
	if network.NodeSubnet.IsValid() {
		check = network.CheckNodeAddress
	}
	return errors.Join(c.TalosConfig.Validate(check), c.ProxmoxConfig.Validate())
}

// defaultConfig is the Talos layer's defaults and the Proxmox provider's,
// with the network the nodes attach to, which the Talos layer's config holds
// but which is the provider's fact. The first address is the site's
// (siteDefaults).
func defaultConfig() config {
	cfg := config{TalosConfig: talos.Default(), ProxmoxConfig: proxmox.Default()}
	cfg.Network = proxmox.NodeNetwork
	return cfg
}

// siteDefaults fills in what a Proxmox cluster's file may leave to its site:
// the first node address, the first after the reservations.
func (c *config) siteDefaults(network proxmox.Network) {
	if !c.docker() && c.FirstAddress == "" && network.NodeSubnet.IsValid() {
		c.FirstAddress = network.FirstNodeAddress().String()
	}
}

// defaultCAFile is where the README puts a copy of the cluster's
// /etc/pve/pve-root-ca.pem. It is used when it exists and -ca-file is not
// given, so the usual run verifies TLS without a flag.
func defaultCAFile(getenv func(string) string) string {
	home := getenv("HOME")
	if home == "" {
		return ""
	}
	p := filepath.Join(home, ".config", "holos", "pve-root-ca.pem")
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

const (
	// repoModule is the module line of the repository's go.mod, which is how
	// the program knows the repository root. It does not need git, and a go
	// run binary's own path says nothing about where the source is.
	repoModule = "go.holos.run/distro"
	// clusterConfigDir and clusterConfigFile place a cluster's committed
	// config, relative to the repository root.
	clusterConfigDir  = "providers/talos/clusters"
	clusterConfigFile = "talosvm.json"
)

// repoRoot returns the nearest directory at or above dir whose go.mod declares
// repoModule. A go.mod of another module, or one that cannot be read, is passed
// over.
func repoRoot(dir string) (string, bool) {
	for {
		if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil && declaresModule(data, repoModule) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// declaresModule reports whether the go.mod in data has a module line naming
// module, bare or quoted.
func declaresModule(data []byte, module string) bool {
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], `"`+"`") == module
		}
	}
	return false
}

// siteClustersDir places a cluster's config in a site directory:
// clusters/<cluster>/talosvm.json.
const siteClustersDir = "clusters"

// siteClusterPath is where the named cluster's config lives in the site
// directory.
func siteClusterPath(site, cluster string) string {
	return filepath.Join(site, siteClustersDir, cluster, clusterConfigFile)
}

// clusterConfigPath returns where the named cluster's config lives: in the
// site directory, when there is one and it has the cluster, and otherwise in
// the repository, from its root above the working directory. A site
// directory that does not have the cluster, outside the repository, gives the
// site's path, which then does not exist.
func clusterConfigPath(cluster, site string) (string, error) {
	if site != "" {
		p := siteClusterPath(site, cluster)
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			return p, nil
		}
	}
	rel := filepath.Join(clusterConfigDir, cluster, clusterConfigFile)
	dir, err := os.Getwd()
	if err != nil {
		if site != "" {
			return siteClusterPath(site, cluster), nil
		}
		return "", fmt.Errorf("cannot find the repository root for %s: %w; pass -config, or -site-dir for a site's cluster", rel, err)
	}
	root, ok := repoRoot(dir)
	if !ok {
		if site != "" {
			return siteClusterPath(site, cluster), nil
		}
		return "", fmt.Errorf("cannot find %s: no go.mod for %s at or above %s; run from the repository, pass -config, or name a site directory that has the cluster with -site-dir", rel, repoModule, dir)
	}
	return filepath.Join(root, rel), nil
}

// decodeConfig reads the config file over cfg: explicit when it is given,
// otherwise the committed file of the named cluster. Explicit or not, a file
// that is there but cannot be read or decoded is an error. It returns the
// file's path, or "" when it read none.
//
// Without either name there is no file to read, and Validate reports the
// missing cluster where the command needs one. An invalid cluster name is left
// to Validate too, without becoming a path. A committed file that is absent, or
// a repository root that cannot be found, is an error only when required: a
// command that builds from the file must not fall back to the defaults, and
// one that only finds the cluster's VMs by name does not need it.
func decodeConfig(cfg *config, explicit, cluster, site string, required bool) (string, error) {
	if explicit != "" || cluster == "" {
		return explicit, talos.Decode(explicit, cfg)
	}
	if !talos.ValidClusterName(cluster) {
		return "", nil
	}
	path, err := clusterConfigPath(cluster, site)
	if err != nil {
		if required {
			return "", err
		}
		return "", nil
	}
	err = talos.Decode(path, cfg)
	if !errors.Is(err, os.ErrNotExist) {
		return path, err
	}
	if required {
		if site == "" {
			return "", fmt.Errorf("cluster %s has no config: %s does not exist; add that file, pass -config, or name the site directory that has the cluster with -site-dir or HOLOS_SITE_DIR", cluster, path)
		}
		return "", fmt.Errorf("cluster %s has no config: %s does not exist, nor does %s; add one or pass -config", cluster, siteClusterPath(site, cluster), path)
	}
	return "", nil
}

// warnNoConfig warns that list, restart or destroy found no config for the
// named cluster, and goes on without it, finding the cluster's machines by
// name alone. A site's cluster has its talosvm.json in the site directory,
// not in the distro, so a run that forgot -site-dir lands here, and these
// commands act on real machines by name: the warning names -site-dir.
func warnNoConfig(w io.Writer, cmd, cluster, site string) {
	where := "the site directory names none"
	if site != "" {
		where = "the site directory " + site + " has no " + filepath.Join(siteClustersDir, cluster, clusterConfigFile)
	}
	fmt.Fprintf(w, "talosvm: warning: cluster %s has no %s: %s, and the distro commits none at %s. A site's cluster keeps its config in its site directory: name it with -site-dir or HOLOS_SITE_DIR. %s goes on without it, finding the cluster's machines by name alone.\n",
		cluster, clusterConfigFile, where, filepath.Join(clusterConfigDir, cluster, clusterConfigFile), cmd)
}

// loadNetwork reads the site's network.json. A Proxmox cluster needs it to
// build or restart, so then it is an error to have no site directory or no
// file. Otherwise, as for list, destroy and check, it is read when it is
// there, for the addresses list shows, and the zero network is returned
// without it.
func loadNetwork(site, cluster string, required bool) (proxmox.Network, error) {
	if site == "" {
		if required {
			name := "the cluster"
			if cluster != "" {
				name = "cluster " + cluster
			}
			return proxmox.Network{}, fmt.Errorf("%s is on Proxmox, whose node network is its site's: name the site directory, which holds %s, with -site-dir or HOLOS_SITE_DIR", name, proxmox.NetworkFile)
		}
		return proxmox.Network{}, nil
	}
	n, err := proxmox.LoadNetwork(filepath.Join(site, proxmox.NetworkFile))
	if err != nil && (required || !errors.Is(err, os.ErrNotExist)) {
		return proxmox.Network{}, fmt.Errorf("the site's node network: %w", err)
	}
	return n, nil
}

// checkSiteClusters checks the node addresses of every other Proxmox cluster
// in the site directory against the site's network, and against self's, so
// two clusters of a site cannot be given the same address and a reservation
// cannot be moved over a cluster that is there. Self is checked by validate.
func checkSiteClusters(site string, network proxmox.Network, self config) error {
	mine := map[netip.Addr]string{}
	if specs, err := self.TalosConfig.Specs(); err == nil {
		for _, s := range specs {
			mine[s.Address] = s.Name
		}
	}
	files, err := filepath.Glob(siteClusterPath(site, "*"))
	if err != nil {
		return err
	}
	var errs []error
	for _, file := range files {
		name := filepath.Base(filepath.Dir(file))
		if name == self.Cluster {
			continue
		}
		other := defaultConfig()
		if err := talos.Decode(file, &other); err != nil {
			errs = append(errs, err)
			continue
		}
		if other.docker() {
			continue
		}
		other.siteDefaults(network)
		if other.Cluster == "" {
			other.Cluster = name
		}
		specs, err := other.TalosConfig.Specs()
		if err != nil {
			errs = append(errs, fmt.Errorf("site cluster %s (%s): %w", name, file, err))
			continue
		}
		for _, s := range specs {
			if err := network.CheckNodeAddress(s.Address); err != nil {
				errs = append(errs, fmt.Errorf("site cluster %s, VM %s: %w", name, s.Name, err))
			}
			if vm, ok := mine[s.Address]; ok {
				errs = append(errs, fmt.Errorf("VM %s: address %s is also site cluster %s's VM %s", vm, s.Address, name, s.Name))
			}
		}
	}
	return errors.Join(errs...)
}

// clusterSteps are the commands that turn a cluster's machines into a
// cluster. bootstrap and labels read gen's inventory and so need no compute.
var clusterSteps = map[string]struct{ compute bool }{
	"gen": {true}, "apply": {true}, "bootstrap": {false}, "labels": {false}, "up": {true},
	"trust": {false}, "root": {false},
}

// clusterOptions is where a cluster step keeps the cluster's state and which
// talosctl and kubectl it runs, from the environment: HOLOS_TALOS_DIR, or
// ~/.config/holos/talos, holds a directory a cluster; TALOSCTL names the
// client, which is otherwise talosctl-<version> when PATH has one, and else
// talosctl; INSTALLER names the installer image. What a talosctl or kubectl
// that succeeded wrote to its standard error goes to stderr, as at the shell.
func clusterOptions(cfg talos.Config, configPath string, getenv func(string) string, stderr io.Writer) (talos.ClusterOptions, error) {
	dir := getenv("HOLOS_TALOS_DIR")
	if dir == "" {
		home := getenv("HOME")
		if home == "" {
			return talos.ClusterOptions{}, errors.New("HOLOS_TALOS_DIR and HOME are both unset: nowhere to keep the cluster's secrets")
		}
		dir = filepath.Join(home, ".config", "holos", "talos")
	}
	talosctl := getenv("TALOSCTL")
	if talosctl == "" {
		talosctl = "talosctl"
		if _, err := exec.LookPath("talosctl-" + cfg.TalosVersion); err == nil {
			talosctl = "talosctl-" + cfg.TalosVersion
		}
	}
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		return talos.ClusterOptions{}, fmt.Errorf("kubectl: %w", err)
	}
	o := talos.ClusterOptions{
		StateDir:   filepath.Join(dir, cfg.Cluster),
		ConfigPath: configPath,
		Installer:  getenv("INSTALLER"),
		Talosctl:   talosctl,
	}
	if configPath != "" {
		o.OwnPatch = filepath.Join(filepath.Dir(configPath), "controlplane.yaml")
		o.OwnWorkerPatch = filepath.Join(filepath.Dir(configPath), "worker.yaml")
		o.OwnAllPatch = filepath.Join(filepath.Dir(configPath), "all.yaml")
	}
	o.Tools = talos.ExecTools{KubectlPath: kubectl, TalosctlPath: talosctl, Env: []string{"TALOSCONFIG=" + o.Talosconfig()}, Stderr: stderr}
	return o, nil
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("no command")
	}
	cmd, args := args[0], args[1:]
	fs := flag.NewFlagSet("talosvm "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "JSON config file over the built-in defaults (default "+filepath.Join(siteClustersDir, "<cluster>", clusterConfigFile)+" in the site directory, else "+filepath.Join(clusterConfigDir, "<cluster>", clusterConfigFile)+" from the repository root)")
	cluster := fs.String("cluster", "", "cluster name; picks the default -config and overrides the config's cluster")
	siteDir := fs.String("site-dir", "", "the site directory, which holds "+proxmox.NetworkFile+" and "+filepath.Join(siteClustersDir, "<cluster>", clusterConfigFile)+" (default $HOLOS_SITE_DIR)")
	var snippetsDir *string
	if cmd != "check" {
		snippetsDir = fs.String("snippets-dir", "", "local mount of the snippet storage's snippets directory, where network snippets are written (default "+proxmox.SnippetsDirFor("<snippetStorage>")+")")
	}
	caFile := fs.String("ca-file", "", "PEM CA bundle to verify the Proxmox certificate (default ~/.config/holos/pve-root-ca.pem when it exists)")
	insecure := fs.Bool("insecure", false, "skip TLS verification of the Proxmox certificate; never the default")
	var dryRun, asJSON, yes, shrink *bool
	var firstAddress *string
	var workers *int
	var mode, nodes, requireDS, kubectlPath, talosctlPath, out, sha *string
	var timeout, shutdownTimeout, grace *time.Duration
	var repair *bool
	var maxRepairs *int
	var kubeconfig *string
	switch cmd {
	case "create":
		dryRun = fs.Bool("dry-run", false, "print the API calls create would send and send none")
		firstAddress = fs.String("first-address", "", "first node address; overrides the config's firstAddress")
		workers = fs.Int("workers", -1, workersUsage)
	case "list":
		asJSON = fs.Bool("json", false, "print JSON instead of a table")
	case "gen", "apply", "bootstrap", "labels", "up", "trust":
	case "root":
		out = fs.String("out", "", "file to write the root to (default root-ca.pem in the cluster's state directory)")
	case "untrust":
		sha = fs.String("sha256", "", "comma-separated SHA-256 fingerprints of the roots to stop trusting, as root and openssl x509 -fingerprint -sha256 print them")
	case "resize":
		dryRun = fs.Bool("dry-run", false, "print the API calls resize would send and send none")
		nodes = fs.String("nodes", "", "comma-separated VMs to resize (default every VM the config asks for)")
		shrink = fs.Bool("shrink", false, "allow fewer cores or less memory than a VM runs with")
		workers = fs.Int("workers", -1, workersUsage+"; pass the one create was given")
	case "restart":
		dryRun = fs.Bool("dry-run", false, "print each node's steps and change nothing")
		mode = fs.String("mode", talos.ModeReboot, "reboot (talosctl reboot, for changes inside the guest) or power-cycle (Proxmox shutdown and start, for a changed VM config)")
		nodes = fs.String("nodes", "", "comma-separated VMs to restart, in order (default every worker, by name); may name the control plane")
		timeout = fs.Duration("timeout", talos.DefaultRestartTimeout, "time one node may take, from cordon to its workloads being available")
		shutdownTimeout = fs.Duration("shutdown-timeout", talos.DefaultShutdownTimeout, "power-cycle: time the guest has to shut down before Proxmox stops it hard")
		requireDS = fs.String("require-daemonsets", strings.Join(talos.DefaultRequiredDaemonSets, ","), "comma-separated namespace/name DaemonSets a worker must have a Ready pod of, before and after")
		kubectlPath = fs.String("kubectl", "kubectl", "kubectl to run; it uses KUBECONFIG")
		talosctlPath = fs.String("talosctl", "talosctl", "talosctl to run; it uses TALOSCONFIG")
	case "mesh":
		repair = fs.Bool("repair", false, "evict, one at a time, each pod outside the mesh that its controller makes again, waiting for its workload before the next")
		maxRepairs = fs.Int("max-repairs", talos.DefaultMeshMaxRepairs, "-repair: pods one run evicts at most")
		kubeconfig = fs.String("kubeconfig", "", "kubeconfig to read the cluster with (default the cluster's, in $HOLOS_TALOS_DIR or ~/.config/holos/talos)")
		kubectlPath = fs.String("kubectl", "kubectl", "kubectl to run")
		grace = fs.Duration("grace", talos.DefaultMeshGrace, "how long a pod, and its node's ztunnel and istio-cni-node, must have been up to be judged")
		timeout = fs.Duration("timeout", talos.DefaultMeshTimeout, "-repair: time one pod's repair may take, from its eviction to its workload being available")
	case "destroy":
		yes = fs.Bool("yes", false, "send the calls; without it destroy only prints them")
	case "check":
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s takes no arguments, got %q", cmd, fs.Args())
	}

	if cmd == "untrust" {
		return untrust(ctx, *cluster, *sha, getenv, stdout)
	}
	if cmd == "mesh" {
		return mesh(ctx, *cluster, *kubeconfig, *kubectlPath, talos.MeshOptions{Repair: *repair, Grace: *grace, Timeout: *timeout, MaxRepairs: *maxRepairs}, getenv, stdout, stderr)
	}

	_, clusterStep := clusterSteps[cmd]
	// The commands that build from the config refuse a cluster without
	// one, and so validate it before anything else.
	builds := cmd == "create" || cmd == "resize" || clusterStep
	cfg := defaultConfig()
	if clusterStep {
		// A cluster is generated with the Talos version its file
		// states, never the default's: the version decides the
		// client, the machine configs and the installer.
		cfg.TalosVersion = ""
	}
	site := *siteDir
	if site == "" {
		site = getenv("HOLOS_SITE_DIR")
	}
	path, err := decodeConfig(&cfg, *configPath, *cluster, site, builds)
	if err != nil {
		return err
	}
	if (cmd == "list" || cmd == "restart" || cmd == "destroy") && path == "" && *configPath == "" && *cluster != "" && talos.ValidClusterName(*cluster) {
		warnNoConfig(stderr, cmd, *cluster, site)
	}
	if err := cfg.checkProvider(path); err != nil {
		return err
	}
	if *cluster != "" {
		cfg.Cluster = *cluster
	}
	// A Proxmox cluster's node network is its site's. Every command that
	// builds or restarts one needs it; list reads it for the addresses it
	// shows, and destroy and check go on without it. The steps that only
	// read gen's inventory need none.
	var network proxmox.Network
	if !cfg.docker() {
		needs := builds || cmd == "restart"
		if clusterStep && !clusterSteps[cmd].compute {
			needs = false
		}
		if network, err = loadNetwork(site, cfg.Cluster, needs); err != nil {
			return err
		}
		cfg.siteDefaults(network)
	}
	if clusterStep && cfg.TalosVersion == "" {
		if path == "" {
			return errors.New("cluster is required: name the cluster with -cluster or in the config")
		}
		return fmt.Errorf("%s sets no talosVersion", path)
	}
	if firstAddress != nil && *firstAddress != "" {
		cfg.FirstAddress = *firstAddress
	}
	if workers != nil && *workers >= 0 {
		if len(cfg.Pools) == 0 {
			return errors.New("-workers: the config has no pools")
		}
		cfg.Pools[0].Count = *workers
	}
	if builds {
		// Validate before reading the token, so a config mistake shows
		// up even without credentials in the environment.
		if err := cfg.validate(network); err != nil {
			return err
		}
		if !cfg.docker() && site != "" && network.NodeSubnet.IsValid() {
			if err := checkSiteClusters(site, network, cfg); err != nil {
				return err
			}
		}
	}
	var zo talos.ResizeOptions
	if cmd == "resize" {
		zo = talos.ResizeOptions{Nodes: splitList(*nodes), Shrink: *shrink}
		if err := zo.Validate(); err != nil {
			return err
		}
	}
	var ro talos.RestartOptions
	if cmd == "restart" {
		ro = talos.RestartOptions{
			Mode:              *mode,
			Nodes:             splitList(*nodes),
			Timeout:           *timeout,
			ShutdownTimeout:   *shutdownTimeout,
			RequireDaemonSets: splitList(*requireDS),
		}
		if err := ro.Validate(); err != nil {
			return err
		}
		if cfg.Cluster == "" {
			return errors.New("cluster is required: name the cluster with -cluster or in the config")
		}
		// Find the programs before anything changes, rather than after
		// the first node is cordoned. A dry run never runs talosctl.
		tools := talos.ExecTools{}
		var err error
		if tools.KubectlPath, err = exec.LookPath(*kubectlPath); err != nil {
			return fmt.Errorf("-kubectl: %w", err)
		}
		if *mode == talos.ModeReboot && !*dryRun {
			if tools.TalosctlPath, err = exec.LookPath(*talosctlPath); err != nil {
				return fmt.Errorf("-talosctl: %w", err)
			}
		}
		ro.Tools = tools
	}

	var co talos.ClusterOptions
	if clusterStep {
		var err error
		if co, err = clusterOptions(cfg.TalosConfig, path, getenv, stderr); err != nil {
			return err
		}
		// Everything a cluster step writes is the cluster's secrets or
		// its admin credentials.
		defer restrictUmask()()
		if !clusterSteps[cmd].compute {
			r := &talos.Runner{Config: cfg.TalosConfig, Out: stdout, Err: stderr, Nameserver: nameserver(network)}
			switch cmd {
			case "bootstrap":
				return r.Bootstrap(ctx, co)
			case "trust":
				return r.TrustRoot(ctx, co)
			case "root":
				stores := hostStores(getenv)
				return r.ExportRoot(ctx, co, talos.ExportRootOptions{Out: *out, Stores: &stores})
			}
			return r.Labels(ctx, co)
		}
	}

	r := &talos.Runner{
		Factory:    talos.Factory{BaseURL: talos.FactoryURL, HTTP: &http.Client{Timeout: time.Minute}},
		Config:     cfg.TalosConfig,
		Out:        stdout,
		Err:        stderr,
		Nameserver: nameserver(network),
	}
	// setDryRun sets compute's own dry run, which destroy turns on unless
	// -yes is given; checked is what check prints when compute passes.
	var setDryRun func(bool)
	var checked string
	idColumn := "VMID"
	if cfg.docker() {
		socket, err := docker.SocketHost(getenv("DOCKER_HOST"))
		if err != nil {
			return err
		}
		compute := docker.New(socket)
		compute.Config, compute.Out, compute.Err = cfg.DockerConfig, stdout, stderr
		compute.Listeners, compute.Routes = hostListeners, hostRoutes
		r.Compute, setDryRun = compute, func(on bool) { compute.DryRun = on }
		idColumn = "CONTAINER"
		checked = fmt.Sprintf("Docker at %s can run Talos containers: it answers, on Linux, rootful, with cgroup v2", socket)
	} else {
		endpoint := getenv("PROXMOX_URL")
		if u, err := url.Parse(endpoint); endpoint == "" || err != nil || u.Scheme != "https" || u.Host == "" {
			// The value itself is not echoed: it could carry credentials.
			return errors.New("PROXMOX_URL: want https://host:8006 (set -a; . ~/.config/holos/proxmox.env; set +a)")
		}
		ca := *caFile
		if ca == "" && !*insecure {
			ca = defaultCAFile(getenv)
		}
		hc, err := proxmox.NewHTTPClient(ca, *insecure)
		if err != nil {
			return err
		}
		compute, err := proxmox.New(endpoint, getenv("PROXMOX_TOKEN_ID"), getenv("PROXMOX_TOKEN_SECRET"), hc)
		if err != nil {
			return fmt.Errorf("%w (set PROXMOX_TOKEN_ID and PROXMOX_TOKEN_SECRET)", err)
		}
		compute.Config, compute.Network, compute.Out, compute.Err = cfg.ProxmoxConfig, network, stdout, stderr
		compute.SnippetsDir = proxmox.SnippetsDirFor(cfg.SnippetStorage)
		if snippetsDir != nil && *snippetsDir != "" {
			compute.SnippetsDir = *snippetsDir
		}
		r.Compute, setDryRun = compute, func(on bool) { compute.DryRun = on }
		checked = "the token holds every privilege in providers/proxmox/preflight/privileges.txt"
	}
	if dryRun != nil {
		r.DryRun = *dryRun
		setDryRun(*dryRun)
	}
	compute := r.Compute
	switch cmd {
	case "create":
		return r.Create(ctx)
	case "list":
		vms, err := compute.List(ctx, cfg.Cluster)
		if err != nil {
			return err
		}
		if !cfg.docker() && !network.NodeSubnet.IsValid() {
			fmt.Fprintf(stderr, "talosvm: addresses are blank: no site directory with %s was given (-site-dir or HOLOS_SITE_DIR)\n", proxmox.NetworkFile)
		}
		return list(vms, sizingOf(ctx, compute, cfg.Cluster), idColumn, *asJSON, stdout, stderr)
	case "gen":
		return r.Gen(ctx, co)
	case "apply":
		return r.Apply(ctx, co)
	case "up":
		return r.Up(ctx, co)
	case "resize":
		return r.Resize(ctx, zo)
	case "restart":
		return r.Restart(ctx, ro)
	case "destroy":
		setDryRun(!*yes)
		return compute.Destroy(ctx, cfg.Cluster)
	default:
		if err := compute.Check(ctx); err != nil {
			return err
		}
		fmt.Fprintln(stdout, checked)
		// With a cluster's config on a provider whose machines share the
		// host, check is the whole preflight: everything create checks
		// before it changes anything, the host's kernel, memory, CPUs,
		// subnet and ports among them, without making anything.
		if sk, ok := compute.(infra.SharedKernel); ok && path != "" {
			h, err := sk.Host(ctx)
			if err != nil {
				return err
			}
			if err := talos.CheckContainerKernel(cfg.TalosVersion, h.KernelRelease); err != nil {
				return err
			}
			fmt.Fprintf(stdout, "its kernel, %s, runs Talos %s as a container\n", h.KernelRelease, cfg.TalosVersion)
			return r.Preflight(ctx)
		}
		return nil
	}
}

// nameserver is the site network's nameserver, which gen asks for the
// endpoint's name, or "" with no site network.
func nameserver(n proxmox.Network) string {
	if !n.Nameserver.IsValid() {
		return ""
	}
	return n.Nameserver.String()
}

// hostStores reads this machine's trust stores, the NSS ones with the
// certutil on PATH, when there is one.
func hostStores(getenv func(string) string) talos.HostStores {
	h := talos.HostStores{Home: getenv("HOME")}
	if certutil, err := exec.LookPath("certutil"); err == nil {
		h.Certutil = talos.RunCertutil(certutil)
	}
	return h
}

// untrust prints how to remove the roots with the fingerprints in list from
// this machine's trust stores, having read where each is. It needs no
// config and no cluster running: a cluster torn down leaves its root
// trusted until the person removes it.
func untrust(ctx context.Context, cluster, list string, getenv func(string) string, stdout io.Writer) error {
	if !talos.ValidClusterName(cluster) {
		return fmt.Errorf("cluster %q: name the cluster whose roots to stop trusting with -cluster", cluster)
	}
	var fps []string
	for _, s := range splitList(list) {
		fp, err := talos.NormalizeFingerprint(s)
		if err != nil {
			return fmt.Errorf("-sha256: %w", err)
		}
		fps = append(fps, fp)
	}
	if len(fps) == 0 {
		return errors.New("-sha256 is required: the fingerprint of each root to stop trusting")
	}
	stores := hostStores(getenv)
	copies, notes := stores.Find(ctx, cluster, func(c *x509.Certificate) bool { return true })
	return talos.WriteHostUntrust(stdout, fps, copies, notes)
}

// mesh checks the cluster's mesh with kubectl alone: it needs no config and
// no compute, so a timer can run it with the cluster's kubeconfig and
// nothing else.
func mesh(ctx context.Context, cluster, kubeconfig, kubectl string, o talos.MeshOptions, getenv func(string) string, stdout, stderr io.Writer) error {
	if !talos.ValidClusterName(cluster) {
		return fmt.Errorf("cluster %q: name the cluster to check with -cluster", cluster)
	}
	if o.Grace <= 0 || o.Timeout <= 0 {
		return errors.New("-grace and -timeout: want positive durations")
	}
	if o.MaxRepairs <= 0 {
		return errors.New("-max-repairs: want at least 1")
	}
	if kubeconfig == "" {
		dir := getenv("HOLOS_TALOS_DIR")
		if dir == "" {
			home := getenv("HOME")
			if home == "" {
				return errors.New("HOLOS_TALOS_DIR and HOME are both unset: name the kubeconfig with -kubeconfig")
			}
			dir = filepath.Join(home, ".config", "holos", "talos")
		}
		kubeconfig = filepath.Join(dir, cluster, "kubeconfig")
	}
	if _, err := os.Stat(kubeconfig); err != nil {
		return fmt.Errorf("-kubeconfig: %w", err)
	}
	path, err := exec.LookPath(kubectl)
	if err != nil {
		return fmt.Errorf("-kubectl: %w", err)
	}
	o.Tools = talos.ExecTools{KubectlPath: path, Env: []string{"KUBECONFIG=" + kubeconfig}, Stderr: stderr}
	r := &talos.Runner{Config: talos.Config{Cluster: cluster}, Out: stdout, Err: stderr}
	return r.Mesh(ctx, o)
}

// hostListeners and hostRoutes, when set, are how the Docker provider reads
// the host's bound sockets and routes, in place of its own: tests set them,
// so a run against a fake Docker does not depend on the machine it runs on.
var (
	hostListeners func() ([]docker.Listener, error)
	hostRoutes    func() ([]docker.Route, error)
)

// splitList splits a comma-separated flag, dropping empty entries, so an
// empty flag is an empty list.
func splitList(s string) []string {
	var out []string
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}
