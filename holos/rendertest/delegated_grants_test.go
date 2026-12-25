package rendertest

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
)

const (
	authnNamespace     = "seabank-authenticator"
	writesAccount      = "delegated-writes"
	firstWriteAccount  = "delegated-first-write"
	writesIdentityRole = "delegated-writes-identity"
	identityLabel      = "console.holos.run/aggregate-to-delegated-writes-identity"
)

// TestDelegatedWritesGrants checks the two impersonators' constrained grants
// (Delegated_Writes, constrained-grants-for-the-two-impersonators) in a real
// kube-apiserver of the version the garage runs, with RBAC alone and nobody
// made cluster-admin: each account presents its own ServiceAccount token and
// the impersonation headers its authenticator Backend sends, and the API
// server's constrained impersonation, on by default since 1.36, allows or
// refuses the request.
//
// The grants are marina's render of the console-project-root component, and
// a root's two children of the grants, its identity ClusterRole and its
// RoleBinding of the writes account's action role, are its definition's
// templates for a root acme of the one owner ann@example.com. kube-apiserver
// alone runs no controller-manager, so the test does what the ClusterRole
// aggregation controller does: it copies the rules of each labelled role into
// the writes account's identity role, and binds the owner group to the
// HolosAgent's admin role in acme, as admin aggregates it.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestDelegatedWritesGrants(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	for _, name := range []string{authnNamespace, "acme", "other"} {
		ns := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if name == "acme" {
			setLabel(ns, projectRootLabel, "acme")
		}
		s.create(ns)
	}
	// acme carries a root: its ConfigMap project lists its one owner, which
	// project-root-pairing reads.
	s.create(map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "project", "namespace": "acme"},
		"data":     map[string]any{"name": "acme", "owners": "ann@example.com", "ownerGroup": "/projects/acme/roles/owner", "ownersRevision": "0"},
	})
	for _, name := range []string{writesAccount, firstWriteAccount, "seabank-authenticator-impersonator"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": name, "namespace": authnNamespace}})
	}
	s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "holos-broker"}})
	s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "holos-broker", "namespace": "holos-broker"}})
	for _, c := range []struct{ kind, plural string }{{projectRootKind, projectRootPlural}, {"HolosAgent", "holosagents"}} {
		crd := kindCRD(c.kind, c.plural)
		meta(crd)["name"] = c.plural + "." + projectRootGroup
		spec := crd["spec"].(map[string]any)
		spec["group"] = projectRootGroup
		if c.kind == "HolosAgent" {
			spec["scope"] = "Namespaced"
		}
		s.create(crd)
	}
	for _, plural := range []string{projectRootPlural, "holosagents"} {
		waitFor(t, plural+" to be served", func() bool {
			code, _ := s.call("GET", "/apis/"+projectRootGroup+"/v1alpha1/"+plural, nil, nil, false)
			return code == 200
		})
	}

	// The grants, as marina renders them.
	rendered := committed(t, "console-project-root")
	var definition map[string]any
	for _, o := range rendered {
		switch o["kind"] {
		case "ClusterRole", "ClusterRoleBinding":
			s.create(o)
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			switch meta(o)["name"] {
			case "project-root-pairing", "project-root-binding", "project-root-writers":
				s.create(o)
			}
		case "ResourceGraphDefinition":
			definition = o
		}
	}
	if definition == nil {
		t.Fatal("marina renders no ResourceGraphDefinition project-root")
	}
	var agentAdmin map[string]any
	for _, o := range committed(t, "kro") {
		if o["kind"] == "ClusterRole" && meta(o)["name"] == "holos-agent-admin" {
			agentAdmin = o
		}
	}
	if agentAdmin == nil {
		t.Fatal("marina renders no ClusterRole holos-agent-admin")
	}
	s.create(agentAdmin)

	// The root acme's children of the grants, from the definition's
	// templates.
	for _, id := range []string{"writesIdentity", "writesBinding"} {
		s.create(rootChild(t, definition, id, "acme", "ann@example.com"))
	}
	// The aggregation controller's work: the labelled roles' rules into the
	// writes account's identity role.
	aggregate(t, s)
	// admin's aggregation of the HolosAgent's admin role, for acme's owners.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
		"metadata": map[string]any{"name": "acme-owners", "namespace": "acme"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "holos-agent-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "oidc:/projects/acme/roles/owner"}},
	})
	// So that a refusal by the impersonated person's own RBAC cannot pass
	// for one of the grants', the same people hold the same rights in other.
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
		"metadata": map[string]any{"name": "acme-owners", "namespace": "other"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "holos-agent-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "oidc:/projects/acme/roles/owner"}},
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
		"metadata": map[string]any{"name": "test-configmaps"},
		"rules":    []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"configmaps"}, "verbs": []any{"*"}}},
	})
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
		"metadata": map[string]any{"name": "acme-owners-configmaps", "namespace": "acme"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "test-configmaps"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "oidc:/projects/acme/roles/owner"}},
	})

	writes := token(t, s, writesAccount)
	firstWrite := token(t, s, firstWriteAccount)
	other := token(t, s, "seabank-authenticator-impersonator")

	extras := map[string]string{
		"delegated.holos.run/project":    "acme",
		"delegated.holos.run/kind":       "HolosAgent",
		"delegated.holos.run/name":       "holos-agent",
		"delegated.holos.run/request-id": "0f8e7d6c",
	}
	owner := impersonation{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/acme/roles/owner"}, extras: extras}
	claimer := impersonation{user: "oidc:carl@example.com", groups: []string{claimersGroup}, extras: map[string]string{
		"delegated.holos.run/project":    "carl",
		"delegated.holos.run/kind":       projectRootKind,
		"delegated.holos.run/name":       "carl",
		"delegated.holos.run/request-id": "1a2b3c4d",
	}}
	with := func(base impersonation, f func(i *impersonation)) impersonation {
		i := base
		i.groups = append([]string{}, base.groups...)
		i.extras = map[string]string{}
		for k, v := range base.extras {
			i.extras[k] = v
		}
		f(&i)
		return i
	}

	agents := func(ns string) string {
		return "/apis/" + projectRootGroup + "/v1alpha1/namespaces/" + ns + "/holosagents"
	}
	agent := func(ns string) map[string]any {
		return map[string]any{
			"apiVersion": projectRootGroup + "/v1alpha1", "kind": "HolosAgent",
			"metadata": map[string]any{"name": "holos-agent", "namespace": ns},
			"spec":     map[string]any{},
		}
	}
	roots := "/apis/" + projectRootGroup + "/v1alpha1/" + projectRootPlural
	root := func(name, owner string) map[string]any {
		return map[string]any{
			"apiVersion": projectRootGroup + "/v1alpha1", "kind": projectRootKind,
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"owners": []any{owner}, "ownersRevision": 0},
		}
	}
	configMap := map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "x", "namespace": "acme"}}

	// expect makes one request as the account's token with the
	// impersonation, and checks its status code.
	expect := func(name string, want int, tok, method, path string, body any, imp *impersonation, contentType string) {
		t.Helper()
		code, msg := impersonate(t, s, tok, method, path, body, imp, contentType)
		if code != want {
			t.Errorf("%s: %d %s; want %d", name, code, msg, want)
		}
	}
	const merge = "application/merge-patch+json"
	const apply = "application/apply-patch+yaml"
	patch := map[string]any{"metadata": map[string]any{"annotations": map[string]any{"example.com/x": "y"}}}

	// The admission policies hold before the requests below.
	waitFor(t, "project-root-binding to hold", func() bool {
		code, msg := impersonate(t, s, writes, "POST", agents("acme")+"?dryRun=All", map[string]any{
			"apiVersion": projectRootGroup + "/v1alpha1", "kind": "HolosAgent",
			"metadata": map[string]any{"name": "other", "namespace": "acme"}, "spec": map[string]any{},
		}, &owner, "")
		return code == 403 && strings.Contains(msg, "binding:")
	})

	// The writes account, as acme's owner, on the contract kind in acme.
	expect("writes creates a HolosAgent as acme's owner in acme", 201, writes, "POST", agents("acme"), agent("acme"), &owner, "")
	expect("writes gets it", 200, writes, "GET", agents("acme")+"/holos-agent", nil, &owner, "")
	expect("writes patches it", 200, writes, "PATCH", agents("acme")+"/holos-agent", patch, &owner, merge)
	expect("writes applies it server-side", 200, writes, "PATCH", agents("acme")+"/holos-agent?fieldManager=holos-broker&force=true", agent("acme"), &owner, apply)
	expect("writes lists HolosAgents, a verb it may not make", 403, writes, "GET", agents("acme"), nil, &owner, "")
	expect("writes updates it, a verb it may not make", 403, writes, "PUT", agents("acme")+"/holos-agent", agent("acme"), &owner, "")
	expect("writes deletes it", 200, writes, "DELETE", agents("acme")+"/holos-agent", nil, &owner, "")

	// Admission holds what RBAC cannot: the record's one object, and the
	// owners the namespace's root lists.
	otherAgent := agent("acme")
	meta(otherAgent)["name"] = "other"
	expect("writes creates another HolosAgent than its record names", 403, writes, "POST", agents("acme"), otherAgent, &owner, "")

	// A form's record names the kind by its resource, and is held to the one
	// object in the same way.
	named := func(kind, name string) *impersonation {
		return ptr(with(owner, func(i *impersonation) {
			i.extras["delegated.holos.run/kind"], i.extras["delegated.holos.run/name"] = kind, name
		}))
	}
	expect("a record names the kind by its resource", 201, writes, "POST", agents("acme")+"?dryRun=All", agent("acme"), named("holosagents", "holos-agent"), "")
	expect("a record names the resource and another object", 403, writes, "POST", agents("acme")+"?dryRun=All", agent("acme"), named("holosagents", "other"), "")
	expect("a record names another resource", 403, writes, "POST", agents("acme")+"?dryRun=All", agent("acme"), named("temporalnamespaces", "holos-agent"), "")
	expect("a record names a subresource", 403, writes, "POST", agents("acme")+"?dryRun=All", agent("acme"), named("holosagents/status", "holos-agent"), "")

	// Nothing but the contract kind, nowhere but acme, nobody but its owner.
	expect("writes creates a ConfigMap, not a contract kind, which the owner may", 403, writes, "POST", "/api/v1/namespaces/acme/configmaps", configMap, &owner, "")
	expect("writes creates a HolosAgent in another namespace, where the owner may", 403, writes, "POST", agents("other"), agent("other"), &owner, "")
	expect("writes names a person who is not acme's owner", 403, writes, "POST", agents("acme"), agent("acme"), ptr(with(owner, func(i *impersonation) { i.user = "oidc:bob@example.com" })), "")
	expect("writes names another group", 403, writes, "POST", agents("acme"), agent("acme"), ptr(with(owner, func(i *impersonation) { i.groups = append(i.groups, "system:masters") })), "")
	expect("writes names the claimers group", 403, writes, "POST", agents("acme"), agent("acme"), ptr(with(owner, func(i *impersonation) { i.groups = []string{claimersGroup} })), "")
	expect("writes sends another extra", 403, writes, "POST", agents("acme"), agent("acme"), ptr(with(owner, func(i *impersonation) { i.extras["scopes"] = "admin" })), "")
	expect("writes names a ServiceAccount", 403, writes, "POST", agents("acme"), agent("acme"), &impersonation{user: "system:serviceaccount:acme:default"}, "")
	expect("writes creates a root as the owner", 403, writes, "POST", roots, root("other", "ann@example.com"), &owner, "")
	expect("writes creates a HolosAgent as itself", 403, writes, "POST", agents("acme"), agent("acme"), nil, "")

	// The first-write account, as a person in the claimers group.
	expect("first-write creates a root as a claimer", 201, firstWrite, "POST", roots, root("carl", "carl@example.com"), &claimer, "")
	expect("first-write gets a root", 403, firstWrite, "GET", roots+"/carl", nil, &claimer, "")
	expect("first-write deletes a root", 403, firstWrite, "DELETE", roots+"/carl", nil, &claimer, "")
	expect("first-write creates a HolosAgent as acme's owner", 403, firstWrite, "POST", agents("acme"), agent("acme"), &owner, "")
	expect("first-write names an owner group", 403, firstWrite, "POST", roots, root("dee", "carl@example.com"), ptr(with(claimer, func(i *impersonation) { i.groups = append(i.groups, "oidc:/projects/acme/roles/owner") })), "")
	expect("first-write names the platform's owners", 403, firstWrite, "POST", roots, root("dee", "carl@example.com"), ptr(with(claimer, func(i *impersonation) { i.groups = []string{"oidc:/platform/owners"} })), "")
	expect("first-write sends another extra", 403, firstWrite, "POST", roots, root("dee", "carl@example.com"), ptr(with(claimer, func(i *impersonation) { i.extras["scopes"] = "admin" })), "")
	expect("first-write creates a root as itself", 403, firstWrite, "POST", roots, root("dee", "carl@example.com"), nil, "")

	// An account with neither grant, as the kubectl Backend's impersonator
	// is here, may do neither.
	expect("another account creates a root as a claimer", 403, other, "POST", roots, root("dee", "carl@example.com"), &claimer, "")
	expect("another account creates a HolosAgent as acme's owner", 403, other, "POST", agents("acme"), agent("acme"), &owner, "")

	// The platform broker applies an owner change to a root as itself: it
	// raises the root's owners and ownersRevision, which project-root-writers
	// lets it do upward alone, and holds no other right on it or anything
	// else.
	broker := tokenIn(t, s, "holos-broker", "holos-broker")
	ownersPatch := func(rev int, owners ...string) map[string]any {
		list := []any{}
		for _, o := range owners {
			list = append(list, o)
		}
		return map[string]any{"spec": map[string]any{"owners": list, "ownersRevision": rev}}
	}
	expect("the broker gets a root", 200, broker, "GET", roots+"/carl", nil, nil, "")
	expect("the broker lists the roots", 200, broker, "GET", roots, nil, nil, "")
	expect("the broker applies an owner change", 200, broker, "PATCH", roots+"/carl", ownersPatch(1, "carl@example.com", "dee@example.com"), nil, merge)
	expect("the broker applies an older owner change", 422, broker, "PATCH", roots+"/carl", ownersPatch(0, "carl@example.com"), nil, merge)
	expect("the broker changes a root's labels", 403, broker, "PATCH", roots+"/carl", map[string]any{"metadata": map[string]any{"labels": map[string]any{"example.com/x": "y"}}}, nil, merge)
	expect("the broker creates a root as itself", 403, broker, "POST", roots, root("dee", "dee@example.com"), nil, "")
	expect("the broker writes a contract kind as itself", 403, broker, "POST", agents("acme"), agent("acme"), nil, "")
	expect("the broker reads a ConfigMap", 403, broker, "GET", "/api/v1/namespaces/acme/configmaps/project", nil, nil, "")

	// Neither account holds the classic verb anywhere: the API server tries
	// it last, and it is not limited to the contract kinds.
	for _, account := range []string{writesAccount, firstWriteAccount} {
		for _, res := range []string{"users", "groups", "serviceaccounts", "userextras", "uids"} {
			review := map[string]any{
				"apiVersion": "authorization.k8s.io/v1", "kind": "SubjectAccessReview",
				"spec": map[string]any{
					"user":               "system:serviceaccount:" + authnNamespace + ":" + account,
					"groups":             []any{"system:serviceaccounts", "system:serviceaccounts:" + authnNamespace, "system:authenticated"},
					"resourceAttributes": map[string]any{"verb": "impersonate", "resource": res, "group": map[bool]string{true: "authentication.k8s.io", false: ""}[res == "userextras" || res == "uids"]},
				},
			}
			code, body := s.call("POST", "/apis/authorization.k8s.io/v1/subjectaccessreviews", review, nil, false)
			if code != 201 || !strings.Contains(body, `"allowed":false`) {
				t.Errorf("%s may impersonate %s with the classic verb: %d %s", account, res, code, body)
			}
		}
	}
}

func ptr[T any](v T) *T { return &v }

// impersonation is what an authenticator Backend sends: the person, their
// groups and the extras.
type impersonation struct {
	user   string
	groups []string
	extras map[string]string
}

// impersonate makes one request with tok as its bearer token and imp's
// impersonation headers, the extras' keys escaped as the Backend sends them.
func impersonate(t *testing.T, s *apiServer, tok, method, path string, body any, imp *impersonation, contentType string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, s.url+path, r)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if contentType == "" {
		contentType = "application/json"
	}
	req.Header.Set("Content-Type", contentType)
	if imp != nil {
		req.Header.Set("Impersonate-User", imp.user)
		for _, g := range imp.groups {
			req.Header.Add("Impersonate-Group", g)
		}
		for k, v := range imp.extras {
			req.Header["Impersonate-Extra-"+url.PathEscape(k)] = []string{v}
		}
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var st struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &st) == nil && st.Message != "" {
			return resp.StatusCode, st.Message
		}
	}
	return resp.StatusCode, string(b)
}

// token is a token of the ServiceAccount name in the authenticator's
// namespace, from the TokenRequest API.
func token(t *testing.T, s *apiServer, name string) string {
	t.Helper()
	return tokenIn(t, s, authnNamespace, name)
}

// tokenIn is a token of the ServiceAccount name in namespace ns, from the
// TokenRequest API.
func tokenIn(t *testing.T, s *apiServer, ns, name string) string {
	t.Helper()
	code, body := s.call("POST", "/api/v1/namespaces/"+ns+"/serviceaccounts/"+name+"/token",
		map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenRequest", "spec": map[string]any{"expirationSeconds": 3600}}, nil, false)
	if code != 201 {
		t.Fatalf("token for %s: %d %s", name, code, body)
	}
	var out struct {
		Status struct {
			Token string `json:"token"`
		} `json:"status"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.Status.Token == "" {
		t.Fatalf("token for %s: %v %s", name, err, body)
	}
	return out.Status.Token
}

// rootChild is the child id of the definition's templates for a root name
// with the one owner, its CEL replaced as KRO would replace it.
func rootChild(t *testing.T, definition map[string]any, id, name, owner string) map[string]any {
	t.Helper()
	for _, r := range definition["spec"].(map[string]any)["resources"].([]any) {
		res := r.(map[string]any)
		if res["id"] != id {
			continue
		}
		b, err := json.Marshal(res["template"])
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		s = strings.ReplaceAll(s, `"${schema.spec.owners.map(e, 'oidc:' + e)}"`, `["oidc:`+owner+`"]`)
		s = strings.ReplaceAll(s, "${schema.metadata.name}", name)
		s = strings.ReplaceAll(s, "${projectNamespace.metadata.name}", name)
		if strings.Contains(s, "${") {
			t.Fatalf("the template %s holds CEL the test does not replace: %s", id, s)
		}
		var out map[string]any
		if err := json.Unmarshal([]byte(s), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Fatalf("the definition has no child %s", id)
	return nil
}

// aggregate does what the ClusterRole aggregation controller does for the
// writes account's identity role: its rules become those of every
// ClusterRole its selector matches.
func aggregate(t *testing.T, s *apiServer) {
	t.Helper()
	code, body := s.call("GET", "/apis/rbac.authorization.k8s.io/v1/clusterroles?labelSelector="+url.QueryEscape(identityLabel+"=true"), nil, nil, false)
	if code != 200 {
		t.Fatalf("list the labelled ClusterRoles: %d %s", code, body)
	}
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) == 0 {
		t.Fatal("no ClusterRole carries the identity label")
	}
	rules := []any{}
	for _, o := range list.Items {
		rules = append(rules, o["rules"].([]any)...)
	}
	role := s.get(map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": map[string]any{"name": writesIdentityRole}})
	role["rules"] = rules
	if code, msg := s.call("PUT", objectPath(role, true), role, nil, false); code != 200 {
		t.Fatalf("aggregate into %s: %d %s", writesIdentityRole, code, msg)
	}
}
