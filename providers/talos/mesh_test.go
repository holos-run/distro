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

const g2 = "treasury-general-2"

// losing marks a pod that comes back outside the mesh when its node boots.
func losing(p kubePod) kubePod {
	p = meshed(p)
	p.Metadata.Labels = map[string]string{"test/lose": "true"}
	return p
}

// survivors are pods that outlive a reboot of treasury-general-2: three
// outside the mesh, as keycloak-db-1 was on shipyard, whose CloudNativePG
// Cluster makes it again; one no controller owns; and one whose owner the
// repair does not know; and four the ztunnel holds again, so the node's
// pods outside the mesh are under half of them.
func survivors(kc *fakeCluster) {
	kc.pods = append(kc.pods,
		losing(runningPod("keycloak", "keycloak-db-1", g2, owned("Cluster", "keycloak-db"))),
		losing(runningPod("quay", "debug", g2, nil)),
		losing(runningPod("quay", "thing-1", g2, []ownerReference{{APIVersion: "example.com/v1", Kind: "Thing", Name: "thing", Controller: true}})))
	for i := range 4 {
		kc.pods = append(kc.pods, meshed(runningPod("keycloak", fmt.Sprintf("held-db-%d", i), g2, owned("Cluster", "held-db"))))
	}
	kc.loseMesh = func(p kubePod) bool { return p.Metadata.Labels["test/lose"] == "true" }
	kc.objects["clusters.postgresql.cnpg.io keycloak/keycloak-db"] = map[string]any{
		"metadata": map[string]any{"generation": 1}, "spec": map[string]any{"instances": 1}, "status": map[string]any{"readyInstances": 1}}
	kc.afterEvict["keycloak/keycloak-db-1"] = map[string]int{"clusters.postgresql.cnpg.io keycloak/keycloak-db": 2}
}

// A pod that outlives its node's reboot outside the mesh is found after the
// node is back. One whose controller makes it again is evicted, with its
// UID as a precondition, and the step waits for it to be gone and for its
// Cluster to be ready again; one no controller owns, and one whose owner
// the repair does not know, are named, not waited for, and fail the run
// once every node is restarted.
func TestRestartRepairsMesh(t *testing.T) {
	r, out, _, kc := restartFixture(t)
	survivors(kc)
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{g2, "treasury-general-3"}
	err := r.Restart(context.Background(), o)
	t.Log(out)
	for _, w := range []string{
		"quay/debug on treasury-general-2: no controller owns it",
		"quay/thing-1 on treasury-general-2: its owner, Thing thing (example.com/v1), is not one the repair knows",
	} {
		if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), w) {
			t.Errorf("Restart err = %v, want ErrOutsideMesh naming %q", err, w)
		}
	}
	if !slices.Equal(kc.evicted, []string{"keycloak/keycloak-db-1"}) {
		t.Errorf("evicted %v, want keycloak-db-1 alone", kc.evicted)
	}
	if !slices.Contains(kc.log, "kubectl evict keycloak/keycloak-db-1 uid uid-keycloak-keycloak-db-1") {
		t.Errorf("no eviction with the pod's UID:\n%s", strings.Join(kc.log, "\n"))
	}
	for _, w := range []string{
		"evicted keycloak/keycloak-db-1 on treasury-general-2, outside the mesh; its Cluster keycloak-db makes it again",
		"waiting for Cluster keycloak/keycloak-db 0/1 instances ready",
		"quay/debug on treasury-general-2 is outside the mesh, not repaired: no controller owns it",
		"ztunnel-treasury-general-2 holds every pod of the mesh on treasury-general-2 but the 2 named",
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

// An eviction a PodDisruptionBudget refuses is a status of the wait, and is
// tried again.
func TestRestartMeshEvictionRefused(t *testing.T) {
	r, out, _, kc := restartFixture(t)
	survivors(kc)
	kc.evictRefused["uid-keycloak-keycloak-db-1"] = 2
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{g2}
	r.Restart(context.Background(), o)
	if !slices.Equal(kc.evicted, []string{"keycloak/keycloak-db-1"}) || !strings.Contains(out.String(), "eviction refused: Error from server (TooManyRequests)") {
		t.Errorf("evicted %v\n%s", kc.evicted, out)
	}
}

// A node with more pods outside the mesh than the cap evicts up to the cap
// and names the rest.
func TestRestartMeshCap(t *testing.T) {
	r, out, _, kc := restartFixture(t)
	survivors(kc)
	for i := range 3 {
		kc.pods = append(kc.pods, losing(runningPod("keycloak", fmt.Sprintf("more-db-%d", i), g2, owned("Cluster", "keycloak-db"))))
	}
	for i := range 4 {
		kc.pods = append(kc.pods, meshed(runningPod("keycloak", fmt.Sprintf("held-more-%d", i), g2, owned("Cluster", "held-db"))))
	}
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{g2}
	err := r.Restart(context.Background(), o)
	if len(kc.evicted) != DefaultMeshMaxRepairs {
		t.Errorf("evicted %v, want %d", kc.evicted, DefaultMeshMaxRepairs)
	}
	if err == nil || !strings.Contains(err.Error(), "keycloak/more-db-2 on treasury-general-2: restart evicts at most 3 pods on one node") {
		t.Errorf("Restart err = %v\n%s", err, out)
	}
}

// A ztunnel that holds no pod after the reboot looks wrong itself: nothing
// is evicted, and every pod it does not hold is named.
func TestRestartMeshRefusesEmptyZtunnel(t *testing.T) {
	r, out, _, kc := restartFixture(t)
	survivors(kc)
	kc.loseMesh = func(p kubePod) bool { return true }
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{g2}
	err := r.Restart(context.Background(), o)
	if len(kc.evicted) != 0 {
		t.Errorf("evicted %v", kc.evicted)
	}
	if err == nil || !strings.Contains(err.Error(), "ztunnel-treasury-general-2 on treasury-general-2 holds no pod") {
		t.Errorf("Restart err = %v\n%s", err, out)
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

func TestRemakes(t *testing.T) {
	for _, tc := range []struct {
		c    ownerReference
		want bool
	}{
		{owned("ReplicaSet", "x")[0], true},
		{owned("StatefulSet", "x")[0], true},
		{owned("DaemonSet", "x")[0], true},
		// An evicted pod counts against a Job's backoffLimit.
		{owned("Job", "x")[0], false},
		{owned("Cluster", "x")[0], true},
		{ownerReference{APIVersion: "cluster.x-k8s.io/v1beta1", Kind: "Cluster", Name: "x"}, false},
		{ownerReference{APIVersion: "apps/v1", Kind: "Deployment", Name: "x"}, false},
		{ownerReference{APIVersion: "v1", Kind: "Node", Name: "x"}, false},
		{ownerReference{APIVersion: "example.com/v1", Kind: "ReplicaSet", Name: "x"}, false},
	} {
		if got := remakes(tc.c); got != tc.want {
			t.Errorf("remakes(%+v) = %v, want %v", tc.c, got, tc.want)
		}
	}
}

// A dump's entries count as held in state Up alone.
func TestHeldPods(t *testing.T) {
	held, err := heldPods([]byte(`{"workloadState":{"a":{"state":"Up"},"b":{"state":"Pending"},"c":{}}}`))
	if err != nil || len(held) != 1 || !held["a"] {
		t.Errorf("heldPods = %v, %v", held, err)
	}
	if _, err := heldPods([]byte(`{}`)); err == nil {
		t.Error("a dump without workloadState holds nothing, not an error")
	}
	if held, err := heldPods([]byte(`{"workloadState":{}}`)); err != nil || len(held) != 0 {
		t.Errorf("empty workloadState = %v, %v", held, err)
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
	held2 := meshed(runningPod("a", "held2", node, owned("ReplicaSet", "held")))
	outside := meshed(runningPod("a", "outside", node, owned("ReplicaSet", "outside")))
	young := meshed(runningPod("a", "young", node, owned("ReplicaSet", "young")))
	young.Status.Conditions[0].LastTransitionTime = recent
	pending := meshed(runningPod("a", "pending", node, nil))
	pending.Status.Phase = "Pending"
	deleting := meshed(runningPod("a", "deleting", node, nil))
	deleting.Metadata.DeletionTimestamp = longAgo
	starting := meshed(runningPod("a", "starting", node, owned("ReplicaSet", "starting")))
	plain := runningPod("b", "plain", node, nil)
	other := meshed(runningPod("a", "elsewhere", "n2", nil))
	pods := []kubePod{ztunnel, cni, held, held2, outside, young, pending, deleting, starting, plain, other}
	ns := map[string]map[string]string{"a": {dataplaneModeLabel: "ambient"}}
	// starting is in the dump, but Pending there: not held.
	dump := &fakeDump{dump: `{"workloadState":{"` + held.Metadata.UID + `":{"state":"Up"},"` + held2.Metadata.UID + `":{"state":"Up"},"` +
		starting.Metadata.UID + `":{"state":"Pending"}}}`}

	m, ok, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace)
	if err != nil || !ok || m.wait != "" {
		t.Fatalf("readMesh = %+v, %v, %v", m, ok, err)
	}
	if podNames(m.outside) != "a/outside, a/starting" || podNames(m.young) != "a/young" || m.ztunnel != "ztunnel-x" || m.held != 2 || m.heldEnrolled != 2 {
		t.Errorf("outside %q, young %q, ztunnel %q, held %d, %d", podNames(m.outside), podNames(m.young), m.ztunnel, m.held, m.heldEnrolled)
	}
	if r := m.refusal(); r != "" {
		t.Errorf("2 of 4 outside refused: %s", r)
	}

	// No ztunnel pod at all, as on the control plane: nothing to judge,
	// nothing read.
	dump.reads = nil
	if _, ok, err := readMesh(context.Background(), dump, node, []kubePod{held}, ns, DefaultMeshGrace); ok || err != nil || len(dump.reads) != 0 {
		t.Errorf("without a ztunnel: ok %v, err %v, reads %v", ok, err, dump.reads)
	}

	// A ztunnel or istio-cni-node that is not Running, is being deleted,
	// is not Ready or has just turned Ready is waited for.
	for what, edit := range map[string]func(*kubePod){
		"has been Ready for less than": func(p *kubePod) { p.Status.Conditions[1].LastTransitionTime = recent },
		"is not Ready":                 func(p *kubePod) { p.Status.Conditions[1].Status = "False" },
		"is Pending":                   func(p *kubePod) { p.Status.Phase = "Pending" },
		"is being deleted":             func(p *kubePod) { p.Metadata.DeletionTimestamp = longAgo },
	} {
		for i := range 2 {
			ps := slices.Clone(pods)
			ps[i] = runningPod(meshNamespace, pods[i].Metadata.Name, node, pods[i].Metadata.OwnerReferences)
			edit(&ps[i])
			dump.reads = nil
			m, ok, err := readMesh(context.Background(), dump, node, ps, ns, DefaultMeshGrace)
			if err != nil || !ok || !strings.Contains(m.wait, ps[i].Metadata.Name+" on n1 "+what) || len(m.outside) != 0 || len(dump.reads) != 0 {
				t.Errorf("%s %s: ok %v, wait %q, outside %v, reads %v, err %v", ps[i].Metadata.Name, what, ok, m.wait, m.outside, dump.reads, err)
			}
		}
	}
	// A new ztunnel beside one being deleted, as while it rolls, is read.
	old := ztunnel
	old.Metadata.Name, old.Metadata.DeletionTimestamp = "ztunnel-old", longAgo
	if m, _, err := readMesh(context.Background(), dump, node, append([]kubePod{old}, pods...), ns, DefaultMeshGrace); err != nil || m.wait != "" || m.ztunnel != "ztunnel-x" {
		t.Errorf("with an old ztunnel: %+v, %v", m, err)
	}

	// A dump without workloadState is an error, never a ztunnel that holds
	// nothing; an empty one holds nothing, and its node is refused.
	dump.dump = `{"version":{}}`
	if _, _, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace); err == nil || !strings.Contains(err.Error(), "no workloadState") {
		t.Errorf("dump without workloadState: err = %v", err)
	}
	dump.dump = `{"workloadState":{}}`
	m, _, err = readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace)
	if err != nil || len(m.outside) != 4 || !strings.Contains(m.refusal(), "holds no pod") {
		t.Errorf("empty workloadState: outside %v, refusal %q, err %v", podNames(m.outside), m.refusal(), err)
	}
	// One held of four: more than half outside is refused.
	dump.dump = `{"workloadState":{"` + held.Metadata.UID + `":{"state":"Up"}}}`
	m, _, _ = readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace)
	if !strings.Contains(m.refusal(), "3 of the 4 pods of the mesh on n1 look outside it, more than 50%") {
		t.Errorf("refusal = %q", m.refusal())
	}
	dump.err = errors.New("refused")
	if _, _, err := readMesh(context.Background(), dump, node, pods, ns, DefaultMeshGrace); err == nil {
		t.Error("a failed read is no error")
	}
}

// meshFixture is the fake cluster with every node up and the survivors on
// treasury-general-2 outside the mesh.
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

func output(r *Runner) string { return r.Out.(interface{ String() string }).String() }

// Without -repair, mesh names each pod outside the mesh and fails, and
// changes nothing. It reads each node's pods just before its ztunnel.
func TestMeshCheck(t *testing.T) {
	r, kc := meshFixture(t)
	err := r.Mesh(context.Background(), meshOpts(kc, false))
	for _, w := range []string{"keycloak/keycloak-db-1 on treasury-general-2", "quay/debug on treasury-general-2: no controller owns it"} {
		if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), w) {
			t.Errorf("Mesh err = %v, want it to name %q", err, w)
		}
	}
	for _, c := range kc.log {
		if !strings.HasPrefix(c, "kubectl get ") && !strings.HasPrefix(c, "config_dump ") {
			t.Errorf("a check ran %s", c)
		}
	}
	// One read of each worker's pods, then its ztunnel; none of the
	// control plane, which runs none.
	var want []string
	for _, n := range treasuryWorkers {
		want = append(want, "kubectl get pods -A -o json --field-selector spec.nodeName="+n, "config_dump istio-system/ztunnel-"+n)
	}
	want = append([]string{"kubectl get pods -n istio-system -o json", "kubectl get namespaces -o json"}, want...)
	if !slices.Equal(kc.log, want) {
		t.Errorf("commands =\n%s\nwant\n%s", strings.Join(kc.log, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(output(r), "treasury-general-2: keycloak/keycloak-db-1 is outside the mesh") {
		t.Errorf("output:\n%s", output(r))
	}

	// Everything held: it says so and passes.
	clear(kc.notHeld)
	if err := r.Mesh(context.Background(), meshOpts(kc, false)); err != nil {
		t.Errorf("Mesh with every pod held: %v", err)
	}
	if !strings.Contains(output(r), "every pod of the mesh is held by its node's ztunnel, on 3 nodes") {
		t.Errorf("output:\n%s", output(r))
	}
}

// With -repair, mesh evicts the pod whose controller makes it again, waits
// for its Cluster, and fails naming the ones it leaves.
func TestMeshRepair(t *testing.T) {
	r, kc := meshFixture(t)
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), "quay/debug") || !strings.Contains(err.Error(), "quay/thing-1") || strings.Contains(err.Error(), "keycloak-db-1") {
		t.Errorf("Mesh err = %v", err)
	}
	if !slices.Equal(kc.evicted, []string{"keycloak/keycloak-db-1"}) || !slices.Contains(kc.log, "kubectl get clusters.postgresql.cnpg.io keycloak-db -n keycloak -o json") {
		t.Errorf("evicted %v:\n%s", kc.evicted, strings.Join(kc.log, "\n"))
	}

	// With only pods the repair knows outside, it passes.
	r, kc = meshFixture(t)
	kc.pods = slices.DeleteFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "debug" || p.Metadata.Name == "thing-1" })
	if err := r.Mesh(context.Background(), meshOpts(kc, true)); err != nil {
		t.Errorf("Mesh: %v", err)
	}
	if !strings.Contains(output(r), "evicted 1 pods outside the mesh") {
		t.Errorf("output:\n%s", output(r))
	}
}

// Two replicas of one Deployment outside the mesh are evicted one at a
// time: the second only once the Deployment is available again.
func TestMeshRepairWaitsForTheWorkload(t *testing.T) {
	r, kc := meshFixture(t)
	kc.pods = slices.DeleteFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "debug" || p.Metadata.Name == "thing-1" })
	for _, n := range []string{"web-1", "web-2"} {
		p := losing(runningPod("quay", n, g2, owned("ReplicaSet", "web-abc")))
		kc.pods = append(kc.pods, p)
		kc.notHeld[p.Metadata.UID] = true
	}
	for i := range 4 {
		kc.pods = append(kc.pods, meshed(runningPod("keycloak", fmt.Sprintf("held-more-%d", i), g2, owned("Cluster", "held-db"))))
	}
	kc.objects["replicaset quay/web-abc"] = kubeObject{Metadata: objectMeta{Name: "web-abc", Namespace: "quay", OwnerReferences: owned("Deployment", "web")}}
	two := int32(2)
	dep := kubeWorkload{Kind: "Deployment", Metadata: objectMeta{Name: "web", Namespace: "quay", Generation: 1}, Spec: workloadSpec{Replicas: &two},
		Status: workloadStatus{ObservedGeneration: 1, ReadyReplicas: 2, AvailableReplicas: 2}}
	kc.objects["deployment quay/web"] = dep
	kc.afterEvict["quay/web-1"] = map[string]int{"deployment quay/web": 3}
	kc.onEvict = func(p kubePod) {
		if p.Metadata.Name == "web-2" && kc.unready["deployment quay/web"] > 0 {
			t.Errorf("evicted web-2 while the Deployment was not available")
		}
	}
	if err := r.Mesh(context.Background(), meshOpts(kc, true)); err != nil {
		t.Fatalf("Mesh: %v\n%s", err, output(r))
	}
	if !slices.Equal(kc.evicted, []string{"keycloak/keycloak-db-1", "quay/web-1", "quay/web-2"}) {
		t.Errorf("evicted %v", kc.evicted)
	}
}

// A run evicts at most MaxRepairs pods, and names the rest.
func TestMeshCap(t *testing.T) {
	r, kc := meshFixture(t)
	for i := range 3 {
		p := losing(runningPod("keycloak", fmt.Sprintf("more-db-%d", i), g2, owned("Cluster", "keycloak-db")))
		kc.pods = append(kc.pods, p)
		kc.notHeld[p.Metadata.UID] = true
	}
	for i := range 4 {
		kc.pods = append(kc.pods, meshed(runningPod("keycloak", fmt.Sprintf("held-more-%d", i), g2, owned("Cluster", "held-db"))))
	}
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if len(kc.evicted) != DefaultMeshMaxRepairs {
		t.Errorf("evicted %v", kc.evicted)
	}
	if err == nil || !strings.Contains(err.Error(), "keycloak/more-db-2 on treasury-general-2: not repaired, past the cap of 3 evictions in one run") ||
		!strings.Contains(err.Error(), "quay/debug") {
		t.Errorf("Mesh err = %v", err)
	}
}

// A node whose ztunnel holds no pod, or not half the node's pods of the
// mesh, is reported and nothing on it is evicted.
func TestMeshRefusesWrongZtunnel(t *testing.T) {
	r, kc := meshFixture(t)
	for _, p := range kc.pods {
		if p.Spec.NodeName == g2 {
			kc.notHeld[p.Metadata.UID] = true
		}
	}
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if len(kc.evicted) != 0 || err == nil || !strings.Contains(err.Error(), "istio-system/ztunnel-treasury-general-2 on treasury-general-2 holds no pod") {
		t.Errorf("evicted %v, err %v", kc.evicted, err)
	}

	r, kc = meshFixture(t)
	for _, p := range kc.pods {
		if strings.HasPrefix(p.Metadata.Name, "held-db-") && p.Metadata.Name != "held-db-0" {
			kc.notHeld[p.Metadata.UID] = true
		}
	}
	err = r.Mesh(context.Background(), meshOpts(kc, true))
	if len(kc.evicted) != 0 || err == nil || !strings.Contains(err.Error(), "6 of the 8 pods of the mesh on treasury-general-2 look outside it") {
		t.Errorf("evicted %v, err %v", kc.evicted, err)
	}
}

// An eviction a PodDisruptionBudget refuses is named, and the repair goes
// on with the next pod.
func TestMeshEvictionRefused(t *testing.T) {
	r, kc := meshFixture(t)
	kc.evictRefused["uid-keycloak-keycloak-db-1"] = 1
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if len(kc.evicted) != 0 || err == nil || !strings.Contains(err.Error(), "keycloak/keycloak-db-1 on treasury-general-2: eviction refused") {
		t.Errorf("evicted %v, err %v", kc.evicted, err)
	}
}

// A pod replaced since it was read is not evicted in its place: the
// eviction carries the old UID, which the API refuses, and that counts as
// gone.
func TestMeshEvictionPrecondition(t *testing.T) {
	r, kc := meshFixture(t)
	kc.pods = slices.DeleteFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "debug" || p.Metadata.Name == "thing-1" })
	x := &restarter{r: r, o: RestartOptions{Tools: kc, PollInterval: time.Millisecond}}
	i := slices.IndexFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "keycloak-db-1" })
	old := kc.pods[i]
	kc.pods[i].Metadata.UID = "uid-new"
	if gone, err := x.evict(context.Background(), old); err != nil || !gone {
		t.Errorf("evict of a replaced pod: gone %v, %v", gone, err)
	}
	if len(kc.evicted) != 0 || !slices.ContainsFunc(kc.pods, func(p kubePod) bool { return p.Metadata.UID == "uid-new" }) {
		t.Errorf("evicted the new pod: %v", kc.evicted)
	}
}

// A repair whose wait fails stops the evictions, and the run still reports
// every problem it found.
func TestMeshWaitFailureKeepsProblems(t *testing.T) {
	r, kc := meshFixture(t)
	kc.afterEvict["keycloak/keycloak-db-1"] = map[string]int{"clusters.postgresql.cnpg.io keycloak/keycloak-db": 1 << 30}
	p := losing(runningPod("keycloak", "more-db-1", g2, owned("Cluster", "keycloak-db")))
	kc.pods = append(kc.pods, p)
	kc.notHeld[p.Metadata.UID] = true
	o := meshOpts(kc, true)
	o.Timeout = 50 * time.Millisecond
	err := r.Mesh(context.Background(), o)
	for _, w := range []string{
		"keycloak/keycloak-db-1 on treasury-general-2: waiting for the Cluster of keycloak/keycloak-db-1",
		"keycloak/more-db-1 on treasury-general-2: not repaired, the repair of keycloak/keycloak-db-1 did not finish",
		"quay/debug on treasury-general-2: no controller owns it",
	} {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("Mesh err = %v, want %q", err, w)
		}
	}
	if !slices.Equal(kc.evicted, []string{"keycloak/keycloak-db-1"}) {
		t.Errorf("evicted %v", kc.evicted)
	}
}

// A node whose ztunnel cannot be read, or whose ztunnel pod is not
// Running, fails the check, naming the node.
func TestMeshUnjudged(t *testing.T) {
	r, kc := meshFixture(t)
	clear(kc.notHeld)
	kc.dumpErr = 1
	err := r.Mesh(context.Background(), meshOpts(kc, true))
	if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), "treasury-general-1: port-forward: connection refused") {
		t.Errorf("Mesh err = %v", err)
	}

	r, kc = meshFixture(t)
	clear(kc.notHeld)
	i := slices.IndexFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "ztunnel-treasury-general-3" })
	kc.pods[i].Status.Phase = "Pending"
	err = r.Mesh(context.Background(), meshOpts(kc, true))
	if !errors.Is(err, ErrOutsideMesh) || !strings.Contains(err.Error(), "istio-system/ztunnel-treasury-general-3 on treasury-general-3 is Pending") {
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

// A Job's pod outside the mesh is named, not evicted: an eviction counts
// against the Job's backoffLimit.
func TestWhyNotRepairedJob(t *testing.T) {
	p := runningPod("a", "report-1", g2, owned("Job", "report"))
	if why := whyNotRepaired(p); !strings.Contains(why, "its Job report would count an eviction against its backoffLimit") {
		t.Errorf("whyNotRepaired = %q", why)
	}
}

// restartMeshFixture is restart on treasury-general-2 alone, with the
// survivors, and a short mesh timeout.
func restartMeshFixture(t *testing.T) (*Runner, *fakeCluster, RestartOptions) {
	r, _, _, kc := restartFixture(t)
	survivors(kc)
	o := restartOpts(kc, ModeReboot)
	o.Nodes = []string{g2, "treasury-general-3"}
	o.MeshTimeout = 50 * time.Millisecond
	return r, kc, o
}

// An eviction a PodDisruptionBudget keeps refusing is tried for the mesh
// timeout, then the pod is named and left, and the restart goes on to the
// next node rather than spend the node's timeout on it.
func TestRestartMeshEvictionRefusedTooLong(t *testing.T) {
	r, kc, o := restartMeshFixture(t)
	kc.evictRefused["uid-keycloak-keycloak-db-1"] = 1 << 30
	err := r.Restart(context.Background(), o)
	if err == nil || !errors.Is(err, ErrOutsideMesh) ||
		!strings.Contains(err.Error(), "keycloak/keycloak-db-1 on treasury-general-2: eviction refused: Error from server (TooManyRequests)") ||
		!strings.Contains(err.Error(), ", for 50ms") {
		t.Errorf("Restart err = %v\n%s", err, output(r))
	}
	if len(kc.evicted) != 0 || !strings.Contains(output(r), "restarted treasury-general-2, treasury-general-3") {
		t.Errorf("evicted %v\n%s", kc.evicted, output(r))
	}
}

// An eviction that fails other than by a refusal, such as a webhook's
// denial, is named and left at once.
func TestRestartMeshEvictionFails(t *testing.T) {
	r, kc, o := restartMeshFixture(t)
	kc.evictFail["uid-keycloak-keycloak-db-1"] = "Error from server (Forbidden): admission webhook denied the request"
	err := r.Restart(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "keycloak/keycloak-db-1 on treasury-general-2: eviction failed: Error from server (Forbidden)") {
		t.Errorf("Restart err = %v\n%s", err, output(r))
	}
	if n := strings.Count(strings.Join(kc.log, "\n"), "kubectl evict keycloak/keycloak-db-1"); n != 1 {
		t.Errorf("tried the eviction %d times, want once", n)
	}
	if !strings.Contains(output(r), "restarted treasury-general-2, treasury-general-3") {
		t.Errorf("did not go on:\n%s", output(r))
	}
}

// A workload short of its replicas before the eviction is waited for only
// until it is back where it was, not to its full spec.
func TestMeshRepairWaitsOnlyToWhereItWas(t *testing.T) {
	r, kc := meshFixture(t)
	kc.pods = slices.DeleteFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "debug" || p.Metadata.Name == "thing-1" })
	p := losing(runningPod("quay", "web-1", g2, owned("ReplicaSet", "web-abc")))
	kc.pods = append(kc.pods, p)
	kc.notHeld[p.Metadata.UID] = true
	for i := range 2 {
		kc.pods = append(kc.pods, meshed(runningPod("keycloak", fmt.Sprintf("held-more-%d", i), g2, owned("Cluster", "held-db"))))
	}
	kc.objects["replicaset quay/web-abc"] = kubeObject{Metadata: objectMeta{Name: "web-abc", Namespace: "quay", OwnerReferences: owned("Deployment", "web")}}
	// Two asked for, one available: the other replica is Pending.
	two := int32(2)
	kc.objects["deployment quay/web"] = kubeWorkload{Kind: "Deployment", Metadata: objectMeta{Name: "web", Namespace: "quay", Generation: 1}, Spec: workloadSpec{Replicas: &two},
		Status: workloadStatus{ObservedGeneration: 1, ReadyReplicas: 1, AvailableReplicas: 1}}
	kc.afterEvict["quay/web-1"] = map[string]int{"deployment quay/web": 2}
	if err := r.Mesh(context.Background(), meshOpts(kc, true)); err != nil {
		t.Fatalf("Mesh: %v\n%s", err, output(r))
	}
	if !slices.Contains(kc.evicted, "quay/web-1") || !strings.Contains(output(r), "evicted 2 pods") {
		t.Errorf("evicted %v\n%s", kc.evicted, output(r))
	}
}

// A pod gone, or replaced, before its eviction is said to be already gone,
// not evicted.
func TestRepairAlreadyGone(t *testing.T) {
	r, kc := meshFixture(t)
	x := &restarter{r: r, o: RestartOptions{Tools: kc, PollInterval: time.Millisecond}}
	i := slices.IndexFunc(kc.pods, func(p kubePod) bool { return p.Metadata.Name == "keycloak-db-1" })
	old := kc.pods[i]
	kc.pods[i].Metadata.UID = "uid-new"
	if err := x.repair(context.Background(), old); err != nil {
		t.Fatal(err)
	}
	if out := output(r); !strings.Contains(out, "keycloak/keycloak-db-1 on treasury-general-2, outside the mesh, is already gone") || strings.Contains(out, "evicted") {
		t.Errorf("output:\n%s", out)
	}
}
