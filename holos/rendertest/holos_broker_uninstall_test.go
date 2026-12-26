package rendertest

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestHolosBrokerUninstall takes the platform broker off a cluster that
// holds a project root, as docs/platform-broker.md says to, and sees the
// project keep running (Platform_Broker_Agent interview Q5): marina's render
// without holos-broker lets a real KRO take each root's binding of the
// broker's seeding role away, the root stays ACTIVE with every other child,
// and a site owner can still delete the root and all it holds.
//
// The render without the broker holds neither the binding, in the root's
// definition, nor the broker's account, in kro-child-guard. A guard that
// then refused KRO's delete of the binding would leave every root failing,
// and no root could ever be deleted.
//
// Before that, the same KRO takes the broker's owner change that adds
// editors and viewers, renders their groups, memberships and binding, and
// says in status.pendingMembers which of the project's people have no
// Keycloak user yet, while the root stays ACTIVE.
//
// It needs the controller of the image
// the kro component runs and setup-envtest's binaries, and cue; without them
// it skips, unless KRO_CONTROLLER_ENVTEST=1.
func TestHolosBrokerUninstall(t *testing.T) {
	kroObjs := committed(t, "kro")
	assets, bin := kroForTest(t, kroObjs)
	t.Parallel()

	rootObjs := committed(t, "console-project-root")

	// marina without the broker: what its commit changes for KRO.
	clusters, err := os.ReadFile("../clusters.cue")
	if err != nil {
		t.Fatal(err)
	}
	const name = "\t\t\"holos-broker\",\n"
	before, marina, ok := strings.Cut(string(clusters), "\nclusters: marina: {\n")
	if !ok {
		t.Fatal("clusters.cue holds no entry of marina")
	}
	marina, after, ok := strings.Cut(marina, "\n}\n")
	if n := strings.Count(marina, name); !ok || n != 1 {
		t.Fatalf("marina's entry in clusters.cue names holos-broker %d times, want once: change the test with it", n)
	}
	dir := module(t, map[string]string{"clusters.cue": before + "\nclusters: marina: {\n" + strings.Replace(marina, name, "", 1) + "\n}\n" + after})
	export := func(kind, object, component string) map[string]any {
		t.Helper()
		expr := fmt.Sprintf("_Resources.%s[%q]", kind, object)
		out, err := run(dir, "cue", "export", "-t", "clusterName=marina", "-e", expr, "./components/"+component, "--out", "json")
		if err != nil {
			t.Fatalf("cue export %s of %s: %v:\n%s", expr, component, err, out)
		}
		var o map[string]any
		if err := json.Unmarshal([]byte(out), &o); err != nil {
			t.Fatalf("%s: %v:\n%s", expr, err, out)
		}
		return o
	}
	guard := export("ValidatingAdmissionPolicy", "kro-child-guard", "kro")
	bindable := export("ClusterRole", "kro:children:rbac", "kro")
	without := export("ResourceGraphDefinition", "project-root", "console-project-root")
	for _, o := range []map[string]any{bindable, without} {
		if b, _ := json.Marshal(o); strings.Contains(string(b), "holos-broker") {
			t.Errorf("%s %v still names the broker on a cluster that does not take it", o["kind"], meta(o)["name"])
		}
	}

	s := startAPIServer(t, assets)
	with := findKind(t, rootObjs, "ResourceGraphDefinition", "project-root")
	for _, ns := range []string{"kro", "keycloak", "seabank-authenticator", brokerNamespace, "ate-system", "istio-ingress", "holos-api", "argocd"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	bind := func(name, role string, subject map[string]any) {
		s.create(map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
			"metadata": map[string]any{"name": name},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{subject},
		})
	}
	siteOwner := identity{user: "oidc:site-owner@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}
	for i, id := range []identity{asArgoCD, asController, asAuthn, siteOwner} {
		bind(fmt.Sprintf("test-admin-%d", i), "cluster-admin", map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": id.user})
	}
	for _, f := range childCRDFiles(t, []map[string]any{with}) {
		for _, o := range decodeAll(t, "../../"+f) {
			s.create(o)
		}
	}
	for _, o := range ofKind(kroObjs, "CustomResourceDefinition") {
		s.create(o)
	}
	for _, o := range append(append([]map[string]any{}, kroObjs...), rootObjs...) {
		switch o["kind"] {
		case "CustomResourceDefinition", "Deployment", "Namespace", "ResourceGraphDefinition",
			// approver-policy's, which nothing here runs.
			"CertificateRequestPolicy":
			continue
		}
		s.apply(o, admin)
		// An API server alone does not aggregate: bind what aggregates to
		// KRO's role to KRO.
		if l, _ := meta(o)["labels"].(map[string]any); o["kind"] == "ClusterRole" && l["rbac.kro.run/aggregate-to-controller"] == "true" {
			n := fmt.Sprint(meta(o)["name"])
			bind("test-kro-"+strings.ReplaceAll(n, ":", "-"), n, map[string]any{"kind": "ServiceAccount", "name": "kro", "namespace": "kro"})
		}
	}

	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	go standIn(ctx, s)
	kro := startKRO(t, s, bin, kroArgs(t, kroObjs), "kro")

	read := func(o map[string]any) map[string]any {
		code, body := s.call("GET", objectPath(o, true), nil, nil, false)
		if code != 200 {
			return nil
		}
		var got map[string]any
		_ = json.Unmarshal([]byte(body), &got)
		return got
	}
	apply := func(rgd map[string]any) {
		t.Helper()
		s.apply(rgd, asArgoCD)
		waitUntil(t, 2*time.Minute, "the definition project-root to be Ready", func() bool {
			o := read(rgd)
			if o == nil || field(o, "status", "state") != "Active" {
				return false
			}
			conds, _ := field(o, "status", "conditions").([]any)
			for _, c := range conds {
				if m := c.(map[string]any); m["status"] != "True" || fmt.Sprint(m["observedGeneration"]) != fmt.Sprint(meta(o)["generation"]) {
					return false
				}
			}
			return len(conds) > 0
		}, kro.tail)
	}
	apply(with)

	root := map[string]any{
		"apiVersion": projectRootGroup + "/v1alpha1", "kind": projectRootKind,
		"metadata": map[string]any{"name": "acme"},
		"spec":     map[string]any{"owners": []any{"ann@example.com"}},
	}
	ann := identity{user: "oidc:ann@example.com", groups: []string{claimersGroup, "system:authenticated"}}
	if code, msg := s.call("POST", objectPath(root, false), root, &ann, false); code != 201 {
		t.Fatalf("ann claims the project: %d %s", code, msg)
	}

	stub := func(apiVersion, kind, namespace, name string) map[string]any {
		md := map[string]any{"name": name}
		if namespace != "" {
			md["namespace"] = namespace
		}
		return map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": md}
	}
	const rbac = "rbac.authorization.k8s.io/v1"
	seed := stub(rbac, "RoleBinding", "acme", "acme-holos-broker-seed")
	kept := []map[string]any{
		stub("v1", "Namespace", "", "acme"),
		stub(rbac, "RoleBinding", "acme", "acme-owners"),
		stub(rbac, "RoleBinding", "acme", "acme-delegated-writes"),
		stub(rbac, "ClusterRole", "", "project-root-acme-kubectl-identity"),
		stub("v1", "ConfigMap", "acme", "project"),
		stub("authenticator.holos.run/v1alpha1", "GroupGrant", "seabank-authenticator", "project-acme"),
		stub("argoproj.io/v1alpha1", "AppProject", "argocd", "project-acme"),
		// What closes it to the other projects, since it is not one of
		// marina's watchedProjects.
		stub("security.istio.io/v1", "AuthorizationPolicy", "acme", otherProjects),
		// What a site's actor needs, since marina has static sites
		// (ProjectRoot.sites).
		stub("substrate.holos.run/v1alpha1", "Atespace", "ate-system", "acme"),
		stub("cert-manager.io/v1", "Certificate", "istio-ingress", "sites-project-acme"),
		stub("gateway.networking.k8s.io/v1", "ListenerSet", "istio-ingress", "sites-project-acme"),
		stub("gateway.networking.k8s.io/v1", "HTTPRoute", "holos-api", "sites-acme"),
	}
	// why is what the root is not as wanted: ACTIVE and Ready, with every
	// kept child, and with the seeding binding or without it.
	why := func(seeded bool) string {
		o := read(root)
		if o == nil {
			return "the root is gone"
		}
		if st := field(o, "status", "state"); st != "ACTIVE" {
			b, _ := json.Marshal(o["status"])
			return "the root is " + string(b)
		}
		for _, c := range kept {
			if read(c) == nil {
				return "missing " + objectKey(c)
			}
		}
		if (read(seed) != nil) != seeded {
			return fmt.Sprintf("the broker's seeding binding is there: %t, want %t", !seeded, seeded)
		}
		return ""
	}
	settled := func(what string, seeded bool) {
		t.Helper()
		show := func() string { return why(seeded) + "\nKRO:\n" + kro.tail() }
		waitUntil(t, 90*time.Second, what, func() bool { return why(seeded) == "" }, show)
		for end := time.Now().Add(7 * time.Second); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if why(seeded) != "" {
				t.Fatalf("%s, and then not: %s", what, show())
			}
		}
	}
	settled("the root to be ACTIVE with the broker", true)

	// The broker adds two editors and a viewer. One editor and the viewer
	// have no Keycloak user.
	s.create(stub("v1", "ServiceAccount", brokerNamespace, brokerAccount))
	tok := tokenIn(t, s, brokerNamespace, brokerAccount)
	rev := 0
	change := func(owners, editors, viewers []any) {
		t.Helper()
		rev++
		patch := map[string]any{"spec": map[string]any{"owners": owners, "editors": editors, "viewers": viewers, "ownersRevision": rev}}
		if code, msg := impersonate(t, s, tok, "PATCH", objectPath(root, true)+"?fieldValidation=Strict", patch, nil, "application/merge-patch+json"); code != 200 {
			t.Fatalf("the broker changes the project's people: %d %s", code, msg)
		}
	}
	change([]any{"ann@example.com"}, []any{"bob@example.com", "carl@example.com"}, []any{"dee@example.com"})
	const kc = "keycloak.holos.run/v1alpha1"
	for _, role := range []string{"owner", "editor", "viewer"} {
		kept = append(kept, stub(kc, "Group", "acme", "acme-roles-"+role), stub(kc, "GroupMembership", "acme", "acme-roles-"+role),
			stub(rbac, "RoleBinding", "acme", "acme-"+role+"s-holos-api"),
			stub(rbac, "RoleBinding", "acme", "acme-"+role+"s-telemetry"))
	}
	kept = append(kept, stub(rbac, "RoleBinding", "acme", "acme-editors"))
	settled("the root to be ACTIVE with its editors and viewers", true)

	// What the broker writes as stopped, KRO copies to the namespace as one JSON
	// array, up to the most that a project has.
	ns := stub("v1", "Namespace", "", "acme")
	stopped := func(n int) {
		t.Helper()
		var list []any
		for i := range n {
			b, err := json.Marshal(struct {
				Kind      string `json:"kind"`
				Name      string `json:"name"`
				Authority string `json:"authority"`
				Reason    string `json:"reason"`
			}{"Agent", fmt.Sprintf("answers-%03d", i), "owner", `It says "no", a \ and é.`})
			if err != nil {
				t.Fatal(err)
			}
			list = append(list, string(b))
		}
		patch := map[string]any{"spec": map[string]any{"stops": list, "stopsRevision": rev}}
		if code, msg := impersonate(t, s, tok, "PATCH", objectPath(root, true)+"?fieldValidation=Strict", patch, nil, "application/merge-patch+json"); code != 200 {
			t.Fatalf("the broker writes %d stops: %d %s", n, code, msg)
		}
		var last string
		waitUntil(t, 90*time.Second, fmt.Sprintf("the namespace to have %d stops", n), func() bool {
			last, _ = field(read(ns), "metadata", "annotations", "holos.run/stops").(string)
			if n == 0 {
				return last == ""
			}
			var got []map[string]string
			return json.Unmarshal([]byte(last), &got) == nil && len(got) == n && got[n-1]["reason"] == `It says "no", a \ and é.`
		}, func() string { return last + "\nKRO:\n" + kro.tail() })
	}
	stopped(102)
	stopped(0)
	stopped(1)
	pending := func() string { return fmt.Sprint(field(read(root), "status", "pendingMembers")) }
	member := func(role string, ready bool, managed ...string) {
		t.Helper()
		var last string
		waitUntil(t, 30*time.Second, "the status of the "+role+"s' membership", func() bool {
			o := read(stub(kc, "GroupMembership", "acme", "acme-roles-"+role))
			if o == nil {
				return false
			}
			list := []any{}
			for _, e := range managed {
				list = append(list, map[string]any{"email": e, "userID": "id-" + e})
			}
			cond := map[string]any{"type": "Ready", "status": "True", "reason": "Reconciled", "message": "x",
				"observedGeneration": meta(o)["generation"], "lastTransitionTime": time.Now().UTC().Format(time.RFC3339)}
			if !ready {
				cond["status"], cond["reason"] = "False", "MemberNotFound"
			}
			o["status"] = map[string]any{"conditions": []any{cond}, "managedMembers": list}
			code, msg := s.call("PUT", objectPath(o, true)+"/status", o, &asController, false)
			last = fmt.Sprintf("%d %s", code, msg)
			return code == 200
		}, func() string { return last })
	}
	waits := func(want string) {
		t.Helper()
		waitUntil(t, 90*time.Second, "pendingMembers "+want, func() bool { return pending() == want }, func() string { return pending() + "\nKRO:\n" + kro.tail() })
	}
	member("editor", false, "bob@example.com")
	member("viewer", false)
	waits("[carl@example.com dee@example.com]")
	settled("the root to stay ACTIVE while people wait for an account", true)
	member("editor", true, "bob@example.com", "carl@example.com")
	member("viewer", true, "dee@example.com")
	waits("[]")

	// The most people a root holds, none with an account yet, are within
	// KRO's cost limits and the ones of the admission policies.
	many := func(n int, prefix string) []any {
		out := []any{}
		for i := range n {
			out = append(out, fmt.Sprintf("%s.%03d.a-long-enough-name@engineering.example.com", prefix, i))
		}
		return out
	}
	change(append([]any{"ann@example.com"}, many(63, "owner")...), many(200, "editor"), many(200, "viewer"))
	members := func(role string) int {
		l, _ := field(read(stub(kc, "GroupMembership", "acme", "acme-roles-"+role)), "spec", "members").([]any)
		return len(l)
	}
	waitUntil(t, 90*time.Second, "every person in the memberships", func() bool {
		return members("owner") == 64 && members("editor") == 200 && members("viewer") == 200
	}, kro.tail)
	member("editor", false)
	member("viewer", false)
	waitUntil(t, 90*time.Second, "400 people to wait for an account", func() bool {
		l, _ := field(read(root), "status", "pendingMembers").([]any)
		return len(l) == 400
	}, kro.tail)
	settled("the root to be ACTIVE with the most people", true)

	// Everyone but an owner leaves, and the groups stay, empty.
	change([]any{"ann@example.com"}, nil, nil)
	waitUntil(t, 90*time.Second, "the memberships to be empty", func() bool {
		return members("owner") == 1 && members("editor") == 0 && members("viewer") == 0 && pending() == "[]"
	}, func() string { return pending() + kro.tail() })
	settled("the root to be ACTIVE with an owner alone", true)

	// The commit that takes the broker off, in the order that is worse for
	// KRO: the guard first, then the definition.
	// KRO's bind goes after the probe: without it, RBAC refuses the probe
	// before the guard sees it.
	s.apply(guard, admin)
	var last string
	waitUntil(t, time.Minute, "kro-child-guard without the broker to hold", func() bool {
		b := stub(rbac, "RoleBinding", "acme", "acme-holos-broker-seed")
		live := read(seed)
		if live == nil {
			last = "the binding is gone"
			return false
		}
		meta(b)["labels"] = meta(live)["labels"]
		b["roleRef"], b["subjects"] = live["roleRef"], live["subjects"]
		meta(b)["resourceVersion"] = meta(live)["resourceVersion"]
		code, msg := s.call("PUT", objectPath(b, true), b, &asKRO, true)
		last = fmt.Sprintf("%d %s", code, msg)
		return code == 403 && strings.Contains(msg, "kro-child-guard")
	}, func() string { return "KRO writes the binding: " + last })
	s.apply(bindable, admin)
	apply(without)
	settled("the root to be ACTIVE without the broker's binding", false)
	if v, _ := field(read(ns), "metadata", "annotations", "holos.run/stops").(string); !strings.Contains(v, "answers-000") {
		t.Errorf("the namespace has the stops %q without the broker, want the one it had", v)
	}

	// The project can still be deleted, with all it holds.
	if code, msg := s.call("DELETE", objectPath(root, true), nil, &siteOwner, false); code != 200 && code != 202 {
		t.Fatalf("a site owner deletes the root: %d %s", code, msg)
	}
	waitUntil(t, 90*time.Second, "the root and what it holds to be gone", func() bool {
		if read(root) != nil {
			return false
		}
		for _, c := range kept {
			if read(c) != nil {
				return false
			}
		}
		return true
	}, kro.tail)
}
