package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// SharedGuards are the admission policies of the kinds and the namespaces
// that KRO and Argo CD both write: a console project (ProjectRoot) and a CUE
// claim make objects of the same kinds, an Atespace and a GroupGrant among
// them, and each side refuses to take the other's. They are the kro
// component's, so they hold on every cluster where KRO expands an instance.
// Each denies in the API server's own process, with failurePolicy Fail, in a
// sentence a person can read.
//
//   - atespaces: only Argo CD, for a claim, and KRO, for a console project,
//     write an Atespace. It names as owners only ServiceAccounts in the
//     namespace of its own name, and as editors those and the platform's
//     servers that edit it.
//   - groupGrants: the same writers of a GroupGrant, which grants only the
//     groups of the project it is named for.
//   - backendImpersonation: no Backend of holos-authenticator sets
//     spec.impersonation.
//   - argoCD: Argo CD writes no object of a KRO instance.
//   - argoCDNamespace: in a console project's namespace Argo CD writes only
//     the kinds marked for git (ProjectRoot.git).
//
// The reconciler of an Atespace or a GroupGrant, holos-controller or
// holos-authenticator, and the garbage collector change finalizers and
// status alone.
SharedGuards: {
	atespaces:            "\(KRO.release)-atespaces"
	groupGrants:          "\(KRO.release)-groupgrants"
	backendImpersonation: "\(KRO.release)-backend-impersonation"
	argoCD:               "\(KRO.release)-argocd-guard"
	argoCDNamespace:      "\(KRO.release)-argocd-namespace-guard"

	names: [atespaces, groupGrants, backendImpersonation, argoCD, if ProjectRoot.enabled {argoCDNamespace}]

	// holosAPIClaims are the CUE claims on the cluster whose atespace
	// holos-api edits (HolosAPI.atespaces), sorted: those that opt in to the
	// Holos API (#Project.holosAPI) and, where static sites are installed,
	// every claim.
	holosAPIClaims: list.SortStrings([for NAME, _ in HolosAPI.atespaces {NAME}])

	#article: {
		Atespace:   "an"
		GroupGrant: "a"
	}
}

_Resources: {
	let G = SharedGuards
	let K = KRO
	let U = K.admission.users & {
		controller:    "system:serviceaccount:\(PlatformController.namespace):\(PlatformController.name)-manager"
		authenticator: "system:serviceaccount:\(PlatformAuthenticator.namespace):\(PlatformAuthenticator.name)"
	}

	// atespaces and groupGrants hold who writes the kinds a console project's
	// children and a CUE claim's objects share, and what they say.
	for P in [
		{
			policy:     G.atespaces
			group:      "substrate.holos.run"
			resource:   "atespaces"
			kind:       "Atespace"
			reconciler: U.controller
			// owners are ServiceAccounts in the namespace of the
			// Atespace's name, and editors those and the Holos API server
			// in the Atespace of a CUE claim whose
			// atespace it edits (HolosAPI.atespaces) and in no other: own is
			// the prefix of such a principal, compared as a string so
			// that the name is never read as a pattern, and holosAPI the
			// names of those claims on this cluster, where it runs holos-api.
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
				{name: "holosAPI", expression: json.Marshal(G.holosAPIClaims)},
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
			let ED = "((p == '\(HolosAPI.principal)' && \(EDITED))\(WED) || \(OWN))"
			content: {
				expression:        "object.spec.?owners.orValue([]).all(p, \(OWN)) && object.spec.?editors.orValue([]).all(p, \(ED))"
				message:           "An Atespace's owners are ServiceAccounts in the namespace of its name, and its editors those and the servers of the platform that edit the project's atespace."
				messageExpression: "'Atespace ' + request.name + ' may name as owners only the ServiceAccounts of namespace ' + object.metadata.name + ', and as editors those' + (\(EDITED) ? ' and \(HolosAPI.principal)' : '')\(WMSG) + '; ' + object.spec.?owners.orValue([]).filter(p, !\(OWN)).map(p, p + ' is an owner').join(', ') + (object.spec.?owners.orValue([]).exists(p, !\(OWN)) && object.spec.?editors.orValue([]).exists(p, !\(ED)) ? ', ' : '') + object.spec.?editors.orValue([]).filter(p, !\(ED)).map(p, p + ' is an editor').join(', ') + '.'"
			}
			// KRO writes a console project's Atespace, which never adopts one
			// it did not make; only a claim's,
			// which Argo CD writes, takes over the one its hook Job made.
			extra: [{
				expression:        "variables.user != '\(U.kro)' || !object.spec.?adopt.orValue(false)"
				message:           "KRO may not write an Atespace with spec.adopt: a project never takes over an atespace it did not make."
				messageExpression: "'KRO may not write Atespace ' + request.name + ' with spec.adopt: a project never takes over an atespace it did not make.'"
			}]
		},
		{
			policy:     G.groupGrants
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
					message:           "Only its reconciler may write the status of \(G.#article[P.kind]) \(P.kind)."
					messageExpression: "'Only ' + '\(P.reconciler)' + ' may write the status of \(P.kind) ' + request.name + ', and ' + variables.user + ' is not it.'"
					reason:            "Forbidden"
				},
				{
					expression:        "variables.status || variables.writer || (request.operation == 'UPDATE' && variables.user in \(json.Marshal([P.reconciler, U.garbageCollector])) && variables.finalizersOnly) || (request.operation == 'DELETE' && variables.user in \(json.Marshal([U.garbageCollector, U.namespaceController])))"
					message:           "Only Argo CD and KRO may write \(G.#article[P.kind]) \(P.kind), and its reconciler may change only its finalizers and status."
					messageExpression: "variables.user == '\(P.reconciler)' && request.operation == 'UPDATE' ? 'The reconciler may change only the finalizers and the status of \(P.kind) ' + request.name + '.' : 'Only Argo CD and KRO may ' + request.operation.lowerAscii() + ' \(P.kind) ' + request.name + ', and ' + variables.user + ' is neither.'"
					reason:            "Forbidden"
				},
				{
					// Not where the reconciler lets go of an object being
					// deleted: the claim is off the lists by then, so its own
					// editors would hold the finalizer for good.
					expression:        "request.operation == 'DELETE' || variables.status || (variables.finalizersOnly && has(object.metadata.deletionTimestamp)) || (\(P.content.expression))"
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

	// backendImpersonation refuses delegated impersonation on any Backend:
	// each project's impersonator role names its people, and delegated
	// impersonation would let one of them act as another.
	ValidatingAdmissionPolicy: (G.backendImpersonation): spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [{
			apiGroups: ["authenticator.holos.run"]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE"]
			resources: ["backends"]
		}]
		validations: [{
			expression:        "!has(object.spec) || !has(object.spec.impersonation)"
			message:           "A Backend may not set spec.impersonation: each project's impersonator role names its people, and delegated impersonation would let a person act as another."
			messageExpression: "'Backend ' + request.name + ' may not set spec.impersonation: each project\\'s impersonator role names its people, and delegated impersonation would let a person act as another.'"
			reason:            "Forbidden"
		}]
	}

	let Where = "request.kind.kind + ' ' + (has(request.namespace) && request.namespace != '' && request.kind.kind != 'Namespace' ? request.namespace + '/' : '') + request.name"

	// argoCD refuses Argo CD's write of an object that carries the labels of
	// an instance of KRO, before or after the write: a CUE claim of a console
	// project's name renders objects of the same names, and its Application
	// would otherwise take them over, or prune them. An ApplySet of another
	// tool, such as kubectl's, carries no kro.run/ label and is not refused.
	// It matches the application controller alone, so KRO, the reconcilers
	// and the admin are not matched. It leaves out AppProject, whose status
	// Argo CD itself writes.
	//
	// Argo CD's server-side diff sends each object as a dry run when it
	// compares, so the refusal is the Application's ComparisonError, and
	// nothing is written.
	ValidatingAdmissionPolicy: (G.argoCD): spec: {
		failurePolicy: "Fail"
		matchConstraints: resourceRules: [for GROUP, RS in ArgoCDGuarded {
			apiGroups: [GROUP]
			apiVersions: ["*"]
			operations: ["CREATE", "UPDATE", "DELETE"]
			resources: RS
		}]
		matchConditions: [{
			name:       "argocd"
			expression: "request.userInfo.username == '\(U.argoCD)'"
		}]
		let KROOf = {
			in:  string
			out: "(\(in)[?'\(K.applysetLabel)'].orValue('') != '' && \(in)[?'\(K.instanceKindLabel)'].orValue('') != '')"
		}
		variables: [
			{name: "oldLabels", expression: "request.operation == 'CREATE' || oldObject == null ? {} : oldObject.metadata.?labels.orValue({})"},
			{name: "newLabels", expression: "request.operation == 'DELETE' || object == null ? {} : object.metadata.?labels.orValue({})"},
			{name: "kro", expression: "\((KROOf & {in: "variables.oldLabels"}).out) ? variables.oldLabels : \((KROOf & {in: "variables.newLabels"}).out) ? variables.newLabels : {}"},
		]
		validations: [{
			expression:        "size(variables.kro) == 0"
			message:           "The object belongs to an instance of KRO, and Argo CD may not write it."
			messageExpression: "\(Where) + ' belongs to ' + variables.kro[?'\(K.instanceKindLabel)'].orValue('') + ' ' + variables.kro[?'\(K.instanceNameLabel)'].orValue('') + ', an instance KRO manages (\(K.applysetLabel)=' + variables.kro[?'\(K.applysetLabel)'].orValue('') + '), and Argo CD may not ' + request.operation.lowerAscii() + ' it.'"
			reason:            "Forbidden"
		}]
	}

	// argoCDNamespace matches every namespaced resource, so that an object of
	// any kind is refused in a console project's namespace, whatever order
	// Argo CD writes them in. Its check reads the labels of the Namespace the
	// object is in, which the API server has at hand; a Namespace and a
	// cluster-scoped object are not matched.
	if ProjectRoot.enabled {
		let PR = ProjectRoot
		let NS = "variables.nsLabels"
		ValidatingAdmissionPolicy: (G.argoCDNamespace): spec: {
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
			variables: [
				{name: "nsLabels", expression: "namespaceObject == null ? {} : namespaceObject.metadata.?labels.orValue({})"},
				// fromGit is a write Argo CD may make in a console project's
				// namespace: of a contract kind its package marks for git
				// (Contracts, components/console-project-root.cue), and of the
				// status and the operation of an owner's Application there,
				// whose spec project-root-applications holds.
				{
					name:       "fromGit"
					expression: "request.?subResource.orValue('') == '' && (request.resource.group + '/' + request.resource.resource in \(json.Marshal(PR.git.kinds)) || (request.operation == 'UPDATE' && request.resource.group == 'argoproj.io' && request.resource.resource == 'applications'))"
				},
			]
			// KRO stamps the root's kind on its Namespace, and only a root's
			// Namespace carries ProjectRoot.namespaceLabel (kro-child-guard).
			// A CUE claim of the same name, which project-root-names refuses
			// only while the claim is in the render, cannot write in it. The
			// contract kinds marked for git pass, which the project's owners
			// sync from a repository of theirs (ProjectRoot.git).
			validations: [{
				expression:        "!(\(NS)[?'\(K.instanceKindLabel)'].orValue('') == '\(PR.kind)' && \(NS)[?'\(K.instanceGroupLabel)'].orValue('') == '\(PR.group)') && !(\(NS)[?'\(PR.namespaceLabel)'].hasValue()) || variables.fromGit"
				message:           "The object is in the Namespace of a console project, a \(PR.kind), which KRO manages; a CUE claim of the same name cannot write in it."
				messageExpression: "\(Where) + ' is in Namespace ' + request.namespace + ', which belongs to \(PR.kind) ' + request.namespace + ', a console project, and KRO manages; a CUE claim of the same name cannot write in it, and Argo CD may not ' + request.operation.lowerAscii() + ' it. From git it may write the kinds \(strings.Join(PR.git.kinds, ", ")) alone there (docs/project-git.md). Rename the claim, or have the project released first.'"
				reason:            "Forbidden"
			}]
		}
	}

	// In the wave before the rest of the component, as its other guards.
	for P in G.names {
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

// ArgoCDGuarded are the resources SharedGuards.argoCD matches, by API group:
// every kind a KRO instance's children are on a cluster, a console project's,
// a Coder workspace's and the Holos API's data service graphs' among them,
// which a CUE claim renders too or could.
let ArgoCDGuarded = {
	"": ["configmaps", "limitranges", "namespaces", "persistentvolumeclaims", "pods", "resourcequotas", "secrets", "serviceaccounts", "services"]
	"apps": ["deployments", "statefulsets"]
	"authenticator.holos.run": ["groupgrants"]
	"cert-manager.io": ["certificates", "issuers"]
	"external-secrets.io": ["externalsecrets", "secretstores"]
	"gateway.networking.k8s.io": ["httproutes", "listenersets"]
	"generators.external-secrets.io": ["passwords"]
	"keycloak.holos.run": ["clients", "groupmemberships", "groups"]
	"networking.k8s.io": ["networkpolicies"]
	"policy.cert-manager.io": ["certificaterequestpolicies"]
	"postgresql.cnpg.io": ["clusters", "databases"]
	"quay.holos.run": ["organizations", "repositories"]
	"rbac.authorization.k8s.io": ["clusterrolebindings", "clusterroles", "rolebindings", "roles"]
	"security.holos.run": ["referencegrants"]
	"security.istio.io": ["authorizationpolicies", "requestauthentications"]
	"substrate.holos.run": ["atespaces"]
}
