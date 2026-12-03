package talos

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// The mesh check. A pod that outlives its node's reboot can come back
// outside Istio's ambient mesh: its sandbox is made again before
// istio-cni-node chains itself into the node's CNI configuration, so the pod
// gets its network from Cilium alone, and istio-cni-node's reconcile at its
// start cannot find the pod's new network namespace ("can't find netns for
// pod"). The pod keeps the annotation that says it is in the mesh, but the
// node's ztunnel does not hold it, so its traffic carries no identity and its
// own AuthorizationPolicy is not enforced. Istio's repair controller does not
// cover ambient pods. holos/README.md, Trusting the root on the workers, has
// the history.
//
// The check compares, node by node, the pods istio-cni enrols with the pods
// the node's ztunnel holds, the keys of workloadState in its config_dump,
// which are pod UIDs. A pod that is enrolled and not held is outside the
// mesh. The repair evicts such a pod, so its controller makes it again, and
// istio-cni adds the new pod to the mesh while it makes its sandbox.

const (
	// meshNamespace holds ztunnel and istio-cni-node.
	meshNamespace = "istio-system"
	ztunnelDS     = "ztunnel"
	istioCNIDS    = "istio-cni-node"
	// ztunnelAdminPort serves config_dump on the ztunnel pod's loopback
	// only, so the API server's pod proxy cannot reach it (connection
	// refused, tried on marina on 2026-12-02); a port-forward can.
	ztunnelAdminPort = 15000

	// redirectionAnnotation is what istio-cni sets on a pod it has added
	// to the mesh.
	redirectionAnnotation = "ambient.istio.io/redirection"
	// dataplaneModeLabel puts a namespace or a pod in the ambient mesh
	// ("ambient") or keeps a pod out of it ("none").
	dataplaneModeLabel = "istio.io/dataplane-mode"
	// sidecarStatusAnnotation marks a pod with a sidecar, which ambient
	// leaves alone.
	sidecarStatusAnnotation = "sidecar.istio.io/status"

	// DefaultMeshGrace is how long a pod's sandbox, and the node's ztunnel
	// and istio-cni-node, must have been up before the check judges the
	// pod. istio-cni adds a pod to the mesh while its sandbox is made, so a
	// pod held by then is held at once; the grace covers the API's view
	// lagging the node's, and clock skew between this machine and the
	// cluster.
	DefaultMeshGrace = 30 * time.Second
	// DefaultMeshTimeout bounds the repair of one pod: its eviction, the
	// wait for it to be gone, and the wait for its workload to be
	// available again.
	DefaultMeshTimeout = 5 * time.Minute
	// DefaultMeshMaxRepairs is how many pods one run of mesh -repair, or
	// restart on one node, evicts at most. More pods outside the mesh than
	// this is more likely a fault of the mesh than of the pods, and is
	// for a person to look at.
	DefaultMeshMaxRepairs = 3
	// meshMaxOutsideShare is the share of a node's pods of the mesh that
	// may be outside it for the repair to evict them. When more are
	// outside, the ztunnel's view is more likely wrong than the pods: it is
	// reported and nothing is evicted.
	meshMaxOutsideShare = 0.5

	// portForwardTimeout bounds one read of a ztunnel's config_dump.
	portForwardTimeout = 30 * time.Second
)

// excludedNamespaces are the namespaces istio-cni never enrols a pod of,
// the chart's cni.excludeNamespaces, which the platform keeps.
var excludedNamespaces = []string{"kube-system"}

// ZtunnelReader reads a ztunnel pod's config_dump, from its admin port.
// ExecTools reads it through kubectl port-forward; the tests use a fake.
type ZtunnelReader interface {
	ZtunnelConfigDump(ctx context.Context, namespace, pod string) ([]byte, error)
}

// forwarding is the line kubectl port-forward prints once it listens.
var forwarding = regexp.MustCompile(`^Forwarding from 127\.0\.0\.1:(\d+) -> `)

// ZtunnelConfigDump runs kubectl port-forward to the pod's admin port on a
// local port of the kernel's choosing, reads /config_dump through it, and
// stops the port-forward. It reads, and changes nothing.
func (t ExecTools) ZtunnelConfigDump(ctx context.Context, namespace, pod string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, portForwardTimeout)
	defer cancel()
	args := []string{"port-forward", "-n", namespace, "pod/" + pod, "--address", "127.0.0.1", fmt.Sprintf(":%d", ztunnelAdminPort)}
	what := "kubectl " + strings.Join(args, " ")
	cmd := exec.CommandContext(ctx, t.KubectlPath, args...)
	if len(t.Env) > 0 {
		cmd.Env = append(os.Environ(), t.Env...)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	// stop ends kubectl and waits for it, and so for exec's copy of its
	// stderr: stderr is read only after stop.
	// read ends once kubectl's stdout does, which stop's cancel brings
	// about, and Wait closes that pipe, so stop waits for read first.
	read := make(chan struct{})
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			<-read
			cmd.Wait()
		})
	}
	defer stop()
	port := make(chan string, 1)
	go func() {
		defer close(read)
		sc := bufio.NewScanner(stdout)
		found := false
		for sc.Scan() {
			if m := forwarding.FindStringSubmatch(sc.Text()); m != nil && !found {
				found = true
				port <- m[1]
			}
		}
		// Drained to the end, so kubectl never blocks on a full pipe.
		io.Copy(io.Discard, stdout)
		close(port)
	}()
	var p string
	select {
	case got, ok := <-port:
		if !ok {
			stop()
			return nil, &toolError{cmd: what, err: errors.New("exited before it listened"), stderr: stderr.String()}
		}
		p = got
	case <-ctx.Done():
		err := ctx.Err()
		stop()
		return nil, &toolError{cmd: what, err: err, stderr: stderr.String()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+p+"/config_dump", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: reading config_dump: %w", what, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: reading config_dump: %w", what, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: config_dump: %s", what, resp.Status)
	}
	return body, nil
}

// heldPods returns the UIDs of the pods a ztunnel's config_dump holds in
// state Up; a pod in any other state, such as Pending, is not held. A dump
// without workloadState is an error, so a failed read never reads as a
// ztunnel holding nothing; an empty one holds nothing, as on a node where no
// pod of the mesh runs.
func heldPods(dump []byte) (map[string]bool, error) {
	var d struct {
		WorkloadState map[string]struct {
			State string `json:"state"`
		} `json:"workloadState"`
	}
	if err := json.Unmarshal(dump, &d); err != nil {
		return nil, fmt.Errorf("decoding config_dump: %w", err)
	}
	if d.WorkloadState == nil {
		return nil, errors.New("config_dump has no workloadState")
	}
	held := map[string]bool{}
	for uid, w := range d.WorkloadState {
		if w.State == "Up" {
			held[uid] = true
		}
	}
	return held, nil
}

// enrolled reports whether istio-cni adds p to the ambient mesh, by the
// chart's ambient.enabledSelectors and the annotation it sets on the pods
// it has added. nsLabels are the labels of p's namespace.
func enrolled(p kubePod, nsLabels map[string]string) bool {
	switch {
	case p.Spec.HostNetwork, slices.Contains(excludedNamespaces, p.Metadata.Namespace):
		return false
	case p.Metadata.Annotations[redirectionAnnotation] == "enabled":
		return true
	case p.Metadata.Annotations[redirectionAnnotation] != "",
		p.Metadata.Annotations[sidecarStatusAnnotation] != "":
		return false
	}
	switch p.Metadata.Labels[dataplaneModeLabel] {
	case "ambient":
		return true
	case "none":
		return false
	}
	return nsLabels[dataplaneModeLabel] == "ambient"
}

// conditionSince returns when a condition of typ last turned True, and
// whether it is True.
func conditionSince(cs []condition, typ string) (time.Time, bool) {
	for _, c := range cs {
		if c.Type == typ && c.Status == "True" {
			t, _ := time.Parse(time.RFC3339, c.LastTransitionTime)
			return t, true
		}
	}
	return time.Time{}, false
}

// sandboxSince returns when p's sandbox, with its network, was made: the
// PodReadyToStartContainers condition, or Ready for a kubelet that does not
// report it.
func sandboxSince(p kubePod) (time.Time, bool) {
	if t, ok := conditionSince(p.Status.Conditions, "PodReadyToStartContainers"); ok {
		return t, true
	}
	return conditionSince(p.Status.Conditions, "Ready")
}

// meshNode is what one read of a node found.
type meshNode struct {
	node    string
	ztunnel string
	// wait, when set, says why the node cannot be judged yet, such as its
	// ztunnel having just started; the rest is empty.
	wait string
	// held is how many pods the ztunnel holds, and heldEnrolled how many
	// of the pods on the node istio-cni enrols it holds.
	held, heldEnrolled int
	// outside are enrolled pods the ztunnel does not hold, up for longer
	// than the grace.
	outside []kubePod
	// young are enrolled pods it does not hold yet, too new to judge.
	young []kubePod
}

// refusal says why the pods outside the mesh on the node are not to be
// evicted, or is "": a ztunnel that holds no pod, or that does not hold
// more than meshMaxOutsideShare of the node's pods of the mesh, is more
// likely wrong itself, and evicting every pod it does not hold would take
// the node's workloads down to no gain.
func (m meshNode) refusal() string {
	n := len(m.outside)
	switch {
	case n == 0:
		return ""
	case m.held == 0:
		return fmt.Sprintf("%s/%s on %s holds no pod, so all %d pods of the mesh there look outside it; not repairing them: look at the ztunnel and istio-cni-node on %s", meshNamespace, m.ztunnel, m.node, n, m.node)
	case float64(n) > meshMaxOutsideShare*float64(n+m.heldEnrolled):
		return fmt.Sprintf("%d of the %d pods of the mesh on %s look outside it, more than %.0f%%; not repairing them: look at %s/%s and istio-cni-node on %s", n, n+m.heldEnrolled, m.node, meshMaxOutsideShare*100, meshNamespace, m.ztunnel, m.node)
	}
	return ""
}

// meshDSPod finds the pod of an istio-system DaemonSet on the node, in any
// phase, preferring one that is Running and not being deleted, as there can
// be two while the DaemonSet rolls.
func meshDSPod(pods []kubePod, ds string) (kubePod, bool) {
	var found []kubePod
	for _, p := range pods {
		if c, ok := controller(p.Metadata); ok && c.Kind == "DaemonSet" && c.Name == ds && p.Metadata.Namespace == meshNamespace {
			found = append(found, p)
		}
	}
	for _, p := range found {
		if running(p) {
			return p, true
		}
	}
	if len(found) > 0 {
		return found[0], true
	}
	return kubePod{}, false
}

// running reports whether a pod runs and is not being deleted.
func running(p kubePod) bool {
	return p.Status.Phase == "Running" && p.Metadata.DeletionTimestamp == ""
}

// readMesh reads node's ztunnel and judges the pods on the node, which are
// pods, against it. It returns ok false when the node has no ztunnel pod in
// any phase, as a control plane has not. A ztunnel or istio-cni-node pod
// that is not Running, is being deleted, or has been Ready for less than the
// grace makes the node wait.
func readMesh(ctx context.Context, zr ZtunnelReader, node string, pods []kubePod, nsLabels map[string]map[string]string, grace time.Duration) (meshNode, bool, error) {
	m := meshNode{node: node}
	zt, ok := meshDSPod(pods, ztunnelDS)
	if !ok {
		return m, false, nil
	}
	m.ztunnel = zt.Metadata.Name
	now := time.Now()
	// A ztunnel or istio-cni-node just started may not hold every pod
	// yet, so neither is judged until both have been Ready for the grace.
	for _, ds := range []string{ztunnelDS, istioCNIDS} {
		p, ok := meshDSPod(pods, ds)
		if !ok {
			continue
		}
		name := meshNamespace + "/" + p.Metadata.Name + " on " + node
		since, ready := conditionSince(p.Status.Conditions, "Ready")
		switch {
		case p.Metadata.DeletionTimestamp != "":
			m.wait = name + " is being deleted"
		case p.Status.Phase != "Running":
			m.wait = name + " is " + cmp(p.Status.Phase, "in no phase")
		case !ready:
			m.wait = name + " is not Ready"
		case now.Sub(since) < grace:
			m.wait = fmt.Sprintf("%s has been Ready for less than %s", name, grace)
		}
		if m.wait != "" {
			return m, true, nil
		}
	}
	dump, err := zr.ZtunnelConfigDump(ctx, meshNamespace, m.ztunnel)
	if err != nil {
		return m, true, err
	}
	held, err := heldPods(dump)
	if err != nil {
		return m, true, fmt.Errorf("%s/%s on %s: %w", meshNamespace, m.ztunnel, node, err)
	}
	m.held = len(held)
	for _, p := range pods {
		if p.Spec.NodeName != node || !running(p) || !enrolled(p, nsLabels[p.Metadata.Namespace]) {
			continue
		}
		if held[p.Metadata.UID] {
			m.heldEnrolled++
			continue
		}
		if since, ok := sandboxSince(p); ok && now.Sub(since) >= grace {
			m.outside = append(m.outside, p)
		} else {
			m.young = append(m.young, p)
		}
	}
	return m, true, nil
}

// cmp is s, or else if s is empty.
func cmp(s, orElse string) string {
	if s == "" {
		return orElse
	}
	return s
}

// namespaceLabels reads every namespace's labels.
func (x *restarter) namespaceLabels(ctx context.Context) (map[string]map[string]string, error) {
	l, err := kubeGet[kubeList[kubeObject]](ctx, x, "namespaces", "-o", "json")
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	for _, n := range l.Items {
		out[n.Metadata.Name] = n.Metadata.Labels
	}
	return out, nil
}

// zr is the tools as a ZtunnelReader, or an error that says they cannot
// read a ztunnel.
func (x *restarter) zr() (ZtunnelReader, error) {
	zr, ok := x.o.Tools.(ZtunnelReader)
	if !ok {
		return nil, errors.New("the tools cannot read a ztunnel's config_dump")
	}
	return zr, nil
}

// podNames is the pods as ns/name, joined.
func podNames(pods []kubePod) string {
	var out []string
	for _, p := range pods {
		out = append(out, key(p.Metadata))
	}
	return strings.Join(out, ", ")
}

// cnpgGroup is CloudNativePG's API group, whose Cluster owns its database
// pods, as keycloak-db-1.
const cnpgGroup = "postgresql.cnpg.io"

// remakes reports whether the controller c makes a pod again once it is
// evicted, and is one whose availability the repair can wait for: a
// ReplicaSet, a StatefulSet, a DaemonSet, or CloudNativePG's Cluster.
// Another owner may not, and its pod is named, not evicted. A Job is not
// one: an evicted pod counts against its backoffLimit and can fail it.
func remakes(c ownerReference) bool {
	group, _, _ := strings.Cut(c.APIVersion, "/")
	if !strings.Contains(c.APIVersion, "/") {
		group = "" // the core group, as v1
	}
	switch c.Kind {
	case "ReplicaSet", "StatefulSet", "DaemonSet":
		return group == "apps"
	case "Cluster":
		return group == cnpgGroup
	}
	return false
}

// whyNotRepaired says why the repair leaves p, outside the mesh, as it is,
// or is "" when it can evict it.
func whyNotRepaired(p kubePod) string {
	c, ok := controller(p.Metadata)
	switch {
	case !ok:
		return "no controller owns it to make it again: delete and recreate it by hand"
	case c.Kind == "Job":
		return fmt.Sprintf("its Job %s would count an eviction against its backoffLimit: delete it by hand once the Job can spare it", c.Name)
	case !remakes(c):
		return fmt.Sprintf("its owner, %s %s (%s), is not one the repair knows to make it again: delete it by hand if it does", c.Kind, c.Name, c.APIVersion)
	}
	return ""
}

var (
	// errEviction is a repair that failed before anything changed: the
	// eviction, or the read of the owner before it, failed.
	errEviction = errors.New("eviction failed")
	// errEvictionRefused is an eviction the API refused for a
	// PodDisruptionBudget, which a later try may pass. It is an
	// errEviction too.
	errEvictionRefused = errors.New("eviction refused")
)

// evictionError is a repair that changed nothing; refused is one the API
// refused for a PodDisruptionBudget.
type evictionError struct {
	refused bool
	msg     string
}

func (e *evictionError) Error() string {
	if e.refused {
		return errEvictionRefused.Error() + ": " + e.msg
	}
	return errEviction.Error() + ": " + e.msg
}

func (e *evictionError) Is(target error) bool {
	return target == errEviction || e.refused && target == errEvictionRefused
}

// evict evicts p through the Eviction API, so its PodDisruptionBudgets are
// honored, with the pod's UID as a precondition, so a pod made since under
// the same name is never evicted in its place. It reports gone when the pod
// was gone, or had another UID, already: that is no error.
func (x *restarter) evict(ctx context.Context, p kubePod) (gone bool, err error) {
	body, err := json.Marshal(map[string]any{
		"apiVersion": "policy/v1",
		"kind":       "Eviction",
		"metadata":   map[string]string{"name": p.Metadata.Name, "namespace": p.Metadata.Namespace},
		"deleteOptions": map[string]any{
			"preconditions": map[string]string{"uid": p.Metadata.UID},
		},
	})
	if err != nil {
		return false, err
	}
	f, err := os.CreateTemp("", "talosvm-eviction-*.json")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(body); err != nil {
		f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	path := "/api/v1/namespaces/" + p.Metadata.Namespace + "/pods/" + p.Metadata.Name + "/eviction"
	_, err = x.kubectl(ctx, "create", "--raw", path, "-f", f.Name())
	var te *toolError
	switch {
	case err == nil:
		return false, nil
	case errors.As(err, &te) && (strings.Contains(te.stderr, "(NotFound)") || strings.Contains(te.stderr, "(Conflict)")):
		// Gone, or replaced by a pod of another UID.
		return true, nil
	case errors.As(err, &te) && strings.Contains(te.stderr, "(TooManyRequests)"):
		return false, &evictionError{refused: true, msg: shortError(err)}
	}
	return false, &evictionError{msg: shortError(err)}
}

// ownerState is how many pods a pod's workload has available, of how many
// it asks for, and whether its status is of its current spec.
type ownerState struct {
	have, want int32
	current    bool
	how        string
}

// ownerReady reads the workload that owns a pod through c, in namespace ns:
// a ReplicaSet's Deployment, or the ReplicaSet itself without one, a
// StatefulSet, a DaemonSet, or a CloudNativePG Cluster.
func (x *restarter) ownerReady(ctx context.Context, ns string, c ownerReference) (ownerState, error) {
	switch c.Kind {
	case "ReplicaSet", "Deployment", "StatefulSet":
		w, err := kubeGet[kubeWorkload](ctx, x, strings.ToLower(c.Kind), c.Name, "-n", ns, "-o", "json")
		if err != nil {
			return ownerState{}, err
		}
		if d, ok := controller(w.Metadata); ok && c.Kind == "ReplicaSet" && d.Kind == "Deployment" {
			return x.ownerReady(ctx, ns, d)
		}
		s := ownerState{want: 1, have: w.Status.ReadyReplicas, current: w.Status.ObservedGeneration >= w.Metadata.Generation}
		if w.Spec.Replicas != nil {
			s.want = *w.Spec.Replicas
		}
		if c.Kind == "Deployment" {
			s.have = w.Status.AvailableReplicas
		}
		s.how = fmt.Sprintf("%s %s/%s %d/%d available", c.Kind, ns, c.Name, s.have, s.want)
		return s, nil
	case "DaemonSet":
		d, err := kubeGet[struct {
			Metadata objectMeta `json:"metadata"`
			Status   struct {
				ObservedGeneration     int64 `json:"observedGeneration"`
				DesiredNumberScheduled int32 `json:"desiredNumberScheduled"`
				NumberAvailable        int32 `json:"numberAvailable"`
			} `json:"status"`
		}](ctx, x, "daemonset", c.Name, "-n", ns, "-o", "json")
		if err != nil {
			return ownerState{}, err
		}
		return ownerState{have: d.Status.NumberAvailable, want: d.Status.DesiredNumberScheduled, current: d.Status.ObservedGeneration >= d.Metadata.Generation,
			how: fmt.Sprintf("DaemonSet %s/%s %d/%d available", ns, c.Name, d.Status.NumberAvailable, d.Status.DesiredNumberScheduled)}, nil
	case "Cluster":
		cl, err := kubeGet[struct {
			Spec struct {
				Instances int32 `json:"instances"`
			} `json:"spec"`
			Status struct {
				ReadyInstances int32 `json:"readyInstances"`
			} `json:"status"`
		}](ctx, x, "clusters."+cnpgGroup, c.Name, "-n", ns, "-o", "json")
		if err != nil {
			return ownerState{}, err
		}
		return ownerState{have: cl.Status.ReadyInstances, want: cl.Spec.Instances, current: true,
			how: fmt.Sprintf("Cluster %s/%s %d/%d instances ready", ns, c.Name, cl.Status.ReadyInstances, cl.Spec.Instances)}, nil
	}
	return ownerState{}, fmt.Errorf("%s %s: not a workload the repair waits for", c.Kind, c.Name)
}

// gone reports whether the pod with uid is no longer in pods.
func gone(pods []kubePod, uid string) bool {
	return !slices.ContainsFunc(pods, func(p kubePod) bool { return p.Metadata.UID == uid })
}

// repair evicts one pod outside the mesh, then waits until it is gone and
// its workload has as many pods available as it had before the eviction,
// or all it asks for if fewer, so the next repair never takes a second
// replica of the same workload down while the first is still coming back,
// and a workload that was short before is not waited for past where it
// was. Its controller makes the pod again, through a new sandbox made while
// istio-cni-node runs, so in the mesh. An error that is errEviction changed
// nothing.
func (x *restarter) repair(ctx context.Context, p kubePod) error {
	c, _ := controller(p.Metadata)
	before, err := x.ownerReady(ctx, p.Metadata.Namespace, c)
	if err != nil {
		return &evictionError{msg: "reading its " + c.Kind + ": " + shortError(err)}
	}
	target := min(before.have, before.want)
	already, err := x.evict(ctx, p)
	if err != nil {
		return err
	}
	if already {
		x.r.logf("      %s on %s, outside the mesh, is already gone", key(p.Metadata), p.Spec.NodeName)
	} else {
		x.r.logf("      evicted %s on %s, outside the mesh; its %s %s makes it again", key(p.Metadata), p.Spec.NodeName, c.Kind, c.Name)
	}
	err = x.poll(ctx, key(p.Metadata)+" to be gone", func(ctx context.Context) (bool, string, error) {
		pods, err := kubeGet[kubeList[kubePod]](ctx, x, "pods", "-n", p.Metadata.Namespace, "-o", "json")
		if err != nil {
			return false, "", err
		}
		return gone(pods.Items, p.Metadata.UID), "waiting for " + key(p.Metadata) + ", evicted, to be gone", nil
	})
	if err != nil {
		return err
	}
	return x.poll(ctx, "the "+c.Kind+" of "+key(p.Metadata), func(ctx context.Context) (bool, string, error) {
		s, err := x.ownerReady(ctx, p.Metadata.Namespace, c)
		if err != nil {
			return false, "", err
		}
		return s.current && s.have >= target, fmt.Sprintf("waiting for %s, back to %d", s.how, target), nil
	})
}

// meshStep is a restart's step after the cleanup: it waits until node's
// ztunnel holds every pod of the mesh on the node, and evicts, one at a
// time, each pod outside the mesh whose controller makes it again, waiting
// for the pod to be gone and its workload available before the next. A pod
// it does not repair, which no known controller owns, which is past the cap
// of repairs, which a ztunnel that looks wrong does not hold
// (meshNode.refusal), whose eviction failed, or whose eviction a
// PodDisruptionBudget refused for longer than the mesh timeout, is named
// once, kept in t.left and not waited for. While it waits, it names the
// pods it waits on.
func (x *restarter) meshStep(ctx context.Context, t *restartNode) error {
	zr, err := x.zr()
	if err != nil {
		return err
	}
	name := t.name()
	grace, max, timeout := x.o.MeshGrace, x.o.MeshMaxRepairs, x.o.MeshTimeout
	if grace == 0 {
		grace = DefaultMeshGrace
	}
	if max == 0 {
		max = DefaultMeshMaxRepairs
	}
	if timeout == 0 {
		timeout = DefaultMeshTimeout
	}
	repaired := 0
	named := map[string]bool{}
	refused := map[string]time.Time{} // when each pod's eviction was first refused
	leave := func(p kubePod, why string) {
		if named[p.Metadata.UID] {
			return
		}
		named[p.Metadata.UID] = true
		t.left = append(t.left, fmt.Sprintf("%s on %s: %s", key(p.Metadata), name, why))
		x.r.logf("      %s on %s is outside the mesh, not repaired: %s", key(p.Metadata), name, why)
	}
	return x.poll(ctx, "the mesh on "+name, func(ctx context.Context) (bool, string, error) {
		pods, err := x.podsOn(ctx, name)
		if err != nil {
			return false, "", err
		}
		if _, ok := meshDSPod(pods, ztunnelDS); !ok {
			x.r.logf("      no ztunnel pod on %s", name)
			return true, "", nil
		}
		ns, err := x.namespaceLabels(ctx)
		if err != nil {
			return false, "", err
		}
		m, _, err := readMesh(ctx, zr, name, pods, ns, grace)
		switch {
		case err != nil:
			return false, "", err
		case m.wait != "":
			return false, m.wait, nil
		}
		var todo []kubePod
		if why := m.refusal(); why != "" {
			for _, p := range m.outside {
				leave(p, why)
			}
		} else {
			for _, p := range m.outside {
				switch why := whyNotRepaired(p); {
				case named[p.Metadata.UID]:
				case why != "":
					leave(p, why)
				case repaired >= max:
					leave(p, fmt.Sprintf("restart evicts at most %d pods on one node: run talosvm mesh, and look at why so many are outside", max))
				default:
					todo = append(todo, p)
				}
			}
		}
		if len(todo) > 0 {
			p := todo[0]
			rctx, cancel := context.WithTimeout(ctx, timeout)
			err := x.repair(rctx, p)
			cancel()
			switch {
			case errors.Is(err, errEvictionRefused):
				first, ok := refused[p.Metadata.UID]
				if !ok {
					first = time.Now()
					refused[p.Metadata.UID] = first
				}
				if time.Since(first) >= timeout {
					leave(p, fmt.Sprintf("%v, for %s", err, timeout))
					return false, "", nil
				}
				return false, "outside the mesh on " + name + ": " + podNames(todo) + "; " + err.Error(), nil
			case errors.Is(err, errEviction):
				leave(p, err.Error())
				return false, "", nil
			case err != nil:
				return false, "", err
			}
			repaired++
			return false, key(p.Metadata) + " is back; reading ztunnel " + m.ztunnel + " again", nil
		}
		if len(m.young) > 0 {
			return false, "not held by ztunnel " + m.ztunnel + " yet, too new to judge: " + podNames(m.young), nil
		}
		if len(named) > 0 {
			x.r.logf("      %s holds every pod of the mesh on %s but the %d named", m.ztunnel, name, len(named))
		} else {
			x.r.logf("      %s holds every pod of the mesh on %s", m.ztunnel, name)
		}
		return true, "", nil
	})
}

// MeshOptions are the mesh check's settings.
type MeshOptions struct {
	// Repair evicts, one at a time, each pod outside the mesh whose
	// controller makes it again, and waits for it to be gone and its
	// workload available before the next. Without it the check changes
	// nothing.
	Repair bool
	// Grace is how long a pod, and the node's ztunnel and istio-cni-node,
	// must have been up before the pod is judged. Zero means
	// DefaultMeshGrace.
	Grace time.Duration
	// Timeout bounds the repair of one pod. Zero means DefaultMeshTimeout.
	Timeout time.Duration
	// MaxRepairs is how many pods a run evicts at most. Zero means
	// DefaultMeshMaxRepairs.
	MaxRepairs int
	// Tools runs kubectl, and must read a ztunnel's config_dump too.
	Tools Tools
	// PollInterval is how often a wait looks again. Zero means five
	// seconds.
	PollInterval time.Duration
}

// ErrOutsideMesh is what Mesh and Restart fail with when a pod is left
// outside the mesh, or a node could not be judged.
var ErrOutsideMesh = errors.New("not every pod of the mesh is in it")

// Mesh checks every node with a ztunnel pod: each pod istio-cni enrols,
// running there for longer than the grace, must be held by that node's
// ztunnel. It reads each node's pods again just before its ztunnel, and
// prints each pod outside the mesh. With Repair it evicts each one whose
// controller makes it again, one at a time, at most MaxRepairs, waiting for
// each to be gone and its workload available before the next; it evicts none
// on a node whose ztunnel looks wrong (meshNode.refusal), and names the rest
// for the operator. It fails with ErrOutsideMesh when it leaves a pod outside
// the mesh, or a node cannot be judged, as when its ztunnel or
// istio-cni-node is not Running or too new, or its ztunnel cannot be read;
// run it again then.
func (r *Runner) Mesh(ctx context.Context, o MeshOptions) error {
	if o.Tools == nil {
		return errors.New("mesh: no kubectl to run")
	}
	x := &restarter{r: r, o: RestartOptions{Tools: o.Tools, PollInterval: o.PollInterval}}
	zr, err := x.zr()
	if err != nil {
		return err
	}
	grace, timeout, max := o.Grace, o.Timeout, o.MaxRepairs
	if grace == 0 {
		grace = DefaultMeshGrace
	}
	if timeout == 0 {
		timeout = DefaultMeshTimeout
	}
	if max == 0 {
		max = DefaultMeshMaxRepairs
	}
	// The nodes to check are those with a ztunnel pod, in any phase.
	mesh, err := kubeGet[kubeList[kubePod]](ctx, x, "pods", "-n", meshNamespace, "-o", "json")
	if err != nil {
		return err
	}
	var nodes []string
	for _, p := range mesh.Items {
		if c, ok := controller(p.Metadata); ok && c.Kind == "DaemonSet" && c.Name == ztunnelDS && p.Spec.NodeName != "" && !slices.Contains(nodes, p.Spec.NodeName) {
			nodes = append(nodes, p.Spec.NodeName)
		}
	}
	slices.Sort(nodes)
	ns, err := x.namespaceLabels(ctx)
	if err != nil {
		return err
	}
	var problems []string
	repaired, checked := 0, 0
	stopped := "" // why the repairs stopped, once they have
	for _, node := range nodes {
		pods, err := x.podsOn(ctx, node)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", node, shortError(err)))
			continue
		}
		m, ok, err := readMesh(ctx, zr, node, pods, ns, grace)
		switch {
		case !ok:
			problems = append(problems, node+": its ztunnel pod is gone; run it again")
			continue
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s: %s", node, shortError(err)))
			continue
		case m.wait != "":
			problems = append(problems, m.wait)
			continue
		}
		checked++
		if len(m.young) > 0 {
			r.logf("%s: too new to judge: %s", node, podNames(m.young))
		}
		refusal := m.refusal()
		if refusal != "" {
			problems = append(problems, refusal)
		}
		for _, p := range m.outside {
			r.logf("%s: %s is outside the mesh", node, key(p.Metadata))
			at := key(p.Metadata) + " on " + node
			why := whyNotRepaired(p)
			switch {
			case why != "":
				problems = append(problems, at+": "+why)
			case !o.Repair, refusal != "":
				problems = append(problems, at)
			case stopped != "":
				problems = append(problems, at+": not repaired, "+stopped)
			case repaired >= max:
				stopped = fmt.Sprintf("past the cap of %d evictions in one run; run it again once those are back, and look at why so many are outside", max)
				problems = append(problems, at+": not repaired, "+stopped)
			default:
				rctx, cancel := context.WithTimeout(ctx, timeout)
				err := x.repair(rctx, p)
				cancel()
				if err != nil {
					problems = append(problems, fmt.Sprintf("%s: %v", at, err))
					if !errors.Is(err, errEviction) {
						// Evict nothing more while this one may still be
						// coming back.
						stopped = "the repair of " + key(p.Metadata) + " did not finish"
					}
					continue
				}
				repaired++
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrOutsideMesh, strings.Join(problems, "; "))
	}
	if repaired > 0 {
		r.logf("evicted %d pods outside the mesh; their controllers made them again, in the mesh", repaired)
		return nil
	}
	r.logf("every pod of the mesh is held by its node's ztunnel, on %d nodes", checked)
	return nil
}
