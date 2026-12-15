package rendertest

import (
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
//     console's --org-creator-roles names, and never to a system: group;
//   - the console reads the param, and in the kubernetes mode its
//     ServiceAccount holds nothing on Secrets.
func TestSecretsManagerRBAC(t *testing.T) {
	clusters, err := filepath.Glob(filepath.Join("..", "deploy", "clusters", "*"))
	if err != nil {
		t.Fatal(err)
	}
	version := regexp.MustCompile(`:v([0-9]+)\.([0-9]+)\.[0-9]+@`)
	for _, cdir := range clusters {
		cluster := filepath.Base(cdir)
		t.Run(cluster, func(t *testing.T) {
			docs := readDocs(t, filepath.Join(cdir, "components", "secrets-manager"))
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

			// The org creators, as --org-creator-roles names them.
			var groups []string
			for _, g := range strings.Split(args["--org-creator-roles"], ",") {
				if g != "" {
					groups = append(groups, g)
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
					got = append(got, strings.TrimPrefix(name, "oidc:"))
				}
				if !slices.Equal(got, groups) {
					t.Errorf("ClusterRoleBinding %s binds %v, want --org-creator-roles, %v", role, got, groups)
				}
			}

			// The console's rights follow the mode.
			secrets := find(docs, "ClusterRole", "secrets-manager-secrets")
			rules := field(find(docs, "ClusterRole", consoleSA), "rules")
			if mode == "kubernetes" {
				want := []any{map[string]any{"apiGroups": []any{""}, "resources": []any{"namespaces"}, "verbs": []any{"list"}}}
				if secrets != nil || !reflect.DeepEqual(rules, want) {
					t.Errorf("in the kubernetes mode the console holds %v, and secrets-manager-secrets is rendered %v, want list namespaces alone", rules, secrets != nil)
				}
			} else if secrets == nil {
				t.Errorf("in the %s mode secrets-manager-secrets is not rendered", mode)
			}
		})
	}
}
