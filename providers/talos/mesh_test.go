package talos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// survivors are pods that outlive a reboot of treasury-general-2 outside the
// mesh, as keycloak-db-1 did on shipyard: the database's pod, which
// CloudNativePG's Cluster owns, and a pod no controller owns.
func survivors(kc *fakeCluster) {
	const g2 = "treasury-general-2"
	kc.pods = append(kc.pods,
		meshed(runningPod("keycloak", "keycloak-db-1", g2, owned("Cluster", "keycloak-db"))),
		meshed(runningPod("quay", "debug", g2, nil)))
	kc.loseMesh = func(p kubePod) bool { return p.Metadata.Annotations[redirectionAnnotation] == "enabled" }
}

// A pod that outlives its node's reboot outside the mesh is found after the
// node is back: one a controller owns is deleted, and the step waits for it
// to be gone; one no controller owns is named, not waited for, and fails
// the run once every node is restarted.
func TestRestartRepairsMesh(t *testing.T) {
	r, out, _, kc := restartFixture(t)
	survivors(kc)
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{"treasury-general-2", "treasury-general-3"}
	err := r.Restart(context.Background(), o)
	if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), "quay/debug on treasury-general-2, which no controller owns") {
		t.Fatalf("Restart err = %v, want ErrOutsideMesh naming quay/debug\n%s", err, out)
	}
	t.Log(out)
	if !slices.Contains(kc.log, del("keycloak", "keycloak-db-1")) {
		t.Errorf("did not delete keycloak-db-1:\n%s", strings.Join(kc.log, "\n"))
	}
	for _, c := range kc.log {
		if strings.Contains(c, "delete") && strings.Contains(c, "debug") {
			t.Errorf("deleted the pod no controller owns: %s", c)
		}
	}
	for _, w := range []string{
		"deleted keycloak/keycloak-db-1 on treasury-general-2, outside the mesh; its Cluster keycloak-db makes it again",
		"outside the mesh on treasury-general-2: keycloak/keycloak-db-1",
		"quay/debug on treasury-general-2 is outside the mesh, and no controller owns it",
		"ztunnel-treasury-general-2 holds every pod of the mesh on treasury-general-2 but quay/debug",
		// The next node was restarted all the same.
		"ztunnel-treasury-general-3 holds every pod of the mesh on treasury-general-3",
		"restarted treasury-general-2, treasury-general-3",
	} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("output lacks %q", w)
		}
	}
	// Named once, not at every poll.
	if n := strings.Count(out.String(), "quay/debug on treasury-general-2 is outside the mesh"); n != 1 {
		t.Errorf("named the bare pod %d times", n)
	}
}

// A ztunnel that cannot be read is a status of the wait, which tries again.
func TestRestartMeshReadFails(t *testing.T) {
	r, out, _, kc := restartFixture(t)
	kc.dumpErr = 2
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{"treasury-general-3"}
	if err := r.Restart(context.Background(), o); err != nil {
		t.Fatalf("Restart: %v\n%s", err, out)
	}
	if !strings.Contains(out.String(), "port-forward: connection refused") {
		t.Errorf("output lacks the failed read:\n%s", out)
	}
}

// Restart refuses tools that cannot read a ztunnel before it changes
// anything.
func TestRestartNeedsZtunnelReader(t *testing.T) {
	r, _, f, kc := restartFixture(t)
	o := restartOpts(kc, ModeReboot)
	o.Tools = struct{ Tools }{kc}
	if err := r.Restart(context.Background(), o); err == nil || !strings.Contains(err.Error(), "cannot read a ztunnel's config_dump") {
		t.Errorf("Restart err = %v", err)
	}
	if len(kc.log) != 0 || len(f.log) != 0 {
		t.Errorf("ran %v, changed %v", kc.log, f.log)
	}
}

func TestEnrolled(t *testing.T) {
	ambient := map[string]string{dataplaneModeLabel: "ambient"}
	p := func(ns string, edit func(*kubePod)) kubePod {
		pod := runningPod(ns, "p", "n", nil)
		if edit != nil {
			edit(&pod)
		}
		return pod
	}
	for _, tc := range []struct {
		name string
		pod  kubePod
		ns   map[string]string
		want bool
	}{
		{"in an ambient namespace", p("a", nil), ambient, true},
		{"in a plain namespace", p("a", nil), nil, false},
		{"annotated", meshed(p("a", nil)), nil, true},
		{"redirection disabled", p("a", func(k *kubePod) { k.Metadata.Annotations = map[string]string{redirectionAnnotation: "disabled"} }), ambient, false},
		{"labelled none", p("a", func(k *kubePod) { k.Metadata.Labels = map[string]string{dataplaneModeLabel: "none"} }), ambient, false},
		{"labelled ambient", p("a", func(k *kubePod) { k.Metadata.Labels = map[string]string{dataplaneModeLabel: "ambient"} }), nil, true},
		{"with a sidecar", p("a", func(k *kubePod) { k.Metadata.Annotations = map[string]string{sidecarStatusAnnotation: "{}"} }), ambient, false},
		{"host network", p("a", func(k *kubePod) { k.Spec.HostNetwork = true }), ambient, false},
		{"kube-system", p("kube-system", nil), ambient, false},
	} {
		if got := enrolled(tc.pod, tc.ns); got != tc.want {
			t.Errorf("%s: enrolled = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// fakeDump is a ZtunnelReader that answers one dump for every ztunnel.
type fakeDump struct {
	dump  string
	err   error
	reads []string
}

func (f *fakeDump) ZtunnelConfigDump(_ context.Context, ns, pod string) ([]byte, error) {
	f.reads = append(f.reads, ns+"/"+pod)
	return []byte(f.dump), f.err
}

func TestReadMesh(t *testing.T) {
	const node = "n1"
	now := time.Now().UTC()
	recent := now.Add(-5 * time.Second).Format(time.RFC3339)
	ztunnel := runningPod(meshNamespace, "ztunnel-x", node, owned("DaemonSet", ztunnelDS))
	cni := runningPod(meshNamespace, "istio-cni-node-x", node, owned("DaemonSet", istioCNIDS))
	held := meshed(runningPod("a", "held", node, owned("ReplicaSet", "held")))
	outside := meshed(runningPod("a", "outside", node, owned("ReplicaSet", "outside")))
	young := meshed(runningPod("a", "young", node, owned("ReplicaSet", "young")))
	young.Status.Conditions[0].LastTransitionTime = recent
	pending := meshed(runningPod("a", "pending", node, nil))
	pending.Status.Phase = "Pending"
	deleting := meshed(runningPod("a", "deleting", node, nil))
	deleting.Metadata.DeletionTimestamp = longAgo
	plain := runningPod("b", "plain", node, nil)
	other := meshed(runningPod("a", "elsewhere", "n2", nil))
	pods := []kubePod{ztunnel, cni, held, outside, young, pending, deleting, plain, other}
	ns := map[string]map[string]string{"a": {dataplaneModeLabel: "ambient"}}
	dump := &fakeDump{dump: `{"workloadState":{"` + held.Metadata.UID + `":{"state":"Up"}}}`}

	m, ok, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace)
	if err != nil || !ok || m.wait != "" {
		t.Fatalf("readMesh = %+v, %v, %v", m, ok, err)
	}
	if podNames(m.outside) != "a/outside" || podNames(m.young) != "a/young" || m.ztunnel != "ztunnel-x" {
		t.Errorf("outside %q, young %q, ztunnel %q", podNames(m.outside), podNames(m.young), m.ztunnel)
	}

	// No ztunnel, as on the control plane: nothing to judge, nothing read.
	dump.reads = nil
	if _, ok, err := readMesh(context.Background(), dump, node, []kubePod{held}, ns, DefaultMeshGrace); ok || err != nil || len(dump.reads) != 0 {
		t.Errorf("without a ztunnel: ok %v, err %v, reads %v", ok, err, dump.reads)
	}

	// A ztunnel or istio-cni-node just Ready, or not Ready, is waited for.
	for _, edit := range []func(*kubePod){
		func(p *kubePod) { p.Status.Conditions[1].LastTransitionTime = recent },
		func(p *kubePod) { p.Status.Conditions[1].Status = "False" },
	} {
		for i := range 2 {
			ps := slices.Clone(pods)
			ps[i] = runningPod(meshNamespace, pods[i].Metadata.Name, node, pods[i].Metadata.OwnerReferences)
			edit(&ps[i])
			dump.reads = nil
			m, _, err := readMesh(context.Background(), dump, node, ps, ns, DefaultMeshGrace)
			if err != nil || !strings.Contains(m.wait, ps[i].Metadata.Name) || len(m.outside) != 0 || len(dump.reads) != 0 {
				t.Errorf("%s not ready: wait %q, outside %v, reads %v, err %v", ps[i].Metadata.Name, m.wait, m.outside, dump.reads, err)
			}
		}
	}

	// A dump without workloadState is an error, never a ztunnel that holds
	// nothing; an empty one holds nothing.
	dump.dump = `{"version":{}}`
	if _, _, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace); err == nil || !strings.Contains(err.Error(), "no workloadState") {
		t.Errorf("dump without workloadState: err = %v", err)
	}
	dump.dump = `{"workloadState":{}}`
	if m, _, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace); err != nil || len(m.outside) != 2 {
		t.Errorf("empty workloadState: outside %v, err %v", podNames(m.outside), err)
	}
	dump.err = errors.New("refused")
	if _, _, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace); err == nil {
		t.Error("a failed read is no error")
	}
}

// meshFixture is the fake cluster with every node up, two pods outside the
// mesh on treasury-general-2 and a ztunnel on each worker.
func meshFixture(t *testing.T) (*Runner, *fakeCluster) {
	r, _, _, kc := restartFixture(t)
	survivors(kc)
	for _, p := range kc.pods {
		if kc.loseMesh(p) {
			kc.notHeld[p.Metadata.UID] = true
		}
	}
	return r, kc
}

func meshOpts(kc *fakeCluster, repair bool) MeshOptions {
	return MeshOptions{Repair: repair, Tools: kc, PollInterval: time.Millisecond, Timeout: time.Second}
}

// Without -repair, mesh names each pod outside the mesh and fails, and
// changes nothing.
func TestMeshCheck(t *testing.T) {
	r, kc := meshFixture(t)
	out := r.Out.(interface{ String() string })
	err := r.Mesh(context.Background(), meshOpts(kc, false))
	for _, w := range []string{"keycloak/keycloak-db-1 on treasury-general-2", "quay/debug on treasury-general-2, which no controller owns"} {
		if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), w) {
			t.Errorf("Mesh err = %v, want it to name %q", err, w)
		}
	}
	for _, c := range kc.log {
		if !strings.HasPrefix(c, "kubectl get ") && !strings.HasPrefix(c, "config_dump ") {
			t.Errorf("a check ran %s", c)
		}
	}
	// One dump of each worker's ztunnel; none of the control plane, which
	// runs none.
	var dumps []string
	for _, c := range kc.log {
		if strings.HasPrefix(c, "config_dump ") {
			dumps = append(dumps, c)
		}
	}
	if len(dumps) != 3 {
		t.Errorf("dumps = %v", dumps)
	}
	if !strings.Contains(out.String(), "treasury-general-2: keycloak/keycloak-db-1 is outside the mesh") {
		t.Errorf("output:\n%s", out)
	}

	// Everything held: it says so and passes.
	clear(kc.notHeld)
	if err := r.Mesh(context.Background(), meshOpts(kc, false)); err != nil {
		t.Errorf("Mesh with every pod held: %v", err)
	}
	if !strings.Contains(out.String(), "every pod of the mesh is held by its node's ztunnel, on 3 nodes") {
		t.Errorf("output:\n%s", out)
	}
}

// With -repair, mesh deletes the pod a controller owns, waits for it to be
// gone, and fails naming the one no controller owns.
func TestMeshRepair(t *testing.T) {
	r, kc := meshFixture(t)
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), "quay/debug") || strings.Contains(err.Error(), "keycloak-db-1") {
		t.Errorf("Mesh err = %v", err)
	}
	if !slices.Contains(kc.log, del("keycloak", "keycloak-db-1")) || !slices.Contains(kc.log, "kubectl get pods -n keycloak -o json") {
		t.Errorf("did not delete keycloak-db-1 and wait:\n%s", strings.Join(kc.log, "\n"))
	}

	// With only owned pods outside, the repair passes.
	r, kc = meshFixture(t)
	kc.pods = slices.DeleteFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "debug" })
	if err := r.Mesh(context.Background(), meshOpts(kc, true)); err != nil {
		t.Errorf("Mesh: %v", err)
	}
	if out := r.Out.(interface{ String() string }).String(); !strings.Contains(out, "deleted 1 pods outside the mesh") {
		t.Errorf("output:\n%s", out)
	}
}

// A node whose ztunnel cannot be read fails the check, naming the node.
func TestMeshUnreadable(t *testing.T) {
	r, kc := meshFixture(t)
	clear(kc.notHeld)
	kc.dumpErr = 1
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), "not judged, run it again: treasury-general-1: port-forward: connection refused") {
		t.Errorf("Mesh err = %v", err)
	}
}

// fakePortForward is kubectl port-forward to a ztunnel: it listens on a port
// of the kernel's choosing, says so as kubectl does, and answers
// /config_dump with $FAKE_CONFIG_DUMP until it is killed.
func fakePortForward(args []string, stdout, stderr io.Writer) int {
	want := []string{"port-forward", "-n", meshNamespace, "pod/ztunnel-x", "--address", "127.0.0.1", ":15000"}
	if !slices.Equal(args, want) {
		fmt.Fprintf(stderr, "error: args %q", args)
		return 1
	}
	if os.Getenv("FAKE_PORT_FORWARD_FAIL") != "" {
		fmt.Fprintln(stderr, `error: unable to forward port because pod is not running. Current status=Pending`)
		return 1
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	port := l.Addr().(*net.TCPAddr).Port
	fmt.Fprintf(stdout, "Forwarding from 127.0.0.1:%d -> 15000\n", port)
	http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/config_dump" {
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, os.Getenv("FAKE_CONFIG_DUMP"))
	}))
	return 0
}

// ExecTools reads a config_dump through kubectl port-forward on a port the
// kernel picks, and stops the port-forward once it has.
func TestExecToolsZtunnelConfigDump(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Skip(err)
	}
	bin := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bin, "kubectl")); err != nil {
		t.Skip(err)
	}
	dump := `{"workloadState":{"uid-1":{"state":"Up"}}}`
	tools := ExecTools{KubectlPath: filepath.Join(bin, "kubectl"), Env: []string{"FAKE_CONFIG_DUMP=" + dump}}
	got, err := tools.ZtunnelConfigDump(context.Background(), meshNamespace, "ztunnel-x")
	if err != nil || string(got) != dump {
		t.Fatalf("ZtunnelConfigDump = %q, %v", got, err)
	}
	tools.Env = append(tools.Env, "FAKE_PORT_FORWARD_FAIL=1")
	if _, err := tools.ZtunnelConfigDump(context.Background(), meshNamespace, "ztunnel-x"); err == nil || !strings.Contains(err.Error(), "pod is not running") {
		t.Errorf("failed port-forward: err = %v", err)
	}
}
