package holos

import (
	"encoding/json"
	"list"
	"regexp"
	"strings"

	beta "github.com/holos-run/holos/api/core/v1beta1:core"
)

// app-definition is the ResourceGraphDefinitions of the App kind and of the
// two compositions it nests, Claim and MachinesAPI (KRO.app,
// components/kro.cue), rendered from this directory with the parameter app:
// definition, on a cluster that names the component (registry.cue). An App
// is an app of the Machines service as a record: a cluster-scoped object,
// named for the app, whose spec holds who created it and in which
// organization, and which KRO expands into what a claim that opts in to the
// Machines API stands for (#ClaimRender, claim.cue), with the App's name in
// place of the claim's and its creator in place of the owner. The Machines
// service writes an App for a person's fly apps create or fly launch.
//
// An App is a composition, with no inheritance (the Preview_Environments
// planning project, interview Q10 and Q14): its children are one Claim and
// one MachinesAPI of its name, each a KRO instance of a definition of its
// own, and the MachinesAPI reads the namespace the Claim made from the
// Claim's status. AppCompositions says which objects are the MachinesAPI's.
// Every other root kind (KRO.app.others) nests the same two beside resources
// of its own (AppRootExtras, onyx_standalone.cue), in a definition of its
// own that this component renders too, and the guard and KRO's grants cover
// those resources by the root's kind.
//
// The children of the Claim and the MachinesAPI are the placeholder claim's
// objects (#ClaimPlaceholderRender, claim.cue), with machinesAPI and every
// pin of this cluster, and with the creator as a person the platform knows
// (#creatorKnown): every string of the placeholder's name becomes
// ${schema.metadata.name}, and its owner's username and email the creator's.
// So the definitions and a CUE claim are one render, and TestAppDefinition
// (holos/rendertest) checks that, object by object, the children of an App's
// Claim and MachinesAPI are what a CUE claim of the same name and owner
// renders, but for the differences AppDifferences lists, which this file
// reads too, so the list is the one place either changes.
//
// The component also renders what KRO needs to expand an App: the aggregated
// ClusterRoles for the three kinds and for exactly their children's kinds,
// and the write guard that holds KRO's writes of their children to exactly
// the objects, namespaces and names each definition renders (Guard, below).
//
// It renders from components/project/, beside claim.cue, rather than from a
// directory of its own: holos v0.106.0's CUE fails other components' renders
// when #ClaimRender is in components/ (claim.cue, the header).

// CreatorClientOwners leaves the owner group's membership out of the Claim
// of a record the creator client made (MachinesAPI.creatorClient), where
// it is on: the membership names the creator by email, which no user of
// the realm has for the client's service account user, so holos-controller
// would never make it Ready and the record's Claim would never be. The
// claim's owner group then has no member; the client's people reach the
// root through their roles on its project, which machines-api reads. KRO
// evaluates includeWhen against the record's immutable creator, so the
// child is left out from the start.
CreatorClientOwners: {
	enabled:     MachinesAPI.creatorClient.enabled
	includeWhen: "${schema.spec.creator.username != '\(MachinesAPI.creatorClient.username)'}"
}

// AppTag renders the App's definition in place of a claim, with
// -t app=definition and no project: the registry's entry app-definition.
AppTag: string | *"" @tag(app)

// AppDifferences are the intended differences between an App's children and
// what a CUE claim of the same name and owner, which opts in to the Machines
// API, renders on the same cluster. _appDefinition applies them, and
// TestAppDefinition allows them and nothing else. %s stands for the name.
AppDifferences: {
	// omitted are the claim's objects an App has no child for, by kind and
	// name, or by kind alone for every object of it.
	omitted: [
		{
			kind: "AppProject"
			name: "%s"
			why:  "No Argo CD AppProject until extraction: an App has no own manifests to sync."
		},
		{
			kind: "Application"
			name: "%s"
			why:  "No Argo CD Application until extraction: an App has no own manifests to sync."
		},
		for KIND in ["CertificateRequestPolicy", "Certificate", "ListenerSet"] {
			kind: KIND
			name: "ingress-project-%s"
			why:  "No zone on the ingress Gateway in istio-ingress: an App has no route of its own; its name is served by machines-api's sign-in."
		},
		for KIND in ["ClusterRole", "ClusterRoleBinding"] {
			kind: KIND
			name: "approver-policy:ingress-project-%s"
			why:  "No zone on the ingress Gateway in istio-ingress, so no approval for its wildcard."
		},
		if HolosAPI.enabled for ROLE in #ProjectRoles {
			kind: "RoleBinding"
			name: "%s-\(ROLE)s-holos-api"
			why:  "No Holos API roles: the Holos API stands apart from machines-api, and an App's graph holds nothing of it (Holos_API interview Q22)."
		},
		{
			kind: "User"
			why:  "No Keycloak User: the creator is a person the platform knows, whom a CUE claim renders no User for either, and holos-controller finds a member by email."
		},
	]

	// annotationPrefixes are the annotations an App's children leave out.
	annotationPrefixes: [{
		prefix: "argocd.argoproj.io/"
		why:    "No Argo CD annotations: an App's children are KRO's, ordered by references, not sync waves, and deleted with the App, with no Prune=false,Delete=false; Argo CD tracks none of them."
	}]

	// fields are the fields an App's children set otherwise, by kind and
	// path, from the claim's value to the App's.
	fields: [
		for KIND in ["Organization", "Repository", "Atespace"] {
			kind: KIND
			path: ["spec", "deletionPolicy"]
			from: "Orphan"
			to:   "Delete"
			why:  "Deleting an App deletes its Quay organization and repository and its Substrate atespace, where removing a CUE claim leaves them."
		},
		{
			kind: "ExternalSecret"
			path: ["spec", "target", "creationPolicy"]
			from: "Orphan"
			to:   "Owner"
			why:  "The sign-in's cookie Secret is owned by its ExternalSecret, so deleting the App removes it, where a CUE claim leaves it in machines-api."
		},
	]

	// removed are the fields of the claim's objects an App's children leave
	// out, by kind and path, two deep, with the claim's value.
	removed: [
		// A claim adopts the atespace of its name, which the hook Job made; an
		// App adopts none, so one named for an atespace it did not make is a
		// Conflict in holos-controller, and its deletionPolicy Delete cannot
		// delete another's. Only where the pinned controller has the field.
		if PlatformController.atespaces.adopt {
			kind: "Atespace"
			path: ["spec", "adopt"]
			from: true
			why:  "An App never adopts an existing atespace: one of its name that it did not make is a Conflict, and is not deleted with the App. The field is left out, not false: holos-controller adds its finalizer with a typed Update, whose omitempty drops a false adopt, and an absent adopt is false."
		},
	]

	// added are the fields an App's children set that the claim's do not,
	// by kind and path, three deep.
	added: [{
		kind: "Namespace"
		path: ["metadata", "labels", KRO.app.claim.rootKindLabel]
		value: KRO.app.claim.rootKindExpression
		why:   "The Namespace names the kind of the root whose Claim made it, from the instance kind label KRO stamps on the Claim, which no definition can set, so kro-app-guard admits a root's own child only in a namespace a Claim of a root of its kind made."
	}, {
		kind: "ExternalSecret"
		path: ["spec", "target", "template"]
		// A template, with no data of its own, so the generator's key is
		// the Secret's as before (External Secrets 2.14 includes the data
		// when a template has none), and no labels or annotations.
		value: {
			engineVersion: "v2"
			mergePolicy:   "Merge"
		}
		why: "External Secrets copies an ExternalSecret's labels and annotations onto its Secret unless the target has a template, and then copies the template's alone. An App's ExternalSecret carries KRO's applyset and kro.run labels and annotations, which on the Secret would make KRO take it for a retired child of the App and prune it."
	}]

	// staticSites is what a claim of the collection has for static sites
	// (HolosAPI.staticSites) and an App has not, where the cluster has them.
	// The placeholder claim the App's children are made from is outside the
	// collection, so it renders none of it, and there is nothing to leave out
	// of its render, as omitted and removed do: the test alone reads this.
	staticSites: {
		why: "No static sites: the Holos API makes them, which an App's graph holds nothing of (Holos_API interview Q22), and holos-api edits no App's atespace."
		omitted: [
			if HolosAPI.staticSites.installed for X in [
				{kind: "CertificateRequestPolicy", name: "sites-project-%s"},
				{kind: "ClusterRole", name:              "approver-policy:sites-project-%s"},
				{kind: "ClusterRoleBinding", name:       "approver-policy:sites-project-%s"},
				{kind: "Certificate", name:              "sites-project-%s"},
				{kind: "ListenerSet", name:              "sites-project-%s"},
				{kind: "HTTPRoute", name:                "sites-%s"},
			] {X},
		]
		// editor is holos-api among the claim's Atespace's editors, and
		// notHosts its actors' names, which the claim's rule on the shim
		// leaves out.
		if HolosAPI.staticSites.installed {
			editor:   HolosAPI.principal
			notHosts: HolosAPI.shim.hosts
		}
	}

	// kro is what KRO needs and the claim's CUE has not. None of it is a
	// difference once the expressions are evaluated, but the order
	// annotations, which the test checks and then leaves out.
	kro: {
		namespace:  "Every child in the App's namespace sets metadata.namespace to ${<namespace child>.metadata.name}, a reference to the Namespace child, so it is created after the Namespace and deleted before it. The resource id namespace is reserved by KRO, so the Namespace's id is namespaceApp."
		references: "Where a field names another child, it refers to that child: a binding's roleRef, a GroupMembership's groupRef and a Repository's organizationRef."
		readyWhen: {
			kinds: [
				{group: "keycloak.holos.run", kind: "Group"},
				{group: "keycloak.holos.run", kind: "GroupMembership"},
				{group: "keycloak.holos.run", kind: "Client"},
				{group: "quay.holos.run", kind: "Organization"},
				{group: "quay.holos.run", kind: "Repository"},
				{group: "substrate.holos.run", kind: "Atespace"},
				{group: "authenticator.holos.run", kind: "GroupGrant"},
			]
			why: "A child of a controller's kind is ready when its controller reports it Ready for its generation, so the App is ACTIVE only when everything it stands for is made, and a child that refers to one waits for it."
		}
		// order are references that exist only to give the order: KRO orders
		// by references and has no dependsOn. Each is an annotation
		// <prefix><id>: ${<id>.metadata.name}, unless the child already
		// refers to the other by a field.
		order: {
			annotationPrefix: "machines.holos.run/after-"
			namespace: {
				kind: "Namespace"
				name: "%s"
				why:  "Every child refers to the App's Namespace, so the Namespace is created first and deleted last."
			}
			refs: [
				{
					from: group: "keycloak.holos.run"
					to: {kind: "ReferenceGrant", name: "project-%s"}
					why: "The Keycloak kinds refer to the keycloak ReferenceGrant, which lets them name the realm's Instance, so it is made before them and removed after their finalizers have run."
				},
				{
					from: {kind: "Repository", name: "%s"}
					to: {kind: "Organization", name: "%s"}
					why: "The Repository is in the Organization, so it is made after it and removed before it."
				},
				{
					from: {kind: "Organization", name: "%s"}
					to: {kind: "ReferenceGrant", name: "robot-%s"}
					why: "The grant that lets holos-controller write the robot's Secret into machines-api is there before the Organization asks for it."
				},
				for KIND in ["CertificateRequestPolicy", "ClusterRoleBinding"] {
					from: {kind: "Certificate", name: "%s-wildcard"}
					to: {kind: KIND, name: [if KIND == "ClusterRoleBinding" {"approver-policy:project-%s"}, "project-%s"][0]}
					why: "The atespace's approval and cert-manager's use of it are there before its wildcard is requested, as the claim's sync wave -1 has them."
				},
			]
		}
	}
}

// AppCompositions says which composition renders each of the placeholder
// claim's objects an App has a child for (the Preview_Environments planning
// project, interview Q10 and Q14). The MachinesAPI composition renders the
// objects of machinesAPI, by kind and name with %s for the name, and the
// Claim composition the rest. So a kind that nests both is what a claim that
// opts in to the Machines API stands for.
//
// machinesAPI are the objects only a claim that opts in renders, and the
// objects of moved, which a claim renders whether it opts in or not.
// TestAppCompositions (holos/rendertest) renders the placeholder claim both
// ways and fails unless that is so, so an object the claim starts to render
// for the opt-in alone is added here. The Claim renders the objects a claim
// renders either way as the opt-in renders them: the Namespace with
// machines-api's app label, the Atespace with the Machines service as an
// editor and the ConfigMap project with the service's keys.
AppCompositions: {
	machinesAPI: [
		for X in [
			{kind: "AuthorizationPolicy", name: "app-%s"},
			{kind: "Client", name: "machines-api-%s"},
			{kind: "Deployment", name: "signin-%s"},
			{kind: "ExternalSecret", name: "signin-%s-cookie"},
			{kind: "HTTPRoute", name: "signin-%s"},
			{kind: "Password", name: "signin-%s-cookie"},
			{kind: "ReferenceGrant", name: "robot-%s"},
			{kind: "Repository", name: "%s"},
			{kind: "RequestAuthentication", name: "app-%s"},
			{kind: "Role", name: "machines-api"},
			{kind: "Role", name: "machines-api-robots-%s"},
			{kind: "Role", name: "machines-api-token"},
			{kind: "RoleBinding", name: "machines-api"},
			{kind: "RoleBinding", name: "machines-api-robots-%s"},
			{kind: "RoleBinding", name: "machines-api-token"},
			{kind: "Secret", name: "machines-api-secrets"},
			{kind: "Service", name: "signin-%s"},
			{kind: "ServiceAccount", name: "machines-api-app"},
			{kind: "ServiceAccount", name: "signin-%s"},
		] {X},
		// The data services' DENY, from the release that reaches them
		// (MachinesAPI.dataServices), which only a claim that opts in renders.
		if MachinesAPI.dataServices.enabled {
			{kind: "AuthorizationPolicy", name: MachinesAPI.dataServices.policy}
		},
		for X in moved {X},
	]

	// moved are the objects a claim renders either way that the MachinesAPI
	// composition renders all the same.
	moved: [{
		kind: "Organization"
		name: "%s"
		why:  "The Quay organization, with the robot the Machines service pushes with, is the MachinesAPI composition's, with the Repository in it and the grant for the robot's Secret (Preview_Environments, the item claim-and-machinesapi-compositions)."
	}]
}

// _appObjects are the placeholder claim's objects, both its platform
// resources and its own, with the creator as a person the platform knows, by
// kind and name, as plain data: _appDefinition's input. They are read from
// #ClaimRender's platform and own, the resources its tasks render, in a
// field, not a let: CUE leaves the ReferenceGrant's disjunction between the
// Gateway API's kind and holos-controller's unresolved otherwise, and
// refuses both. Each is unified with holos' own schema of resources
// (beta.#Resources) before it is marshalled, as the old artifact's
// generator typed it; the wrapper is needed, since json.Marshal of the
// bare resources fails with "field not allowed".
if ProjectName == "" && PlaceholderTag == "" && AppTag == "definition" {
	_appClaim: #ClaimRender & #ClaimPlaceholderRender & {#creatorKnown: true}
	_appObjects: {
		for R in [_appClaim.platform, _appClaim.own]
		for KIND, OS in json.Unmarshal(json.Marshal(beta.#Resources & R))
		for _, O in OS {("\(KIND)/\(O.metadata.name)"): O}
	}
	holos: spec: tasks: (#ResourcesTasks & {resources: _appDefinition.resources}).tasks

	// _appDefinition are the ResourceGraphDefinitions of the App and of the
	// Claim and MachinesAPI compositions it nests, and what KRO needs for
	// them, on this cluster.
	_appDefinition: {
		objects: _appObjects

		let PH = #ClaimPlaceholder
		let D = AppDifferences
		let K = KRO
		let KA = K.app

		// MG is machines-api's entry in KRO's guard: its policies' names and
		// the CEL of a write to a child of its compositions.
		let MG = KA.guard.machinesAPI

		// Pattern is the placeholder's name as %s, for the names in
		// AppDifferences, AppCompositions and the write guard.
		let Unpattern = {
			for X in list.Concat([D.omitted, AppCompositions.machinesAPI, [for X in D.kro.order.refs {X.to}], [for X in D.kro.order.refs if X.from.name != _|_ {X.from}], [D.kro.order.namespace]]) if X.name != _|_ {
				(X.name): strings.Replace(X.name, "%s", PH.name, -1)
			}
		}
		let KeyOf = {
			kind: string
			name: string
			key:  "\(kind)/\(Unpattern[name])"
		}

		// All are the claim's objects, platform and own, by kind and name.
		let All = objects
		let OmittedKeys = {for X in D.omitted if X.name != _|_ {((KeyOf & {kind: X.kind, name: X.name}).key): X}}
		let OmittedKinds = {for X in D.omitted if X.name == _|_ {(X.kind): X}}
		_omittedRendered: [for KEY, _ in OmittedKeys if All[KEY] == _|_ {"AppDifferences omits \(KEY), which the placeholder claim does not render"}] & []

		// Kept are the objects an App has a child for.
		let Kept = {
			for KEY, O in All if OmittedKeys[KEY] == _|_ if OmittedKinds[O.kind] == _|_ {(KEY): O}
		}

		// CompOf is the composition of each kept object, claim or
		// machinesAPI (AppCompositions).
		let MachinesAPIKeys = {for X in AppCompositions.machinesAPI {((KeyOf & {kind: X.kind, name: X.name}).key): X}}
		_machinesAPIRendered: [for KEY, _ in MachinesAPIKeys if Kept[KEY] == _|_ {"AppCompositions gives the MachinesAPI \(KEY), which the placeholder claim does not render"}] & []
		let CompOf = {
			for KEY, _ in Kept {
				(KEY): [if MachinesAPIKeys[KEY] != _|_ {"machinesAPI"}, "claim"][0]
			}
		}

		// ID is each child's resource id: its kind in lower camel case
		// (HTTPRoute as httpRoute), then
		// its name's words with the placeholder's name as App. Two children with
		// one id conflict (IDs), and KRO's rules for an id are checked. The ids
		// are unique across the compositions, though each is a definition of
		// its own.
		let ID = {
			for KEY, O in Kept {
				let N = strings.Replace(O.metadata.name, PH.name, "app", -1)
				let WORDS = strings.Fields(regexp.ReplaceAll("[^a-zA-Z0-9]+", N, " "))
				(KEY): ([if O.kind == "HTTPRoute" {"httpRoute"}, strings.ToLower(strings.SliceRunes(O.kind, 0, 1)) + strings.SliceRunes(O.kind, 1, len(O.kind))][0] + strings.Join([
					for W in WORDS {strings.ToUpper(strings.SliceRunes(W, 0, 1)) + strings.SliceRunes(W, 1, len(W))},
				], "")) & =~"^[a-z][a-zA-Z0-9]*$" & !="namespace"
			}
		}
		_ids: {for KEY, I in ID {(I): KEY}}

		let NamespaceKey = (KeyOf & {kind: D.kro.order.namespace.kind, name: D.kro.order.namespace.name}).key
		let NSID = ID[NamespaceKey]

		// The Namespace is the Claim's.
		_namespaceComposition: CompOf[NamespaceKey] & "claim"

		// E are the expressions of a composition's schema that stand for the
		// placeholder's strings, and namespace the MachinesAPI's namespace,
		// the one its Claim made.
		let E = {
			name:      "${schema.metadata.name}"
			username:  "${schema.spec.creator.username}"
			email:     "${schema.spec.creator.email}"
			namespace: "${schema.spec.namespace}"
		}

		// QuotaFields are the ResourceQuota's figures the Claim takes from
		// its spec, the kind's quota (AppKinds, components/app-kinds.cue), by
		// the field of the Claim's spec that sets each. Fields of the spec
		// itself, each with the cluster's default, so that adding them is
		// no breaking change to the Claim kind's schema, which KRO refuses.
		let QuotaFields = {
			"requests.cpu":    "quotaRequestsCPU"
			"requests.memory": "quotaRequestsMemory"
			"limits.memory":   "quotaLimitsMemory"
		}

		// Expressions are the only ${...} a child may hold: the schema's four,
		// the Claim's quota figures, and a reference to another child's name.
		let Expression = #"^\$\{(schema\.metadata\.name|schema\.spec\.creator\.(username|email)|schema\.spec\.namespace|schema\.spec\.(quotaRequestsCPU|quotaRequestsMemory|quotaLimitsMemory)|schema\.metadata\.labels\['kro\.run/instance-kind'\]|[a-z][a-zA-Z0-9]*\.(metadata|spec)\.name)\}$"#

		// Group is each child's API group.
		let GroupOf = {
			apiVersion: string
			let P = strings.Split(apiVersion, "/")
			group: [if len(P) == 2 {P[0]}, ""][0]
		}

		// Pattern is a name with the App's name as %s.
		let Pattern = {
			in:  string
			out: strings.Replace(in, PH.name, "%s", -1)
		}

		// Ready is the readyWhen of a child of a controller's kind, id I, and
		// of a nested composition: its controller, or KRO, reports it Ready
		// for its generation.
		let Ready = {
			id:  string
			out: "${\(id).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True' && c.?observedGeneration.orValue(0) == \(id).metadata.generation)}"
		}

		// Children are the compositions' resources, by the claim's key.
		let Children = {
			for KEY, O in Kept {
				let I = ID[KEY]
				let G = (GroupOf & {apiVersion: O.apiVersion}).group
				let C = CompOf[KEY]

				// The placeholder's strings as the schema's expressions, the
				// namespace as a reference to the Namespace child in the
				// Claim and as the namespace its Claim made in the
				// MachinesAPI, and the fields AppDifferences sets otherwise
				// or removes.
				let J0 = json.Marshal(O)
				let J1 = strings.Replace(strings.Replace(strings.Replace(J0, PH.owner.email, E.email, -1), PH.owner.username, E.username, -1), PH.name, E.name, -1)
				let NSExpr = [if C == "claim" {"${\(NSID).metadata.name}"}, E.namespace][0]
				let J2 = [
					if O.kind == "Namespace" {J1},
					strings.Replace(J1, "\"namespace\":\"\(E.name)\"", "\"namespace\":\"\(NSExpr)\"", -1),
				][0]
				let FS = [for X in D.fields if X.kind == O.kind {X}]
				let FOld = [for X in FS {"\"\(X.path[len(X.path)-1])\":\(json.Marshal(X.from))"}]
				let FNew = [for X in FS {"\"\(X.path[len(X.path)-1])\":\(json.Marshal(X.to))"}]

				// At most two fields of a kind, each found once.
				_fields: true & len(FS) <= 2
				let J3a = [if len(FS) >= 1 {strings.Replace(J2, FOld[0], FNew[0], -1)}, J2][0]
				let J3 = [if len(FS) == 2 {strings.Replace(J3a, FOld[1], FNew[1], -1)}, J3a][0]
				_field: {for X in FOld {(X): strings.Count(J2, X) & 1}}
				let RS = [for X in D.removed if X.kind == O.kind {X}]
				_removed: true & len(RS) <= 1
				_removedFrom: [for X in RS {json.Unmarshal(J3)[X.path[0]][X.path[1]] & X.from}]
				let P0 = [for X in RS {(#AppUnset2 & {in: json.Unmarshal(J3), path: X.path}).out}, json.Unmarshal(J3)][0]
				let AS = [for X in D.added if X.kind == O.kind {X}]
				_added: true & len(AS) <= 1
				let P = [for X in AS {(#AppSet3 & {in: P0, path: X.path, value: X.value}).out}, P0][0]

				// Ref is the field that names another child, as a reference,
				// to a child of the same composition.
				let Ref = {
					if O.roleRef != _|_ {
						let T = "\(O.roleRef.kind)/\(O.roleRef.name)"
						if Kept[T] != _|_ {
							path: ["roleRef", "name"]
							target: T
							field:  "metadata.name"
						}
					}
					if O.kind == "GroupMembership" {
						path: ["spec", "groupRef", "name"]
						target: "Group/\(O.spec.groupRef.name)"
						field:  "metadata.name"
					}
					if O.kind == "Repository" {
						path: ["spec", "organizationRef"]
						target: "Organization/\(O.spec.organizationRef)"
						field:  "spec.name"
					}
				}
				_refComposition: [if Ref.target != _|_ {CompOf[Ref.target] & C}]
				let P1 = [
					if Ref.path != _|_ if len(Ref.path) == 2 {(#AppSet2 & {in: P, path: Ref.path, value: "${\(ID[Ref.target]).\(Ref.field)}"}).out},
					if Ref.path != _|_ if len(Ref.path) == 3 {(#AppSet3 & {in: P, path: Ref.path, value: "${\(ID[Ref.target]).\(Ref.field)}"}).out},
					P,
				][0]

				// The ResourceQuota's figures are the kind's, from the
				// Claim's spec, in place of the placeholder claim's, which are
				// the cluster's default (QuotaFields). It is the Claim's.
				_quotaComposition: [if O.kind == "ResourceQuota" {C & "claim"}]
				let P2 = [
					if O.kind == "ResourceQuota" {
						let Q1 = (#AppSet3 & {in: P1, path: ["spec", "hard", "requests.cpu"], value: "${schema.spec.\(QuotaFields["requests.cpu"])}"}).out
						let Q2 = (#AppSet3 & {in: Q1, path: ["spec", "hard", "requests.memory"], value: "${schema.spec.\(QuotaFields["requests.memory"])}"}).out
						(#AppSet3 & {in: Q2, path: ["spec", "hard", "limits.memory"], value: "${schema.spec.\(QuotaFields["limits.memory"])}"}).out
					},
					P1,
				][0]
				let J4 = json.Marshal(P2)

				// Targets are the children this one must refer to for the order,
				// by id: the Namespace, in the Claim, and the refs of
				// AppDifferences whose from is this child and whose to is in
				// the same composition. A ref from a MachinesAPI child to a
				// Claim child is the App's to keep: the MachinesAPI is made
				// after its Claim is Ready, from its status, and deleted, with
				// its children, before it (_crossRefs).
				let Refs = [
					for X in D.kro.order.refs
					let FG = [if X.from.group != _|_ {X.from.group}, "-"][0]
					let FK = [if X.from.name != _|_ {(KeyOf & X.from).key}, "-"][0]
					if FG == G || FK == KEY {(KeyOf & X.to).key},
				]
				let Targets = {
					if KEY != NamespaceKey && C == "claim" {(NSID): true}
					for T in Refs if CompOf[T] == C {(ID[T]): true}
				}
				_crossRefs: [for T in Refs if CompOf[T] != C {[C, CompOf[T]] & ["machinesAPI", "claim"]}]
				let Annotations = {
					if P2.metadata.annotations != _|_ {
						for A, V in P2.metadata.annotations
						if len([for X in D.annotationPrefixes if strings.HasPrefix(A, X.prefix) {X}]) == 0 {
							(A): V
						}
					}
					for T, _ in Targets if !strings.Contains(J4, "${\(T).") {
						("\(D.kro.order.annotationPrefix)\(T)" & =~"^[^/]+/.{1,63}$"): "${\(T).metadata.name}"
					}
				}

				(KEY): {
					id:          I
					group:       G
					composition: C
					resource:    #AppResources[O.kind]
					object:      O
					template: {
						for F, V in P2 if F != "metadata" {(F): V}
						metadata: {
							for F, V in P2.metadata if F != "annotations" {(F): V}
							if len(Annotations) > 0 {annotations: Annotations}
						}
					}
					for X in D.kro.readyWhen.kinds if X.group == G && X.kind == O.kind {
						readyWhen: [(Ready & {id: I}).out]
					}

					// The owner group's membership names the creator by
					// email, whom holos-controller finds in the realm. The
					// creator client (MachinesAPI.creatorClient) is no person
					// and has no user of that email, so for its records the
					// child is left out and the owner group has no member:
					// the client's people join and see its roots through
					// their roles on its project (CreatorClientOwners).
					if CreatorClientOwners.enabled && O.kind == "GroupMembership" && O.metadata.name == "\(PH.name)-roles-owner" {
						includeWhen: [CreatorClientOwners.includeWhen]
					}

					// guard is the child as the guard matches it: API group,
					// resource, namespace and name, with %s for the App's
					// name, and for a binding its roleRef, Kind/name, and its
					// subjects, Kind/namespace/name, joined by commas.
					guard: {
						group:    G
						resource: #AppResources[O.kind]
						namespace: (Pattern & {in: [if O.metadata.namespace != _|_ {O.metadata.namespace}, ""][0]}).out
						name: (Pattern & {in: O.metadata.name}).out
						roleRef: [
							if O.roleRef != _|_ {(Pattern & {in: "\(O.roleRef.kind)/\(O.roleRef.name)"}).out},
							"",
						][0]
						subjects: [
							if O.subjects != _|_ {strings.Join([for S in O.subjects {
								(Pattern & {in: "\(S.kind)/\([if S.namespace != _|_ {S.namespace}, ""][0])/\(S.name)"}).out
							}], ",")
							},
							"",
						][0]
						// rules are a Role's or ClusterRole's rules as the guard
						// compares them (#AppRules), with %s for the App's name
						// and %u for its creator as a Kubernetes user, which the
						// impersonator role names as oidc:%u and nothing else
						// does: their email, or their username before the
						// authenticator's oidcNames gate (#AppCreator).
						rules: [
							if O.rules != _|_ {
								let R = (#AppRules & {in: O.rules}).out
								let C = (#AppCreator & {email: PH.owner.email, username: PH.owner.username}).out
								let U = strings.Replace(R, PlatformAuthenticator.usernamePrefix+C, PlatformAuthenticator.usernamePrefix+"%u", -1)
								(Pattern & {in: U & !~PH.owner.username & !~PH.owner.email}).out
							},
							"",
						][0]
					}

					// No ${ but the expressions above, and no word of the
					// placeholder's left.
					let T = json.Marshal(template)
					_expressions: [for X in regexp.FindAll(#"\$\{[^}]*\}"#, T, -1) if X !~ Expression {X}] & []
					_dollars:     strings.Count(T, "${") & len(regexp.FindAll(#"\$\{[^}]*\}"#, T, -1))
					_placeholder: strings.Contains(T, "placeholder") & false
					// The MachinesAPI refers to no child of the Claim: it has
					// none, and reads its namespace from its spec.
					_machinesAPINamespace: [if C == "machinesAPI" {strings.Contains(T, "${\(NSID).") & false}]
				}
			}
		}

		// Sorted are the children in the order of their ids, which KRO does not
		// read: it orders them by their references.
		let Sorted = [for I in list.SortStrings([for _, C in Children {C.id}]) {Children[_ids[I]]}]

		// Creator is the schema's type of a creator in the Claim and the
		// MachinesAPI: the username and the email their children name, from
		// the App, whose admission checked them (app-record).
		let NestedCreator = {
			username: #"string | required=true immutable=true maxLength=253 pattern="\#(#AppUsernamePattern)" description="The creator's Keycloak username, the owner.""#
			email:    #"string | required=true immutable=true pattern="\#(#AppEmailPattern)" description="The creator's email, by which holos-controller finds them in the realm.""#
		}

		// Nested are the two compositions an App nests, each with its kind
		// (KRO.app), its children and its schema.
		let Nested = {
			claim: {
				kind: KA.claim
				children: [for X in Sorted if X.composition == "claim" {X}]
				schema: {
					spec: {
						creator: #"Creator | required=true immutable=true description="Who created the root this Claim is the namespace and the roles of.""#
						// The ResourceQuota's figures, the quota of the root's
						// kind (AppKind spec.quota), each with the cluster's
						// default for a claim.
						let D = Cluster.claimQuota.default
						for FIGURE, FIELD in QuotaFields {
							let PATTERN = [if FIGURE == "requests.cpu" {"^[1-9][0-9]*m?$"}, "^[1-9][0-9]*(Mi|Gi)$"][0]
							(FIELD): #"string | default="\#((#QuotaQuantity & {figure: FIGURE, in: D[FIGURE]}).canonical)" pattern="\#(PATTERN)" description="The namespace ResourceQuota's \#(FIGURE), the quota of the root's kind.""#
						}
					}
					status: namespace: "${\(NSID).metadata.name}"
				}
			}
			machinesAPI: {
				kind: KA.machinesAPI
				children: [for X in Sorted if X.composition == "machinesAPI" {X}]
				schema: spec: {
					creator:   #"Creator | required=true immutable=true description="Who created the root this MachinesAPI serves.""#
					namespace: #"string | required=true immutable=true description="The namespace the Claim of the same root made, from its status.""#
				}
			}
		}

		// AppChildren are the App's own children, a Claim and a MachinesAPI
		// of its name, by composition: the MachinesAPI reads its namespace
		// from the Claim's status, so KRO makes it once the Claim is Ready,
		// and deletes it, and what it made, before the Claim.
		let NestedCreatorExpr = {
			username: E.username
			email:    E.email
		}

		// Roots are the root kinds, each a record the Machines service
		// writes: App, then the others (KRO.app.others), each with a
		// definition of its own that nests a Claim and a MachinesAPI of its
		// name, and the resources of its own (AppRootExtras,
		// onyx_standalone.cue).
		let Roots = [
			{kind: KA.kind, plural: KA.plural, definition: KA.definition},
			for R in K.app.others {R},
		]
		let Extras = {
			for R in Roots {
				(R.kind): [if AppRootExtras[R.kind] != _|_ for X in AppRootExtras[R.kind] {X}]
			}
		}

		// RootChildrenOf are a root's children of the two compositions, a
		// Claim and a MachinesAPI of its name, by composition: the
		// MachinesAPI reads its namespace from the Claim's status, so KRO
		// makes it once the Claim is Ready, and deletes it, and what it
		// made, before the Claim.
		let RootChildrenOf = {
			definition: string
			out: {
				claim: {
					id:       "claim"
					group:    KA.group
					resource: KA.claim.plural
					template: {
						apiVersion: "\(KA.group)/\(KA.version)"
						kind:       KA.claim.kind
						metadata: name: E.name
						spec: {
							creator: NestedCreatorExpr
							// The quota of the root's kind (AppKinds, which
							// names this definition), fixed at render: each
							// figure that is not the Claim's default, which
							// the Claim takes for one left out. So the root's
							// definition names a field of the Claim's only
							// when the kind asks for other figures: KRO
							// builds the root's definition against the
							// Claim's CRD as it is, and fails for good on a
							// field that CRD does not have yet, as when both
							// definitions change in one sync.
							let Q = MachinesAPIKinds[AppKindOf[definition]].claimQuota
							let D = Cluster.claimQuota.default
							for FIGURE, FIELD in QuotaFields {
								let F = {requestsCPU: "requests.cpu", requestsMemory: "requests.memory", limitsMemory: "limits.memory"}
								for QF, QV in Q if F[QF] == FIGURE if QV != (#QuotaQuantity & {figure: FIGURE, in: D[FIGURE]}).canonical {
									(FIELD): QV
								}
							}
						}
					}
				}
				machinesAPI: {
					id:       "machinesAPI"
					group:    KA.group
					resource: KA.machinesAPI.plural
					template: {
						apiVersion: "\(KA.group)/\(KA.version)"
						kind:       KA.machinesAPI.kind
						metadata: name: E.name
						spec: {
							creator:   NestedCreatorExpr
							namespace: "${claim.status.namespace}"
						}
					}
				}
			}
		}

		// AppChildren are the App's own children.
		let AppChildren = (RootChildrenOf & {definition: KA.definition}).out

		// ExtraGuard is a root's own resource as the guard matches it, as a
		// composition's child's guard is: its namespace, the one the root's
		// Claim made, as %s, and a field that refers to another of the
		// root's resources by name as that name.
		let ExtraGuard = {
			kind: string
			in: {...}
			let T = in.template
			let ById = {for X in Extras[kind] {(X.id): X}}
			let Resolve = {
				in: string
				out: [
					if in == "${claim.status.namespace}" {"%s"},
					if in =~ #"^\$\{[a-z][a-zA-Z0-9]*\.metadata\.name\}$"# {ById[strings.TrimSuffix(strings.TrimPrefix(in, "${"), ".metadata.name}")].template.metadata.name},
					in,
				][0] & !~#"\$\{"#
			}
			out: {
				group: (GroupOf & {apiVersion: T.apiVersion}).group
				resource: #AppResources[T.kind]
				namespace: (Resolve & {in: T.metadata.namespace}).out
				name: T.metadata.name
				roleRef: [
					if T.roleRef != _|_ {"\(T.roleRef.kind)/\((Resolve & {in: T.roleRef.name}).out)"},
					"",
				][0]
				subjects: [
					if T.subjects != _|_ {strings.Join([for S in T.subjects {
						"\(S.kind)/\([if S.namespace != _|_ {(Resolve & {in: S.namespace}).out}, ""][0])/\((Resolve & {in: S.name}).out)"
					}], ",")
					},
					"",
				][0]
				rules: [if T.rules != _|_ {(#AppRules & {in: T.rules}).out}, ""][0]
			}
		}

		// A root's own resources hold no ${ but the root's name, the
		// namespace its Claim made, another child's name, and the data of
		// one of the objects the root reads (AppRootRefs), a key of it alone,
		// base64 as a Secret's data holds it, and dyn, since KRO types a
		// Secret's data as bytes and writes none.
		_extraExpressions: [
			for RK, XS in Extras
			let Refs = strings.Join([if AppRootRefs[RK] != _|_ for X in AppRootRefs[RK] {X.id}], "|")
			for X in XS
			for EX in regexp.FindAll(#"\$\{[^}]*\}"#, json.Marshal(X.template), -1)
			if EX !~ #"^\$\{(schema\.metadata\.name|claim\.status\.namespace|[a-z][a-zA-Z0-9]*\.metadata\.name)\}$"#
			if Refs == "" || EX !~ "^\\$\\{dyn\\(base64\\.encode\\((\(Refs))\\.data\\['[-._a-zA-Z0-9]+'\\]\\)\\)\\}$" {"\(X.id) holds \(EX)"},
		] & []

		// GuardChildren are each composition's children as the guard matches
		// them, by the kind of the instance that writes them.
		let GuardChildren = {
			for R in Roots {
				(R.kind): list.Concat([[for N in ["claim", "machinesAPI"] {
					group:     KA.group
					resource:  AppChildren[N].resource
					namespace: ""
					name:      "%s"
					roleRef:   ""
					subjects:  ""
					rules:     ""
				}], [for X in Extras[R.kind] {(ExtraGuard & {kind: R.kind, in: X}).out}]])
			}
			for N, X in Nested {(X.kind.kind): [for C in X.children {C.guard}]}

			// The managed data services' children (DataServiceDefinitions,
			// data_services.cue), by the record's kind.
			for _, DD in DataServiceDefinitions {
				(DD.kind): [for X in DD.resources {(#DataServiceGuard & {definition: DD, in: X}).out}]
			}
		}

		// ByGroup are the children's resources by API group, for the roles and
		// the guard.
		let ByGroup = {
			for C in Children {(C.group): (C.resource): true}
			for _, C in AppChildren {(C.group): (C.resource): true}
			for _, XS in Extras for X in XS {
				((GroupOf & {apiVersion: X.template.apiVersion}).group): (#AppResources[X.template.kind]): true
			}
			for _, DD in DataServiceDefinitions for X in DD.resources {
				((GroupOf & {apiVersion: X.template.apiVersion}).group): (#AppResources[X.template.kind]): true
			}
		}

		// AppOnly are the resources of ByGroup that are not the kinds of
		// children any instance may write (KRO.genericChildren): an owned
		// kind the compositions write, such as a ServiceAccount, stays, and
		// the kinds guard leaves its owner's children of it to kro-child-guard
		// (#OwnedChild).
		let Generic = {for C in K.genericChildren for RES in C.resources {(C.group): (RES): true}}
		let AppOnly = {
			for G, RS in ByGroup for RES, _ in RS if Generic[G][RES] == _|_ {(G): (RES): true}
		}

		// The resources of KRO.ownedChildren the compositions write children
		// of are exactly the ones machines-api's guard entry holds
		// (KRO.app.guard, holds): kro-child-guard leaves those to this
		// component's guard, which matches each, and refuses the rest for
		// the compositions. A difference fails the render: HoldsFailure is
		// the sentence that conflicts with the guard's failurePolicy.
		let WritesOwned = strings.Join(list.SortStrings([for G, RS in ByGroup if K.ownedGroups[G] != _|_ for R, _ in RS if K.ownedGroups[G][R] != _|_ {"\(G)/\(R)"}]), ", ")
		let Holds = strings.Join(list.SortStrings([for G, RS in MG.holds for R in RS {"\(G)/\(R)"}]), ", ")
		let HoldsFailure = [if WritesOwned != Holds {
			"the App's compositions write children of the resources [\(WritesOwned)] of KRO.ownedChildren, but machines-api's guard entry holds [\(Holds)]: make KRO.app.guard.machinesAPI.holds name exactly what they write (components/kro.cue)"
		}, "Fail"][0]

		// Verbs are what KRO does to a child, as for the kro component's
		// children (components/kro).
		let Verbs = ["get", "list", "watch", "create", "update", "patch", "delete"]

		// Namespaces are the namespaces outside the App's own that the
		// compositions' children are in, which the guard holds KRO's writes
		// to by an anchored pattern.
		let Namespaces = list.SortStrings([for N, _ in {
			for _, CS in GuardChildren for C in CS if C.namespace != "" && C.namespace != "%s" {(C.namespace): true}
		} {N}])

		resources: #Resources & {
			// The Claim and the MachinesAPI.
			for _, X in Nested {
				ResourceGraphDefinition: (X.kind.definition): {
					metadata: labels: "holos.run/component": "app-definition"
					spec: {
						schema: X.schema & {
							apiVersion: KA.version
							kind:       X.kind.kind
							group:      KA.group
							plural:     X.kind.plural
							scope:      "Cluster"
							types: Creator: NestedCreator
							additionalPrinterColumns: [
								{name: "Creator", type: "string", jsonPath: ".spec.creator.username"},
								{name: "State", type: "string", jsonPath: ".status.state"},
								{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
							]
						}
						resources: [for C in X.children {
							id:       C.id
							template: C.template
							if C.readyWhen != _|_ {readyWhen: C.readyWhen}
							if C.includeWhen != _|_ {includeWhen: C.includeWhen}
						}]
					}
				}
			}

			ResourceGraphDefinition: (KA.definition): {
				metadata: {
					// The label folds in the kinds' checks (AppKindsOK,
					// components/app-kinds.cue): a kind that fails one fails
					// the render.
					labels: "holos.run/component": [if AppKindsOK {"app-definition"}][0]
					// After the two it nests, whose CRDs KRO needs to build
					// it; KRO retries one it cannot build yet all the same.
					annotations: "argocd.argoproj.io/sync-wave": "1"
				}
				spec: {
					schema: {
						apiVersion: KA.version
						kind:       KA.kind
						group:      KA.group
						plural:     KA.plural
						scope:      "Cluster"
						categories: [MachinesAPI.server]
						// The name is a claim's (#Name, projects/projects.cue): a DNS
						// label without consecutive dashes, 2 to 54 characters, none
						// of the refused prefixes and no reserved name. app-record
						// alone checks it (app_admission.cue), not this schema: the
						// API server checks a kind's schema before its admission
						// policies, so a schema check of the name would answer the
						// person with the schema's text rather than app-record's
						// sentence, which the Machines service passes on.
						// Creator is who created the App, from their OIDC token,
						// a type so that creator itself is required.
						types: Creator: {
							issuer:   #"string | required=true immutable=true description="The issuer of the creator's OIDC token.""#
							subject:  #"string | required=true immutable=true description="The subject of the creator's OIDC token.""#
							username: #"string | required=true immutable=true maxLength=253 pattern="\#(#AppUsernamePattern)" description="The creator's Keycloak username, the App's owner.""#
							email:    #"string | required=true immutable=true pattern="^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+[.][^@[:space:]A-Z]+$" description="The creator's email, by which holos-controller finds them in the realm.""#
						}
						spec: {
							creator: #"Creator | required=true immutable=true description="Who created the App.""#
							org:     #"string | required=true immutable=true enum="\#(MachinesAPI.organization)" description="The Machines service's organization the App is in.""#
						}
						// The namespace the App's Claim made, as before the
						// split.
						status: namespace: "${claim.status.namespace}"
						additionalPrinterColumns: [
							{name: "Creator", type: "string", jsonPath: ".spec.creator.username"},
							{name: "State", type: "string", jsonPath: ".status.state"},
							{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
						]
					}
					resources: [for N in ["claim", "machinesAPI"] {
						id:       AppChildren[N].id
						template: AppChildren[N].template
						readyWhen: [(Ready & {id: AppChildren[N].id}).out]
					}]
				}
			}

			// The other roots (KRO.app.others), each a kind of app whose
			// definition nests the same Claim and MachinesAPI as an App's,
			// with its kind's quota, and adds its own resources
			// (AppRootExtras). Its schema is App's: the Machines service
			// writes every root with the same spec, and app-record holds
			// each the same.
			for R in K.app.others {
				let Own = Extras[R.kind]
				let Children = RootChildrenOf & {definition: R.definition}
				ResourceGraphDefinition: (R.definition): {
					metadata: {
						labels: "holos.run/component": [if AppKindsOK {"app-definition"}][0]
						annotations: "argocd.argoproj.io/sync-wave": "1"
					}
					spec: {
						schema: {
							apiVersion: KA.version
							kind:       R.kind
							group:      KA.group
							plural:     R.plural
							scope:      "Cluster"
							categories: [MachinesAPI.server]
							types: Creator: {
								issuer:   #"string | required=true immutable=true description="The issuer of the creator's OIDC token.""#
								subject:  #"string | required=true immutable=true description="The subject of the creator's OIDC token.""#
								username: #"string | required=true immutable=true maxLength=253 pattern="\#(#AppUsernamePattern)" description="The creator's Keycloak username, the app's owner.""#
								email:    #"string | required=true immutable=true pattern="^[^@[:space:]A-Z]+@[^@[:space:]A-Z]+[.][^@[:space:]A-Z]+$" description="The creator's email, by which holos-controller finds them in the realm.""#
							}
							// The kind's AppKind (AppKinds, which names this
							// definition): a member kind's record names the
							// root it joined, and each parameter is a field of
							// the record's spec, both written by the Machines
							// service at the create and never after.
							let AK = MachinesAPIKinds[AppKindOf[R.definition]]
							spec: {
								creator: #"Creator | required=true immutable=true description="Who created the app.""#
								org:     #"string | required=true immutable=true enum="\#(MachinesAPI.organization)" description="The Machines service's organization the app is in.""#
								if len(AK.sets.joins) > 0 {
									root: #"string | required=true immutable=true description="The root of the set the app joined, a record of a kind it joins.""#
								}
								for PA in AK.parameters {
									let F = strings.TrimPrefix(PA.field, "spec.")
									let T = {string: "string", integer: "integer", boolean: "boolean"}[PA.type]

									// A pattern the kind holds the value to
									// (patterns, components/app-kinds.cue).
									let Pattern = [if AK.patterns[PA.name] != _|_ {" pattern=\"\(AK.patterns[PA.name])\""}, ""][0]
									(F): "\(T) | \([if PA.required {"required=true "}, ""][0])immutable=true\([if PA.default != _|_ {" default=\"\(PA.default)\""}, ""][0])\(Pattern) description=\"\(PA.description)\""
								}
							}
							status: namespace: "${claim.status.namespace}"
							additionalPrinterColumns: [
								{name: "Creator", type: "string", jsonPath: ".spec.creator.username"},
								{name: "State", type: "string", jsonPath: ".status.state"},
								{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
							]
						}
						resources: list.Concat([[for N in ["claim", "machinesAPI"] {
							id:       Children.out[N].id
							template: Children.out[N].template
							readyWhen: [(Ready & {id: Children.out[N].id}).out]
						}], [if AppRootRefs[R.kind] != _|_ for X in AppRootRefs[R.kind] {
							id:          X.id
							externalRef: X.externalRef
							if X.includeWhen != _|_ {includeWhen: X.includeWhen}
							if X.readyWhen != _|_ {readyWhen: X.readyWhen}
						}], [for X in Own {
							id:       X.id
							template: X.template
							if X.readyWhen != _|_ {readyWhen: X.readyWhen}
						}]])
					}
				}
			}

			// The managed data services (DataServiceDefinitions,
			// data_services.cue): each record kind's definition, which makes
			// the Namespace of the record's name and the service in it. The
			// label folds in the kinds' checks (DataServicesOK).
			for _, DD in DataServiceDefinitions {
				ResourceGraphDefinition: (DD.definition): {
					metadata: {
						labels: "holos.run/component": [if DataServicesOK {"app-definition"}][0]
						// After the App's, as the other roots' definitions.
						annotations: "argocd.argoproj.io/sync-wave": "1"
					}
					spec: {
						schema: DD.schema & {
							kind:   DD.kind
							plural: DD.plural
						}
						resources: [for X in DD.resources {
							id: X.id
							if X.forEach != _|_ {forEach: X.forEach}
							template: X.template
							if X.readyWhen != _|_ {readyWhen: X.readyWhen}
						}]
					}
				}
			}

			// KRO's own access to the three kinds and their status, which it
			// does not hold in the chart's aggregation mode. No
			// aggregate-to-admin or aggregate-to-edit label, as Release and
			// Machine have none, so an owner cannot write one with kubectl.
			ClusterRole: "\(K.release):\(KA.definition)": {
				metadata: labels: (K.aggregateLabel): "true"
				rules: [{
					apiGroups: [KA.group]
					resources: list.Concat([for P in list.Concat([[KA.plural, KA.claim.plural, KA.machinesAPI.plural], [for R in K.app.others {R.plural}], [for S in K.app.services {S.plural}]]) {[P, "\(P)/status"]}])
					verbs: ["get", "list", "watch", "update", "patch"]
				}]
			}

			// KRO's access to exactly the kinds of the compositions' children,
			// cluster-wide as an aggregated role is. The guard holds the
			// writes.
			ClusterRole: "\(K.release):\(KA.definition):children": {
				metadata: labels: (K.aggregateLabel): "true"
				rules: [for GROUP in list.SortStrings([for G, _ in ByGroup {G}]) {
					apiGroups: [GROUP]
					resources: list.SortStrings([for RES, _ in ByGroup[GROUP] {RES}])
					verbs: Verbs
				}]
			}

			// bind on every Role and ClusterRole, for the Claim's and the
			// MachinesAPI's bindings to the roles they render, which are named
			// for the App, so bind cannot name them; escalate is the kro
			// component's (kro:children:rbac). The guard holds each binding
			// to its roleRef and subjects as rendered.
			ClusterRole: "\(K.release):\(KA.definition):bind": {
				metadata: labels: (K.aggregateLabel): "true"
				rules: [{
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["roles", "clusterroles"]
					verbs: ["bind"]
				}]
			}

			// Guard is the write guard of the children of an App, a Claim and
			// a MachinesAPI, machines-api's entry in KRO's guard
			// (KRO.app.guard.machinesAPI, components/kro.cue): the kro
			// component's child guard leaves them to it.
			//
			// It checks what KRO writes, by the kind of the instance that
			// writes it, group, resource, namespace and name, each binding's
			// roleRef and subjects, and each role's rules, and that a child in
			// the App's namespace is in the one the App's Claim made. The rest
			// of what makes an App safe to expand is the admission policies of
			// app_admission.cue: who writes an App, a Claim and a MachinesAPI
			// and what an App's name and creator may be, who writes the
			// definitions, the Atespaces and the GroupGrants, and what no
			// ClusterRoleBinding and no Backend may say.
			ValidatingAdmissionPolicy: (MG.policy): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					failurePolicy: "Fail"
					failurePolicy: HoldsFailure
					matchConstraints: resourceRules: [for GROUP in list.SortStrings([for G, _ in ByGroup {G}]) {
						apiGroups: [GROUP]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						resources: list.SortStrings([for RES, _ in ByGroup[GROUP] {RES}])
					}]
					matchConditions: [
						{
							name:       "kro"
							expression: "request.userInfo.username == '\(K.username)'"
						},
						{
							name:       "app-child"
							expression: MG.child
						},
					]
					variables: [
						{
							name:       "obj"
							expression: "request.operation == 'DELETE' ? oldObject : object"
						},
						// applyset is the ApplySet ID of the instance that writes
						// the object, and oldApplyset the label before an update.
						{
							name:       "applyset"
							expression: "variables.obj.metadata.?labels[?'\(K.applysetLabel)'].orValue('')"
						},
						{
							name:       "oldApplyset"
							expression: "request.operation == 'CREATE' ? '' : oldObject.metadata.?labels[?'\(K.applysetLabel)'].orValue('')"
						},
						// app is the name of the instance that writes the object,
						// which KRO labels its children with: the App's name, as
						// the Claim and the MachinesAPI an App nests are named for
						// it. kind is the instance's kind.
						{
							name:       "app"
							expression: "variables.obj.metadata.?labels[?'\(K.instanceNameLabel)'].orValue('')"
						},
						{
							name:       "kind"
							expression: "variables.obj.metadata.?labels[?'\(K.instanceKindLabel)'].orValue('')"
						},
						{
							name:       "ns"
							expression: "has(request.namespace) && request.namespace != '' && !(request.resource.group == '' && request.resource.resource == 'namespaces') ? request.namespace : ''"
						},
						// children are each definition's children (GuardChildren),
						// by the kind of the instance, and match the one this write
						// is to, by group, resource, namespace and name.
						{
							name:       "children"
							expression: json.Marshal(GuardChildren)
						},
						{
							name: "match"
							// A child of a collection (forEach), whose name is a
							// prefix and *, matches the prefix and a DNS label.
							// Only where a managed service's definition has one.
							let Name = [
								if len(K.app.services) > 0 {"(c.name.endsWith('*') ? (request.name.startsWith(c.name.replace('*', '')) && request.name.substring(size(c.name) - 1).matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$')) : c.name.replace('%s', variables.app) == request.name)"},
								"c.name.replace('%s', variables.app) == request.name",
							][0]
							expression: "(variables.kind in variables.children ? variables.children[variables.kind] : []).filter(c, c.group == request.resource.group && c.resource == request.resource.resource && c.namespace.replace('%s', variables.app) == variables.ns && \(Name))"
						},
					]
					validations: [
						{
							expression:        "variables.applyset != ''"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': it carries no \#(K.applysetLabel) label, so no instance owns it'"#
							reason:            "Forbidden"
						},
						{
							expression:        "request.operation != 'UPDATE' || variables.oldApplyset == variables.applyset"
							messageExpression: #"'KRO may not adopt ' + \#(What) + ': it exists and does not carry the \#(K.applysetLabel) label of the instance that applies it (kubernetes-sigs/kro#957)'"#
							reason:            "Forbidden"
						},
						// A delete is KRO removing what an instance made, which
						// carries that instance's applyset label (above): the
						// prune of a child a definition dropped, or the delete
						// of an instance's children, such as those of an App
						// from before the split, which no definition renders
						// now. Refusing it would leave the instance's
						// finalizer for ever.
						{
							expression:        "request.operation == 'DELETE' || (variables.app != '' && size(variables.match) == 1)"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': the definition of ' + variables.kind + ' renders no such child of ' + variables.kind + ' ' + variables.app"#
							reason:            "Forbidden"
						},
						{
							expression: strings.Join([
								"request.operation == 'DELETE'",
								"!(request.resource.resource in ['rolebindings', 'clusterrolebindings'])",
								"(size(variables.match) == 1 && object.roleRef.kind + '/' + object.roleRef.name == variables.match[0].roleRef.replace('%s', variables.app) && (has(object.subjects) ? object.subjects.map(s, s.kind + '/' + s.?namespace.orValue('') + '/' + s.name).join(',') : '') == variables.match[0].subjects.replace('%s', variables.app))",
							], " || ")
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': its roleRef and subjects are not the ones the definition of ' + variables.kind + ' renders'"#
							reason:            "Forbidden"
						},
						// A Role or ClusterRole has exactly the rules the
						// definition renders for it, with the App's name for %s
						// in its resourceNames, and the impersonator role's
						// oidc:%u is a username of a creator's shape: KRO holds
						// escalate, so the name alone would not hold what a role
						// grants.
						{
							expression: strings.Join([
								"request.operation == 'DELETE'",
								"!(request.resource.resource in ['roles', 'clusterroles'])",
								"(size(variables.match) == 1 && \(#AppRulesCEL) == variables.match[0].rules.replace('%s', variables.app))",
							], " || ")
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': its rules are not the ones the definition of ' + variables.kind + ' renders for it'"#
							reason:            "Forbidden"
						},
						// A child in a namespace is in one of the platform
						// namespaces the definitions name, by an anchored
						// pattern, or in the App's own, the one the Claim of its
						// composition made (#ClaimMade, components/kro.cue): the
						// Claim's own children, and the MachinesAPI's, whose
						// namespace is a field of its spec but is admitted here
						// for who made it alone.
						{
							let Claimed = "\((#ClaimMade & {labels: "variables.obj.metadata.?labels.orValue({})"}).out) && (!(variables.kind in \(json.Marshal(K.app.roots))) || namespaceObject.metadata.?labels[?'\(KA.claim.rootKindLabel)'].orValue('') == variables.kind)"
							let Services = json.Marshal(K.app.serviceKinds)
							let Own = [
								if len(K.app.services) > 0 {"(variables.app != '' && variables.ns == variables.app && !(variables.kind in \(Services)) && \(Claimed)) || (variables.app != '' && variables.ns == variables.app && variables.kind in \(Services) && \((#ServiceMade & {kind: "variables.kind", labels: "variables.obj.metadata.?labels.orValue({})"}).out))"},
								"(variables.app != '' && variables.ns == variables.app && \(Claimed))",
							][0]
							let Service = [if len(K.app.services) > 0 {"; a child of a managed service is only in the namespace the record of its own kind and name made"}, ""][0]
							expression:        "request.operation == 'DELETE' || variables.ns == '' || variables.ns.matches('^(\(strings.Join(Namespaces, "|")))$') || \(Own)"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a child of an app record, a Claim or a MachinesAPI is in the namespace the Claim of its own record made, the own child of a root only where that Claim is of a root of the same kind, or in one of \#(strings.Join(Namespaces, ", ")) alone\#(Service)'"#
							reason:            "Forbidden"
						},
						{
							expression:        "!variables.obj.metadata.?annotations[?'argocd.argoproj.io/tracking-id'].hasValue()"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': Argo CD tracks it'"#
							reason:            "Forbidden"
						},
						{
							expression: strings.Join([
								"request.operation == 'DELETE'",
								"request.resource.resource != 'clusterroles'",
								"(!has(object.aggregationRule) && !(has(object.metadata.labels) && object.metadata.labels.exists(k, k.startsWith('rbac.authorization.k8s.io/aggregate-to-') || k.startsWith('rbac.kro.run/'))))",
							], " || ")
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a ClusterRole KRO writes may not aggregate or be aggregated'"#
							reason:            "Forbidden"
						},
						// A Claim's Namespace carries the labels a claim's does,
						// Substrate's API access and machines-api's app label among
						// them, but not a Pod Security level, which the platform
						// sets.
						{
							expression: strings.Join([
								"request.operation == 'DELETE'",
								"request.resource.resource != 'namespaces'",
								"!(has(object.metadata.labels) && object.metadata.labels.exists(k, \(strings.Join([for P in K.namespaceLabelPrefixes {"k.startsWith('\(P)')"}], " || "))))",
							], " || ")
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a Namespace KRO writes may not carry the labels \#(strings.Join([for P in K.namespaceLabelPrefixes {P + "*"}], ", "))'"#
							reason:            "Forbidden"
						},
					]
				}
			}
			// The kinds only the compositions' children may be: KRO holds every
			// verb on them, cluster-wide, and any other instance's child of
			// one is refused here, as the kro component's child guard matches
			// only its own kinds (KRO.children).
			ValidatingAdmissionPolicy: (MG.kindsPolicy): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					failurePolicy: "Fail"
					matchConstraints: resourceRules: [for GROUP in list.SortStrings([for G, _ in AppOnly {G}]) {
						apiGroups: [GROUP]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						resources: list.SortStrings([for RES, _ in AppOnly[GROUP] {RES}])
					}]
					matchConditions: [
						{
							name:       "kro"
							expression: "request.userInfo.username == '\(K.username)'"
						},
						// Nor the children of another enabled provider's
						// compositions, such as holos-api's data service
						// graphs, which its own guard holds (KRO.app.guard).
						{
							name:       "not-an-app-child"
							expression: "!(\(strings.Join([MG.child, for N, _ in ProviderPlatforms if N != "machinesAPI" if K.app.guard[N] != _|_ {K.app.guard[N].child}], " || ")))"
						},
						// Nor an owned kind's children by an instance of a kind
						// that owns it, such as a HolosAgent's ServiceAccount,
						// which kro-child-guard holds (KRO.ownedChildren).
						if len(K.ownedChildren) > 0 {
							name:       "not-an-owned-child"
							expression: "!\(#OwnedChild.out)"
						},
					]
					validations: [{
						expression:        "false"
						messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + (has(request.namespace) && request.namespace != '' ? request.namespace + '/' : '') + request.name + ': only the children of an App, a Claim or a MachinesAPI may be of this kind'"#
						reason:            "Forbidden"
					}]
				}
			}
			for P in [MG.policy, MG.kindsPolicy] {
				ValidatingAdmissionPolicyBinding: (P): {
					metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
					spec: {
						policyName: P
						validationActions: ["Deny"]
					}
				}
			}
		}
	}
}

// Op and What name the write the guard refuses, as the kro component's do.
let Op = #"' + request.operation.lowerAscii() + '"#
let What = #"request.resource.resource + ' ' + (variables.ns != '' ? variables.ns + '/' : '') + request.name"#

// #AppResources are the resources of the kinds an App's children may be, by
// kind: a child of a kind not here fails the render, so the roles and the
// guard name every kind there is.
#AppResources: {
	Namespace:                "namespaces"
	ConfigMap:                "configmaps"
	Secret:                   "secrets"
	ServiceAccount:           "serviceaccounts"
	Service:                  "services"
	ResourceQuota:            "resourcequotas"
	LimitRange:               "limitranges"
	Deployment:               "deployments"
	Role:                     "roles"
	RoleBinding:              "rolebindings"
	ClusterRole:              "clusterroles"
	ClusterRoleBinding:       "clusterrolebindings"
	Group:                    "groups"
	GroupMembership:          "groupmemberships"
	Client:                   "clients"
	ReferenceGrant:           "referencegrants"
	Organization:             "organizations"
	Repository:               "repositories"
	Atespace:                 "atespaces"
	GroupGrant:               "groupgrants"
	CertificateRequestPolicy: "certificaterequestpolicies"
	Certificate:              "certificates"
	ListenerSet:              "listenersets"
	HTTPRoute:                "httproutes"
	AuthorizationPolicy:      "authorizationpolicies"
	RequestAuthentication:    "requestauthentications"
	ExternalSecret:           "externalsecrets"
	Password:                 "passwords"
	// A root's own resources (AppRootExtras, onyx_standalone.cue,
	// persistence_layer.cue).
	Cluster:     "clusters"
	SecretStore: "secretstores"
	Issuer:      "issuers"
	StatefulSet: "statefulsets"
	// A managed data service's (DataServiceDefinitions, data_services.cue).
	Database: "databases"
}

// #AppCreator is what the authenticator names an App's creator by, after its
// username prefix (PlatformAuthenticator.#User): their email from the
// oidcNames gate on, and their username before it. #AppCreatorPattern is the
// RE2 of that name's shape.
#AppCreator: {
	email:    string
	username: string
	out: [if PlatformAuthenticator.oidcNames.released {email}, username][0]
}
#AppCreatorPattern: [if PlatformAuthenticator.oidcNames.released {#AppEmailPattern}, #AppUsernamePattern][0]

// #AppRules are RBAC rules as one string, as the guard compares them: each
// rule's apiGroups, resources, verbs, resourceNames and nonResourceURLs, each
// list joined by commas, the five joined by |, and the rules by ;.
// #AppRulesCEL spells the rules of the object written the same way, with each
// resourceName that is the authenticator's username prefix and a creator's
// name of its shape (#AppCreator) as that prefix and %u, and, where the child the write
// matches has a namePrefix (#DataServiceChild), without each name of a rule
// on secrets alone that is that prefix and a DNS label: the Secrets of a
// collection's items, which the definition names by an expression.
#AppRules: {
	in: [...{...}]
	out: strings.Join([for R in in {
		strings.Join([for F in #AppRuleFields {
			[if R[F] != _|_ {strings.Join(R[F], ",")}, ""][0]
		}], "|")
	}], ";")
}
#AppRuleFields: ["apiGroups", "resources", "verbs", "resourceNames", "nonResourceURLs"]
#AppRulesCEL: {
	let P = PlatformAuthenticator.usernamePrefix
	let NP = "variables.match[0].?namePrefix.orValue('')"
	let Item = "(\(NP) != '' && r.?resources.orValue([]) == ['secrets'] && n.startsWith(\(NP)) && n.substring(size(\(NP))).matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$'))"
	let Names = "r.?resourceNames.orValue([]).filter(n, !\(Item)).map(n, n.startsWith('\(P)') && n.substring(\(len(P))).matches('\(#AppCreatorPattern)') ? '\(P)%u' : n)"
	"object.?rules.orValue([]).map(r, r.?apiGroups.orValue([]).join(',') + '|' + r.?resources.orValue([]).join(',') + '|' + r.?verbs.orValue([]).join(',') + '|' + \(Names).join(',') + '|' + r.?nonResourceURLs.orValue([]).join(',')).join(';')"
}

// #AppUsernamePattern is a creator's username, the RE2 of #Username
// (projects/projects.cue) and of the App's schema.
#AppUsernamePattern: "^[a-z0-9]+([-.][a-z0-9]+)*$"

// #AppUnset2 is in without the field at path, two deep.
#AppUnset2: {
	in: {...}
	path: [string, string]
	out: {
		for F, V in in if F != path[0] {(F): V}
		(path[0]): {for F, V in in[path[0]] if F != path[1] {(F): V}}
	}
}

// #AppSet2 and #AppSet3 are in with the field at path, two or three deep,
// set to value.
#AppSet2: {
	in: {...}
	path: [string, string]
	value: _
	out: {
		for F, V in in if F != path[0] {(F): V}
		(path[0]): {
			for F, V in in[path[0]] if F != path[1] {(F): V}
			(path[1]): value
		}
	}
}
#AppSet3: {
	in: {...}
	path: [string, string, string]
	value: _
	out: {
		for F, V in in if F != path[0] {(F): V}
		(path[0]): {
			for F, V in in[path[0]] if F != path[1] {(F): V}
			(path[1]): {
				for F, V in in[path[0]][path[1]] if F != path[2] {(F): V}
				(path[2]): value
			}
		}
	}
}
