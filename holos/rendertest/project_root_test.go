package rendertest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/cel-go/cel"
)

// The ProjectRoot kind (ProjectRoot, components/project-root.cue), the names
// its policies give, and the accounts they name (DelegatedWrites).
const (
	projectRootGroup  = "console.holos.run"
	projectRootKind   = "ProjectRoot"
	projectRootPlural = "projectroots"
	projectRootLabel  = "console.holos.run/project-root"
	releasedLabel     = "console.holos.run/released"
	claimersGroup     = "oidc:/projects/claimers"
	brokerUser        = "system:serviceaccount:holos-broker:holos-broker"
	// kubectlIdentityLabel aggregates each root's kubectl identity role
	// into project-root-kubectl-identity, bound to the kubectl
	// impersonator.
	kubectlIdentityLabel = "console.holos.run/aggregate-to-kubectl-identity"
)

// checkRaisedQuota evaluates the figures of a root's ResourceQuota on marina, as
// KRO does, for the limits that a root holds: the rooms for one restore and
// for a waypoint are on top, a figure that no owner raised is the default, as of a ProjectClaim that
// asks for none, and no limit is above the maximum or below the default.
func checkRaisedQuota(t *testing.T, hard map[string]any) {
	t.Helper()
	env, err := cel.NewEnv(cel.Variable("schema", cel.DynType), cel.OptionalTypes())
	if err != nil {
		t.Fatal(err)
	}
	defaults := map[string]string{
		"requests.cpu": "2700m", "requests.memory": "6400Mi", "limits.memory": "12Gi", "pods": "24", "requests.storage": "80Gi",
		"count/clusters.postgresql.cnpg.io": "4", "count/bucketclaims.objectstorage.k8s.io": "5", "count/workloads.capabilities.holos.run": "10", "count/agents.api.kagent.dev": "10",
		"count/servicemonitors.monitoring.coreos.com": "5", "count/podmonitors.monitoring.coreos.com": "5", "count/prometheusrules.monitoring.coreos.com": "5", "count/cronjobs.batch": "5",
		"count/persesdashboards.perses.dev": "20", "count/alertmanagerconfigs.monitoring.coreos.com": "2",
	}
	if len(hard) != len(defaults) {
		t.Errorf("the ResourceQuota has %d figures, want %d", len(hard), len(defaults))
	}
	for name, tc := range map[string]struct {
		limits any
		want   map[string]string
	}{
		"no limits": {nil, nil},
		"a raise of each": {
			map[string]any{"requests.cpu": 3250, "requests.memory": 12288, "limits.memory": 12800, "pods": 40, "requests.storage": 102400, "count/clusters.postgresql.cnpg.io": 5, "count/bucketclaims.objectstorage.k8s.io": 6, "count/workloads.capabilities.holos.run": 20, "count/agents.api.kagent.dev": 20, "count/servicemonitors.monitoring.coreos.com": 8, "count/podmonitors.monitoring.coreos.com": 8, "count/prometheusrules.monitoring.coreos.com": 8, "count/cronjobs.batch": 9, "count/persesdashboards.perses.dev": 30, "count/alertmanagerconfigs.monitoring.coreos.com": 4},
			map[string]string{"requests.cpu": "3950m", "requests.memory": "14592Mi", "limits.memory": "16896Mi", "pods": "44", "requests.storage": "120Gi", "count/clusters.postgresql.cnpg.io": "6", "count/bucketclaims.objectstorage.k8s.io": "6", "count/workloads.capabilities.holos.run": "20", "count/agents.api.kagent.dev": "20", "count/servicemonitors.monitoring.coreos.com": "8", "count/podmonitors.monitoring.coreos.com": "8", "count/prometheusrules.monitoring.coreos.com": "8", "count/cronjobs.batch": "9", "count/persesdashboards.perses.dev": "30", "count/alertmanagerconfigs.monitoring.coreos.com": "4"},
		},
		"above the maximum":    {map[string]any{"requests.cpu": 64000, "limits.memory": 1 << 30, "pods": 5000}, map[string]string{"requests.cpu": "4700m", "limits.memory": "28Gi", "pods": "54"}},
		"below the default":    {map[string]any{"requests.cpu": 1, "pods": 1}, nil},
		"a figure of no quota": {map[string]any{"services": 5}, nil},
	} {
		spec := map[string]any{"owners": []any{"ann@example.com"}}
		if tc.limits != nil {
			spec["limits"] = tc.limits
		}
		for k, v := range defaults {
			if w, ok := tc.want[k]; ok {
				v = w
			}
			expr, ok := strings.CutPrefix(fmt.Sprint(hard[k]), "${")
			expr, end := strings.CutSuffix(expr, "}")
			if !ok || !end {
				t.Fatalf("the ResourceQuota's %s is %v, want one expression", k, hard[k])
			}
			ast, iss := env.Compile(expr)
			if iss.Err() != nil {
				t.Fatalf("%s: %v", k, iss.Err())
			}
			prg, err := env.Program(ast)
			if err != nil {
				t.Fatal(err)
			}
			out, _, err := prg.Eval(map[string]any{"schema": map[string]any{"spec": spec}})
			if err != nil {
				t.Fatalf("%s: %v", k, err)
			}
			if out.Value() != v {
				t.Errorf("%s: the ResourceQuota's %s is %v, want %s", name, k, out.Value(), v)
			}
		}
	}
}

// TestProjectRootRender checks what the committed render gives the
// ProjectRoot kind on marina, which names console-project-root: a
// cluster-scoped definition of its own with no Claim child and no readyWhen,
// whose children are the ones kro-child-guard admits; KRO's role on the kind
// and its status; the kind's CRD among the ones kro-crd-guard admits; KRO's
// children's role holding GroupMemberships; and the three policies with
// their bindings, the ConfigMap guard's selecting the namespaces of a root.
// shipyard and the example cluster, which do not name it, render none of it.
func TestProjectRootRender(t *testing.T) {
	objs := decodeAll(t, "../deploy/clusters/marina/components/console-project-root")

	rgd := findKind(t, objs, "ResourceGraphDefinition", "project-root")
	schema := field(rgd, "spec", "schema").(map[string]any)
	for k, want := range map[string]string{"group": projectRootGroup, "kind": projectRootKind, "plural": projectRootPlural, "scope": "Cluster"} {
		if schema[k] != want {
			t.Errorf("the definition's schema.%s is %v, want %s", k, schema[k], want)
		}
	}
	for _, f := range []string{"owners", "editors", "viewers", "ownersRevision", "displayName", "description", "enabledCapabilities", "approvedHosts", "approvedPaths", "approvedAccess", "limits", "stops", "stopsRevision", "modelShares", "releasedAt", "releasedBy", "deleteAt"} {
		if field(schema, "spec", f) == nil {
			t.Errorf("the definition's spec has no %s", f)
		}
	}
	// The limits of holos-run/api's delegation package.
	for f, max := range map[string]string{"displayName": "maxLength=63 ", "description": "maxLength=500 ", "enabledCapabilities": "maxItems=200 ", "approvedHosts": "maxItems=100 ", "approvedPaths": "maxItems=100 ", "approvedAccess": "maxItems=100 ", "stops": "maxItems=102 ", "modelShares": "maxItems=50 "} {
		if got := fmt.Sprint(field(schema, "spec", f)); !strings.Contains(got, max) {
			t.Errorf("the definition's %s is %q, want %s", f, got, max)
		}
	}
	want := map[string]string{
		"projectNamespace":       "Namespace",
		"ownerGroup":             "Group",
		"ownerMembership":        "GroupMembership",
		"editorGroup":            "Group",
		"editorMembership":       "GroupMembership",
		"viewerGroup":            "Group",
		"viewerMembership":       "GroupMembership",
		"referenceGrant":         "ReferenceGrant",
		"ownerBinding":           "RoleBinding",
		"ownerAPIBinding":        "RoleBinding",
		"editorAPIBinding":       "RoleBinding",
		"viewerAPIBinding":       "RoleBinding",
		"editorBinding":          "RoleBinding",
		"viewerBinding":          "RoleBinding",
		"ownerTelemetryBinding":  "RoleBinding",
		"editorTelemetryBinding": "RoleBinding",
		"viewerTelemetryBinding": "RoleBinding",
		"projectConfigMap":       "ConfigMap",
		"writesIdentity":         "ClusterRole",
		"writesBinding":          "RoleBinding",
		"writesGroupGrant":       "GroupGrant",
		"resourceQuota":          "ResourceQuota",
		"limitRange":             "LimitRange",
		"databaseCallers":        "AuthorizationPolicy",
		"otherProjects":          "AuthorizationPolicy",
		"kubectlGroupGrant":      "GroupGrant",
		"kubectlIdentity":        "ClusterRole",
		// marina names holos-broker: each root binds the broker's seeding
		// role in its namespace.
		"seedBinding": "RoleBinding",
		// The project in Argo CD (ProjectRoot.git).
		"appProject": "AppProject",
		// marina has static sites: each root makes what a site's actor
		// needs (ProjectRoot.sites).
		"atespace":         "Atespace",
		"sitesCertificate": "Certificate",
		"sitesListener":    "ListenerSet",
		"sitesRoute":       "HTTPRoute",
	}
	resources := field(rgd, "spec", "resources").([]any)
	if len(resources) != len(want) {
		t.Errorf("the definition has %d children, want %d", len(resources), len(want))
	}
	for _, r := range resources {
		m := r.(map[string]any)
		id := fmt.Sprint(m["id"])
		kind := fmt.Sprint(field(m, "template", "kind"))
		if want[id] != kind {
			t.Errorf("the definition's child %s is a %s, want %q", id, kind, want[id])
		}
		if _, ok := m["readyWhen"]; ok {
			t.Errorf("the definition's child %s has a readyWhen: no child gates the root's readiness", id)
		}
		if kind == "Claim" {
			t.Errorf("the definition has a Claim child; a ProjectRoot is a composition of its own")
		}
		switch id {
		case "projectNamespace":
			// In the mesh and labelled with the project, as a
			// ProjectClaim's namespace.
			for k, v := range map[string]string{projectRootLabel: "${schema.metadata.name}", "holos.run/project": "${schema.metadata.name}", "istio.io/dataplane-mode": "ambient", releasedLabel: "${schema.spec.?releasedAt.orValue('') == '' ? 'false' : 'true'}"} {
				if got := field(m, "template", "metadata", "labels", k); got != v {
					t.Errorf("the Namespace's %s label is %v, want %s", k, got, v)
				}
			}
			// The project's name and description, for whoever reads the
			// cluster, and empty where the root holds none.
			for k, v := range map[string]string{"holos.run/display-name": "${schema.spec.?displayName.orValue('')}", "holos.run/description": "${schema.spec.?description.orValue('')}", "holos.run/enabled-capabilities": "${schema.spec.?enabledCapabilities.orValue([]).join(',')}", "holos.run/approved-hosts": "${schema.spec.?approvedHosts.orValue([]).join(',')}", "holos.run/approved-paths": "${schema.spec.?approvedPaths.orValue([]).join(',')}", "holos.run/approved-access": "${schema.spec.?approvedAccess.orValue([]).join(',')}", "holos.run/stops": "${size(schema.spec.?stops.orValue([])) == 0 ? '' : '[' + schema.spec.?stops.orValue([]).join(',') + ']'}", "holos.run/model-shares": "${schema.spec.?modelShares.orValue([]).join(',')}"} {
				if got := field(m, "template", "metadata", "annotations", k); got != v {
					t.Errorf("the Namespace's %s annotation is %v, want %s", k, got, v)
				}
			}
			// Deleted before the atespace, which holos-api needs to take a
			// deleted site's actor away.
			if got := field(m, "template", "metadata", "annotations", "console.holos.run/after-atespace"); got != "${atespace.metadata.name}" {
				t.Errorf("the Namespace does not come after the atespace: %v", got)
			}
		case "resourceQuota":
			hard, _ := field(m, "template", "spec", "hard").(map[string]any)
			checkRaisedQuota(t, hard)
			if _, err := restoreRoom(fmt.Sprint(field(m, "template", "metadata", "annotations", "holos.run/restore-room"))); err != nil {
				t.Errorf("the ResourceQuota's room for a restore: %v", err)
			}
			if got := field(m, "template", "metadata", "annotations", "console.holos.run/after-limitRange"); got != "${limitRange.metadata.name}" {
				t.Errorf("the ResourceQuota does not come after the LimitRange: %v", got)
			}
		case "databaseCallers":
			want := []string{"${projectNamespace.metadata.name} on any port", egressIdentity + " on 5432", operatorIdentity + " on 8000"}
			if tpl, _ := m["template"].(map[string]any); !slices.Equal(allowed(tpl), want) || field(tpl, "metadata", "name") != databaseCallers {
				t.Errorf("the databases' AuthorizationPolicy %v lets in %q, want %s to let in %q", field(tpl, "metadata", "name"), allowed(tpl), databaseCallers, want)
			}
		case "otherProjects":
			tpl, _ := m["template"].(map[string]any)
			others := scrapes
			// As in TestProjectsAreClosed.
			if openToAlerts(t, "../deploy/clusters/marina") {
				others += alerts
			}
			if got, want := closes(tpl), "${projectNamespace.metadata.name}"+others; got != want || field(tpl, "metadata", "name") != otherProjects {
				t.Errorf("the AuthorizationPolicy %v closes the namespace to all but %q, want %s to close it to all but %q", field(tpl, "metadata", "name"), got, otherProjects, want)
			}
			// It is left out only for a project that the cluster still watches.
			if got := strs(m["includeWhen"]); len(got) > 1 || len(got) == 1 && !strings.HasPrefix(got[0], "${!(schema.metadata.name in [") {
				t.Errorf("the AuthorizationPolicy %s is included when %q, want always but for the watched projects", otherProjects, got)
			}
		case "kubectlGroupGrant":
			if got := field(m, "template", "metadata", "annotations", "console.holos.run/after-kubectlIdentity"); got != "${kubectlIdentity.metadata.name}" {
				t.Errorf("the kubectl GroupGrant does not come after the kubectl identity role: %v", got)
			}
			if field(m, "template", "metadata", "name") != "project-${schema.metadata.name}" || field(m, "template", "spec", "backendRef", "name") != "kubernetes" || fmt.Sprint(field(m, "template", "spec", "groups")) != "[oidc:/projects/${schema.metadata.name}/roles/editor oidc:/projects/${schema.metadata.name}/roles/owner oidc:/projects/${schema.metadata.name}/roles/viewer]" {
				t.Errorf("the kubectl GroupGrant is %v with spec %v, want project-<name> of the owner, editor and viewer groups for kubernetes", field(m, "template", "metadata", "name"), field(m, "template", "spec"))
			}
		case "ownerAPIBinding":
			// The owners' role in the Holos API, as a ProjectClaim's, and
			// none once the root is released.
			if got := fmt.Sprint(m["includeWhen"]); !strings.Contains(got, "releasedAt") {
				t.Errorf("the owners' Holos API binding is included when %s, want while the root is not released", got)
			}
			if field(m, "template", "metadata", "name") != "${schema.metadata.name}-owners-holos-api" || field(m, "template", "roleRef", "name") != "holos-api-admin" ||
				!strings.Contains(fmt.Sprint(field(m, "template", "subjects")), "name:oidc:/projects/${schema.metadata.name}/roles/owner]") {
				t.Errorf("the owners' Holos API binding is %v, want <name>-owners-holos-api of holos-api-admin to the owner group", m["template"])
			}
		case "appProject":
			if got := fmt.Sprint(m["includeWhen"]); !strings.Contains(got, "releasedAt") {
				t.Errorf("the AppProject is included when %s, want while the root is not released", got)
			}
			// The kinds marked for git, and no other: what an app is made of, and
			// no kind that gives access, such as a RoleBinding or a Secret.
			kinds := map[string]bool{}
			for _, k := range field(m, "template", "spec", "namespaceResourceWhitelist").([]any) {
				kinds[fmt.Sprint(field(k.(map[string]any), "group"), "/", field(k.(map[string]any), "kind"))] = true
			}
			for _, k := range []string{"apps/Deployment", "/Service", "/ConfigMap", "/ServiceAccount", "batch/CronJob", "console.holos.run/HolosAgent", "capabilities.holos.run/Workload", "capabilities.holos.run/Database", "capabilities.holos.run/Cache", "capabilities.holos.run/Bucket", "capabilities.holos.run/SearchIndex", "capabilities.holos.run/ModelAccess", "capabilities.holos.run/TemporalNamespace", "monitoring.coreos.com/ServiceMonitor", "monitoring.coreos.com/PodMonitor", "monitoring.coreos.com/PrometheusRule", "monitoring.coreos.com/AlertmanagerConfig", "perses.dev/PersesDashboard", "postgresql.cnpg.io/Cluster", "postgresql.cnpg.io/DatabaseRole", "temporal.io/WorkerDeployment", "api.kagent.dev/Agent", "api.kagent.dev/AgentTemplate", "api.kagent.dev/Harness", "api.kagent.dev/RemoteMCPServer", "api.kagent.dev/ModelConfig", "toolhive.stacklok.dev/MCPServer", "toolhive.stacklok.dev/MCPAuthzConfig", "security.istio.io/AuthorizationPolicy"} {
				if !kinds[k] {
					t.Errorf("marina's AppProject does not allow %s", k)
				}
				delete(kinds, k)
			}
			if len(kinds) > 0 {
				t.Errorf("marina's AppProject allows %v too: say in GitKinds why its writer gets nothing that an owner does not have, and add it here", kinds)
			}
		case "kubectlIdentity":
			if field(m, "template", "metadata", "labels", kubectlIdentityLabel) != "true" {
				t.Errorf("the kubectl identity role does not carry %s", kubectlIdentityLabel)
			}
			for _, list := range []string{"owners", "editors", "viewers"} {
				if got := fmt.Sprint(field(m, "template", "rules")); !strings.Contains(got, "schema.spec."+list) && !strings.Contains(got, "schema.spec.?"+list) {
					t.Errorf("the kubectl identity role does not name the %s: %s", list, got)
				}
			}
		case "projectConfigMap":
			if field(m, "template", "metadata", "name") != "project" {
				t.Errorf("the ConfigMap is %v, want project", field(m, "template", "metadata", "name"))
			}
			for _, k := range []string{"owners", "editors", "viewers"} {
				if field(m, "template", "data", k) == nil {
					t.Errorf("the ConfigMap project has no key %s: %v", k, field(m, "template", "data"))
				}
			}
		case "writesGroupGrant":
			// An editor writes through kubectl alone, never through the
			// delegated writes, which act for an owner.
			if got := fmt.Sprint(field(m, "template", "spec", "groups")); got != "[oidc:/projects/${schema.metadata.name}/roles/owner]" {
				t.Errorf("the delegated writes' GroupGrant is of %s, want the owner group alone", got)
			}
		case "viewerBinding":
			if field(m, "template", "metadata", "name") != "${schema.metadata.name}-viewers" || field(m, "template", "roleRef", "name") != projectViewerRole ||
				!strings.Contains(fmt.Sprint(field(m, "template", "subjects")), "name:oidc:/projects/${schema.metadata.name}/roles/viewer]") {
				t.Errorf("the viewers' RoleBinding is %v, want <name>-viewers of %s to the viewer group", m["template"], projectViewerRole)
			}
			if got := fmt.Sprint(m["includeWhen"]); !strings.Contains(got, "releasedAt") {
				t.Errorf("the viewers' RoleBinding is included when %s, want while the root is not released", got)
			}
		case "editorBinding":
			if got := fmt.Sprint(field(m, "template", "roleRef", "name")); got != "edit" {
				t.Errorf("the editors' RoleBinding is of %s, want edit", got)
			}
			if got := fmt.Sprint(m["includeWhen"]); !strings.Contains(got, "releasedAt") {
				t.Errorf("the editors' RoleBinding is included when %s, want while the root is not released", got)
			}
		}
		switch id {
		case "ownerGroup", "ownerMembership", "editorGroup", "editorMembership", "viewerGroup", "viewerMembership":
			// Made after the grant that lets them name the Instance, and
			// removed before it, as the Claim's.
			if got := field(m, "template", "metadata", "annotations", "console.holos.run/after-referenceGrant"); got != "${referenceGrant.metadata.name}" {
				t.Errorf("the %s does not refer to the referenceGrant for its order: %v", id, got)
			}
		}
		switch id {
		case "ownerMembership":
			if got := field(m, "template", "spec", "members"); got != "${schema.spec.owners.map(e, {'email': e})}" {
				t.Errorf("the GroupMembership's members are %v, want each owner by email", got)
			}
		case "editorMembership", "viewerMembership":
			list := strings.TrimSuffix(id, "Membership") + "s"
			if got := field(m, "template", "spec", "members"); got != "${schema.spec.?"+list+".orValue([]).map(e, {'email': e})}" {
				t.Errorf("the %s's members are %v, want each of the %s by email", id, got, list)
			}
		}
	}

	// The one policy of every root's wildcard allows the wildcard of one
	// project's sites and nothing else.
	allowed := field(findKind(t, objs, "CertificateRequestPolicy", "sites-console-projects"), "spec", "allowed").(map[string]any)
	rule := fmt.Sprint(field(allowed, "dnsNames", "validations").([]any)[0].(map[string]any)["rule"])
	pattern := strings.TrimSuffix(strings.TrimPrefix(rule, "self.matches('"), "')")
	re, err := regexp.Compile(pattern)
	if err != nil || pattern == rule {
		t.Fatalf("the rule of sites-console-projects is %q, want self.matches of a pattern: %v", rule, err)
	}
	zone := strings.TrimPrefix(fmt.Sprint(field(allowed, "dnsNames", "values").([]any)[0]), "*.*.")
	for name, want := range map[string]bool{
		"*.acme." + zone: true, "*.a-b2." + zone: true,
		"*." + zone: false, "acme." + zone: false, "x.acme." + zone: false, "*.x.acme." + zone: false,
		"*.*." + zone: false, "*.acme.x" + zone: false, "*.acme." + strings.Replace(zone, ".", "x", 1): false,
	} {
		if re.MatchString(name) != want {
			t.Errorf("sites-console-projects allows %s: %v, want %v", name, !want, want)
		}
	}
	if allowed["isCA"] != false {
		t.Errorf("sites-console-projects allows a CA")
	}
	if got := fmt.Sprint(field(findKind(t, objs, "ClusterRoleBinding", "approver-policy:sites-console-projects"), "subjects")); !strings.Contains(got, "cert-manager") {
		t.Errorf("the use of sites-console-projects is bound to %s, want cert-manager", got)
	}

	for _, p := range []string{"project-root-writers", "project-root-names", "project-root-configmap-guard", "project-root-released"} {
		findKind(t, objs, "ValidatingAdmissionPolicy", p)
		b := findKind(t, objs, "ValidatingAdmissionPolicyBinding", p)
		if got := fmt.Sprint(field(b, "spec", "validationActions")); got != "[Deny]" {
			t.Errorf("%s's binding acts %s, want [Deny]", p, got)
		}
	}
	sel := field(findKind(t, objs, "ValidatingAdmissionPolicyBinding", "project-root-configmap-guard"), "spec", "matchResources", "namespaceSelector", "matchExpressions")
	if !strings.Contains(fmt.Sprint(sel), projectRootLabel) {
		t.Errorf("project-root-configmap-guard's binding selects %v, want the namespaces labelled %s", sel, projectRootLabel)
	}

	agg := findKind(t, objs, "ClusterRole", "project-root-kubectl-identity")
	if !strings.Contains(fmt.Sprint(field(agg, "aggregationRule")), kubectlIdentityLabel) {
		t.Errorf("project-root-kubectl-identity aggregates %v, want the roles labelled %s", field(agg, "aggregationRule"), kubectlIdentityLabel)
	}
	if got := fmt.Sprint(field(findKind(t, objs, "ClusterRoleBinding", "project-root-kubectl-identity"), "subjects")); !strings.Contains(got, "seabank-authenticator-impersonator") {
		t.Errorf("project-root-kubectl-identity is bound to %s, want the kubectl impersonator", got)
	}

	kroObjs := decodeAll(t, "../deploy/clusters/marina/components/kro")
	role := findKind(t, kroObjs, "ClusterRole", "kro:project-root")
	if got := resourceRules(t, role["rules"]); !got[projectRootGroup+"/"+projectRootPlural] || !got[projectRootGroup+"/"+projectRootPlural+"/status"] || len(got) != 2 {
		t.Errorf("kro:project-root grants %v, want projectroots and projectroots/status alone", got)
	}
	crdGuard := findKind(t, kroObjs, "ValidatingAdmissionPolicy", "kro-crd-guard")
	if !strings.Contains(fmt.Sprint(field(crdGuard, "spec", "validations")), `"`+projectRootPlural+"."+projectRootGroup+`"`) {
		t.Errorf("kro-crd-guard does not admit the CRD %s.%s", projectRootPlural, projectRootGroup)
	}
	if !resourceRules(t, findKind(t, kroObjs, "ClusterRole", "kro:children")["rules"])["keycloak.holos.run/groupmemberships"] {
		t.Errorf("kro:children does not grant groupmemberships")
	}

	// shipyard names console-project-root and has no static sites: a root
	// there makes none of it, KRO holds none of its kinds, and the root needs
	// no Substrate.
	shipyard := "../deploy/clusters/shipyard/components/"
	for _, r := range field(findKind(t, decodeAll(t, shipyard+"console-project-root"), "ResourceGraphDefinition", "project-root"), "spec", "resources").([]any) {
		switch k := fmt.Sprint(field(r.(map[string]any), "template", "kind")); k {
		case "Atespace", "Certificate", "ListenerSet", "HTTPRoute":
			t.Errorf("shipyard has no static sites, but a root there makes the %s %v", k, r.(map[string]any)["id"])
		}
	}
	// shipyard names no project repository: no owner may write an Application,
	// and Argo CD reads none outside its own namespace. A root's AppProject
	// names no source on any cluster: capabilities-repositories writes the
	// addresses, where a cluster runs it. A WorkerResourceTemplate is a contract kind
	// not marked for git, since its webhook goes by its writer's rights.
	for _, r := range field(findKind(t, decodeAll(t, shipyard+"console-project-root"), "ResourceGraphDefinition", "project-root"), "spec", "resources").([]any) {
		if r := r.(map[string]any); r["id"] == "appProject" {
			spec := field(r, "template", "spec").(map[string]any)
			if got, ok := spec["sourceRepos"]; ok {
				t.Errorf("shipyard's AppProject has the repositories %v, which would undo what a project connected", got)
			}
			if got := fmt.Sprint(spec["namespaceResourceWhitelist"]); !strings.Contains(got, "kind:WorkerDeployment]") || strings.Contains(got, "WorkerResourceTemplate") {
				t.Errorf("shipyard's AppProject allows %s, want WorkerDeployment and no WorkerResourceTemplate", got)
			}
		}
	}
	for cluster, want := range map[string]bool{"marina": true, "shipyard": false} {
		dir := "../deploy/clusters/" + cluster + "/components/"
		_, err := os.Stat(dir + "console-project-root/clusterrole-project-applications-admin.yaml")
		if got := err == nil; got != want {
			t.Errorf("%s renders project-applications-admin: %v, want %v", cluster, got, want)
		}
		params := findKind(t, decodeAll(t, dir+"argocd"), "ConfigMap", "argocd-cmd-params-cm")
		ns, _ := field(params, "data", "application.namespaces").(string)
		if got := ns == "*"; got != want {
			t.Errorf("%s's Argo CD reads the Applications of the namespaces %q, want every one: %v", cluster, ns, want)
		}
	}
	for r := range resourceRules(t, findKind(t, decodeAll(t, shipyard+"kro"), "ClusterRole", "kro:children")["rules"]) {
		if strings.HasPrefix(r, "substrate.holos.run/") || strings.HasPrefix(r, "cert-manager.io/") || strings.HasPrefix(r, "gateway.networking.k8s.io/") {
			t.Errorf("shipyard's kro:children grants %s, which only static sites need", r)
		}
	}

	for _, cluster := range []string{exampleCluster} {
		if _, err := os.Stat(filepath.Join("..", "deploy", "clusters", cluster, "components", "console-project-root")); err == nil {
			t.Errorf("%s renders console-project-root, which it does not name", cluster)
		}
		guard, err := os.ReadFile(filepath.Join("..", "deploy", "clusters", cluster, "components", "kro", "validatingadmissionpolicy-kro-child-guard.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(guard), projectRootKind) {
			t.Errorf("%s's kro-child-guard names %s, which the cluster does not take", cluster, projectRootKind)
		}
	}
}

// TestProjectRootPolicies runs marina's committed KRO policies and the
// console-project-root component's policies in a
// real kube-apiserver, where everyone is cluster-admin, so admission alone
// refuses:
//
//   - project-root-writers: only a person in the claimers group creates a
//     root, as its first owner and with no editor or viewer; only the broker
//     changes its owners, editors and viewers, with a
//     higher ownersRevision, and its name and description, and nothing else of it; KRO changes only its own
//     keys and the status; each is a lower-case email, in one list, once; only the
//     broker and the platform's owners delete one;
//   - project-root-names: a project's name, none of the platform's prefixes
//     and no reserved name;
//   - kro-child-guard: KRO writes exactly the children the definition
//     renders for a root, and no other child of a root's kinds or names; no
//     other instance writes a GroupMembership or labels a Namespace as a
//     root's;
//   - project-root-configmap-guard: only KRO writes the ConfigMap project in
//     a root's namespace, and an owner writes any other ConfigMap there;
//   - project-root-released: in a released root's namespace no person, and no
//     ServiceAccount but the platform's and the namespace's own running
//     workloads, writes anything;
//   - kro-crd-guard: KRO generates the kind's CRD;
//   - kro-argocd-namespace-guard, project-root-applications,
//     project-root-git-writes and trusted-application-sources: from git, Argo
//     CD writes the kinds marked for git alone in a root's namespace, for an
//     Application its owners write there in its own AppProject, and none once
//     the root is released; the owners of a project claimed in git write one
//     too.
//
// It needs etcd and kube-apiserver, as TestAdmissionPolicies does.
func TestProjectRootPolicies(t *testing.T) {
	assets := envtestAssets()
	if assets == "" {
		if os.Getenv(envtestVar) == "1" {
			t.Fatalf("%s=1 and no etcd and kube-apiserver: set KUBEBUILDER_ASSETS (setup-envtest use -p path)", envtestVar)
		}
		t.Skipf("no etcd and kube-apiserver: set KUBEBUILDER_ASSETS, or %s=1 to fail", envtestVar)
	}
	s := startAPIServer(t, assets)

	kroObjs := committed(t, "kro")
	for _, o := range ofKind(append(append(append([]map[string]any{}, kroObjs...), committed(t, "seabank-controller")...), committed(t, "seabank-authenticator")...), "CustomResourceDefinition") {
		s.create(o)
	}
	// The kinds of a root's part of the static sites' zone.
	for _, o := range ofKind(append(append([]map[string]any{}, committed(t, "cert-manager")...), committed(t, "gateway-api")...), "CustomResourceDefinition") {
		switch meta(o)["name"] {
		case "certificates.cert-manager.io", "listenersets.gateway.networking.k8s.io", "httproutes.gateway.networking.k8s.io":
			s.create(o)
		}
	}
	// The kinds of a root's part in Argo CD.
	for _, o := range ofKind(committed(t, "argocd"), "CustomResourceDefinition") {
		switch meta(o)["name"] {
		case "applications.argoproj.io", "appprojects.argoproj.io":
			s.create(o)
		}
	}
	// The kind of its databases' callers.
	s.create(findKind(t, committed(t, "istio-base"), "CustomResourceDefinition", "authorizationpolicies.security.istio.io"))
	s.create(map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRoleBinding",
		"metadata": map[string]any{"name": "everyone-cluster-admin"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "cluster-admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": "system:authenticated"}},
	})
	for _, ns := range []string{"kro", "keycloak", "plain", "seabank-authenticator", "ate-system", "istio-ingress", "holos-api", "argocd"} {
		s.create(map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": ns}})
	}
	var policies []map[string]any
	for _, o := range kroObjs {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			policies = append(policies, o)
		}
	}
	for _, o := range committed(t, "kyverno") {
		if meta(o)["name"] == "trusted-application-sources" {
			policies = append(policies, o)
		}
	}
	for _, o := range committed(t, "console-project-root") {
		switch o["kind"] {
		case "ValidatingAdmissionPolicy", "ValidatingAdmissionPolicyBinding":
			policies = append(policies, o)
		}
	}
	for _, o := range policies {
		s.create(o)
	}

	crd := kindCRD(projectRootKind, projectRootPlural)
	meta(crd)["name"] = projectRootPlural + "." + projectRootGroup
	crd["spec"].(map[string]any)["group"] = projectRootGroup
	waitFor(t, "kro-crd-guard to hold", func() bool {
		other := copyObject(crd)
		meta(other)["name"] = "widgets." + projectRootGroup
		other["spec"].(map[string]any)["names"] = map[string]any{"kind": "Widget", "plural": "widgets", "singular": "widget", "listKind": "WidgetList"}
		code, msg := s.call("POST", objectPath(other, false), other, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-crd-guard'")
	})
	if code, msg := s.call("POST", objectPath(crd, false), crd, &asKRO, false); code != 201 {
		t.Fatalf("KRO creates the CRD %s: %d %s", meta(crd)["name"], code, msg)
	}
	waitFor(t, "the ProjectRoot kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/"+projectRootGroup+"/v1alpha1/"+projectRootPlural, nil, nil, false)
		return code == 200
	})

	ann := identity{user: "oidc:ann@example.com", groups: []string{claimersGroup, "system:authenticated"}}
	annOwner := identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/acme/roles/owner", "system:authenticated"}}
	bob := identity{user: "oidc:bob@example.com", groups: []string{"system:authenticated"}}
	broker := identity{user: brokerUser, groups: []string{"system:serviceaccounts", "system:authenticated"}}
	siteOwner := identity{user: "oidc:jeff@example.com", groups: []string{"oidc:/platform/owners", "system:authenticated"}}
	nsController := identity{user: "system:serviceaccount:kube-system:namespace-controller", groups: []string{"system:serviceaccounts", "system:authenticated"}}

	// do makes one request, dry run unless real, and checks that it is
	// admitted, or refused with a message holding refuse.
	do := func(name, method string, o map[string]any, named bool, id identity, refuse string, real bool) {
		t.Helper()
		var body any
		if method != "DELETE" {
			body = o
		}
		path := objectPath(o, named)
		code, msg := s.call(method, path, body, &id, !real)
		switch {
		case refuse == "" && (code < 200 || code >= 300):
			t.Errorf("%s: refused with %d %s; want admitted", name, code, msg)
		case refuse != "" && code < 300:
			t.Errorf("%s: admitted; want refused", name)
		case refuse != "" && !slices.ContainsFunc(strings.Split(refuse, " | "), func(r string) bool { return strings.Contains(msg, r) }):
			t.Errorf("%s: refused with %d %q; want %q", name, code, msg, refuse)
		}
	}
	root := func(name string, owners ...string) map[string]any {
		list := []any{}
		for _, o := range owners {
			list = append(list, o)
		}
		return map[string]any{
			"apiVersion": projectRootGroup + "/v1alpha1", "kind": projectRootKind,
			"metadata": map[string]any{"name": name},
			"spec":     map[string]any{"owners": list, "ownersRevision": 0},
		}
	}

	waitFor(t, "project-root-writers to hold", func() bool {
		o := root("acme", "bob@example.com")
		code, msg := s.call("POST", objectPath(o, false), o, &bob, true)
		return code == 403 && strings.Contains(msg, "'project-root-writers'")
	})

	// Creating a root.
	do("a person in the claimers group creates a root as its first owner", "POST", root("acme", "ann@example.com", "carl@example.com"), false, ann, "", true)
	do("a claimer creates a root whose first owner is another", "POST", root("other", "bob@example.com"), false, ann, "only as its first owner", false)
	do("a person outside the claimers group creates a root", "POST", root("other", "bob@example.com"), false, bob, "Only a person in the group "+claimersGroup, false)
	do("the broker creates a root", "POST", root("other", "bob@example.com"), false, broker, "Only a person in the group", false)
	do("a root with an owner who is not an email", "POST", root("other", "ann@example.com", "Carl"), false, ann, "is not an email address in lower case", false)
	do("a root with an owner twice", "POST", root("other", "ann@example.com", "carl@example.com", "carl@example.com"), false, ann, "is listed more than once", false)
	revised := root("other", "ann@example.com")
	revised["spec"].(map[string]any)["ownersRevision"] = 9223372036854775807
	do("a root created at a revision above 0", "POST", revised, false, ann, "a root starts at 0", false)
	for _, c := range []struct {
		name string
		set  func(o map[string]any)
	}{
		{"a finalizer", func(o map[string]any) { meta(o)["finalizers"] = []any{"example.com/hold"} }},
		{"an owner reference", func(o map[string]any) {
			meta(o)["ownerReferences"] = []any{map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "name": "x", "uid": "00000000-0000-0000-0000-000000000001"}}
		}},
		{"KRO's label", func(o map[string]any) { setLabel(o, "kro.run/owned", "true") }},
		{"KRO's annotation", func(o map[string]any) { setAnnotation(o, "internal.kro.run/hash", "x") }},
		{"a label of its own", func(o map[string]any) { setLabel(o, "example.com/x", "y") }},
	} {
		o := root("other", "ann@example.com")
		c.set(o)
		do("a root created with "+c.name, "POST", o, false, ann, "a root may not be created with", false)
	}
	applied := root("other", "ann@example.com")
	setAnnotation(applied, "kubectl.kubernetes.io/last-applied-configuration", "{}")
	do("a root created by kubectl apply", "POST", applied, false, ann, "", false)
	createdFor := func(o map[string]any, email string) map[string]any {
		setAnnotation(o, "console.holos.run/created-for", email)
		return o
	}
	do("a root created for its first owner", "POST", createdFor(root("other", "ann@example.com"), "ann@example.com"), false, ann, "", false)
	do("a root created for another than its first owner", "POST", createdFor(root("other", "ann@example.com", "bob@example.com"), "bob@example.com"), false, ann, "names the first owner", false)
	do("the broker creates a root for a person where the cluster has constrained impersonation", "POST", createdFor(root("other", "bob@example.com"), "bob@example.com"), false, broker, "Only a person in the group", false)

	// Its name.
	do("a root of a name with a reserved prefix", "POST", root("kube-acme", "ann@example.com"), false, ann, "the platform keeps the prefixes", false)
	do("a root of a component's name", "POST", root("argocd", "ann@example.com"), false, ann, "is taken by the platform", false)
	do("a root of the broker's namespace", "POST", root("holos-broker", "ann@example.com"), false, ann, "is taken by the platform", false)
	do("a root named claimers", "POST", root("claimers", "ann@example.com"), false, ann, "is taken by the platform", false)
	do("a root of a ProjectClaim's name", "POST", root("hello-two", "ann@example.com"), false, ann, "is taken by the platform", false)
	do("a root of a name with two dashes", "POST", root("a--b", "ann@example.com"), false, ann, "is not a project name", false)
	do("a root of one character", "POST", root("a", "ann@example.com"), false, ann, "characters long", false)

	// Changing it.
	acme := func() map[string]any { return s.get(root("acme")) }
	withOwners := func(rev int, owners ...string) map[string]any {
		o := acme()
		list := []any{}
		for _, e := range owners {
			list = append(list, e)
		}
		o["spec"] = map[string]any{"owners": list, "ownersRevision": rev}
		return o
	}
	do("the broker changes the owners with a higher revision", "PUT", withOwners(1, "ann@example.com", "dee@example.com"), true, broker, "", true)
	do("the broker changes the owners at the same revision", "PUT", withOwners(1, "ann@example.com"), true, broker, "must go up with the change of members", false)
	do("the broker lowers the revision", "PUT", withOwners(0, "ann@example.com", "dee@example.com"), true, broker, "may not go down", false)
	do("the broker adds an owner who is not an email", "PUT", withOwners(2, "ann@example.com", "Dee"), true, broker, "is not an email address", false)
	// Its editors and viewers, by the same record and revision.
	withMembers := func(rev int, owners, editors, viewers []any) map[string]any {
		o := acme()
		spec := map[string]any{"owners": owners, "ownersRevision": rev}
		if editors != nil {
			spec["editors"] = editors
		}
		if viewers != nil {
			spec["viewers"] = viewers
		}
		o["spec"] = spec
		return o
	}
	annDee := []any{"ann@example.com", "dee@example.com"}
	ed, vi := []any{"ed@example.com"}, []any{"vi@example.com"}
	do("the broker adds an editor and a viewer", "PUT", withMembers(2, annDee, ed, vi), true, broker, "", false)
	do("the broker adds an editor at the same revision", "PUT", withMembers(1, annDee, ed, nil), true, broker, "must go up with the change of members", false)
	do("the broker adds a viewer at the same revision", "PUT", withMembers(1, annDee, nil, vi), true, broker, "must go up with the change of members", false)
	do("the broker lists an owner as an editor too", "PUT", withMembers(2, annDee, []any{"dee@example.com"}, nil), true, broker, "listed more than once", false)
	do("the broker lists an editor as a viewer too", "PUT", withMembers(2, annDee, ed, ed), true, broker, "listed more than once", false)
	do("the broker adds an editor who is not an email", "PUT", withMembers(2, annDee, []any{"Ed"}, nil), true, broker, "is not an email address", false)
	// The most the definition lists, 64 owners, 200 editors and 200
	// viewers, passes the policy within the API server's cost limits.
	many := func(n int, prefix string) []any {
		out := []any{}
		for i := range n {
			out = append(out, fmt.Sprintf("%s.%03d.a-long-enough-name@engineering.example.com", prefix, i))
		}
		return out
	}
	do("the broker lists the most people a root holds", "PUT", withMembers(2, append([]any{"ann@example.com"}, many(63, "owner")...), many(200, "editor"), many(200, "viewer")), true, broker, "", false)
	do("an owner adds an editor", "PUT", withMembers(2, annDee, ed, nil), true, annOwner, "Only the platform broker may change", false)
	do("an editor makes themselves an owner", "PUT", withMembers(2, []any{"ann@example.com", "ed@example.com"}, nil, nil), true, identity{user: "oidc:ed@example.com", groups: []string{"oidc:/projects/acme/roles/editor", "system:authenticated"}}, "Only the platform broker may change", false)
	do("KRO adds a viewer", "PUT", withMembers(2, annDee, nil, vi), true, asKRO, "KRO may change only", false)
	for _, list := range []string{"editors", "viewers"} {
		o := root("other", "ann@example.com")
		o["spec"].(map[string]any)[list] = []any{"ed@example.com"}
		do("a root created with "+list, "POST", o, false, ann, "a root is created", false)
	}
	// The project's name and description, which the broker alone writes,
	// at the revision held too: it fills them in on a root whose definition
	// had no such fields when the change applied.
	withDetails := func(name, description string) map[string]any {
		o := acme()
		spec := o["spec"].(map[string]any)
		spec["displayName"], spec["description"] = name, description
		return o
	}
	do("the broker sets the name and description at the same revision", "PUT", withDetails("Acme", "What it is for.\nAnd more."), true, broker, "", false)
	do("an owner sets the description", "PUT", withDetails("Acme", "Mine."), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets the description", "PUT", withDetails("Acme", "Mine."), true, asKRO, "KRO may change only", false)
	for _, f := range []string{"displayName", "description"} {
		o := root("other", "ann@example.com")
		o["spec"].(map[string]any)[f] = "x"
		do("a root created with "+f, "POST", o, false, ann, "a root is created", false)
	}
	// What the owners enabled, which the broker alone writes too.
	withEnabled := func(ids ...any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["enabledCapabilities"] = ids
		return o
	}
	most := []any{}
	for i := range 200 {
		most = append(most, fmt.Sprintf("a-capability-with-a-name-as-long-as-the-name-of-one-can-be-%04d", i))
	}
	do("the broker sets the enabled capabilities at the same revision", "PUT", withEnabled("cache", "database"), true, broker, "", false)
	do("the broker enables the most capabilities", "PUT", withEnabled(most...), true, broker, "", false)
	do("the broker enables two in one", "PUT", withEnabled("cache,database"), true, broker, "is not the ID of a capability", false)
	do("an owner enables a capability", "PUT", withEnabled("database"), true, annOwner, "Only the platform broker may change", false)
	do("KRO enables a capability", "PUT", withEnabled("database"), true, asKRO, "KRO may change only", false)
	enabledRoot := root("other", "ann@example.com")
	enabledRoot["spec"].(map[string]any)["enabledCapabilities"] = []any{"database"}
	do("a root created with an enabled capability", "POST", enabledRoot, false, ann, "a root is created", false)
	// And the hosts they approved.
	withHosts := func(hosts ...any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["approvedHosts"] = hosts
		return o
	}
	mostHosts := []any{}
	for i := range 100 {
		mostHosts = append(mostHosts, fmt.Sprintf("EgressPolicy/policy-%03d/%s.example.com", i, strings.Repeat("a", 120)))
	}
	do("the broker sets the approved hosts at the same revision", "PUT", withHosts("EgressPolicy/pay/api.example.com", "Pod/My_App.1/api.example.com"), true, broker, "", false)
	do("the broker sets the most approved hosts", "PUT", withHosts(mostHosts...), true, broker, "", false)
	do("the broker sets two in one", "PUT", withHosts("EgressPolicy/pay/a.example.com,EgressPolicy/pay/b.example.com"), true, broker, "is not a kind, a name and a host", false)
	do("an owner sets an approved host", "PUT", withHosts("EgressPolicy/pay/api.example.com"), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets an approved host", "PUT", withHosts("EgressPolicy/pay/api.example.com"), true, asKRO, "KRO may change only", false)
	hostsRoot := root("other", "ann@example.com")
	hostsRoot["spec"].(map[string]any)["approvedHosts"] = []any{"EgressPolicy/pay/api.example.com"}
	do("a root created with an approved host", "POST", hostsRoot, false, ann, "a root is created", false)
	// And the paths of their apps that they opened to programs.
	withPaths := func(paths ...any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["approvedPaths"] = paths
		return o
	}
	const hookPath, jobPath = "Workload/web/hooks/github github hook/secret", "Workload/web/jobs/nightly cluster-token"
	mostPaths := []any{}
	for i := range 100 {
		mostPaths = append(mostPaths, fmt.Sprintf("Workload/web/ci/%03d token https://ci.example.com repo:example/%s:*", i, strings.Repeat("a", 80)))
	}
	do("the broker sets the approved paths at the same revision", "PUT", withPaths("Workload/web/ci token https://ci.example.com repo:example/app:* repo:example/lib", hookPath, jobPath), true, broker, "", false)
	do("the broker sets the most approved paths", "PUT", withPaths(mostPaths...), true, broker, "", false)
	do("the broker sets two paths in one", "PUT", withPaths(hookPath+","+jobPath), true, broker, "is not a kind, a name and a path", false)
	do("the broker sets a path with no way", "PUT", withPaths("Workload/web/hooks/github"), true, broker, "is not a kind, a name and a path", false)
	do("an owner sets an approved path", "PUT", withPaths(hookPath), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets an approved path", "PUT", withPaths(hookPath), true, asKRO, "KRO may change only", false)
	pathsRoot := root("other", "ann@example.com")
	pathsRoot["spec"].(map[string]any)["approvedPaths"] = []any{hookPath}
	do("a root created with an approved path", "POST", pathsRoot, false, ann, "a root is created", false)
	// And who they let in.
	withAccess := func(callers ...any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["approvedAccess"] = callers
		return o
	}
	const app, block = "App/pay/invoices/web 1767323045 GET+POST /api/orders /api/orders/*", "Addresses/2001:db8:10::/48"
	mostAccess := []any{}
	for i := range 100 {
		mostAccess = append(mostAccess, fmt.Sprintf("App/pay-%03d/invoices/web 1767323045 *", i)+strings.Repeat(" /"+strings.Repeat("a", 199), 10))
	}
	do("the broker sets who may call at the same revision", "PUT", withAccess(block, app, "App/pay/invoices.old/web 1767323045 *"), true, broker, "", false)
	do("the broker sets the most callers", "PUT", withAccess(mostAccess...), true, broker, "", false)
	do("the broker sets two callers in one", "PUT", withAccess(block+","+app), true, broker, "is not an app with a time and methods", false)
	do("the broker sets a caller with no time", "PUT", withAccess("App/pay/invoices/web *"), true, broker, "is not an app with a time and methods", false)
	do("an owner sets a caller", "PUT", withAccess(app), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets a caller", "PUT", withAccess(app), true, asKRO, "KRO may change only", false)
	accessRoot := root("other", "ann@example.com")
	accessRoot["spec"].(map[string]any)["approvedAccess"] = []any{app}
	do("a root created with a caller", "POST", accessRoot, false, ann, "a root is created", false)
	// And the limits they raised.
	withLimits := func(limits map[string]any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["limits"] = limits
		return o
	}
	do("the broker sets the limits at the same revision", "PUT", withLimits(map[string]any{"requests.cpu": 3500, "count/clusters.postgresql.cnpg.io": 5}), true, broker, "", false)
	do("the broker sets a limit of 0", "PUT", withLimits(map[string]any{"pods": 0}), true, broker, "The limit pods of", false)
	do("the broker sets a limit by another name", "PUT", withLimits(map[string]any{"PODS": 30}), true, broker, "The limit PODS of", false)
	do("an owner sets a limit", "PUT", withLimits(map[string]any{"pods": 30}), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets a limit", "PUT", withLimits(map[string]any{"pods": 30}), true, asKRO, "KRO may change only", false)
	limitsRoot := root("other", "ann@example.com")
	limitsRoot["spec"].(map[string]any)["limits"] = map[string]any{"pods": 30}
	do("a root created with a limit", "POST", limitsRoot, false, ann, "a root is created", false)
	// And what is stopped.
	withStops := func(list ...any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["stops"] = list
		return o
	}
	stop := func(name string) string {
		return `{"kind":"Agent","name":"` + name + `","authority":"platform-team","reason":"` + strings.Repeat("é", 200) + `","person":"user_1","email":"` + strings.Repeat("a", 240) + `@example.com","time":"2026-12-25T18:00:00Z"}`
	}
	mostStops := []any{}
	for i := range 102 {
		mostStops = append(mostStops, stop(fmt.Sprintf("%s%03d", strings.Repeat("a", 250), i)))
	}
	do("the broker sets a stop at the same revision", "PUT", withStops(stop("answers")), true, broker, "", false)
	stopsAt := func(rev int) map[string]any {
		o := withStops(stop("answers"))
		o["spec"].(map[string]any)["stopsRevision"] = rev
		return o
	}
	do("the broker sets a stop with a counter ahead of the owners'", "PUT", stopsAt(9), true, broker, "", false)
	do("the broker lowers the counter of the stops", "PUT", stopsAt(-1), true, broker, "The stopsRevision of", false)
	do("an owner raises the counter of the stops", "PUT", stopsAt(9), true, annOwner, "Only the platform broker may change", false)
	do("the broker sets the most stops", "PUT", withStops(mostStops...), true, broker, "", false)
	do("the broker sets a stop that is no object", "PUT", withStops(stop("answers"), "Agent/answers"), true, broker, "is not a JSON object on one line", false)
	do("an owner sets a stop", "PUT", withStops(stop("answers")), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets a stop", "PUT", withStops(stop("answers")), true, asKRO, "KRO may change only", false)
	stopsRoot := root("other", "ann@example.com")
	stopsRoot["spec"].(map[string]any)["stops"] = []any{stop("answers")}
	do("a root created with a stop", "POST", stopsRoot, false, ann, "a root is created", false)
	// And the shares of the model budget.
	withShares := func(list ...any) map[string]any {
		o := acme()
		o["spec"].(map[string]any)["modelShares"] = list
		return o
	}
	mostShares := []any{}
	for i := range 50 {
		mostShares = append(mostShares, fmt.Sprintf("Workload/%s%02d/40000.00", strings.Repeat("a", 250), i))
	}
	do("the broker sets the model shares at the same revision", "PUT", withShares("Agent/helper/2.50", "Workload/web.v1/0.01"), true, broker, "", false)
	do("the broker sets the most model shares", "PUT", withShares(mostShares...), true, broker, "", false)
	for _, bad := range []string{"Agent/helper/2.50,Agent/other/3.00", "Agent/helper", "Agent/helper/2.5", "Agent/helper/-1.00", "agent/helper/2.50", "Agent/helper/02.50"} {
		do("the broker sets the model share "+bad, "PUT", withShares("Agent/a/1.00", bad), true, broker, "The model share "+bad+" of", false)
	}
	do("an owner sets a model share", "PUT", withShares("Agent/helper/2.50"), true, annOwner, "Only the platform broker may change", false)
	do("KRO sets a model share", "PUT", withShares("Agent/helper/2.50"), true, asKRO, "KRO may change only", false)
	sharesRoot := root("other", "ann@example.com")
	sharesRoot["spec"].(map[string]any)["modelShares"] = []any{"Agent/helper/2.50"}
	do("a root created with a model share", "POST", sharesRoot, false, ann, "a root is created", false)
	labelled := withOwners(2, "ann@example.com")
	setLabel(labelled, "example.com/x", "y")
	do("the broker changes a label with the owners", "PUT", labelled, true, broker, "not its metadata", false)
	do("an owner changes the owners", "PUT", withOwners(2, "ann@example.com", "bob@example.com"), true, ann, "Only the platform broker may change the owners", false)
	do("KRO changes the owners", "PUT", withOwners(2, "ann@example.com"), true, asKRO, "KRO may change only", false)
	kroStamp := acme()
	setLabel(kroStamp, "kro.run/owned", "true")
	meta(kroStamp)["finalizers"] = []any{"kro.run/finalizer"}
	do("KRO stamps its label and finalizer", "PUT", kroStamp, true, asKRO, "", true)
	// The garbage collector takes the finalizer away, and the platform's
	// owners and the broker take any metadata away, to recover a stuck
	// root; nobody else does, and they add nothing.
	unheld := acme()
	delete(meta(unheld), "finalizers")
	do("the garbage collector takes a finalizer away", "PUT", unheld, true, asGC, "", false)
	do("a site owner takes a finalizer away", "PUT", unheld, true, siteOwner, "", false)
	do("an owner takes a finalizer away", "PUT", unheld, true, annOwner, "Only the platform broker may change the owners", false)
	bare := acme()
	delete(meta(bare), "finalizers")
	delete(meta(bare), "labels")
	do("the broker takes the finalizer and the labels away", "PUT", bare, true, broker, "", false)
	added := acme()
	setLabel(added, "example.com/x", "y")
	do("a site owner adds a label", "PUT", added, true, siteOwner, "Only the platform broker may change the owners", false)
	respec := acme()
	delete(meta(respec), "finalizers")
	respec["spec"].(map[string]any)["owners"] = []any{"jeff@example.com"}
	respec["spec"].(map[string]any)["ownersRevision"] = 5
	do("a site owner changes the owners with the finalizer", "PUT", respec, true, siteOwner, "Only the platform broker may change the owners", false)
	status := acme()
	status["status"] = map[string]any{"state": "ACTIVE", "namespace": "acme"}
	statusPath := objectPath(status, true) + "/status"
	if code, msg := s.call("PUT", statusPath, status, &asKRO, true); code != 200 {
		t.Errorf("KRO writes a root's status: %d %s", code, msg)
	}
	if code, msg := s.call("PUT", statusPath, status, &annOwner, true); code != 403 || !strings.Contains(msg, "Only KRO may write the status") {
		t.Errorf("an owner writes a root's status: %d %s; want refused", code, msg)
	}

	// Releasing it: the broker alone writes the release fields, together,
	// and a root is created with none.
	released := root("other", "ann@example.com")
	released["spec"].(map[string]any)["releasedAt"] = "2026-12-20T12:00:00Z"
	released["spec"].(map[string]any)["deleteAt"] = "2026-12-20T13:00:00Z"
	do("a root created released", "POST", released, false, ann, "a root is created unreleased", false)
	release := func(fields map[string]any) map[string]any {
		o := acme()
		for k, v := range fields {
			o["spec"].(map[string]any)[k] = v
		}
		return o
	}
	do("the broker releases a root", "PUT", release(map[string]any{"releasedAt": "2026-12-20T12:00:00Z", "releasedBy": "ann@example.com", "deleteAt": "2026-12-20T13:00:00Z"}), true, broker, "", false)
	do("the broker releases a root without a delete time", "PUT", release(map[string]any{"releasedAt": "2026-12-20T12:00:00Z"}), true, broker, "are set together", false)
	do("the broker names who released a root alone", "PUT", release(map[string]any{"releasedBy": "ann@example.com"}), true, broker, "are set together", false)
	do("the broker releases a root to be deleted before its release", "PUT", release(map[string]any{"releasedAt": "2026-12-20T12:00:00Z", "deleteAt": "2026-12-20T11:00:00Z"}), true, broker, "deleteAt after releasedAt", false)
	do("an owner releases their root", "PUT", release(map[string]any{"releasedAt": "2026-12-20T12:00:00Z", "deleteAt": "2026-12-20T13:00:00Z"}), true, annOwner, "Only the platform broker may change the owners", false)
	do("a site owner releases a root", "PUT", release(map[string]any{"releasedAt": "2026-12-20T12:00:00Z", "deleteAt": "2026-12-20T13:00:00Z"}), true, siteOwner, "Only the platform broker may change the owners", false)

	// Deleting it.
	do("an owner deletes a root", "DELETE", root("acme"), true, annOwner, "Only the platform broker and the platform's owners may delete", false)
	do("the broker deletes a root", "DELETE", root("acme"), true, broker, "", false)
	do("a site owner deletes a root", "DELETE", root("acme"), true, siteOwner, "", false)

	// The children, as KRO writes them for the root acme, a cluster-scoped
	// instance.
	child := func(o map[string]any, kind, name string) map[string]any {
		o = copyObject(o)
		setLabel(o, "applyset.kubernetes.io/part-of", "applyset-"+name+"-v1")
		setLabel(o, "kro.run/instance-kind", kind)
		setLabel(o, "kro.run/instance-group", projectRootGroup)
		setLabel(o, "kro.run/instance-name", name)
		return o
	}
	ofRoot := func(o map[string]any) map[string]any { return child(o, projectRootKind, "acme") }
	namespace := func(name, label string) map[string]any {
		o := map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": name}}
		if label != "" {
			setLabel(o, projectRootLabel, label)
			setLabel(o, "holos.run/project", label)
		}
		return o
	}
	// kcOf is the Group or GroupMembership of a role of the root acme.
	var kc func(kind, name string) map[string]any
	kcOf := func(kind, role string) map[string]any {
		o := kc(kind, "acme-roles-"+role)
		if kind == "Group" {
			o["spec"].(map[string]any)["path"] = "projects/acme/roles/" + role
		} else {
			o["spec"].(map[string]any)["groupRef"] = map[string]any{"name": "acme-roles-" + role}
		}
		return o
	}
	kc = func(kind, name string) map[string]any {
		o := map[string]any{
			"apiVersion": "keycloak.holos.run/v1alpha1", "kind": kind,
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"spec":     map[string]any{"instanceRef": map[string]any{"name": "default", "namespace": "keycloak"}},
		}
		if kind == "Group" {
			o["spec"].(map[string]any)["path"] = "projects/acme/roles/owner"
		} else {
			o["spec"].(map[string]any)["groupRef"] = map[string]any{"name": "acme-roles-owner"}
			o["spec"].(map[string]any)["members"] = []any{map[string]any{"email": "ann@example.com"}}
		}
		return o
	}
	configMap := func(ns, name string) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": ns}, "data": map[string]any{"owners": "ann@example.com"}}
	}
	roleBinding := func(name, role, group string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "Group", "name": group}},
		}
	}
	referenceGrant := func(name, ns, instance string, kinds ...string) map[string]any {
		from := []any{}
		for _, k := range kinds {
			from = append(from, map[string]any{"group": "keycloak.holos.run", "kind": k, "namespace": ns})
		}
		return map[string]any{
			"apiVersion": "security.holos.run/v1alpha1", "kind": "ReferenceGrant",
			"metadata": map[string]any{"name": name, "namespace": "keycloak"},
			"spec": map[string]any{
				"from": from,
				"to":   []any{map[string]any{"group": "keycloak.holos.run", "kind": "Instance", "name": instance}},
			},
		}
	}
	rule := func(resource string, verb string, names ...any) map[string]any {
		r := map[string]any{"apiGroups": []any{"authentication.k8s.io"}, "resources": []any{resource}, "verbs": []any{verb}}
		if len(names) > 0 {
			r["resourceNames"] = names
		}
		return r
	}
	clusterRole := func(name string, rules ...any) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole",
			"metadata": map[string]any{"name": name},
			"rules":    rules,
		}
	}
	const identityName = "project-root-acme-writes-identity"
	identityRules := []any{
		rule("users", "impersonate:user-info", "oidc:ann@example.com"),
		rule("groups", "impersonate:user-info", "oidc:/projects/acme/roles/owner"),
		rule("userextras/delegated.holos.run/project", "impersonate:user-info"),
	}
	// writesBinding is a RoleBinding of role to the ServiceAccount account
	// of the authenticator's namespace, in acme.
	writesBinding := func(name, role, account string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": account, "namespace": "seabank-authenticator"}},
		}
	}
	// seedBinding is a RoleBinding of role to the ServiceAccount account of
	// the broker's namespace, in acme.
	seedBinding := func(name, role, account string) map[string]any {
		return map[string]any{
			"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
			"metadata": map[string]any{"name": name, "namespace": "acme"},
			"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": role},
			"subjects": []any{map[string]any{"kind": "ServiceAccount", "name": account, "namespace": "holos-broker"}},
		}
	}
	groupGrant := func(name, backend string, groups ...any) map[string]any {
		return map[string]any{
			"apiVersion": "authenticator.holos.run/v1alpha1", "kind": "GroupGrant",
			"metadata": map[string]any{"name": name, "namespace": "seabank-authenticator"},
			"spec":     map[string]any{"backendRef": map[string]any{"name": backend}, "groups": groups},
		}
	}
	core := func(kind, name string) map[string]any {
		spec := map[string]any{"hard": map[string]any{"pods": "20"}}
		if kind == "LimitRange" {
			spec = map[string]any{"limits": []any{map[string]any{"type": "Container", "default": map[string]any{"memory": "512Mi"}}}}
		}
		return map[string]any{"apiVersion": "v1", "kind": kind, "metadata": map[string]any{"name": name, "namespace": "acme"}, "spec": spec}
	}
	const kubectlName = "project-root-acme-kubectl-identity"
	coreRule := func(resource string, verb string, names ...any) map[string]any {
		r := map[string]any{"apiGroups": []any{""}, "resources": []any{resource}, "verbs": []any{verb}}
		if len(names) > 0 {
			r["resourceNames"] = names
		}
		return r
	}
	kubectlRules := []any{
		coreRule("users", "impersonate", "oidc:ann@example.com", "oidc:carl@example.com"),
		coreRule("groups", "impersonate", "oidc:/projects/acme/roles/owner"),
	}
	withKubectlLabel := func(o map[string]any) map[string]any {
		o = copyObject(o)
		setLabel(o, kubectlIdentityLabel, "true")
		return o
	}
	withIdentityLabel := func(o map[string]any) map[string]any {
		o = copyObject(o)
		setLabel(o, identityLabel, "true")
		return o
	}
	withSpec := func(o map[string]any, k string, v any) map[string]any {
		o["spec"].(map[string]any)[k] = v
		return o
	}
	const children = "the children of a ProjectRoot are the Namespace of its name"
	// The API server answers with the first refusal, and kro-groupgrants
	// refuses most of the same grants.
	const grantChildren = children + " | 'kro-groupgrants' denied request"

	// rendered is a child of marina's definition for the root acme, with
	// the CEL of the root's and the children's names evaluated: what KRO
	// applies.
	rgd := findKind(t, committed(t, "console-project-root"), "ResourceGraphDefinition", "project-root")
	rendered := func(id string) map[string]any {
		t.Helper()
		for _, r := range field(rgd, "spec", "resources").([]any) {
			if r := r.(map[string]any); r["id"] == id {
				b, err := json.Marshal(r["template"])
				if err != nil {
					t.Fatal(err)
				}
				text := strings.NewReplacer("${schema.metadata.name}", "acme", "${projectNamespace.metadata.name}", "acme",
					"${sitesCertificate.metadata.name}", "sites-project-acme", "${sitesListener.metadata.name}", "sites-project-acme").Replace(string(b))
				if strings.Contains(text, "${") {
					t.Fatalf("the child %s has an expression this test does not evaluate: %s", id, text)
				}
				var o map[string]any
				if err := json.Unmarshal([]byte(text), &o); err != nil {
					t.Fatal(err)
				}
				return o
			}
		}
		t.Fatalf("the definition has no child %s", id)
		return nil
	}
	// changed is a rendered child with one change.
	changed := func(id string, change func(o, spec map[string]any)) map[string]any {
		o := rendered(id)
		change(o, o["spec"].(map[string]any))
		return o
	}
	first := func(l any) map[string]any { return l.([]any)[0].(map[string]any) }
	waitFor(t, "kro-atespaces to hold", func() bool {
		o := child(rendered("atespace"), "Widget", "acme")
		code, msg := s.call("POST", objectPath(o, false), o, &siteOwner, true)
		return code == 403 && strings.Contains(msg, "'kro-atespaces'")
	})

	waitFor(t, "kro-child-guard to hold", func() bool {
		o := ofRoot(namespace("other", "other"))
		code, msg := s.call("POST", objectPath(o, false), o, &asKRO, true)
		return code == 403 && strings.Contains(msg, "'kro-child-guard'")
	})

	// The Namespace, made for real so that the namespaced children check
	// who made it.
	do("KRO writes a root's Namespace", "POST", ofRoot(namespace("acme", "acme")), false, asKRO, "", true)
	do("KRO writes a root's Namespace of another name", "POST", ofRoot(namespace("other", "other")), false, asKRO, children, false)
	do("KRO writes a root's Namespace labelled for another root", "POST", ofRoot(namespace("acme2", "other")), false, asKRO, children, false)
	do("KRO labels another instance's Namespace as a root's", "POST", child(namespace("agent", "agent"), "Widget", "agent"), false, asKRO, "only the Namespace a ProjectRoot makes may carry the label", false)

	// The API server reads its list of kinds again every 30 seconds. Until it
	// finds the ProjectRoot kind, project-root-git-writes' paramKind, that
	// policy refuses every write it matches, KRO's AuthorizationPolicies among
	// them.
	waitFor(t, "project-root-git-writes to find its paramKind", func() bool {
		o := ofRoot(rendered("otherProjects"))
		_, msg := s.call("POST", objectPath(o, false), o, &asKRO, true)
		return !strings.Contains(msg, "failed to configure policy")
	})
	for _, c := range []struct {
		name string
		o    map[string]any
	}{
		{"Group", kc("Group", "acme-roles-owner")},
		{"GroupMembership", kc("GroupMembership", "acme-roles-owner")},
		{"editors' Group", kcOf("Group", "editor")},
		{"editors' GroupMembership", kcOf("GroupMembership", "editor")},
		{"viewers' Group", kcOf("Group", "viewer")},
		{"viewers' GroupMembership", kcOf("GroupMembership", "viewer")},
		{"RoleBinding of edit to the editor group", roleBinding("acme-editors", "edit", "oidc:/projects/acme/roles/editor")},
		{"RoleBinding of view to the viewer group", roleBinding("acme-viewers", projectViewerRole, "oidc:/projects/acme/roles/viewer")},
		{"ConfigMap project", configMap("acme", "project")},
		{"RoleBinding of admin to the owner group", roleBinding("acme-owners", "admin", "oidc:/projects/acme/roles/owner")},
		{"RoleBinding of the Holos API's editor role to the editor group", roleBinding("acme-editors-holos-api", "holos-api-editor", "oidc:/projects/acme/roles/editor")},
		{"RoleBinding of the telemetry's member role to the owner group", roleBinding("acme-owners-telemetry", "telemetry-member", "oidc:/projects/acme/roles/owner")},
		{"RoleBinding of the telemetry's member role to the editor group", roleBinding("acme-editors-telemetry", "telemetry-member", "oidc:/projects/acme/roles/editor")},
		{"RoleBinding of the telemetry's viewer role to the viewer group", roleBinding("acme-viewers-telemetry", "telemetry-viewer", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of the Holos API's viewer role to the viewer group", roleBinding("acme-viewers-holos-api", "holos-api-viewer", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of the Holos API's admin role to the owner group", roleBinding("acme-owners-holos-api", "holos-api-admin", "oidc:/projects/acme/roles/owner")},
		{"ReferenceGrant", referenceGrant("acme.project-root", "acme", "default", "Group", "GroupMembership")},
		{"identity ClusterRole", clusterRole(identityName, identityRules...)},
		{"identity ClusterRole with the label that aggregates it", withIdentityLabel(clusterRole(identityName, identityRules...))},
		{"RoleBinding of the writes impersonator's action role", writesBinding("acme-delegated-writes", "delegated-writes-contracts", "delegated-writes")},
		{"GroupGrant of the owner group for the delegated writes", groupGrant("acme.delegated-writes", "delegated-writes", "oidc:/projects/acme/roles/owner")},
		{"ResourceQuota", core("ResourceQuota", "platform-quota-ask-site-owners")},
		{"LimitRange", core("LimitRange", "platform-default")},
		{"GroupGrant of the owner and editor groups for kubectl", groupGrant("project-acme", "kubernetes", "oidc:/projects/acme/roles/editor", "oidc:/projects/acme/roles/owner")},
		{"kubectl identity ClusterRole of the owner and editor groups", withKubectlLabel(clusterRole(kubectlName, kubectlRules[0], coreRule("groups", "impersonate", "oidc:/projects/acme/roles/editor", "oidc:/projects/acme/roles/owner")))},
		{"GroupGrant of the three groups for kubectl", groupGrant("project-acme", "kubernetes", "oidc:/projects/acme/roles/editor", "oidc:/projects/acme/roles/owner", "oidc:/projects/acme/roles/viewer")},
		{"kubectl identity ClusterRole on the viewer group", withKubectlLabel(clusterRole(kubectlName, coreRule("groups", "impersonate", "oidc:/projects/acme/roles/viewer")))},
		{"GroupGrant of the owner group for kubectl", groupGrant("project-acme", "kubernetes", "oidc:/projects/acme/roles/owner")},
		{"kubectl identity ClusterRole", withKubectlLabel(clusterRole(kubectlName, kubectlRules...))},
		{"RoleBinding of the broker's seeding role", seedBinding("acme-holos-broker-seed", "holos-broker-seed", "holos-broker")},
		{"Atespace", rendered("atespace")},
		{"Certificate of its static sites", rendered("sitesCertificate")},
		{"ListenerSet of its static sites", rendered("sitesListener")},
		{"HTTPRoute of its static sites", rendered("sitesRoute")},
		{"AppProject", rendered("appProject")},
		{"AuthorizationPolicy of its databases' callers", rendered("databaseCallers")},
		{"AuthorizationPolicy that closes it to the others", rendered("otherProjects")},
		// As the definition before this one renders it, until KRO has the new one.
		{"AuthorizationPolicy that closes it to the others and the Prometheus", changed("otherProjects", func(_, spec map[string]any) {
			spec["rules"] = spec["rules"].([]any)[:1]
		})},
		{"AuthorizationPolicy that closes it to the others and the Alertmanager", changed("otherProjects", func(_, spec map[string]any) {
			spec["rules"] = spec["rules"].([]any)[:2]
		})},
	} {
		do("KRO writes a root's "+c.name, "POST", ofRoot(c.o), false, asKRO, "", false)
	}
	for _, c := range []struct {
		name, refuse string
		o            map[string]any
	}{
		{"Group of a name of no role", children, kc("Group", "acme-roles-admin")},
		{"AppProject of another name", children, changed("appProject", func(o, _ map[string]any) { meta(o)["name"] = "platform" })},
		{"AppProject of a repository", children, changed("appProject", func(_, spec map[string]any) { spec["sourceRepos"] = []any{"https://github.com/example/app"} })},
		{"AppProject of any repository", children, changed("appProject", func(_, spec map[string]any) { spec["sourceRepos"] = []any{"*"} })},
		{"AppProject for another namespace's Applications", children, changed("appProject", func(_, spec map[string]any) { spec["sourceNamespaces"] = []any{"acme", "other"} })},
		{"AppProject of another destination", children, changed("appProject", func(_, spec map[string]any) { first(spec["destinations"])["namespace"] = "*" })},
		{"AppProject of another kind", children, changed("appProject", func(_, spec map[string]any) { first(spec["namespaceResourceWhitelist"])["kind"] = "*" })},
		{"AppProject of a cluster-scoped kind", children, changed("appProject", func(_, spec map[string]any) {
			spec["clusterResourceWhitelist"] = []any{map[string]any{"group": "*", "kind": "*"}}
		})},
		{"AppProject with a role", children, changed("appProject", func(_, spec map[string]any) { spec["roles"] = []any{map[string]any{"name": "x"}} })},
		{"editors' Group of the owners' path", children, kc("Group", "acme-roles-editor")},
		{"editors' GroupMembership of the owner group", children, withSpec(kcOf("GroupMembership", "editor"), "groupRef", map[string]any{"name": "acme-roles-owner"})},
		{"RoleBinding of admin to the editor group", children, roleBinding("acme-editors", "admin", "oidc:/projects/acme/roles/editor")},
		{"RoleBinding of admin to the editor group by the owners' name", children, roleBinding("acme-owners", "admin", "oidc:/projects/acme/roles/editor")},
		{"RoleBinding of edit to the viewer group", children, roleBinding("acme-editors", "edit", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of edit to another project's editor group", children, roleBinding("acme-editors", "edit", "oidc:/projects/other/roles/editor")},
		{"RoleBinding of edit by the viewers' name", children, roleBinding("acme-viewers", "edit", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of view to another project's viewer group", children, roleBinding("acme-viewers", projectViewerRole, "oidc:/projects/other/roles/viewer")},
		{"ConfigMap of another name", children, configMap("acme", "other")},
		{"RoleBinding to another group", children, roleBinding("acme-owners", "admin", "oidc:/projects/other/roles/owner")},
		{"RoleBinding of the Holos API's admin role to another project's group", children, roleBinding("acme-owners-holos-api", "holos-api-admin", "oidc:/projects/other/roles/owner")},
		{"RoleBinding of the Holos API's admin role to its editors", children, roleBinding("acme-editors-holos-api", "holos-api-admin", "oidc:/projects/acme/roles/editor")},
		{"RoleBinding of the Holos API's editor role to its viewers", children, roleBinding("acme-viewers-holos-api", "holos-api-editor", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of the Holos API's admin role to its viewers", children, roleBinding("acme-owners-holos-api", "holos-api-admin", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of the Holos API's admin role of another name", children, roleBinding("acme-owners", "holos-api-admin", "oidc:/projects/acme/roles/owner")},
		{"RoleBinding of admin by the Holos API binding's name", children, roleBinding("acme-owners-holos-api", "admin", "oidc:/projects/acme/roles/owner")},
		{"RoleBinding of the telemetry's member role to its viewers", children, roleBinding("acme-viewers-telemetry", "telemetry-member", "oidc:/projects/acme/roles/viewer")},
		{"RoleBinding of the telemetry's member role to another project's group", children, roleBinding("acme-owners-telemetry", "telemetry-member", "oidc:/projects/other/roles/owner")},
		{"RoleBinding of the telemetry's member role of another name", children, roleBinding("acme-owners", "telemetry-member", "oidc:/projects/acme/roles/owner")},
		{"RoleBinding of the Holos API server's role", children, roleBinding("acme-owners-holos-api", "holos-api", "oidc:/projects/acme/roles/owner")},
		{"RoleBinding of edit", children, roleBinding("acme-owners", "edit", "oidc:/projects/acme/roles/owner")},
		{"ReferenceGrant of a ProjectClaim's name", children, referenceGrant("project-acme", "acme", "default", "Group", "GroupMembership")},
		{"ReferenceGrant from another namespace", children, referenceGrant("acme.project-root", "other", "default", "Group", "GroupMembership")},
		{"ReferenceGrant from another kind", children, referenceGrant("acme.project-root", "acme", "default", "Group", "Client")},
		{"ReferenceGrant from a third kind", children, referenceGrant("acme.project-root", "acme", "default", "Group", "GroupMembership", "Client")},
		{"ReferenceGrant to another Instance", children, referenceGrant("acme.project-root", "acme", "other", "Group", "GroupMembership")},
		{"Group of another path", children, withSpec(kc("Group", "acme-roles-owner"), "path", "platform/owners")},
		{"Group of another Instance", children, withSpec(kc("Group", "acme-roles-owner"), "instanceRef", map[string]any{"name": "other", "namespace": "keycloak"})},
		{"GroupMembership of another group", children, withSpec(kc("GroupMembership", "acme-roles-owner"), "groupRef", map[string]any{"name": "platform-owners"})},
		{"identity ClusterRole of another verb", children, clusterRole(identityName, rule("users", "impersonate", "oidc:ann@example.com"))},
		{"identity ClusterRole on users of no name", children, clusterRole(identityName, rule("users", "impersonate:user-info"))},
		{"identity ClusterRole on a user not named by email", children, clusterRole(identityName, rule("users", "impersonate:user-info", "system:serviceaccount:kube-system:default"))},
		{"identity ClusterRole on another group", children, clusterRole(identityName, rule("groups", "impersonate:user-info", "system:masters"))},
		{"identity ClusterRole on groups of no name", children, clusterRole(identityName, rule("groups", "impersonate:user-info"))},
		{"identity ClusterRole on serviceaccounts", children, clusterRole(identityName, rule("serviceaccounts", "impersonate:user-info", "default"))},
		{"identity ClusterRole on other userextras", children, clusterRole(identityName, rule("userextras/scopes", "impersonate:user-info"))},
		{"ClusterRole of another name", children, clusterRole("acme-admin", identityRules...)},
		{"labelled ClusterRole of another name", children, withIdentityLabel(clusterRole("acme-admin", identityRules...))},
		{"labelled identity ClusterRole of another verb", children, withIdentityLabel(clusterRole(identityName, rule("users", "impersonate", "oidc:ann@example.com")))},
		{"RoleBinding of the action role to another account", children, writesBinding("acme-delegated-writes", "delegated-writes-contracts", "delegated-first-write")},
		{"RoleBinding of admin to the writes impersonator", children, writesBinding("acme-delegated-writes", "admin", "delegated-writes")},
		{"RoleBinding of the action role of another name", children, writesBinding("acme-writes", "delegated-writes-contracts", "delegated-writes")},
		{"RoleBinding of the seeding role to another account", children, seedBinding("acme-holos-broker-seed", "holos-broker-seed", "default")},
		{"RoleBinding of admin to the broker", children, seedBinding("acme-holos-broker-seed", "admin", "holos-broker")},
		{"RoleBinding of the seeding role of another name", children, seedBinding("acme-seed", "holos-broker-seed", "holos-broker")},
		{"GroupGrant of another group", grantChildren, groupGrant("acme.delegated-writes", "delegated-writes", "oidc:/projects/acme/roles/editor")},
		{"GroupGrant of two groups", grantChildren, groupGrant("acme.delegated-writes", "delegated-writes", "oidc:/projects/acme/roles/owner", "oidc:/platform/owners")},
		{"GroupGrant for kubectl's Backend", grantChildren, groupGrant("acme.delegated-writes", "kubernetes", "oidc:/projects/acme/roles/owner")},
		{"GroupGrant of another root's name", grantChildren, groupGrant("other.delegated-writes", "delegated-writes", "oidc:/projects/other/roles/owner")},
		{"ResourceQuota of another name", children, core("ResourceQuota", "more")},
		{"LimitRange of another name", children, core("LimitRange", "none")},
		{"AuthorizationPolicy of another name", children, changed("databaseCallers", func(o, _ map[string]any) { meta(o)["name"] = "open" })},
		{"AuthorizationPolicy on other pods", children, changed("databaseCallers", func(_, spec map[string]any) { spec["selector"] = map[string]any{} })},
		{"AuthorizationPolicy that lets everybody in", children, changed("databaseCallers", func(_, spec map[string]any) { spec["rules"] = []any{map[string]any{}} })},
		{"AuthorizationPolicy that lets another project in", children, changed("databaseCallers", func(_, spec map[string]any) {
			spec["rules"] = []any{map[string]any{"from": []any{map[string]any{"source": map[string]any{"namespaces": []any{"other"}}}}}}
		})},
		{"closing AuthorizationPolicy of another name", children, changed("otherProjects", func(o, _ map[string]any) { meta(o)["name"] = "open" })},
		{"closing AuthorizationPolicy that lets another project in", children, changed("otherProjects", func(_, spec map[string]any) {
			spec["rules"] = []any{map[string]any{"from": []any{map[string]any{"source": map[string]any{"namespaces": []any{"acme", "other"}}}}}}
		})},
		{"closing AuthorizationPolicy with one more rule", children, changed("otherProjects", func(_, spec map[string]any) {
			spec["rules"] = append(spec["rules"].([]any)[:1], map[string]any{})
		})},
		{"closing AuthorizationPolicy that lets another in for the Prometheus", children, changed("otherProjects", func(_, spec map[string]any) {
			spec["rules"].([]any)[1] = map[string]any{"from": []any{map[string]any{"source": map[string]any{"principals": []any{"cluster.local/ns/other/sa/default"}}}}}
		})},
		{"closing AuthorizationPolicy of the Prometheus alone", children, changed("otherProjects", func(_, spec map[string]any) {
			spec["rules"] = spec["rules"].([]any)[1:]
		})},
		{"closing AuthorizationPolicy of no rule", children, changed("otherProjects", func(_, spec map[string]any) { delete(spec, "rules") })},
		{"closing AuthorizationPolicy on some pods alone", children, changed("otherProjects", func(_, spec map[string]any) {
			spec["selector"] = map[string]any{"matchLabels": map[string]any{"app": "web"}}
		})},
		{"closing AuthorizationPolicy that denies", children, changed("otherProjects", func(_, spec map[string]any) { spec["action"] = "DENY" })},
		{"kubectl GroupGrant of another project's viewer group", grantChildren, groupGrant("project-acme", "kubernetes", "oidc:/projects/acme/roles/owner", "oidc:/projects/other/roles/viewer")},
		{"kubectl GroupGrant of another project's editor group", grantChildren, groupGrant("project-acme", "kubernetes", "oidc:/projects/other/roles/editor")},
		{"kubectl identity ClusterRole on another project's viewer group", children, withKubectlLabel(clusterRole(kubectlName, coreRule("groups", "impersonate", "oidc:/projects/other/roles/viewer")))},
		{"identity ClusterRole on the editor group", children, clusterRole(identityName, rule("groups", "impersonate:user-info", "oidc:/projects/acme/roles/editor"))},
		{"kubectl GroupGrant of the site's owners", grantChildren, groupGrant("project-acme", "kubernetes", "oidc:/projects/acme/roles/owner", "oidc:/platform/owners")},
		{"kubectl GroupGrant for the delegated writes' Backend", grantChildren, groupGrant("project-acme", "delegated-writes", "oidc:/projects/acme/roles/owner")},
		{"kubectl GroupGrant of another root's name", grantChildren, groupGrant("project-other", "kubernetes", "oidc:/projects/other/roles/owner")},
		{"kubectl identity ClusterRole on another group", children, withKubectlLabel(clusterRole(kubectlName, coreRule("groups", "impersonate", "system:masters")))},
		{"kubectl identity ClusterRole on users of no name", children, withKubectlLabel(clusterRole(kubectlName, coreRule("users", "impersonate")))},
		{"kubectl identity ClusterRole on a user not named by email", children, withKubectlLabel(clusterRole(kubectlName, coreRule("users", "impersonate", "system:admin")))},
		{"kubectl identity ClusterRole on a group named as a user", children, withKubectlLabel(clusterRole(kubectlName, coreRule("users", "impersonate", "oidc:/platform/owners")))},
		{"kubectl identity ClusterRole on serviceaccounts", children, withKubectlLabel(clusterRole(kubectlName, coreRule("serviceaccounts", "impersonate", "default")))},
		{"kubectl identity ClusterRole of every verb", children, withKubectlLabel(clusterRole(kubectlName, coreRule("users", "*", "oidc:ann@example.com")))},
		{"Atespace of another name", children + " | is an owner", changed("atespace", func(o, _ map[string]any) { meta(o)["name"] = "other" })},
		{"Atespace another project's account owns", children + " | is an owner", changed("atespace", func(_, spec map[string]any) {
			spec["owners"] = []any{"user:system:serviceaccount:other:ate-client"}
		})},
		{"Atespace another ServiceAccount edits too", children + " | is an editor", changed("atespace", func(_, spec map[string]any) {
			spec["editors"] = append(spec["editors"].([]any), "user:system:serviceaccount:other:other")
		})},
		{"Atespace that adopts", children + " | KRO may not write Atespace", changed("atespace", func(_, spec map[string]any) { spec["adopt"] = true })},
		{"Certificate of another name", children, changed("sitesCertificate", func(o, _ map[string]any) { meta(o)["name"] = "ingress-wildcard" })},
		{"Certificate for another project's sites", children, changed("sitesCertificate", func(_, spec map[string]any) {
			spec["dnsNames"] = []any{"*.other.sites.marina.bank.internal"}
		})},
		{"Certificate for one more name", children, changed("sitesCertificate", func(_, spec map[string]any) {
			spec["dnsNames"] = append(spec["dnsNames"].([]any), "keycloak.marina.bank.internal")
		})},
		{"Certificate in another Secret", children, changed("sitesCertificate", func(_, spec map[string]any) { spec["secretName"] = "wildcard-tls" })},
		{"Certificate with a common name", children, changed("sitesCertificate", func(_, spec map[string]any) { spec["commonName"] = "keycloak.marina.bank.internal" })},
		{"Certificate of a CA", children, changed("sitesCertificate", func(_, spec map[string]any) { spec["isCA"] = true })},
		{"Certificate from another issuer", children, changed("sitesCertificate", func(_, spec map[string]any) {
			spec["issuerRef"].(map[string]any)["name"] = "other"
		})},
		{"ListenerSet of another name", children, changed("sitesListener", func(o, _ map[string]any) { meta(o)["name"] = "sites-project-other" })},
		{"ListenerSet for another host", children, changed("sitesListener", func(_, spec map[string]any) {
			first(spec["listeners"])["hostname"] = "keycloak.marina.bank.internal"
		})},
		{"ListenerSet with the platform's certificate", children, changed("sitesListener", func(_, spec map[string]any) {
			first(first(spec["listeners"])["tls"].(map[string]any)["certificateRefs"])["name"] = "wildcard-tls"
		})},
		{"ListenerSet that admits routes from everywhere", children, changed("sitesListener", func(_, spec map[string]any) {
			first(spec["listeners"])["allowedRoutes"].(map[string]any)["namespaces"] = map[string]any{"from": "All"}
		})},
		{"ListenerSet that admits the project's routes", children, changed("sitesListener", func(_, spec map[string]any) {
			ns := first(spec["listeners"])["allowedRoutes"].(map[string]any)["namespaces"].(map[string]any)
			first(ns["selector"].(map[string]any)["matchExpressions"])["values"] = []any{"acme"}
		})},
		{"ListenerSet of another Gateway", children, changed("sitesListener", func(_, spec map[string]any) {
			spec["parentRef"].(map[string]any)["name"] = "other"
		})},
		{"HTTPRoute of another name", children, changed("sitesRoute", func(o, _ map[string]any) { meta(o)["name"] = "holos-api" })},
		{"HTTPRoute for another host", children, changed("sitesRoute", func(_, spec map[string]any) {
			spec["hostnames"] = []any{"*.other.sites.marina.bank.internal"}
		})},
		{"HTTPRoute to another Service", children, changed("sitesRoute", func(_, spec map[string]any) {
			first(first(spec["rules"])["backendRefs"])["name"] = "holos-api"
		})},
		{"HTTPRoute on the shared Gateway", children, changed("sitesRoute", func(_, spec map[string]any) {
			ref := first(spec["parentRefs"])
			ref["kind"], ref["name"] = "Gateway", "ingress"
			delete(ref, "sectionName")
		})},
		{"kubectl identity ClusterRole of another name", children, withKubectlLabel(clusterRole("project-root-acme-admin", kubectlRules...))},
	} {
		do("KRO writes a root's "+c.name, "POST", ofRoot(c.o), false, asKRO, c.refuse, false)
	}
	// What a site's actor needs, of any other kind of instance, is refused,
	// and holos-api edits no atespace but a root's own or a claim's.
	for _, id := range []string{"atespace", "sitesCertificate", "sitesListener", "sitesRoute"} {
		do("KRO writes another instance's "+id, "POST", child(rendered(id), "Widget", "acme"), false, asKRO, "only the children of a ProjectRoot in console.holos.run | holos-api:holos-api is an editor", false)
	}
	const editor = "user:system:serviceaccount:holos-api:holos-api is an editor"
	do("Argo CD writes an Atespace holos-api edits for no claim", "POST", rendered("atespace"), false, asArgoCD, editor, false)
	do("Argo CD writes another root's Atespace holos-api edits", "POST", child(rendered("atespace"), projectRootKind, "other"), false, asArgoCD, editor+" | belongs to ProjectRoot other, an instance KRO manages", false)
	// Its deletion: KRO takes its own children away, and no other's.
	for _, id := range []string{"atespace", "sitesCertificate", "sitesListener", "sitesRoute"} {
		do("KRO makes a root's "+id, "POST", ofRoot(rendered(id)), false, asKRO, "", true)
		do("KRO deletes a root's "+id, "DELETE", ofRoot(rendered(id)), true, asKRO, "", true)
	}
	foreignRoute := rendered("sitesRoute")
	s.create(foreignRoute)
	do("KRO adopts an HTTPRoute of a root's name", "PUT", ofRoot(s.get(foreignRoute)), true, asKRO, "does not carry the applyset.kubernetes.io/part-of label", false)
	do("KRO deletes an HTTPRoute that is no instance's", "DELETE", foreignRoute, true, asKRO, "no instance of KRO owns it", false)

	// A GroupMembership of any other instance, in its own namespace.
	gm := child(kc("GroupMembership", "acme-roles-owner"), "HolosAgent", "acme")
	setLabel(gm, "kro.run/instance-namespace", "acme")
	do("KRO writes another instance's GroupMembership", "POST", gm, false, asKRO, "only the children of a ProjectRoot in console.holos.run", false)

	// Only a root's own children of the grants: another instance's
	// ClusterRole may not carry the label that aggregates into the writes
	// impersonator's identity, nor its RoleBinding bind that account's
	// action role.
	const grantsOnly = "only a ProjectRoot's identity ClusterRole may carry the label"
	do("KRO labels another instance's ClusterRole to aggregate into the writes identity", "POST", child(withIdentityLabel(clusterRole("project-root-acme-writes-identity", identityRules...)), "Widget", "acme"), false, asKRO, grantsOnly, false)
	rb := child(writesBinding("acme-delegated-writes", "delegated-writes-contracts", "delegated-writes"), "HolosAgent", "acme")
	setLabel(rb, "kro.run/instance-namespace", "acme")
	do("KRO binds the action role for another instance", "POST", rb, false, asKRO, grantsOnly+" | the children of a HolosAgent are", false)
	sb := child(seedBinding("acme-holos-broker-seed", "holos-broker-seed", "holos-broker"), "HolosAgent", "acme")
	setLabel(sb, "kro.run/instance-namespace", "acme")
	do("KRO binds the seeding role for another instance", "POST", sb, false, asKRO, grantsOnly+" | the children of a HolosAgent are", false)
	ab := child(roleBinding("acme-owners-holos-api", "holos-api-admin", "oidc:/projects/acme/roles/owner"), "HolosAgent", "acme")
	setLabel(ab, "kro.run/instance-namespace", "acme")
	do("KRO binds the Holos API's admin role for another instance", "POST", ab, false, asKRO, grantsOnly+" | the children of a HolosAgent are", false)
	tb := child(roleBinding("acme-owners-telemetry", "telemetry-member", "oidc:/projects/acme/roles/owner"), "HolosAgent", "acme")
	setLabel(tb, "kro.run/instance-namespace", "acme")
	do("KRO binds the telemetry's member role for another instance", "POST", tb, false, asKRO, grantsOnly+" | the children of a HolosAgent are", false)
	gg := child(groupGrant("acme.delegated-writes", "delegated-writes", "oidc:/projects/acme/roles/owner"), "Widget", "acme")
	do("KRO writes a GroupGrant for another instance", "POST", gg, false, asKRO, grantsOnly, false)
	do("KRO labels another instance's ClusterRole to aggregate into the kubectl identity", "POST", child(withKubectlLabel(clusterRole(kubectlName, kubectlRules...)), "Widget", "acme"), false, asKRO, grantsOnly, false)
	widgetQuota := child(core("ResourceQuota", "platform-quota-ask-site-owners"), "Widget", "acme")
	setLabel(widgetQuota, "kro.run/instance-namespace", "acme")
	do("KRO writes a ResourceQuota for another instance", "POST", widgetQuota, false, asKRO, "only a ProjectRoot or an App's composition may write a ResourceQuota", false)
	widgetCallers := child(rendered("databaseCallers"), "Widget", "acme")
	setLabel(widgetCallers, "kro.run/instance-namespace", "acme")
	do("KRO writes an AuthorizationPolicy for another instance", "POST", widgetCallers, false, asKRO, "only the children of a ProjectRoot in console.holos.run", false)
	widgetLimits := child(core("LimitRange", "platform-default"), "Widget", "acme")
	setLabel(widgetLimits, "kro.run/instance-namespace", "acme")
	do("KRO writes a LimitRange for another instance", "POST", widgetLimits, false, asKRO, "only a ProjectRoot or an App's composition may write a ResourceQuota", false)
	do("KRO writes a kubectl GroupGrant for another instance", "POST", child(groupGrant("project-acme", "kubernetes", "oidc:/projects/acme/roles/owner"), "Widget", "acme"), false, asKRO, grantsOnly, false)

	// KRO adopts nothing of a root's name: an update of a Namespace, or of
	// any child, that was not the root's, and a delete of a Namespace not
	// labelled as the root's, are refused.
	const notApplied = "does not carry the applyset.kubernetes.io/part-of label"
	s.create(namespace("taken", ""))
	adopt := child(namespace("taken", "taken"), projectRootKind, "taken")
	meta(adopt)["resourceVersion"] = meta(s.get(namespace("taken", "")))["resourceVersion"]
	do("KRO adopts a Namespace of a root's name made by hand", "PUT", adopt, true, asKRO, notApplied, false)
	// Another instance's Namespace of the same name and ApplySet, such as
	// an App's: only this guard tells the two apart.
	s.create(child(namespace("shared", ""), "Widget", "shared"))
	adopt = child(namespace("shared", "shared"), projectRootKind, "shared")
	meta(adopt)["resourceVersion"] = meta(s.get(namespace("shared", "")))["resourceVersion"]
	do("KRO adopts another instance's Namespace of a root's name", "PUT", adopt, true, asKRO, children, false)
	unlabelled := child(namespace("foreign", ""), projectRootKind, "foreign")
	s.create(unlabelled)
	do("KRO deletes a Namespace of a root's name not labelled as its", "DELETE", unlabelled, true, asKRO, children, false)
	do("KRO deletes a root's own Namespace", "DELETE", ofRoot(namespace("acme", "acme")), true, asKRO, "", false)
	plainCM := configMap("acme", "adopted")
	s.create(plainCM)
	do("KRO adopts a ConfigMap in a root's namespace", "PUT", ofRoot(s.get(plainCM)), true, asKRO, notApplied, false)
	// The owner group's Group, as the root renders it, but another
	// instance's of the same ApplySet: refused only for that.
	otherGroup := child(kc("Group", "acme-roles-owner"), "Widget", "acme")
	s.create(otherGroup)
	do("KRO adopts another instance's Group of a root's name", "PUT", ofRoot(s.get(otherGroup)), true, asKRO, children, false)

	// The one adoption: a namespace the platform broker marked, which the
	// policy holos-broker-adopt-label lets the broker alone do
	// (TestHolosBrokerRights), by the root of its name, and what is in it by
	// that root or the namespace's HolosAgent.
	marked := namespace("hand", "")
	setLabel(marked, adoptLabel, "hand")
	s.create(marked)
	wrong := namespace("hand2", "")
	setLabel(wrong, adoptLabel, "hand")
	s.create(wrong)
	// taking is the live object o as KRO applies it for instance name of
	// kind.
	taking := func(o map[string]any, kind, name string) map[string]any { return child(s.get(o), kind, name) }
	inHand := func(o map[string]any) map[string]any {
		o = copyObject(o)
		meta(o)["namespace"] = "hand"
		return o
	}
	// What the person has in the namespace before the hand over.
	handOwners := roleBinding("hand-owners", "admin", "oidc:/projects/hand/roles/owner")
	handAgent := inHand(roleBinding("holos-agent", "admin", "x"))
	handAgent["subjects"] = []any{map[string]any{"kind": "ServiceAccount", "name": "holos-agent", "namespace": "hand"}}
	for _, o := range []map[string]any{
		configMap("hand", "project"), configMap("hand", "other"), inHand(handOwners), handAgent,
		clusterRole("project-root-hand-writes-identity"),
	} {
		s.create(o)
	}
	takeNS := func(name, kind string) map[string]any {
		o := taking(namespace(name, ""), kind, name)
		setLabel(o, projectRootLabel, name)
		return o
	}
	do("another kind of instance takes over a marked Namespace", "PUT", takeNS("hand", "Widget"), true, asKRO, notApplied, false)
	do("a root takes over a Namespace marked with another name", "PUT", takeNS("hand2", projectRootKind), true, asKRO, notApplied, false)
	unmarked := takeNS("hand", projectRootKind)
	setLabel(unmarked, projectRootLabel, "other")
	do("a root takes over a marked Namespace without its own label", "PUT", unmarked, true, asKRO, children, false)
	do("a root takes over a marked Namespace", "PUT", takeNS("hand", projectRootKind), true, asKRO, "", true)

	do("a root takes over the ConfigMap project of its adopted namespace", "PUT", taking(configMap("hand", "project"), projectRootKind, "hand"), true, asKRO, "", false)
	do("a root takes over the owners' RoleBinding of its adopted namespace", "PUT", taking(inHand(handOwners), projectRootKind, "hand"), true, asKRO, "", false)
	do("a root takes over an object of its adopted namespace that is no child of a root", "PUT", taking(configMap("hand", "other"), projectRootKind, "hand"), true, asKRO, children, false)
	do("another root takes over an object of an adopted namespace", "PUT", taking(configMap("hand", "project"), projectRootKind, "acme"), true, asKRO, notApplied, false)
	do("another kind of instance takes over an object of an adopted namespace", "PUT", taking(configMap("hand", "project"), "Widget", "hand"), true, asKRO, notApplied, false)
	do("a root takes over a ClusterRole for its adopted namespace", "PUT", taking(clusterRole("project-root-hand-writes-identity"), projectRootKind, "hand"), true, asKRO, notApplied, false)
	ofAgent := func(o map[string]any, ns string) map[string]any {
		o = taking(o, "HolosAgent", "holos-agent")
		setLabel(o, "kro.run/instance-namespace", ns)
		return o
	}
	do("the HolosAgent of an adopted namespace takes over the agent's RoleBinding", "PUT", ofAgent(handAgent, "hand"), true, asKRO, "", false)
	do("a HolosAgent takes over a RoleBinding that is not the agent's", "PUT", ofAgent(inHand(handOwners), "hand"), true, asKRO, "the children of a HolosAgent are", false)
	do("the HolosAgent of another namespace takes over the agent's RoleBinding", "PUT", ofAgent(handAgent, "acme"), true, asKRO, notApplied, false)
	plainAgent := copyObject(handAgent)
	meta(plainAgent)["namespace"] = "acme"
	plainAgent["subjects"] = []any{map[string]any{"kind": "ServiceAccount", "name": "holos-agent", "namespace": "acme"}}
	s.create(plainAgent)
	do("the HolosAgent of a namespace never marked takes over a RoleBinding", "PUT", ofAgent(plainAgent, "acme"), true, asKRO, notApplied, false)

	// The ConfigMap project in a root's namespace is KRO's alone.
	do("KRO writes the ConfigMap project", "POST", ofRoot(configMap("acme", "project")), false, asKRO, "", true)
	project := s.get(configMap("acme", "project"))
	project["data"] = map[string]any{"owners": "bob@example.com"}
	do("an owner changes the ConfigMap project in a root's namespace", "PUT", project, true, annOwner, "update", false)
	do("an owner deletes the ConfigMap project in a root's namespace", "DELETE", project, true, annOwner, "delete", false)
	do("KRO changes the ConfigMap project", "PUT", project, true, asKRO, "", false)
	do("an owner writes the ConfigMap project in a root's namespace", "POST", configMap("acme", "other-project"), false, annOwner, "", false)
	do("an owner writes another ConfigMap in a root's namespace", "POST", configMap("acme", "other"), false, annOwner, "", false)
	// The namespace controller deletes every ConfigMap of a root's
	// namespace at once when the namespace goes, with no name: the guard
	// admits it, or the namespace stays Terminating, and refuses the same
	// delete by an owner, which would take the ConfigMap project with it.
	if code, msg := s.call("DELETE", "/api/v1/namespaces/acme/configmaps", nil, &nsController, true); code != 200 {
		t.Errorf("the namespace controller deletes every ConfigMap of a root's namespace: %d %s; want admitted", code, msg)
	}
	if code, msg := s.call("DELETE", "/api/v1/namespaces/acme/configmaps", nil, &annOwner, true); code != 403 || !strings.Contains(msg, "ConfigMap project") && !strings.Contains(msg, "project-root-configmap-guard") {
		t.Errorf("an owner deletes every ConfigMap of a root's namespace: %d %s; want the ConfigMap project refused", code, msg)
	}
	do("anyone writes the ConfigMap project in a namespace with no root", "POST", configMap("plain", "project"), false, bob, "", false)

	// The fallback, on a cluster with no constrained impersonation: the
	// broker creates a root as itself, for the person it names created-for,
	// its first owner. Turned on here by the policy's own switch.
	writers := map[string]any{"apiVersion": "admissionregistration.k8s.io/v1", "kind": "ValidatingAdmissionPolicy", "metadata": map[string]any{"name": "project-root-writers"}}
	vap := s.get(writers)
	for _, v := range vap["spec"].(map[string]any)["variables"].([]any) {
		if v.(map[string]any)["name"] == "fallback" {
			v.(map[string]any)["expression"] = "true"
		}
	}
	if code, msg := s.call("PUT", objectPath(vap, true), vap, nil, false); code != 200 {
		t.Fatalf("turn the fallback on: %d %s", code, msg)
	}
	waitFor(t, "the fallback to hold", func() bool {
		o := createdFor(root("fallback", "bob@example.com"), "bob@example.com")
		code, _ := s.call("POST", objectPath(o, false), o, &broker, true)
		return code == 201
	})
	do("the broker creates a root without saying for whom", "POST", root("fallback", "bob@example.com"), false, broker, "Only a person in the group", false)
	do("the broker creates a root for another than its first owner", "POST", createdFor(root("fallback", "bob@example.com"), "ann@example.com"), false, broker, "Only a person in the group | names the first owner", false)
	do("another account creates a root for a person", "POST", createdFor(root("fallback", "bob@example.com"), "bob@example.com"), false, bob, "Only a person in the group", false)
	vap = s.get(writers)
	for _, v := range vap["spec"].(map[string]any)["variables"].([]any) {
		if v.(map[string]any)["name"] == "fallback" {
			v.(map[string]any)["expression"] = "false"
		}
	}
	if code, msg := s.call("PUT", objectPath(vap, true), vap, nil, false); code != 200 {
		t.Fatalf("turn the fallback off: %d %s", code, msg)
	}

	// Pairing: in a root's namespace a person writes a contract kind only
	// as an owner the ConfigMap project lists, which says ann@example.com.
	agentCRD := kindCRD("HolosAgent", "holosagents")
	meta(agentCRD)["name"] = "holosagents." + projectRootGroup
	agentCRD["spec"].(map[string]any)["group"] = projectRootGroup
	agentCRD["spec"].(map[string]any)["scope"] = "Namespaced"
	s.create(agentCRD)
	waitFor(t, "the HolosAgent kind to be served", func() bool {
		code, _ := s.call("GET", "/apis/"+projectRootGroup+"/v1alpha1/holosagents", nil, nil, false)
		return code == 200
	})
	agent := func(ns, name string) map[string]any {
		return map[string]any{
			"apiVersion": projectRootGroup + "/v1alpha1", "kind": "HolosAgent",
			"metadata": map[string]any{"name": name, "namespace": ns}, "spec": map[string]any{},
		}
	}
	waitFor(t, "project-root-pairing to hold", func() bool {
		o := agent("acme", "holos-agent")
		code, msg := s.call("POST", objectPath(o, false), o, &bob, true)
		return code == 403 && strings.Contains(msg, "'project-root-pairing'")
	})
	twoProjects := identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/other/roles/owner", "oidc:/projects/acme/roles/owner", "system:authenticated"}}
	annViewer := identity{user: "oidc:ann@example.com", groups: []string{"system:authenticated"}}
	do("an owner writes a contract kind in their root's namespace", "POST", agent("acme", "holos-agent"), false, annOwner, "", false)
	do("an owner of two projects writes in one of them", "POST", agent("acme", "holos-agent"), false, twoProjects, "", false)
	do("an owner named without the owner group writes", "POST", agent("acme", "holos-agent"), false, annViewer, "", false)
	do("another person writes a contract kind in a root's namespace", "POST", agent("acme", "holos-agent"), false, bob, "pairing: oidc:bob@example.com is not an owner of project acme", false)
	bobAsOwner := identity{user: "oidc:bob@example.com", groups: []string{"oidc:/projects/acme/roles/owner", "system:authenticated"}}
	do("another person named with the owner group writes", "POST", agent("acme", "holos-agent"), false, bobAsOwner, "pairing:", false)
	do("a site owner writes a contract kind in a root's namespace", "POST", agent("acme", "holos-agent"), false, siteOwner, "", false)
	do("KRO writes a contract kind in a root's namespace", "POST", agent("acme", "holos-agent"), false, asKRO, "", false)
	do("a person writes a contract kind in a namespace with no root", "POST", agent("plain", "holos-agent"), false, bob, "", false)

	// Git: Argo CD writes a contract kind marked for git in a root's
	// namespace, and nothing else there.
	const gitGuard = "is in Namespace acme, which belongs to ProjectRoot acme"
	secret := map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "from-git", "namespace": "acme"}}
	waitFor(t, "kro-argocd-namespace-guard to hold", func() bool {
		o := secret
		code, msg := s.call("POST", objectPath(o, false), o, &asArgoCD, true)
		return code == 403 && strings.Contains(msg, "'kro-argocd-namespace-guard'")
	})
	do("Argo CD writes a contract kind in a root's namespace", "POST", agent("acme", "holos-agent"), false, asArgoCD, "", false)
	deployment := func(ns string) map[string]any {
		labels := map[string]any{"app.kubernetes.io/name": "web"}
		return map[string]any{
			"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": ns, "labels": labels},
			"spec": map[string]any{"selector": map[string]any{"matchLabels": labels}, "template": map[string]any{
				"metadata": map[string]any{"labels": labels},
				"spec":     map[string]any{"containers": []any{map[string]any{"name": "web", "image": "ghcr.io/holos-run/web"}}},
			}},
		}
	}
	do("Argo CD writes a Deployment in a root's namespace", "POST", deployment("acme"), false, asArgoCD, "", false)
	do("Argo CD writes a ConfigMap in a root's namespace", "POST", configMap("acme", "from-git"), false, asArgoCD, "", false)
	do("Argo CD writes a Secret in a root's namespace", "POST", secret, false, asArgoCD, gitGuard, false)
	do("Argo CD writes a RoleBinding in a root's namespace", "POST", roleBinding("from-git", "admin", "oidc:/projects/other/roles/owner"), false, asArgoCD, gitGuard, false)
	application := func(ns string, change func(o, spec map[string]any)) map[string]any {
		o := map[string]any{
			"apiVersion": "argoproj.io/v1alpha1", "kind": "Application",
			"metadata": map[string]any{"name": "resources", "namespace": ns},
			"spec": map[string]any{
				"project":     "project-" + ns,
				"destination": map[string]any{"server": "https://kubernetes.default.svc", "namespace": ns},
				"source": map[string]any{
					"repoURL": "https://github.com/holos-run/example", "targetRevision": "main", "path": "acme",
					"directory": map[string]any{"recurse": true},
				},
				"syncPolicy": map[string]any{"automated": map[string]any{"selfHeal": true}, "syncOptions": []any{"ServerSideApply=true"}},
			},
		}
		if change != nil {
			change(o, o["spec"].(map[string]any))
		}
		return o
	}
	source := func(k string, v any) func(o, spec map[string]any) {
		return func(_, spec map[string]any) {
			src := spec["source"].(map[string]any)
			if v == nil {
				delete(src, k)
				return
			}
			src[k] = v
		}
	}
	// Where two policies refuse one write, the API server answers with either
	// one's message. So the probe is a write that one policy refuses, and a
	// case that both refuse names both messages.
	finalizer := func(o, _ map[string]any) { meta(o)["finalizers"] = []any{"resources-finalizer.argocd.argoproj.io"} }
	waitFor(t, "project-root-applications to hold", func() bool {
		o := application("acme", finalizer)
		code, msg := s.call("POST", objectPath(o, false), o, &annOwner, true)
		return code == 403 && strings.Contains(msg, "'project-root-applications'")
	})
	waitFor(t, "trusted-application-sources to hold", func() bool {
		o := application("argocd", nil)
		code, msg := s.call("POST", objectPath(o, false), o, &annOwner, true)
		return code == 403 && strings.Contains(msg, "'trusted-application-sources'")
	})
	do("an Application of a git repository in Argo CD's namespace", "POST", application("argocd", nil), false, annOwner, "every source must be oci://", false)
	do("an Application of a root's AppProject in Argo CD's namespace", "POST", application("argocd", func(_, spec map[string]any) { spec["project"] = "project-acme" }), false, annOwner, "every source must be oci://", false)
	do("an Application in a namespace with no root", "POST", application("plain", nil), false, annOwner, "is not in the namespace of a project | every source must be oci://", false)
	for _, c := range []struct {
		name, refuse string
		change       func(o, spec map[string]any)
	}{
		{"of the platform's AppProject", "must be in the AppProject project-acme | every source must be oci://", func(_, spec map[string]any) { spec["project"] = "platform" }},
		{"of another root's AppProject", "must be in the AppProject project-acme | every source must be oci://", func(_, spec map[string]any) { spec["project"] = "project-other" }},
		{"into another namespace", "must have the destination", func(_, spec map[string]any) { spec["destination"].(map[string]any)["namespace"] = "other" }},
		{"of an OCI artifact", "every source must be a git repository", source("repoURL", "oci://quay.example/x/y")},
		{"that Argo CD may render with Kustomize or Helm", "every source must be a git repository", source("directory", nil)},
		{"with Kustomize", "every source must be a git repository | syncs its directory as it is", source("kustomize", map[string]any{"namePrefix": "x-"})},
		{"with Helm", "every source must be a git repository | syncs its directory as it is", source("helm", map[string]any{"releaseName": "x"})},
		{"that creates its Namespace", "may not create or label a Namespace", func(_, spec map[string]any) {
			spec["syncPolicy"].(map[string]any)["syncOptions"] = []any{"CreateNamespace=true"}
		}},
		{"with a finalizer", "may have no finalizer", finalizer},
		{"with local manifests", "may not carry manifests", func(o, _ map[string]any) {
			o["operation"] = map[string]any{"sync": map[string]any{"manifests": []any{"{}"}}}
		}},
	} {
		do("an owner writes an Application "+c.name, "POST", application("acme", c.change), false, annOwner, c.refuse, false)
	}
	do("an owner writes an Application of their repository", "POST", application("acme", nil), false, annOwner, "", true)
	// A project claimed in git has the label of its name, and no root.
	inGit := namespace("in-git", "")
	setLabel(inGit, "holos.run/project", "in-git")
	s.create(inGit)
	do("an owner of a project claimed in git writes an Application", "POST", application("in-git", nil), false, annOwner, "", false)
	do("an owner of a project claimed in git writes one of the claim's own AppProject", "POST", application("in-git", func(_, spec map[string]any) { spec["project"] = "in-git" }), false, annOwner, "must be in the AppProject project-in-git | every source must be oci://", false)
	other := namespace("labelled", "")
	setLabel(other, "holos.run/project", "in-git")
	s.create(other)
	do("an Application in a namespace with another project's label", "POST", application("labelled", nil), false, annOwner, "is not in the namespace of a project | every source must be oci://", false)
	syncing := s.get(application("acme", nil))
	syncing["operation"] = map[string]any{"sync": map[string]any{"revision": "0123456789abcdef0123456789abcdef01234567"}}
	do("Argo CD starts a sync of an owner's Application at a commit", "PUT", syncing, true, asArgoCD, "", false)
	do("Argo CD deletes an owner's Application", "DELETE", application("acme", nil), true, asArgoCD, gitGuard, false)
	do("Argo CD creates an Application in a root's namespace", "POST", application("acme", func(o, _ map[string]any) { meta(o)["name"] = "other" }), false, asArgoCD, gitGuard, false)

	// KRO writes the AppProject again and leaves the addresses that
	// capabilities-repositories wrote, or takes them out, and adds none.
	appProject := func(repos ...any) map[string]any {
		o := ofRoot(rendered("appProject"))
		if repos != nil {
			o["spec"].(map[string]any)["sourceRepos"] = repos
		}
		return o
	}
	s.create(appProject("https://github.com/example/app"))
	again := func(repos ...any) map[string]any {
		o := appProject(repos...)
		meta(o)["resourceVersion"] = meta(s.get(o))["resourceVersion"]
		return o
	}
	do("KRO updates a root's AppProject and leaves its repositories", "PUT", again("https://github.com/example/app"), true, asKRO, "", false)
	do("KRO updates a root's AppProject and takes its repositories out", "PUT", again(), true, asKRO, "", false)
	do("KRO updates a root's AppProject with one more repository", "PUT", again("https://github.com/example/app", "https://github.com/example/two"), true, asKRO, children, false)

	// Once the root is released, Argo CD makes nothing in its namespace,
	// and still may in another root's.
	do("the broker releases acme", "PUT", release(map[string]any{"releasedAt": "2026-12-20T12:00:00Z", "releasedBy": "ann@example.com", "deleteAt": "2026-12-20T13:00:00Z"}), true, broker, "", true)
	waitFor(t, "project-root-git-writes to hold", func() bool {
		o := agent("acme", "holos-agent")
		code, msg := s.call("POST", objectPath(o, false), o, &asArgoCD, true)
		return code == 403 && strings.Contains(msg, "the project acme is released")
	})
	do("Argo CD writes a Deployment in a released root's namespace", "POST", deployment("acme"), false, asArgoCD, "the project acme is released", false)
	do("KRO writes a contract kind in a released root's namespace", "POST", agent("acme", "holos-agent"), false, asKRO, "", false)
	restored := acme()
	for _, k := range []string{"releasedAt", "releasedBy", "deleteAt"} {
		delete(restored["spec"].(map[string]any), k)
	}
	do("the broker restores acme", "PUT", restored, true, broker, "", true)
	waitFor(t, "Argo CD to write in the restored root's namespace", func() bool {
		o := agent("acme", "holos-agent")
		code, _ := s.call("POST", objectPath(o, false), o, &asArgoCD, true)
		return code == 201
	})
	s.create(namespace("noproject", "noproject"))
	do("an owner writes where the ConfigMap project is missing", "POST", agent("noproject", "holos-agent"), false, annOwner, "project-root-pairing", false)
	// A delete is paired too, but passes where the ConfigMap is missing:
	// the namespace controller empties a deleted root's namespace, whose
	// ConfigMap may go first.
	s.create(agent("acme", "holos-agent"))
	do("an owner deletes a contract object in their root's namespace", "DELETE", agent("acme", "holos-agent"), true, annOwner, "", false)
	do("another person deletes a contract object in a root's namespace", "DELETE", agent("acme", "holos-agent"), true, bob, "pairing:", false)
	do("an owner deletes it for real", "DELETE", agent("acme", "holos-agent"), true, annOwner, "", true)
	// KRO takes its finalizer off an instance whose namespace has lost its
	// ConfigMap project, as the namespace is deleted.
	do("KRO writes goingaway's Namespace", "POST", child(namespace("goingaway", "goingaway"), projectRootKind, "goingaway"), false, asKRO, "", true)
	if code, msg := s.call("POST", objectPath(child(configMap("goingaway", "project"), projectRootKind, "goingaway"), false), child(configMap("goingaway", "project"), projectRootKind, "goingaway"), &asKRO, false); code != 201 {
		t.Fatalf("KRO writes the ConfigMap project of goingaway: %d %s", code, msg)
	}
	s.create(agent("goingaway", "holos-agent"))
	if code, msg := s.call("DELETE", objectPath(configMap("goingaway", "project"), true), nil, &asKRO, false); code != 200 {
		t.Fatalf("KRO deletes the ConfigMap project of goingaway: %d %s", code, msg)
	}
	unfinalized := s.get(agent("goingaway", "holos-agent"))
	setLabel(unfinalized, "example.com/x", "y")
	do("KRO updates an instance whose namespace lost its ConfigMap project", "PUT", unfinalized, true, asKRO, "", false)
	do("a person updates an instance whose namespace lost its ConfigMap project", "PUT", unfinalized, true, annOwner, "", false)
	do("a person creates an instance where the ConfigMap project is missing", "POST", agent("goingaway", "other"), false, annOwner, "project-root-pairing", false)
	if code, msg := s.call("DELETE", "/apis/"+projectRootGroup+"/v1alpha1/namespaces/noproject/holosagents", nil, &nsController, true); code != 200 {
		t.Errorf("the namespace controller deletes every contract object where the ConfigMap project is missing: %d %s", code, msg)
	}

	// Released: the namespace of a released root, whose label KRO changes,
	// and a RoleBinding made by hand that gives a person admin there, as
	// everyone has here.
	releasedNS := func(value string) map[string]any {
		o := child(namespace("letgo", "letgo"), projectRootKind, "letgo")
		setLabel(o, releasedLabel, value)
		return o
	}
	setReleased := func(value string) {
		t.Helper()
		o := releasedNS(value)
		meta(o)["resourceVersion"] = meta(s.get(o))["resourceVersion"]
		do("KRO labels a root's Namespace released="+value, "PUT", o, true, asKRO, "", true)
	}
	account := func(ns, name, pod string) identity {
		id := identity{user: "system:serviceaccount:" + ns + ":" + name, groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + ns, "system:authenticated"}}
		if pod != "" {
			id.extra = map[string]string{"authentication.kubernetes.io/pod-name": pod}
		}
		return id
	}
	const locked = "released: project letgo is released"
	do("KRO writes letgo's Namespace", "POST", releasedNS("false"), false, asKRO, "", true)
	do("a person writes in the namespace of a root that is not released", "POST", configMap("letgo", "kept"), false, bob, "", true)
	do("a token with no pod writes in the namespace of a root that is not released", "POST", configMap("letgo", "x"), false, account("letgo", "ci", ""), "", false)
	s.create(map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": map[string]any{"name": "ci", "namespace": "letgo"}})
	setReleased("true")
	waitFor(t, "project-root-released to hold", func() bool {
		o := configMap("letgo", "x")
		code, msg := s.call("POST", objectPath(o, false), o, &bob, true)
		return code == 403 && strings.Contains(msg, "'project-root-released'")
	})
	kept := s.get(configMap("letgo", "kept"))
	kept["data"] = map[string]any{"a": "b"}
	do("a person updates an object of a released project", "PUT", kept, true, bob, locked, false)
	do("a person deletes an object of a released project", "DELETE", kept, true, bob, locked, false)
	do("a person who was its owner writes in a released project", "POST", configMap("letgo", "x"), false, annOwner, locked, false)
	do("a person binds a role in a released project", "POST", map[string]any{
		"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "RoleBinding",
		"metadata": map[string]any{"name": "mine", "namespace": "letgo"},
		"roleRef":  map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "ClusterRole", "name": "admin"},
		"subjects": []any{map[string]any{"apiGroup": "rbac.authorization.k8s.io", "kind": "User", "name": bob.user}},
	}, false, bob, locked, false)
	if code, msg := s.call("DELETE", "/api/v1/namespaces/letgo/configmaps", nil, &bob, true); code != 403 {
		t.Errorf("a person deletes every ConfigMap of a released project: %d %s; want refused", code, msg)
	}
	exec := "/api/v1/namespaces/letgo/pods/web/exec?command=sh"
	if code, msg := s.call("POST", exec, nil, &bob, false); code != 403 || !strings.Contains(msg, locked) {
		t.Errorf("a person runs exec in a released project: %d %s; want refused by project-root-released", code, msg)
	}
	if code, msg := s.call("POST", exec, nil, &siteOwner, false); code != 404 {
		t.Errorf("a site owner runs exec in a released project: %d %s; want past admission, and no such pod", code, msg)
	}
	token := map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenRequest", "spec": map[string]any{"audiences": []any{"x"}}}
	if code, msg := s.call("POST", "/api/v1/namespaces/letgo/serviceaccounts/ci/token", token, &bob, false); code != 403 || !strings.Contains(msg, locked) {
		t.Errorf("a person asks for a ServiceAccount's token in a released project: %d %s; want refused by project-root-released", code, msg)
	}
	if code, msg := s.call("GET", "/api/v1/namespaces/letgo/configmaps/kept", nil, &bob, false); code != 200 {
		t.Errorf("a person reads in a released project: %d %s; admission never sees a read", code, msg)
	}
	for _, c := range []struct {
		name   string
		id     identity
		refuse string
	}{
		{"a token of its ServiceAccount with no pod", account("letgo", "ci", ""), locked},
		{"a workload of its own", account("letgo", "web", "web-0"), ""},
		{"a workload of another project", account("acme", "ci", "ci-0"), locked},
		{"a platform controller", asController, ""},
		{"the platform broker", broker, ""},
		{"a controller of the control plane", nsController, ""},
		{"a node", identity{user: "system:node:worker-1", groups: []string{"system:nodes", "system:authenticated"}}, ""},
		{"a site owner", siteOwner, ""},
	} {
		do(c.name+" writes in a released project", "POST", configMap("letgo", "x"), false, c.id, c.refuse, false)
	}
	do("KRO writes in a released project", "POST", child(configMap("letgo", "project"), projectRootKind, "letgo"), false, asKRO, "", false)
	do("a person writes in another root's namespace meanwhile", "POST", configMap("acme", "x"), false, bob, "", false)
	do("a person writes a cluster-scoped object meanwhile", "POST", namespace("elsewhere", ""), false, bob, "", false)
	// Claimed again: what the person had works as before.
	setReleased("false")
	waitFor(t, "project-root-released to let go", func() bool {
		o := configMap("letgo", "x")
		code, _ := s.call("POST", objectPath(o, false), o, &bob, true)
		return code == 201
	})

	// Binding: a request with the delegated writes' extras is for the one
	// object they name.
	record := func(project, kind, name, id string) map[string]string {
		x := map[string]string{
			"delegated.holos.run/project": project, "delegated.holos.run/kind": kind,
			"delegated.holos.run/name": name, "delegated.holos.run/request-id": id,
		}
		for k, v := range x {
			if v == "" {
				delete(x, k)
			}
		}
		return x
	}
	delegated := func(x map[string]string) identity {
		return identity{user: "oidc:ann@example.com", groups: []string{"oidc:/projects/acme/roles/owner", "system:authenticated"}, extra: x}
	}
	const rid = "6571f678-b799-4a9d-8b70-fe727403bb5e"
	do("a delegated write of the object its record names", "POST", agent("acme", "holos-agent"), false, delegated(record("acme", "HolosAgent", "holos-agent", rid)), "", false)
	do("a delegated write of another name", "POST", agent("acme", "other"), false, delegated(record("acme", "HolosAgent", "holos-agent", rid)), "binding: the record of request "+rid+" is for HolosAgent acme/holos-agent, not HolosAgent acme/other.", false)
	do("a delegated write of another kind", "POST", agent("acme", "holos-agent"), false, delegated(record("acme", "WorkerDeployment", "holos-agent", rid)), "binding:", false)
	do("a delegated write in another project's namespace", "POST", agent("acme", "holos-agent"), false, delegated(record("other", "HolosAgent", "holos-agent", rid)), "binding:", false)
	do("a delegated write with no request id", "POST", agent("acme", "holos-agent"), false, delegated(record("acme", "HolosAgent", "holos-agent", "")), "binding:", false)
	do("a delegated write with the request id alone", "POST", agent("acme", "holos-agent"), false, delegated(record("", "", "", rid)), "binding:", false)
	// A first write is for the root of its project's name.
	firstWrite := func(x map[string]string) identity {
		return identity{user: "oidc:ann@example.com", groups: []string{claimersGroup, "system:authenticated"}, extra: x}
	}
	do("a first write of the root its record names", "POST", root("newproj", "ann@example.com"), false, firstWrite(record("newproj", projectRootKind, "newproj", rid)), "", false)
	do("a first write of another root", "POST", root("other", "ann@example.com"), false, firstWrite(record("newproj", projectRootKind, "newproj", rid)), "binding: the record of request "+rid+" is for ProjectRoot newproj, not ProjectRoot other.", false)
	do("a first write whose project is not the root's name", "POST", root("newproj", "ann@example.com"), false, firstWrite(record("other", projectRootKind, "newproj", rid)), "binding:", false)
}
