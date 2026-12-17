package holos

import (
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
)

// console-agent is the Holos Console agent's kind, ConsoleAgent
// (ConsoleAgent, components/console-agent.cue): the ResourceGraphDefinition
// of a release of holos-run/console-agent, from which KRO generates the
// kind's CRD and expands each instance into the agent, in the instance's
// namespace; and everything that lets KRO expand it and holds what it
// writes:
//
//   - KRO's access to the kind and its status, and to the children's
//     kinds, ClusterRoles that aggregate into KRO's own (components/kro),
//     and bind on the agent's Role by name, which the agent's RoleBinding
//     needs: the Role reads Stacks, which KRO does not hold;
//   - the write guard of the children, KRO.app.guard.consoleAgent: one
//     policy that holds each child KRO writes for a ConsoleAgent to the
//     kind and name the definition renders, in the instance's own
//     namespace, the Role to the definition's rules and the RoleBinding to
//     the agent's ServiceAccount, and one that refuses any other
//     instance's child of a kind only compositions' children may be;
//   - the roles that let a claim's owners and editors write a
//     ConsoleAgent with kubectl, and its viewers read one, as they may
//     through the claim's own manifests;
//   - the role that lets a claim's owners and editors read the Holos API's
//     Stacks in the claim's namespace, so an owner may make the agent's
//     Role, as kubectl apply -n of the release's console-agent.yaml does.
//
// The definition is vendored, unmodified, in vendor/<release>/ by vendor.sh,
// for the release the cluster pins (pins.consoleAgent):
//
//	0.4.0/console-agent-rgd.yaml sha256:8ce043a80a513dd5f0d3d394926359d5018fd3febb9a290e8ddddd674fa01e83
//
// v0.4.0 attaches console-agent-rgd.yaml, which its release renders from
// its console-agent.yaml with scripts/render-rgd and checks with
// scripts/check-rgd, and vendor.sh downloads it. It runs v0.4.0's image, by
// the digest v0.4.0's console-agent.yaml pins.
//
// The definition's templates are the objects of the release's
// console-agent.yaml, unchanged, and none reads the instance, which has no
// spec (check-rgd). So a ConsoleAgent decides only that the agent runs in
// its namespace, and the agent is the one kubectl apply -n of the release
// installs: the agent writes its key Secret alone, as before.
//
// The key Secret: KRO 0.10 applies each child with server-side apply under
// its own field manager, with force. The Secret's template has no data, so
// KRO owns no data, and a later apply leaves the key the agent writes with
// update, under the agent's own field manager. Argo CD syncs the ConsoleAgent
// alone and never sees the Secret, so its Application needs no
// ignoreDifferences.

let CA = ConsoleAgent

// Vendored is the pinned release's definition, its one document.
let Vendored = [for D in yaml.UnmarshalStream(_consoleAgentRGDs["vendor/\(CA.release)/console-agent-rgd.yaml"]) if D != null {D}][0]
let Resources = Vendored.spec.resources

// Templates are the definition's templates by resource id.
let Templates = {for R in Resources {(R.id): R.template}}

// Problems are what the vendored definition says that the guard is not
// written for: a child that is not one of ConsoleAgent.children, by id,
// kind and name, a child missing, a template that names a namespace, a kind
// that is not ConsoleAgent's, a resource field other than id, template and
// readyWhen, a template with a ${ expression, a container or init
// container whose image is not pinned by digest, an ephemeral container, or
// a pod that does not run as the agent's ServiceAccount. The tasks are
// refused while there is one.
//
// A template with no expression is the same object for every instance, so
// the guard's match by kind and name holds all of it; the expressions of
// readyWhen and the schema's status only read the children.
let Problems = list.Concat([
	[for ID, T in Templates if CA.children[ID] == _|_ {"the definition of release \(CA.release) has a child \(ID), which ConsoleAgent.children does not name"}],
	[for ID, C in CA.children if Templates[ID] == _|_ {"the definition of release \(CA.release) has no child \(ID)"}],
	[for ID, T in Templates if CA.children[ID] != _|_ if T.kind != CA.children[ID].kind || T.metadata.name != CA.children[ID].name {"the definition of release \(CA.release) renders \(ID) as \(T.kind) \(T.metadata.name), not \(CA.children[ID].kind) \(CA.children[ID].name)"}],
	[for ID, T in Templates if T.metadata.namespace != _|_ {"the definition of release \(CA.release) names a namespace for \(ID); a ConsoleAgent's children are in its own"}],
	[for F, V in {group: CA.group, kind: CA.kind, apiVersion: CA.version, plural: CA.plural, scope: "Namespaced"} if Vendored.spec.schema[F] != V {"the definition of release \(CA.release) has schema.\(F) \(Vendored.spec.schema[F]), not \(V)"}],
	[if Vendored.spec.schema.spec != _|_ {"the definition of release \(CA.release) gives the kind a spec, which the guard is not written for"}],
	[for R in Resources for F, _ in R if F != "id" && F != "template" && F != "readyWhen" {"the definition of release \(CA.release) gives \(R.id) the field \(F), which the guard is not written for"}],
	[for ID, T in Templates if strings.Contains(json.Marshal(T), "${") {"the definition of release \(CA.release) has an expression in the template of \(ID); a ConsoleAgent's children are the same for every instance"}],
	[if Templates.deployment != _|_ for F in ["containers", "initContainers"] for C in *Pod[F] | [] if C.image !~ "^ghcr\\.io/holos-run/console-agent@sha256:[0-9a-f]{64}$" {"the definition of release \(CA.release) runs \(C.image) in \(F), not ghcr.io/holos-run/console-agent pinned by digest"}],
	[if Templates.deployment != _|_ if Pod.ephemeralContainers != _|_ {"the definition of release \(CA.release) has ephemeral containers"}],
	[if Templates.deployment != _|_ if (*Pod.serviceAccountName | "") != CA.name {"the definition of release \(CA.release) runs the agent as ServiceAccount \(*Pod.serviceAccountName | "the default"), not \(CA.name)"}],
])

// Pod is the spec of the Deployment's pod template.
let Pod = Templates.deployment.spec.template.spec

// ByGroup are the children's resources by API group, for the roles and the
// guard; Generic those KRO.children already has, and AgentOnly the rest,
// which only a composition's children may be (KindsGuard).
let ByGroup = {for _, C in CA.children {(C.group): (C.resource): true}}
let Generic = {for C in KRO.children for RES in C.resources {(C.group): (RES): true}}
let AgentOnly = {for G, RS in ByGroup for RES, _ in RS if Generic[G][RES] == _|_ {(G): (RES): true}}

let Rules = {
	in: {[string]: {[string]: true}}
	out: [for GROUP in list.SortStrings([for G, _ in in {G}]) {
		apiGroups: [GROUP]
		apiVersions: ["*"]
		operations: ["CREATE", "UPDATE", "DELETE"]
		resources: list.SortStrings([for RES, _ in in[GROUP] {RES}])
	}]
}

// RuleFields and RoleRules are the Role's rules as one string, each rule
// its fields joined by |, the rules by ;, as RulesCEL makes of a written
// Role, so the guard compares the two.
let RuleFields = ["apiGroups", "resources", "verbs", "resourceNames", "nonResourceURLs"]
let RoleRules = strings.Join([for R in Templates.role.rules {
	strings.Join([for F in RuleFields {[if R[F] != _|_ {strings.Join(R[F], ",")}, ""][0]}], "|")
}], ";")
let RulesCEL = "object.?rules.orValue([]).map(r, " + strings.Join([for F in RuleFields {"r.?\(F).orValue([]).join(',')"}], " + '|' + ") + ").join(';')"

// What names the write the guard refuses.
let What = #"request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + variables.ns + '/' + request.name"#

// Guard is the write guard of a ConsoleAgent's children: what KRO writes
// for one is a child the definition renders, by group, resource and name,
// in the instance's own namespace, never an object another writer made,
// never one Argo CD tracks, the Role with the definition's rules, and the
// RoleBinding of that Role to the agent's ServiceAccount alone.
let Guard = {
	failurePolicy: "Fail"
	// Every resource, so a write KRO makes with a ConsoleAgent's labels of a
	// kind that is none of the children is refused by variables.match, not
	// left to the other KRO guards, which leave such writes to this one.
	matchConstraints: resourceRules: [{
		apiGroups: ["*"]
		apiVersions: ["*"]
		operations: ["CREATE", "UPDATE", "DELETE"]
		resources: ["*"]
	}]
	matchConditions: [
		{
			name:       "kro"
			expression: "request.userInfo.username == '\(KRO.username)'"
		},
		{
			name:       "console-agent-child"
			expression: KRO.app.guard.consoleAgent.child
		},
	]
	variables: [
		{name: "obj", expression: "request.operation == 'DELETE' ? oldObject : object"},
		{name: "applyset", expression: "variables.obj.metadata.?labels[?'\(KRO.applysetLabel)'].orValue('')"},
		{name: "oldApplyset", expression: "request.operation == 'CREATE' ? '' : oldObject.metadata.?labels[?'\(KRO.applysetLabel)'].orValue('')"},
		// release is KRO letting go of an orphan: an update that takes the
		// applyset label off an object that carried it.
		{name: "release", expression: "request.operation == 'UPDATE' && variables.oldApplyset != '' && variables.applyset == ''"},
		{name: "owner", expression: "variables.release ? variables.oldApplyset : variables.applyset"},
		{name: "ownerLabels", expression: "variables.release ? oldObject.metadata.?labels.orValue({}) : variables.obj.metadata.?labels.orValue({})"},
		{name: "ns", expression: "has(request.namespace) ? request.namespace : ''"},
		{name: "children", expression: json.Marshal([for _, C in CA.children {group: C.group, resource: C.resource, name: C.name}])},
		{name: "match", expression: "variables.children.exists(c, c.group == request.resource.group && c.resource == request.resource.resource && c.name == request.name)"},
	]
	validations: [
		{
			expression:        "variables.owner != ''"
			messageExpression: #"'KRO may not ' + \#(What) + ': it carries no \#(KRO.applysetLabel) label, so no ConsoleAgent owns it'"#
			reason:            "Forbidden"
		},
		// This refuses the adoption of an object of a child's name that
		// another writer made, such as the agent kubectl apply -n of the
		// release installed, and the move of a child from one ConsoleAgent
		// to another (kubernetes-sigs/kro#957).
		{
			expression:        "request.operation != 'UPDATE' || variables.release || variables.oldApplyset == variables.applyset"
			messageExpression: #"'KRO may not adopt ' + request.resource.resource + ' ' + variables.ns + '/' + request.name + ': it exists and does not carry the \#(KRO.applysetLabel) label of the ConsoleAgent that applies it'"#
			reason:            "Forbidden"
		},
		{
			expression:        "variables.ns != '' && variables.ownerLabels[?'\(KRO.instanceNamespaceLabel)'].orValue('') == variables.ns"
			messageExpression: #"'KRO may not ' + \#(What) + ': a ConsoleAgent writes in its own namespace alone'"#
			reason:            "Forbidden"
		},
		{
			expression:        "variables.match"
			messageExpression: #"'KRO may not ' + \#(What) + ': it is no child the definition of ConsoleAgent renders'"#
			reason:            "Forbidden"
		},
		{
			expression:        "!variables.obj.metadata.?annotations[?'argocd.argoproj.io/tracking-id'].hasValue()"
			messageExpression: #"'KRO may not ' + \#(What) + ': Argo CD tracks it'"#
			reason:            "Forbidden"
		},
		// KRO holds escalate, so the Role's name alone would not hold what
		// it grants.
		{
			expression: strings.Join([
				"request.operation == 'DELETE'",
				"request.resource.resource != 'roles'",
				"\(RulesCEL) == \(json.Marshal(RoleRules))",
			], " || ")
			messageExpression: #"'KRO may not ' + \#(What) + ': its rules are not the ones the definition of ConsoleAgent renders'"#
			reason:            "Forbidden"
		},
		// A subject with no namespace is in the RoleBinding's own.
		{
			expression: strings.Join([
				"request.operation == 'DELETE'",
				"request.resource.resource != 'rolebindings'",
				"(object.roleRef.kind == 'Role' && object.roleRef.name == '\(CA.name)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].name == '\(CA.name)' && object.subjects[0].?namespace.orValue(variables.ns) == variables.ns)",
			], " || ")
			messageExpression: #"'KRO may not ' + \#(What) + ': a ConsoleAgent\'s RoleBinding binds its Role \#(CA.name) to its ServiceAccount \#(CA.name) alone'"#
			reason:            "Forbidden"
		},
	]
}

// KindsGuard refuses any other instance's child of a kind only the
// compositions' children may be: KRO holds every verb on them,
// cluster-wide. A child of another guard entry's compositions, such as
// machines-api's App, is held by that entry's own guard (KRO.guards).
let KindsGuard = {
	failurePolicy: "Fail"
	matchConstraints: resourceRules: (Rules & {in: AgentOnly}).out
	matchConditions: [
		{
			name:       "kro"
			expression: "request.userInfo.username == '\(KRO.username)'"
		},
		{
			name:       "not-a-composition-child"
			expression: "!(\(strings.Join([for _, G in KRO.guards {G.child}], " || ")))"
		},
	]
	validations: [{
		expression:        "false"
		messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + (has(request.namespace) && request.namespace != '' ? request.namespace + '/' : '') + request.name + ': only the children of a composition may be of this kind'"#
		reason:            "Forbidden"
	}]
}

holos: spec: tasks: {
	if len(Problems) > 0 {"definition-check": strings.Join(Problems, "; ") + " (components/console-agent)"}
	if len(Problems) == 0 {(#ResourcesTasks & {
		resources: {
			// After the guard and the roles, which sync in the wave before.
			ResourceGraphDefinition: (CA.definition): Vendored & {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "1"
			}

			// KRO's access to the kind and its status, which it does not
			// hold in the chart's aggregation mode.
			ClusterRole: "\(KRO.release):\(CA.definition)": {
				metadata: labels: (KRO.aggregateLabel): "true"
				rules: [{
					apiGroups: [CA.group]
					resources: [CA.plural, "\(CA.plural)/status"]
					verbs: ["get", "list", "watch", "update", "patch"]
				}]
			}

			// KRO's access to the children's kinds, cluster-wide as an
			// aggregated role is: it lists and watches every ServiceAccount
			// and Deployment of the cluster, as it does every Secret. The
			// guard holds the writes.
			ClusterRole: "\(KRO.release):\(CA.definition):children": {
				metadata: labels: (KRO.aggregateLabel): "true"
				rules: [for GROUP in list.SortStrings([for G, _ in ByGroup {G}]) {
					apiGroups: [GROUP]
					resources: list.SortStrings([for RES, _ in ByGroup[GROUP] {RES}])
					verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
				}]
			}

			// bind on the agent's Role, by name: the RoleBinding grants what
			// the Role does, Stacks among it, which KRO does not hold. Its
			// escalate on Roles, to write the Role, is the kro component's
			// (kro:children:rbac). The guard holds the Role to its rules and
			// the RoleBinding to its roleRef and subject.
			ClusterRole: "\(KRO.release):\(CA.definition):bind": {
				metadata: labels: (KRO.aggregateLabel): "true"
				rules: [{
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["roles"]
					verbs: ["bind"]
					resourceNames: [CA.name]
				}]
			}

			// A claim's owners and editors may write a ConsoleAgent with
			// kubectl, as they may sync one from the claim's own manifests,
			// and its viewers read one. Nothing a ConsoleAgent says changes
			// what KRO writes, so writing one grants nothing beyond the
			// agent.
			ClusterRole: "\(CA.definition)-edit": {
				metadata: labels: {
					"rbac.authorization.k8s.io/aggregate-to-edit":  "true"
					"rbac.authorization.k8s.io/aggregate-to-admin": "true"
				}
				rules: [{
					apiGroups: [CA.group]
					resources: [CA.plural]
					verbs: ["get", "list", "watch", "create", "update", "patch", "delete", "deletecollection"]
				}]
			}
			ClusterRole: "\(CA.definition)-view": {
				metadata: labels: "rbac.authorization.k8s.io/aggregate-to-view": "true"
				rules: [{
					apiGroups: [CA.group]
					resources: [CA.plural]
					verbs: ["get", "list", "watch"]
				}]
			}

			// A claim's owners and editors read the Holos API's Stacks in
			// the claim's namespace, through the admin, edit or view they
			// hold there (#ProjectRoleAccess), so the agent's Role, which
			// reads Stacks, is theirs to grant: RBAC lets a person make a
			// Role only with rules they hold, so an owner's kubectl apply -n
			// of the release's console-agent.yaml installs the agent as a
			// ConsoleAgent does. It reads and writes nothing else: a Stack
			// changes only through the API (stacks/api, HolosAPI.roles),
			// whose writers' policy refuses anyone else. A claim's viewers
			// are bound to nothing in Kubernetes (#ProjectBoundRoles), so
			// they read stacks through the API alone, as before.
			ClusterRole: "\(CA.definition)-stacks-view": {
				metadata: labels: {
					"rbac.authorization.k8s.io/aggregate-to-view":  "true"
					"rbac.authorization.k8s.io/aggregate-to-edit":  "true"
					"rbac.authorization.k8s.io/aggregate-to-admin": "true"
				}
				rules: [{
					apiGroups: [HolosAPI.group]
					resources: ["stacks"]
					verbs: ["get", "list", "watch"]
				}]
			}

			ValidatingAdmissionPolicy: (CA.guard): spec:      Guard
			ValidatingAdmissionPolicy: (CA.kindsGuard): spec: KindsGuard
			for P in [CA.guard, CA.kindsGuard] {
				ValidatingAdmissionPolicy: (P): metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				ValidatingAdmissionPolicyBinding: (P): {
					metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
					spec: {
						policyName: P
						validationActions: ["Deny"]
					}
				}
			}
		}
	}).tasks
	}
}
