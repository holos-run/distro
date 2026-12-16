package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The Coder workspace's names, as components/coder.cue has them.
const (
	coderWorkspaceGroup     = "workspaces.holos.run"
	coderWorkspaceKind      = "OnyxWorkspace"
	coderWorkspacePlural    = "onyxworkspaces"
	coderWorkspaceNamespace = "tax-assistant"
	coderProvisioner        = "system:serviceaccount:coder:coder"
	coderAgentNamespace     = "coder-agents"
)

// privateRanges are the ranges every ipBlock of the coder component's
// NetworkPolicies leaves out.
var privateRanges = []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "169.254.0.0/16"}

// checkEgress checks a NetworkPolicy's egress: each rule's ports are among
// ports, and each ipBlock leaves out every private range.
func checkEgress(t *testing.T, name string, spec map[string]any, ports ...int) {
	t.Helper()
	for _, r := range spec["egress"].([]any) {
		for _, p := range r.(map[string]any)["ports"].([]any) {
			port := fmt.Sprint(p.(map[string]any)["port"])
			if !slices.Contains(ports, atoi(port)) {
				t.Errorf("NetworkPolicy %s allows egress to port %s; want only %v", name, port, ports)
			}
		}
		for _, to := range r.(map[string]any)["to"].([]any) {
			block, ok := to.(map[string]any)["ipBlock"].(map[string]any)
			if !ok || block["cidr"] != "0.0.0.0/0" {
				continue
			}
			if except := strs(block["except"]); !slices.Equal(except, privateRanges) {
				t.Errorf("NetworkPolicy %s reaches 0.0.0.0/0 except %v; want except %v", name, except, privateRanges)
			}
		}
	}
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// TestCoderWorkspace checks marina's committed coder component: the
// workspace kind is namespaced in a group of its own, every image its pod and
// coderd run is pinned by digest, the provisioner's only grant is the Role on
// the workspace kind in the workspace claim's namespace, and the claim's
// people may read the kind and not write it. No other cluster renders coder.
func TestCoderWorkspace(t *testing.T) {
	objs := committed(t, "coder")

	rgd := findKind(t, objs, "ResourceGraphDefinition", "onyx-workspace")
	schema := field(rgd, "spec", "schema").(map[string]any)
	if schema["scope"] != "Namespaced" || schema["group"] != coderWorkspaceGroup || schema["kind"] != coderWorkspaceKind {
		t.Errorf("the workspace kind is %v %v/%v; want Namespaced %s/%s", schema["scope"], schema["group"], schema["kind"], coderWorkspaceGroup, coderWorkspaceKind)
	}
	if schema["group"] == "api.holos.run" {
		t.Error("the workspace kind is in api.holos.run, which only holos-api and KRO write")
	}

	// Every image is pinned by digest: the pod's sidecars, the dev image's
	// default in the schema, and coderd's.
	var images []string
	for _, r := range field(rgd, "spec", "resources").([]any) {
		tpl, ok := r.(map[string]any)["template"].(map[string]any)
		if !ok || tpl["kind"] != "Pod" {
			continue
		}
		spec := tpl["spec"].(map[string]any)
		for _, key := range []string{"initContainers", "containers"} {
			for _, c := range spec[key].([]any) {
				images = append(images, c.(map[string]any)["image"].(string))
			}
		}
		if spec["tolerations"] == nil || spec["nodeSelector"].(map[string]any)["holos.run/nodepool"] != "workspace" {
			t.Errorf("the workspace pod is not on the workspace pool: %v %v", spec["tolerations"], spec["nodeSelector"])
		}
		for _, key := range []string{"initContainers", "containers"} {
			for _, c := range spec[key].([]any) {
				sc, _ := c.(map[string]any)["securityContext"].(map[string]any)
				if sc["allowPrivilegeEscalation"] != false || sc["runAsNonRoot"] != true || sc["privileged"] == true {
					t.Errorf("container %v may escalate or run as root: %v", c.(map[string]any)["name"], sc)
				}
			}
		}
		for _, v := range spec["volumes"].([]any) {
			if _, ok := v.(map[string]any)["hostPath"]; ok {
				t.Errorf("the workspace pod mounts a hostPath: %v", v)
			}
		}
		// The agent's token is read from the mounted Secret, never the
		// pod's spec.
		for _, c := range spec["containers"].([]any) {
			env, _ := c.(map[string]any)["env"].([]any)
			for _, e := range env {
				if e.(map[string]any)["name"] == "CODER_AGENT_TOKEN" {
					t.Errorf("container %v carries CODER_AGENT_TOKEN in its spec; want CODER_AGENT_TOKEN_FILE", c.(map[string]any)["name"])
				}
			}
		}
		if name := field(tpl, "metadata", "name"); name != "${schema.metadata.name}-${schema.spec.build}" {
			t.Errorf("the workspace pod is named %v; want one name a build", name)
		}
	}
	if _, ok := field(rgd, "spec", "schema", "spec", "agent").(map[string]any)["token"]; ok {
		t.Error("the workspace kind's spec carries the agent token; want a reference to its Secret")
	}

	// The workspace's NetworkPolicy admits nothing and reaches DNS and 443
	// alone.
	for _, r := range field(rgd, "spec", "resources").([]any) {
		tpl, ok := r.(map[string]any)["template"].(map[string]any)
		if !ok || tpl["kind"] != "NetworkPolicy" {
			continue
		}
		spec := tpl["spec"].(map[string]any)
		if len(spec["ingress"].([]any)) != 0 || !slices.Equal(strs(spec["policyTypes"]), []string{"Ingress", "Egress"}) {
			t.Errorf("the workspace's NetworkPolicy admits %v with policyTypes %v; want nothing, Ingress and Egress", spec["ingress"], spec["policyTypes"])
		}
		checkEgress(t, "workspace", spec, 53, 443)
	}

	// coderd's NetworkPolicy: ingress from the ingress Gateway on its port,
	// egress to DNS, its database, the API server and 443.
	np := findKind(t, objs, "NetworkPolicy", "coder")
	npSpec := np["spec"].(map[string]any)
	if !slices.Equal(strs(npSpec["policyTypes"]), []string{"Ingress", "Egress"}) {
		t.Errorf("coderd's NetworkPolicy has policyTypes %v; want Ingress and Egress", npSpec["policyTypes"])
	}
	checkEgress(t, "coder", npSpec, 53, 5432, 443)
	// The API server by Cilium's identity, not by an address.
	cnp := findKind(t, objs, "CiliumNetworkPolicy", "coder-apiserver")
	for _, r := range field(cnp, "spec", "egress").([]any) {
		if entities := strs(r.(map[string]any)["toEntities"]); !slices.Equal(entities, []string{"kube-apiserver"}) {
			t.Errorf("coder-apiserver reaches %v; want kube-apiserver alone", entities)
		}
	}

	// Sign-in is limited to the claim's role groups and the platform's
	// owners.
	var allowed string
	for _, e := range field(deploy0(t, objs), "spec", "template", "spec", "containers").([]any)[0].(map[string]any)["env"].([]any) {
		if e.(map[string]any)["name"] == "CODER_OIDC_ALLOWED_GROUPS" {
			allowed = fmt.Sprint(e.(map[string]any)["value"])
		}
	}
	if want := "/platform/owners,/projects/tax-assistant/roles/editor,/projects/tax-assistant/roles/owner,/projects/tax-assistant/roles/viewer"; allowed != want {
		t.Errorf("CODER_OIDC_ALLOWED_GROUPS is %q; want %q", allowed, want)
	}
	devDefault := field(rgd, "spec", "schema", "spec", "image").(string)
	for _, img := range images {
		if img == "${schema.spec.image}" {
			continue
		}
		if !strings.Contains(img, "@sha256:") {
			t.Errorf("workspace image %s is not pinned by digest", img)
		}
	}
	if !strings.Contains(devDefault, "@sha256:") {
		t.Errorf("the dev image's default is not pinned by digest: %s", devDefault)
	}
	deploy := deploy0(t, objs)
	for _, c := range field(deploy, "spec", "template", "spec", "containers").([]any) {
		img := c.(map[string]any)["image"].(string)
		if !strings.HasPrefix(img, "ghcr.io/coder/coder:v") || !strings.Contains(img, "@sha256:") {
			t.Errorf("coderd's image %s is not Coder's own, pinned by digest", img)
		}
	}

	// The provisioner's grants: the workspace kind alone in the claim's
	// namespace, Secrets alone in the agent token namespace, and reading
	// CRDs, each bound to coderd's ServiceAccount alone.
	wantRoles := map[string]struct{ group, resource string }{
		coderWorkspaceNamespace: {coderWorkspaceGroup, coderWorkspacePlural},
		coderAgentNamespace:     {"", "secrets"},
	}
	var roles, bindings, clusterBindings int
	for _, o := range objs {
		switch o["kind"] {
		case "Role":
			roles++
			want, ok := wantRoles[fmt.Sprint(meta(o)["namespace"])]
			if !ok {
				t.Errorf("Role %v is in %v; want one of %v", meta(o)["name"], meta(o)["namespace"], wantRoles)
				continue
			}
			for _, r := range o["rules"].([]any) {
				if g := strs(field(r, "apiGroups")); !slices.Equal(g, []string{want.group}) {
					t.Errorf("Role %v grants apiGroups %v; want %q alone", meta(o)["name"], g, want.group)
				}
				if res := strs(field(r, "resources")); !slices.Equal(res, []string{want.resource}) {
					t.Errorf("Role %v grants resources %v; want %s alone", meta(o)["name"], res, want.resource)
				}
			}
		case "RoleBinding", "ClusterRoleBinding":
			if o["kind"] == "RoleBinding" {
				bindings++
			} else {
				clusterBindings++
				if name := field(o, "roleRef", "name"); name != "coder-provisioner-crds" {
					t.Errorf("ClusterRoleBinding %v binds %v; want coder-provisioner-crds alone", meta(o)["name"], name)
				}
			}
			subjects := o["subjects"].([]any)
			if len(subjects) != 1 || field(subjects[0], "name") != "coder" || field(subjects[0], "namespace") != "coder" {
				t.Errorf("%v %v binds %v; want coder/coder alone", o["kind"], meta(o)["name"], subjects)
			}
		case "ClusterRole":
			if meta(o)["name"] == "coder-provisioner-crds" {
				for _, r := range o["rules"].([]any) {
					if res, verbs := strs(field(r, "resources")), strs(field(r, "verbs")); !slices.Equal(res, []string{"customresourcedefinitions"}) || !slices.Equal(verbs, []string{"get", "list", "watch"}) {
						t.Errorf("coder-provisioner-crds grants %v on %v; want get, list and watch on customresourcedefinitions alone", verbs, res)
					}
				}
			}
			for _, r := range o["rules"].([]any) {
				verbs := strs(field(r, "verbs"))
				labels, _ := meta(o)["labels"].(map[string]any)
				if _, ok := labels["rbac.authorization.k8s.io/aggregate-to-edit"]; ok {
					for _, v := range verbs {
						if !slices.Contains([]string{"get", "list", "watch"}, v) {
							t.Errorf("ClusterRole %v aggregates %s on the workspace kind to the claim's people", meta(o)["name"], v)
						}
					}
				}
			}
		}
	}
	if roles != 2 || bindings != 2 || clusterBindings != 1 {
		t.Errorf("the coder component renders %d Roles, %d RoleBindings and %d ClusterRoleBindings; want 2, 2 and 1", roles, bindings, clusterBindings)
	}

	// No other cluster renders coder.
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range clusters {
		if filepath.Base(c) == "marina" {
			continue
		}
		if _, err := os.Stat(filepath.Join(c, "components", "coder")); err == nil {
			t.Errorf("cluster %s renders coder; only marina should", filepath.Base(c))
		}
	}
}

// TestCoderWorkspaceWriters runs marina's committed onyx-workspace-writers
// policy in a real kube-apiserver: Coder's provisioner writes a workspace;
// KRO changes its own labels and finalizers and nothing else; the garbage
// collector and the namespace controller delete one; system:masters is the
// break glass; anyone else, a claim's owner included, is refused.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestCoderWorkspaceWriters(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	crd := kindCRD(coderWorkspaceKind, coderWorkspacePlural)
	meta(crd)["name"] = coderWorkspacePlural + "." + coderWorkspaceGroup
	crd["spec"].(map[string]any)["group"] = coderWorkspaceGroup
	crd["spec"].(map[string]any)["scope"] = "Namespaced"
	s.create(crd)
	waitFor(t, "the workspace CRD to be served", func() bool {
		code, _ := s.call("GET", "/apis/"+coderWorkspaceGroup+"/v1alpha1/"+coderWorkspacePlural, nil, nil, false)
		return code == 200
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": coderWorkspaceNamespace}})

	workspace := func(name string) map[string]any {
		return map[string]any{
			"apiVersion": coderWorkspaceGroup + "/v1alpha1",
			"kind":       coderWorkspaceKind,
			"metadata":   map[string]any{"name": name, "namespace": coderWorkspaceNamespace},
			"spec": map[string]any{
				"owner":   "priya-raman",
				"running": true,
				"build":   "0123456789",
				"agent":   map[string]any{"tokenSecret": "coder-00000000-0000-0000-0000-000000000000-agent", "initScript": "true"},
			},
		}
	}
	seeded := workspace("seeded")
	s.create(seeded)

	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "other-claim"}})
	for _, o := range committed(t, "coder", "kro") {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			s.create(o)
		}
	}

	asCoder := identity{user: coderProvisioner, groups: []string{"system:serviceaccounts"}}
	asPerson := identity{user: "priya-raman", groups: []string{"/projects/tax-assistant/roles/owner"}}
	asNamespaceController := identity{user: "system:serviceaccount:kube-system:namespace-controller", groups: []string{"system:serviceaccounts"}}
	waitFor(t, "onyx-workspace-writers to hold", func() bool {
		code, msg := s.call("POST", objectPath(workspace("probe"), false), workspace("probe"), &asPerson, true)
		return code == 403 && strings.Contains(msg, "'onyx-workspace-writers'")
	})

	check := func(name string, id identity, method string, o map[string]any, refuse bool) {
		t.Helper()
		body := any(o)
		if method == "DELETE" {
			body = nil
		}
		code, msg := s.call(method, objectPath(o, method != "POST"), body, &id, true)
		switch {
		case !refuse && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", name, code, msg)
		case refuse && code < 300:
			t.Errorf("%s: admitted; want refused", name)
		case refuse && !strings.Contains(msg, "Only Coder writes an OnyxWorkspace"):
			t.Errorf("%s: refused with %d %q; want the policy's refusal", name, code, msg)
		}
	}
	current := func() map[string]any { return copyObject(s.get(seeded)) }

	check("Coder creates a workspace", asCoder, "POST", workspace("web"), false)
	check("a claim's owner creates a workspace", asPerson, "POST", workspace("web"), true)
	stop := current()
	stop["spec"].(map[string]any)["running"] = false
	check("Coder stops a workspace", asCoder, "PUT", stop, false)
	check("a claim's owner stops a workspace", asPerson, "PUT", stop, true)
	check("KRO changes a workspace's spec", asKRO, "PUT", stop, true)
	check("the admin, system:masters, stops a workspace", admin, "PUT", stop, false)
	stamped := current()
	setLabel(stamped, "kro.run/owned", "true")
	meta(stamped)["finalizers"] = []any{"kro.run/finalizer"}
	check("KRO stamps its label and finalizer", asKRO, "PUT", stamped, false)
	check("the garbage collector changes a workspace's spec", asGC, "PUT", stop, true)
	check("Coder deletes a workspace", asCoder, "DELETE", seeded, false)
	check("the namespace controller deletes a workspace", asNamespaceController, "DELETE", seeded, false)
	check("a claim's owner deletes a workspace", asPerson, "DELETE", seeded, true)

	// kro-child-guard: KRO writes a pod for an OnyxWorkspace in its own
	// namespace, and for no other instance's kind, an App's included.
	pod := func(ns, kind, group string) map[string]any {
		return map[string]any{
			"apiVersion": "v1", "kind": "Pod",
			"metadata": map[string]any{
				"name": "coder-ws-0123456789", "namespace": ns,
				"labels": map[string]any{
					"applyset.kubernetes.io/part-of": "applyset-probe-v1",
					"kro.run/instance-namespace":     coderWorkspaceNamespace,
					"kro.run/instance-kind":          kind,
					"kro.run/instance-group":         group,
					"kro.run/instance-name":          "coder-ws",
				},
			},
			"spec": map[string]any{"containers": []any{map[string]any{"name": "dev", "image": "example.com/dev:1"}}},
		}
	}
	waitFor(t, "kro-child-guard to hold", func() bool {
		o := pod(coderWorkspaceNamespace, "App", "machines.holos.run")
		code, msg := s.call("POST", objectPath(o, false), o, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-child-guard'")
	})
	podCheck := func(name string, o map[string]any, refuse string) {
		t.Helper()
		code, msg := s.call("POST", objectPath(o, false), o, &asKRO, true)
		switch {
		case refuse == "" && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", name, code, msg)
		case refuse != "" && code < 300:
			t.Errorf("%s: admitted; want refused", name)
		case refuse != "" && !strings.Contains(msg, refuse):
			t.Errorf("%s: refused with %d %q; want %q", name, code, msg, refuse)
		}
	}
	podCheck("KRO writes an OnyxWorkspace's pod", pod(coderWorkspaceNamespace, coderWorkspaceKind, coderWorkspaceGroup), "")
	podCheck("KRO writes an App's pod", pod(coderWorkspaceNamespace, "App", "machines.holos.run"), "only the children of an OnyxWorkspace in workspaces.holos.run")
	podCheck("KRO writes another kind's pod", pod(coderWorkspaceNamespace, "Widget", "example.com"), "only the children of an OnyxWorkspace in workspaces.holos.run")
	podCheck("KRO writes an OnyxWorkspace's pod in another namespace", pod("other-claim", coderWorkspaceKind, coderWorkspaceGroup), "is not the namespace of the instance")
}

// coderWorkspaceChildKinds are the kinds of the Coder workspace's children,
// group/plural, from marina's committed ResourceGraphDefinition
// onyx-workspace.
func coderWorkspaceChildKinds(t *testing.T) []string {
	t.Helper()
	rgd := findKind(t, committed(t, "coder"), "ResourceGraphDefinition", "onyx-workspace")
	var out []string
	for _, r := range field(rgd, "spec", "resources").([]any) {
		tpl, ok := r.(map[string]any)["template"].(map[string]any)
		if !ok {
			continue
		}
		group, _, found := strings.Cut(tpl["apiVersion"].(string), "/")
		if !found {
			group = ""
		}
		out = append(out, group+"/"+plural(tpl["kind"].(string)))
	}
	return out
}

// deploy0 is coderd's Deployment.
func deploy0(t *testing.T, objs []map[string]any) map[string]any {
	t.Helper()
	return findKind(t, objs, "Deployment", "coder")
}
