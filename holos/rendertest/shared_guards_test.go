package rendertest

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestSharedGuards checks, against a real API server, the admission policies
// of the kinds and namespaces KRO and Argo CD both write (SharedGuards,
// components/kro/shared_guards.cue), from the committed render of the kro
// component of the example cluster, and of marina, which also has the parts for
// console projects:
//
//   - kro-atespaces and kro-groupgrants: who writes an Atespace and a
//     GroupGrant, and what each says;
//   - kro-backend-impersonation: no Backend sets spec.impersonation;
//   - kro-argocd-guard: Argo CD writes no object of an instance of KRO;
//   - kro-argocd-namespace-guard, on marina: and nothing in a console project's
//     namespace but the kinds marked for git, which TestProjectRootPolicies
//     checks further;
//   - and all three admit everything the cluster's render has, as Argo CD
//     writes it.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestSharedGuards(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	for _, c := range []struct{ cluster, claim string }{{exampleCluster, "tides"}, {"marina", "choria"}} {
		t.Run(c.cluster, func(t *testing.T) { sharedGuards(t, assets, c.cluster, c.claim) })
	}
}

func sharedGuards(t *testing.T, assets, cluster, claim string) {
	projects := cluster == "marina"
	s := startAPIServer(t, assets)
	names := clusterOIDCNames(t, cluster)
	_, asPerson := identitiesOn(t, cluster)
	kro := committedOn(t, cluster, "kro")
	authn := committedOn(t, cluster, "seabank-authenticator")
	for _, o := range ofKind(append(append(append([]map[string]any{}, kro...), authn...), committedOn(t, cluster, "seabank-controller")...), "CustomResourceDefinition") {
		s.create(o)
	}
	waitFor(t, "the CRDs to be served", func() bool {
		for _, p := range []string{"/apis/substrate.holos.run/v1alpha1/atespaces", "/apis/authenticator.holos.run/v1alpha1/groupgrants", "/apis/authenticator.holos.run/v1alpha1/backends"} {
			if code, _ := s.call("GET", p, nil, nil, false); code != 200 {
				return false
			}
		}
		return true
	})
	// Everyone the test impersonates may do anything RBAC decides, so what
	// refuses a write is admission.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, ns := range []string{"kro", "ate-system", "seabank-authenticator", "plain"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}

	// asRootChild is o as KRO writes it for a console project's root.
	asRootChild := func(o map[string]any, name string) map[string]any {
		return asChild(o, projectRootKind, projectRootGroup, name)
	}

	// What exists before the policies.
	atespace := copyObject(findKind(t, committedOn(t, cluster, "project-"+claim), "Atespace", claim))
	atespace["spec"].(map[string]any)["editors"] = []any{"user:system:serviceaccount:" + claim + ":ate-client"}
	s.create(atespace)
	grant := copyObject(findKind(t, committedOn(t, cluster, "project-"+claim), "GroupGrant", "project-"+claim))
	s.create(grant)
	notAdopting := copyObject(atespace)
	meta(notAdopting)["name"] = "not-adopting"
	delete(meta(notAdopting), "annotations")
	notAdopting["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:not-adopting:ate-client"}
	notAdopting["spec"].(map[string]any)["adopt"] = false
	delete(notAdopting["spec"].(map[string]any), "editors")
	s.create(notAdopting)
	// The Atespaces of two claims taken out of Git, which still name an editor
	// that only a claim in Git may have. One is being deleted.
	removed := copyObject(notAdopting)
	meta(removed)["name"] = "removed"
	meta(removed)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	removed["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:removed:ate-client"}
	removed["spec"].(map[string]any)["editors"] = []any{"user:system:serviceaccount:holos-api:holos-api"}
	s.create(removed)
	left := copyObject(removed)
	meta(left)["name"] = "left"
	left["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:left:ate-client"}
	s.create(left)
	if code, msg := s.call("DELETE", objectPath(removed, true), nil, nil, false); code >= 300 {
		t.Fatalf("delete the Atespace removed: %d %s", code, msg)
	}
	rootNS := asRootChild(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "acme"}}, "acme")
	s.create(rootNS)

	// kro-child-guard holds what KRO itself writes, and answers first for a
	// console project's child that is not whole; TestProjectRootPolicies
	// checks it.
	for _, o := range kro {
		if meta(o)["name"] == "kro-child-guard" {
			continue
		}
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			s.create(o)
		}
	}
	refusedBy := func(policy string, id identity, o map[string]any) {
		t.Helper()
		waitFor(t, policy+" to hold", func() bool {
			code, msg := s.call("POST", objectPath(o, false), o, &id, true)
			return (code == 403 || code == 422) && strings.Contains(msg, "'"+policy+"'")
		})
	}
	configMap := func(ns string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "probe", "namespace": ns}}
	}
	probeSpace := copyObject(atespace)
	meta(probeSpace)["name"] = "probe"
	refusedBy("kro-atespaces", asPerson, probeSpace)
	probeGrant := copyObject(grant)
	meta(probeGrant)["name"] = "project-probe"
	refusedBy("kro-groupgrants", asPerson, probeGrant)
	backend := findKind(t, authn, "Backend", "kubernetes")
	refusedBy("kro-backend-impersonation", admin, delegating(backend))
	refusedBy("kro-argocd-guard", asArgoCD, asRootChild(configMap("plain"), "acme"))
	secret := func(ns string) map[string]any {
		o := configMap(ns)
		o["kind"] = "Secret"
		return o
	}
	if projects {
		refusedBy("kro-argocd-namespace-guard", asArgoCD, secret("acme"))
	}

	type write struct {
		name   string
		as     identity
		method string
		obj    map[string]any
		path   string // the object's own path, or a subresource's, when set
		refuse string // "" admits; otherwise a part of the refusal's message
	}
	check := func(w write) {
		t.Helper()
		path := w.path
		if path == "" {
			path = objectPath(w.obj, w.method != "POST")
		}
		as := w.as
		var body any
		if w.method != "DELETE" {
			body = w.obj
		}
		code, msg := s.call(w.method, path, body, &as, true)
		switch {
		case w.refuse == "" && code >= 300:
			t.Errorf("%s: refused: %d %s", w.name, code, msg)
		case w.refuse != "" && (code != 403 && code != 422 || !strings.Contains(msg, w.refuse)):
			t.Errorf("%s: %d %s; want a refusal that says %q", w.name, code, msg, w.refuse)
		}
	}
	current := func(o map[string]any) map[string]any { return s.get(o) }
	statusPath := func(o map[string]any) string { return objectPath(o, true) + "/status" }

	// kro-atespaces.
	newSpace := copyObject(atespace)
	meta(newSpace)["name"] = "web-shop"
	delete(meta(newSpace), "annotations")
	newSpace["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:web-shop:ate-client"}
	newSpace["spec"].(map[string]any)["editors"] = []any{"user:system:serviceaccount:web-shop:ate-client"}
	newSpace["spec"].(map[string]any)["adopt"] = false
	check(write{name: "KRO creates a project's Atespace", as: asKRO, method: "POST", obj: asRootChild(newSpace, "web-shop")})
	adopting := copyObject(newSpace)
	adopting["spec"].(map[string]any)["adopt"] = true
	check(write{name: "KRO creates an Atespace that adopts", as: asKRO, method: "POST", obj: asRootChild(adopting, "web-shop"), refuse: "KRO may not write Atespace web-shop with spec.adopt"})
	check(write{name: "a person creates an Atespace", as: asPerson, method: "POST", obj: newSpace, refuse: "Only Argo CD and KRO may create Atespace web-shop"})
	foreign := copyObject(newSpace)
	foreign["spec"].(map[string]any)["owners"] = []any{"user:system:serviceaccount:" + claim + ":ate-client"}
	check(write{name: "an Atespace owned by another namespace's ServiceAccount", as: asArgoCD, method: "POST", obj: foreign, refuse: "user:system:serviceaccount:" + claim + ":ate-client is an owner"})
	foreign = copyObject(newSpace)
	foreign["spec"].(map[string]any)["editors"] = []any{"user:oidc:jeff"}
	check(write{name: "an Atespace with a person as editor", as: asArgoCD, method: "POST", obj: foreign, refuse: "user:oidc:jeff is an editor"})
	// The Holos API server edits only the Atespace of a claim that opts in
	// to it, or of every claim where static sites are installed
	// (SharedGuards.holosAPIClaims, components/kro/shared_guards.cue), such as
	// marina's hello-two, which the rendered Atespaces below admit.
	foreign = copyObject(newSpace)
	foreign["spec"].(map[string]any)["editors"] = []any{"user:system:serviceaccount:holos-api:holos-api"}
	check(write{name: "an Atespace with the Holos API server as editor, whose claim does not opt in", as: asArgoCD, method: "POST", obj: foreign, refuse: "user:system:serviceaccount:holos-api:holos-api is an editor"})
	if projects {
		foreign["spec"].(map[string]any)["editors"] = []any{workloadsPrincipal}
		check(write{name: "an Atespace with capabilities-controller as editor, whose claim may make no workloads", as: asArgoCD, method: "POST", obj: foreign, refuse: workloadsPrincipal + " is an editor"})
	}
	upd := current(atespace)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	check(write{name: "holos-controller adds an Atespace's finalizer", as: asController, method: "PUT", obj: upd})
	// holos-controller adds its finalizer with a typed Update, whose
	// omitempty drops a false adopt and an empty editors list; a true adopt
	// it keeps, so one that goes missing is a change of the spec.
	upd = current(notAdopting)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	check(write{name: "holos-controller adds an Atespace's finalizer and keeps adopt: false", as: asController, method: "PUT", obj: upd})
	delete(upd["spec"].(map[string]any), "adopt")
	check(write{name: "holos-controller adds an Atespace's finalizer and drops adopt: false", as: asController, method: "PUT", obj: upd})
	upd["spec"].(map[string]any)["adopt"] = true
	check(write{name: "holos-controller turns adopt: false to true", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace not-adopting"})
	upd = current(atespace)
	meta(upd)["finalizers"] = []any{"atespace.substrate.holos.run/finalizer"}
	delete(upd["spec"].(map[string]any), "adopt")
	check(write{name: "holos-controller drops adopt: true", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace " + claim})
	upd = current(atespace)
	upd["spec"].(map[string]any)["adopt"] = false
	check(write{name: "holos-controller turns adopt: true to false", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace " + claim})
	upd = current(atespace)
	upd["spec"].(map[string]any)["editors"] = []any{}
	check(write{name: "holos-controller adds an empty editors list", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace " + claim})
	upd = current(atespace)
	upd["spec"].(map[string]any)["deletionPolicy"] = "Delete"
	check(write{name: "holos-controller changes an Atespace's spec", as: asController, method: "PUT", obj: upd, refuse: "The reconciler may change only the finalizers and the status of Atespace " + claim})
	upd = current(removed)
	delete(meta(upd), "finalizers")
	check(write{name: "holos-controller lets go of a removed claim's Atespace", as: asController, method: "PUT", obj: upd})
	upd = current(left)
	delete(meta(upd), "finalizers")
	check(write{name: "holos-controller changes the finalizers of an Atespace that is not being deleted", as: asController, method: "PUT", obj: upd, refuse: "holos-api:holos-api is an editor"})
	st := current(atespace)
	st["status"] = map[string]any{"observedGeneration": 1}
	check(write{name: "holos-controller writes an Atespace's status", as: asController, method: "PUT", obj: st, path: statusPath(atespace)})
	check(write{name: "KRO writes an Atespace's status", as: asKRO, method: "PUT", obj: st, path: statusPath(atespace), refuse: "may write the status of Atespace " + claim})
	check(write{name: "Argo CD deletes an Atespace", as: asArgoCD, method: "DELETE", obj: atespace})
	check(write{name: "holos-controller deletes an Atespace", as: asController, method: "DELETE", obj: atespace, refuse: "Only Argo CD and KRO may delete Atespace " + claim})

	// kro-groupgrants.
	newGrant := copyObject(grant)
	meta(newGrant)["name"] = "project-web-shop"
	delete(meta(newGrant), "annotations")
	newGrant["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop/roles/owner")}
	check(write{name: "KRO creates a project's GroupGrant", as: asKRO, method: "POST", obj: asRootChild(newGrant, "web-shop")})
	check(write{name: "a person creates a GroupGrant", as: asPerson, method: "POST", obj: newGrant, refuse: "Only Argo CD and KRO may create GroupGrant"})
	wide := copyObject(newGrant)
	wide["spec"].(map[string]any)["groups"] = []any{names.group("/platform/owners")}
	check(write{name: "a GroupGrant of /platform/owners", as: asArgoCD, method: "POST", obj: wide, refuse: "may grant only groups under " + names.group("/projects/web-shop/") + ", and " + names.group("/platform/owners") + " is not"})
	misnamed := copyObject(newGrant)
	meta(misnamed)["name"] = "web-shop"
	otherBackend := copyObject(newGrant)
	otherBackend["spec"].(map[string]any)["backendRef"] = map[string]any{"name": "other"}
	check(write{name: "a GroupGrant for another Backend", as: asArgoCD, method: "POST", obj: otherBackend, refuse: "names the Backend other"})
	check(write{name: "a GroupGrant not named project-<name>", as: asArgoCD, method: "POST", obj: misnamed, refuse: "A GroupGrant is named project-<name>"})
	if projects {
		// kro-groupgrants and the delegated writes' writes Backend, on marina,
		// which serves the ProjectRoot: <project>.delegated-writes grants
		// exactly the project's owner group, and no grant names the first-write
		// Backend.
		writesGrant := copyObject(newGrant)
		meta(writesGrant)["name"] = "web-shop.delegated-writes"
		writesGrant["spec"].(map[string]any)["backendRef"] = map[string]any{"name": "delegated-writes"}
		check(write{name: "Argo CD creates a project's grant for the writes Backend", as: asArgoCD, method: "POST", obj: writesGrant})
		editorGrant := copyObject(writesGrant)
		meta(editorGrant)["name"] = "web-shop-2.delegated-writes"
		editorGrant["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-2/roles/editor")}
		check(write{name: "a writes grant of an editor group", as: asArgoCD, method: "POST", obj: editorGrant, refuse: "grants exactly " + names.group("/projects/web-shop-2/roles/owner")})
		twoGroups := copyObject(writesGrant)
		meta(twoGroups)["name"] = "web-shop-3.delegated-writes"
		twoGroups["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-3/roles/owner"), names.group("/platform/owners")}
		check(write{name: "a writes grant of two groups", as: asArgoCD, method: "POST", obj: twoGroups, refuse: "grants exactly " + names.group("/projects/web-shop-3/roles/owner")})
		otherProject := copyObject(writesGrant)
		meta(otherProject)["name"] = "web-shop-4.delegated-writes"
		check(write{name: "a writes grant of another project's group", as: asArgoCD, method: "POST", obj: otherProject, refuse: "grants exactly " + names.group("/projects/web-shop-4/roles/owner")})
		claimName := copyObject(writesGrant)
		meta(claimName)["name"] = "project-web-shop-5"
		claimName["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-5/roles/owner")}
		check(write{name: "a writes grant named as a claim's", as: asArgoCD, method: "POST", obj: claimName, refuse: "A GroupGrant for the Backend delegated-writes is named <project>.delegated-writes"})
		firstWriteGrant := copyObject(newGrant)
		meta(firstWriteGrant)["name"] = "project-web-shop-6"
		firstWriteGrant["spec"].(map[string]any)["groups"] = []any{names.group("/projects/web-shop-6/roles/owner")}
		firstWriteGrant["spec"].(map[string]any)["backendRef"] = map[string]any{"name": "delegated-first-write"}
		check(write{name: "a grant for the first-write Backend", as: asArgoCD, method: "POST", obj: firstWriteGrant, refuse: "names the Backend delegated-first-write"})
	}
	st = current(grant)
	st["status"] = map[string]any{"observedGeneration": 1}
	check(write{name: "holos-authenticator writes a GroupGrant's status", as: asAuthn, method: "PUT", obj: st, path: statusPath(grant)})
	check(write{name: "holos-controller writes a GroupGrant's status", as: asController, method: "PUT", obj: st, path: statusPath(grant), refuse: "may write the status of GroupGrant"})

	// kro-backend-impersonation.
	check(write{name: "the Backend as rendered", as: asArgoCD, method: "POST", obj: backend})
	check(write{name: "a Backend with delegated impersonation", as: asArgoCD, method: "POST", obj: delegating(backend), refuse: "may not set spec.impersonation"})

	// kro-argocd-guard: a CUE claim on a console project's name.
	claimNS := copyObject(rootNS)
	delete(meta(claimNS), "labels")
	meta(claimNS)["resourceVersion"] = meta(current(rootNS))["resourceVersion"]
	check(write{name: "Argo CD takes a console project's Namespace", as: asArgoCD, method: "PUT", obj: claimNS, refuse: "Namespace acme belongs to ProjectRoot acme, an instance KRO manages"})
	check(write{name: "Argo CD prunes a console project's Namespace", as: asArgoCD, method: "DELETE", obj: rootNS, refuse: "Argo CD may not delete it"})
	check(write{name: "Argo CD writes an object with another tool's ApplySet label", as: asArgoCD, method: "POST", obj: func() map[string]any {
		o := configMap("plain")
		setLabel(o, "applyset.kubernetes.io/part-of", "applyset-kubectl-v1")
		return o
	}()})

	// kro-argocd-namespace-guard.
	if projects {
		check(write{name: "Argo CD writes in a console project's Namespace", as: asArgoCD, method: "POST", obj: secret("acme"), refuse: "is in Namespace acme, which belongs to ProjectRoot acme"})
		check(write{name: "Argo CD writes in a Namespace of no project", as: asArgoCD, method: "POST", obj: configMap("plain")})
		check(write{name: "the admin writes in a console project's Namespace", as: admin, method: "POST", obj: secret("acme")})
	}

	// Everything of these kinds that the cluster's render has is admitted as
	// Argo CD writes it.
	for _, dir := range renderedComponents(t, cluster) {
		for _, o := range decodeAll(t, dir) {
			switch o["kind"] {
			case "Atespace", "GroupGrant", "Backend", "ClusterRoleBinding", "Namespace", "ConfigMap":
			default:
				continue
			}
			o = copyObject(o)
			md := meta(o)
			if ns, ok := md["namespace"].(string); ok {
				s.call("POST", "/api/v1/namespaces", map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}}, nil, false)
			}
			name := fmt.Sprintf("the rendered %s %v/%v", o["kind"], md["namespace"], md["name"])
			if code, _ := s.call("GET", objectPath(o, true), nil, nil, false); code == 200 {
				md["resourceVersion"] = meta(s.get(o))["resourceVersion"]
				check(write{name: name, as: asArgoCD, method: "PUT", obj: o})
				continue
			}
			check(write{name: name, as: asArgoCD, method: "POST", obj: o})
		}
	}
}
