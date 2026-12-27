package holos

import (
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
)

// kro is KRO (KRO, components/kro.cue): its chart, with its CRDs, its
// controller and the ClusterRole for its own kinds in aggregation mode, and
// beside it the ClusterRoles that aggregate into that one for its children's
// kinds, and the write guard.
//
// The write guard is three ValidatingAdmissionPolicies, with no webhook,
// that hold what KRO's ServiceAccount writes. KRO 0.10 server-side applies a
// child over an object of the same name that carries no applyset label,
// adopting it, and deletes it with the instance (kubernetes-sigs/kro#957):
// the guard refuses that, and the instance reports the refusal. It matches
// the kinds of KRO.children, the CRDs and the Leases, and nothing else KRO
// writes: its own kinds, its instances and its Events pass. Two more hold
// who writes what KRO runs from, the definitions and their revisions, and
// refuse a ClusterRoleBinding to admin or edit, which KRO's bind would
// otherwise allow: kro-definition-guard and kro-cluster-binding-guard.
let K = KRO
let NS = K.namespace

// The tasks render once the cluster's providers pass apps.#Check
// (ProvidersChecked, components/providers.cue), whose platform namespaces,
// app namespace labels and guard entries the write guard reads, and once
// every enabled provider with a guard entry has its guard rendered
// (UnguardedProviders): otherwise a task whose value is a sentence,
// providers-check or guard-check, fails the render with the sentence.
holos: spec: tasks: {
	if !ProvidersChecked {"providers-check": ProvidersFailure}
	if len(UnguardedProviders) > 0 {"guard-check":
		"KRO.guard holds an entry for the provider \(strings.Join(UnguardedProviders, ", ")) whose component, which renders the entry's policies, cluster \(Cluster.name) does not name, so KRO's child guard would leave the provider's compositions' children to no guard: name the component, or take the entry out (components/kro.cue)"
	}
	if ProvidersChecked && len(UnguardedProviders) == 0 {(#HelmTasks & {
		namespace: NS
		chart: {
			name:    K.chart
			version: K.version
			release: K.release
		}
		values:    Values
		resources: _Resources

		// Argo CD neither prunes nor deletes the CRDs. Deleting
		// ResourceGraphDefinition's deletes every definition, and with it KRO
		// stops serving the finalizers of their instances, so removing or
		// renaming this component would otherwise leave every instance stuck
		// in deletion and its children orphaned.
		patches: [{
			target: {
				group: "apiextensions.k8s.io"
				kind:  "CustomResourceDefinition"
			}
			patch: yaml.Marshal({
				apiVersion: "apiextensions.k8s.io/v1"
				kind:       "CustomResourceDefinition"
				metadata: {
					name: "any"
					annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
				}
			})
		}]
	}).tasks
	}
}

let Values = {
	image: {
		repository: K.image.repository
		tag:        K.image.tag
	}

	// The chart's ClusterRole for KRO's own kinds, which aggregates every
	// ClusterRole labelled K.aggregateLabel, in place of the default's
	// every verb on every resource.
	rbac: mode: "aggregation"

	config: {
		// KRO never deletes a CRD it generated, so deleting a definition
		// leaves its kind and the instances' records (the chart's default,
		// stated).
		allowCRDDeletion: false
		// One worker for each controller (the chart's defaults, stated):
		// the probe measures the time to ACTIVE and the load at one.
		resourceGraphDefinitionConcurrentReconciles: 1
		dynamicControllerConcurrentReconciles:       1
	}
}

// Verbs is what KRO does to a child: it watches each kind it writes,
// server-side applies a child, and deletes one with its instance or when
// the definition drops it.
let Verbs = ["get", "list", "watch", "create", "update", "patch", "delete"]

_Resources: #Resources & {
	// Outside the mesh, and restricted: the chart's pod runs as a non-root
	// user with every capability dropped. KRO talks to the API server
	// alone.
	Namespace: (NS): metadata: labels: "pod-security.kubernetes.io/enforce": "restricted"

	// children is every kind of KRO.children, with the verbs a child
	// needs.
	ClusterRole: "\(K.release):children": {
		metadata: labels: (K.aggregateLabel): "true"
		rules: [for C in K.children {
			apiGroups: [C.group]
			resources: C.resources
			verbs:     Verbs
		}]
	}

	// escalate and bind are what a child Role, ClusterRole and RoleBinding
	// need beyond the verbs: escalate to write a role that grants what KRO
	// does not hold, and bind, by name, to bind the roles in
	// KRO.bindable. They are a ClusterRole of their own, so the probe can
	// show a child refused without them.
	ClusterRole: "\(K.release):children:rbac": {
		metadata: labels: (K.aggregateLabel): "true"
		rules: [
			{
				apiGroups: ["rbac.authorization.k8s.io"]
				resources: ["roles", "clusterroles"]
				verbs: ["escalate"]
			},
			{
				apiGroups: ["rbac.authorization.k8s.io"]
				resources: ["clusterroles"]
				verbs: ["bind"]
				resourceNames: K.bindable
			},
		]
	}

	// The HolosAgent kind (HolosAgent, components/holos-agent.cue), whose
	// definition KRO generates the CRD of. KRO holds no access to a kind it
	// generates in the chart's aggregation mode, so this role gives it what
	// it does to an instance: it watches the instances and writes their
	// status, and stamps its labels and finalizer.
	if HolosAgent.enabled {
		let A = HolosAgent
		ClusterRole: "\(K.release):\(A.definition)": {
			metadata: labels: (K.aggregateLabel): "true"
			rules: [{
				apiGroups: [A.group]
				resources: [A.plural, "\(A.plural)/status"]
				verbs: ["get", "list", "watch", "update", "patch"]
			}]
		}

		// A claim's owners install the agent: a role that aggregates into
		// admin alone, so its owners, and no editor or viewer, create,
		// read, change and delete a HolosAgent in their own namespace,
		// where admin is bound, and in no other. It grants no status, which
		// KRO writes.
		ClusterRole: (A.adminRole): {
			metadata: labels: "rbac.authorization.k8s.io/aggregate-to-admin": "true"
			rules: [{
				apiGroups: [A.group]
				resources: [A.plural]
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}]
		}
	}

	// The ProjectRoot kind (ProjectRoot, components/console-project-root.cue), whose
	// definition KRO generates the CRD of: KRO watches the roots and writes
	// their status, and stamps its labels and finalizer. No role aggregates
	// it into admin, edit or view: a project's owners do not write their
	// root, and project-root-writers names who does.
	if ProjectRoot.enabled {
		let PR = ProjectRoot
		ClusterRole: "\(K.release):\(PR.definition)": {
			metadata: labels: (K.aggregateLabel): "true"
			rules: [{
				apiGroups: [PR.group]
				resources: [PR.plural, "\(PR.plural)/status"]
				verbs: ["get", "list", "watch", "update", "patch"]
			}]
		}
	}

	ValidatingAdmissionPolicy: "\(K.release)-child-guard": spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [for C in K.children {
			apiGroups: [C.group]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE", "DELETE"]
			resources: C.resources
		}]
		matchConditions: [{
			name:       "kro"
			expression: "request.userInfo.username == '\(K.username)'"
		},
			// The children of each enabled provider's compositions, and
			// of the capabilities' databases and caches, are held by their
			// own guard (KRO.guard), to exactly what each
			// definition renders, and not by this one, whose namespaces and
			// labels they would fail.
			// The kinds of KRO.ownedChildren stay under this guard even
			// so, which refuses them for any instance but their own kind's,
			// but for the resources a provider's entry holds (holds), whose
			// children of its compositions its own guard matches.
			if len(K.guards) > 0 {
				name:       "not-an-app-child"
				expression: "!(\(strings.Join([for _, G in K.guards {(#LeftToGuard & {guard: G}).out}], " || ")))"
			}]
		variables: [
			// obj is the object as it is after the write, or as it was
			// before a delete.
			{
				name:       "obj"
				expression: "request.operation == 'DELETE' ? oldObject : object"
			},
			// applyset is the ApplySet ID of the instance that writes
			// the object: the label KRO puts on every child it applies.
			// On a delete it is the label of the object deleted, and
			// oldApplyset is the label before an update or a delete.
			{
				name:       "applyset"
				expression: "variables.obj.metadata.?labels[?'\(K.applysetLabel)'].orValue('')"
			},
			{
				name:       "oldApplyset"
				expression: "request.operation == 'CREATE' ? '' : oldObject.metadata.?labels[?'\(K.applysetLabel)'].orValue('')"
			},
			// release is KRO letting go of an orphan, a child whose
			// instance is deleted with the Orphan policy: an update that
			// takes the applyset label off an object that carried it
			// (ApplySet.ReleaseOrphan). Without it the deletion waits for
			// ever. owner is the instance the write is for: the one
			// released from, or the one applying.
			{
				name:       "release"
				expression: "request.operation == 'UPDATE' && variables.oldApplyset != '' && variables.applyset == ''"
			},
			{
				name:       "owner"
				expression: "variables.release ? variables.oldApplyset : variables.applyset"
			},
			// ownerLabels are the labels of the object that name the
			// instance the write is for: for a release, the old object's.
			{
				name:       "ownerLabels"
				expression: "variables.release ? oldObject.metadata.?labels.orValue({}) : variables.obj.metadata.?labels.orValue({})"
			},
			// namespaced is whether the object is in a namespace, and ns
			// the namespace. A request for a cluster-scoped object has
			// no namespace, but a Namespace's own carries its name as
			// one.
			{
				name:       "namespaced"
				expression: "has(request.namespace) && request.namespace != '' && !(request.resource.group == '' && request.resource.resource == 'namespaces')"
			},
			{
				name:       "ns"
				expression: "variables.namespaced ? request.namespace : ''"
			},
			// platform is each platform namespace and the resources a
			// child may be there (KRO.platformNamespaces).
			{
				name:       "platform"
				expression: json.Marshal(K.platformNamespaces)
			},
			// adopts is whether the update takes over an object no instance
			// owns, for a namespace the platform broker marked for adoption
			// (HolosBroker.adoptLabel, which the broker alone sets, on a
			// namespace a person made that proves it is theirs): the
			// Namespace itself, by the ProjectRoot of its name; and in it,
			// a child of that root, or of the namespace's HolosAgent. An
			// object on the whole cluster, or in a platform namespace, is
			// never taken over. What a child may be, the validations below
			// hold as for one KRO makes.
			if ProjectRoot.enabled && HolosBroker.enabled {
				let PR = ProjectRoot
				let A = HolosBroker.adoptLabel
				let L = "object.metadata.?labels"
				let Is = {
					kind:  string
					group: string
					out:   "\(L)[?'\(K.instanceKindLabel)'].orValue('') == '\(kind)' && \(L)[?'\(K.instanceGroupLabel)'].orValue('') == '\(group)'"
				}
				let OfRoot = "(\((Is & {kind: PR.kind, group: PR.group}).out) && \(L)[?'\(K.instanceNameLabel)'].orValue('') == request.namespace)"
				let OfAgent = "(\((Is & {kind: HolosAgent.kind, group: HolosAgent.group}).out) && \(L)[?'\(K.instanceNamespaceLabel)'].orValue('') == request.namespace)"
				name: "adopts"
				expression: "request.operation == 'UPDATE' && variables.oldApplyset == '' && (" + strings.Join([
					"(request.resource.group == '' && request.resource.resource == 'namespaces' && \((Is & {kind: PR.kind, group: PR.group}).out) && \(L)[?'\(K.instanceNameLabel)'].orValue('') == request.name && oldObject.metadata.?labels[?'\(A)'].orValue('') == request.name)",
					"(variables.namespaced && namespaceObject.metadata.?labels[?'\(A)'].orValue('') == request.namespace && (\(OfRoot) || \(OfAgent)))",
				], " || ") + ")"
			},
		]
		validations: [
			// Every object KRO creates, updates or deletes is an
			// instance's child: it carries the applyset label, or it
			// did, and this update releases it.
			{
				expression:        "variables.owner != ''"
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': it carries no \#(K.applysetLabel) label, so no instance of KRO owns it'"#
				reason:            "Forbidden"
			},
			// An update keeps the object in the instance's ApplySet, or
			// releases it from the one it was in: the object carried
			// the same label before. This refuses the adoption of an
			// object of a child's name that some other writer made
			// (kubernetes-sigs/kro#957), and the move of a child from
			// one instance to another. The one adoption is of what is in a
			// namespace the platform broker marked (adopts).
			{
				expression:        "request.operation != 'UPDATE' || variables.release || variables.oldApplyset == variables.applyset\(Adopts)"
				messageExpression: #"'KRO may not adopt ' + \#(What) + ': it exists and does not carry the \#(K.applysetLabel) label of the instance that applies it (kubernetes-sigs/kro#957)'"#
				reason:            "Forbidden"
			},
			// A child in a namespace is in its instance's own namespace,
			// or is of a resource its platform namespace takes: the
			// instance's own is the one a namespaced instance is in,
			// which KRO labels its children with, or a Namespace the same
			// instance made, which carries the instance's applyset label.
			// Each decides by who made the namespace, from labels only KRO
			// writes, and never by a namespace a field names.
			{
				expression: strings.Join([
					"!variables.namespaced",
					"(variables.ns in variables.platform && request.resource.resource in variables.platform[variables.ns])",
					"(!(variables.ns in variables.platform) && variables.obj.metadata.?labels[?'\(K.instanceNamespaceLabel)'].orValue('') == variables.ns)",
					"(!(variables.ns in variables.platform) && namespaceObject.metadata.?labels[?'\(K.applysetLabel)'].orValue('') == variables.owner)",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': ' + (variables.ns in variables.platform ? 'a child in the platform namespace ' + variables.ns + ' may only be one of ' + variables.platform[variables.ns].join(', ') : 'namespace ' + variables.ns + ' is not the namespace of the instance, nor one the Claim of its composition made, nor a platform namespace')"#
				reason:            "Forbidden"
			},
			// No child is tracked by Argo CD: an object Argo CD tracks is
			// Argo CD's, and a child that carried the annotation would be
			// pruned by Argo CD or fought over.
			{
				expression:        "!variables.obj.metadata.?annotations[?'argocd.argoproj.io/tracking-id'].hasValue()"
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': Argo CD tracks it'"#
				reason:            "Forbidden"
			},
			// A child of a resource of KRO.ownedChildren is a child of an
			// instance of an owning entry's instance kind, by the instance
			// labels KRO stamps after the template, which no definition can
			// set, and of one of the entry's names where it names any. One
			// validation for each resource, which admits the instances of
			// every entry that owns it.
			for _, O in OwnedResources {
				expression: "!(request.resource.group == '\(O.group)' && request.resource.resource == '\(O.resource)') || \(strings.Join([for C in O.owners {"(\((#OwnedBy & {child: C}).out))"}], " || "))"
				let Owners = strings.Join([for C in O.owners {(#OwnedBy & {child: C}).what}], ", or of ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': only the children of \#(Owners)\#([if len(O.owners) > 1 {","}, ""][0]) may be of this kind'"#
				reason:            "Forbidden"
			},
			// A HolosAgent's children are exactly what its definition
			// writes (HolosAgent, components/holos-agent.cue): its
			// ServiceAccount, StatefulSet and NetworkPolicy, which the
			// validations above hold to their name; its RoleBinding of that
			// name, which binds admin to the agent's ServiceAccount in the
			// instance's namespace alone; and its status ConfigMap; each in the
			// instance's own namespace, never a platform namespace. No other
			// kind, and no other name.
			if HolosAgent.enabled {
				let A = HolosAgent
				let Labels = "(request.operation == 'DELETE' ? oldObject : object).metadata.?labels"
				let Res = {
					group:    string
					resource: string
					out:      "(request.resource.group == '\(group)' && request.resource.resource == '\(resource)')"
				}
				expression: "!(\(Labels)[?'\(K.instanceKindLabel)'].orValue('') == '\(A.kind)' && \(Labels)[?'\(K.instanceGroupLabel)'].orValue('') == '\(A.group)') || (has(request.namespace) && request.namespace != '' && request.namespace == \(Labels)[?'\(K.instanceNamespaceLabel)'].orValue('')) && (" + strings.Join([
					"((\((Res & {group: "", resource: "serviceaccounts"}).out) || \((Res & {group: "apps", resource: "statefulsets"}).out) || \((Res & {group: "networking.k8s.io", resource: "networkpolicies"}).out)) && request.name == '\(A.names.agent)')",
					"(\((Res & {group: "", resource: "configmaps"}).out) && request.name == '\(A.names.status)')",
					"(\((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == '\(A.names.agent)' && (request.operation == 'DELETE' || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == 'admin' && size(object.subjects) == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].name == '\(A.names.agent)' && object.subjects[0].?namespace.orValue('') == request.namespace)))",
				], " || ") + ")"
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': the children of a \#(A.kind) are its ServiceAccount, StatefulSet and NetworkPolicy \#(A.names.agent), its RoleBinding \#(A.names.agent) of the ClusterRole admin to that ServiceAccount in its own namespace alone, and its ConfigMap \#(A.names.status), each in the namespace of the instance'"#
				reason:            "Forbidden"
			},
			// A ProjectRoot's children are the kinds and names its definition
			// writes (ProjectRoot, components/console-project-root.cue), each
			// named for the root, a cluster-scoped instance, with the fields
			// that give access pinned:
			//
			//   - the Namespace of its name, labelled with it, which KRO
			//     updates and deletes only where the old Namespace was the
			//     root's, so a root never adopts, nor deletes, a namespace
			//     of its name made some other way, but for one the platform
			//     broker marked for adoption (adopts);
			//   - in that namespace, the Group of each of the owner, editor
			//     and viewer groups, of that group's path, and its
			//     GroupMembership, of that group, each of the realm's
			//     Instance; the RoleBinding of admin to the owner group
			//     alone, of edit to the editor group alone, and, where
			//     ProjectViewer is on, of view to the viewer
			//     group alone; the
			//     RoleBinding of the writes
			//     impersonator's action role to that account alone; on a
			//     cluster that names holos-broker, the RoleBinding of the
			//     broker's seeding role to the broker alone; on a cluster
			//     that runs holos-api, the RoleBinding of the Holos API's
			//     role of each project role in ProjectRoot.apiBindings to
			//     that role's group alone; and the ConfigMap project;
			//   - the GroupGrant <name>.delegated-writes in the
			//     authenticator's namespace, of the owner group alone, for
			//     the delegated writes' Backend;
			//   - in that namespace, the ResourceQuota and the LimitRange of
			//     a claim's names;
			//   - in that namespace, the AuthorizationPolicy of its databases'
			//     callers (ProjectCallers.databases), and the one that closes it
			//     to every other namespace but the Prometheus and the
			//     Alertmanager of the projects (ProjectCallers.others), as
			//     the definition renders them;
			//   - the GroupGrant project-<name> in the authenticator's
			//     namespace, of the owner and editor groups, and the viewer
			//     group where ProjectViewer is on, alone, for
			//     kubectl's Backend;
			//   - the kubectl impersonator's identity ClusterRole, which
			//     aggregates nothing and whose every rule is the classic
			//     impersonate in the core group, on users, each named
			//     oidc:<email>, or on those groups alone;
			//   - the ReferenceGrant in keycloak, from the Group and the
			//     GroupMembership in the root's namespace to the realm's
			//     Instance alone;
			//   - the writes impersonator's identity ClusterRole, which
			//     aggregates nothing, is aggregated into that account's
			//     identity role by its label alone, and whose every rule is
			//     impersonate:user-info in authentication.k8s.io, on users,
			//     each named oidc:<email>, on the owner group alone, or on the
			//     userextras of the delegated writes;
			//   - the AppProject project-<name> in Argo CD's namespace, which
			//     allows Applications of the root's namespace, that namespace
			//     as the destination and the kinds marked for git alone
			//     (ProjectRoot.git), and no cluster-scoped kind. KRO writes no
			//     repository in it, and leaves the ones that are there as they
			//     are, or takes them all out;
			//   - on a cluster with static sites (ProjectRoot.sites), the
			//     Atespace of its name, whose one owner is the project's own
			//     account and one editor the server of the sites
			//     (HolosAPI.staticSites.by), and which adopts none;
			//     and its part of the sites' zone, *.<name>.<zone>: the
			//     Certificate and the ListenerSet in the ingress Gateway's
			//     namespace and the HTTPRoute to the gate in the server's,
			//     each for that one hostname.
			//
			// An update of any of them is of one that was the same root's
			// child already, or of one in a namespace the platform broker
			// marked for adoption (adopts): KRO adopts nothing else of the
			// root's name.
			if ProjectRoot.enabled {
				let PR = ProjectRoot
				let L = "variables.obj.metadata.?labels"
				let N = "\(L)[?'\(K.instanceNameLabel)'].orValue('')"
				let Named = {
					in:  string
					out: "'" + strings.Replace(in, "%s", "' + \(N) + '", -1) + "'"
				}
				let Res = {
					group:    string
					resource: string
					out:      "(request.resource.group == '\(group)' && request.resource.resource == '\(resource)')"
				}
				let InRoot = "(variables.namespaced && request.namespace == \(N))"

				// The owner group as holos-authenticator forwards it
				// (PlatformAuthenticator.#Group), with the root's name as CEL,
				// which #Group's lower-casing would break: a root's name is in
				// lower case already (project-root-names).
				let Subject = PlatformAuthenticator.oidcNames.group + (#ProjectRoleGroupPath & {project: "' + \(N) + '", role: PR.role}).claim
				let EditorSubject = PlatformAuthenticator.oidcNames.group + (#ProjectRoleGroupPath & {project: "' + \(N) + '", role: "editor"}).claim
				let ViewerSubject = PlatformAuthenticator.oidcNames.group + (#ProjectRoleGroupPath & {project: "' + \(N) + '", role: "viewer"}).claim
				let Subjects = "['\(EditorSubject)', '\(Subject)'\([if ProjectViewer.enabled {", '\(ViewerSubject)'"}, ""][0])]"
				let Instance = PlatformController.instance
				let Old = "oldObject.metadata.?labels"
				let Write = "request.operation != 'DELETE'"
				let Extras = json.Marshal([for X in DelegatedWrites.extras {"userextras/\(X)"}])
				let Callers = json.Marshal([[ProjectCallers.operator.principal], [ProjectCallers.egress.principal]])
				let Watchers = json.Marshal([[ProjectCallers.metrics.principal], [ProjectCallers.alerts.principal]])
				let Atespace = PlatformController.atespaces
				let Site = HolosAPI.staticSites.#Project & {name: "' + \(N) + '"}
				let CEL = {
					in: [...string]
					out: "[" + strings.Join([for X in in {(Named & {"in": X}).out}], ", ") + "]"
				}
				expression: "!(\(L)[?'\(K.instanceKindLabel)'].orValue('') == '\(PR.kind)' && \(L)[?'\(K.instanceGroupLabel)'].orValue('') == '\(PR.group)') || (\(L)[?'\(K.instanceNamespaceLabel)'].orValue('') == '' && \(N) != '' && (request.operation != 'UPDATE'\(Adopts) || (\(Old)[?'\(K.instanceKindLabel)'].orValue('') == '\(PR.kind)' && \(Old)[?'\(K.instanceGroupLabel)'].orValue('') == '\(PR.group)' && \(Old)[?'\(K.instanceNamespaceLabel)'].orValue('') == '' && \(Old)[?'\(K.instanceNameLabel)'].orValue('') == \(N))) && (" + strings.Join([
					"(\((Res & {group: "", resource: "namespaces"}).out) && request.name == \(N) && \(L)[?'\(PR.namespaceLabel)'].orValue('') == \(N) && (request.operation != 'UPDATE'\(Adopts) || \(Old)[?'\(PR.namespaceLabel)'].orValue('') == \(N)))",
					for ROLE in PR.roles {
						"(\(InRoot) && \((Res & {group: "keycloak.holos.run", resource: "groups"}).out) && request.name == \((Named & {in: PR.names.groups[ROLE]}).out) && (!(\(Write)) || (object.spec.?path.orValue('') == '\((#ProjectRoleGroupPath & {project: "' + \(N) + '", role: ROLE}).path)' && object.spec.?instanceRef.?name.orValue('') == '\(Instance.name)' && object.spec.?instanceRef.?namespace.orValue('') == '\(Instance.namespace)')))"
					},
					for ROLE in PR.roles {
						"(\(InRoot) && \((Res & {group: "keycloak.holos.run", resource: "groupmemberships"}).out) && request.name == \((Named & {in: PR.names.groups[ROLE]}).out) && (!(\(Write)) || (object.spec.?groupRef.?name.orValue('') == \((Named & {in: PR.names.groups[ROLE]}).out) && object.spec.?instanceRef.?name.orValue('') == '\(Instance.name)' && object.spec.?instanceRef.?namespace.orValue('') == '\(Instance.namespace)')))"
					},
					"(\(InRoot) && \((Res & {group: "", resource: "configmaps"}).out) && request.name == '\(PR.configMap)')",
					"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: PR.names.roleBinding}).out) && (!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == 'admin' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'Group' && object.subjects[0].name == '\(Subject)')))",
					"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: PR.names.editorBinding}).out) && (!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(PR.editorRole)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'Group' && object.subjects[0].name == '\(EditorSubject)')))",
					if ProjectViewer.enabled {"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: PR.names.viewerBinding}).out) && (!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(ProjectViewer.role)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'Group' && object.subjects[0].name == '\(ViewerSubject)')))"},
					"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: PR.names.writesBinding}).out) && (!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(DelegatedWrites.roles.writesContracts)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].?namespace.orValue('') == '\(PlatformAuthenticator.namespace)' && object.subjects[0].name == '\(PlatformAuthenticator.delegatedWrites.writes.impersonator)')))",
					if HolosBroker.enabled {"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: PR.names.seedBinding}).out) && (!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(HolosBroker.seed.role)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'ServiceAccount' && object.subjects[0].?namespace.orValue('') == '\(HolosBroker.namespace)' && object.subjects[0].name == '\(HolosBroker.name)')))"},
					// Without the broker the definition renders no such binding, and
					// KRO takes the one of each root that was made with it away: it may
					// delete it, and write none. A root whose orphan KRO may not delete
					// leaves ACTIVE, and is never deleted itself.
					if !HolosBroker.enabled {"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: PR.names.seedBinding}).out) && !(\(Write)))"},
					// Where the pin of holos-api is there and off, the
					// definition renders none of these, and KRO may only
					// delete the ones a root was made with, as with the
					// broker's.
					if HolosAPI.pinned for ROLE, B in PR.apiBindings {
						let Of = PlatformAuthenticator.oidcNames.group + (#ProjectRoleGroupPath & {project: "' + \(N) + '", role: ROLE}).claim
						let Holds = [if HolosAPI.enabled {"(!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(B.clusterRole)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'Group' && object.subjects[0].name == '\(Of)'))"}, "!(\(Write))"][0]
						"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: B.name}).out) && \(Holds))"
					},
					// The same for the project's telemetry. A cluster that no longer has
					// the reader may only delete them.
					for ROLE, B in TelemetryReader.bindings {
						let Of = PlatformAuthenticator.oidcNames.group + (#ProjectRoleGroupPath & {project: "' + \(N) + '", role: ROLE}).claim
						let Holds = [if TelemetryReader.enabled {"(!(\(Write)) || (object.roleRef.apiGroup == 'rbac.authorization.k8s.io' && object.roleRef.kind == 'ClusterRole' && object.roleRef.name == '\(B.clusterRole)' && size(object.?subjects.orValue([])) == 1 && object.subjects[0].kind == 'Group' && object.subjects[0].name == '\(Of)'))"}, "!(\(Write))"][0]
						"(\(InRoot) && \((Res & {group: "rbac.authorization.k8s.io", resource: "rolebindings"}).out) && request.name == \((Named & {in: B.name}).out) && \(Holds))"
					},
					"(variables.ns == '\(PlatformAuthenticator.namespace)' && \((Res & {group: "authenticator.holos.run", resource: "groupgrants"}).out) && request.name == \((Named & {in: PR.names.groupGrant}).out) && (!(\(Write)) || (object.spec.?backendRef.?name.orValue('') == '\(PlatformAuthenticator.delegatedWrites.writes.backend)' && object.spec.?groups.orValue([]) == ['\(Subject)'])))",
					"(variables.ns == '\(Instance.namespace)' && \((Res & {group: "security.holos.run", resource: "referencegrants"}).out) && request.name == \((Named & {in: PR.names.referenceGrant}).out) && (!(\(Write)) || (size(object.spec.?from.orValue([])) == 2 && ['Group', 'GroupMembership'].all(k, object.spec.from.exists(f, f.?group.orValue('') == 'keycloak.holos.run' && f.?kind.orValue('') == k && f.?namespace.orValue('') == \(N))) && size(object.spec.?to.orValue([])) == 1 && object.spec.to[0].?group.orValue('') == 'keycloak.holos.run' && object.spec.to[0].?kind.orValue('') == 'Instance' && object.spec.to[0].?name.orValue('') == '\(Instance.name)')))",
					"(\(InRoot) && \((Res & {group: "", resource: "resourcequotas"}).out) && request.name == '\(PR.names.quota)')",
					"(\(InRoot) && \((Res & {group: "", resource: "limitranges"}).out) && request.name == '\(PR.names.limitRange)')",
					"(\(InRoot) && \((Res & {group: "security.istio.io", resource: "authorizationpolicies"}).out) && request.name == '\(PR.names.databaseCallers)' && (!(\(Write)) || (object.spec.?action.orValue('') == 'ALLOW' && object.spec.?selector.?matchLabels.orValue({}) == {'cnpg.io/podRole': 'instance'} && object.spec.?rules.orValue([]).all(r, size(r.?from.orValue([])) == 1 && r.from.all(f, f.?source.?namespaces.orValue([]) == [\(N)] || f.?source.?principals.orValue([]) in \(Callers))))))",
					// The rules of the Prometheus and of the Alertmanager of the projects
					// may be missing: this policy syncs before the definition that
					// renders them, and the Alertmanager's is only there while the
					// cluster lists a Service of a project for the alerts.
					"(\(InRoot) && \((Res & {group: "security.istio.io", resource: "authorizationpolicies"}).out) && request.name == '\(PR.names.otherProjects)' && (!(\(Write)) || (object.spec.?action.orValue('') == 'ALLOW' && ['selector', 'targetRef', 'targetRefs', 'provider'].all(f, !(f in object.spec)) && size(object.spec.?rules.orValue([])) <= \([if ProjectCallers.metrics.enabled {3}, 2][0]) && object.spec.?rules.orValue([]).all(r, size(r.?from.orValue([])) == 1 && (r.from[0].?source.?namespaces.orValue([]) == [\(N)]\([if ProjectCallers.metrics.enabled {" || r.from[0].?source.?principals.orValue([]) in \(Watchers)"}, ""][0]))) && object.spec.?rules.orValue([]).exists(r, r.from[0].?source.?namespaces.orValue([]) == [\(N)]))))",
					"(variables.ns == '\(PlatformAuthenticator.namespace)' && \((Res & {group: "authenticator.holos.run", resource: "groupgrants"}).out) && request.name == \((Named & {in: PR.names.kubectlGroupGrant}).out) && (!(\(Write)) || (object.spec.?backendRef.?name.orValue('') == '\(PlatformAuthenticator.backend)' && size(object.spec.?groups.orValue([])) > 0 && object.spec.groups.all(g, g in \(Subjects)))))",
					"(!variables.namespaced && \((Res & {group: "rbac.authorization.k8s.io", resource: "clusterroles"}).out) && request.name == \((Named & {in: PR.names.kubectlIdentity}).out) && (!(\(Write)) || (!has(object.aggregationRule) && object.?rules.orValue([]).all(r, r.?apiGroups.orValue([]) == [''] && r.?verbs.orValue([]) == ['impersonate'] && !has(r.nonResourceURLs) && ((r.?resources.orValue([]) == ['users'] && size(r.?resourceNames.orValue([])) > 0 && r.resourceNames.all(n, n.startsWith('\(PlatformAuthenticator.usernamePrefix)') && n.substring(\(len(PlatformAuthenticator.usernamePrefix))).matches('\(PR.emailPattern)'))) || (r.?resources.orValue([]) == ['groups'] && size(r.?resourceNames.orValue([])) > 0 && r.resourceNames.all(g, g in \(Subjects))))))))",
					"(!variables.namespaced && \((Res & {group: "rbac.authorization.k8s.io", resource: "clusterroles"}).out) && request.name == \((Named & {in: PR.names.identityRole}).out) && (!(\(Write)) || (!has(object.aggregationRule) && object.?rules.orValue([]).all(r, r.?apiGroups.orValue([]) == ['authentication.k8s.io'] && r.?verbs.orValue([]) == ['impersonate:user-info'] && !has(r.nonResourceURLs) && size(r.?resources.orValue([])) > 0 && r.resources.all(x, x in ['users', 'groups'] + \(Extras)) && (!('users' in r.resources) || (size(r.?resourceNames.orValue([])) > 0 && r.resourceNames.all(n, n.startsWith('\(PlatformAuthenticator.usernamePrefix)')))) && (!('groups' in r.resources) || r.?resourceNames.orValue([]) == ['\(Subject)'])))))",
					"(variables.ns == '\(ArgoCD.namespace)' && \((Res & {group: "argoproj.io", resource: "appprojects"}).out) && request.name == \((Named & {in: PR.names.appProject}).out) && (!(\(Write)) || ((size(object.spec.?sourceRepos.orValue([])) == 0 || (request.operation == 'UPDATE' && object.spec.sourceRepos == oldObject.spec.?sourceRepos.orValue([]))) && object.spec.?sourceNamespaces.orValue([]) == [\(N)] && object.spec.?destinations.orValue([]).map(d, d.?server.orValue('') + ' ' + d.?name.orValue('') + ' ' + d.?namespace.orValue('')) == ['https://kubernetes.default.svc  ' + \(N)] && size(object.spec.?clusterResourceWhitelist.orValue([])) == 0 && object.spec.?namespaceResourceWhitelist.orValue([]).map(k, k.group + '/' + k.kind) == \(json.Marshal([for W in PR.git.whitelist {"\(W.group)/\(W.kind)"}])) && ['roles', 'destinationServiceAccounts'].all(f, !(f in object.spec)))))",
					if PR.sites.enabled for X in [
						"(variables.ns == '\(Atespace.namespace)' && \((Res & {group: "substrate.holos.run", resource: "atespaces"}).out) && request.name == \(N) && (!(\(Write)) || (object.spec.?owners.orValue([]) == \((CEL & {in: PR.sites.owners}).out) && object.spec.?editors.orValue([]) == \((CEL & {in: PR.sites.editors}).out) && !object.spec.?adopt.orValue(false))))",
						"(variables.ns == '\(IngressGateway.namespace)' && \((Res & {group: "cert-manager.io", resource: "certificates"}).out) && request.name == '\(Site.resource)' && (!(\(Write)) || (object.spec.?dnsNames.orValue([]) == ['\(Site.hostname)'] && object.spec.?secretName.orValue('') == '\(Site.certificate.secretName)' && object.spec.?issuerRef.?kind.orValue('') == '\(Site.certificate.issuerRef.kind)' && object.spec.?issuerRef.?name.orValue('') == '\(Site.certificate.issuerRef.name)' && !object.spec.?isCA.orValue(false) && ['commonName', 'literalSubject', 'ipAddresses', 'uris', 'emailAddresses', 'otherNames', 'secretTemplate'].all(f, !(f in object.spec)))))",
						"(variables.ns == '\(IngressGateway.namespace)' && \((Res & {group: "gateway.networking.k8s.io", resource: "listenersets"}).out) && request.name == '\(Site.resource)' && (!(\(Write)) || (object.spec.?parentRef.?name.orValue('') == '\(IngressGateway.name)' && object.spec.?parentRef.?namespace.orValue('\(IngressGateway.namespace)') == '\(IngressGateway.namespace)' && size(object.spec.?listeners.orValue([])) == 1 && object.spec.listeners.all(l, l.?hostname.orValue('') == '\(Site.hostname)' && l.?protocol.orValue('') == 'HTTPS' && l.?tls.?certificateRefs.orValue([]).map(c, c.name) == ['\(Site.certificate.secretName)'] && l.?allowedRoutes.?namespaces.?from.orValue('') == 'Selector' && l.?allowedRoutes.?namespaces.?selector.?matchExpressions.orValue([]).map(e, [e.key, e.operator] + e.?values.orValue([])) == [['kubernetes.io/metadata.name', 'In', '\(HolosAPI.staticSites.by.namespace)']]))))",
						"(variables.ns == '\(HolosAPI.staticSites.by.namespace)' && \((Res & {group: "gateway.networking.k8s.io", resource: "httproutes"}).out) && request.name == '\(Site.route.name)' && (!(\(Write)) || (object.spec.?hostnames.orValue([]) == ['\(Site.hostname)'] && object.spec.?parentRefs.orValue([]).map(p, p.?kind.orValue('') + '/' + p.?namespace.orValue('') + '/' + p.name) == ['ListenerSet/\(IngressGateway.namespace)/\(Site.resource)'] && object.spec.?rules.orValue([]).all(r, !has(r.filters) && r.?backendRefs.orValue([]).all(b, b.name == '\(HolosAPI.staticSites.by.service)' && b.?namespace.orValue('\(HolosAPI.staticSites.by.namespace)') == '\(HolosAPI.staticSites.by.namespace)')))))",
					] {X},
					// Without static sites the definition renders none of the
					// four, and KRO may only delete the ones a root was made with,
					// as with the broker's.
					if PR.sites.leaving for X in [
						{ns: Atespace.namespace, res: {group: "substrate.holos.run", resource: "atespaces"}, name: N},
						{ns: IngressGateway.namespace, res: {group: "cert-manager.io", resource: "certificates"}, name: "'\(Site.resource)'"},
						{ns: IngressGateway.namespace, res: {group: "gateway.networking.k8s.io", resource: "listenersets"}, name: "'\(Site.resource)'"},
						{ns: HolosAPI.staticSites.by.namespace, res: {group: "gateway.networking.k8s.io", resource: "httproutes"}, name: "'\(Site.route.name)'"},
					] {"(variables.ns == '\(X.ns)' && \((Res & X.res).out) && request.name == \(X.name) && !(\(Write)))"},
				], " || ") + "))"
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': the children of a \#(PR.kind) are the Namespace of its name, labelled \#(PR.namespaceLabel); in that namespace the Group and the GroupMembership of its owner, editor and viewer groups, of the realm\'s Instance, its RoleBinding of admin to the owner group alone, its RoleBinding of \#(PR.editorRole) to the editor group alone,\#([if ProjectViewer.enabled {" its RoleBinding of \(ProjectViewer.role) to the viewer group alone,"}, ""][0]) its RoleBinding of \#(DelegatedWrites.roles.writesContracts) to the writes impersonator alone\#([if HolosBroker.enabled {", its RoleBinding of \(HolosBroker.seed.role) to the platform broker alone"}, ""][0])\#([if HolosAPI.enabled {", its RoleBindings of the roles of the Holos API to its own groups"}, ""][0])\#([if TelemetryReader.enabled {", its RoleBindings of the roles of the telemetry of projects to its own groups"}, ""][0]) and its ConfigMap \#(PR.configMap); its GroupGrant in \#(PlatformAuthenticator.namespace) of its owner group alone for the Backend \#(PlatformAuthenticator.delegatedWrites.writes.backend); its ResourceQuota \#(PR.names.quota) and LimitRange \#(PR.names.limitRange) there; its AuthorizationPolicy \#(PR.names.databaseCallers) there, of the platform\'s callers alone, and \#(PR.names.otherProjects) there, of its own namespace\#([if ProjectCallers.metrics.enabled {" and the Prometheus and the Alertmanager of the projects"}, ""][0]) alone; its GroupGrant project-<name> in \#(PlatformAuthenticator.namespace) of its owner and editor groups\#([if ProjectViewer.enabled {", and its viewer group,"}, ""][0]) alone for the Backend \#(PlatformAuthenticator.backend); its kubectl identity ClusterRole of impersonate alone on its owners and editors and their groups; its ReferenceGrant in \#(PlatformController.instance.namespace) from those two kinds there to the realm\'s Instance; and its identity ClusterRole of impersonate:user-info alone on its owners, its owner group and the delegated writes\' userextras; its AppProject project-<name> in \#(ArgoCD.namespace), of its own namespace and the kinds marked for git alone, with no repository that KRO adds\#([if PR.sites.enabled {"; its Atespace in \(Atespace.namespace), which \(HolosAPI.staticSites.by.namespace) alone edits; and its part of the zone \(HolosAPI.staticSites.zone.domain), a Certificate and a ListenerSet in \(IngressGateway.namespace) and an HTTPRoute in \(HolosAPI.staticSites.by.namespace)"}, ""][0]), each named for the root, and each already the root\'s if it exists'"#
				reason:            "Forbidden"
			},
			// Only a ProjectRoot's own Namespace carries the label
			// admission selects the namespaces of a root by, with the
			// root's name.
			if ProjectRoot.enabled {
				let PR = ProjectRoot
				let L = "object.metadata.?labels"
				expression: strings.Join([
					"request.operation == 'DELETE'",
					"request.resource.resource != 'namespaces'",
					"!\(L)[?'\(PR.namespaceLabel)'].hasValue()",
					"(\(L)[?'\(K.instanceKindLabel)'].orValue('') == '\(PR.kind)' && \(L)[?'\(K.instanceGroupLabel)'].orValue('') == '\(PR.group)' && \(L)[?'\(PR.namespaceLabel)'].orValue('') == \(L)[?'\(K.instanceNameLabel)'].orValue(''))",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': only the Namespace a \#(PR.kind) makes may carry the label \#(PR.namespaceLabel), with the root\'s name'"#
				reason:            "Forbidden"
			},
			// Only a ProjectRoot's identity ClusterRole, which the rule
			// above holds to impersonate:user-info on its own owners, its
			// owner group and the extras, carries the label that aggregates
			// it into the writes impersonator's identity role; only its
			// kubectl identity ClusterRole, held to impersonate on its own
			// owners and owner group, the label that aggregates it into the
			// kubectl impersonator's; and only a
			// ProjectRoot's RoleBinding of its own name binds that
			// account's action role, or the platform broker's seeding role
			// (HolosBroker.seed), or one of the Holos API's roles, by the
			// rule above; and only a ProjectRoot writes a
			// GroupGrant, its own <name>.delegated-writes. Any other instance could otherwise let
			// the writes account name anyone, or act in any namespace.
			if ProjectRoot.enabled {
				let PR = ProjectRoot
				let D = DelegatedWrites
				let L = "object.metadata.?labels"
				let N = "\(L)[?'\(K.instanceNameLabel)'].orValue('')"
				let IsRoot = "(\(L)[?'\(K.instanceKindLabel)'].orValue('') == '\(PR.kind)' && \(L)[?'\(K.instanceGroupLabel)'].orValue('') == '\(PR.group)' && \(N) != '')"
				expression: strings.Join([
					"request.operation == 'DELETE'",
					"(request.resource.resource == 'clusterroles' && (!\(L)[?'\(D.identityLabel)'].hasValue() || (\(IsRoot) && request.name == '\(strings.Replace(PR.names.identityRole, "%s", "' + \(N) + '", -1))')) && (!\(L)[?'\(PR.kubectl.label)'].hasValue() || (\(IsRoot) && request.name == '\(strings.Replace(PR.names.kubectlIdentity, "%s", "' + \(N) + '", -1))')))",
					"(request.resource.resource == 'rolebindings' && (object.roleRef.name != '\(D.roles.writesContracts)' || (\(IsRoot) && request.name == '\(strings.Replace(PR.names.writesBinding, "%s", "' + \(N) + '", -1))'))\([if HolosBroker.enabled {" && (object.roleRef.name != '\(HolosBroker.seed.role)' || (\(IsRoot) && request.name == '\(strings.Replace(PR.names.seedBinding, "%s", "' + \(N) + '", -1))'))"}, ""][0])\([if HolosAPI.enabled {" && (!(object.roleRef.name in \(json.Marshal([for _, B in PR.apiBindings {B.clusterRole}]))) || \(IsRoot))"}, ""][0])\([if TelemetryReader.enabled {" && (!(object.roleRef.name in \(json.Marshal([for _, R in TelemetryReader.roles {R.name}]))) || \(IsRoot))"}, ""][0]))",
					"(request.resource.resource == 'groupgrants' && \(IsRoot) && request.name in ['\(strings.Replace(PR.names.groupGrant, "%s", "' + \(N) + '", -1))', '\(strings.Replace(PR.names.kubectlGroupGrant, "%s", "' + \(N) + '", -1))'])",
					"(request.resource.resource != 'clusterroles' && request.resource.resource != 'rolebindings' && request.resource.resource != 'groupgrants')",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': only a \#(PR.kind)\'s identity ClusterRole may carry the label \#(D.identityLabel), only its kubectl identity ClusterRole the label \#(PR.kubectl.label), only a \#(PR.kind)\'s RoleBinding of its own name may bind \#(D.roles.writesContracts)\#([if HolosBroker.enabled {" or \(HolosBroker.seed.role)"}, ""][0])\#([if HolosAPI.enabled {", only a \(PR.kind) may bind a role of the Holos API"}, ""][0])\#([if TelemetryReader.enabled {", only a \(PR.kind) may bind a role of the telemetry of projects"}, ""][0]), and only a \#(PR.kind) may write a GroupGrant, its own'"#
				reason:            "Forbidden"
			},
			// A ResourceQuota or a LimitRange is a ProjectRoot's alone, of
			// the kinds the kro component holds: the App's compositions'
			// are their own guard's, which this guard does not match.
			if ProjectRoot.enabled {
				let PR = ProjectRoot
				let L = "variables.obj.metadata.?labels"
				expression: strings.Join([
					"!(request.resource.group == '' && request.resource.resource in ['resourcequotas', 'limitranges'])",
					"(\(L)[?'\(K.instanceKindLabel)'].orValue('') == '\(PR.kind)' && \(L)[?'\(K.instanceGroupLabel)'].orValue('') == '\(PR.group)')",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': only a \#(PR.kind) or an App\'s composition may write a ResourceQuota or a LimitRange'"#
				reason:            "Forbidden"
			},
			// A child ClusterRole aggregates into no other role and
			// aggregates none: with escalate, one labelled to aggregate
			// into KRO's own would give KRO any permission, and one into
			// admin, edit or view every namespace's owners.
			{
				expression: strings.Join([
					"request.operation == 'DELETE'",
					"request.resource.resource != 'clusterroles'",
					"(!has(object.aggregationRule) && !(has(object.metadata.labels) && object.metadata.labels.exists(k, k.startsWith('rbac.authorization.k8s.io/aggregate-to-') || k.startsWith('rbac.kro.run/'))))",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a ClusterRole KRO writes may not aggregate or be aggregated'"#
				reason:            "Forbidden"
			},
			// A child RoleBinding binds one of KRO.bindable alone, the roles
			// KRO holds bind on by name.
			{
				expression: strings.Join([
					"request.operation == 'DELETE'",
					"request.resource.resource != 'rolebindings'",
					"(object.roleRef.kind == 'ClusterRole' && object.roleRef.name in \(json.Marshal(K.bindable)))",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a RoleBinding KRO writes binds one of the ClusterRoles \#(strings.Join(K.bindable, ", ")) alone'"#
				reason:            "Forbidden"
			},
			// A child Namespace sets neither its Pod Security level nor
			// Substrate's API access: the platform decides both.
			{
				expression: strings.Join([
					"request.operation == 'DELETE'",
					"request.resource.resource != 'namespaces'",
					"!(has(object.metadata.labels) && object.metadata.labels.exists(k, \(NamespaceLabelTest)))",
				], " || ")
				messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a Namespace KRO writes may not carry the labels \#(strings.Join(list.Concat([[for P in K.namespaceLabelPrefixes {P + "*"}], K.namespaceLabels]), ", "))'"#
				reason:            "Forbidden"
			},
		]
	}

	// The chart's own ClusterRole lets KRO create, update and delete any
	// CRD. It writes only the ones it generates for its definitions, which
	// it labels K.ownedLabel, and refuses an existing CRD that is not;
	// this holds it to that.
	ValidatingAdmissionPolicy: "\(K.release)-crd-guard": spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: ["apiextensions.k8s.io"]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE", "DELETE"]
			resources: ["customresourcedefinitions"]
		}]
		matchConditions: [{
			name:       "kro"
			expression: "request.userInfo.username == '\(K.username)'"
		}]
		validations: [
			{
				expression: "(" + strings.Join([
					"request.operation == 'DELETE' || object.metadata.?labels[?'\(K.ownedLabel)'].orValue('') == 'true'",
					"request.operation == 'CREATE' || oldObject.metadata.?labels[?'\(K.ownedLabel)'].orValue('') == 'true'",
				], ") && (") + ")"
				messageExpression: #"'KRO may not \#(Op) CustomResourceDefinition ' + request.name + ': KRO writes only the CRDs it generates, labelled \#(K.ownedLabel)'"#
				reason:            "Forbidden"
			},
			// The CRDs KRO generates are the ones the platform's definitions
			// name: those of the enabled providers' own compositions
			// (KRO.providerCRDs), and the platform's own beside them, such
			// as the Coder workspace's (KRO.platformCRDs).
			{
				let CRDs = list.Concat([K.providerCRDs, K.platformCRDs])
				let Kinds = "the data services"
				let What = [
					if len(K.platformCRDs) > 0 {"\(Kinds), and of the platform definitions beside them"},
					Kinds,
				][0]
				let Generates = [
					if len(CRDs) > 0 {"KRO generates the CRDs of \(What), \(strings.Join(CRDs, ", ")), and no other"},
					"no definition has KRO generate a CRD",
				][0]
				expression:        "request.name in \(json.Marshal(CRDs))"
				messageExpression: #"'KRO may not \#(Op) CustomResourceDefinition ' + request.name + ': on this cluster \#(Generates)'"#
				reason:            "Forbidden"
			},
		]
	}

	// The chart's own ClusterRole lets KRO write Leases in every
	// namespace. It needs its leader election Lease, in its own namespace,
	// and this holds it there.
	ValidatingAdmissionPolicy: "\(K.release)-lease-guard": spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: ["coordination.k8s.io"]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE", "DELETE"]
			resources: ["leases"]
		}]
		matchConditions: [{
			name:       "kro"
			expression: "request.userInfo.username == '\(K.username)'"
		}]
		validations: [{
			expression:        "has(request.namespace) && request.namespace == '\(NS)'"
			messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' Lease ' + (has(request.namespace) ? request.namespace + '/' : '') + request.name + ': KRO writes Leases in \#(NS) alone'"#
			reason:            "Forbidden"
		}]
	}

	// definition-guard holds who writes KRO's inputs. Whoever writes a
	// ResourceGraphDefinition decides what KRO, which holds escalate and
	// bind, writes, so that writer is in effect cluster-admin: only Argo CD,
	// whose writes are the render. A policy cannot tell one Argo CD
	// Application from another, as all write as one ServiceAccount: the
	// AppProject is the limit on which Application may carry the kind. KRO
	// may change a definition's finalizers and the keys it stamps, and the
	// garbage collector its finalizers, which it takes off one deleted in
	// the foreground, as Argo CD's prune does. A GraphRevision, the compiled
	// revision of a definition KRO runs from, is KRO's alone; the garbage
	// collector deletes one with its definition, its owner.
	ValidatingAdmissionPolicy: "\(K.release)-definition-guard": spec: {
		let U = K.admission.users
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [
			{
				apiGroups: ["kro.run"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["resourcegraphdefinitions"]
			},
			{
				apiGroups: ["internal.kro.run"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["graphrevisions", "graphrevisions/status"]
			},
		]
		variables: list.Concat([[
			{name: "user", expression: "request.userInfo.username"},
			{name: "definition", expression: "request.resource.resource == 'resourcegraphdefinitions'"},
		], (#InstanceMetadataOnly & {keys: K.admission.instanceKeys, exact: [K.admission.managedBy]}).variables, #FinalizersOnly.variables])
		validations: [
			{
				expression:        "!variables.definition || variables.user == '\(U.argoCD)' || (variables.user == '\(U.kro)' && variables.metadataOnly) || (variables.user == '\(U.garbageCollector)' && variables.finalizersOnly)"
				message:           "Only Argo CD may write a ResourceGraphDefinition."
				messageExpression: "'Only Argo CD may write a ResourceGraphDefinition, and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.name + ': what a definition says, KRO writes with escalate and bind, so its writer is in effect cluster-admin.'"
				reason:            "Forbidden"
			},
			{
				expression:        "variables.definition || variables.user == '\(U.kro)' || (variables.user == '\(U.garbageCollector)' && (request.operation == 'DELETE' || variables.finalizersOnly))"
				message:           "Only KRO may write a GraphRevision."
				messageExpression: "'Only KRO may write a GraphRevision, and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.name + ': KRO runs a definition from its revisions.'"
				reason:            "Forbidden"
			},
		]
	}

	// cluster-binding-guard refuses a ClusterRoleBinding to admin or edit, by
	// anyone: they are a namespace's roles, and bound cluster-wide they grant
	// every namespace, the platform's included. KRO holds bind, and the
	// platform renders no such binding.
	ValidatingAdmissionPolicy: "\(K.release)-cluster-binding-guard": spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: ["rbac.authorization.k8s.io"]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE"]
			resources: ["clusterrolebindings"]
		}]
		validations: [{
			expression:        "!(object.roleRef.kind == 'ClusterRole' && object.roleRef.name in ['admin', 'edit'])"
			message:           "A ClusterRoleBinding may not bind the ClusterRole admin or edit: bind it in a namespace with a RoleBinding."
			messageExpression: "'ClusterRoleBinding ' + request.name + ' may not bind the ClusterRole ' + object.roleRef.name + ', which would grant it in every namespace: bind it in a namespace with a RoleBinding.'"
			reason:            "Forbidden"
		}]
	}

	// Each policy has its binding. The policies and the bindings sync in
	// the wave before the rest of the component, so the guard holds before
	// the controller starts.
	for P in ["child", "crd", "lease", "definition", "cluster-binding"] {
		ValidatingAdmissionPolicy: "\(K.release)-\(P)-guard": metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
		ValidatingAdmissionPolicyBinding: "\(K.release)-\(P)-guard": {
			metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			spec: {
				policyName: "\(K.release)-\(P)-guard"
				validationActions: ["Deny"]
			}
		}
	}
}

// #LeftToGuard is CEL that is true of a write that kro-child-guard leaves to
// a provider's own guard (KRO.guard): a child of one of its
// compositions, of any resource but one of KRO.ownedChildren the entry does
// not hold. An entry for a provider the cluster does not enable is never
// read (KRO.guards).
#LeftToGuard: {
	guard: {child: string, holds: {[string]: [...string]}, ...}
	let Unheld = [
		for G, RS in KRO.ownedGroups
		let Held = [if guard.holds[G] != _|_ {guard.holds[G]}, []][0]
		let Out = [for R, _ in RS if !list.Contains(Held, R) {R}]
		if len(Out) > 0 {"(request.resource.group == '\(G)' && request.resource.resource in \(json.Marshal(Out)))"},
	]
	out: [
		if len(Unheld) > 0 {"((\(guard.child)) && !(\(strings.Join(Unheld, " || "))))"},
		"(\(guard.child))",
	][0]
}

// UnguardedProviders are the names in KRO.guarded with an entry in KRO.guard
// whose component, which renders the entry's policies, the cluster does not
// name: the tasks are refused while there is one.
let UnguardedProviders = [for N, _ in K.guarded if K.guard[N] != _|_ if ![if Takes[K.guard[N].component] != _|_ {Takes[K.guard[N].component]}, false][0] {N}]

// Adopts is the CEL that also admits an adoption (the variable adopts), on a
// cluster that takes the platform broker, and nothing on any other.
let Adopts = [if ProjectRoot.enabled && HolosBroker.enabled {" || variables.adopts"}, ""][0]

// Op and What are CEL that name the write the child guard refuses: the
// operation, in lower case, and the object, by resource, namespace and name.
let Op = #"' + request.operation.lowerAscii() + '"#
let What = #"request.resource.resource + ' ' + (variables.namespaced ? variables.ns + '/' : '') + request.name"#

// NamespaceLabelTest is CEL that is true of a label key k a child Namespace
// may not carry (KRO.namespaceLabelPrefixes and namespaceLabels).
let NamespaceLabelTest = strings.Join(list.Concat([
	[for P in K.namespaceLabelPrefixes {"k.startsWith('\(P)')"}],
	[for L in K.namespaceLabels {"k == '\(L)'"}],
]), " || ")

// OwnedResources are the resources of KRO.ownedChildren, by group and
// resource, each with the entries that own it, owners.
let OwnedResources = {
	for G, RS in K.ownedGroups for R, _ in RS {
		"\(G)/\(R)": {
			group:    G
			resource: R
			owners: [for C in K.ownedChildren if C.group == G if list.Contains(C.resources, R) {C}]
		}
	}
}

// #OwnedBy is CEL that is true of a write of a child of an instance of the
// entry's instance kind, by the instance labels, and by one of its names
// where it names any; what names such a child in a refusal.
#OwnedBy: {
	child: {instance: {kind: string, group: string}, names: [...string], ...}
	let Labels = "(request.operation == 'DELETE' ? oldObject : object).metadata.?labels"
	let Instance = "\(Labels)[?'\(KRO.instanceKindLabel)'].orValue('') == '\(child.instance.kind)' && \(Labels)[?'\(KRO.instanceGroupLabel)'].orValue('') == '\(child.instance.group)'"
	out: [
		if len(child.names) > 0 {"\(Instance) && request.name in \(json.Marshal(child.names))"},
		Instance,
	][0]
	let Article = [if strings.ContainsAny(strings.SliceRunes(child.instance.kind, 0, 1), "AEIOU") {"an"}, "a"][0]
	what: [
		if len(child.names) > 0 {"\(Article) \(child.instance.kind) in \(child.instance.group) named \(strings.Join(child.names, " or "))"},
		"\(Article) \(child.instance.kind) in \(child.instance.group)",
	][0]
}
