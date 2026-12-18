package rendertest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The HolosAgent kind (HolosAgent, components/holos-agent.cue) and the fixed
// names of its children.
const (
	holosAgentGroup  = "console.holos.run"
	holosAgentKind   = "HolosAgent"
	holosAgentPlural = "holosagents"
	holosAgentName   = "holos-agent"
	holosAgentStatus = "holos-agent-status"
	holosAgentAdmin  = "holos-agent-admin"
)

// TestHolosAgentRender checks what the committed render gives the HolosAgent
// kind on each cluster that runs KRO: KRO's own role on the kind and its
// status, a role that aggregates into admin alone and writes the kind but
// not its status, the kind's CRD among the ones kro-crd-guard admits, and
// KRO's children's role and child guard holding ServiceAccounts,
// StatefulSets and NetworkPolicies. A claim's AppProject allowing the kind is
// TestClaimAppProjectKinds's.
func TestHolosAgentRender(t *testing.T) {
	for _, cluster := range []string{"marina", "shipyard", "treasury"} {
		t.Run(cluster, func(t *testing.T) {
			objs := decodeAll(t, "../deploy/clusters/"+cluster+"/components/kro")

			kro := findKind(t, objs, "ClusterRole", "kro:holos-agent")
			if meta(kro)["labels"].(map[string]any)["rbac.kro.run/aggregate-to-controller"] != "true" {
				t.Errorf("kro:holos-agent does not aggregate into KRO's role")
			}
			if got := resourceRules(t, kro["rules"]); !got[holosAgentGroup+"/"+holosAgentPlural] || !got[holosAgentGroup+"/"+holosAgentPlural+"/status"] || len(got) != 2 {
				t.Errorf("kro:holos-agent grants %v, want holosagents and holosagents/status alone", got)
			}

			owner := findKind(t, objs, "ClusterRole", holosAgentAdmin)
			labels := meta(owner)["labels"].(map[string]any)
			if labels["rbac.authorization.k8s.io/aggregate-to-admin"] != "true" || len(labels) != 1 {
				t.Errorf("%s has the labels %v, want aggregate-to-admin alone", holosAgentAdmin, labels)
			}
			if got := resourceRules(t, owner["rules"]); !got[holosAgentGroup+"/"+holosAgentPlural] || len(got) != 1 {
				t.Errorf("%s grants %v, want holosagents alone, and not its status", holosAgentAdmin, got)
			}

			crd := findKind(t, objs, "ValidatingAdmissionPolicy", "kro-crd-guard")
			found := false
			for _, v := range field(crd, "spec", "validations").([]any) {
				if strings.Contains(fmt.Sprint(v.(map[string]any)["expression"]), `"`+holosAgentPlural+"."+holosAgentGroup+`"`) {
					found = true
				}
			}
			if !found {
				t.Errorf("kro-crd-guard does not admit the CRD %s.%s", holosAgentPlural, holosAgentGroup)
			}

			children := resourceRules(t, findKind(t, objs, "ClusterRole", "kro:children")["rules"])
			for _, r := range []string{"/serviceaccounts", "apps/statefulsets", "networking.k8s.io/networkpolicies", "/configmaps", "rbac.authorization.k8s.io/rolebindings"} {
				if !children[r] {
					t.Errorf("kro:children does not grant %s", r)
				}
			}
			if children["/persistentvolumeclaims"] && cluster != "marina" {
				t.Errorf("kro:children grants persistentvolumeclaims on %s, where only the Coder workspace, on marina, needs it", cluster)
			}
		})
	}
}

// TestHolosAgentWriters runs, for each cluster that runs KRO, its committed
// KRO policies, and kro-app-guard and kro-app-kinds-guard of its
// app-definition component, in a real kube-apiserver, against the
// HolosAgent's children as KRO writes them:
//
//   - KRO writes the agent's ServiceAccount, StatefulSet and NetworkPolicy
//     named holos-agent, its status ConfigMap holos-agent-status and its
//     RoleBinding holos-agent of admin to the agent's ServiceAccount, for a
//     HolosAgent in its own namespace;
//   - it writes none of them under another name, in another namespace, or
//     for an instance of another kind, a definition of the platform's beside
//     it; no RoleBinding of another role, to another subject or to more than
//     one; and no child of another kind for a HolosAgent;
//   - an App's, a Claim's or a MachinesAPI's ServiceAccount is refused by
//     kro-app-guard, which matches ServiceAccounts on every cluster, and
//     their StatefulSet by kro-app-guard where the App's compositions write
//     StatefulSets (marina and treasury, KRO.app.guard.machinesAPI.holds)
//     and by kro-child-guard where they do not (shipyard); their
//     NetworkPolicy by kro-child-guard everywhere;
//   - the volume is not KRO's write: the StatefulSet controller makes the
//     PersistentVolumeClaim, which no guard matches;
//   - KRO generates the kind's CRD.
//
// And, with RBAC and no break glass, that a claim's owner creates, reads,
// changes and deletes a HolosAgent in the claim's namespace, but not its
// status, and not in another namespace, and that the claim's editor and a
// person with no binding may do none of it. kube-apiserver alone does not
// aggregate (the controller manager does), so, as TestStacksView does, the
// owner's group is bound in the namespace to what admin aggregates:
// Kubernetes' own system:aggregate-to-* and the kro component's roles
// labelled to aggregate into admin, edit or view.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestHolosAgentWriters(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	// Each cluster's claim whose owners hold admin and editors edit.
	for _, c := range []struct {
		cluster, claim string
		// appStatefulSets is whether the App's compositions write
		// StatefulSets there, so that kro-app-guard holds them.
		appStatefulSets bool
	}{
		{"marina", "hello-app", true},
		{"shipyard", "holos-run", false},
		{"treasury", "ledger", true},
	} {
		t.Run(c.cluster, func(t *testing.T) { holosAgentWriters(t, assets, c.cluster, c.claim, c.appStatefulSets) })
	}
}

func holosAgentWriters(t *testing.T, assets, cluster, claim string, appStatefulSets bool) {
	committed := func(t *testing.T, components ...string) []map[string]any {
		return committedOn(t, cluster, components...)
	}
	s := startAPIServer(t, assets)

	// A stand-in for the CRD KRO generates from the definition: the
	// group, names and scope, a spec it does not check.
	crd := kindCRD(holosAgentKind, holosAgentPlural)
	meta(crd)["name"] = holosAgentPlural + "." + holosAgentGroup
	crd["spec"].(map[string]any)["group"] = holosAgentGroup
	crd["spec"].(map[string]any)["scope"] = "Namespaced"

	for _, ns := range []string{claim, "other-claim"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	agent := func(ns string) map[string]any {
		return map[string]any{
			"apiVersion": holosAgentGroup + "/v1alpha1", "kind": holosAgentKind,
			"metadata": map[string]any{"name": holosAgentName, "namespace": ns},
			"spec":     map[string]any{"deliveryMode": "OverTheAir"},
		}
	}

	// KRO's writes are held by admission alone here: it is cluster-admin,
	// as its aggregated roles cannot be aggregated without the controller
	// manager.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "kro-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"}},
	})
	kroObjects := committed(t, "kro")
	for _, o := range kroObjects {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			s.create(o)
		}
	}
	for _, o := range committed(t, "app-definition") {
		switch meta(o)["name"] {
		case "kro-app-guard", "kro-app-kinds-guard":
			s.create(o)
		}
	}

	// kro-crd-guard: KRO generates the kind's CRD, and no CRD of another
	// name in the group.
	waitFor(t, "kro-crd-guard to hold", func() bool {
		other := copyObject(crd)
		meta(other)["name"] = "widgets." + holosAgentGroup
		other["spec"].(map[string]any)["names"] = map[string]any{"kind": "Widget", "plural": "widgets", "singular": "widget", "listKind": "WidgetList"}
		code, msg := s.call("POST", objectPath(other, false), other, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-crd-guard'")
	})
	if code, msg := s.call("POST", objectPath(crd, false), crd, &asKRO, false); code != 201 {
		t.Fatalf("KRO creates the CRD %s: %d %s", meta(crd)["name"], code, msg)
	}
	waitFor(t, "the HolosAgent kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/"+holosAgentGroup+"/v1alpha1/"+holosAgentPlural, nil, nil, false)
		return code == 200
	})

	// child is o as KRO writes it for an instance of kind in group, named
	// for the agent, whose namespace is instanceNS.
	child := func(o map[string]any, kind, group, instanceNS string) map[string]any {
		o = copyObject(o)
		setLabel(o, "applyset.kubernetes.io/part-of", "applyset-holos-agent-v1")
		setLabel(o, "kro.run/instance-namespace", instanceNS)
		setLabel(o, "kro.run/instance-kind", kind)
		setLabel(o, "kro.run/instance-group", group)
		setLabel(o, "kro.run/instance-name", holosAgentName)
		return o
	}
	labels := map[string]any{"app.kubernetes.io/name": holosAgentName}
	serviceAccount := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": name, "namespace": ns}}
	}
	statefulSet := func(ns, name string) map[string]any {
		return map[string]any{
			"apiVersion": "apps/v1", "kind": "StatefulSet",
			"metadata": map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{
				"replicas":                             1,
				"serviceName":                          name,
				"selector":                             map[string]any{"matchLabels": labels},
				"persistentVolumeClaimRetentionPolicy": map[string]any{"whenDeleted": "Delete", "whenScaled": "Delete"},
				"template": map[string]any{
					"metadata": map[string]any{"labels": labels},
					"spec": map[string]any{
						"serviceAccountName": holosAgentName,
						"containers": []any{map[string]any{
							"name": "agent", "image": "example.com/agent:1",
							"volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/var/lib/choria/machine-room"}},
						}},
					},
				},
				"volumeClaimTemplates": []any{map[string]any{
					"metadata": map[string]any{"name": "data"},
					"spec": map[string]any{
						"accessModes": []any{"ReadWriteOnce"},
						"resources":   map[string]any{"requests": map[string]any{"storage": "1Gi"}},
					},
				}},
			},
		}
	}
	networkPolicy := func(ns, name string) map[string]any {
		return map[string]any{
			"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
			"metadata": map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{
				"podSelector": map[string]any{"matchLabels": labels},
				"policyTypes": []any{"Ingress", "Egress"},
				"egress":      []any{map[string]any{"ports": []any{map[string]any{"protocol": "TCP", "port": 443}}}},
			},
		}
	}
	configMap := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": ns}}
	}
	roleBinding := func(ns, role string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": map[string]any{"name": holosAgentName, "namespace": ns},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": holosAgentName, "namespace": ns}},
		}
	}
	pvc := func(ns string) map[string]any {
		return map[string]any{
			"apiVersion": "v1", "kind": "PersistentVolumeClaim",
			"metadata": map[string]any{"name": "data-" + holosAgentName + "-0", "namespace": ns, "labels": labels},
			"spec": map[string]any{
				"accessModes": []any{"ReadWriteOnce"},
				"resources":   map[string]any{"requests": map[string]any{"storage": "1Gi"}},
			},
		}
	}

	waitFor(t, "kro-child-guard to hold", func() bool {
		o := child(networkPolicy(claim, "other"), holosAgentKind, holosAgentGroup, claim)
		code, msg := s.call("POST", objectPath(o, false), o, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-child-guard'")
	})
	write := func(name string, id identity, o map[string]any, refuse string) {
		t.Helper()
		code, msg := s.call("POST", objectPath(o, false), o, &id, true)
		switch {
		case refuse == "" && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", name, code, msg)
		case refuse != "" && code < 300:
			t.Errorf("%s: admitted; want refused", name)
		case refuse != "" && !slices.ContainsFunc(strings.Split(refuse, " | "), func(r string) bool { return strings.Contains(msg, r) }):
			t.Errorf("%s: refused with %d %q; want %q", name, code, msg, refuse)
		}
	}
	named, namedNP := "only the children of a HolosAgent in console.holos.run named holos-agent may be of this kind", "only the children of a HolosAgent in console.holos.run named holos-agent may be of this kind"
	if cluster == "marina" {
		namedNP = "or of a HolosAgent in console.holos.run named holos-agent, may be of this kind"
	}
	// Where the App's compositions write an owned kind, kro-app-kinds-guard
	// refuses another instance's child of it too, and the API server names
	// whichever policy refused first.
	appKinds := "only the children of an App, a Claim or a MachinesAPI may be of this kind"
	appKindsSTS := named
	if appStatefulSets {
		appKindsSTS = named + " | " + appKinds
	}
	const (
		elsewhere = "is not the namespace of the instance"
		children  = "the children of a HolosAgent are its ServiceAccount, StatefulSet and NetworkPolicy holos-agent"
	)
	asAgent := func(o map[string]any) map[string]any { return child(o, holosAgentKind, holosAgentGroup, claim) }

	// Each child as the definition will render it, created and deleted.
	for _, o := range []map[string]any{
		serviceAccount(claim, holosAgentName),
		statefulSet(claim, holosAgentName),
		networkPolicy(claim, holosAgentName),
		configMap(claim, holosAgentStatus),
		roleBinding(claim, "admin"),
	} {
		o = asAgent(o)
		write("KRO writes a HolosAgent's "+fmt.Sprint(o["kind"]), asKRO, o, "")
		s.create(o)
		code, msg := s.call("DELETE", objectPath(o, true), nil, &asKRO, true)
		if code < 200 || code >= 300 {
			t.Errorf("KRO deletes a HolosAgent's %s: %d %s", o["kind"], code, msg)
		}
	}

	// The three new kinds by another name, in another namespace, and for
	// an instance of another kind.
	for _, mk := range []struct {
		kind string
		new  func(ns, name string) map[string]any
		want string
	}{
		{"ServiceAccount", serviceAccount, named + " | " + appKinds},
		{"StatefulSet", statefulSet, appKindsSTS},
		{"NetworkPolicy", networkPolicy, namedNP},
	} {
		write("KRO writes a HolosAgent's "+mk.kind+" of another name", asKRO, asAgent(mk.new(claim, "other")), mk.want)
		write("KRO writes a HolosAgent's "+mk.kind+" in another namespace", asKRO, child(mk.new("other-claim", holosAgentName), holosAgentKind, holosAgentGroup, claim), elsewhere)
		write("KRO writes another definition's "+mk.kind, asKRO, child(mk.new(claim, holosAgentName), "Widget", "example.com", claim), mk.want)
		write("KRO writes a HolosAgent of another group's "+mk.kind, asKRO, child(mk.new(claim, holosAgentName), holosAgentKind, "example.com", claim), mk.want)
	}
	// An App's, a Claim's and a MachinesAPI's: kro-app-guard holds their
	// ServiceAccounts, and their StatefulSets where the compositions write
	// StatefulSets; kro-child-guard the rest.
	appSTS := named
	if appStatefulSets {
		appSTS = "'kro-app-guard'"
	}
	for _, kind := range []string{"App", "Claim", "MachinesAPI"} {
		write("KRO writes a "+kind+"'s ServiceAccount", asKRO, child(serviceAccount(claim, holosAgentName), kind, "machines.holos.run", claim), "'kro-app-guard'")
		write("KRO writes a "+kind+"'s StatefulSet", asKRO, child(statefulSet(claim, holosAgentName), kind, "machines.holos.run", claim), appSTS)
		write("KRO writes a "+kind+"'s NetworkPolicy", asKRO, child(networkPolicy(claim, holosAgentName), kind, "machines.holos.run", claim), namedNP)
	}
	if cluster == "marina" {
		// The Coder workspace keeps its NetworkPolicy, whatever its name.
		write("KRO writes an OnyxWorkspace's NetworkPolicy", asKRO, child(networkPolicy(claim, "coder-ws"), "OnyxWorkspace", "workspaces.holos.run", claim), "")
	}

	// The RoleBinding binds admin to the agent's ServiceAccount alone, by
	// its name, and the ConfigMap is the status's.
	write("KRO binds a HolosAgent's ServiceAccount to edit", asKRO, asAgent(roleBinding(claim, "edit")), children)
	write("KRO binds a HolosAgent's ServiceAccount to cluster-admin", asKRO, asAgent(roleBinding(claim, "cluster-admin")), children)
	foreign := asAgent(roleBinding(claim, "admin"))
	foreign["subjects"] = []any{map[string]any{"kind": "ServiceAccount", "name": "default", "namespace": claim}}
	write("KRO binds admin to another ServiceAccount", asKRO, foreign, children)
	foreign = asAgent(roleBinding(claim, "admin"))
	foreign["subjects"] = []any{map[string]any{"kind": "ServiceAccount", "name": holosAgentName, "namespace": "other-claim"}}
	write("KRO binds admin to the agent's name in another namespace", asKRO, foreign, children)
	foreign = asAgent(roleBinding(claim, "admin"))
	foreign["subjects"] = []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}}
	write("KRO binds admin to a group", asKRO, foreign, children)
	extra := asAgent(roleBinding(claim, "admin"))
	extra["subjects"] = append(extra["subjects"].([]any), map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": "probe-person"})
	write("KRO binds admin to the agent and someone else", asKRO, extra, children)
	other := asAgent(roleBinding(claim, "admin"))
	meta(other)["name"] = "other"
	write("KRO writes a HolosAgent's RoleBinding of another name", asKRO, other, children)
	write("KRO writes a HolosAgent's ConfigMap of another name", asKRO, asAgent(configMap(claim, "other")), children)
	// machines-api is a platform namespace, where any instance's ConfigMap
	// may be (KRO.platformNamespaces); a HolosAgent's may not.
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "machines-api"}})
	write("KRO writes a HolosAgent's status ConfigMap in machines-api", asKRO, asAgent(configMap("machines-api", holosAgentStatus)), children)
	write("KRO writes another definition's ConfigMap in machines-api", asKRO, child(configMap("machines-api", "other"), "Widget", "example.com", claim), "")
	write("KRO writes a HolosAgent's ConfigMap named for the agent", asKRO, asAgent(configMap(claim, holosAgentName)), children)
	secret := asAgent(map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": holosAgentName, "namespace": claim}})
	write("KRO writes a HolosAgent's Secret", asKRO, secret, children)
	role := asAgent(map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "Role", "metadata": map[string]any{"name": holosAgentName, "namespace": claim}, "rules": []any{}})
	write("KRO writes a HolosAgent's Role", asKRO, role, children)
	// Another definition's ConfigMap and RoleBinding are not held to the
	// agent's names.
	write("KRO writes another definition's ConfigMap", asKRO, child(configMap(claim, "other"), "Widget", "example.com", claim), "")

	// The volume: the StatefulSet controller makes it from the claim
	// template, as its own identity, which no guard matches.
	asStatefulSetController := identity{user: "system:serviceaccount:kube-system:statefulset-controller", groups: []string{"system:serviceaccounts"}}
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "statefulset-controller-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": "statefulset-controller", "namespace": "kube-system"}},
	})
	write("the StatefulSet controller makes the agent's volume", asStatefulSetController, pvc(claim), "")
	if cluster == "marina" {
		// Where Coder owns PersistentVolumeClaims, KRO may not write the
		// agent's; elsewhere KRO holds no access to them (TestHolosAgentRender).
		write("KRO writes a HolosAgent's volume", asKRO, asAgent(pvc(claim)), "only the children of an OnyxWorkspace in workspaces.holos.run may be of this kind")
	}

	// The claim's people, with RBAC and no break glass.
	objects := committed(t, "project-"+claim)
	type member struct{ role, group, access string }
	var members []member
	for _, r := range []string{"owner", "editor"} {
		rb := copyObject(findKind(t, objects, "RoleBinding", claim+"-"+r+"s"))
		s.create(rb)
		members = append(members, member{r, fmt.Sprint(rb["subjects"].([]any)[0].(map[string]any)["name"]), fmt.Sprint(rb["roleRef"].(map[string]any)["name"])})
	}
	aggregated := map[string][]string{}
	for _, o := range ofKind(kroObjects, "ClusterRole") {
		l, _ := meta(o)["labels"].(map[string]any)
		created := false
		for _, to := range []string{"admin", "edit", "view"} {
			if l["rbac.authorization.k8s.io/aggregate-to-"+to] != "true" {
				continue
			}
			aggregated[to] = append(aggregated[to], fmt.Sprint(meta(o)["name"]))
			if !created {
				s.create(o)
				created = true
			}
		}
	}
	if !slices.Contains(aggregated["admin"], holosAgentAdmin) {
		t.Fatalf("the kro component renders no ClusterRole %s that aggregates into admin", holosAgentAdmin)
	}
	chain := map[string][]string{"admin": {"admin", "edit", "view"}, "edit": {"edit", "view"}, "view": {"view"}}
	for _, m := range members {
		var names []string
		for _, to := range chain[m.access] {
			names = append(names, "system:aggregate-to-"+to)
			for _, name := range aggregated[to] {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		for _, name := range names {
			s.create(map[string]any{
				"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
				"metadata": map[string]any{"name": m.role + "s-" + strings.ReplaceAll(name, ":", "-"), "namespace": claim},
				"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": name},
				"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": m.group}},
			})
		}
	}
	if len(members) != 2 || members[0].access != "admin" || members[1].access != "edit" {
		t.Fatalf("the claim %s's owners and editors hold %v, want admin and edit", claim, members)
	}
	asGroup := func(group string) identity {
		return identity{user: "probe-person", groups: []string{group, "system:authenticated"}}
	}
	owner, editor := asGroup(members[0].group), asGroup(members[1].group)
	nobody := identity{user: "probe-person", groups: []string{"system:authenticated"}}

	s.create(agent(claim))
	s.create(agent("other-claim"))
	agents := func(ns string) string {
		return "/apis/" + holosAgentGroup + "/v1alpha1/namespaces/" + ns + "/" + holosAgentPlural
	}
	may := func(who string, id identity, method, path string, body any, want bool) {
		t.Helper()
		code, msg := s.call(method, path, body, &id, method != "GET")
		switch {
		case want && (code < 200 || code >= 300):
			t.Errorf("%s may not %s %s: %d %s", who, method, path, code, msg)
		case !want && code != 403:
			t.Errorf("%s may %s %s: %d %s; want 403", who, method, path, code, msg)
		}
	}
	changed := func(ns string) map[string]any {
		o := s.get(agent(ns))
		o["spec"].(map[string]any)["deliveryMode"] = "ChangeTicket"
		return o
	}
	fresh := agent(claim)
	meta(fresh)["name"] = "second"
	for _, c := range []struct {
		who  string
		id   identity
		want bool
	}{
		{"the claim's owner", owner, true},
		{"the claim's editor", editor, false},
		{"a person with no binding", nobody, false},
	} {
		may(c.who, c.id, "GET", agents(claim), nil, c.want)
		may(c.who, c.id, "GET", agents(claim)+"/"+holosAgentName, nil, c.want)
		may(c.who, c.id, "POST", agents(claim), fresh, c.want)
		may(c.who, c.id, "PUT", agents(claim)+"/"+holosAgentName, changed(claim), c.want)
		may(c.who, c.id, "DELETE", agents(claim)+"/"+holosAgentName, nil, c.want)
		// Nobody but KRO writes the status, and the claim's owner has no
		// right in another namespace.
		may(c.who, c.id, "PUT", agents(claim)+"/"+holosAgentName+"/status", changed(claim), false)
		may(c.who, c.id, "GET", agents("other-claim"), nil, false)
		may(c.who, c.id, "POST", agents("other-claim"), agent("other-claim"), false)
		may(c.who, c.id, "DELETE", agents("other-claim")+"/"+holosAgentName, nil, false)
	}
}

// committedOn is committed for the named cluster's render.
func committedOn(t *testing.T, cluster string, components ...string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, c := range components {
		out = append(out, decodeAll(t, filepath.Join("..", "deploy", "clusters", cluster, "components", c))...)
	}
	return out
}
