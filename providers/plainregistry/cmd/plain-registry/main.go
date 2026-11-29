// Command plain-registry runs a cluster's plain registry beside its Docker
// cluster: a registry:2 container on the cluster's Docker network at the
// address the cluster names, with its data in a named volume, published on the
// host's 127.0.0.1 (providers/plainregistry). It is tidepool's registry in
// place of Quay.
//
//	go run ./providers/plainregistry/cmd/plain-registry up     -cluster tidepool
//	go run ./providers/plainregistry/cmd/plain-registry status -cluster tidepool
//	go run ./providers/plainregistry/cmd/plain-registry down   -cluster tidepool [-volume]
//
// up makes the registry if it is not there and starts it if it is stopped,
// after talosvm create has made the cluster's network, and waits until it
// answers. status says whether the registry is running as the cluster asks,
// and exits 1 when it is not. down removes the container and keeps the
// volume, and the images in it, unless -volume is given; it runs before
// talosvm destroy, which cannot remove the network while the registry runs
// on it. The registry has no restart policy: after the host reboots, run up
// again.
//
// The registry's name and address are the cluster's, registry.plain.host and
// registry.plain.address in holos/clusters.cue. The command reads them from
// the Talos registry mirror the cluster's nodes take,
// providers/talos/clusters/<cluster>/all.yaml, whose name is the host and whose
// endpoint is the address, so the registry runs where the nodes are told it is
// and no cue, and no Substrate submodule, is needed to run it.
// holos/rendertest's TestTidepoolPlainRegistry holds the mirror to the CUE's
// render. -host and -address, given both, stand in for them. It reaches the Docker daemon at
// $DOCKER_HOST, which must be a unix:// socket of this machine, or else
// /var/run/docker.sock.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"

	"go.holos.run/distro/providers/internal/dockerapi"
	"go.holos.run/distro/providers/plainregistry"
)

const usage = `usage: plain-registry <command> -cluster <cluster> [flags]

commands:
  up      make and start the cluster's plain registry, and wait until it answers
  status  report whether the registry runs as the cluster asks; exit 1 when it does not
  down    stop and remove the registry; -volume removes its images too
`

// repoModule is the module line of the repository's go.mod, which is how the
// program knows the repository root.
const repoModule = "go.holos.run/distro"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv, nil); err != nil {
		fmt.Fprintln(os.Stderr, "plain-registry:", err)
		os.Exit(1)
	}
}

// env is what run needs from outside: the registry to act through, made from
// the socket, and how to read the cluster's registry. Tests replace both; nil
// is the real ones.
type env struct {
	registry func(socket string) *plainregistry.Registry
	spec     func(ctx context.Context, cluster string) (host, address string, err error)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string, e *env) error {
	if e == nil {
		e = &env{}
	}
	if e.registry == nil {
		e.registry = plainregistry.New
	}
	if e.spec == nil {
		e.spec = mirrorSpec
	}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("no command")
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "up", "status", "down":
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	fs := flag.NewFlagSet("plain-registry "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cluster := fs.String("cluster", "", "the cluster, whose Docker network the registry joins and whose registry mirror, providers/talos/clusters/<cluster>/all.yaml, names it")
	host := fs.String("host", "", "the registry's name and port, in place of the mirror's name; needs -address")
	address := fs.String("address", "", "the registry's address on the cluster's network, in place of the mirror's endpoint; needs -host")
	image := fs.String("image", plainregistry.DefaultImage, "the registry image")
	volume := false
	if cmd == "down" {
		fs.BoolVar(&volume, "volume", false, "remove the registry's volume too, and every image in it")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments %q", fs.Args())
	}
	if *cluster == "" {
		return errors.New("name the cluster with -cluster")
	}
	s := plainregistry.Spec{Cluster: *cluster, Host: *host, Address: *address, Image: *image}
	switch {
	case (*host == "") != (*address == ""):
		return errors.New("-host and -address go together")
	case *host == "" && cmd != "down":
		var err error
		if s.Host, s.Address, err = e.spec(ctx, *cluster); err != nil {
			return err
		}
	}

	socket, err := dockerapi.SocketHost(getenv("DOCKER_HOST"))
	if err != nil {
		return err
	}
	r := e.registry(socket)
	r.Out = stdout
	switch cmd {
	case "up":
		return r.Up(ctx, s)
	case "status":
		return r.Status(ctx, s)
	default:
		return r.Down(ctx, s, volume)
	}
}

// mirrorSpec reads the cluster's plain registry from the Talos registry
// mirror its nodes take, providers/talos/clusters/<cluster>/all.yaml: its
// name is the registry's host, with its port, and its one endpoint,
// http://<address>:<port>, the registry's address. The registry runs where
// the nodes are told it is. holos/rendertest's TestTidepoolPlainRegistry holds
// the mirror to atelet's rewrite in the committed render, which CI's Render
// job holds to registry.plain in holos/clusters.cue.
func mirrorSpec(_ context.Context, cluster string) (string, string, error) {
	// The cluster names a directory, so it is a DNS label, as the Docker
	// provider's group is, and nothing that leaves the clusters directory.
	if !clusterName.MatchString(cluster) {
		return "", "", fmt.Errorf("cluster %q: want a lowercase DNS label, such as tidepool", cluster)
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", "", err
	}
	root, ok := repoRoot(dir)
	if !ok {
		return "", "", fmt.Errorf("cannot find the repository: no go.mod for %s at or above %s; run from the repository, or pass -host and -address", repoModule, dir)
	}
	file := filepath.Join(root, mirrorDir, cluster, mirrorFile)
	data, err := os.ReadFile(file)
	if err != nil {
		return "", "", fmt.Errorf("cluster %s's registry mirror: %w; pass -host and -address for a cluster without one", cluster, err)
	}
	host, address, err := parseMirror(data)
	if err != nil {
		return "", "", fmt.Errorf("%s: %w", file, err)
	}
	return host, address, nil
}

var clusterName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?$`)

// mirrorDir and mirrorFile place a cluster's patch for every node, relative
// to the repository root, as talosvm reads it.
const (
	mirrorDir  = "providers/talos/clusters"
	mirrorFile = "all.yaml"
)

// parseMirror reads the one RegistryMirrorConfig among the documents of a
// Talos patch, whose name is host:port and whose one endpoint is
// http://<IPv4 address>:<the same port>.
func parseMirror(data []byte) (string, string, error) {
	type mirror struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		Endpoints []struct {
			URL string `yaml:"url"`
		} `yaml:"endpoints"`
	}
	var found []mirror
	dec := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var m mirror
		err := dec.Decode(&m)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", err
		}
		if m.Kind == "RegistryMirrorConfig" {
			found = append(found, m)
		}
	}
	if len(found) != 1 {
		return "", "", fmt.Errorf("%d RegistryMirrorConfig documents, want one, the plain registry's", len(found))
	}
	m := found[0]
	_, port, ok := strings.Cut(m.Name, ":")
	if !ok {
		return "", "", fmt.Errorf("the mirror is for %q, want <name>:<port>", m.Name)
	}
	if len(m.Endpoints) != 1 {
		return "", "", fmt.Errorf("the mirror for %s has %d endpoints, want one, the registry's", m.Name, len(m.Endpoints))
	}
	u, err := url.Parse(m.Endpoints[0].URL)
	if err != nil || u.Scheme != "http" || u.Port() != port || u.Path != "" {
		return "", "", fmt.Errorf("the mirror for %s has the endpoint %q, want http://<address>:%s", m.Name, m.Endpoints[0].URL, port)
	}
	return m.Name, u.Hostname(), nil
}

// repoRoot returns the nearest directory at or above dir whose go.mod declares
// repoModule.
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
