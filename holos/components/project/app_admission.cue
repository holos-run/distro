package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// AppAdmission are the admission policies that make an App safe to expand,
// which the app-definition component renders beside the App's definition and
// its write guards (app.cue). An App reaches cluster-wide RBAC, an
// impersonation grant, Keycloak groups and Substrate's global owner, so what
// may be written is decided by the API server in process: each policy is a
// ValidatingAdmissionPolicy with a binding that denies, failurePolicy Fail,
// and no webhook. Each validation's message is a sentence a person can read,
// since the Machines service passes the refusal on.
//
// Who writes what:
//
//   - An App: only the Machines service's ServiceAccount creates or changes
//     one (writers; Argo CD's account joins at extraction). The site's owners,
//     /platform/owners, and system:masters may delete one. KRO may change
//     only its finalizers, its status and the labels and annotations KRO
//     stamps on an instance, which it needs to reconcile. A platform owner
//     who tests by hand acts as the service:
//     kubectl --as=system:serviceaccount:machines-api:machines-api.
//   - The App's ResourceGraphDefinition: only Argo CD, whose writes are the
//     render, and KRO, which may change its finalizers and its own labels and
//     annotations alone. Whoever writes the definition decides what KRO,
//     which holds escalate and bind, writes, so that writer is in effect
//     cluster-admin. A policy cannot tell one Argo CD Application from
//     another, as all write as one ServiceAccount: the AppProject is the limit
//     on which Application may carry the kind.
//   - An Atespace or a GroupGrant: only Argo CD, for a CUE claim, and KRO, for
//     an App. The reconciler of each, holos-controller and holos-authenticator,
//     and the garbage collector may change finalizers and status alone.
//
// What may be written:
//
//   - An App has a spec; its name has the shape and length of a claim's
//     (#Name, projects/projects.cue), takes none of the refused prefixes and
//     is not reserved (reserved, below); its creator's username and email
//     have the shapes of #Username and #Email, and its organization is the
//     Machines service's.
//   - An Atespace names as owners only ServiceAccounts in the namespace of its
//     own name, and as editors those and the Machines service.
//   - A GroupGrant, project-<name>, grants only groups under
//     /projects/<name>/.
//   - No ClusterRoleBinding binds the ClusterRole admin or edit, by anyone:
//     that is a namespace's role, granted in every namespace at once.
//   - No Backend of holos-authenticator sets spec.impersonation: delegated
//     impersonation lets a person act as another, and each App's
//     impersonator ClusterRole names its creator, so the two must never be on
//     together.
//
// KRO's writes of an App's children are the write guards' (app.cue, and the
// kro component's crd guard): names, namespaces, roleRefs, subjects and the
// rules of each role.
AppAdmission: {
	let K = KRO

	// users are the identities the policies name.
	users: {
		machinesAPI:         "system:serviceaccount:\(MachinesAPI.namespace):\(MachinesAPI.name)"
		kro:                 K.username
		argoCD:              "system:serviceaccount:\(ArgoCD.namespace):argocd-application-controller"
		controller:          "system:serviceaccount:\(PlatformController.namespace):\(PlatformController.name)-manager"
		authenticator:       "system:serviceaccount:\(PlatformAuthenticator.namespace):\(PlatformAuthenticator.name)"
		garbageCollector:    "system:serviceaccount:kube-system:generic-garbage-collector"
		namespaceController: "system:serviceaccount:kube-system:namespace-controller"
	}

	// writers are who create and change an App: the Machines service alone,
	// until extraction adds Argo CD.
	writers: [users.machinesAPI]
	// deleters are the groups whose members may delete an App, beside its
	// writers: the site's owners, and system:masters, the cluster's
	// break-glass credential.
	deleters: [Keycloak.groups.owners.path, "system:masters"]

	// instanceKeys are the label and annotation key prefixes KRO 0.10 stamps
	// on an instance (stampInstanceMetadata): its own labels, kro.run/, the
	// ApplySet parent's label and annotations, applyset.kubernetes.io/, and
	// its inventory hash, internal.kro.run/. managedBy is the one label it
	// stamps outside them.
	instanceKeys: ["kro.run/", "internal.kro.run/", "applyset.kubernetes.io/"]
	managedBy: "app.kubernetes.io/managed-by"

	// prefixes are the prefixes no App's name may begin with, as no claim's
	// may (Projects.#Available).
	prefixes: ["kube-", "\(Brand.slug)-", "project-"]

	// params is the ConfigMap the App's name policy reads, whose data are the
	// reserved names, each with why, in KRO's namespace, which no
	// ServiceAccount but KRO's own and Argo CD's writes in.
	params: {
		name:      "app-admission"
		namespace: K.namespace
	}

	// reserved are the names no App may take, each with the reason a person
	// reads in the refusal: every name no claim may take (Projects.reserved:
	// the components, the platform's namespaces, Quay's organizations and
	// superusers, this cluster's people, the atespaces the platform knows,
	// the hosts the ingress Gateway and the authenticator answer on and the
	// API endpoint's label), every claim of the collection, whichever cluster
	// it selects, every person of the collection, and every product, whose
	// name is a host label in a claim's zone. Not the placeholder claim's
	// name, which no file of the render may hold
	// (TestClaimPlaceholderNotDeployed): an App of that name collides with
	// nothing, since the definition holds none of the placeholder's words. The first reason that holds is given.
	reserved: {
		let Sources = [
			{
				why: "a project claim of the platform has it"
				names: [for N, _ in projects {N}]
			},
			{
				why: "it is a person's username"
				names: list.Concat([[for U, _ in Projects.people {U}], [for _, P in people {P.username}]])
			},
			{
				why: "an atespace in Substrate has it"
				names: list.Concat([[for A in AteGateway.atespaces {A.name}], AteGateway.byHand])
			},
			{
				why: "a product of the platform has it, which answers on a host of that name"
				names: [for N, _ in products {N}]
			},
			{
				why: "a component of the platform has it"
				names: [for C in registry {C.name}]
			},
			{
				why: "the platform serves a host of that name"
				names: list.Concat([[for H, _ in IngressGateway.hosts {H}], [AteGateway.label, strings.TrimSuffix(PlatformAuthenticator.host, ".\(IngressGateway.domain)")]])
			},
			{
				why: "the platform uses it for a namespace or another name of its own"
				names: [for N, _ in Projects.reserved {N}]
			},
		]
		for N, _ in {for S in Sources for X in S.names {(X): true}} {
			(N): [for S in Sources if list.Contains(S.names, N) {S.why}][0]
		}
	}
}

if ProjectName == "" && PlaceholderTag == "" && AppTag == "definition" {
	_appDefinition: resources: {
		let A = AppAdmission
		let U = A.users
		let K = KRO
		let AppGroup = K.app.group
		let Apps = K.app.plural

		// The parameter object, in the wave of the policies.
		ConfigMap: (A.params.name): {
			metadata: {
				namespace: A.params.namespace
				annotations: "argocd.argoproj.io/sync-wave": "-1"
			}
			data: A.reserved
		}

		// app-writers holds who writes an App.
		ValidatingAdmissionPolicy: "app-writers": spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [AppGroup]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: [Apps, "\(Apps)/status"]
			}]
			variables: list.Concat([[
				{name: "user", expression: "request.userInfo.username"},
				{name: "writer", expression: "request.userInfo.username in \(json.Marshal(A.writers))"},
				{name: "status", expression: "has(request.subResource) && request.subResource == 'status'"},
			], (#InstanceMetadataOnly & {keys: A.instanceKeys, exact: [A.managedBy]}).variables])
			validations: [
				{
					expression:        "request.operation != 'CREATE' || variables.writer"
					message:           "Only the Machines service may create an App."
					messageExpression: "'Only the Machines service may create an App, and ' + variables.user + ' is not it: create the app through the Machines service.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'UPDATE' || !variables.status || variables.user == '\(U.kro)'"
					message:           "Only KRO may write an App's status."
					messageExpression: "'Only KRO may write the status of App ' + request.name + ', and ' + variables.user + ' is not KRO.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'UPDATE' || variables.status || variables.writer || (variables.user == '\(U.kro)' && variables.metadataOnly)"
					message:           "Only the Machines service may change an App."
					messageExpression: "variables.user == '\(U.kro)' ? 'KRO may change only the finalizers, the status and its own labels and annotations of App ' + request.name + ', not its spec or other metadata.' : 'Only the Machines service may change App ' + request.name + ', and ' + variables.user + ' is not it.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'DELETE' || variables.writer || request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(A.deleters)))"
					message:           "Only the Machines service and the platform's owners may delete an App."
					messageExpression: "'Only the Machines service and the platform\\'s owners may delete App ' + request.name + ', and ' + variables.user + ' is neither.'"
					reason:            "Forbidden"
				},
			]
		}

		// app-record holds what an App says: its spec, its name and its
		// creator. The name is checked when the App is created, as it cannot
		// change, so a name reserved later leaves an existing App to its
		// reconcilers.
		ValidatingAdmissionPolicy: "app-record": spec: {
			failurePolicy: "Fail"
			paramKind: {
				apiVersion: "v1"
				kind:       "ConfigMap"
			}
			matchConstraints: resourceRules: [{
				apiGroups: [AppGroup]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE"]
				resources: [Apps]
			}]
			variables: [
				{name: "name", expression: "object.metadata.name"},
				{name: "create", expression: "request.operation == 'CREATE'"},
				{name: "prefixes", expression: json.Marshal(A.prefixes)},
				{name: "reserved", expression: "params.?data.orValue({})"},
				{name: "username", expression: "has(object.spec) ? object.spec.?creator.?username.orValue('') : ''"},
				{name: "email", expression: "has(object.spec) ? object.spec.?creator.?email.orValue('') : ''"},
			]
			validations: [
				{
					expression: "has(object.spec)"
					message:    "An App needs a spec that names its creator and its organization, and this one has none."
					reason:     "Invalid"
				},
				{
					expression:        "!variables.create || variables.name.matches('^[a-z0-9]+(-[a-z0-9]+)*$')"
					message:           "An app's name is lower-case letters and digits, with single dashes between them."
					messageExpression: "'The name ' + variables.name + ' is not an app name: use lower-case letters and digits, with single dashes between them.'"
					reason:            "Invalid"
				},
				{
					expression:        "!variables.create || (size(variables.name) >= 2 && size(variables.name) <= 54)"
					message:           "An app's name is 2 to 54 characters long."
					messageExpression: "'The name ' + variables.name + ' is ' + string(size(variables.name)) + ' characters long, and an app\\'s name is 2 to 54, so that the names the platform makes from it, such as signin-' + variables.name + ', fit.'"
					reason:            "Invalid"
				},
				{
					expression:        "!variables.create || !variables.prefixes.exists(p, variables.name.startsWith(p))"
					message:           "An app's name may not begin with \(strings.Join(A.prefixes, ", ")), which the platform keeps for its own names."
					messageExpression: "'The name ' + variables.name + ' begins with ' + variables.prefixes.filter(p, variables.name.startsWith(p))[0] + ', and the platform keeps the prefixes \(strings.Join(A.prefixes, ", ")) for its own names.'"
					reason:            "Invalid"
				},
				{
					expression:        "!variables.create || !(variables.name in variables.reserved)"
					message:           "The name is taken by the platform."
					messageExpression: "'The name ' + variables.name + ' is taken: ' + variables.reserved[variables.name] + '. Choose another name for the app.'"
					reason:            "Invalid"
				},
				{
					expression:        "!has(object.spec) || (variables.username.matches('\(#AppUsernamePattern)') && size(variables.username) <= 253)"
					message:           "The creator's username is not a Keycloak username."
					messageExpression: "'The creator\\'s username ' + variables.username + ' is not a Keycloak username: lower-case letters and digits, joined by single dashes or dots, at most 253 characters.'"
					reason:            "Invalid"
				},
				{
					expression:        "!has(object.spec) || variables.email.matches('\(#AppEmailPattern)')"
					message:           "The creator's email is not an email address."
					messageExpression: "'The creator\\'s email ' + variables.email + ' is not an email address in lower case.'"
					reason:            "Invalid"
				},
				{
					expression:        "!has(object.spec) || object.spec.?org.orValue('') == '\(MachinesAPI.organization)'"
					message:           "An App is in the organization \(MachinesAPI.organization), the Machines service's on this cluster."
					reason:            "Invalid"
				},
			]
		}

		// app-definition-writers holds who writes a ResourceGraphDefinition.
		ValidatingAdmissionPolicy: "app-definition-writers": spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: ["kro.run"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["resourcegraphdefinitions"]
			}]
			variables: list.Concat([[
				{name: "user", expression: "request.userInfo.username"},
			], (#InstanceMetadataOnly & {keys: A.instanceKeys, exact: [A.managedBy]}).variables])
			validations: [{
				expression:        "variables.user == '\(U.argoCD)' || (request.operation == 'UPDATE' && variables.user == '\(U.kro)' && variables.metadataOnly)"
				message:           "Only Argo CD may write a ResourceGraphDefinition."
				messageExpression: "'Only Argo CD may write a ResourceGraphDefinition, and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.name + ': what a definition says, KRO writes with escalate and bind, so its writer is in effect cluster-admin.'"
				reason:            "Forbidden"
			}]
		}

		// app-atespaces and app-groupgrants hold who writes the kinds an App's
		// children and a CUE claim's objects share, and what they say.
		for P in [
			{
				policy:     "app-atespaces"
				group:      "substrate.holos.run"
				resource:   "atespaces"
				kind:       "Atespace"
				reconciler: U.controller
				// owners are ServiceAccounts in the namespace of the
				// Atespace's name, and editors those or the Machines service.
				let SA = "'^user:system:serviceaccount:' + object.metadata.name + ':[a-z0-9]([-a-z0-9]*[a-z0-9])?$'"
				content: {
					expression: "object.spec.?owners.orValue([]).all(p, p.matches(\(SA))) && object.spec.?editors.orValue([]).all(p, p == '\(MachinesAPI.principal)' || p.matches(\(SA)))"
					message:    "An Atespace's owners are ServiceAccounts in the namespace of its name, and its editors those and the Machines service."
					messageExpression: "'Atespace ' + request.name + ' may name as owners only the ServiceAccounts of namespace ' + object.metadata.name + ', and as editors those and \(MachinesAPI.principal); ' + object.spec.?owners.orValue([]).filter(p, !p.matches(\(SA))).map(p, p + ' is an owner').join(', ') + (object.spec.?owners.orValue([]).exists(p, !p.matches(\(SA))) && object.spec.?editors.orValue([]).exists(p, !(p == '\(MachinesAPI.principal)' || p.matches(\(SA)))) ? ', ' : '') + object.spec.?editors.orValue([]).filter(p, !(p == '\(MachinesAPI.principal)' || p.matches(\(SA)))).map(p, p + ' is an editor').join(', ') + '.'"
				}
			},
			{
				policy:     "app-groupgrants"
				group:      "authenticator.holos.run"
				resource:   "groupgrants"
				kind:       "GroupGrant"
				reconciler: U.authenticator
				// project-<name> grants groups under /projects/<name>/.
				let Under = "'/projects/' + object.metadata.name.substring(8) + '/'"
				content: {
					expression: "object.metadata.name.startsWith('project-') && size(object.metadata.name) > 8 && object.spec.?groups.orValue([]).all(g, g.startsWith(\(Under)) && size(g) > size(\(Under)))"
					message:    "A GroupGrant is named project-<name> and grants groups under /projects/<name>/ alone."
					messageExpression: "object.metadata.name.startsWith('project-') && size(object.metadata.name) > 8 ? 'GroupGrant ' + request.name + ' may grant only groups under ' + \(Under) + ', and ' + object.spec.?groups.orValue([]).filter(g, !(g.startsWith(\(Under)) && size(g) > size(\(Under)))).join(', ') + ' is not.' : 'A GroupGrant is named project-<name>, for the project whose groups it grants, and ' + request.name + ' is not.'"
				}
			},
		] {
			ValidatingAdmissionPolicy: (P.policy): spec: {
				failurePolicy: "Fail"
				matchConstraints: resourceRules: [{
					apiGroups: [P.group]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					resources: [P.resource, "\(P.resource)/status"]
				}]
				variables: list.Concat([[
					{name: "user", expression: "request.userInfo.username"},
					{name: "status", expression: "has(request.subResource) && request.subResource == 'status'"},
					{name: "writer", expression: "request.userInfo.username in \(json.Marshal([U.argoCD, U.kro]))"},
				], (#InstanceMetadataOnly & {keys: [], exact: [], ownerReferences: false}).variables])
				validations: [
					{
						expression:        "request.operation != 'UPDATE' || !variables.status || variables.user == '\(P.reconciler)'"
						message:           "Only its reconciler may write the status of \(A.#article[P.kind]) \(P.kind)."
						messageExpression: "'Only ' + '\(P.reconciler)' + ' may write the status of \(P.kind) ' + request.name + ', and ' + variables.user + ' is not it.'"
						reason:            "Forbidden"
					},
					{
						expression:        "variables.status || variables.writer || (request.operation == 'UPDATE' && variables.user in \(json.Marshal([P.reconciler, U.garbageCollector])) && variables.metadataOnly) || (request.operation == 'DELETE' && variables.user in \(json.Marshal([U.garbageCollector, U.namespaceController])))"
						message:           "Only Argo CD and KRO may write \(A.#article[P.kind]) \(P.kind), and its reconciler may change only its finalizers and status."
						messageExpression: "variables.user == '\(P.reconciler)' && request.operation == 'UPDATE' ? 'The reconciler may change only the finalizers and the status of \(P.kind) ' + request.name + '.' : 'Only Argo CD and KRO may ' + request.operation.lowerAscii() + ' \(P.kind) ' + request.name + ', and ' + variables.user + ' is neither.'"
						reason:            "Forbidden"
					},
					{
						expression:        "request.operation == 'DELETE' || variables.status || (\(P.content.expression))"
						message:           P.content.message
						messageExpression: P.content.messageExpression
						reason:            "Invalid"
					},
				]
			}
		}

		// app-cluster-bindings refuses a ClusterRoleBinding to admin or edit,
		// by anyone: they are a namespace's roles, and bound cluster-wide they
		// grant every namespace, the platform's included. KRO's own bindings
		// are its write guards'.
		ValidatingAdmissionPolicy: "app-cluster-bindings": spec: {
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

		// app-backend-impersonation refuses delegated impersonation on any
		// Backend while per-App impersonator roles may exist.
		ValidatingAdmissionPolicy: "app-backend-impersonation": spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: ["authenticator.holos.run"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE"]
				resources: ["backends"]
			}]
			validations: [{
				expression:        "!has(object.spec) || !has(object.spec.impersonation)"
				message:           "A Backend may not set spec.impersonation on a cluster with Apps: each App's impersonator role names its creator, and delegated impersonation would let a person act as another."
				messageExpression: "'Backend ' + request.name + ' may not set spec.impersonation on this cluster: each App\\'s impersonator role names its creator, and delegated impersonation would let a person act as another.'"
				reason:            "Forbidden"
			}]
		}

		for P in ["app-writers", "app-record", "app-definition-writers", "app-atespaces", "app-groupgrants", "app-cluster-bindings", "app-backend-impersonation"] {
			ValidatingAdmissionPolicy: (P): metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			ValidatingAdmissionPolicyBinding: (P): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					policyName: P
					validationActions: ["Deny"]
					if P == "app-record" {
						paramRef: {
							name:                    A.params.name
							namespace:               A.params.namespace
							parameterNotFoundAction: "Deny"
						}
					}
				}
			}
		}
	}
}

AppAdmission: #article: {
	Atespace:   "an"
	GroupGrant: "a"
}

// #AppEmailPattern is a creator's email, the RE2 of #Email
// (projects/projects.cue) and of the App's schema.
#AppEmailPattern: "^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+[.][^@[:space:]A-Z]+$"

// #InstanceMetadataOnly are CEL variables, metadataOnly last, that are true of
// an update that changes no spec, no owner reference and no label or
// annotation but those whose keys begin with one of keys or are one of exact:
// what a reconciler may change beside finalizers and status. Before a create
// or a delete it is false.
#InstanceMetadataOnly: {
	keys: [...string]
	exact: [...string]
	// ownerReferences is whether the owner references must stay as they
	// were too; the garbage collector changes them.
	ownerReferences: *true | false
	let Allowed = "(\(json.Marshal(keys)).exists(p, k.startsWith(p)) || k in \(json.Marshal(exact)))"
	let Same = {
		m: string
		let New = "object.metadata.?\(m).orValue({})"
		let Old = "oldObject.metadata.?\(m).orValue({})"
		out: "\(New).all(k, \(Allowed) || (k in \(Old) && \(Old)[k] == \(New)[k])) && \(Old).all(k, \(Allowed) || k in \(New))"
	}
	variables: [{
		name: "metadataOnly"
		expression: strings.Join(list.Concat([[
			"request.operation == 'UPDATE'",
			"has(object.spec) == has(oldObject.spec)",
			"(!has(object.spec) || object.spec == oldObject.spec)",
		], [if ownerReferences {"object.metadata.?ownerReferences.orValue([]) == oldObject.metadata.?ownerReferences.orValue([])"}], [
			"(\((Same & {m: "labels"}).out))",
			"(\((Same & {m: "annotations"}).out))",
		]]), " && ")
	}]
}
