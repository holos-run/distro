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
//     stamps on an instance, which it needs to reconcile, and the garbage
//     collector its finalizers, after a delete in the foreground. A platform owner
//     who tests by hand acts as the service:
//     kubectl --as=system:serviceaccount:machines-api:machines-api.
//   - A Claim or a MachinesAPI, the compositions an App nests: only KRO
//     creates or changes one, as the child of a root, an App, of its own
//     name, whose applyset and instance labels it carries, so a Claim of a
//     name is only ever its root's (KRO's write guards rely on that). The
//     site's owners and system:masters may delete one, beside KRO; only KRO
//     writes its status, and the garbage collector its finalizers.
//   - The ResourceGraphDefinitions of the App, the Claim and the
//     MachinesAPI: only Argo CD, by the kro component's
//     kro-definition-guard, on every cluster with KRO.
//   - An AppKind, which registers a kind of app and its caps: only Argo CD
//     (app-kind-writers); the garbage collector may change its finalizers,
//     and only the Machines service writes its status.
//   - A root's set secrets, machines-api-set-secrets and
//     machines-api-set-owner-secrets, in any namespace: only the External
//     Secrets controller creates or changes one, from the ExternalSecret
//     the root's definition writes (machines-api-set-secret-writers).
//   - An Atespace or a GroupGrant: only Argo CD, for a CUE claim, and KRO, for
//     an App. The reconciler of each, holos-controller and holos-authenticator,
//     and the garbage collector may change finalizers and status alone; a
//     spec field that holos-controller's typed client leaves out at its zero
//     value, such as adopt: false, counts as unchanged (omitEmpty).
//
// What may be written:
//
//   - An App has a spec; its name has the shape and length of a claim's
//     (#Name, projects/projects.cue), takes none of the refused prefixes and
//     is not reserved (reserved, below); its creator's username and email
//     have the shapes of #Username and #Email, its issuer is the cluster's
//     realm, and its organization is the Machines service's.
//   - An Atespace names as owners only ServiceAccounts in the namespace of its
//     own name, and as editors those and the Machines service, and the
//     Holos API server only in the Atespace of a CUE claim whose atespace it
//     edits (HolosAPIClaims); one KRO
//     writes, an App's, never sets spec.adopt.
//   - A GroupGrant, project-<name>, names the platform authenticator's
//     Backend and grants only groups under /projects/<name>/, as the
//     authenticator forwards them: oidc:/projects/<name>/ from its 0.25.0.
//   - No ClusterRoleBinding binds the ClusterRole admin or edit, by anyone
//     (the kro component's kro-cluster-binding-guard).
//   - No Backend of holos-authenticator sets spec.impersonation: delegated
//     impersonation lets a person act as another, and each App's
//     impersonator ClusterRole names its creator, so the two must never be on
//     together.
//
// KRO's writes of an App's children are the write guards' (app.cue, and the
// kro component's crd guard): names, namespaces, roleRefs, subjects and the
// rules of each role.
//
// A CUE claim and an App of one name render objects of the same names, so
// each side refuses to take the other's (README, A claim's name and an
// App's):
//
//   - A claim on an App's name: app-argocd-guard refuses a write by Argo CD
//     to an object of a kind an App's children are, which carries KRO's
//     instance labels of an App, before or after the write, or those of
//     another instance of KRO; app-argocd-namespace-guard refuses its write
//     of any object in an App's Namespace. Argo CD's server-side diff sends
//     each object as a dry run when it compares, so the refusal is the
//     Application's ComparisonError, with the App named, the Application
//     never syncs, and nothing is written, not even its first wave.
//   - An App on a claim's name: the reserved names (app-record) hold every
//     claim of the collection, and the write guard (kro-app-guard) refuses
//     KRO's write to an object that exists without the App's applyset label,
//     such as a removed claim's Namespace, which Argo CD leaves. A removed
//     claim's Quay organization, Orphan, is left in Quay alone, and the App's
//     Organization reports it as a Conflict.
AppAdmission: {
	let K = KRO

	// users are the identities the policies name: the kro component's
	// (KRO.admission.users), and the writers of an App and of the kinds it
	// shares with a claim.
	users: K.admission.users & {
		machinesAPI:   "system:serviceaccount:\(MachinesAPI.namespace):\(MachinesAPI.server)"
		controller:    "system:serviceaccount:\(PlatformController.namespace):\(PlatformController.name)-manager"
		authenticator: "system:serviceaccount:\(PlatformAuthenticator.namespace):\(PlatformAuthenticator.name)"
		// externalSecrets is the External Secrets controller, the chart's
		// ServiceAccount of its release (components/external-secrets), which
		// writes the target of every ExternalSecret.
		externalSecrets: "system:serviceaccount:external-secrets:external-secrets"
	}

	// setSecretWriters is the policy that holds who writes a root's set
	// secrets (MachinesAPI.setApps, MachinesAPI.ownerSetSecrets).
	setSecretWriters: "machines-api-set-secret-writers"

	// writers are who create and change an App: the Machines service alone,
	// until extraction adds Argo CD.
	writers: [users.machinesAPI]
	// deleters are the groups whose members may delete an App, beside its
	// writers: the site's owners, and system:masters, the cluster's
	// break-glass credential.
	deleters: [(PlatformAuthenticator.#Group & {claim: Keycloak.groups.owners.path}).out, "system:masters"]

	// argoCDGuard is the policy that refuses Argo CD's write of an App's
	// object (README, A claim's name and an App's).
	argoCDGuard: "app-argocd-guard"
	// rootPolicy is the policy that keeps a record's spec.root as it was
	// created.
	rootPolicy: "app-record-root"
	// readyPolicy is the policy that holds what machines-api may change in
	// a record it updates: the ready mark, a service's attachments, and a
	// managed Postgres's users and databases.
	readyPolicy: "app-record-ready"
	// readyAnnotation is the mark machines-api writes on a client-made root
	// once the layer workflow has built it (the item
	// workflows-build-and-retire-a-persistence-layer; machines-api 0.37.0).
	readyAnnotation: "machines.holos.run/ready-at"
	// attachmentsAnnotation is the list of apps attached to a managed data
	// service, which machines-api writes on the service's record from the
	// secrets that name its host (machines-api 0.46.0, README Attachments).
	// app-record-ready lets it change this annotation on a service's record
	// alone.
	attachmentsAnnotation: "machines.holos.run/attachments"
	// argoCDNamespaceGuard is the one that refuses Argo CD's write of any
	// object in an App's Namespace, and in a ProjectRoot's.
	argoCDNamespaceGuard: "app-argocd-namespace-guard"

	// instanceKeys and managedBy are the keys KRO stamps on an instance
	// (KRO.admission).
	instanceKeys: K.admission.instanceKeys
	managedBy:    K.admission.managedBy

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
	// the hosts the ingress Gateway and the authenticator answer on, the apps'
	// zone's label (MachinesAPI.label) and the
	// API endpoint's label), every claim of the collection, whichever cluster
	// it selects, and every person of the collection. Not the placeholder claim's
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
				why: "a component of the platform has it"
				names: [for C in registry {C.name}]
			},
			{
				why: "the platform serves a host of that name"
				// Each deployment provider's zone label, from its #Platform
				// (AllProviderPlatforms, components/providers.cue), such as
				// the fly apps' app.
				names: list.Concat([[for H, _ in IngressGateway.hosts {H}], [AteGateway.label], [for _, P in AllProviderPlatforms if P.gateway != _|_ {P.gateway.zone}], [strings.TrimSuffix(PlatformAuthenticator.host, ".\(IngressGateway.domain)")]])
			},
			{
				why: "the platform uses it for a namespace or another name of its own"
				names: [for N, _ in Projects.reserved {N}]
			},
			// The creator client's claims, whether or not they exist yet
			// (MachinesAPI.creatorClient): an App of either name would take
			// the namespace and the role groups the client's workers or its
			// people are given.
			{
				why: "the platform keeps it for the projects of the layer workflow"
				names: [MachinesAPI.creatorClient.claim, MachinesAPI.creatorClient.project]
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

		// app-writers holds who writes an App, a top-level record the
		// Machines service writes, and the Claim and the MachinesAPI it
		// nests, which KRO writes as its children.
		// The resources of every CRD KRO generates on this cluster
		// (KRO.app.crds): the roots', which the Machines service writes, and
		// the rest, which only KRO writes, as a root's children.
		let Plurals = [for C in K.app.crds {strings.Split(C, ".")[0]}]
		let Nested = [for P in Plurals if !list.Contains(K.app.recordPlurals, P) {P}]
		// CreatorIssuer widens app-record's issuer check, where the
		// creator client is on, to a record of the client's: a record of a
		// kind whose creators name the client, its issuer the client's
		// realm, its creator the client's service account user, and the
		// label machines-api sets on the client's records.
		let CC = MachinesAPI.creatorClient
		let CreatorIssuer = [
			if CC.enabled {" || (request.resource.resource in \(json.Marshal(CC.kinds)) && object.spec.?creator.?issuer.orValue('') == '\(CC.issuer)' && object.spec.?creator.?username.orValue('') == '\(CC.username)' && object.metadata.?labels[?'machines.holos.run/creator-client'].orValue('') == '\(CC.name)')"},
			"",
		][0]

		// FormerIssuer lets a record made before the cluster moved to its
		// public names (PublicNames.issuer) be updated while its creator stays
		// as it was: that creator's issuer is the realm's former URL. A new
		// record names the realm's one issuer.
		let FormerIssuer = [
			if PublicNames.issuer {" || (!variables.create && has(oldObject.spec) && has(oldObject.spec.creator) && has(object.spec.creator) && object.spec.creator == oldObject.spec.creator)"},
			"",
		][0]

		// App's own first, then the other roots' (KRO.app.others).
		_appWritersRoots: K.app.rootPlurals[0] & Apps
		ValidatingAdmissionPolicy: "app-writers": spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [AppGroup]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: list.Concat([for P in Plurals {[P, "\(P)/status"]}])
			}]
			variables: list.Concat([[
				{name: "user", expression: "request.userInfo.username"},
				{name: "writer", expression: "request.userInfo.username in \(json.Marshal(A.writers))"},
				{name: "status", expression: "has(request.subResource) && request.subResource == 'status'"},
				// nested is whether the object is a Claim or a MachinesAPI, and
				// what its kind, as a person reads it.
				{name: "nested", expression: "request.resource.resource in \(json.Marshal(Nested))"},
				{name: "what", expression: "request.kind.kind + ' ' + request.name"},
				// rooted is whether a nested instance is a root's child of
				// its own name: it carries KRO's applyset label and the
				// instance labels of a root kind (KRO.app.roots), whose name
				// is its own. KRO stamps those after the template, and no
				// definition can set them.
				{name: "rooted", expression: strings.Join([
					"object.metadata.?labels[?'\(K.applysetLabel)'].orValue('') != ''",
					"object.metadata.?labels[?'\(K.instanceKindLabel)'].orValue('') in \(json.Marshal(K.app.roots))",
					"object.metadata.?labels[?'\(K.instanceGroupLabel)'].orValue('') == '\(AppGroup)'",
					"object.metadata.?labels[?'\(K.instanceNameLabel)'].orValue('') == object.metadata.name",
				], " && ")},
			], (#InstanceMetadataOnly & {keys: A.instanceKeys, exact: [A.managedBy]}).variables, #FinalizersOnly.variables])
			validations: [
				{
					expression:        "request.operation != 'CREATE' || variables.nested || variables.writer"
					message:           "Only the Machines service may create an app record."
					messageExpression: "'Only the Machines service may create ' + variables.what + ', and ' + variables.user + ' is not it: create the app through the Machines service.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'CREATE' || !variables.nested || (variables.user == '\(U.kro)' && variables.rooted)"
					message:           "Only KRO may create a Claim or a MachinesAPI, as the child of an app record of the same name."
					messageExpression: "variables.user == '\(U.kro)' ? 'KRO may create ' + variables.what + ' only as the child of an app record named ' + request.name + ', whose applyset and instance labels it carries.' : 'Only KRO may create ' + variables.what + ', as the child of an app record of the same name, and ' + variables.user + ' is not KRO.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'UPDATE' || !variables.status || variables.user == '\(U.kro)'"
					message:           "Only KRO may write the status of an app record, a Claim or a MachinesAPI."
					messageExpression: "'Only KRO may write the status of ' + variables.what + ', and ' + variables.user + ' is not KRO.'"
					reason:            "Forbidden"
				},
				{
					// The garbage collector takes its finalizer off an App
					// deleted in the foreground, as Argo CD's prune and
					// --cascade=foreground delete.
					expression:        "request.operation != 'UPDATE' || variables.status || variables.nested || variables.writer || (variables.user == '\(U.kro)' && variables.metadataOnly) || (variables.user == '\(U.garbageCollector)' && variables.finalizersOnly)"
					message:           "Only the Machines service may change an app record."
					messageExpression: "variables.user == '\(U.kro)' ? 'KRO may change only the finalizers, the status and its own labels and annotations of ' + variables.what + ', not its spec or other metadata.' : 'Only the Machines service may change ' + variables.what + ', and ' + variables.user + ' is not it.'"
					reason:            "Forbidden"
				},
				{
					// KRO applies a nested instance's spec from its root's
					// definition, and stamps its own labels on it as an
					// instance; it stays its root's child.
					expression:        "request.operation != 'UPDATE' || variables.status || !variables.nested || (variables.user == '\(U.kro)' && variables.rooted) || (variables.user == '\(U.garbageCollector)' && variables.finalizersOnly)"
					message:           "Only KRO may change a Claim or a MachinesAPI, which stays the child of the app record of its name."
					messageExpression: "variables.user == '\(U.kro)' ? 'KRO may change ' + variables.what + ' only as the child of the app record named ' + request.name + ', whose applyset and instance labels it keeps.' : 'Only KRO may change ' + variables.what + ', and ' + variables.user + ' is not KRO.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'DELETE' || variables.nested || variables.writer || request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(A.deleters)))"
					message:           "Only the Machines service and the platform's owners may delete an app record."
					messageExpression: "'Only the Machines service and the platform\\'s owners may delete ' + variables.what + ', and ' + variables.user + ' is neither.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.operation != 'DELETE' || !variables.nested || variables.user == '\(U.kro)' || request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(A.deleters)))"
					message:           "Only KRO and the platform's owners may delete a Claim or a MachinesAPI: delete the app record that nests it. Deleting either deletes what it made, the app's namespace or its Quay organization and images."
					messageExpression: "'Only KRO and the platform\\'s owners may delete ' + variables.what + ', and ' + variables.user + ' is neither: delete the app record ' + request.name + ', which nests it. Deleting either deletes what it made, the app\\'s namespace or its Quay organization and images.'"
					reason:            "Forbidden"
				},
			]
		}

		// app-record holds what an App says: its spec, its name and its
		// creator. The name is checked when the App is created, as it cannot
		// change, so a name reserved later leaves an existing App to its
		// reconcilers. It holds every root kind's record the same
		// (KRO.app.rootPlurals): each is a record the Machines service writes
		// with the same spec, whose name is an app's, and machines-api passes
		// this policy's refusals on to fly (fly-chooses-a-kind).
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
				resources: K.app.recordPlurals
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
					expression:        "has(object.spec)"
					message:           "An app record needs a spec that names its creator and its organization, and this one has none."
					messageExpression: "request.kind.kind + ' ' + request.name + ' needs a spec that names its creator and its organization, and has none.'"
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
				// The creator signed in to this cluster's realm: the service
				// records the issuer of the token it verified. The creator
				// client's records (MachinesAPI.creatorClient) name its
				// service account user, of its own realm, which may be
				// another cluster's, and its label, which the service alone
				// writes, at the create.
				{
					expression:        "!has(object.spec) || object.spec.?creator.?issuer.orValue('') == '\(Keycloak.issuer)'\(CreatorIssuer)\(FormerIssuer)"
					message:           "An app record's creator signed in to \(Keycloak.issuer), the realm of this cluster."
					messageExpression: "'The creator\\'s issuer ' + (has(object.spec) ? object.spec.?creator.?issuer.orValue('') : '') + ' is not \(Keycloak.issuer), the realm of this cluster.'"
					reason:            "Invalid"
				},
				{
					expression:        "!has(object.spec) || object.spec.?org.orValue('') == '\(MachinesAPI.organization)'"
					message:           "An app record is in the organization \(MachinesAPI.organization), the Machines service's on this cluster."
					messageExpression: "request.kind.kind + ' ' + request.name + ' is not in the organization \(MachinesAPI.organization), the Machines service\\'s on this cluster.'"
					reason:            "Invalid"
				},
			]
		}

		// app-record-root keeps a record's root as it was created (the
		// Preview_Environments planning project, sets-of-related-claims): a
		// member names its root in spec.root, and the set is that field
		// alone, so a member never moves to another root, leaves its set or
		// joins one after its create, whoever writes it. Every root kind's
		// record (KRO.app.rootPlurals), so a member kind's too, once it is a
		// root kind of its own. A policy of its own, so app-record, which
		// machines-api passes the refusals of on to fly, is unchanged.
		ValidatingAdmissionPolicy: (A.rootPolicy): spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [AppGroup]
				apiVersions: ["*"]
				operations: ["UPDATE"]
				resources: K.app.recordPlurals
			}]
			variables: [
				{name: "hadRoot", expression: "has(oldObject.spec) && has(oldObject.spec.root)"},
				{name: "hasRoot", expression: "has(object.spec) && has(object.spec.root)"},
				// rootUID is the UID of the root a member joined, which
				// machines-api writes at its create
				// (MachinesAPI.sets.rootUIDAnnotation): a member is a member
				// only of the live root of that UID, so it never moves to a
				// root made again under the same name either.
				{name: "oldRootUID", expression: "oldObject.metadata.?annotations[?'\(MachinesAPI.sets.rootUIDAnnotation)'].orValue('')"},
				{name: "newRootUID", expression: "object.metadata.?annotations[?'\(MachinesAPI.sets.rootUIDAnnotation)'].orValue('')"},
			]
			validations: [{
				expression:        "variables.hadRoot == variables.hasRoot && (!variables.hasRoot || object.spec.root == oldObject.spec.root)"
				message:           "An app record's root cannot change once it is created."
				messageExpression: "'The root of ' + request.kind.kind + ' ' + request.name + ' cannot change once it is created: destroy the app and create it again with the root it needs.'"
				reason:            "Invalid"
			}, {
				expression:        "variables.oldRootUID == variables.newRootUID"
				message:           "An app record's root UID cannot change once it is created."
				messageExpression: "'The root UID of ' + request.kind.kind + ' ' + request.name + ' cannot change once it is created: destroy the app and create it again under the root it needs.'"
				reason:            "Invalid"
			}]
		}

		// app-record-ready holds what the Machines service changes when it
		// updates a root's record (the item
		// workflows-build-and-retire-a-persistence-layer): the ready mark,
		// readyAnnotation, on any record; the attachments,
		// attachmentsAnnotation, on a managed data service's; and
		// spec.postgres.users and spec.postgres.databases on a managed
		// Postgres's, which fly mpg users and fly mpg databases change
		// (machines-api 0.47.0, README Users and databases), and which
		// data-service-record checks. It creates and deletes records, and
		// patches one only for these, from 0.37.0, which needs patch on the
		// records (appKinds.marksReady). So the rest of its spec, its labels,
		// other annotations, finalizers and owners stay as they were,
		// whatever its grant. KRO's writes and the status subresource are
		// other users' or not matched.
		let PGPlurals = [for _, DK in DataServices.kinds if DK.product == "postgres" {DK.record.plural}]
		ValidatingAdmissionPolicy: (A.readyPolicy): spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [AppGroup]
				apiVersions: ["*"]
				operations: ["UPDATE"]
				resources: K.app.recordPlurals
			}]
			matchConditions: [{
				name:       "machines-api"
				expression: "request.userInfo.username in \(json.Marshal(A.writers)) && !has(request.subResource)"
			}]
			variables: [
				{name: "oldAnn", expression: "oldObject.metadata.?annotations.orValue({})"},
				{name: "newAnn", expression: "object.metadata.?annotations.orValue({})"},
				// mine is an annotation machines-api may change on this record:
				// the ready mark on any record, and the attachments on a
				// managed data service's.
				{name: "mine", expression: "['\(A.readyAnnotation)'] + (request.resource.resource in \(json.Marshal([for S in K.app.services {S.plural}])) ? ['\(A.attachmentsAnnotation)'] : [])"},
				// pg is whether the record is a managed Postgres's, whose
				// spec.postgres users and databases machines-api changes:
				// pgKeys, and no other key of the spec or of spec.postgres.
				{name: "pg", expression: "request.resource.resource in \(json.Marshal(PGPlurals))"},
				{name: "oldSpec", expression: "oldObject.?spec.orValue({})"},
				{name: "newSpec", expression: "object.?spec.orValue({})"},
				// Only a managed Postgres's spec.postgres is its users and
				// databases; another kind's, such as onyx-root-v2's
				// parameter, is a string, compared with the rest of the
				// spec.
				{name: "oldPG", expression: "variables.pg ? variables.oldSpec.?postgres.orValue({}) : {}"},
				{name: "newPG", expression: "variables.pg ? variables.newSpec.?postgres.orValue({}) : {}"},
				{name: "pgKeys", expression: "variables.pg ? ['users', 'databases'] : []"},
			]
			validations: [{
				expression: strings.Join([
					"variables.newSpec.all(k, (variables.pg && k == 'postgres') || (k in variables.oldSpec && variables.newSpec[k] == variables.oldSpec[k]))",
					"variables.oldSpec.all(k, (variables.pg && k == 'postgres') || k in variables.newSpec)",
					"variables.newPG.all(k, k in variables.pgKeys || (k in variables.oldPG && variables.newPG[k] == variables.oldPG[k]))",
					"variables.oldPG.all(k, k in variables.pgKeys || k in variables.newPG)",
					"object.metadata.?labels.orValue({}) == oldObject.metadata.?labels.orValue({})",
					"object.metadata.?finalizers.orValue([]) == oldObject.metadata.?finalizers.orValue([])",
					"object.metadata.?ownerReferences.orValue([]) == oldObject.metadata.?ownerReferences.orValue([])",
					"variables.newAnn.all(k, k in variables.mine || (k in variables.oldAnn && variables.oldAnn[k] == variables.newAnn[k]))",
					"variables.oldAnn.all(k, k in variables.mine || k in variables.newAnn)",
				], " && ")
				message:           "The Machines service may change only an app record's ready mark, a managed data service's attachments, and a managed Postgres's users and databases."
				messageExpression: "'The Machines service may change only the annotations ' + variables.mine.join(', ') + (variables.pg ? ' and spec.postgres.users and spec.postgres.databases' : '') + ' of ' + request.kind.kind + ' ' + request.name + '; the rest of its spec, its labels, other annotations, finalizers and owners stay as they were.'"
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
				// Atespace's name, and editors those or the Machines service,
				// and the Holos API server in the Atespace of a CUE claim whose
				// atespace it edits (HolosAPI.atespaces) and in no other: own is
				// the prefix of such a principal, compared as a string so
				// that the name is never read as a pattern, and holosAPI the
				// names of those claims on this cluster, where it runs holos-api.
				// An App is never one, and its name is never a claim's.
				// workloads are the names of the claims whose atespace
				// capabilities-controller edits (Capabilities.atespaces), in
				// the same way.
				//
				// ofRoot is whether KRO made the Atespace for the console
				// project's root of its name, by the instance labels KRO
				// stamps, which no definition can set: where a root has one
				// (ProjectRoot.sites), holos-api edits it too.
				variables: [
					{name: "own", expression: "'user:system:serviceaccount:' + object.metadata.name + ':'"},
					{name: "holosAPI", expression: json.Marshal(HolosAPIClaims)},
					if CC.enabled {name: "workloads", expression: json.Marshal(list.SortStrings([for NAME, _ in Capabilities.atespaces {NAME}]))},
					if ProjectRoot.sites.enabled {
						name: "ofRoot"
						expression: strings.Join([
							"object.metadata.?labels[?'\(K.applysetLabel)'].orValue('') != ''",
							"object.metadata.?labels[?'\(K.instanceKindLabel)'].orValue('') == '\(ProjectRoot.kind)'",
							"object.metadata.?labels[?'\(K.instanceGroupLabel)'].orValue('') == '\(ProjectRoot.group)'",
							"object.metadata.?labels[?'\(K.instanceNamespaceLabel)'].orValue('') == ''",
							"object.metadata.?labels[?'\(K.instanceNameLabel)'].orValue('') == object.metadata.name",
						], " && ")
					},
				]
				// omitEmpty are the spec fields holos-controller's typed
				// client drops at their zero values when it adds its
				// finalizer with an Update (AtespaceSpec, omitempty): an
				// adopt of false and an empty editors list mean what their
				// absence means.
				omitEmpty: {adopt: false, editors: []}
				let OWN = "(p.startsWith(variables.own) && p.substring(size(variables.own)).matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'))"
				let EDITED = [if ProjectRoot.sites.enabled {"(object.metadata.name in variables.holosAPI || variables.ofRoot)"}, "object.metadata.name in variables.holosAPI"][0]
				let CC = Capabilities.controller
				let WED = [if CC.enabled {" || (p == '\(CC.principal)' && object.metadata.name in variables.workloads)"}, ""][0]
				let WMSG = [if CC.enabled {" + (object.metadata.name in variables.workloads ? ' and \(CC.principal)' : '')"}, ""][0]
				let ED = "(p == '\(MachinesAPI.principal)' || (p == '\(HolosAPI.principal)' && \(EDITED))\(WED) || \(OWN))"
				content: {
					expression: "object.spec.?owners.orValue([]).all(p, \(OWN)) && object.spec.?editors.orValue([]).all(p, \(ED))"
					message:    "An Atespace's owners are ServiceAccounts in the namespace of its name, and its editors those and the Machines service, and the Holos API server where it edits the claim's atespace."
					messageExpression: "'Atespace ' + request.name + ' may name as owners only the ServiceAccounts of namespace ' + object.metadata.name + ', and as editors those and \(MachinesAPI.principal)' + (\(EDITED) ? ' and \(HolosAPI.principal)' : '')\(WMSG) + '; ' + object.spec.?owners.orValue([]).filter(p, !\(OWN)).map(p, p + ' is an owner').join(', ') + (object.spec.?owners.orValue([]).exists(p, !\(OWN)) && object.spec.?editors.orValue([]).exists(p, !\(ED)) ? ', ' : '') + object.spec.?editors.orValue([]).filter(p, !\(ED)).map(p, p + ' is an editor').join(', ') + '.'"
				}
				// KRO writes an App's Atespace, which never adopts an atespace
				// it did not make (AppDifferences, app.cue); only a claim's,
				// which Argo CD writes, takes over the one its hook Job made.
				extra: [{
					expression:        "variables.user != '\(U.kro)' || !object.spec.?adopt.orValue(false)"
					message:           "KRO may not write an Atespace with spec.adopt: an App never takes over an atespace it did not make."
					messageExpression: "'KRO may not write Atespace ' + request.name + ' with spec.adopt: an App never takes over an atespace it did not make.'"
				}]
			},
			{
				policy:     "app-groupgrants"
				group:      "authenticator.holos.run"
				resource:   "groupgrants"
				kind:       "GroupGrant"
				reconciler: U.authenticator
				// A GroupGrant names one of two Backends:
				//
				//   - kubectl's, PlatformAuthenticator.backend: project-<name>
				//     grants groups under /projects/<name>/, as the
				//     authenticator forwards them (PlatformAuthenticator.#Group).
				//   - the delegated writes' writes Backend
				//     (PlatformAuthenticator.delegatedWrites.writes):
				//     <name>.delegated-writes grants exactly the owner group of
				//     project <name> (DelegatedWrites.#ownerGroup), the one
				//     group a record for that project carries. The dot keeps it
				//     apart from any claim's grant, as project-<name> has none.
				//
				// No GroupGrant names the first-write Backend, whose one group
				// is the claimers group, nor any other: a grant there would let
				// the Backend forward a group the delegated writes never name,
				// /platform/owners among them (Delegated_Writes interview Q4).
				// The second only where the cluster serves the ProjectRoot
				// (ProjectRoot.enabled), whose roots are the projects of
				// delegated writes; elsewhere kubectl's alone, as before.
				let WOn = ProjectRoot.enabled
				let Under = "'\(PlatformAuthenticator.oidcNames.group)/projects/' + object.metadata.name.substring(8) + '/'"
				let W = PlatformAuthenticator.delegatedWrites.writes.backend
				let WSuffix = ".\(W)"
				let WProject = "object.metadata.name.substring(0, size(object.metadata.name) - \(len(WSuffix)))"
				let WGroup = "'\((DelegatedWrites.#ownerGroup & {project: "'+\(WProject)+'"}).out)'"
				variables: [if WOn {name: "backend", expression: "object.spec.?backendRef.?name.orValue('')"}]
				// holos-authenticator writes only a GroupGrant's status, and
				// GroupGrantSpec has no field tagged omitempty.
				omitEmpty: {}
				extra: [if WOn {
					expression:        "variables.backend in ['\(PlatformAuthenticator.backend)', '\(W)']"
					message:           "A GroupGrant names the Backend \(PlatformAuthenticator.backend), kubectl's, or \(W), the delegated writes'."
					messageExpression: "'GroupGrant ' + request.name + ' names the Backend ' + variables.backend + ', and a GroupGrant names \(PlatformAuthenticator.backend), kubectl\\'s, or \(W), the delegated writes\\'.'"
				}, if !WOn {
					expression:        "object.spec.?backendRef.?name.orValue('') == '\(PlatformAuthenticator.backend)'"
					message:           "A GroupGrant names the Backend \(PlatformAuthenticator.backend), the platform authenticator's one."
					messageExpression: "'GroupGrant ' + request.name + ' names the Backend ' + object.spec.?backendRef.?name.orValue('') + ', and a GroupGrant names \(PlatformAuthenticator.backend), the platform authenticator\\'s one.'"
				}]
				let KubectlOK = "object.metadata.name.startsWith('project-') && size(object.metadata.name) > 8 && object.spec.?groups.orValue([]).all(g, g.startsWith(\(Under)) && size(g) > size(\(Under)))"
				let KubectlMessage = "object.metadata.name.startsWith('project-') && size(object.metadata.name) > 8 ? 'GroupGrant ' + request.name + ' may grant only groups under ' + \(Under) + ', and ' + object.spec.?groups.orValue([]).filter(g, !(g.startsWith(\(Under)) && size(g) > size(\(Under)))).join(', ') + ' is not.' : 'A GroupGrant is named project-<name>, for the project whose groups it grants, and ' + request.name + ' is not.'"
				let WNamed = "object.metadata.name.endsWith('\(WSuffix)') && \(WProject).matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')"
				let WritesOK = "\(WNamed) && object.spec.?groups.orValue([]) == [\(WGroup)]"
				let WritesMessage = "\(WNamed) ? 'GroupGrant ' + request.name + ' for the Backend \(W) grants exactly ' + \(WGroup) + ', the owner group of project ' + \(WProject) + ', and grants ' + object.spec.?groups.orValue([]).join(', ') + '.' : 'A GroupGrant for the Backend \(W) is named <project>\(WSuffix), and ' + request.name + ' is not.'"
				if WOn {content: {
					expression:        "variables.backend == '\(W)' ? (\(WritesOK)) : (\(KubectlOK))"
					message:           "A GroupGrant is named project-<name> and grants groups under \(PlatformAuthenticator.oidcNames.group)/projects/<name>/ alone, or, for the Backend \(W), is named <name>\(WSuffix) and grants the owner group of project <name> alone."
					messageExpression: "variables.backend == '\(W)' ? (\(WritesMessage)) : (\(KubectlMessage))"
				}}
				if !WOn {content: {
					expression:        KubectlOK
					message:           "A GroupGrant is named project-<name> and grants groups under \(PlatformAuthenticator.oidcNames.group)/projects/<name>/ alone."
					messageExpression: KubectlMessage
				}}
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
				], (#FinalizersOnly & {omitEmpty: P.omitEmpty}).variables, P.variables])
				validations: list.Concat([[
					{
						expression:        "request.operation != 'UPDATE' || !variables.status || variables.user == '\(P.reconciler)'"
						message:           "Only its reconciler may write the status of \(A.#article[P.kind]) \(P.kind)."
						messageExpression: "'Only ' + '\(P.reconciler)' + ' may write the status of \(P.kind) ' + request.name + ', and ' + variables.user + ' is not it.'"
						reason:            "Forbidden"
					},
					{
						expression:        "variables.status || variables.writer || (request.operation == 'UPDATE' && variables.user in \(json.Marshal([P.reconciler, U.garbageCollector])) && variables.finalizersOnly) || (request.operation == 'DELETE' && variables.user in \(json.Marshal([U.garbageCollector, U.namespaceController])))"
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
				], [for X in P.extra {
					expression:        "request.operation == 'DELETE' || variables.status || (\(X.expression))"
					message:           X.message
					messageExpression: X.messageExpression
					reason:            "Invalid"
				}]])
			}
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

		// app-argocd-guard and app-argocd-namespace-guard refuse Argo CD's
		// write of an App's object: a CUE claim of an App's name renders
		// objects of the same names, and its Application would otherwise take
		// them over, or prune them. Both match Argo CD's application
		// controller alone, so KRO, the reconcilers and the admin are not
		// matched.
		//
		// app-argocd-guard matches the kinds of the App's children, as the
		// write guard does (app.cue), and refuses an object that carries an
		// App's instance labels, before or after the write, or those of
		// another instance of KRO with KRO's applyset label. An ApplySet of
		// another tool, such as kubectl's, carries no kro.run/ label and is
		// not refused.
		let L = {
			kind:     K.instanceKindLabel
			group:    K.instanceGroupLabel
			name:     K.instanceNameLabel
			applyset: K.applysetLabel
		}

		// AppOf is CEL true of a map of labels that are the child of an App
		// or of a composition it nests (KRO.app.kinds): the Namespace is the
		// Claim's.
		let AppOf = {
			in:  string
			out: "(\(in)[?'\(L.kind)'].orValue('') in \(json.Marshal(K.app.kinds)) && \(in)[?'\(L.group)'].orValue('') == '\(K.app.group)')"
		}

		// KROOf is CEL true of a map of labels that are any KRO instance's
		// child's: KRO's applyset label with its instance labels.
		let KROOf = {
			in:  string
			out: "(\(in)[?'\(L.applyset)'].orValue('') != '' && \(in)[?'\(L.kind)'].orValue('') != '')"
		}
		let Old = "variables.oldLabels"
		let New = "variables.newLabels"
		let NS = "variables.nsLabels"
		let Where = "request.kind.kind + ' ' + (has(request.namespace) && request.namespace != '' && request.kind.kind != 'Namespace' ? request.namespace + '/' : '') + request.name"
		let Labels = [
			{name: "oldLabels", expression: "request.operation == 'CREATE' || oldObject == null ? {} : oldObject.metadata.?labels.orValue({})"},
			{name: "newLabels", expression: "request.operation == 'DELETE' || object == null ? {} : object.metadata.?labels.orValue({})"},
			{name: "held", expression: "\((AppOf & {in: Old}).out) || \((AppOf & {in: New}).out)"},
			{name: "op", expression: "request.operation.lowerAscii()"},
		]
		let Rename = "Rename the claim, or have a platform owner delete the App first (holos/README.md, A claim\\'s name and an App\\'s)."
		ValidatingAdmissionPolicy: (A.argoCDGuard): spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: _appDefinition.resources.ValidatingAdmissionPolicy[K.app.guard.machinesAPI.policy].spec.matchConstraints.resourceRules
			matchConditions: [{
				name:       "argocd"
				expression: "request.userInfo.username == '\(U.argoCD)'"
			}]
			variables: list.Concat([Labels, [
				{name: "app", expression: "\((AppOf & {in: Old}).out) ? \(Old)[?'\(L.name)'].orValue('') : \(New)[?'\(L.name)'].orValue('')"},
				{name: "kro", expression: "\((KROOf & {in: Old}).out) ? \(Old) : \((KROOf & {in: New}).out) ? \(New) : {}"},
			]])
			validations: [
				{
					expression:        "!variables.held"
					message:           "The object belongs to an App, which KRO manages; a CUE claim of the same name cannot take it, and Argo CD may not write it."
					messageExpression: "\(Where) + ' belongs to App ' + variables.app + ', which KRO manages; a CUE claim of the same name cannot take it, and Argo CD may not ' + variables.op + ' it. \(Rename)'"
					reason:            "Forbidden"
				},
				{
					expression:        "variables.held || size(variables.kro) == 0"
					message:           "The object belongs to an instance of KRO, and Argo CD may not write it."
					messageExpression: "\(Where) + ' belongs to ' + variables.kro[?'\(L.kind)'].orValue('') + ' ' + variables.kro[?'\(L.name)'].orValue('') + ', an instance KRO manages (\(L.applyset)=' + variables.kro[?'\(L.applyset)'].orValue('') + '), and Argo CD may not ' + variables.op + ' it.'"
					reason:            "Forbidden"
				},
			]
		}

		// app-argocd-namespace-guard matches every namespaced resource, so
		// that the claim's objects of kinds no App child is, such as a
		// StatefulSet of its own manifests, are refused in an App's Namespace
		// too, whatever order Argo CD writes them in. Its one check reads the
		// labels of the Namespace the object is in, which the API server has
		// at hand; a Namespace and a cluster-scoped object are not matched,
		// and a write in a namespace that does not exist is refused before
		// admission policies run.
		ValidatingAdmissionPolicy: (A.argoCDNamespaceGuard): spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: ["*"]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["*"]
				scope: "Namespaced"
			}]
			matchConditions: [{
				name:       "argocd"
				expression: "request.userInfo.username == '\(U.argoCD)'"
			}]
			variables: list.Concat([[
				{name: "nsLabels", expression: "namespaceObject == null ? {} : namespaceObject.metadata.?labels.orValue({})"},
				// fromGit is a write Argo CD may make in a console project's
				// namespace: of a contract kind its package marks for git
				// (Contracts, components/console-project-root.cue), and of the
				// status and the operation of an owner's Application there,
				// whose spec project-root-applications holds.
				if ProjectRoot.enabled {
					name:       "fromGit"
					expression: "request.?subResource.orValue('') == '' && (request.resource.group + '/' + request.resource.resource in \(json.Marshal(ProjectRoot.git.kinds)) || (request.operation == 'UPDATE' && request.resource.group == 'argoproj.io' && request.resource.resource == 'applications'))"
				},
			], Labels])
			validations: [{
				// An object that is the App's own is app-argocd-guard's to
				// refuse, with the message that says so.
				expression:        "!\((AppOf & {in: NS}).out) || variables.held"
				message:           "The object is in the Namespace of an App, which KRO manages; a CUE claim of the same name cannot write in it."
				messageExpression: "\(Where) + ' is in Namespace ' + request.namespace + ', which belongs to App ' + \(NS)[?'\(L.name)'].orValue('') + ' and KRO manages; a CUE claim of the same name cannot write in it, and Argo CD may not ' + variables.op + ' it. \(Rename)'"
				reason:            "Forbidden"
			},
				// The Namespace of a console project's root, a ProjectRoot,
				// on a cluster that serves the kind: KRO stamps the root's
				// kind on it, and only a root's Namespace carries
				// ProjectRoot.namespaceLabel (kro-child-guard). A CUE claim
				// of the same name, which project-root-names refuses only
				// while the claim is in the render, cannot write in it. The
				// contract kinds marked for git pass, which the project's
				// owners sync from a repository of theirs (ProjectRoot.git).
				if ProjectRoot.enabled {
					let PR = ProjectRoot
					expression:        "!(\(NS)[?'\(L.kind)'].orValue('') == '\(PR.kind)' && \(NS)[?'\(L.group)'].orValue('') == '\(PR.group)') && !(\(NS)[?'\(PR.namespaceLabel)'].hasValue()) || variables.fromGit"
					message:           "The object is in the Namespace of a console project, a \(PR.kind), which KRO manages; a CUE claim of the same name cannot write in it."
					messageExpression: "\(Where) + ' is in Namespace ' + request.namespace + ', which belongs to \(PR.kind) ' + request.namespace + ', a console project, and KRO manages; a CUE claim of the same name cannot write in it, and Argo CD may not ' + variables.op + ' it. From git it may write the kinds \(strings.Join(ProjectRoot.git.kinds, ", ")) alone there (docs/project-git.md). Rename the claim, or have the project released first.'"
					reason:            "Forbidden"
				}]
		}

		// app-kind-writers holds who writes an AppKind, which registers a
		// kind of app and its caps (AppKinds, components/app-kinds.cue):
		// only Argo CD, whose writes are the render, creates, changes or
		// deletes one, and the garbage collector may change its finalizers;
		// only the Machines service writes its status, the Ready condition.
		// A kind's definition is the kro component's kro-definition-guard's,
		// which only Argo CD passes too. It matches no object until the
		// release that serves the AppKind kind is synced.
		ValidatingAdmissionPolicy: "app-kind-writers": spec: {
			failurePolicy: "Fail"
			matchConstraints: resourceRules: [{
				apiGroups: [AppGroup]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				// A DataServiceKind, which registers a kind of managed data
				// service (DataServices, components/data-services.cue), the
				// same, from the release that serves it.
				resources: ["appkinds", "appkinds/status", if MachinesAPI.dataServiceKinds.released for R in ["dataservicekinds", "dataservicekinds/status"] {R}]
			}]
			variables: list.Concat([[
				{name: "user", expression: "request.userInfo.username"},
				{name: "status", expression: "has(request.subResource) && request.subResource == 'status'"},
			], #FinalizersOnly.variables])
			validations: [
				{
					expression:        "variables.status || variables.user == '\(U.argoCD)' || (variables.user == '\(U.garbageCollector)' && variables.finalizersOnly)"
					if !MachinesAPI.dataServiceKinds.released {
						message:           "Only Argo CD may write an AppKind."
						messageExpression: "'Only Argo CD may write an AppKind, and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.name + ': a kind sets the caps of every app made from it, so it is the platform\\'s render alone.'"
					}
					if MachinesAPI.dataServiceKinds.released {
						message:           "Only Argo CD may write an AppKind or a DataServiceKind."
						messageExpression: "'Only Argo CD may write ' + (request.kind.kind == 'AppKind' ? 'an AppKind' : 'a ' + request.kind.kind) + ', and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' ' + request.name + ': a kind sets the caps of every record made from it, so it is the platform\\'s render alone.'"
					}
					reason:            "Forbidden"
				},
				{
					expression:        "!variables.status || variables.user == '\(U.machinesAPI)'"
					if !MachinesAPI.dataServiceKinds.released {
						message:           "Only the Machines service may write the status of an AppKind."
						messageExpression: "'Only the Machines service may write the status of AppKind ' + request.name + ', and ' + variables.user + ' is not it.'"
					}
					if MachinesAPI.dataServiceKinds.released {
						message:           "Only the Machines service may write the status of an AppKind or a DataServiceKind."
						messageExpression: "'Only the Machines service may write the status of ' + request.kind.kind + ' ' + request.name + ', and ' + variables.user + ' is not it.'"
					}
					reason:            "Forbidden"
				},
			]
		}

		// data-service-record holds what a managed data service's record
		// says beside what app-record holds (DataServices,
		// components/data-services.cue): its kind's label, product and
		// plan, the plan's resources, which size its pods and volume, and,
		// for postgres, at most maxUsers users and maxDatabases databases,
		// each named once and none of the names the definition keeps. Only
		// the Machines service writes a record (app-writers), and it writes
		// these from the kind; the policy keeps a record to the kind the
		// platform rendered. It checks a create and an update that changes
		// the spec, so KRO's writes of finalizers and status pass on a
		// record made before a plan was dropped.
		if len(K.app.services) > 0 {
			let DS = DataServices
			let PG = DS.postgres
			// Kinds are the kinds by their record plural, each a map of
			// strings alone, as the API server's CEL takes a literal: its
			// name, its product, and each plan as plan:<id>, its cpu,
			// memoryMB and diskGB joined by |.
			let Kinds = {
				for _, DK in DS.kinds {
					(DK.record.plural): {
						name:    DK.name
						product: DK.product
						for PL in DK.plans {"plan:\(PL.id)": "\(PL.cpu)|\(PL.memoryMB)|\(PL.diskGB)"}
					}
				}
			}
			let Names = {
				what: string
				list: string
				reserved: [...string]
				max: int
				out: [
					{
						expression:        "size(\(list)) <= \(max)"
						messageExpression: "request.kind.kind + ' ' + request.name + ' has ' + string(size(\(list))) + ' \(what)s, and a service has at most \(max).'"
					},
					{
						expression:        "\(list).all(x, \(list).filter(y, y.name == x.name).size() == 1)"
						messageExpression: "request.kind.kind + ' ' + request.name + ' names a \(what) twice.'"
					},
					{
						expression:        "\(list).all(x, !(x.name in \(json.Marshal(reserved))))"
						messageExpression: "request.kind.kind + ' ' + request.name + ' names the \(what) ' + \(list).filter(x, x.name in \(json.Marshal(reserved)))[0].name + ', which the service keeps for its own: \(strings.Join(reserved, ", ")).'"
					},
				]
			}
			ValidatingAdmissionPolicy: "data-service-record": spec: {
				failurePolicy: "Fail"
				matchConstraints: resourceRules: [{
					apiGroups: [AppGroup]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					resources: [for S in K.app.services {S.plural}]
				}]
				matchConditions: [{
					name:       "spec-written"
					expression: "request.operation == 'CREATE' || !has(object.spec) || !has(oldObject.spec) || object.spec != oldObject.spec"
				}]
				variables: [
					{name: "kinds", expression: json.Marshal(Kinds)},
					{name: "kind", expression: "variables.kinds[request.resource.resource]"},
					{name: "plan", expression: "object.?spec.?plan.orValue('')"},
					{name: "users", expression: "object.?spec.?postgres.?users.orValue([])"},
					{name: "databases", expression: "object.?spec.?postgres.?databases.orValue([])"},
				]
				validations: [for X in list.Concat([[
					{
						expression:        "object.metadata.?labels[?'\(DS.kindLabel)'].orValue('') == variables.kind['name']"
						messageExpression: "request.kind.kind + ' ' + request.name + ' is not labelled \(DS.kindLabel): ' + variables.kind['name'] + ', its DataServiceKind.'"
					},
					{
						expression:        "object.?spec.?product.orValue('') == variables.kind['product']"
						messageExpression: "request.kind.kind + ' ' + request.name + ' is not of the product ' + variables.kind['product'] + ', its kind\\'s.'"
					},
					{
						expression:        "('plan:' + variables.plan) in variables.kind"
						messageExpression: "request.kind.kind + ' ' + request.name + ' names the plan ' + variables.plan + ', which kind ' + variables.kind['name'] + ' does not offer.'"
					},
					{
						expression:        "!(('plan:' + variables.plan) in variables.kind) || object.?spec.?resources.?cpu.orValue('') + '|' + string(object.?spec.?resources.?memoryMB.orValue(0)) + '|' + string(object.?spec.?resources.?diskGB.orValue(0)) == variables.kind['plan:' + variables.plan]"
						messageExpression: "request.kind.kind + ' ' + request.name + '\\'s resources are not those of its plan ' + variables.plan + '.'"
					},
					// A postgres record's major version is the pinned image's,
					// the one its definition runs, at the create.
					{
						expression:        "request.operation != 'CREATE' || variables.kind['product'] != 'postgres' || object.?spec.?postgres.?majorVersion.orValue(\(DS.majorVersion)) == \(DS.majorVersion)"
						messageExpression: "request.kind.kind + ' ' + request.name + ' asks for PostgreSQL ' + string(object.?spec.?postgres.?majorVersion.orValue(0)) + ', and the platform runs PostgreSQL \(DS.majorVersion) alone.'"
					},
				], (Names & {what: "user", list: "variables.users", reserved: PG.reservedUsers, max: PG.maxUsers}).out,
					(Names & {what: "database", list: "variables.databases", reserved: PG.reservedDatabases, max: PG.maxDatabases}).out,
				]) {
					X
					reason: "Invalid"
				}]
			}
			ValidatingAdmissionPolicy: "data-service-record": metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
			ValidatingAdmissionPolicyBinding: "data-service-record": {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					policyName: "data-service-record"
					validationActions: ["Deny"]
				}
			}
		}

		// machines-api-set-secret-writers holds who writes a root's set
		// secrets, machines-api-set-secrets and
		// machines-api-set-owner-secrets, in any namespace (MachinesAPI.setApps,
		// components/machines-api.cue). machines-api gives their keys to a
		// root's members at boot, and lets a member attach a managed service
		// with no root that the set secret names when the root's creator
		// made it (machines-api, attachments.go), so what they say must be
		// the platform's: a root's definition writes an ExternalSecret,
		// whose controller writes the Secret. A Claim binds the root's
		// editors to the ClusterRole edit in its namespace, which may write
		// Secrets; those groups are empty for a client's root, and this
		// policy holds even when they are not.
		//
		// Only the External Secrets controller creates or changes one; the
		// garbage collector may change its finalizers and owner references
		// alone, and delete it once its ExternalSecret is gone, as the
		// namespace controller may with its namespace; and the site's
		// owners and system:masters may delete one by hand.
		if MachinesAPI.setApps.enabled {
			let Names = [
				MachinesAPI.setApps.setSecret,
				if MachinesAPI.ownerSetSecrets.enabled {MachinesAPI.ownerSetSecrets.ownerSecret},
			]
			let Deleters = [U.externalSecrets, U.garbageCollector, U.namespaceController]
			ValidatingAdmissionPolicy: (A.setSecretWriters): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					failurePolicy: "Fail"
					matchConstraints: resourceRules: [{
						apiGroups: [""]
						apiVersions: ["v1"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						resources: ["secrets"]
					}]
					// A DELETE of a collection, as the namespace controller
					// sends when a namespace goes, has no name: it matches
					// nothing, rather than fail the request.
					matchConditions: [{
						name:       "set-secret"
						expression: "has(request.name) && request.name in \(json.Marshal(Names))"
					}]
					variables: [
						{name: "user", expression: "request.userInfo.username"},
						// metadataOnly is an update that changes neither the
						// Secret's data nor its type, labels or annotations:
						// what the garbage collector does to its finalizers
						// and owner references.
						{name: "metadataOnly", expression: strings.Join([
							"request.operation == 'UPDATE'",
							"!has(object.stringData)",
							"object.?data.orValue({}) == oldObject.?data.orValue({})",
							"object.?type.orValue('') == oldObject.?type.orValue('')",
							"object.metadata.?labels.orValue({}) == oldObject.metadata.?labels.orValue({})",
							"object.metadata.?annotations.orValue({}) == oldObject.metadata.?annotations.orValue({})",
						], " && ")},
					]
					validations: [{
						expression: strings.Join([
							"variables.user == '\(U.externalSecrets)'",
							"(variables.user == '\(U.garbageCollector)' && variables.metadataOnly)",
							"(request.operation == 'DELETE' && (variables.user in \(json.Marshal(Deleters)) || request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(A.deleters)))))",
						], " || ")
						message:           "Only the External Secrets controller may write a root's set secrets."
						messageExpression: "'Only the External Secrets controller may write Secret ' + request.namespace + '/' + request.name + ', a root\\'s set secrets, which machines-api gives its members and attaches their managed services from, and ' + variables.user + ' may not ' + request.operation.lowerAscii() + ' it.'"
						reason:            "Forbidden"
					}]
				}
			}
			ValidatingAdmissionPolicyBinding: (A.setSecretWriters): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					policyName: A.setSecretWriters
					validationActions: ["Deny"]
				}
			}
		}

		for P in ["app-writers", "app-record", "app-atespaces", "app-groupgrants", "app-backend-impersonation", "app-kind-writers", A.rootPolicy, A.readyPolicy, A.argoCDGuard, A.argoCDNamespaceGuard] {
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

// HolosAPIClaims are the CUE claims on the cluster whose atespace holos-api
// edits (HolosAPI.atespaces), sorted: those that opt in to the Holos API
// (#Project.holosAPI) and, where static sites are installed, every claim. They
// are the Atespaces app-atespaces lets name the Holos API server as an editor.
HolosAPIClaims: list.SortStrings([for NAME, _ in HolosAPI.atespaces {NAME}])
