package talos

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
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
// mesh.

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
	// DefaultMeshTimeout bounds the wait for one deleted pod to be gone.
	DefaultMeshTimeout = 2 * time.Minute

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
	defer func() {
		cancel()
		cmd.Wait()
	}()
	port := make(chan string, 1)
	go func() {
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
			return nil, &toolError{cmd: what, err: errors.New("exited before it listened"), stderr: stderr.String()}
		}
		p = got
	case <-ctx.Done():
		return nil, &toolError{cmd: what, err: ctx.Err(), stderr: stderr.String()}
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

// heldPods returns the pod UIDs a ztunnel's config_dump holds. A dump
// without workloadState is an error, so a failed read never reads as a
// ztunnel holding nothing; an empty one holds nothing, as on a node where no
// pod of the mesh runs.
func heldPods(dump []byte) (map[string]bool, error) {
	var d struct {
		WorkloadState map[string]json.RawMessage `json:"workloadState"`
	}
	if err := json.Unmarshal(dump, &d); err != nil {
		return nil, fmt.Errorf("decoding config_dump: %w", err)
	}
	if d.WorkloadState == nil {
		return nil, errors.New("config_dump has no workloadState")
	}
	held := map[string]bool{}
	for uid := range d.WorkloadState {
		held[uid] = true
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
	// outside are enrolled pods the ztunnel does not hold, up for longer
	// than the grace.
	outside []kubePod
	// young are enrolled pods it does not hold yet, too new to judge.
	young []kubePod
}

// meshPod finds the ready pod of an istio-system DaemonSet on the node.
func meshPod(pods []kubePod, ds string) (kubePod, bool) {
	for _, p := range pods {
		if c, ok := controller(p.Metadata); ok && c.Kind == "DaemonSet" && c.Name == ds && p.Metadata.Namespace == meshNamespace && p.Metadata.DeletionTimestamp == "" && p.Status.Phase == "Running" {
			return p, true
		}
	}
	return kubePod{}, false
}

// readMesh reads node's ztunnel and judges the pods on the node, which are
// pods, against it. It returns ok false when the node runs no ztunnel, as a
// control plane does not.
func readMesh(ctx context.Context, zr ZtunnelReader, node string, pods []kubePod, nsLabels map[string]map[string]string, grace time.Duration) (meshNode, bool, error) {
	m := meshNode{node: node}
	zt, ok := meshPod(pods, ztunnelDS)
	if !ok {
		return m, false, nil
	}
	m.ztunnel = zt.Metadata.Name
	now := time.Now()
	// A ztunnel or istio-cni-node just started may not hold every pod
	// yet, so neither is judged until both have been Ready for the grace.
	for _, ds := range []string{ztunnelDS, istioCNIDS} {
		p, ok := meshPod(pods, ds)
		if !ok {
			continue
		}
		since, ready := conditionSince(p.Status.Conditions, "Ready")
		switch {
		case !ready:
			m.wait = fmt.Sprintf("%s/%s on %s is not Ready", meshNamespace, p.Metadata.Name, node)
			return m, true, nil
		case now.Sub(since) < grace:
			m.wait = fmt.Sprintf("%s/%s on %s has been Ready for less than %s", meshNamespace, p.Metadata.Name, node, grace)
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
	for _, p := range pods {
		if p.Spec.NodeName != node || p.Status.Phase != "Running" || p.Metadata.DeletionTimestamp != "" ||
			!enrolled(p, nsLabels[p.Metadata.Namespace]) || held[p.Metadata.UID] {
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

// deleteOutside deletes one pod outside the mesh, which a controller makes
// again: through its new sandbox, made while istio-cni-node runs, the new
// pod is added to the mesh.
func (x *restarter) deleteOutside(ctx context.Context, p kubePod) error {
	c, _ := controller(p.Metadata)
	if _, err := x.kubectl(ctx, "delete", "pod", "-n", p.Metadata.Namespace, "--ignore-not-found", "--wait=false", p.Metadata.Name); err != nil {
		return err
	}
	x.r.logf("      deleted %s on %s, outside the mesh; its %s %s makes it again", key(p.Metadata), p.Spec.NodeName, c.Kind, c.Name)
	return nil
}

// gone reports whether the pod with uid is no longer in pods.
func gone(pods []kubePod, uid string) bool {
	return !slices.ContainsFunc(pods, func(p kubePod) bool { return p.Metadata.UID == uid })
}

// meshStep is a restart's step after the cleanup: it waits until node's
// ztunnel holds every pod of the mesh on the node, and deletes, one at a
// time, each pod outside the mesh a controller owns. A pod outside the mesh
// that no controller owns cannot be made again by deleting it; it is named,
// kept in t.bare and not waited for. While it waits, it names the pods it
// waits on.
func (x *restarter) meshStep(ctx context.Context, t *restartNode) error {
	zr, err := x.zr()
	if err != nil {
		return err
	}
	name := t.name()
	grace := x.o.MeshGrace
	if grace == 0 {
		grace = DefaultMeshGrace
	}
	var deleting kubePod // the pod deleted last, until it is gone
	return x.poll(ctx, "the mesh on "+name, func(ctx context.Context) (bool, string, error) {
		pods, err := x.podsOn(ctx, name)
		if err != nil {
			return false, "", err
		}
		if deleting.Metadata.UID != "" {
			if !gone(pods, deleting.Metadata.UID) {
				return false, "waiting for " + key(deleting.Metadata) + ", outside the mesh, to be gone", nil
			}
			deleting = kubePod{}
		}
		if _, ok := meshPod(pods, ztunnelDS); !ok {
			x.r.logf("      no ztunnel on %s", name)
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
		var owned []kubePod
		for _, p := range m.outside {
			if _, ok := controller(p.Metadata); ok {
				owned = append(owned, p)
			} else if !slices.ContainsFunc(t.bare, func(b kubePod) bool { return b.Metadata.UID == p.Metadata.UID }) {
				t.bare = append(t.bare, p)
				x.r.logf("      %s on %s is outside the mesh, and no controller owns it to make it again: delete and recreate it by hand", key(p.Metadata), name)
			}
		}
		if len(owned) > 0 {
			if err := x.deleteOutside(ctx, owned[0]); err != nil {
				return false, "", err
			}
			deleting = owned[0]
			return false, "outside the mesh on " + name + ": " + podNames(owned), nil
		}
		if len(m.young) > 0 {
			return false, "not held by ztunnel " + m.ztunnel + " yet, too new to judge: " + podNames(m.young), nil
		}
		if len(t.bare) > 0 {
			x.r.logf("      %s holds every pod of the mesh on %s but %s", m.ztunnel, name, podNames(t.bare))
		} else {
			x.r.logf("      %s holds every pod of the mesh on %s", m.ztunnel, name)
		}
		return true, "", nil
	})
}

// MeshOptions are the mesh check's settings.
type MeshOptions struct {
	// Repair deletes, one at a time, each pod outside the mesh that a
	// controller owns, and waits for it to be gone before the next.
	// Without it the check changes nothing.
	Repair bool
	// Grace is how long a pod, and the node's ztunnel and istio-cni-node,
	// must have been up before the pod is judged. Zero means
	// DefaultMeshGrace.
	Grace time.Duration
	// Timeout bounds the wait for one deleted pod to be gone. Zero means
	// DefaultMeshTimeout.
	Timeout time.Duration
	// Tools runs kubectl, and must read a ztunnel's config_dump too.
	Tools Tools
	// PollInterval is how often a wait looks again. Zero means five
	// seconds.
	PollInterval time.Duration
}

// ErrOutsideMesh is what Mesh fails with when a pod is left outside the
// mesh, or a node could not be judged.
var ErrOutsideMesh = errors.New("not every pod of the mesh is in it")

// Mesh checks every node that runs a ztunnel: each pod istio-cni enrols,
// running there for longer than the grace, must be held by that node's
// ztunnel. It prints each pod outside the mesh. With Repair it deletes each
// one a controller owns, one at a time, waiting for each to be gone; a pod
// no controller owns is named for the operator. It fails with ErrOutsideMesh
// when it leaves a pod outside the mesh, a node's ztunnel or istio-cni-node
// is too new to judge, or a ztunnel cannot be read; run it again then.
func (r *Runner) Mesh(ctx context.Context, o MeshOptions) error {
	if o.Tools == nil {
		return errors.New("mesh: no kubectl to run")
	}
	x := &restarter{r: r, o: RestartOptions{Tools: o.Tools, PollInterval: o.PollInterval}}
	zr, err := x.zr()
	if err != nil {
		return err
	}
	grace, timeout := o.Grace, o.Timeout
	if grace == 0 {
		grace = DefaultMeshGrace
	}
	if timeout == 0 {
		timeout = DefaultMeshTimeout
	}
	all, err := kubeGet[kubeList[kubePod]](ctx, x, "pods", "-A", "-o", "json")
	if err != nil {
		return err
	}
	ns, err := x.namespaceLabels(ctx)
	if err != nil {
		return err
	}
	byNode := map[string][]kubePod{}
	for _, p := range all.Items {
		if p.Spec.NodeName != "" {
			byNode[p.Spec.NodeName] = append(byNode[p.Spec.NodeName], p)
		}
	}
	var problems []string
	var outside []kubePod
	checked := 0
	for _, node := range slices.Sorted(maps.Keys(byNode)) {
		m, ok, err := readMesh(ctx, zr, node, byNode[node], ns, grace)
		switch {
		case !ok:
			continue
		case err != nil:
			problems = append(problems, fmt.Sprintf("%s: %s", node, shortError(err)))
			continue
		case m.wait != "":
			problems = append(problems, m.wait)
			continue
		}
		checked++
		for _, p := range m.outside {
			r.logf("%s: %s is outside the mesh", node, key(p.Metadata))
			outside = append(outside, p)
		}
		if len(m.young) > 0 {
			r.logf("%s: too new to judge: %s", node, podNames(m.young))
		}
	}
	var left []string
	for _, p := range outside {
		if _, owned := controller(p.Metadata); !o.Repair || !owned {
			if !owned {
				left = append(left, key(p.Metadata)+" on "+p.Spec.NodeName+", which no controller owns: delete and recreate it by hand")
			} else {
				left = append(left, key(p.Metadata)+" on "+p.Spec.NodeName)
			}
			continue
		}
		if err := x.deleteOutside(ctx, p); err != nil {
			left = append(left, fmt.Sprintf("%s on %s: %v", key(p.Metadata), p.Spec.NodeName, err))
			continue
		}
		wctx, cancel := context.WithTimeout(ctx, timeout)
		err := x.poll(wctx, key(p.Metadata)+" to be gone", func(ctx context.Context) (bool, string, error) {
			pods, err := kubeGet[kubeList[kubePod]](ctx, x, "pods", "-n", p.Metadata.Namespace, "-o", "json")
			if err != nil {
				return false, "", err
			}
			return gone(pods.Items, p.Metadata.UID), "waiting for " + key(p.Metadata) + " to be gone", nil
		})
		cancel()
		if err != nil {
			// Stop here rather than delete the next pod while this one
			// is still going.
			return fmt.Errorf("%w: %v", ErrOutsideMesh, err)
		}
	}
	if len(problems) > 0 {
		left = append(left, "not judged, run it again: "+strings.Join(problems, "; "))
	}
	if len(left) > 0 {
		return fmt.Errorf("%w: %s", ErrOutsideMesh, strings.Join(left, "; "))
	}
	if len(outside) > 0 {
		r.logf("deleted %d pods outside the mesh; their controllers make them again, in the mesh", len(outside))
		return nil
	}
	r.logf("every pod of the mesh is held by its node's ztunnel, on %d nodes", checked)
	return nil
}
