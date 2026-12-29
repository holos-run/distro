// Command tidepool brings tidepool, the laptop cluster, up on this machine in
// one command, from a clone of the distro or of a fork of it, unattended,
// brings the same cluster back with the same command after a reboot or a
// restart of Docker, and tears it down:
//
//	./tidepool.sh up [-cluster tidepool-large] [-revision branch] [-timeout 2h]
//	./tidepool.sh down [-cluster tidepool-large]
//
// tidepool.sh, at the repository's root, checks the Go toolchain, then builds
// this program into .tools/bin and runs it. Every step checks whether it is done before it does
// anything, so up resumes after a failure and is harmless to run again:
//
//  1. The preflight: Docker answers, rootful, on Linux with cgroup v2, and its
//     kernel runs Talos as a container (talos.CheckContainerKernel), checked
//     before anything is downloaded or made; then the tools, the four a render
//     needs (holos/tools.sh check), the talosctl
//     of tidepool's talosVersion, docker and git. It prints the command that
//     fixes each thing missing and installs nothing itself. Then it builds
//     the programs it drives, below, and runs talosvm check -cluster
//     tidepool, which checks the host's memory, CPUs, subnet and ports before
//     anything is made.
//  2. The fork. Argo CD on tidepool syncs the fork on GitHub, not this working
//     tree, so up writes holos/fork.cue from the clone's origin and the branch
//     checked out, and renders; a clone of holos-run/distro on main needs no
//     fork.cue, and syncs upstream's main (forkCUE). If the render changed, or
//     the branch on the fork, read anonymously over HTTPS as Argo CD reads it,
//     does not hold this render of tidepool, it stops with exit status 2 and
//     prints the commit and the push, or the pull, to make. It never pushes,
//     and never prints a push to holos-run/distro: a clone of it on a branch
//     other than main gets a warning, since its fork.cue must not reach
//     upstream's main. Run again after the push, it carries on.
//  3. The machines and Talos: talosvm create, the wait for every node, and
//     talosvm up, unless the API server answers with every node registered.
//  4. The plain registry beside the cluster, and the demo actor's image in
//     it, copied whole by its index digest.
//  5. The first applies, Bootstrap Argo CD in holos/README.md: Cilium,
//     CoreDNS, Argo CD and the management namespaces, then the root
//     Application, unless the root is there.
//  6. The wait, with progress, until every Application is Synced and
//     Healthy and every hand step below is done. On the way it makes Substrate's key pools with ate-setup once
//     their namespaces exist, gives the nodes the private root with talosvm
//     trust and restarts argocd-server once private-ca-bundle is Healthy, and
//     syncs any Application again whose retries ran out.
//  7. The demo atespace and its two actors, from the image in the plain
//     registry.
//  8. The ending: the URLs, the sample admin's username, the command that
//     prints its password, and the trust step, talosvm root, which is the
//     newcomer's to run, since it prints commands that need sudo.
//
// Run after the host rebooted or Docker restarted, up is the restart: the
// Talos containers and the registry have no restart policy, so step 3 starts
// them again on their volumes, at their fixed addresses, and the machines,
// which kept their config, bring etcd and the API server back themselves,
// with the same root, the same passwords and what ran on them. Every other
// step finds itself done, and the wait makes the pods of the ambient
// namespaces again once istio-cni and ztunnel are ready, since a pod the
// kubelet started again before istio-cni was ready on its node is not in the
// mesh. After that repair, once Substrate's API answers, it reverts the
// demo's own actors that the restart crashed, echo and other in the demo
// atespace, and names every other crashed actor with the command that
// reverts it, reverting none of them. It waits ten minutes at most for
// Substrate to crash a demo actor still recorded running from before the
// restart, then reverts it as it is. The ending says the root is trusted
// already.
//
// Every command the ending and down print runs as printed from any
// directory, with nothing of the clone's on PATH: talosvm root in the clone,
// with its tools first on PATH, and the rest by their paths in the clone.
//
// down tears the cluster down, and is done when there is nothing left to
// remove: plain-registry down -volume, talosvm destroy -yes, then the kube
// contexts and kubelogin's cached tokens for the cluster, and its state
// directory, whose secrets.yaml a later up would otherwise reuse. It checks
// that no container, volume or network of the cluster is left on Docker. It
// changes no trust store, /etc/hosts or kernel parameter, which need sudo: it
// prints the commands that remove every root of the cluster this machine
// still trusts, named by fingerprint (talosvm untrust), the hosts line, and
// the commands that put back the kernel parameters Talos changed, as up
// recorded them before the first container.
//
// Every rebuild mints a new root, so the ending of up refuses to give the
// trust step while this machine still trusts an older root of the cluster,
// and names the untrust command that removes it; talosvm root refuses too.
//
// It drives the repository's own programs, which it builds into .tools/bin:
// talosvm, plain-registry, and ate-setup and kubectl-ate from the Substrate
// fork's source at the cluster's pin, which it downloads once into the user's
// cache, holos/substrate/<commit> (internal/substratesrc). kubectl and talosctl act with the cluster's
// own kubeconfig and talosconfig in $HOLOS_TALOS_DIR/<cluster> (default
// ~/.config/holos/talos/<cluster>); the shell's KUBECONFIG and TALOSCONFIG are
// never read.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"go.holos.run/distro/providers/talos"
)

const usage = `usage: tidepool.sh <command> [flags]

commands:
  up    bring tidepool up on this machine, carry on where an earlier run stopped,
        or bring it back after a reboot or a restart of Docker
  down  tear tidepool down: every container, volume and network of it, its
        state and logins; print the commands that remove its root and hosts line

With -cluster tidepool-large, the same for the larger laptop cluster, which has
room for the packages (docs/packages.md). One of the two runs at a time.

Run tidepool.sh <command> -h for the flags of one command.
`

// exitPush is the exit status of a run that stopped for a commit and a push,
// which are the newcomer's to make, so an agent tells it from a failure.
const exitPush = 2

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, os.Getenv)
	stop()
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	case errors.Is(err, errPush):
		os.Exit(exitPush)
	default:
		fmt.Fprintln(os.Stderr, "tidepool:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("no command")
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "up", "down":
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	fs := flag.NewFlagSet("tidepool.sh "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	cluster := fs.String("cluster", "tidepool", "the cluster, whose talosvm.json names the Docker provider")
	var revision *string
	var timeout *time.Duration
	if cmd == "up" {
		revision = fs.String("revision", "", "the branch of the fork Argo CD follows (default the branch checked out)")
		timeout = fs.Duration("timeout", 2*time.Hour, "how long to wait for every Application to be Synced and Healthy")
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s takes no arguments, got %q", cmd, fs.Args())
	}
	// The name becomes the state directory down removes, kube context
	// names and the hosts line's marker: a DNS label, before anything
	// reads it.
	if !talos.ValidClusterName(*cluster) {
		return fmt.Errorf("-cluster %q is not a valid cluster name: a DNS label of at most 30 characters", *cluster)
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	repo, ok := repoRoot(dir)
	if !ok {
		return fmt.Errorf("no go.mod for %s at or above %s; run from a clone of the distro", repoModule, dir)
	}
	u, err := newUp(repo, *cluster, getenv, stdout, stderr)
	if err != nil {
		return err
	}
	if cmd == "down" {
		return u.down(ctx)
	}
	u.revision = *revision
	u.timeout = *timeout
	return u.run(ctx)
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
