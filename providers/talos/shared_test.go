package talos

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.holos.run/distro/providers/infra"
)

// tidepoolLike is treasury reshaped as tidepool is: no disks, a 3.5 GiB
// control plane and one 7 GiB worker, each with tidepool's eviction margin.
func tidepoolLike() Config {
	c := treasury()
	c.ControlPlane.Size = Size{Cores: 2, MemoryMiB: 3584}
	c.ControlPlane.EvictionMarginMiB = 398
	c.Pools = []Pool{{Name: "general", Count: 1, Size: Size{Cores: 4, MemoryMiB: 7168}, EvictionMarginMiB: 654}}
	return c
}

// A machine that shares its host's kernel must be given an eviction margin,
// and only such a machine may be: a margin on any other compute is refused,
// naming the capability.
func TestEvictionMarginNeedsASharedKernel(t *testing.T) {
	ctx := context.Background()
	cfg := tidepoolLike()
	r, _ := newRunner(t, containers(newFakeCompute("treasury")), cfg)
	err := r.Create(ctx)
	lacks(t, "a margin on a compute with kernels of its own", err, infra.CapSharedKernel, "controlPlane.evictionMarginMiB")

	cfg.ControlPlane.EvictionMarginMiB = 0
	f := newFakeCompute("treasury")
	r, _ = newRunner(t, sharedKernel(f), cfg)
	if err := r.Create(ctx); err == nil || !strings.Contains(err.Error(), "controlPlane.evictionMarginMiB is required: a machine of the fake shares its host's kernel") {
		t.Errorf("no margin on a shared kernel: %v", err)
	}
	if f.specs != nil {
		t.Errorf("planned %d machines", len(f.specs))
	}

	cfg.ControlPlane.EvictionMarginMiB = 1800
	if err := cfg.Validate(nil); err == nil || !strings.Contains(err.Error(), "controlPlane.evictionMarginMiB 1800: want from 1 to half of memoryMiB, 1792, or 0 for none") {
		t.Errorf("a margin above half the memory: %v", err)
	}
}

// Create refuses a host whose kernel the cluster's Talos cannot run on as a
// container, before compute plans anything, and goes on on one it can.
func TestCreateChecksTheHostKernel(t *testing.T) {
	ctx := context.Background()
	cfg := tidepoolLike()
	cfg.TalosVersion = "v1.14.7"
	f := newFakeCompute("treasury")
	f.host = infra.Host{KernelRelease: "6.12.113+deb13-amd64", MemoryMiB: 31000}
	r, _ := newRunner(t, sharedKernel(f), cfg)
	var old *KernelTooOldError
	if err := r.Create(ctx); !errors.As(err, &old) || old.KernelRelease != "6.12.113+deb13-amd64" {
		t.Errorf("Create on kernel 6.12 = %v, want the kernel refused", err)
	}
	if f.specs != nil || len(f.log) != 0 {
		t.Errorf("planned %v, did %v", f.specs, f.log)
	}

	f.hostErr = errors.New("docker is down")
	if err := r.Create(ctx); err == nil || err.Error() != "docker is down" {
		t.Errorf("Create without the host = %v", err)
	}

	f = newFakeCompute("treasury")
	r, out := newRunner(t, sharedKernel(f), cfg)
	if err := r.Create(ctx); err != nil {
		t.Fatalf("Create on kernel 7.0: %v\n%s", err, out)
	}
	if len(f.log) != 2 || out.String() != "image ghcr.io/siderolabs/talos:v1.14.7\n" {
		t.Errorf("log %v, output\n%s", f.log, out)
	}
}

func TestEvictionThreshold(t *testing.T) {
	for _, tc := range []struct{ host, limit, margin, want int }{
		{15986, 7168, 654, 9472},
		{15986, 3584, 398, 12800},
		{31000, 7168, 654, 24486},
	} {
		if got, err := evictionThreshold(tc.host, tc.limit, tc.margin); err != nil || got != tc.want {
			t.Errorf("evictionThreshold(%d, %d, %d) = %d, %v, want %d", tc.host, tc.limit, tc.margin, got, err, tc.want)
		}
	}
	if _, err := evictionThreshold(6000, 7168, 654); err == nil || !strings.Contains(err.Error(), "the host has 6000 MiB of memory, and a machine with a 7168 MiB limit and a 654 MiB eviction margin evicts at 6514 MiB") {
		t.Errorf("a host smaller than the machine: %v", err)
	}
}

// The shared patch's neighbor table parameters are each set once, and a
// machine sharing its host's kernel is given the patch without them and with
// everything else.
func TestOmitParams(t *testing.T) {
	all, err := patches.ReadFile("patches/all.yaml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := omitParams(all, containerOmits)
	if err != nil {
		t.Fatal(err)
	}
	var dropped []string
	for _, line := range strings.SplitAfter(string(all), "\n") {
		if !strings.Contains(string(got), line) {
			dropped = append(dropped, strings.TrimSpace(line))
		}
	}
	want := []string{`net.ipv4.neigh.default.gc_thresh1: "4096"`, `net.ipv4.neigh.default.gc_thresh2: "16384"`, `net.ipv4.neigh.default.gc_thresh3: "32768"`}
	if !slices.Equal(dropped, want) {
		t.Errorf("dropped %q, want %q", dropped, want)
	}
	if _, err := omitParams([]byte("params:\n  a: \"1\"\n"), []string{"a", "b"}); err == nil || !strings.Contains(err.Error(), "sets b 0 times, want once") {
		t.Errorf("a parameter the patch lacks: %v", err)
	}
}

// labShared is lab on a compute whose machines share the host's kernel:
// every group with an eviction margin, and no disks.
func labShared(t *testing.T) *lab {
	cfg := labConfig(microvm)
	cfg.ControlPlane.Size, cfg.ControlPlane.EvictionMarginMiB = Size{Cores: 2, MemoryMiB: 3584}, 398
	cfg.Pools[0].Size, cfg.Pools[0].EvictionMarginMiB = Size{Cores: 4, MemoryMiB: 7168}, 654
	cfg.Pools[1].Size, cfg.Pools[1].EvictionMarginMiB = Size{Cores: 8, MemoryMiB: 4096}, 500
	l := newLab(t, cfg)
	l.r.Compute = sharedKernel(l.f)
	l.o.Installer = ""
	return l
}

// Gen on a compute whose machines share the host's kernel checks the host's
// kernel, gives every node a hard eviction threshold worked out from the
// host's memory, its limit and its margin, with the kubelet's other signals
// restated, leaves the neighbor table parameters out of the shared patch,
// and applies the cluster's own worker patch after the shared one.
func TestGenSharedKernel(t *testing.T) {
	l := labShared(t)
	own := filepath.Join(t.TempDir(), "worker.yaml")
	os.WriteFile(own, []byte("machine: {}\n"), 0o600)
	l.o.OwnWorkerPatch = own
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	const eviction = "---\napiVersion: v1alpha1\nkind: KubeletConfig\nconfig:\n"
	evict := func(mib string) string {
		return "  evictionHard:\n    imagefs.available: \"15%\"\n    imagefs.inodesFree: \"5%\"\n    nodefs.available: \"10%\"\n    nodefs.inodesFree: \"5%\"\n    memory.available: \"" + mib + "\"\n"
	}
	taint := "  registerWithTaints:\n    - key: \"ate.dev/sandboxClass\"\n      value: \"microvm\"\n      effect: \"NoSchedule\"\n"
	for node, want := range map[string]string{
		"lab-cp-1":      eviction + evict("12800Mi"),
		"lab-general-1": eviction + evict("9472Mi"),
		"lab-microvm-1": eviction + taint + evict("12390Mi"),
	} {
		if got := l.read("nodes/" + node + ".patch.yaml"); !strings.HasSuffix(got, want) {
			t.Errorf("%s patch =\n%s\nwant it to end\n%s", node, got, want)
		}
	}
	if strings.Contains(l.kc.patchAll, "gc_thresh") || !strings.Contains(l.kc.patchAll, "user.max_user_namespaces") {
		t.Errorf("shared patch =\n%s", l.kc.patchAll)
	}
	if got := l.talosctl()[1]; !strings.HasSuffix(got, "--config-patch-worker @GEN/patch-worker.yaml --config-patch-worker @"+own+" --output GEN --force") || strings.Contains(got, "--install") {
		t.Errorf("gen config = %s", got)
	}
	if !strings.Contains(l.out.String(), "lab-general-1: evicts when less than 9472 MiB of the host's 15986 MiB is available, at 6514 MiB used, its limit less its margin\n") {
		t.Errorf("output:\n%s", l.out)
	}

	// A host below the floor is refused before anything is written, and so
	// is one with less memory than a node evicts at.
	l = labShared(t)
	l.f.host.KernelRelease = "6.12.113+deb13-amd64"
	var old *KernelTooOldError
	if err := l.r.Gen(context.Background(), l.o); !errors.As(err, &old) {
		t.Errorf("gen on kernel 6.12: %v", err)
	}
	if l.read("nodes.json") != "" || l.read("secrets.yaml") != "" {
		t.Error("gen on kernel 6.12 wrote the inventory or the secrets")
	}
	l = labShared(t)
	l.f.host.MemoryMiB = 6000
	if err := l.r.Gen(context.Background(), l.o); err == nil || !strings.Contains(err.Error(), "lab-general-1: the host has 6000 MiB of memory") {
		t.Errorf("gen on a small host: %v", err)
	}
}

// What talosctl makes of a node on a shared kernel: tidepool's own worker
// patch, its reservations, merged with the eviction threshold and the taints
// in one kubelet configuration, the neighbor table parameters gone from the
// kernel's, tidepool's registry mirror on every node, and a config that
// validates for a container. It needs the
// talosctl of tidepool's version and is skipped without it.
func TestGenTalosctlSharedKernel(t *testing.T) {
	const version = "v1.14.7"
	talosctl, err := exec.LookPath("talosctl-" + version)
	if err != nil {
		t.Skip(err)
	}
	l := labShared(t)
	l.o.OwnWorkerPatch = filepath.Join("clusters", "tidepool", "worker.yaml")
	l.o.OwnPatch = filepath.Join("clusters", "tidepool", "controlplane.yaml")
	l.o.OwnAllPatch = filepath.Join("clusters", "tidepool", "all.yaml")
	l.o.Tools = ExecTools{TalosctlPath: talosctl, Env: []string{"TALOSCONFIG=" + l.o.Talosconfig()}}
	if err := l.r.Gen(context.Background(), l.o); err != nil {
		t.Fatalf("%v\n%s", err, l.out)
	}
	doc := func(node, kind string) string {
		for _, d := range strings.Split(l.read("nodes/"+node+".yaml"), "\n---\n") {
			if strings.Contains(d, "kind: "+kind+"\n") {
				return strings.TrimSpace(d) + "\n"
			}
		}
		return ""
	}
	want := `apiVersion: v1alpha1
kind: KubeletConfig
image: ghcr.io/siderolabs/kubelet:v1.37.1
config:
    evictionHard:
        imagefs.available: 15%
        imagefs.inodesFree: 5%
        memory.available: 12390Mi
        nodefs.available: 10%
        nodefs.inodesFree: 5%
    kubeReserved:
        memory: 512Mi
    registerWithTaints:
        - effect: NoSchedule
          key: ate.dev/sandboxClass
          value: microvm
    systemReserved:
        cpu: 50m
        ephemeral-storage: 256Mi
        memory: 512Mi
        pid: "100"
defaultRuntimeSeccompProfileEnabled: true
`
	if got := doc("lab-microvm-1", "KubeletConfig"); got != want {
		t.Errorf("KubeletConfig =\n%s\nwant\n%s", got, want)
	}
	if got := doc("lab-cp-1", "KubeletConfig"); !strings.Contains(got, "memory.available: 12800Mi") || !strings.Contains(got, "memory: 256Mi") {
		t.Errorf("control plane KubeletConfig =\n%s", got)
	}
	if got := doc("lab-general-1", "SysctlConfig"); got == "" || strings.Contains(got, "gc_thresh") || !strings.Contains(got, "user.max_user_namespaces") {
		t.Errorf("SysctlConfig =\n%s", got)
	}
	// tidepool's plain registry, on every node, as talosctl writes it.
	mirror := `apiVersion: v1alpha1
kind: RegistryMirrorConfig
name: localhost:5001
endpoints:
    - url: http://10.213.17.5:5001
skipFallback: true
`
	for _, node := range []string{"lab-cp-1", "lab-general-1", "lab-microvm-1"} {
		if got := doc(node, "RegistryMirrorConfig"); got != mirror {
			t.Errorf("%s RegistryMirrorConfig =\n%s\nwant\n%s", node, got, mirror)
		}
	}
}

// A worker whose pool the config does not have has no limit or margin to
// work its threshold out from, and is refused rather than given none.
func TestNodeEvictionUnknownPool(t *testing.T) {
	c := tidepoolLike()
	if _, err := c.nodeEviction(node{Name: "treasury-gpu-1", Role: RoleWorker, Pool: "gpu"}, 15986); err == nil || !strings.Contains(err.Error(), `treasury-gpu-1: its pool "gpu" is not in the config`) {
		t.Errorf("nodeEviction of a worker in no pool: %v", err)
	}
	if got, err := c.nodeEviction(node{Name: "treasury-general-1", Role: RoleWorker, Pool: "general"}, 15986); err != nil || got != 9472 {
		t.Errorf("nodeEviction = %d, %v", got, err)
	}
}
