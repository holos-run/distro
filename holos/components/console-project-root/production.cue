package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// _ProjectWriters says who asks, for the rules that hold what a project's people
// write. Each is a match condition, or the CEL of one.
_ProjectWriters: {
	let D = DelegatedWrites

	// ClientExtra is what the authenticator adds to a request that comes through the
	// Holos API, which is how the console and the connectors ask. D.extras are those of
	// a write that the console delegates.
	let ClientExtra = PlatformAuthenticator.holosAPI.extra.key

	// people leaves out the site's owners. Their way in is kubectl. A write through
	// the console or a connector is held for them too, since an agent makes it as
	// easily for production as for a test.
	people: {
		name:       "not-the-platform-team"
		expression: "!request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(D.deleters))) || \(json.Marshal(list.Concat([[ClientExtra], D.extras]))).exists(k, k in request.userInfo.?extra.orValue({}))"
	}
	cluster: {
		name:       "not-the-cluster"
		expression: "!request.userInfo.username.startsWith('system:node:') && !(request.userInfo.username in ['system:apiserver', 'system:kube-controller-manager', 'system:kube-scheduler'])"
	}
	// platform is the CEL of whether a ServiceAccount of the platform asks, Argo CD's
	// too. Projects.reserved are the names that no project may take.
	let Account = "(request.userInfo.username.startsWith('system:serviceaccount:') ? request.userInfo.username.split(':')[2] : '')"
	platform: "\(Account).startsWith('kube-') || \(Account) in \(json.Marshal(list.SortStrings([for N, _ in Projects.reserved {N}])))"
}

// _ProductionRules are the rules of a production project (Production,
// components/production.cue; docs/production.md), in the namespaces that carry the
// mark, and the rules of who writes the mark. They are here, and not in
// components/production.cue, since every component loads that one.
//
//   - rules is for the project's people, whatever way they come, and for the
//     project's own ServiceAccounts, since a person can hold a token of one. It
//     refuses every write but the few of byHand, and what the proxy of a tool server
//     makes for the MCPServer that Git has. So a kind that the platform adds
//     later is closed from the start.
//   - rules lets the site's owners with kubectl, the cluster's own components and the platform's
//     controllers through. Argo CD writes what Git has, and the others make what the
//     project's objects ask for. The audit log has each request with its user.
//   - gitRules holds Argo CD to Deployments whose pods say their name, and the platform's
//     programs that write what a person tells them on a page of their own: they
//     may make, change and delete nothing there. They still write the finalizers
//     and the status of what Git has, and kagent the SandboxTemplates that it makes.
//   - markRules lets only Argo CD and KRO write the request, which come from Git, and
//     only capabilities-projects the mark and the state.
//   - programRules hold that program to the mark and the state of a project's
//     namespace.
_ProductionRules: {
	let P = Production
	let R = ProjectRoot
	let U = KRO.admission.users
	let RULES = "project-production"
	let GIT = "project-production-from-git"
	let MARK = "project-production-mark"
	let PROGRAM = "project-production-marker"

	let NoProject = "namespaceObject.metadata.?annotations[?'\(P.annotation)'].orValue('')"
	let Applications = "argoproj.io/applications"

	// byHand are the kinds that a project's people may write in production, as
	// group/resource, but for one that is marked for Git. None of them runs
	// anything. A Secret never comes from Git.
	let ByHand = [for K in [
		"/secrets", "/persistentvolumeclaims", "/events",
		"events.k8s.io/events", "coordination.k8s.io/leases",
		"policy/poddisruptionbudgets", "networking.k8s.io/networkpolicies", "networking.k8s.io/ingresses",
		"rbac.authorization.k8s.io/roles", "rbac.authorization.k8s.io/rolebindings",
		"external-secrets.io/externalsecrets", "external-secrets.io/secretstores", "external-secrets.io/pushsecrets",
		"cert-manager.io/certificates", "cert-manager.io/issuers", "cert-manager.io/certificaterequests",
		"postgresql.cnpg.io/backups",
		"\(HolosAPI.group)/staticsites",
	] if GitKinds[K] == _|_ {K}]

	let Proxy = [if ToolHive.projects.enabled {" || variables.proxyWork"}, ""][0]

	// How is what a refusal says at its end.
	let How = "' A change gets there when it is merged in Git' + (variables.source.size() == 3 ? ': the branch ' + variables.source[1] + ' of ' + variables.source[0] + ', under ' + variables.source[2] + '.' : ', in the repository of the platform.')"
	let Refusal = "'production: project ' + request.namespace + ' is production, so ' + variables.user + ' may not "
	let Source = {name: "source", expression: "\(NoProject).split(' ')"}

	// Pages are the programs of the platform that make what a person tells them on a
	// page of their own, as themselves, by user, with the API group.
	let Pages = [
		if list.Contains(Cluster.components, "kagent") {user: "system:serviceaccount:\(Kagent.namespace):kagent-controller", group: "api.kagent.dev"},
		if Coder.enabled {user: Coder.provisioner.username, group: "workspaces.holos.run"},
	]

	let Policies = {
		(RULES): {
			// Everything, as project-root-released.
			matchConstraints: {
				resourceRules: [{
					apiGroups: ["*"]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE", "CONNECT"]
					resources: ["*/*"]
					scope: "Namespaced"
				}]
				namespaceSelector: matchLabels: (P.label): "true"
			}
			matchConditions: [_ProjectWriters.people, _ProjectWriters.cluster, {
				name:       "not-the-platform"
				expression: "!(\(_ProjectWriters.platform))"
			}]
			variables: [
				{name: "user", expression: "request.userInfo.username"},
				Source,
				{name: "sub", expression: "request.?subResource.orValue('')"},
				{name: "kind", expression: "request.resource.group + '/' + request.resource.resource"},
				{name: "what", expression: "request.resource.resource + (variables.sub == '' ? '' : '/' + variables.sub) + (request.name == '' ? '' : ' ' + request.name)"},
				// own is a ServiceAccount of the project, such as the one that
				// CloudNativePG gives a server's pods. It writes the status, and the
				// finalizers, of the objects that it works on.
				{name: "own", expression: "variables.user.startsWith('system:serviceaccount:' + request.namespace + ':')"},
				{name: "ownWork", expression: "variables.own && request.operation == 'UPDATE' && (variables.sub == 'status' || (variables.sub == '' && has(object.spec) && object.spec == oldObject.?spec.orValue(null) && object.metadata.?labels == oldObject.metadata.?labels && object.metadata.?annotations == oldObject.metadata.?annotations))"},
				// server is the tool server whose proxy asks. ToolHive's proxy makes its
				// server's StatefulSet and Services itself, from the MCPServer that Git has,
				// and attaches to one that speaks over stdio. Only ToolHive runs a pod as that account
				// (ToolHive.projects.proxyGuard), so the token has to be a pod's.
				if ToolHive.projects.enabled {
					{name: "server", expression: "variables.own && variables.user.endsWith('\(ToolServerProxyAccount)') && request.userInfo.?extra[?'authentication.kubernetes.io/pod-name'].orValue([]).exists(p, p.startsWith(variables.user.substring(size('system:serviceaccount:' + request.namespace + ':'), size(variables.user) - \(len(ToolServerProxyAccount))) + '-')) ? variables.user.substring(size('system:serviceaccount:' + request.namespace + ':'), size(variables.user) - \(len(ToolServerProxyAccount))) : ''"}
				},
				if ToolHive.projects.enabled {
					{name: "proxyWork", expression: "variables.server != '' && ((variables.kind == 'apps/statefulsets' && variables.sub == '' && request.name == variables.server) || (variables.kind == '/services' && variables.sub == '' && request.name in ['mcp-' + variables.server, 'mcp-' + variables.server + '-headless']) || (variables.kind == '/pods' && variables.sub == 'attach' && request.name == variables.server + '-0'))"}
				},
				{name: "byHand", expression: "variables.sub == '' && variables.kind in \(json.Marshal(ByHand)) && !(request.operation == 'DELETE' && variables.kind == '/persistentvolumeclaims')"},
				{name: "application", expression: "variables.kind == '\(Applications)' && variables.sub == '' && request.operation == 'UPDATE'"},
				{name: "forward", expression: "request.operation == 'CONNECT' && variables.sub in ['portforward', 'proxy']"},
			]
			validations: [
				{
					expression:        "!(variables.kind == '/pods' && variables.sub in ['exec', 'attach', 'ephemeralcontainers'])\(Proxy)"
					messageExpression: "\(Refusal)open a shell in ' + variables.what + ' or add a container to it.' + \(How)"
					reason:            "Forbidden"
				},
				{
					expression:        "(variables.kind == '/pods' && variables.sub in ['exec', 'attach', 'ephemeralcontainers']) || variables.byHand || variables.application || variables.ownWork || variables.forward || request.resource.group == 'authorization.k8s.io'\(Proxy)"
					messageExpression: "\(Refusal)' + request.operation.lowerAscii() + ' ' + variables.what + ' there by hand.' + \(How)"
					reason:            "Forbidden"
				},
				// A person may ask Argo CD to look again, and to sync what the branch
				// has. Its spec is the platform team's from the mark on, and its
				// status is Argo CD's.
				{
					let Meta = {in: string, out: "object.metadata.?\(in) == oldObject.metadata.?\(in)"}
					let Refresh = "argocd.argoproj.io/refresh"
					expression: "!variables.application || (" + strings.Join([
						"object.spec == oldObject.spec",
						"object.?status == oldObject.?status",
						(Meta & {in: "labels"}).out,
						(Meta & {in: "finalizers"}).out,
						(Meta & {in: "ownerReferences"}).out,
						"object.metadata.?annotations.orValue({}).all(k, k == '\(Refresh)' || oldObject.metadata.?annotations[?k].orValue(null) == object.metadata.annotations[k])",
						"oldObject.metadata.?annotations.orValue({}).all(k, k == '\(Refresh)' || k in object.metadata.?annotations.orValue({}))",
						"(!has(object.operation) || object.?operation == oldObject.?operation || (object.operation.all(k, k in ['sync', 'initiatedBy', 'info']) && object.operation.?sync.orValue({}).all(k, k in ['prune', 'dryRun'])))",
					], " && ") + ")"
					messageExpression: "\(Refusal)change Application ' + request.name + '. They may set the annotation \(Refresh), and ask for a sync with no revision and no option but prune and dryRun.' + \(How)"
					reason:            "Forbidden"
				},
				// Its token would be for an identity that a pod of the project has.
				{
					expression:        "variables.kind != '/secrets' || variables.sub != '' || request.operation == 'DELETE' || object.?type.orValue('') != 'kubernetes.io/service-account-token'"
					messageExpression: "\(Refusal)make a token of a ServiceAccount.'"
					reason:            "Forbidden"
				},
			]
		}

		(GIT): {
			matchConstraints: {
				resourceRules: [{
					apiGroups: ["apps"]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE"]
					resources: ["deployments"]
				}, for G in Pages {
					apiGroups: [G.group]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					resources: ["*"]
				}]
				namespaceSelector: matchLabels: (P.label): "true"
			}
			matchConditions: [{
				name:       "writes-for-somebody"
				expression: "request.userInfo.username in \(json.Marshal([U.argoCD, for G in Pages {G.user}]))"
			}]
			variables: [{name: "user", expression: "request.userInfo.username"}, Source]
			validations: [
				{
					expression:        "request.resource.group != 'apps' || variables.user != '\(U.argoCD)' || object.spec.template.?metadata.?labels[?'\(P.podLabel)'].orValue('') != ''"
					messageExpression: "'production: project ' + request.namespace + ' is production, so the pods of Deployment ' + request.name + ' must have the label \(P.podLabel). Add it to spec.template in Git.'"
					reason:            "Forbidden"
				},
				{
					expression:        "request.resource.group == 'apps' || variables.user == '\(U.argoCD)' || request.resource.resource == 'sandboxtemplates' || (request.operation == 'UPDATE' && object.?spec == oldObject.?spec)"
					messageExpression: "\(Refusal)' + request.operation.lowerAscii() + ' ' + request.resource.resource + ' ' + request.name + ' there for a person.' + \(How)"
					reason:            "Forbidden"
				},
			]
		}

		(MARK): {
			matchConstraints: resourceRules: [{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE"]
				resources: ["namespaces", "namespaces/status", "namespaces/finalize"]
			}]
			let Same = {
				in:  string
				of:  "labels" | "annotations"
				out: "object.metadata.?\(of)[?'\(in)'].orValue('') == (request.operation == 'CREATE' ? '' : oldObject.metadata.?\(of)[?'\(in)'].orValue(''))"
			}
			validations: [
				{
					expression:        "\((Same & {in: P.annotation, of: "annotations"}).out) || request.userInfo.username == '\(U.argoCD)' || (request.userInfo.username == '\(U.kro)' && object.metadata.?labels[?'\(R.namespaceLabel)'].orValue('') == request.name)"
					messageExpression: "'Only Git makes Namespace ' + request.name + ' production, and only Git ends it: ' + request.userInfo.username + ' may not write \(P.annotation). Set production in the project\\'s claim, or productionProjects on the cluster.'"
					reason:            "Forbidden"
				},
				{
					expression:        "(\((Same & {in: P.label, of: "labels"}).out) && \((Same & {in: P.state, of: "annotations"}).out)) || request.userInfo.username == '\(Capabilities.projects.user)'"
					messageExpression: "'Only \(Capabilities.projects.name) writes \(P.label) and \(P.state) of Namespace ' + request.name + ', once it has looked at the project.'"
					reason:            "Forbidden"
				},
			]
		}

		(PROGRAM): {
			matchConstraints: resourceRules: [{
				apiGroups: [""]
				apiVersions: ["*"]
				operations: ["CREATE", "UPDATE", "DELETE"]
				resources: ["namespaces", "namespaces/status", "namespaces/finalize"]
			}]
			matchConditions: [{
				name:       "by-\(Capabilities.projects.name)"
				expression: "request.userInfo.username == '\(Capabilities.projects.user)'"
			}]
			let Rest = {
				of:  "labels" | "annotations"
				key: string
				let N = "object.metadata.?\(of).orValue({})"
				let O = "oldObject.metadata.?\(of).orValue({})"
				out: "\(N).all(k, k == '\(key)' || (k in \(O) && \(O)[k] == \(N)[k])) && \(O).all(k, k == '\(key)' || k in \(N))"
			}
			validations: [
				{
					expression:        "request.operation == 'UPDATE' && request.?subResource.orValue('') == '' && oldObject.metadata.?labels[?'\(R.projectLabel)'].orValue('') == request.name"
					messageExpression: "'\(Capabilities.projects.name) may not ' + request.operation.lowerAscii() + ' Namespace ' + request.name + ': it marks the namespace of a project, and nothing else.'"
					reason:            "Forbidden"
				},
				{
					expression: "request.operation != 'UPDATE' || (" + strings.Join([
						"object.spec == oldObject.spec",
						"object.metadata.?finalizers == oldObject.metadata.?finalizers",
						"object.metadata.?ownerReferences == oldObject.metadata.?ownerReferences",
						(Rest & {of: "labels", key: P.label}).out,
						(Rest & {of: "annotations", key: P.state}).out,
					], " && ") + ")"
					messageExpression: "'\(Capabilities.projects.name) may change only \(P.label) and \(P.state) of Namespace ' + request.name + '.'"
					reason:            "Forbidden"
				},
			]
		}
	}

	if P.enabled {
		let Forgotten = [for K, _ in GitKinds if P.kinds[K] == _|_ {K}]
		_kinds: "production looks at each kind that is marked for Git"
		if len(Forgotten) > 0 {
			_kinds: "marked for Git and not in Production.kinds (components/production.cue): \(strings.Join(Forgotten, ", "))"
		}

		// The check of a pull request refuses a kind that it does not know.
		let Fields = Capabilities.signer.fields
		let Unread = [for K, G in GitKinds if Fields["\(G.group)/\(G.kind)"] == _|_ {K}]
		_images: "the image signer knows where each kind that is marked for Git names an image"
		if len(Unread) > 0 {
			_images: "marked for Git and not in Capabilities.signer.fields, which says where a kind names an image (components/image-signer.cue): \(strings.Join(Unread, ", "))"
		}

		// In the wave before the definition, as the root's own.
		let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
		for NAME, SPEC in Policies {
			ValidatingAdmissionPolicy: (NAME): {
				metadata: annotations: WAVE
				spec: SPEC & {failurePolicy: "Fail"}
			}
			ValidatingAdmissionPolicyBinding: (NAME): {
				metadata: annotations: WAVE
				spec: {
					policyName: NAME
					validationActions: ["Deny"]
				}
			}
		}

		// What the program reads in a project, on top of its rights for the kits.
		let Read = {for K in P.kinds {(K.group): (K.resource): true}}
		ClusterRole: "\(Capabilities.projects.name)-production": rules: [
			{
				apiGroups: ["argoproj.io"]
				resources: ["applications"]
				verbs: ["list"]
			},
			for G, RS in Read {
				apiGroups: [G]
				resources: list.SortStrings([for N, _ in RS {N}])
				verbs: ["list"]
			},
		]
		ClusterRoleBinding: "\(Capabilities.projects.name)-production": {
			roleRef: {apiGroup: "rbac.authorization.k8s.io", kind: "ClusterRole", name: "\(Capabilities.projects.name)-production"}
			subjects: [{
				kind:      "ServiceAccount"
				name:      Capabilities.projects.name
				namespace: Capabilities.projects.namespace
			}]
		}
	}
}
