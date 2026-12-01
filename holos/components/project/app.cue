package holos

import (
	"encoding/json"
	"list"
	"regexp"
	"strings"
)

// app-definition is the ResourceGraphDefinition of the App kind (KRO.app,
// components/kro.cue), rendered from this directory with the parameter app:
// definition, on a cluster that names the component (registry.cue). An App
// is an app of the Machines service as a record: a cluster-scoped object,
// named for the app, whose spec holds who created it and in which
// organization, and which KRO expands into what a claim that opts in to the
// Machines API stands for (#ClaimRender, claim.cue), with the App's name in
// place of the claim's and its creator in place of the owner. Nothing writes
// an App yet but a platform owner by hand.
//
// The children are the placeholder claim's objects (#ClaimPlaceholderRender,
// claim.cue), with machinesAPI and every pin of this cluster, and with the
// creator as a person the platform knows (#creatorKnown): every string of the
// placeholder's name becomes ${schema.metadata.name}, and its owner's
// username and email the creator's. So the definition and a CUE claim are one
// render, and TestAppDefinition (holos/rendertest) checks that, object by
// object, an App's children are what a CUE claim of the same name and owner
// renders, but for the differences AppDifferences lists, which this file reads
// too, so the list is the one place either changes.
//
// The component also renders what KRO needs to expand an App: the aggregated
// ClusterRoles for the App kind and for exactly the children's kinds, and the
// write guard that holds KRO's writes of an App's children to exactly the
// objects, namespaces and names the definition renders (Guard, below).
//
// It renders from components/project/, beside claim.cue, rather than from a
// directory of its own: holos v0.106.0's CUE fails other components' renders
// when #ClaimRender is in components/ (claim.cue, the header).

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

	// kro is what KRO needs and the claim's CUE has not. None of it is a
	// difference once the expressions are evaluated, but the order
	// annotations, which the test checks and then leaves out.
	kro: {
		namespace: "Every child in the App's namespace sets metadata.namespace to ${<namespace child>.metadata.name}, a reference to the Namespace child, so it is created after the Namespace and deleted before it. The resource id namespace is reserved by KRO, so the Namespace's id is namespaceApp."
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

// _appObjects are the placeholder claim's objects, both artifacts, with the
// creator as a person the platform knows, by kind and name, as plain data:
// _appDefinition's input. They are read from the artifacts, as the render
// reads them, and in a field, not a let: holos v0.106.0's CUE leaves the
// ReferenceGrant's disjunction between the Gateway API's kind and
// holos-controller's unresolved otherwise, and refuses both.
if ProjectName == "" && PlaceholderTag == "" && AppTag == "definition" {
	_appArtifacts: (#ClaimRender & #ClaimPlaceholderRender & {#creatorKnown: true}).artifacts
	_appObjects: {
		for A in _appArtifacts
		for KIND, OS in json.Unmarshal(json.Marshal(A.generators[0].resources))
		for _, O in OS {("\(KIND)/\(O.metadata.name)"): O}
	}
	holos: spec: artifacts: [(#ResourcesArtifact & {resources: _appDefinition.resources}).artifact]

	// _appDefinition is the App's ResourceGraphDefinition and what KRO needs
	// for it, on this cluster.
	_appDefinition: {
		objects: _appObjects

		let PH = #ClaimPlaceholder
		let D = AppDifferences
		let K = KRO

		// Pattern is the placeholder's name as %s, for the names in
		// AppDifferences and the write guard.
		let Unpattern = {
			for X in list.Concat([D.omitted, [for X in D.kro.order.refs {X.to}], [for X in D.kro.order.refs if X.from.name != _|_ {X.from}], [D.kro.order.namespace]]) if X.name != _|_ {
				(X.name): strings.Replace(X.name, "%s", PH.name, -1)
			}
		}
		let KeyOf = {
			kind: string
			name: string
			key:  "\(kind)/\(Unpattern[name])"
		}

		// All are the claim's objects, both artifacts, by kind and name.
		let All = objects
		let OmittedKeys = {for X in D.omitted if X.name != _|_ {((KeyOf & {kind: X.kind, name: X.name}).key): X}}
		let OmittedKinds = {for X in D.omitted if X.name == _|_ {(X.kind): X}}
		_omittedRendered: [for KEY, _ in OmittedKeys if All[KEY] == _|_ {"AppDifferences omits \(KEY), which the placeholder claim does not render"}] & []

		// Kept are the objects an App has a child for.
		let Kept = {
			for KEY, O in All if OmittedKeys[KEY] == _|_ if OmittedKinds[O.kind] == _|_ {(KEY): O}
		}

		// ID is each child's resource id: its kind in lower camel case
		// (HTTPRoute as httpRoute), then
		// its name's words with the placeholder's name as App. Two children with
		// one id conflict (IDs), and KRO's rules for an id are checked.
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

		// E are the expressions of the App's schema that stand for the
		// placeholder's strings.
		let E = {
			name:     "${schema.metadata.name}"
			username: "${schema.spec.creator.username}"
			email:    "${schema.spec.creator.email}"
		}

		// Expressions are the only ${...} a child may hold: the schema's three,
		// and a reference to another child's name.
		let Expression = #"^\$\{(schema\.metadata\.name|schema\.spec\.creator\.(username|email)|[a-z][a-zA-Z0-9]*\.(metadata|spec)\.name)\}$"#

		// Group is each child's API group.
		let GroupOf = {
			apiVersion: string
			let P = strings.Split(apiVersion, "/")
			group: [if len(P) == 2 {P[0]}, ""][0]
		}

		// Children are the App's resources, by the claim's key.
		let Children = {
			for KEY, O in Kept {
				let I = ID[KEY]
				let G = (GroupOf & {apiVersion: O.apiVersion}).group

				// The placeholder's strings as the schema's expressions, the
				// namespace as a reference to the Namespace child, and the
				// fields AppDifferences sets otherwise or removes.
				let J0 = json.Marshal(O)
				let J1 = strings.Replace(strings.Replace(strings.Replace(J0, PH.owner.email, E.email, -1), PH.owner.username, E.username, -1), PH.name, E.name, -1)
				let J2 = [
					if O.kind == "Namespace" {J1},
					strings.Replace(J1, "\"namespace\":\"\(E.name)\"", "\"namespace\":\"${\(NSID).metadata.name}\"", -1),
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

				// Ref is the field that names another child, as a reference.
				let Ref = {
					if O.roleRef != _|_ {
						let T = "\(O.roleRef.kind)/\(O.roleRef.name)"
						if Kept[T] != _|_ {
							path: ["roleRef", "name"]
							expr: "${\(ID[T]).metadata.name}"
						}
					}
					if O.kind == "GroupMembership" {
						path: ["spec", "groupRef", "name"]
						expr: "${\(ID["Group/\(O.spec.groupRef.name)"]).metadata.name}"
					}
					if O.kind == "Repository" {
						path: ["spec", "organizationRef"]
						expr: "${\(ID["Organization/\(O.spec.organizationRef)"]).spec.name}"
					}
				}
				let P2 = [
					if Ref.path != _|_ if len(Ref.path) == 2 {(#AppSet2 & {in: P, path: Ref.path, value: Ref.expr}).out},
					if Ref.path != _|_ if len(Ref.path) == 3 {(#AppSet3 & {in: P, path: Ref.path, value: Ref.expr}).out},
					P,
				][0]
				let J4 = json.Marshal(P2)

				// Targets are the children this one must refer to for the order,
				// by id: the Namespace, and the refs of AppDifferences whose from
				// is this child.
				let Targets = {
					if KEY != NamespaceKey {(NSID): true}
					for X in D.kro.order.refs {
						if X.from.group != _|_ if X.from.group == G {((ID[(KeyOf & X.to).key])): true}
						if X.from.name != _|_ if (KeyOf & X.from).key == KEY {((ID[(KeyOf & X.to).key])): true}
					}
				}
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
					id:       I
					group:    G
					resource: #AppResources[O.kind]
					object:   O
					template: {
						for F, V in P2 if F != "metadata" {(F): V}
						metadata: {
							for F, V in P2.metadata if F != "annotations" {(F): V}
							if len(Annotations) > 0 {annotations: Annotations}
						}
					}
					for X in D.kro.readyWhen.kinds if X.group == G && X.kind == O.kind {
						readyWhen: ["${\(I).?status.?conditions.orValue([]).exists(c, c.type == 'Ready' && c.status == 'True' && c.?observedGeneration.orValue(0) == \(I).metadata.generation)}"]
					}

					// No ${ but the expressions above, and no word of the
					// placeholder's left.
					let T = json.Marshal(template)
					_expressions: [for X in regexp.FindAll(#"\$\{[^}]*\}"#, T, -1) if X !~ Expression {X}] & []
					_dollars:     strings.Count(T, "${") & len(regexp.FindAll(#"\$\{[^}]*\}"#, T, -1))
					_placeholder: strings.Contains(T, "placeholder") & false
				}
			}
		}

		// Sorted are the children in the order of their ids, which KRO does not
		// read: it orders them by their references.
		let Sorted = [for I in list.SortStrings([for _, C in Children {C.id}]) {Children[_ids[I]]}]

		// ByGroup are the children's resources by API group, for the roles and
		// the guard.
		let ByGroup = {
			for C in Children {(C.group): (C.resource): true}
		}

		// AppOnly are the resources of ByGroup that are not the kro
		// component's children (KRO.children).
		let Generic = {for C in K.children for RES in C.resources {(C.group): (RES): true}}
		let AppOnly = {
			for G, RS in ByGroup for RES, _ in RS if Generic[G][RES] == _|_ {(G): (RES): true}
		}

		// Verbs are what KRO does to a child, as for the kro component's
		// children (components/kro).
		let Verbs = ["get", "list", "watch", "create", "update", "patch", "delete"]

		// Pattern is a name with the App's name as %s.
		let Pattern = {
			in:  string
			out: strings.Replace(in, PH.name, "%s", -1)
		}

		// GuardChildren are the children as the guard matches them: API group,
		// resource, namespace and name, with %s for the App's name, and for a
		// binding its roleRef, Kind/name, and its subjects,
		// Kind/namespace/name, joined by commas.
		let GuardChildren = [for C in Sorted {
			group:     C.group
			resource:  C.resource
			namespace: (Pattern & {in: [if C.object.metadata.namespace != _|_ {C.object.metadata.namespace}, ""][0]}).out
			name: (Pattern & {in: C.object.metadata.name}).out
			roleRef: [
				if C.object.roleRef != _|_ {(Pattern & {in: "\(C.object.roleRef.kind)/\(C.object.roleRef.name)"}).out},
				"",
			][0]
			subjects: [
				if C.object.subjects != _|_ {strings.Join([for S in C.object.subjects {
					(Pattern & {in: "\(S.kind)/\([if S.namespace != _|_ {S.namespace}, ""][0])/\(S.name)"}).out
				}], ",")},
				"",
			][0]
			// rules are a Role's or ClusterRole's rules as the guard compares
			// them (#AppRules), with %s for the App's name and %u for its
			// creator's username, which the impersonator role names as
			// oidc:%u and nothing else does.
			rules: [
				if C.object.rules != _|_ {
					let R = (#AppRules & {in: C.object.rules}).out
					let U = strings.Replace(R, PlatformAuthenticator.usernamePrefix+PH.owner.username, PlatformAuthenticator.usernamePrefix+"%u", -1)
					(Pattern & {in: U & !~PH.owner.username}).out
				},
				"",
			][0]
		}]

		// Namespaces are the namespaces outside the App's own that its
		// children are in, which the guard holds KRO's writes to by an
		// anchored pattern.
		let Namespaces = list.SortStrings([for N, _ in {
			for C in GuardChildren if C.namespace != "" && C.namespace != "%s" {(C.namespace): true}
		} {N}])

		resources: #Resources & {
			ResourceGraphDefinition: (K.app.definition): {
				metadata: labels: "holos.run/component": "app-definition"
				spec: {
					schema: {
						apiVersion: K.app.version
						kind:       K.app.kind
						group:      K.app.group
						plural:     K.app.plural
						scope:      "Cluster"
						categories: [MachinesAPI.name]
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
						status: namespace: "${\(NSID).metadata.name}"
						additionalPrinterColumns: [
							{name: "Creator", type: "string", jsonPath: ".spec.creator.username"},
							{name: "State", type: "string", jsonPath: ".status.state"},
							{name: "Age", type: "date", jsonPath: ".metadata.creationTimestamp"},
						]
					}
					resources: [for C in Sorted {
						id:       C.id
						template: C.template
						if C.readyWhen != _|_ {readyWhen: C.readyWhen}
					}]
				}
			}

			// KRO's own access to the App kind and its status, which it does not
			// hold in the chart's aggregation mode. No aggregate-to-admin or
			// aggregate-to-edit label, as Release and Machine have none, so an
			// owner cannot write an App with kubectl.
			ClusterRole: "\(K.release):\(K.app.definition)": {
				metadata: labels: (K.aggregateLabel): "true"
				rules: [{
					apiGroups: [K.app.group]
					resources: [K.app.plural, "\(K.app.plural)/status"]
					verbs: ["get", "list", "watch", "update", "patch"]
				}]
			}

			// KRO's access to exactly the kinds of an App's children, cluster-wide
			// as an aggregated role is. The guard holds the writes.
			ClusterRole: "\(K.release):\(K.app.definition):children": {
				metadata: labels: (K.aggregateLabel): "true"
				rules: [for GROUP in list.SortStrings([for G, _ in ByGroup {G}]) {
					apiGroups: [GROUP]
					resources: list.SortStrings([for RES, _ in ByGroup[GROUP] {RES}])
					verbs: Verbs
				}]
			}

			// bind on every Role and ClusterRole, for the App's bindings to the
			// roles it renders, which are named for the App, so bind cannot name
			// them; escalate is the kro component's (kro:children:rbac). The
			// guard holds each binding to its roleRef and subjects as rendered.
			ClusterRole: "\(K.release):\(K.app.definition):bind": {
				metadata: labels: (K.aggregateLabel): "true"
				rules: [{
					apiGroups: ["rbac.authorization.k8s.io"]
					resources: ["roles", "clusterroles"]
					verbs: ["bind"]
				}]
			}

			// Guard is the write guard of an App's children: the kro component's
			// child guard leaves them to it (#AppChild, components/kro.cue).
			//
			// It checks what KRO writes, by group, resource, namespace and name,
			// each binding's roleRef and subjects, and each role's rules. The
			// rest of what makes an App safe to expand is the admission
			// policies of app_admission.cue: who writes an App and what its
			// name and creator may be, who writes the definition, the
			// Atespaces and the GroupGrants, and what no ClusterRoleBinding
			// and no Backend may say.
			ValidatingAdmissionPolicy: (K.app.guard): {
				metadata: annotations: "argocd.argoproj.io/sync-wave": "-1"
				spec: {
					failurePolicy: "Fail"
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
							expression: #AppChild
						},
					]
					variables: [
						{
							name:       "obj"
							expression: "request.operation == 'DELETE' ? oldObject : object"
						},
						// applyset is the ApplySet ID of the App that writes the
						// object, and oldApplyset the label before an update.
						{
							name:       "applyset"
							expression: "variables.obj.metadata.?labels[?'\(K.applysetLabel)'].orValue('')"
						},
						{
							name:       "oldApplyset"
							expression: "request.operation == 'CREATE' ? '' : oldObject.metadata.?labels[?'\(K.applysetLabel)'].orValue('')"
						},
						// app is the App's name, which KRO labels its children with.
						{
							name:       "app"
							expression: "variables.obj.metadata.?labels[?'\(K.instanceNameLabel)'].orValue('')"
						},
						{
							name:       "ns"
							expression: "has(request.namespace) && request.namespace != '' && !(request.resource.group == '' && request.resource.resource == 'namespaces') ? request.namespace : ''"
						},
						// children are the definition's children (GuardChildren), and
						// match the one this write is to, by group, resource,
						// namespace and name.
						{
							name:       "children"
							expression: json.Marshal(GuardChildren)
						},
						{
							name:       "match"
							expression: "variables.children.filter(c, c.group == request.resource.group && c.resource == request.resource.resource && c.namespace.replace('%s', variables.app) == variables.ns && c.name.replace('%s', variables.app) == request.name)"
						},
					]
					validations: [
						{
							expression:        "variables.applyset != ''"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': it carries no \#(K.applysetLabel) label, so no App owns it'"#
							reason:            "Forbidden"
						},
						{
							expression:        "request.operation != 'UPDATE' || variables.oldApplyset == variables.applyset"
							messageExpression: #"'KRO may not adopt ' + \#(What) + ': it exists and does not carry the \#(K.applysetLabel) label of the App that applies it (kubernetes-sigs/kro#957)'"#
							reason:            "Forbidden"
						},
						{
							expression:        "variables.app != '' && size(variables.match) == 1"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': the App definition renders no such child of App ' + variables.app"#
							reason:            "Forbidden"
						},
						{
							expression: strings.Join([
								"request.operation == 'DELETE'",
								"!(request.resource.resource in ['rolebindings', 'clusterrolebindings'])",
								"(size(variables.match) == 1 && object.roleRef.kind + '/' + object.roleRef.name == variables.match[0].roleRef.replace('%s', variables.app) && (has(object.subjects) ? object.subjects.map(s, s.kind + '/' + s.?namespace.orValue('') + '/' + s.name).join(',') : '') == variables.match[0].subjects.replace('%s', variables.app))",
							], " || ")
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': its roleRef and subjects are not the ones the App definition renders'"#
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
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': its rules are not the ones the App definition renders for it'"#
							reason:            "Forbidden"
						},
						// A child in a namespace is in the App's own, or in one of
						// the platform namespaces the definition names, by an
						// anchored pattern.
						{
							expression:        "variables.ns == '' || (variables.app != '' && variables.ns == variables.app) || variables.ns.matches('^(\(strings.Join(Namespaces, "|")))$')"
							messageExpression: #"'KRO may not \#(Op) ' + \#(What) + ': a child of an App is in the App\'s own namespace or in one of \#(strings.Join(Namespaces, ", ")) alone'"#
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
						// An App's Namespace carries the labels a claim's does,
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
			// The kinds only an App's children may be: KRO holds every verb on
			// them for the App, cluster-wide, and any other instance's child
			// of one is refused here, as the kro component's child guard
			// matches only its own kinds (KRO.children).
			ValidatingAdmissionPolicy: (K.app.kindsGuard): {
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
						{
							name:       "not-an-app-child"
							expression: "!(\(#AppChild))"
						},
					]
					validations: [{
						expression:        "false"
						messageExpression: #"'KRO may not ' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + (has(request.namespace) && request.namespace != '' ? request.namespace + '/' : '') + request.name + ': only the children of an App may be of this kind'"#
						reason:            "Forbidden"
					}]
				}
			}
			for P in [K.app.guard, K.app.kindsGuard] {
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
}

// #AppRules are RBAC rules as one string, as the guard compares them: each
// rule's apiGroups, resources, verbs, resourceNames and nonResourceURLs, each
// list joined by commas, the five joined by |, and the rules by ;.
// #AppRulesCEL spells the rules of the object written the same way, with each
// resourceName that is the authenticator's username prefix and a username of
// a creator's shape as that prefix and %u.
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
	let Names = "r.?resourceNames.orValue([]).map(n, n.startsWith('\(P)') && n.substring(\(len(P))).matches('\(#AppUsernamePattern)') ? '\(P)%u' : n)"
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
