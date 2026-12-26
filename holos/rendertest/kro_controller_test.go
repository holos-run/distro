package rendertest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestKROController runs the controller of the image that the example cluster's kro
// component pins, with its arguments and as its ServiceAccount, against a real API
// server that has the component's CRDs, roles and admission policies. The
// cluster has no definition, so kro-crd-guard keeps KRO from serving the kind of
// one that Argo CD writes all the same. Without that policy the definition is Active,
// and KRO makes and deletes what an instance asks for.
//
// It needs KRO's controller, read from its registry, setup-envtest's binaries and
// cue; without them it skips, unless KRO_CONTROLLER_ENVTEST=1.
func TestKROController(t *testing.T) {
	kroObjs := committedOn(t, exampleCluster, "kro")
	assets, bin := kroForTest(t, kroObjs)
	t.Parallel()
	s := startAPIServer(t, assets)
	for _, ns := range []string{"kro", "shop"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	bind := func(role string, subject map[string]any) {
		s.create(map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
			"metadata": map[string]any{"name": "test-" + strings.ReplaceAll(role, ":", "-")},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{subject},
		})
	}
	bind("cluster-admin", map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": asArgoCD.user})
	for _, o := range ofKind(kroObjs, "CustomResourceDefinition") {
		s.create(o)
	}
	var guard map[string]any
	for _, o := range kroObjs {
		switch o["kind"] {
		case "CustomResourceDefinition", "Deployment", "Namespace":
			continue
		case "ValidatingAdmissionPolicyBinding":
			if field(o, "spec", "policyName") == "kro-crd-guard" {
				guard = o
			}
		}
		s.apply(o, admin)
		// An API server alone does not aggregate.
		if l, _ := meta(o)["labels"].(map[string]any); o["kind"] == "ClusterRole" && l["rbac.kro.run/aggregate-to-controller"] == "true" {
			bind(fmt.Sprint(meta(o)["name"]), map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"})
		}
	}
	if guard == nil {
		t.Fatal("the kro component binds no kro-crd-guard")
	}
	// What a definition's children need, which each component that has one adds.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": map[string]any{"name": "gadgets"},
		"rules": []any{
			map[string]any{"apiGroups": []any{"example.com"}, "resources": []any{"*"}, "verbs": []any{"*"}},
			map[string]any{"apiGroups": []any{""}, "resources": []any{"configmaps"}, "verbs": []any{"*"}},
		},
	})
	bind("gadgets", map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"})
	waitFor(t, "kro-crd-guard to hold", func() bool {
		o := kindCRD("Widget", "widgets")
		as := asKRO
		code, msg := s.call("POST", objectPath(o, false), o, &as, true)
		return code >= 400 && strings.Contains(msg, "'kro-crd-guard'")
	})
	kro := startKRO(t, s, bin, kroArgs(t, kroObjs), "kro")

	definition := map[string]any{
		"apiVersion": "kro.run/v1alpha1", "kind": "ResourceGraphDefinition",
		"metadata": map[string]any{"name": "gadget"},
		"spec": map[string]any{
			"schema": map[string]any{"apiVersion": "v1alpha1", "kind": "Gadget", "group": "example.com", "scope": "Namespaced", "spec": map[string]any{"note": "string"}},
			"resources": []any{map[string]any{"id": "note", "template": map[string]any{
				"apiVersion": "v1", "kind": "ConfigMap",
				"metadata": map[string]any{"name": "gadget-${schema.metadata.name}", "namespace": "${schema.metadata.namespace}"},
				"data":     map[string]any{"note": "${schema.spec.note}"},
			}}},
		},
	}
	s.apply(definition, asArgoCD)
	read := func(o map[string]any) map[string]any {
		code, body := s.call("GET", objectPath(o, true), nil, nil, false)
		if code != 200 {
			return nil
		}
		var got map[string]any
		_ = json.Unmarshal([]byte(body), &got)
		return got
	}
	served := func() bool {
		code, _ := s.call("GET", "/apis/example.com/v1alpha1/gadgets", nil, nil, false)
		return code == 200
	}
	waitUntil(t, 2*time.Minute, "KRO to say that the policy refused the kind's CRD", func() bool {
		b, _ := os.ReadFile(kro.log)
		return strings.Contains(string(b), "on this cluster no definition has KRO generate a CRD")
	}, kro.tail)
	if served() || field(read(definition), "status", "state") == "Active" {
		t.Error("KRO serves the kind of a definition that the policy does not name")
	}

	if code, msg := s.call("DELETE", objectPath(guard, true), nil, nil, false); code != 200 {
		t.Fatalf("delete the binding: %d %s", code, msg)
	}
	waitUntil(t, 3*time.Minute, "the definition to be Active and its kind to be served", func() bool {
		return served() && field(read(definition), "status", "state") == "Active"
	}, kro.tail)
	gadget := map[string]any{"apiVersion": "example.com/v1alpha1", "kind": "Gadget",
		"metadata": map[string]any{"name": "one", "namespace": "shop"}, "spec": map[string]any{"note": "hello"}}
	child := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "gadget-one", "namespace": "shop"}}
	s.apply(gadget, admin)
	waitUntil(t, time.Minute, "the gadget's ConfigMap", func() bool {
		return field(read(gadget), "status", "state") == "ACTIVE" && field(read(child), "data", "note") == "hello"
	}, kro.tail)
	if code, msg := s.call("DELETE", objectPath(gadget, true), nil, nil, false); code != 200 {
		t.Fatalf("delete the gadget: %d %s", code, msg)
	}
	waitUntil(t, time.Minute, "the gadget and its ConfigMap to go", func() bool { return read(gadget) == nil && read(child) == nil }, kro.tail)
}

// kroControllerVar makes a test that runs KRO a failure rather than a skip when
// what it needs is missing: etcd and kube-apiserver, KRO's controller, or cue,
// as CI's KRO controller job sets it.
const kroControllerVar = "KRO_CONTROLLER_ENVTEST"

// kroForTest returns the directory of the API server's binaries and the
// controller of the image that the kro component, whose objects kroObjs are,
// runs. Without them, or without cue, it skips the test, or fails it with
// kroControllerVar=1.
func kroForTest(t *testing.T, kroObjs []map[string]any) (assets, bin string) {
	t.Helper()
	need := func(format string, args ...any) {
		t.Helper()
		if os.Getenv(kroControllerVar) == "1" {
			t.Fatalf(kroControllerVar+"=1 and "+format, args...)
		}
		t.Skipf(format+" (set "+kroControllerVar+"=1 to fail)", args...)
	}
	if assets = envtestAssets(); assets == "" {
		need("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)")
	}
	if _, err := exec.LookPath("cue"); err != nil {
		need("cue is not on PATH")
	}
	image := fmt.Sprint(field(findKind(t, kroObjs, "Deployment", "kro"), "spec", "template", "spec", "containers").([]any)[0].(map[string]any)["image"])
	bin, err := imageBinaryRetry(t, image, "kro", kroController)
	if err != nil {
		need("KRO's controller from %s: %v", image, err)
	}
	return assets, bin
}

// kroController is KRO's controller in its image, which ko builds.
const kroController = "ko-app/controller"

// kroArgs are the kro Deployment's arguments with its environment
// substituted, the controller namespace kro, no metrics or probe server, and
// the leader election's namespace, which a pod would find itself.
func kroArgs(t *testing.T, objects []map[string]any) []string {
	t.Helper()
	dep := findKind(t, objects, "Deployment", "kro")
	c := dep["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	env := map[string]string{}
	for _, e := range c["env"].([]any) {
		m := e.(map[string]any)
		if v, ok := m["value"].(string); ok {
			env[fmt.Sprint(m["name"])] = v
		} else {
			env[fmt.Sprint(m["name"])] = "kro" // metadata.namespace
		}
	}
	env["KRO_METRICS_BIND_ADDRESS"] = "0"
	env["KRO_HEALTH_PROBE_BIND_ADDRESS"] = "0"
	ref := regexp.MustCompile(`\$\(([A-Z0-9_]+)\)`)
	var args []string
	for _, a := range c["args"].([]any) {
		args = append(args, ref.ReplaceAllStringFunc(fmt.Sprint(a), func(s string) string { return env[ref.FindStringSubmatch(s)[1]] }))
	}
	return append(args, "--leader-election-namespace", "kro")
}

// kroProcess is KRO's controller, running as its ServiceAccount.
type kroProcess struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	log    string
}

// startKRO runs bin with args against s as system:serviceaccount:kro:kro,
// through a kubeconfig that impersonates it with the admin's token.
func startKRO(t *testing.T, s *apiServer, bin string, args []string, name string) *kroProcess {
	t.Helper()
	dir := t.TempDir()
	kubeconfig := filepath.Join(dir, "kubeconfig")
	cfg := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: envtest
  cluster:
    server: %s
    insecure-skip-tls-verify: true
users:
- name: kro
  user:
    token: %s
    as: system:serviceaccount:kro:kro
    as-groups: [system:serviceaccounts, system:serviceaccounts:kro, system:authenticated]
contexts:
- name: envtest
  context: {cluster: envtest, user: kro}
current-context: envtest
`, s.url, s.token)
	if err := os.WriteFile(kubeconfig, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &kroProcess{cancel: cancel, log: filepath.Join(dir, name+".log")}
	p.cmd = exec.CommandContext(ctx, bin, args...)
	p.cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfig)
	f, _ := os.Create(p.log)
	p.cmd.Stdout, p.cmd.Stderr = f, f
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.stop)
	return p
}

func (p *kroProcess) stop() {
	if p.cmd.Process != nil && p.cmd.ProcessState == nil {
		p.cancel()
		_ = p.cmd.Wait()
	}
}

func (p *kroProcess) tail() string {
	b, _ := os.ReadFile(p.log)
	return tail(string(b), 40)
}

// waitUntil is waitFor with a deadline of d, and what to show if it passes.
func waitUntil(t *testing.T, d time.Duration, what string, f func() bool, why func() string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s:\n%s", d, what, why())
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// apply creates o as id, or replaces the one that exists.
func (s *apiServer) apply(o map[string]any, id identity) {
	s.t.Helper()
	o = copyObject(o)
	code, body := s.call("GET", objectPath(o, true), nil, nil, false)
	switch code {
	case 404:
		if code, msg := s.call("POST", objectPath(o, false), o, &id, false); code != 201 {
			s.t.Fatalf("create %s %v: %d %s", o["kind"], meta(o)["name"], code, msg)
		}
	case 200:
		var cur map[string]any
		_ = json.Unmarshal([]byte(body), &cur)
		meta(o)["resourceVersion"] = meta(cur)["resourceVersion"]
		if f, ok := meta(cur)["finalizers"]; ok {
			meta(o)["finalizers"] = f
		}
		if code, msg := s.call("PUT", objectPath(o, true), o, &id, false); code != 200 {
			s.t.Fatalf("update %s %v: %d %s", o["kind"], meta(o)["name"], code, msg)
		}
	default:
		s.t.Fatalf("get %s %v: %d %s", o["kind"], meta(o)["name"], code, body)
	}
}
