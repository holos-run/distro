package rendertest

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestSecretsManagerRBAC checks, on every cluster, what the secrets-manager
// component renders for the Secrets Manager's move to Kubernetes RBAC
// (SecretsManager.rbac, components/secrets-manager.cue). Where the cluster
// pins a release before 0.22.0, none of it renders. From 0.22.0:
//
//   - the ScheduledGrant CRD, which Argo CD never prunes or deletes, the
//     holos ClusterRoles and the admission policies, every binding with a
//     param naming secrets-manager/secrets-manager-policy;
//   - that param, whose values are the console's flags and whose marker is
//     the console's --authorization-mode;
//   - the controller, from the console's image, with the console's prefixes
//     and domain, as the ServiceAccount the param names, with pods the
//     console's selectors do not select;
//   - holos-org-creator and holos-namespace-creator bound to the groups the
//     console's --org-creator-roles names, as the authenticator forwards
//     them, by full path before holos-authenticator 0.25.0 and oidc: and the
//     path from it, and never to a system: group, and
//     holos-unmanaged-namespace-creator bound to no one;
//   - the param's platform: Argo CD's application controller, as the argocd
//     component names its ServiceAccount, and the organization and project
//     Namespaces management-namespaces renders, every one of them and no
//     other;
//   - the console reads the param, and its ServiceAccount holds the rights
//     of secretsManager.consoleRights, the mode where it is unset: with the
//     kubernetes mode's, list namespaces alone and nothing on Secrets; with
//     the others', every write of Namespaces, patch for migrate --reverse,
//     and the ClusterRole of its rights on Secrets: before 0.23.0
//     secrets-manager-secrets, bound in each project git owns, and from it
//     secrets-manager-console-secrets, which git binds nowhere and the
//     controller binds in every project, as its --console-user, the param's
//     console, with bind on that ClusterRole alone;
//   - in the kubernetes mode each grant of those Namespaces is also a
//     RoleBinding of a holos role to the subject the authenticator names
//     (TestSecretsManagerGitGrants).
//
// TestSecretsManagerRBACRender renders rbacVersion in each mode, and
// rbacPrevVersion in the annotations and shadow modes, and checks each the
// same way.
func TestSecretsManagerRBAC(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		t.Run(cluster, func(t *testing.T) {
			checkSecretsManagerRBAC(t, filepath.Join(cdir, "components"), clusterOIDCNames(t, cluster), pinString(t, cluster, "secretsManager", "consoleRights"))
		})
	}
}

// checkSecretsManagerRBAC checks TestSecretsManagerRBAC's render of one
// cluster in dir, the directory of its components' directories, of which it
// reads secrets-manager's, management-namespaces' and argocd's. names is how
// the cluster's authenticator names people and groups (oidcNames), and
// consoleRights the cluster's pin secretsManager.consoleRights, empty where
// it is unset.
func checkSecretsManagerRBAC(t *testing.T, dir string, names oidcNames, consoleRights string) {
	t.Helper()
	version := regexp.MustCompile(`:v([0-9]+)\.([0-9]+)\.[0-9]+@`)
	docs := readDocs(t, filepath.Join(dir, "secrets-manager"))
	console := find(docs, "Deployment", "secrets-manager")
	if console == nil {
		t.Fatal("no Deployment secrets-manager")
	}
	c := field(console, "spec", "template", "spec", "containers").([]any)[0]
	image, _ := field(c, "image").(string)
	m := version.FindStringSubmatch(image)
	if m == nil {
		t.Fatalf("the console's image %q has no v<version>@<digest>", image)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	args := map[string]string{}
	for _, a := range strs(field(c, "args")) {
		k, v, _ := strings.Cut(a, "=")
		args[k] = v
	}
	param := find(docs, "ConfigMap", "secrets-manager-policy")
	controller := find(docs, "Deployment", "secrets-manager-controller")
	crd := find(docs, "CustomResourceDefinition", "scheduledgrants.secrets.holos.run")

	if major == 0 && minor < 22 {
		if param != nil || controller != nil || crd != nil {
			t.Errorf("renders the param %v, the controller %v or the CRD %v before 0.22.0", param != nil, controller != nil, crd != nil)
		}
		for _, d := range docs {
			if k := d["kind"]; k == "ValidatingAdmissionPolicy" || k == "ValidatingAdmissionPolicyBinding" {
				t.Errorf("renders %s %v before 0.22.0", k, field(d, "metadata", "name"))
			}
		}
		if _, ok := args["--authorization-mode"]; ok {
			t.Error("sets --authorization-mode before 0.22.0")
		}
		return
	}

	if crd == nil || param == nil || controller == nil {
		t.Fatalf("renders the CRD %v, the param %v and the controller %v, want all three", crd != nil, param != nil, controller != nil)
	}
	if got := field(crd, "metadata", "annotations", "argocd.argoproj.io/sync-options"); got != "Prune=false,Delete=false" {
		t.Errorf("the CRD's sync-options are %v, want Prune=false,Delete=false", got)
	}
	for _, role := range []string{
		"holos-org-viewer", "holos-org-editor", "holos-org-owner",
		"holos-project-viewer", "holos-project-editor", "holos-project-owner",
		"holos-org-creator", "holos-namespace-creator", "holos-unmanaged-namespace-creator",
	} {
		if find(docs, "ClusterRole", role) == nil {
			t.Errorf("no ClusterRole %s", role)
		}
	}
	bindings := 0
	for _, d := range docs {
		if d["kind"] != "ValidatingAdmissionPolicyBinding" {
			continue
		}
		bindings++
		if ref := field(d, "spec", "paramRef"); ref != nil {
			if field(ref, "namespace") != "secrets-manager" || field(ref, "name") != "secrets-manager-policy" {
				t.Errorf("binding %v names the param %v, want secrets-manager/secrets-manager-policy", field(d, "metadata", "name"), ref)
			}
		}
	}
	if bindings == 0 {
		t.Error("no ValidatingAdmissionPolicyBinding")
	}
	if b := find(docs, "ClusterRoleBinding", "holos-unmanaged-namespace-creator"); b != nil {
		t.Errorf("binds holos-unmanaged-namespace-creator to %v, want no one: the policy leaves ServiceAccounts to RBAC", field(b, "subjects"))
	}

	// The param's platform: Argo CD's application controller, in the
	// organizations and projects git owns, all of them.
	argo := find(readDocs(t, filepath.Join(dir, "argocd")), "ServiceAccount", "argocd-application-controller")
	if argo == nil {
		t.Fatal("the argocd component renders no ServiceAccount argocd-application-controller")
	}
	wantSA := "system:serviceaccount:" + field(argo, "metadata", "namespace").(string) + ":argocd-application-controller"
	if got := field(param, "data", "platformServiceAccounts"); got != wantSA {
		t.Errorf("the param's platformServiceAccounts are %v, want Argo CD's application controller alone, %s", got, wantSA)
	}
	managed := readDocs(t, filepath.Join(dir, "management-namespaces"))
	var owned []string
	for _, d := range managed {
		if d["kind"] != "Namespace" || field(d, "metadata", "labels", "app.kubernetes.io/managed-by") != "holos.run" {
			continue
		}
		if rt := field(d, "metadata", "labels", "holos.run/resource-type"); rt == "organization" || rt == "project" {
			owned = append(owned, field(d, "metadata", "name").(string))
		}
	}
	slices.Sort(owned)
	if got, _ := field(param, "data", "platformNamespaces").(string); len(owned) == 0 || got != strings.Join(owned, ",") {
		t.Errorf("the param's platformNamespaces are %q, want the organizations and projects management-namespaces renders, %v", got, owned)
	}

	// The param carries the console's values, and its marker is the
	// console's ceiling.
	for k, flag := range map[string]string{
		"namespacePrefix":    "--namespace-prefix",
		"organizationPrefix": "--organization-prefix",
		"projectPrefix":      "--project-prefix",
		"metadataDomain":     "--metadata-domain",
		"subjectPrefix":      "--subject-prefix",
	} {
		if got := field(param, "data", k); got != args[flag] || got == "" {
			t.Errorf("the param's %s is %v, want the console's %s, %q", k, got, flag, args[flag])
		}
	}
	mode := args["--authorization-mode"]
	if got := field(param, "metadata", "annotations", "holos.run/authorization-mode"); got != mode || mode == "" {
		t.Errorf("the marker is %v, want the console's --authorization-mode, %q", got, mode)
	}
	if args["--policy-namespace"] != "secrets-manager" || args["--policy-param"] != "secrets-manager-policy" {
		t.Errorf("the console reads the param %s/%s, want secrets-manager/secrets-manager-policy", args["--policy-namespace"], args["--policy-param"])
	}
	consoleSA, _ := field(console, "spec", "template", "spec", "serviceAccountName").(string)
	if got := field(param, "data", "consoleServiceAccount"); got != "system:serviceaccount:secrets-manager:"+consoleSA {
		t.Errorf("the param's console is %v, want the console's ServiceAccount %s", got, consoleSA)
	}
	if find(docs, "Role", consoleSA) == nil || find(docs, "RoleBinding", consoleSA) == nil {
		t.Errorf("no Role and RoleBinding %s to read the param", consoleSA)
	}

	// The controller.
	cc := field(controller, "spec", "template", "spec", "containers").([]any)[0]
	if got := field(cc, "image"); got != image {
		t.Errorf("the controller's image is %v, want the console's, %s", got, image)
	}
	cargs := map[string]string{}
	for i, a := range strs(field(cc, "args")) {
		if i == 0 && a != "controller" {
			t.Errorf("the controller's first argument is %q, want controller", a)
		}
		k, v, _ := strings.Cut(a, "=")
		cargs[k] = v
	}
	for _, flag := range []string{"--namespace-prefix", "--organization-prefix", "--project-prefix", "--metadata-domain", "--subject-prefix", "--policy-namespace", "--policy-param"} {
		if cargs[flag] != args[flag] {
			t.Errorf("the controller's %s is %q, want the console's, %q", flag, cargs[flag], args[flag])
		}
	}
	if _, ok := cargs["--leader-elect"]; !ok {
		t.Error("the controller does not elect a leader")
	}
	sa, _ := field(controller, "spec", "template", "spec", "serviceAccountName").(string)
	user := "system:serviceaccount:secrets-manager:" + sa
	if field(param, "data", "controllerServiceAccount") != user || cargs["--controller-user"] != user {
		t.Errorf("the param's controller is %v and the controller's --controller-user %q, want its ServiceAccount, %s", field(param, "data", "controllerServiceAccount"), cargs["--controller-user"], user)
	}
	if sa != "secrets-manager-controller" {
		t.Errorf("the controller runs as %s, want secrets-manager-controller, which the controller fence policy names", sa)
	}

	// From 0.23.0 the controller binds the console's rights on Secrets,
	// secrets-manager-console-secrets, in every project, as its
	// --console-user, the param's console, and holds bind on that
	// ClusterRole alone, in every mode.
	bindsConsole := major > 0 || minor >= 23
	secretsRole, otherRole := "secrets-manager-secrets", "secrets-manager-console-secrets"
	if bindsConsole {
		secretsRole, otherRole = otherRole, secretsRole
	}
	consoleUser, ok := cargs["--console-user"]
	var bindsRole bool
	for _, r := range field(find(docs, "ClusterRole", sa), "rules").([]any) {
		if slices.Contains(strs(field(r, "resourceNames")), secretsRole) {
			bindsRole = slices.Equal(strs(field(r, "verbs")), []string{"bind"})
		}
	}
	switch {
	case bindsConsole && (consoleUser != field(param, "data", "consoleServiceAccount") || !bindsRole):
		t.Errorf("the controller's --console-user is %q and it may bind %s %v, want the param's console, %v, and bind alone", consoleUser, secretsRole, bindsRole, field(param, "data", "consoleServiceAccount"))
	case !bindsConsole && (ok || bindsRole):
		t.Errorf("before 0.23.0 the controller has --console-user %v and may bind %s %v, want neither", ok, secretsRole, bindsRole)
	}
	podLabels, _ := field(controller, "spec", "template", "metadata", "labels").(map[string]any)
	selects := func(selector any) bool {
		sel, _ := selector.(map[string]any)
		for k, v := range sel {
			if podLabels[k] != v {
				return false
			}
		}
		return len(sel) > 0
	}
	if selects(field(find(docs, "Service", "secrets-manager"), "spec", "selector")) || selects(field(console, "spec", "selector", "matchLabels")) {
		t.Errorf("the console's Service or Deployment selects the controller's pods, %v", podLabels)
	}

	// The org creators, as --org-creator-roles names them and the
	// authenticator forwards them: their full paths before holos-authenticator
	// 0.25.0, oidc: and the path from it (oidcNames).
	var groups []string
	for _, g := range strings.Split(args["--org-creator-roles"], ",") {
		if g != "" {
			groups = append(groups, names.group(g))
		}
	}
	for _, role := range []string{"holos-org-creator", "holos-namespace-creator"} {
		b := find(docs, "ClusterRoleBinding", role)
		if len(groups) == 0 {
			if b != nil {
				t.Errorf("ClusterRoleBinding %s with no org creators", role)
			}
			continue
		}
		if b == nil || field(b, "roleRef", "name") != role {
			t.Fatalf("no ClusterRoleBinding %s of ClusterRole %s", role, role)
		}
		var got []string
		for _, s := range field(b, "subjects").([]any) {
			name, _ := field(s, "name").(string)
			if field(s, "kind") != "Group" || strings.HasPrefix(name, "system:") {
				t.Errorf("ClusterRoleBinding %s binds %v, want only the org creators' groups", role, s)
			}
			got = append(got, name)
		}
		if !slices.Equal(got, groups) {
			t.Errorf("ClusterRoleBinding %s binds %v, want --org-creator-roles as the authenticator names them, %v", role, got, groups)
		}
	}

	// The console's rights are the overlay of consoleRights, the mode where
	// it is unset: list namespaces alone in the kubernetes mode, and in the
	// others, or with shadow's rights in the kubernetes mode, read and write
	// Namespaces, with patch for migrate --reverse, and secretsRole, bound
	// in each project git owns before 0.23.0 and by git nowhere from it.
	rights := cmp.Or(consoleRights, mode)
	if rights != mode && (mode != "kubernetes" || rights != "shadow") {
		t.Fatalf("consoleRights is %s in the %s mode, which cue vet refuses", rights, mode)
	}
	secrets := find(docs, "ClusterRole", secretsRole)
	if find(docs, "ClusterRole", otherRole) != nil {
		t.Errorf("renders ClusterRole %s, want %s", otherRole, secretsRole)
	}
	rules := field(find(docs, "ClusterRole", consoleSA), "rules")
	var bound []string
	for _, d := range slices.Concat(managed, docs) {
		if ref := field(d, "roleRef", "name"); d["kind"] == "RoleBinding" && (ref == secretsRole || ref == otherRole) {
			bound = append(bound, field(d, "metadata", "namespace").(string))
		}
	}
	slices.Sort(bound)
	var projects []string
	for _, ns := range owned {
		if strings.HasPrefix(ns, field(param, "data", "namespacePrefix").(string)+field(param, "data", "projectPrefix").(string)) {
			projects = append(projects, ns)
		}
	}
	if rights == "kubernetes" {
		want := []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"namespaces"}, "verbs": []any{"list"}}}
		if secrets != nil || len(bound) > 0 || !reflect.DeepEqual(rules, want) {
			t.Errorf("with the kubernetes mode's rights the console holds %v, %s is rendered %v and bound in %v, want list namespaces alone", rules, secretsRole, secrets != nil, bound)
		}
		return
	}
	if bindsConsole {
		projects = nil
	}
	want := []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"namespaces"}, "verbs": []any{"get", "list", "create", "update", "patch", "delete"}}}
	if !reflect.DeepEqual(rules, want) {
		t.Errorf("with the %s mode's rights the console holds %v on namespaces, want %v", rights, rules, want)
	}
	if secrets == nil || !slices.Contains(strs(field(field(secrets, "rules").([]any)[0], "verbs")), "patch") {
		t.Errorf("with the %s mode's rights %s is %v, want it with patch", rights, secretsRole, secrets)
	}
	if !slices.Equal(bound, projects) || len(projects) == 0 && !bindsConsole {
		t.Errorf("with the %s mode's rights git binds %s in %v, want %v", rights, secretsRole, bound, projects)
	}
}

// TestSecretsManagerGitGrants checks, on every cluster, the grants of the
// organizations and projects git owns (SecretsManager.git), which
// management-namespaces renders. Their share annotations are rendered in every
// mode. In the kubernetes mode of the Secrets Manager, where the annotations
// decide nothing, each grant of a share annotation is also a RoleBinding in
// its Namespace (#GitGrant): of holos-org-<role> or holos-project-<role> to
// one Group or User, oidc: and the principal, lowercased, as the authenticator
// names it; with no managed-by label and no holos.run/source, so the console
// shows it read-only and never deletes it; named platform-, a DNS-1123
// subdomain that no name of the console, the controller or the migration
// starts with. In every other mode no binding of a holos role is rendered.
func TestSecretsManagerGitGrants(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, cdir := range clusters {
		t.Run(filepath.Base(cdir), func(t *testing.T) {
			checkSecretsManagerGitGrants(t, filepath.Join(cdir, "components"))
		})
	}
}

// checkSecretsManagerGitGrants checks TestSecretsManagerGitGrants' render of
// one cluster in dir, the directory of its components' directories, of which
// it reads secrets-manager's and management-namespaces'.
func checkSecretsManagerGitGrants(t *testing.T, dir string) {
	t.Helper()
	dns1123 := regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
	param := find(readDocs(t, filepath.Join(dir, "secrets-manager")), "ConfigMap", "secrets-manager-policy")
	mode, _ := field(param, "metadata", "annotations", "holos.run/authorization-mode").(string)
	docs := readDocs(t, filepath.Join(dir, "management-namespaces"))

	type grant struct{ namespace, role, kind, name string }
	var want []grant
	for _, d := range docs {
		if d["kind"] != "Namespace" {
			continue
		}
		ns, _ := field(d, "metadata", "name").(string)
		short := map[any]string{"organization": "org", "project": "project"}[field(d, "metadata", "labels", "holos.run/resource-type")]
		if short == "" {
			t.Errorf("Namespace %s is no organization or project", ns)
			continue
		}
		for key, kind := range map[string]string{"holos.run/share-roles": "Group", "holos.run/share-users": "User"} {
			value, ok := field(d, "metadata", "annotations", key).(string)
			if !ok {
				continue
			}
			var grants []struct{ Principal, Role string }
			if err := json.Unmarshal([]byte(value), &grants); err != nil || len(grants) == 0 {
				t.Errorf("Namespace %s's %s is %q, want a JSON list of grants: %v", ns, key, value, err)
			}
			for _, g := range grants {
				want = append(want, grant{ns, "holos-" + short + "-" + g.Role, kind, "oidc:" + strings.ToLower(g.Principal)})
			}
		}
	}
	if len(want) == 0 {
		t.Fatal("no grant on any organization or project git owns")
	}

	var got []grant
	for _, d := range docs {
		if d["kind"] != "RoleBinding" || !strings.HasPrefix(fmt.Sprint(field(d, "roleRef", "name")), "holos-") {
			continue
		}
		name, _ := field(d, "metadata", "name").(string)
		ns, _ := field(d, "metadata", "namespace").(string)
		if !strings.HasPrefix(name, "platform-") || len(name) > 253 || !dns1123.MatchString(name) {
			t.Errorf("RoleBinding %s/%s is not a DNS-1123 name starting platform-", ns, name)
		}
		if field(d, "metadata", "labels", "app.kubernetes.io/managed-by") != nil || field(d, "metadata", "annotations", "holos.run/source") != nil {
			t.Errorf("RoleBinding %s/%s carries the managed-by label or holos.run/source, so the console would manage it", ns, name)
		}
		subjects, _ := field(d, "subjects").([]any)
		if len(subjects) != 1 || field(subjects[0], "apiGroup") != "rbac.authorization.k8s.io" {
			t.Errorf("RoleBinding %s/%s binds %v, want one User or Group", ns, name, subjects)
			continue
		}
		if field(d, "roleRef", "kind") != "ClusterRole" || field(d, "roleRef", "apiGroup") != "rbac.authorization.k8s.io" {
			t.Errorf("RoleBinding %s/%s refers to %v, want a ClusterRole", ns, name, field(d, "roleRef"))
		}
		got = append(got, grant{ns, fmt.Sprint(field(d, "roleRef", "name")), fmt.Sprint(field(subjects[0], "kind")), fmt.Sprint(field(subjects[0], "name"))})
	}
	if mode != "kubernetes" {
		if len(got) > 0 {
			t.Errorf("in the %q mode renders RoleBindings of holos roles %v, want none", mode, got)
		}
		return
	}
	less := func(a, b grant) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) }
	slices.SortFunc(want, less)
	slices.SortFunc(got, less)
	if !slices.Equal(got, want) {
		t.Errorf("in the kubernetes mode the RoleBindings of holos roles are %v, want one for each grant of the share annotations, %v", got, want)
	}
}

// pinString is the string field of pin in the cluster's file of pins, or
// empty where the pin's block does not set it.
func pinString(t *testing.T, cluster, pin, field string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", cluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)\n\t` + pin + `: \{\n.*?\n\t\}\n`).FindString(string(data))
	if m := regexp.MustCompile(`\n\t\t` + field + `: +"([^"]*)"`).FindStringSubmatch(block); m != nil {
		return m[1]
	}
	return ""
}

// TestSecretsManagerVendor checks the vendored releases of the
// secrets-manager component against the checksums its comment lists for
// each, under the line "<version>'s, from commit <commit>": every file of
// vendor/<version> has the checksum listed for its path, and every listed
// path is a file there, so neither a file edited, added or removed by hand
// nor a list left behind by a re-vendor passes.
func TestSecretsManagerVendor(t *testing.T) {
	component := filepath.Join("..", "components", "secrets-manager")
	data, err := os.ReadFile(filepath.Join(component, "secrets-manager.cue"))
	if err != nil {
		t.Fatal(err)
	}
	header := regexp.MustCompile(`^// ([0-9]+\.[0-9]+\.[0-9]+)'s, from commit [0-9a-f]+`)
	entry := regexp.MustCompile(`^//\t(\S+) +sha256:([0-9a-f]{64})$`)
	listed := map[string]map[string]string{}
	version := ""
	for _, line := range strings.Split(string(data), "\n") {
		if m := header.FindStringSubmatch(line); m != nil {
			version = m[1]
			listed[version] = map[string]string{}
		} else if m := entry.FindStringSubmatch(line); m != nil {
			if version == "" {
				t.Fatalf("secrets-manager.cue lists %s before any line naming its release", m[1])
			}
			listed[version][m[1]] = m[2]
		}
	}

	dirs, err := filepath.Glob(filepath.Join(component, "vendor", "*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatal("no vendored release")
	}
	for _, dir := range dirs {
		v := filepath.Base(dir)
		want := listed[v]
		if len(want) == 0 {
			t.Errorf("vendor/%s: secrets-manager.cue lists no checksums for it", v)
			continue
		}
		seen := map[string]bool{}
		err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			if got := hex.EncodeToString(sum[:]); want[rel] != got {
				t.Errorf("vendor/%s/%s: sha256:%s, secrets-manager.cue lists %q", v, rel, got, want[rel])
			}
			seen[rel] = true
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for rel := range want {
			if !seen[rel] {
				t.Errorf("vendor/%s/%s: listed in secrets-manager.cue, not vendored", v, rel)
			}
		}
	}
	for v := range listed {
		if _, err := os.Stat(filepath.Join(component, "vendor", v)); err != nil {
			t.Errorf("secrets-manager.cue lists checksums for %s, which is not vendored", v)
		}
	}
}

// rbacCluster is the cluster TestSecretsManagerRBACRender and
// TestSecretsManagerModePins pin, in a copy of the module, to the newest
// release with authorization modes, rbacVersion, the first, rbacPrevVersion,
// whose controller does not bind the console's rights on Secrets, or one
// before them, rbacOldVersion, and holos-authenticator to a release with the
// console's Backend, rbacAuthenticator, or to one before it,
// rbacOldAuthenticator, each at its index digest. Both pins are set whatever
// the cluster pins, so the tests hold as its pins move.
const (
	rbacCluster                = "tidepool"
	rbacVersion                = "0.23.1"
	rbacDigest                 = "sha256:07402d4f19ce8b8d3dd8f551fbcc02a3e0f1b56fef7cf33ce6249468632e317f"
	rbacPrevVersion            = "0.22.0"
	rbacPrevDigest             = "sha256:3d16971cb710c81deb473f5bcce28976a32aefe54429a45e270869d86b254442"
	rbacAuthenticator          = "0.25.1"
	rbacAuthenticatorDigest    = "sha256:785901ea6ec62f7db82fd818a5667bec5e26d1ca4299b33f69507805fbd8e1cf"
	rbacOldVersion             = "0.20.0"
	rbacOldDigest              = "sha256:e33d995aa4f21d4861b5e7715e9674f8bf305278cf359ad32f9ea55d38272d5c"
	rbacOldAuthenticator       = "0.22.0"
	rbacOldAuthenticatorDigest = "sha256:9501a38c3a1ade0d0824cdc0c52f18123038cac67e0e11a394d9f3262ee07d06"
)

// rbacPins is rbacCluster's file of pins with secretsManager at release,
// rbacVersion, rbacPrevVersion or rbacOldVersion, with fields, CUE, added
// to it, and holosAuthenticator at rbacAuthenticator where authenticator is
// true, and at rbacOldAuthenticator where it is false.
func rbacPins(t *testing.T, release string, authenticator bool, fields ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "pins", rbacCluster+".cue"))
	if err != nil {
		t.Fatal(err)
	}
	pins := string(data)
	block := func(pin string) string {
		b := regexp.MustCompile(`(?s)\n\t` + pin + `: \{\n.*?\n\t\}\n`).FindString(pins)
		if b == "" {
			t.Fatalf("pins/%s.cue has no %s block", rbacCluster, pin)
		}
		return b
	}
	cur := block("secretsManager")
	smDigest, ok := map[string]string{
		rbacVersion:     rbacDigest,
		rbacPrevVersion: rbacPrevDigest,
		rbacOldVersion:  rbacOldDigest,
	}[release]
	if !ok {
		t.Fatalf("no digest of secrets-manager %s", release)
	}
	next := fmt.Sprintf("\n\tsecretsManager: {\n\t\tversion: %q\n\t\tdigest: %q\n\t}\n", release, smDigest)
	if len(fields) > 0 {
		next = strings.TrimSuffix(next, "\t}\n") + "\t\t" + strings.Join(fields, "\n\t\t") + "\n\t}\n"
	}
	pins = strings.Replace(pins, cur, next, 1)
	version, digest := rbacOldAuthenticator, rbacOldAuthenticatorDigest
	if authenticator {
		version, digest = rbacAuthenticator, rbacAuthenticatorDigest
	}
	cur = block("holosAuthenticator")
	next = regexp.MustCompile(`\n\t\tversion: +"[^"]*"`).ReplaceAllString(cur, fmt.Sprintf("\n\t\tversion: %q", version))
	next = regexp.MustCompile(`\n\t\tdigest: +"[^"]*"`).ReplaceAllString(next, fmt.Sprintf("\n\t\tdigest: %q", digest))
	return strings.Replace(pins, cur, next, 1)
}

// TestSecretsManagerRBACRender renders, in a copy of the module,
// rbacCluster with the Secrets Manager at rbacVersion in each authorization
// mode, and in the kubernetes mode with shadow's console rights, the step of
// a move between the two, and at rbacPrevVersion in the annotations and
// shadow modes, and checks each render as TestSecretsManagerRBAC and
// TestSecretsManagerGitGrants check the committed ones, whatever releases
// those pin: the gated objects, the param and its marker,
// the controller, the org creators as the authenticator names them, unprefixed
// before holos-authenticator 0.25.0 and oidc: from it, the console's rights,
// and git's grants as RoleBindings in the kubernetes mode alone.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestSecretsManagerRBACRender(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	argocd, err := filepath.Abs(filepath.Join("..", "deploy", "clusters", rbacCluster, "components", "argocd"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, version, mode, consoleRights string
		authenticator                      bool
	}{
		{name: "annotations", mode: "annotations"},
		{name: "shadow", mode: "shadow", authenticator: true},
		{name: "kubernetes", mode: "kubernetes", authenticator: true},
		{name: "kubernetes with shadow's rights", mode: "kubernetes", consoleRights: "shadow", authenticator: true},
		{name: "annotations at " + rbacPrevVersion, version: rbacPrevVersion, mode: "annotations"},
		{name: "shadow at " + rbacPrevVersion, version: rbacPrevVersion, mode: "shadow", authenticator: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var fields []string
			if tc.mode != "annotations" {
				fields = append(fields, fmt.Sprintf("authorizationMode: %q", tc.mode))
			}
			if tc.consoleRights != "" {
				fields = append(fields, fmt.Sprintf("consoleRights: %q", tc.consoleRights))
			}
			dir := module(t, map[string]string{filepath.Join("pins", rbacCluster+".cue"): rbacPins(t, cmp.Or(tc.version, rbacVersion), tc.authenticator, fields...)})
			for _, args := range [][]string{
				{"cue", "vet", "-c", "."},
				{"holos", "render", "component", "./components/secrets-manager",
					"-t", "clusterName=" + rbacCluster, "-t", "holos_component_name=secrets-manager", "--write-to", "rendered"},
				{"holos", "render", "component", "./components/management-namespaces",
					"-t", "clusterName=" + rbacCluster, "-t", "holos_component_name=management-namespaces", "--write-to", "rendered"},
				{"holos", "render", "component", "./components/holos-authenticator",
					"-t", "clusterName=" + rbacCluster, "-t", "holos_component_name=seabank-authenticator", "--write-to", "rendered"},
			} {
				if got, err := run(dir, args...); err != nil {
					t.Fatalf("%s: %v:\n%s", strings.Join(args[:min(len(args), 4)], " "), err, got)
				}
			}
			base := filepath.Join(dir, "rendered", "clusters", rbacCluster, "components")
			if err := os.Symlink(argocd, filepath.Join(base, "argocd")); err != nil {
				t.Fatal(err)
			}
			names := renderOIDCNames(t, filepath.Join(base, "seabank-authenticator"))
			if names.prefixed != tc.authenticator {
				t.Fatalf("the authenticator's names are prefixed %v, want %v", names.prefixed, tc.authenticator)
			}

			docs := readDocs(t, filepath.Join(base, "secrets-manager"))
			param := find(docs, "ConfigMap", "secrets-manager-policy")
			if got := field(param, "metadata", "annotations", "holos.run/authorization-mode"); got != tc.mode {
				t.Fatalf("the marker is %v, want %s", got, tc.mode)
			}
			c := field(find(docs, "Deployment", "secrets-manager"), "spec", "template", "spec", "containers").([]any)[0]
			backend := slices.ContainsFunc(strs(field(c, "args")), func(a string) bool {
				return strings.HasPrefix(a, "--kubernetes-backend-url=")
			})
			if backend != tc.authenticator {
				t.Errorf("the console calls the authenticator's Backend %v, want %v", backend, tc.authenticator)
			}
			checkSecretsManagerRBAC(t, base, names, tc.consoleRights)
			checkSecretsManagerGitGrants(t, base)
		})
	}
}

// TestSecretsManagerModePins checks that cue vet refuses, on rbacCluster, an
// authorization mode its releases do not have, and console rights other than
// the mode's but shadow's in the kubernetes mode, and passes the two it
// allows in the kubernetes mode.
//
// It runs only with RENDERTEST_TOOLS=1, as TestClaimSandboxClass does.
func TestSecretsManagerModePins(t *testing.T) {
	if os.Getenv(toolsVar) != "1" {
		t.Skipf("set %s=1 to run it, with cue and holos on PATH", toolsVar)
	}
	requireTools(t)
	t.Parallel()
	for _, tc := range []struct {
		name                   string
		release, authenticator bool
		fields                 []string
		message                string
	}{
		{"a mode before 0.22.0", false, true, []string{`authorizationMode: "shadow"`},
			"secretsManager.authorizationMode is shadow, but secrets-manager"},
		{"shadow before holos-authenticator 0.25.0", true, false, []string{`authorizationMode: "shadow"`},
			"secretsManager.authorizationMode is shadow, but holos-authenticator"},
		{"kubernetes' rights in shadow", true, true, []string{`authorizationMode: "shadow"`, `consoleRights: "kubernetes"`},
			"secretsManager.consoleRights is kubernetes, but the mode is shadow"},
		{"shadow's rights in annotations", true, false, []string{`consoleRights: "shadow"`},
			"secretsManager.consoleRights is shadow, but the mode is annotations"},
		{"annotations' rights in kubernetes", true, true, []string{`authorizationMode: "kubernetes"`, `consoleRights: "annotations"`},
			"secretsManager.consoleRights is annotations, but the mode is kubernetes"},
		{"shadow's rights in kubernetes", true, true, []string{`authorizationMode: "kubernetes"`, `consoleRights: "shadow"`}, ""},
		{"kubernetes' rights in kubernetes", true, true, []string{`authorizationMode: "kubernetes"`, `consoleRights: "kubernetes"`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := rbacOldVersion
			if tc.release {
				release = rbacVersion
			}
			dir := module(t, map[string]string{filepath.Join("pins", rbacCluster+".cue"): rbacPins(t, release, tc.authenticator, tc.fields...)})
			got, err := run(dir, "cue", "vet", "-c", ".")
			switch {
			case tc.message == "" && err != nil:
				t.Errorf("cue vet failed, want it to pass:\n%s", got)
			case tc.message != "" && err == nil:
				t.Errorf("cue vet passed, want it to fail with %q", tc.message)
			case tc.message != "" && !strings.Contains(got, tc.message):
				t.Errorf("cue vet failed without %q:\n%s", tc.message, got)
			}
		})
	}
}
