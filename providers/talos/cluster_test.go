package talos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.holos.run/distro/providers/infra"
)

// These tests run the cluster steps, gen, apply, bootstrap and labels,
// against the fake compute and a fake talosctl and kubectl, so what they check
// is what the steps write and call.

// labMachines is the machines of the cluster of these tests, as compute
// lists them.
func labCompute() *fakeCompute {
	f := newFakeCompute("lab")
	f.vms = nil
	worker := func(pool string) []infra.Label {
		return []infra.Label{{Key: LabelRole, Value: RoleWorker}, {Key: LabelPool, Value: pool}}
	}
	f.add("lab-cp-1", "pve-a", "192.0.2.90", infra.Size{Cores: 2, MemoryMiB: 8192}, infra.Label{Key: LabelRole, Value: RoleControlPlane})
	f.add("lab-general-1", "pve-b", "192.0.2.91", infra.Size{Cores: 4, MemoryMiB: 16384}, worker("general")...)
	f.add("lab-microvm-1", "pve-a", "192.0.2.92", infra.Size{Cores: 8, MemoryMiB: 16384}, worker("microvm")...)
	f.add("lab-microvm-2", "pve-c", "192.0.2.93", infra.Size{Cores: 8, MemoryMiB: 16384}, worker("microvm")...)
	for i := range f.vms {
		f.vms[i].Region = "garage"
	}
	return f
}

// labInventory is the inventory gen writes for those machines.
const labInventory = `[
  {"name": "lab-cp-1", "region": "garage", "zone": "pve-a", "role": "controlplane", "address": "192.0.2.90"},
  {"name": "lab-general-1", "region": "garage", "zone": "pve-b", "role": "worker", "pool": "general", "address": "192.0.2.91"},
  {"name": "lab-microvm-1", "region": "garage", "zone": "pve-a", "role": "worker", "pool": "microvm", "address": "192.0.2.92"},
  {"name": "lab-microvm-2", "region": "garage", "zone": "pve-c", "role": "worker", "pool": "microvm", "address": "192.0.2.93"}
]
`

// microvm is the pool the README shows.
var microvm = Pool{
	Taints:      []string{"ate.dev/sandboxClass=microvm:NoSchedule"},
	Labels:      []string{"node.kubernetes.io/exclude-from-external-load-balancers="},
	AdminLabels: []string{"node-restriction.kubernetes.io/sandbox-class=microvm"},
}

// labConfig is the config of lab, whose microVM pool sets what lists gives.
func labConfig(lists Pool) Config {
	c := Default()
	c.Cluster, c.TalosVersion, c.Network, c.FirstAddress = "lab", "v1.14.7", "k8s", "192.0.2.90"
	lists.Name, lists.Count, lists.Size, lists.Zones = "microvm", 2, Size{Cores: 8, MemoryMiB: 16384, DiskGiB: 100}, []string{"pve-a", "pve-c"}
	c.Pools = []Pool{{Name: "general", Count: 1, Size: Size{Cores: 4, MemoryMiB: 16384, DiskGiB: 64}}, lists}
	return c
}

// fakeTools is the talosctl and kubectl the cluster steps run. talosctl
// writes the files the real one would. kubectl keeps the cluster's nodes,
// gives a node its address only once kubectl has been asked for the nodes as
// often as the node's joins says, and refuses to label the node unlabelled
// names.
type fakeTools struct {
	t  *testing.T
	mu sync.Mutex
	// version is what talosctl says it is.
	version string
	// calls are the talosctl and kubectl calls, in order.
	calls []string
	// schematic is what the control plane's extensions name, in
	// maintenance mode when insecure, or else with credentials.
	schematic string
	insecure  bool
	// maintenance are the addresses that answer without credentials.
	maintenance []string
	// bootstrap is what each talosctl bootstrap fails with, in order; past
	// its end bootstrap succeeds. apiTries is how often talosctl version
	// fails first.
	bootstrap []string
	apiTries  int
	// kubeconfig is the one kubectl must be given.
	kubeconfig string
	nodes      []fakeKubeNode
	polls      int
	down       bool
	unlabelled string
	sleeps     int
	// patchAll is the shared patch the last gen config was given.
	patchAll string
	// root is the ConfigMap private-ca's ca.crt, or none when empty.
	root string
	// stores are the nodes' trust stores, by address, and patchFails the
	// addresses whose patch fails. A patch with a TrustedRootsConfig adds
	// its certificates under the document's name, as Talos does, unless
	// the address is in stale.
	stores     map[string]string
	patchFails []string
	stale      []string
}

type fakeKubeNode struct {
	name, address string
	labels        map[string]string
	joins         int
}

func (f *fakeTools) record(name string, args []string) string {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	return call
}

// after returns the argument after flag.
func after(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func (f *fakeTools) fail(call, stderr string) error {
	return &toolError{cmd: call, err: errors.New("exit status 1"), stderr: stderr}
}

func (f *fakeTools) Talosctl(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := f.record("talosctl", args)
	// World-readable, as a talosctl under a lax umask writes: keeping the
	// cluster's secrets to their owner is the steps' own doing.
	write := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			f.t.Fatal(err)
		}
		if err := os.Chmod(path, 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
	switch {
	case strings.HasPrefix(call, "talosctl version --client"):
		return []byte("Client:\nTalos " + f.version + "\n"), nil
	case strings.HasPrefix(call, "talosctl gen secrets"):
		write(after(args, "-o"), "secret\n")
	case strings.HasPrefix(call, "talosctl gen config"):
		if data, err := os.ReadFile(strings.TrimPrefix(after(args, "--config-patch"), "@")); err == nil {
			f.patchAll = string(data)
		}
		for _, name := range []string{"controlplane.yaml", "worker.yaml", "talosconfig"} {
			write(filepath.Join(after(args, "--output"), name), name+"\n")
		}
	case strings.HasPrefix(call, "talosctl machineconfig patch"):
		write(after(args, "--output"), "config\n")
	case strings.HasPrefix(call, "talosctl get extensions"):
		if f.schematic == "" || slices.Contains(args, "--insecure") != f.insecure {
			return nil, f.fail(call, "no such node")
		}
		return []byte(`{"spec": {"metadata": {"name": "gvisor", "version": "1"}}}` + "\n" +
			`{"spec": {"metadata": {"name": "schematic", "version": "` + f.schematic + `"}}}` + "\n"), nil
	case strings.HasPrefix(call, "talosctl get machinestatus"):
		if !slices.Contains(f.maintenance, after(args, "-n")) {
			return nil, f.fail(call, "tls: certificate required")
		}
	case strings.HasPrefix(call, "talosctl version -n"):
		if f.apiTries > 0 {
			f.apiTries--
			return nil, f.fail(call, "connection refused")
		}
	case strings.HasPrefix(call, "talosctl bootstrap"):
		if len(f.bootstrap) > 0 {
			msg := f.bootstrap[0]
			f.bootstrap = f.bootstrap[1:]
			return nil, f.fail(call, msg)
		}
	case strings.HasPrefix(call, "talosctl kubeconfig"):
		write(args[1], "x\n")
	case len(args) == 4 && args[0] == "-n" && args[2] == "read":
		store, ok := f.stores[args[1]]
		if !ok {
			return nil, f.fail(call, "no such node")
		}
		return []byte(store), nil
	case len(args) == 8 && args[0] == "-n" && args[2] == "patch":
		if slices.Contains(f.patchFails, args[1]) {
			return nil, f.fail(call, "rpc error: code = Unavailable")
		}
		doc, err := os.ReadFile(strings.TrimPrefix(args[7], "@"))
		if err != nil {
			f.t.Fatal(err)
		}
		if slices.Contains(f.stale, args[1]) {
			return nil, nil
		}
		_, certs, _ := strings.Cut(string(doc), "certificates: |\n")
		var pem strings.Builder
		for _, l := range strings.Split(certs, "\n") {
			pem.WriteString(strings.TrimPrefix(l, "  ") + "\n")
		}
		f.stores[args[1]] += "\nprivate-ca:\n==========\n" + pem.String()
	}
	return nil, nil
}

func (f *fakeTools) Kubectl(_ context.Context, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := f.record("kubectl", args)
	if len(args) < 2 || args[0] != "--kubeconfig" || args[1] != f.kubeconfig {
		f.t.Errorf("%s: want --kubeconfig %s first", call, f.kubeconfig)
		return nil, f.fail(call, "wrong kubeconfig")
	}
	args = args[2:]
	if slices.Equal(args, []string{"get", "--raw", "/readyz"}) {
		return []byte("ok"), nil
	}
	if len(args) == 0 || args[0] != kubectlTimeout {
		f.t.Errorf("%s: want %s", call, kubectlTimeout)
		return nil, f.fail(call, "no timeout")
	}
	args = args[1:]
	switch {
	case slices.Equal(args, []string{"-n", "default", "get", "configmap", "private-ca", "-o", "json"}):
		if f.root == "" {
			return nil, f.fail(call, `configmaps "private-ca" not found`)
		}
		return json.Marshal(map[string]any{"data": map[string]string{"ca.crt": f.root}})
	case slices.Equal(args, []string{"get", "nodes", "-o", "json"}):
		f.polls++
		if f.down {
			return nil, f.fail(call, "connection refused")
		}
		var list kubeList[kubeNode]
		for _, n := range f.nodes {
			if n.joins > f.polls {
				continue
			}
			kn := kubeNode{Metadata: objectMeta{Name: n.name, Labels: n.labels}}
			if n.address != "" {
				kn.Status.Addresses = []nodeAddress{{Type: "InternalIP", Address: n.address}}
			}
			list.Items = append(list.Items, kn)
		}
		return json.Marshal(list)
	case len(args) >= 4 && args[0] == "label" && args[1] == "node" && args[3] == "--overwrite":
		if args[2] == f.unlabelled {
			return nil, f.fail(call, "forbidden")
		}
		for i := range f.nodes {
			if f.nodes[i].name != args[2] {
				continue
			}
			for _, kv := range args[4:] {
				k, v, _ := strings.Cut(kv, "=")
				f.nodes[i].labels[k] = v
			}
		}
		return nil, nil
	}
	f.t.Errorf("unexpected %s", call)
	return nil, f.fail(call, "unexpected")
}

// labNodes is the Kubernetes nodes of lab.
func labNodes() []fakeKubeNode {
	var out []fakeKubeNode
	for _, n := range [][2]string{{"lab-cp-1", "192.0.2.90"}, {"lab-general-1", "192.0.2.91"}, {"lab-microvm-1", "192.0.2.92"}, {"lab-microvm-2", "192.0.2.93"}} {
		out = append(out, fakeKubeNode{name: n[0], address: n[1], labels: map[string]string{"kubernetes.io/hostname": n[0]}})
	}
	return out
}

// lab is the cluster lab with its fakes.
type lab struct {
	t   *testing.T
	r   *Runner
	out *bytes.Buffer
	f   *fakeCompute
	kc  *fakeTools
	o   ClusterOptions
}

// labNameserver is the lab's nodes' nameserver, which talosvm takes from the
// site's network.json.
const labNameserver = "198.51.100.1"

func newLab(t *testing.T, cfg Config) *lab {
	t.Helper()
	f := labCompute()
	r, out := newRunner(t, f, cfg)
	r.Factory.BaseURL = FactoryURL
	state := filepath.Join(t.TempDir(), "state", "lab")
	kc := &fakeTools{t: t, version: cfg.TalosVersion, kubeconfig: filepath.Join(state, "kubeconfig"), nodes: labNodes()}
	r.Nameserver = labNameserver
	r.Resolve = fakeResolver(map[string][]string{"": {"192.0.2.90"}, labNameserver: {"192.0.2.90"}})
	l := &lab{t: t, r: r, out: out, f: f, kc: kc, o: ClusterOptions{
		StateDir: state, ConfigPath: "clusters/lab/talosvm.json", Installer: "example.com/installer:v1", Talosctl: "talosctl", Tools: kc,
		Sleep: func(context.Context, time.Duration) error { kc.sleeps++; return nil },
	}}
	return l
}

// state is a file of the cluster's state directory.
func (l *lab) state(name string) string { return filepath.Join(l.o.StateDir, name) }

func (l *lab) read(name string) string {
	l.t.Helper()
	b, err := os.ReadFile(l.state(name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		l.t.Fatal(err)
	}
	return string(b)
}

func (l *lab) write(name, data string) {
	l.t.Helper()
	if err := os.MkdirAll(filepath.Dir(l.state(name)), 0o700); err != nil {
		l.t.Fatal(err)
	}
	if err := os.WriteFile(l.state(name), []byte(data), 0o600); err != nil {
		l.t.Fatal(err)
	}
}

// ownersAlone checks that the state directory and its nodes directory are
// 0700 and the named files in it 0600.
func (l *lab) ownersAlone(files ...string) {
	l.t.Helper()
	for _, dir := range []string{"", "nodes"} {
		if fi, err := os.Stat(l.state(dir)); err != nil || fi.Mode().Perm() != 0o700 {
			l.t.Errorf("directory %q: %v, %v, want 0700", dir, fi, err)
		}
	}
	for _, name := range files {
		if fi, err := os.Stat(l.state(name)); err != nil || fi.Mode().Perm() != 0o600 {
			l.t.Errorf("%s: %v, %v, want 0600", name, fi, err)
		}
	}
}

// talosctl is the talosctl calls made, without the client check, with the
// state directory and gen's temporary directory named plainly.
func (l *lab) talosctl() []string {
	var out []string
	for _, c := range l.kc.calls {
		if !strings.HasPrefix(c, "talosctl ") || strings.HasPrefix(c, "talosctl version --client") {
			continue
		}
		fields := strings.Fields(c)
		for i, f := range fields {
			at := strings.HasPrefix(f, "@")
			f = strings.TrimPrefix(f, "@")
			if rest, ok := strings.CutPrefix(f, l.o.StateDir+"/gen."); ok {
				_, file, _ := strings.Cut(rest, "/")
				f = strings.TrimSuffix("GEN/"+file, "/")
			} else if rest, ok := strings.CutPrefix(f, l.o.StateDir+"/"); ok {
				f = "STATE/" + rest
			}
			if at {
				f = "@" + f
			}
			fields[i] = f
		}
		out = append(out, strings.Join(fields, " "))
	}
	return out
}

// The patch of each node, with and without each list. Without any, it is what
// cluster.sh wrote before pools had them, and with them what it wrote since:
// the text is byte for byte the script's.
func TestGenNodePatch(t *testing.T) {
	base := func(zone, pool string) string {
		p := "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  topology.kubernetes.io/region: \"garage\"\n  topology.kubernetes.io/zone: \"" + zone + "\"\n"
		if pool != "" {
			p += "  holos.run/nodepool: \"" + pool + "\"\n"
		}
		return p
	}
	const (
		label  = "  \"node.kubernetes.io/exclude-from-external-load-balancers\": \"\"\n"
		kubelt = "---\napiVersion: v1alpha1\nkind: KubeletConfig\nconfig:\n  registerWithTaints:\n"
		taint  = "    - key: \"ate.dev/sandboxClass\"\n      value: \"microvm\"\n      effect: \"NoSchedule\"\n"
	)
	for _, tc := range []struct {
		name  string
		lists Pool
		want  string
	}{
		{"none", Pool{}, ""},
		{"empty", Pool{Taints: []string{}, AdminLabels: []string{}}, ""},
		{"taints", Pool{Taints: []string{"ate.dev/sandboxClass=microvm:NoSchedule"}}, kubelt + taint},
		{"labels", Pool{Labels: []string{"node.kubernetes.io/exclude-from-external-load-balancers"}}, label},
		{"adminLabels", Pool{AdminLabels: []string{"node-restriction.kubernetes.io/sandbox-class=microvm"}}, ""},
		{"all", microvm, label + kubelt + taint},
		{"several", Pool{Labels: []string{"example.com/a=true", "b=1"}, Taints: []string{"a:NoExecute", "a=:NoSchedule"}},
			"  \"example.com/a\": \"true\"\n  \"b\": \"1\"\n" + kubelt +
				"    - key: \"a\"\n      value: \"\"\n      effect: \"NoExecute\"\n" +
				"    - key: \"a\"\n      value: \"\"\n      effect: \"NoSchedule\"\n"},
	} {
		l := newLab(t, labConfig(tc.lists))
		if err := l.r.Gen(context.Background(), l.o); err != nil {
			t.Fatalf("%s: %v\n%s", tc.name, err, l.out)
		}
		for node, want := range map[string]string{
			"lab-cp-1":      base("pve-a", ""),
			"lab-general-1": base("pve-b", "general"),
			"lab-microvm-1": base("pve-a", "microvm") + tc.want,
			"lab-microvm-2": base("pve-c", "microvm") + tc.want,
		} {
			if got := l.read("nodes/" + node + ".patch.yaml"); got != want {
				t.Errorf("%s: %s =\n%s\nwant\n%s", tc.name, node, got, want)
			}
		}
	}
}

// A cluster with a named endpoint puts the name in every node's patch as a
// StaticHostConfig for the control plane's address, so a node resolves the
// endpoint with the router down. A cluster without one gets no such document.
func TestGenNodePatchEndpoint(t *testing.T) {
	const doc = "---\napiVersion: v1alpha1\nkind: StaticHostConfig\nname: \"192.0.2.90\"\nhostnames:\n  - \"api.lab.example.internal\"\n"
	l := newLab(t, labConfig(Pool{}))
	endpoint := "api.lab.example.internal"
	l.r.Config.Endpoint = &endpoint
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	for _, node := range []string{"lab-cp-1", "lab-general-1", "lab-microvm-1", "lab-microvm-2"} {
		if got := l.read("nodes/" + node + ".patch.yaml"); !strings.HasSuffix(got, doc) {
			t.Errorf("%s patch =\n%s\nwant it to end with\n%s", node, got, doc)
		}
	}
	l = newLab(t, labConfig(Pool{}))
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	if got := l.read("nodes/lab-cp-1.patch.yaml"); strings.Contains(got, "StaticHostConfig") {
		t.Errorf("a cluster with no endpoint has a StaticHostConfig:\n%s", got)
	}
}

// The workers' patch is local-path's volume directory and nothing else: a user
// volume of type directory, which Talos mounts at /var/mnt/<name> and shows the
// kubelet. The patches of every node and of the control plane have none, so
// the control plane keeps no volumes. holos/rendertest checks that the
// platform's local-path component names the same directory.
func TestWorkerPatch(t *testing.T) {
	read := func(name string) string {
		data, err := patches.ReadFile("patches/" + name)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, line := range strings.SplitAfter(string(data), "\n") {
			if !strings.HasPrefix(line, "#") {
				b.WriteString(line)
			}
		}
		return b.String()
	}
	const want = "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: local-path-provisioner\nvolumeType: directory\n"
	if got := read("worker.yaml"); got != want {
		t.Errorf("patches/worker.yaml =\n%s\nwant\n%s", got, want)
	}
	for _, name := range []string{"all.yaml", "controlplane.yaml"} {
		if strings.Contains(read(name), "kind: UserVolumeConfig") {
			t.Errorf("patches/%s has a user volume, want the workers' patch alone to", name)
		}
	}
}

// What gen has talosctl do, in order, on a compute whose machines install
// Talos to a disk: the secrets once, the configs with the installer image and
// the install disk compute names, the talosconfig pointed at the control
// plane's address, and each node's config patched and validated. The
// arguments are cluster.sh's, with the install disk added, which is talosctl's
// default spelled out, and the workers' patch.
func TestGenCalls(t *testing.T) {
	l := newLab(t, labConfig(microvm))
	endpoint := "api.lab.example.internal"
	l.r.Config.Endpoint = &endpoint
	own := filepath.Join(t.TempDir(), "controlplane.yaml")
	l.o.OwnPatch = own
	// A state directory made for all to read, as a mkdir under a lax umask
	// leaves it, is the owner's alone afterwards.
	for _, dir := range []string{l.o.StateDir, l.state("nodes")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	nodeCalls := func(name, role string) []string {
		return []string{
			"talosctl machineconfig patch GEN/" + role + ".yaml --patch @STATE/nodes/" + name + ".patch.yaml --output STATE/nodes/" + name + ".yaml",
			"talosctl validate --mode cloud --config STATE/nodes/" + name + ".yaml",
		}
	}
	genConfig := "talosctl gen config lab https://api.lab.example.internal:6443 --with-secrets STATE/secrets.yaml --talos-version v1.14 --kubernetes-version 1.37.1" +
		" --install-image example.com/installer:v1 --install-disk /dev/fake" +
		" --config-patch @GEN/patch-all.yaml --config-patch-control-plane @GEN/patch-controlplane.yaml --config-patch-worker @GEN/patch-worker.yaml --output GEN --force"
	want := slices.Concat([]string{
		"talosctl gen secrets -o STATE/secrets.yaml",
		genConfig,
		"talosctl --talosconfig GEN/talosconfig config endpoint 192.0.2.90",
		"talosctl --talosconfig GEN/talosconfig config node 192.0.2.90",
	}, nodeCalls("lab-cp-1", "controlplane"), nodeCalls("lab-general-1", "worker"), nodeCalls("lab-microvm-1", "worker"), nodeCalls("lab-microvm-2", "worker"))
	if got := l.talosctl(); !slices.Equal(got, want) {
		t.Errorf("talosctl calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(l.out.String(), "endpoint https://api.lab.example.internal:6443, Kubernetes 1.37.1, installer example.com/installer:v1\n") {
		t.Errorf("output:\n%s", l.out)
	}
	if got := l.read("talosconfig"); got != "talosconfig\n" {
		t.Errorf("talosconfig = %q, want the generated one", got)
	}
	var inventory, wantInventory []node
	json.Unmarshal([]byte(l.read("nodes.json")), &inventory)
	json.Unmarshal([]byte(labInventory), &wantInventory)
	if !slices.Equal(inventory, wantInventory) {
		t.Errorf("inventory = %+v", inventory)
	}
	// Nothing of gen's temporary directory is left, and everything is the
	// owner's alone, though the fake talosctl wrote its files for all to
	// read: directories 0700 and files 0600.
	l.ownersAlone("secrets.yaml", "talosconfig", "nodes.json", "nodes/lab-cp-1.yaml", "nodes/lab-cp-1.patch.yaml", "nodes/lab-microvm-2.yaml", "nodes/lab-microvm-2.patch.yaml")
	entries, _ := os.ReadDir(l.o.StateDir)
	for _, e := range entries {
		fi, _ := e.Info()
		if strings.HasPrefix(e.Name(), "gen.") || fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("state holds %s, mode %s", e.Name(), fi.Mode())
		}
	}

	// A rerun keeps the secrets, and the cluster's own patches, once they
	// exist, go after the shared ones: the one for every node, then the
	// control plane's. A cluster keeps the Kubernetes version and the
	// address it is generated with when its config sets no endpoint.
	l.kc.calls = nil
	l.r.Config.Endpoint = nil
	version := "1.37.2"
	l.r.Config.KubernetesVersion = &version
	os.WriteFile(own, []byte("machine: {}\n"), 0o600)
	ownAll := filepath.Join(filepath.Dir(own), "all.yaml")
	os.WriteFile(ownAll, []byte("machine: {}\n"), 0o600)
	l.o.OwnAllPatch = ownAll
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatal(err)
	}
	got := l.talosctl()
	if want := "talosctl gen config lab https://192.0.2.90:6443 --with-secrets STATE/secrets.yaml --talos-version v1.14 --kubernetes-version 1.37.2" +
		" --install-image example.com/installer:v1 --install-disk /dev/fake" +
		" --config-patch @GEN/patch-all.yaml --config-patch-control-plane @GEN/patch-controlplane.yaml --config-patch-worker @GEN/patch-worker.yaml --config-patch @" + ownAll + " --config-patch-control-plane @" + own + " --output GEN --force"; got[0] != want {
		t.Errorf("rerun's first call =\n%s\nwant\n%s", got[0], want)
	}
	// An empty patch of its own is a mistake.
	os.WriteFile(own, nil, 0o600)
	if err := l.r.Gen(context.Background(), l.o); err == nil || !strings.Contains(err.Error(), "controlplane.yaml is empty") {
		t.Errorf("empty own patch: %v", err)
	}
	os.WriteFile(own, []byte("machine: {}\n"), 0o600)
	os.WriteFile(ownAll, nil, 0o600)
	if err := l.r.Gen(context.Background(), l.o); err == nil || !strings.Contains(err.Error(), "all.yaml is empty") {
		t.Errorf("empty own patch for every node: %v", err)
	}
}

// The installer image, when INSTALLER is not set, is the one of the schematic
// the control plane booted with: read without credentials in maintenance
// mode, or else with the talosconfig of an earlier gen. Without it gen stops,
// having written no secrets.
func TestGenInstaller(t *testing.T) {
	id := strings.Repeat("0123456789abcdef", 4)
	want := "installer factory.talos.dev/nocloud-installer/" + id + ":v1.14.7\n"
	for _, tc := range []struct {
		name        string
		schematic   string
		insecure    bool
		talosconfig bool
		ok          bool
	}{
		{"maintenance mode", id, true, false, true},
		{"configured, with a talosconfig", id, false, true, true},
		{"configured, without a talosconfig", id, false, false, false},
		{"no schematic", "", true, true, false},
		{"not a schematic", "v1.0.0", true, true, false},
	} {
		l := newLab(t, labConfig(microvm))
		l.o.Installer = ""
		l.kc.schematic, l.kc.insecure = tc.schematic, tc.insecure
		if tc.talosconfig {
			l.write("talosconfig", "earlier\n")
		}
		err := l.r.Gen(context.Background(), l.o)
		switch {
		case tc.ok && (err != nil || !strings.Contains(l.out.String(), want)):
			t.Errorf("%s: %v\n%s", tc.name, err, l.out)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), "cannot read the schematic from 192.0.2.90; set INSTALLER to the image talosvm create printed")):
			t.Errorf("%s: err = %v", tc.name, err)
		}
		if !tc.ok && slices.ContainsFunc(l.kc.calls, func(c string) bool { return strings.HasPrefix(c, "talosctl gen config") }) {
			t.Errorf("%s: generated configs without an installer", tc.name)
		}
	}
}

// On a compute whose machines run from their image, gen names no installer
// image and no install disk, never reads a schematic, and validates each
// config for a container. The machines are still found in maintenance mode
// and take their configs the same way: the flow is one.
func TestGenWithoutInstallableImage(t *testing.T) {
	cfg := labConfig(microvm)
	cfg.ControlPlane.DiskGiB, cfg.Pools[0].DiskGiB, cfg.Pools[1].DiskGiB = 0, 0, 0
	l := newLab(t, cfg)
	l.f.kind = infra.ImageContainer
	l.r.Compute = withoutInstall(l.f)
	l.o.Installer = ""
	l.kc.maintenance = []string{"192.0.2.90", "192.0.2.91", "192.0.2.92", "192.0.2.93"}
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	for _, c := range l.talosctl() {
		if strings.Contains(c, "--install-image") || strings.Contains(c, "--install-disk") || strings.Contains(c, "get extensions") || strings.Contains(c, "--mode cloud") {
			t.Errorf("ran %s", c)
		}
	}
	if got := l.talosctl(); !slices.Contains(got, "talosctl validate --mode container --config STATE/nodes/lab-cp-1.yaml") {
		t.Errorf("talosctl calls =\n%s", strings.Join(got, "\n"))
	}
	if !strings.Contains(l.out.String(), "no installer: a machine of the fake runs from its image") {
		t.Errorf("output:\n%s", l.out)
	}
	l.kc.calls = nil
	l.out.Reset()
	if err := l.r.Apply(context.Background(), l.o); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(l.out.String(), "lab-cp-1 (192.0.2.90): maintenance mode, configuring\n") ||
		!slices.Contains(l.talosctl(), "talosctl apply-config -n 192.0.2.90 --insecure --file STATE/nodes/lab-cp-1.yaml") {
		t.Errorf("apply:\n%s\n%s", l.out, strings.Join(l.talosctl(), "\n"))
	}
}

// What talosctl makes of the microVM pool's patch: the labels beside those
// gen always writes, the taint in the kubelet's configuration, and the rest of
// both documents kept; and of the workers' patch, local-path's volume
// directory on every worker and not on the control plane. It needs the
// talosctl of Marina's version, the first with such a pool, and is skipped
// without it.
func TestGenTalosctl(t *testing.T) {
	const version = "v1.14.7"
	talosctl, err := exec.LookPath("talosctl-" + version)
	if err != nil {
		t.Skip(err)
	}
	l := newLab(t, labConfig(microvm))
	l.o.Tools = ExecTools{TalosctlPath: talosctl, Env: []string{"TALOSCONFIG=" + l.o.Talosconfig()}}
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	docs := func(node string) map[string]string {
		m := map[string]string{}
		for _, d := range strings.Split(l.read("nodes/"+node+".yaml"), "\n---\n") {
			d = strings.TrimSpace(d) + "\n"
			for _, kind := range []string{"KubeNodeConfig", "KubeletConfig", "UserVolumeConfig"} {
				if strings.Contains(d, "kind: "+kind+"\n") {
					m[kind] += d
				}
			}
		}
		return m
	}
	for kind, want := range map[string]string{
		"KubeNodeConfig": `apiVersion: v1alpha1
kind: KubeNodeConfig
nodeIP: {}
labels:
    holos.run/nodepool: microvm
    node.kubernetes.io/exclude-from-external-load-balancers: ""
    topology.kubernetes.io/region: garage
    topology.kubernetes.io/zone: pve-a
`,
		"KubeletConfig": `apiVersion: v1alpha1
kind: KubeletConfig
image: ghcr.io/siderolabs/kubelet:v1.37.1
config:
    registerWithTaints:
        - effect: NoSchedule
          key: ate.dev/sandboxClass
          value: microvm
defaultRuntimeSeccompProfileEnabled: true
`,
	} {
		if got := docs("lab-microvm-1")[kind]; got != want {
			t.Errorf("%s =\n%s\nwant\n%s", kind, got, want)
		}
	}
	if got := docs("lab-general-1")["KubeletConfig"]; strings.Contains(got, "registerWithTaints") {
		t.Errorf("general node has taints:\n%s", got)
	}
	// Every worker has local-path's volume directory, and the control plane
	// does not.
	const volume = "apiVersion: v1alpha1\nkind: UserVolumeConfig\nname: local-path-provisioner\nvolumeType: directory\n"
	for _, name := range []string{"lab-general-1", "lab-microvm-1", "lab-microvm-2"} {
		if got := docs(name)["UserVolumeConfig"]; got != volume {
			t.Errorf("%s: UserVolumeConfig =\n%s\nwant\n%s", name, got, volume)
		}
	}
	if got := docs("lab-cp-1")["UserVolumeConfig"]; got != "" {
		t.Errorf("control plane has a user volume:\n%s", got)
	}
	// The installer image and the disk compute names are in the config.
	if cp := l.read("nodes/lab-cp-1.yaml"); !strings.Contains(cp, "image: example.com/installer:v1") || !strings.Contains(cp, `match: disk.dev_path == "/dev/fake"`) {
		t.Errorf("control plane config lacks the installer or the install disk")
	}
	for _, name := range []string{"secrets.yaml", "talosconfig", "nodes/lab-cp-1.yaml", "nodes.json"} {
		if fi, err := os.Stat(l.state(name)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v, want 0600", name, fi, err)
		}
	}
}

// poolCases are values of a pool's lists, and whether they are accepted.
var poolCases = []struct {
	field   string
	entries []string
	want    string // part of the refusal, or "" when accepted
}{
	{"taints", []string{"ate.dev/sandboxClass=microvm:NoSchedule"}, ""},
	{"taints", []string{"a:NoExecute", "a=:PreferNoSchedule", "a.b/C_d.e-f=1:NoSchedule"}, ""},
	{"taints", []string{"a=b:NoSchedule", "a=c:NoExecute"}, ""},
	{"taints", []string{"xPrefer:NoSchedule", "x:PreferNoSchedule"}, ""},
	{"taints", []string{"a=b:NoSchedule", "a=c:NoSchedule"}, "twice"},
	{"taints", []string{"a=b:NoSchedule", "a:NoSchedule"}, "twice"},
	{"taints", []string{""}, "want a taint"},
	{"taints", []string{"a"}, "want a taint"},
	{"taints", []string{"a=b"}, "want a taint"},
	{"taints", []string{"a=b:noschedule"}, "want a taint"},
	{"taints", []string{"a=b:NoSchedule:"}, "want a taint"},
	{"taints", []string{"a=b:NoSchedule\n"}, "want a taint"},
	{"taints", []string{"a=b c:NoSchedule"}, "want a taint"},
	{"taints", []string{"=b:NoSchedule"}, "want a taint"},
	{"taints", []string{"a=b=c:NoSchedule"}, "want a taint"},
	{"taints", []string{"A.b/c=d:NoSchedule"}, "want a taint"},
	{"taints", []string{"a/b/c=d:NoSchedule"}, "want a taint"},
	{"taints", []string{"$(id)=d:NoSchedule"}, "want a taint"},
	{"taints", []string{"a=" + strings.Repeat("b", 63) + ":NoSchedule"}, ""},
	{"taints", []string{"a=" + strings.Repeat("b", 64) + ":NoSchedule"}, "want a taint"},
	{"taints", []string{strings.Repeat(strings.Repeat("a", 60)+".", 5) + "a/b:NoSchedule"}, "want a taint"},
	{"labels", []string{"node.kubernetes.io/exclude-from-external-load-balancers"}, ""},
	{"labels", []string{"node.kubernetes.io/exclude-from-external-load-balancers=", "a=b", "x.kubelet.kubernetes.io/a=b", "holos.run/a=nodepool"}, ""},
	{"labels", []string{"a=b", "a=c"}, "twice"},
	{"labels", []string{"a", "a=c"}, "twice"},
	{"labels", []string{"a=b", "b=a", "a="}, "twice"},
	{"labels", []string{""}, "want a label"},
	{"labels", []string{"a=b\n"}, "want a label"},
	{"labels", []string{"a=b:NoSchedule"}, "want a label"},
	{"labels", []string{"a-"}, "want a label"},
	{"labels", []string{"a=b c"}, "want a label"},
	{"labels", []string{"a: b"}, "want a label"},
	{"labels", []string{"a=é"}, "want a label"},
	{"labels", []string{"holos.run/nodepool=general"}, "talosvm sets this label"},
	{"labels", []string{"holos.run/nodepool"}, "talosvm sets this label"},
	{"labels", []string{"topology.kubernetes.io/zone=pve-a"}, "Kubernetes keeps this label"},
	{"labels", []string{"topology.kubernetes.io/region="}, "Kubernetes keeps this label"},
	{"labels", []string{"node-role.kubernetes.io/worker"}, "Kubernetes keeps this label"},
	{"labels", []string{"kubernetes.io/hostname=a"}, "Kubernetes keeps this label"},
	{"labels", []string{"x.k8s.io/a=b"}, "Kubernetes keeps this label"},
	{"labels", []string{"notkubernetes.io/a=b"}, ""},
	{"labels", []string{"node-restriction.kubernetes.io/sandbox-class=microvm"}, "put it in adminLabels"},
	{"labels", []string{"a.node-restriction.kubernetes.io/b"}, "put it in adminLabels"},
	{"adminLabels", []string{"node-restriction.kubernetes.io/sandbox-class=microvm", "a.node-restriction.kubernetes.io/b"}, ""},
	{"adminLabels", []string{"node-restriction.kubernetes.io/a=b", "node-restriction.kubernetes.io/a=c"}, "twice"},
	{"adminLabels", []string{"node-restriction.kubernetes.io/a=b c"}, "want a label"},
	{"adminLabels", []string{"node-restriction.kubernetes.io/"}, "want a label"},
	{"adminLabels", []string{"-o=yaml"}, "want a label"},
	{"adminLabels", []string{"node-restriction.kubernetes.io/a-"}, "want a label"},
	{"adminLabels", []string{"sandbox-class=microvm"}, "since a node can set any other"},
	{"adminLabels", []string{"holos.run/nodepool=microvm"}, "since a node can set any other"},
	{"adminLabels", []string{"anode-restriction.kubernetes.io/a=b"}, "since a node can set any other"},
	{"adminLabels", []string{"node-restriction.kubernetes.io.example.com/a=b"}, "since a node can set any other"},
	{"adminLabels", []string{"topology.kubernetes.io/zone=pve-a"}, "since a node can set any other"},
}

// poolWith is a pool's lists with one of them set.
func poolWith(field string, entries []string) Pool {
	var p Pool
	switch field {
	case "taints":
		p.Taints = entries
	case "labels":
		p.Labels = entries
	case "adminLabels":
		p.AdminLabels = entries
	}
	return p
}

func TestPoolLists(t *testing.T) {
	for _, tc := range poolCases {
		c := treasury()
		lists := poolWith(tc.field, tc.entries)
		c.Pools[0].Taints, c.Pools[0].Labels, c.Pools[0].AdminLabels = lists.Taints, lists.Labels, lists.AdminLabels
		err := c.Validate(check)
		if (err == nil) != (tc.want == "") || err != nil && !(strings.Contains(err.Error(), tc.want) && strings.Contains(err.Error(), "pools[0]."+tc.field)) {
			t.Errorf("%s %q: %v, want %q", tc.field, tc.entries, err, tc.want)
		}
	}
}

// gen and labels accept and refuse the same, before either writes or asks
// anything: a pool's lists reach a machine config only through Validate.
func TestClusterStepsValidate(t *testing.T) {
	for _, tc := range poolCases {
		for _, step := range []string{"gen", "labels"} {
			l := newLab(t, labConfig(poolWith(tc.field, tc.entries)))
			l.write("nodes.json", labInventory)
			l.write("kubeconfig", "x")
			var err error
			if step == "gen" {
				err = l.r.Gen(context.Background(), l.o)
			} else {
				l.r.Compute = nil
				err = l.r.Labels(context.Background(), l.o)
			}
			if (err == nil) != (tc.want == "") || err != nil && !(strings.Contains(err.Error(), tc.want) && strings.Contains(err.Error(), "pools[1]."+tc.field)) {
				t.Errorf("%s, %s %q: %v, want %q\n%s", step, tc.field, tc.entries, err, tc.want, l.out)
			}
			if err != nil && (l.read("secrets.yaml") != "" || len(l.kc.calls) != 0) {
				t.Errorf("%s, %s %q: refused after writing secrets or running %v", step, tc.field, tc.entries, l.kc.calls)
			}
		}
	}
}

// A talosctl that is not the cluster's Talos version, or that does not run,
// stops every step before it does anything, and the refusal says how to
// install the right one.
func TestClusterStepsCheckTalosctl(t *testing.T) {
	for _, have := range []string{"v1.14.4", ""} {
		l := newLab(t, labConfig(microvm))
		l.kc.version = have
		l.o.Talosctl = "talosctl-v1.14.7"
		for name, step := range map[string]func(context.Context, ClusterOptions) error{
			"gen": l.r.Gen, "apply": l.r.Apply, "bootstrap": l.r.Bootstrap, "labels": l.r.Labels, "up": l.r.Up,
		} {
			l.kc.calls = nil
			err := step(context.Background(), l.o)
			is := have
			if is == "" {
				is = "unknown"
			}
			for _, want := range []string{
				"talosctl-v1.14.7 is " + is + ", want v1.14.7; to install it:\n\ncd \"$(mktemp -d)\"\ngh release download v1.14.7 -R siderolabs/talos -p talosctl-",
				" ~/.local/bin/talosctl-v1.14.7",
			} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s with talosctl %q: err = %v, want %q", name, have, err, want)
				}
			}
			if len(l.kc.calls) != 1 || l.read("secrets.yaml") != "" {
				t.Errorf("%s with talosctl %q: ran %v", name, have, l.kc.calls)
			}
		}
	}
}

// A worker in no pool of the config, as from a checkout without the pool, is
// refused before anything is written: it would register untainted.
func TestStrayWorker(t *testing.T) {
	without := labConfig(Pool{})
	without.Pools = without.Pools[:1]
	renamed := labConfig(microvm)
	renamed.Pools[1].Name = "micro-vm"
	untagged := strings.Replace(labInventory, `, "pool": "microvm", "address": "192.0.2.92"`, `, "address": "192.0.2.92"`, 1)
	for _, tc := range []struct {
		name      string
		config    Config
		untag     bool
		inventory string
		want      string
	}{
		{"pool not in the config", without, false, labInventory, "workers whose pool clusters/lab/talosvm.json does not have: lab-microvm-1 (microvm), lab-microvm-2 (microvm)"},
		{"another name", renamed, false, labInventory, "lab-microvm-1 (microvm)"},
		{"no pool", labConfig(microvm), true, untagged, "lab-microvm-1 (none)"},
		{"every worker in a pool", labConfig(microvm), false, labInventory, ""},
	} {
		for _, step := range []string{"gen", "labels"} {
			l := newLab(t, tc.config)
			if tc.untag {
				l.f.find("lab-microvm-1").Labels = []infra.Label{{Key: LabelRole, Value: RoleWorker}}
			}
			var err error
			if step == "gen" {
				err = l.r.Gen(context.Background(), l.o)
			} else {
				l.write("nodes.json", tc.inventory)
				l.write("kubeconfig", "x")
				l.r.Compute = nil
				err = l.r.Labels(context.Background(), l.o)
			}
			if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s, %s: %v, want %q\n%s", tc.name, step, err, tc.want, l.out)
			}
			if err != nil && step == "gen" && (l.read("nodes.json") != "" || l.read("secrets.yaml") != "") {
				t.Errorf("%s: refused after writing", tc.name)
			}
		}
	}
}

// gen refuses machines a cluster cannot be built from, before it writes
// anything: one whose address compute cannot tell, an unknown role, and
// anything but one control plane and at least one worker.
func TestGenRefusesInventory(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(f *fakeCompute)
		want string
	}{
		{"no address", func(f *fakeCompute) { f.find("lab-general-1").Address = netip.Addr{} },
			"the fake lists lab-general-1 without its address"},
		{"unknown role", func(f *fakeCompute) { f.find("lab-general-1").Labels = []infra.Label{{Key: LabelRole, Value: "etcd"}} },
			`the fake lists lab-general-1 with the role "etcd"`},
		{"two control planes", func(f *fakeCompute) {
			f.find("lab-general-1").Labels = []infra.Label{{Key: LabelRole, Value: RoleControlPlane}}
		}, "want exactly one control plane machine in cluster lab, found 2"},
		{"no control plane", func(f *fakeCompute) {
			f.vms = slices.DeleteFunc(f.vms, func(m infra.Machine) bool { return m.Name == "lab-cp-1" })
		}, "want exactly one control plane machine in cluster lab, found 0"},
		{"no workers", func(f *fakeCompute) { f.vms = f.vms[:1] }, "want at least one worker machine in cluster lab"},
	} {
		l := newLab(t, labConfig(microvm))
		tc.edit(l.f)
		if err := l.r.Gen(context.Background(), l.o); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
		if l.read("nodes.json") != "" || l.read("secrets.yaml") != "" {
			t.Errorf("%s: refused after writing", tc.name)
		}
	}
}

// apply sends each node its config, in the inventory's order: without
// credentials to a node in maintenance mode, and with them to a configured
// one. It refuses an inventory that has drifted since gen, since the first
// apply carries the cluster's CA keys to whatever holds the address.
func TestApply(t *testing.T) {
	ctx := context.Background()
	l := newLab(t, labConfig(microvm))
	if err := l.r.Apply(ctx, l.o); err == nil || !strings.Contains(err.Error(), "no inventory; run: talosvm gen -cluster lab") {
		t.Errorf("apply before gen: %v", err)
	}
	if err := l.r.Gen(ctx, l.o); err != nil {
		t.Fatal(err)
	}
	l.kc.calls = nil
	l.out.Reset()
	l.kc.maintenance = []string{"192.0.2.90", "192.0.2.92"}
	if err := l.r.Apply(ctx, l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	apply := func(name, addr string, maintenance bool) []string {
		if maintenance {
			return []string{"talosctl get machinestatus -n " + addr + " --insecure", "talosctl apply-config -n " + addr + " --insecure --file STATE/nodes/" + name + ".yaml"}
		}
		return []string{"talosctl get machinestatus -n " + addr + " --insecure", "talosctl apply-config -n " + addr + " -e " + addr + " --file STATE/nodes/" + name + ".yaml"}
	}
	want := slices.Concat(apply("lab-cp-1", "192.0.2.90", true), apply("lab-general-1", "192.0.2.91", false),
		apply("lab-microvm-1", "192.0.2.92", true), apply("lab-microvm-2", "192.0.2.93", false))
	if got := l.talosctl(); !slices.Equal(got, want) {
		t.Errorf("talosctl calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if want := "lab-cp-1 (192.0.2.90): maintenance mode, installing\nlab-general-1 (192.0.2.91): configured, applying\n" +
		"lab-microvm-1 (192.0.2.92): maintenance mode, installing\nlab-microvm-2 (192.0.2.93): configured, applying\n"; l.out.String() != want {
		t.Errorf("output =\n%s\nwant\n%s", l.out, want)
	}

	// Another machine now holds an address, a machine is gone, or one is
	// new: nothing is applied.
	for name, edit := range map[string]func(){
		"moved":   func() { l.f.find("lab-microvm-2").Address = netip.MustParseAddr("192.0.2.99") },
		"gone":    func() { l.f.vms = l.f.vms[:3] },
		"renamed": func() { l.f.find("lab-microvm-2").Name = "lab-microvm-3" },
	} {
		saved := slices.Clone(l.f.vms)
		edit()
		l.kc.calls = nil
		if err := l.r.Apply(ctx, l.o); err == nil || !strings.Contains(err.Error(), "cluster lab's machines changed since gen; run: talosvm gen -cluster lab") {
			t.Errorf("%s: err = %v", name, err)
		}
		if got := l.talosctl(); len(got) != 0 {
			t.Errorf("%s: ran %v", name, got)
		}
		l.f.vms = saved
	}
	// A node whose config gen did not write stops apply there.
	os.Remove(l.state("nodes/lab-general-1.yaml"))
	l.kc.calls = nil
	if err := l.r.Apply(ctx, l.o); err == nil || !strings.Contains(err.Error(), "no config for lab-general-1; run: talosvm gen -cluster lab") {
		t.Errorf("missing config: %v", err)
	}
}

// bootstrap waits for the Talos API, bootstraps etcd, through the answers
// that mean not yet, and writes the admin kubeconfig. It needs no compute.
func TestBootstrap(t *testing.T) {
	ctx := context.Background()
	prepare := func() *lab {
		l := newLab(t, labConfig(microvm))
		l.write("nodes.json", labInventory)
		l.r.Compute = nil
		return l
	}
	l := prepare()
	l.kc.apiTries = 2
	l.kc.bootstrap = []string{"rpc error: code = Unavailable", "bootstrap is not available yet", "connection refused"}
	if err := l.r.Bootstrap(ctx, l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	want := []string{
		"talosctl version -n 192.0.2.90", "talosctl version -n 192.0.2.90", "talosctl version -n 192.0.2.90",
		"talosctl bootstrap -n 192.0.2.90", "talosctl bootstrap -n 192.0.2.90", "talosctl bootstrap -n 192.0.2.90", "talosctl bootstrap -n 192.0.2.90",
		"talosctl kubeconfig STATE/kubeconfig -n 192.0.2.90 --force",
	}
	if got := l.talosctl(); !slices.Equal(got, want) {
		t.Errorf("talosctl calls =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if l.kc.sleeps != 5 {
		t.Errorf("%d waits, want 5", l.kc.sleeps)
	}
	if last := l.kc.calls[len(l.kc.calls)-1]; last != "kubectl --kubeconfig "+l.o.Kubeconfig()+" get --raw /readyz" {
		t.Errorf("last call = %s", last)
	}
	if !strings.HasSuffix(l.out.String(), "export TALOSCONFIG="+l.o.Talosconfig()+" KUBECONFIG="+l.o.Kubeconfig()+"\n") {
		t.Errorf("output:\n%s", l.out)
	}
	// The fake talosctl wrote the kubeconfig for all to read.
	l.ownersAlone("kubeconfig")

	// A second bootstrap is refused with AlreadyExists, which is success.
	l = prepare()
	l.kc.bootstrap = []string{"rpc error: code = AlreadyExists desc = etcd data directory is not empty"}
	if err := l.r.Bootstrap(ctx, l.o); err != nil || !strings.Contains(l.out.String(), "etcd already bootstrapped\n") {
		t.Errorf("already bootstrapped: %v\n%s", err, l.out)
	}
	// Any other refusal ends it at once.
	l = prepare()
	l.kc.bootstrap = []string{"rpc error: code = PermissionDenied"}
	if err := l.r.Bootstrap(ctx, l.o); err == nil || err.Error() != "bootstrap: rpc error: code = PermissionDenied" || l.kc.sleeps != 0 {
		t.Errorf("refused bootstrap: %v after %d waits", err, l.kc.sleeps)
	}
	// An API that never comes up, and an etcd that never takes the
	// bootstrap, end it after 120 tries.
	l = prepare()
	l.kc.apiTries = 1000
	if err := l.r.Bootstrap(ctx, l.o); err == nil || err.Error() != "Talos API on 192.0.2.90 did not come up" || l.kc.sleeps != 119 {
		t.Errorf("no API: %v after %d waits", err, l.kc.sleeps)
	}
	l = prepare()
	l.kc.bootstrap = slices.Repeat([]string{"bootstrap is not available yet"}, 1000)
	if err := l.r.Bootstrap(ctx, l.o); err == nil || err.Error() != "bootstrap: bootstrap is not available yet" || l.kc.sleeps != 119 {
		t.Errorf("no bootstrap: %v after %d waits", err, l.kc.sleeps)
	}
	// Without gen's inventory there is no control plane to bootstrap.
	l = prepare()
	os.Remove(l.state("nodes.json"))
	if err := l.r.Bootstrap(ctx, l.o); err == nil || !strings.Contains(err.Error(), "no inventory; run: talosvm gen -cluster lab") {
		t.Errorf("no inventory: %v", err)
	}
}

const classLabel = "node-restriction.kubernetes.io/sandbox-class"

// The admin labels step: which nodes it labels, and what it reports.
func TestLabels(t *testing.T) {
	set := func(node string) string {
		return "label node " + node + " --overwrite " + classLabel + "=microvm"
	}
	one, two := set("lab-microvm-1"), set("lab-microvm-2")
	three := labConfig(microvm)
	three.Pools[1].Count = 3
	none := labConfig(Pool{})
	for _, tc := range []struct {
		name   string
		config *Config
		edit   func(n *fakeKubeNode)
		setup  func(l *lab)
		labels []string // the kubectl label calls
		log    []string
		fails  bool
		waits  int // the sleeps
	}{
		{name: "both nodes", labels: []string{one, two}, log: []string{"lab-microvm-1 has " + classLabel + "=microvm, lab-microvm-2 has " + classLabel + "=microvm"}},
		{name: "idempotent", edit: func(n *fakeKubeNode) { n.labels[classLabel] = "microvm" }},
		{name: "another value", edit: func(n *fakeKubeNode) {
			n.labels[classLabel] = "microvm"
			if n.name == "lab-microvm-2" {
				n.labels[classLabel] = "gvisor"
			}
		}, labels: []string{two}},
		{name: "no pool has any", config: &none, log: []string{"no pool sets adminLabels"}},
		{name: "joins late", edit: func(n *fakeKubeNode) {
			if n.name == "lab-microvm-2" {
				n.joins = 4
			}
		}, labels: []string{one, two}, log: []string{"waiting for nodes to join: lab-microvm-2"}, waits: 3},
		// The others get theirs, and the run fails.
		{name: "never joins", edit: func(n *fakeKubeNode) {
			if n.name == "lab-microvm-1" {
				n.joins = 1000
			}
		}, labels: []string{two}, log: []string{"lab-microvm-1 has not joined"}, fails: true, waits: 119},
		{name: "no address yet", edit: func(n *fakeKubeNode) {
			if n.name == "lab-microvm-1" {
				n.address = ""
			}
		}, labels: []string{two}, log: []string{"lab-microvm-1 has not joined"}, fails: true, waits: 119},
		{name: "label refused", setup: func(l *lab) { l.kc.unlabelled = "lab-microvm-1" },
			labels: []string{one, two}, log: []string{"lab-microvm-1: kubectl label failed", "lab-microvm-1 lacks " + classLabel + "=microvm"}, fails: true},
		{name: "API down", setup: func(l *lab) { l.kc.down = true },
			log: []string{"cannot read the nodes back"}, fails: true, waits: 119},
		// Another cluster's nodes, of the same names.
		{name: "another cluster", edit: func(n *fakeKubeNode) {
			if n.name == "lab-microvm-2" {
				n.address = "192.0.2.193"
			}
		}, log: []string{"lab-microvm-2 is at 192.0.2.193, not 192.0.2.93"}, fails: true},
		{name: "node gen has not seen", config: &three, log: []string{"the inventory lacks nodes of pool microvm"}, fails: true},
		{name: "no inventory", setup: func(l *lab) { os.Remove(l.state("nodes.json")) }, log: []string{"no inventory"}, fails: true},
		{name: "no kubeconfig", setup: func(l *lab) { os.Remove(l.state("kubeconfig")) }, log: []string{"no kubeconfig; run: talosvm bootstrap -cluster lab"}, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := labConfig(microvm)
			if tc.config != nil {
				cfg = *tc.config
			}
			l := newLab(t, cfg)
			// labels reads gen's inventory and needs no compute.
			l.r.Compute = nil
			l.write("nodes.json", labInventory)
			l.write("kubeconfig", "x")
			if tc.edit != nil {
				for i := range l.kc.nodes {
					tc.edit(&l.kc.nodes[i])
				}
			}
			if tc.setup != nil {
				tc.setup(l)
			}
			err := l.r.Labels(context.Background(), l.o)
			if (err != nil) != tc.fails {
				t.Errorf("err = %v, want failure %t", err, tc.fails)
			}
			out := l.out.String()
			if err != nil {
				out += err.Error()
			}
			for _, want := range tc.log {
				if !strings.Contains(out, want) {
					t.Errorf("no %q", want)
				}
			}
			var got []string
			for _, c := range l.kc.calls {
				if _, call, ok := strings.Cut(c, kubectlTimeout+" "); ok && !strings.HasPrefix(call, "get ") {
					got = append(got, call)
				}
			}
			if !slices.Equal(got, tc.labels) {
				t.Errorf("kubectl calls = %q, want %q", got, tc.labels)
			}
			if l.kc.sleeps != tc.waits {
				t.Errorf("%d waits, want %d", l.kc.sleeps, tc.waits)
			}
			if t.Failed() {
				t.Log(out)
			}
		})
	}
}

// up is gen, apply, bootstrap and labels, in that order, and ends with the
// admin labels, once the API server answers.
func TestUp(t *testing.T) {
	l := newLab(t, labConfig(microvm))
	l.kc.maintenance = []string{"192.0.2.90", "192.0.2.91", "192.0.2.92", "192.0.2.93"}
	if err := l.r.Up(context.Background(), l.o); err != nil {
		t.Fatalf("up: %v\n%s", err, l.out)
	}
	if !strings.HasSuffix(l.out.String(), "lab-microvm-2 has "+classLabel+"=microvm\n") {
		t.Errorf("up:\n%s", l.out)
	}
	// The order of operations: the configs are generated, then applied to
	// each machine in maintenance mode, then etcd is bootstrapped, then the
	// nodes are labelled.
	first := func(prefix string) int {
		return slices.IndexFunc(l.kc.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
	}
	order := []int{first("talosctl gen secrets"), first("talosctl gen config"), first("talosctl validate"), first("talosctl get machinestatus"),
		first("talosctl apply-config -n 192.0.2.90 --insecure"), first("talosctl version -n"), first("talosctl bootstrap"), first("talosctl kubeconfig"),
		first("kubectl --kubeconfig " + l.o.Kubeconfig() + " get --raw /readyz"), first("kubectl --kubeconfig " + l.o.Kubeconfig() + " " + kubectlTimeout + " label node")}
	if !slices.IsSorted(order) || order[0] < 0 {
		t.Errorf("order of calls %v:\n%s", order, strings.Join(l.kc.calls, "\n"))
	}
	labels := 0
	for _, c := range l.kc.calls {
		if strings.Contains(c, " label node ") {
			labels++
		}
	}
	if labels != 2 {
		t.Errorf("%d label calls, want 2", labels)
	}
	// Without admin labels up asks kubectl for nothing more than it did.
	l = newLab(t, labConfig(Pool{}))
	if err := l.r.Up(context.Background(), l.o); err != nil {
		t.Fatalf("up without admin labels: %v\n%s", err, l.out)
	}
	for _, c := range l.kc.calls {
		if strings.Contains(c, "nodes") && strings.HasPrefix(c, "kubectl") {
			t.Errorf("up without admin labels ran %s", c)
		}
	}
}

// The inventory an earlier cluster.sh wrote, which is talosvm list -json's,
// with keys the steps do not use, still reads.
func TestSavedInventoryOfClusterScript(t *testing.T) {
	l := newLab(t, labConfig(microvm))
	l.write("nodes.json", `[{"name": "lab-cp-1", "vmid": 1, "region": "garage", "zone": "pve-a", "role": "controlplane", "address": "192.0.2.90", "status": "running", "cores": 2, "memoryMiB": 8192}]`)
	nodes, err := l.r.saved(l.o)
	if err != nil || len(nodes) != 1 || nodes[0] != (node{Name: "lab-cp-1", Region: "garage", Zone: "pve-a", Role: RoleControlPlane, Address: "192.0.2.90"}) {
		t.Errorf("saved = %+v, %v", nodes, err)
	}
	if got := fmt.Sprint(nodes[0].Pool); got != "" {
		t.Errorf("pool = %q", got)
	}
}

// A talosctl or kubectl that succeeds may still have something to say, a
// warning for one, on its standard error. The operator sees it, as at the
// shell; when the program fails it is in the error instead, once.
func TestExecToolsStderr(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "tool")
	if err := os.WriteFile(tool, []byte("#!"+sh+"\necho \"said $TALOSCONFIG\"\necho \"warning: $1\" >&2\n[ \"$1\" != fail ]\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	tools := ExecTools{KubectlPath: tool, TalosctlPath: tool, Env: []string{"TALOSCONFIG=/state/talosconfig"}, Stderr: &stderr}
	for name, run := range map[string]func(context.Context, ...string) ([]byte, error){"talosctl": tools.Talosctl, "kubectl": tools.Kubectl} {
		stderr.Reset()
		out, err := run(context.Background(), "apply-config")
		if err != nil || string(out) != "said /state/talosconfig\n" || stderr.String() != "warning: apply-config\n" {
			t.Errorf("%s: out %q, stderr %q, err %v", name, out, stderr.String(), err)
		}
		stderr.Reset()
		if _, err := run(context.Background(), "fail"); err == nil || !strings.Contains(err.Error(), "warning: fail") || stderr.Len() != 0 {
			t.Errorf("%s failing: err %v, stderr %q", name, err, stderr.String())
		}
	}
	// Without a writer nothing is passed on, as restart has it.
	tools.Stderr = nil
	if _, err := tools.Talosctl(context.Background(), "x"); err != nil {
		t.Error(err)
	}
}
