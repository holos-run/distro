package holos

import (
	"encoding/json"
	"list"
	"net"
	"strings"
)

// What holds capabilities-access (Capabilities.access,
// components/project-access.cue), the program that turns the cluster's lists of
// callers and addresses into policies, and what holds the lists themselves. They
// are in this directory since the program writes at this Gateway, and since every
// component evaluates what is in components/*.cue.
_ProjectAccess: {
	let A = Capabilities.access
	let Lists = Cluster.projectAccess
	let NAME = A.name

	// #Mistakes are what is wrong in lists, which are of where: an entry of an allow
	// list that a deny covers, so that it would do nothing without a word, a block
	// with bits after its length, and a project that calls itself. denied are the
	// lists whose denies hold there.
	#Mistakes: {
		where:   string
		project: string | *""
		lists: {...}
		denied: [...]
		out: {
			for C in lists.callers.allow for D in denied for N in D.callers.deny
			if C.project == N.project
			if [if N.serviceAccount != _|_ {N.serviceAccount == C.serviceAccount}, true][0]
			if [if N.service != _|_ {N.service == C.service}, true][0] {
				"\(where): the caller \(C.project)/\(C.serviceAccount) of \(C.service) is allowed and denied": true
			}
			for C in list.Concat([lists.callers.allow, lists.callers.deny]) if C.project == project {
				"\(where): a project always calls itself": true
			}
			for B in list.Concat([lists.addresses.allow, lists.addresses.deny])
			let N = net.ParseCIDR(B)
			if strings.SplitN(B, "/", 2)[0] != N.prefix_addr {
				"\(where): \(B) is not the start of a block: write \(N.prefix_addr)/\(N.prefix_len)": true
			}
			for B in list.Concat([lists.addresses.allow, lists.addresses.deny]) if strings.Contains(B, ":") && strings.Contains(B, ".") {
				"\(where): write \(B) as a block of IPv4 addresses": true
			}

			// A namespace of the platform is no project. To deny Istio's Gateway or the
			// operator of the databases would cut off what they do for the project.
			for C in list.Concat([lists.callers.allow, lists.callers.deny]) if Projects.reserved[C.project] != _|_ {
				"\(where): \(C.project) is the platform's, and no project": true
			}
			for B in lists.addresses.allow for D in denied for N in D.addresses.deny
			let P = strings.SplitN(B, "/", 2)[0]
			// InCIDR takes two addresses of one kind.
			if strings.Contains(P, ":") == strings.Contains(N, ":")
			if net.ParseCIDR(N).prefix_len <= net.ParseCIDR(B).prefix_len && net.InCIDR(P, N) {
				"\(where): \(B) is allowed and denied": true
			}
		}
	}

	let Used = [
		for L in [Lists, for P in Lists.projects {P}]
		for M in [L.callers.allow, L.callers.deny, L.addresses.allow, L.addresses.deny]
		for E in M {E},
	]
	mistakes: [for M, _ in {
		(#Mistakes & {where: "every project", lists: Lists, denied: [Lists]}).out
		for P, L in Lists.projects {(#Mistakes & {where: P, project: P, lists: L, denied: [Lists, L]}).out}
		if len(Used) > 0 && !A.enabled {"nothing turns the lists into policies: pin the image capabilities.access": true}
	} {M}]

	resources: {...}
	if len(mistakes) > 0 {
		resources: "projectAccess of the cluster \(Cluster.name) (clusters.cue): " + strings.Join(mistakes, "; ")
	}

	// The guard. The program is the one user, beside the platform's own, that
	// writes a rule at the Gateway of every project and in every project's
	// namespace. A mistake in it, or a person who has its token, could cut off the
	// cluster or open a project. So it writes its own policies alone, and those
	// have the few shapes that the lists ask for. RBAC cannot say that.
	resources: {
		if A.enabled {
			let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
			let GATEWAY = "request.namespace == '\(IngressGateway.namespace)'"
			let MANAGED = "app.kubernetes.io/managed-by"

			// Reserved are the names that no project has: the platform's namespaces and the
			// parts of the zones that are its own, such as kagent's agents.
			let Reserved = {
				name: string
				out:  "(\(name) in variables.reserved || \(name).matches('^(kube|project|\(Brand.slug))-'))"
			}
			let NS = (Reserved & {name: "(k == 'namespaces' ? v : v.split('/')[2])"}).out

			// A source names callers one by one: no * and no field beside.
			let From = {
				ours: string
				out:  "r.?from.orValue([]).size() > 0 && r.from.all(f, f.all(k, k == 'source') && f.source.size() > 0 && f.source.all(k, k in ['principals', 'namespaces'] && f.source[k].size() > 0 && f.source[k].all(v, !v.contains('*') && (k == 'namespaces' || v.startsWith('\(Istio.trustDomain)/ns/')) && \(ours)\(NS))))"
			}

			// A rule for whom the platform itself lets in at the pods, such as the ingress
			// Gateway at a sign-in proxy, which the waypoint takes over (Capabilities.access).
			let WAYPOINT = "platform-waypoint"
			let CARRIED = "variables.name.startsWith('\(WAYPOINT)-callers-')"
			let OWN = "f.source == {'namespaces': [request.namespace]}"

			// What an owner of the project let in, in the console, is on the project's
			// Namespace, which the program cannot write. So the policy of an app that an owner
			// let in is there only with the owner's word, and says the same: the app, the
			// Service, the methods and the paths.
			let APPROVED = "variables.name.startsWith('platform-approved-')"
			let WORD = "'App/' + p.split('/')[2] + '/' + p.split('/')[4] + '/' + variables.spec.targetRefs[0].name"
			let WHAT = "' ' + (r.?to.hasValue() && has(r.to[0].operation.methods) ? r.to[0].operation.methods.join('+') : '*') + (r.?to.hasValue() && has(r.to[0].operation.paths) ? ' ' + r.to[0].operation.paths.join(' ') : '')"
			ValidatingAdmissionPolicy: (NAME): {
				metadata: annotations: WAVE
				spec: {
					failurePolicy: "Fail"
					matchConstraints: resourceRules: [{
						apiGroups: ["security.istio.io"]
						apiVersions: ["*"]
						operations: ["CREATE", "UPDATE", "DELETE"]
						"resources": ["authorizationpolicies"]
					}]
					matchConditions: [{
						"name":     "by-\(NAME)"
						expression: "request.userInfo.username == '\(A.user)'"
					}]
					variables: [
						{name: "deletes", expression: "request.operation == 'DELETE'"},
						{name: "it", expression: "dyn(variables.deletes ? oldObject : object)"},
						{name: "name", expression: "string(variables.it.metadata.name)"},
						{name: "spec", expression: "variables.it.?spec.orValue({})"},
						{name: "rules", expression: "variables.spec.?rules.orValue([])"},
						// The project of a policy at the Gateway, and its parts of the zones.
						{name: "project", expression: "variables.name.startsWith('project-addresses-') ? variables.name.substring(18) : ''"},
						{name: "reserved", expression: json.Marshal(list.SortStrings([for K, _ in Projects.reserved {K}]))},
						{name: "names", expression: "\(json.Marshal(A.zones)).map(z, '*.' + variables.project + '.' + z)"},
					]
					validations: [{
						expression: "\(GATEWAY) ? variables.project.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?$') && (variables.deletes || !\((Reserved & {name: "variables.project"}).out)) : namespaceObject.metadata.?labels[?'holos.run/project'].orValue('') == request.namespace && variables.name.matches('^platform-((denied|allowed)-(pods|waypoint)(-.+)?|approved-.+|waypoint(-callers-.+)?)$')"
						message:    "\(NAME) writes the policies project-addresses-<project> at the ingress Gateway, and platform-denied-*, platform-allowed-*, platform-approved-* and \(WAYPOINT)* in the project of that name, and no other."
						reason:     "Forbidden"
					}, {
						expression: "[object, oldObject].all(o, o == null || dyn(o).metadata.?labels[?'\(MANAGED)'].orValue('') == (variables.name.startsWith('\(WAYPOINT)') ? '\(A.waypoint.managedBy)' : '\(NAME)')) && (variables.deletes || !('istio.io/dry-run' in variables.it.metadata.?annotations.orValue({})))"
						message:    "\(NAME) writes only policies that have the label \(MANAGED): \(NAME), or \(A.waypoint.managedBy) for \(WAYPOINT)*, and none that only logs."
						reason:     "Forbidden"
					}, {
						expression: "variables.deletes || !(\(GATEWAY)) || variables.spec.all(k, k in ['targetRefs', 'action', 'rules']) && has(variables.spec.targetRefs) && variables.spec.action == 'DENY' && variables.spec.targetRefs.size() == 1 && variables.spec.targetRefs.all(t, t.kind == 'Gateway' && t.group == 'gateway.networking.k8s.io' && t.name == '\(IngressGateway.name)') && variables.rules.size() > 0 && variables.rules.all(r, r.all(k, k in ['from', 'when']) && has(r.from) && has(r.when) && r.from.size() == 1 && r.from.all(f, f.all(k, k == 'source') && f.source.size() == 1 && f.source.all(k, k in ['remoteIpBlocks', 'notRemoteIpBlocks'] && f.source[k].size() > 0)) && r.when.size() == 1 && r.when.all(w, w.all(k, k in ['key', 'values']) && w.key == 'connection.sni' && w.values.size() > 0 && w.values.all(v, v in variables.names)))"
						message:    "\(NAME) writes only denies at the ingress Gateway, each by the address of the client and for the names of the one project that the policy is named after."
						reason:     "Forbidden"
					}, {
						expression: "variables.deletes || \(GATEWAY) || variables.spec.all(k, k in ['targetRefs', 'selector', 'action', 'rules']) && variables.rules.size() > 0 && variables.rules.all(r, r.all(k, k in ['from', 'to']) && (\(CARRIED) ? \((From & {ours: ""}).out) : \((From & {ours: "!"}).out)) && r.?to.orValue([]).all(t, t.all(k, k == 'operation') && t.operation.all(k, k == 'ports' || \(APPROVED) && k in ['methods', 'paths'])))"
						message:    "\(NAME) names each caller, and never everybody. A caller of the platform is in \(WAYPOINT)-callers-* alone."
						reason:     "Forbidden"
					}, {
						// A deny of the project itself would cut it off, and an allow that
						// leaves it out would too. An allow for no one service would open
						// the whole project.
						expression: "variables.deletes || \(GATEWAY) || variables.name.startsWith('\(WAYPOINT)') || \(APPROVED) || (variables.name.startsWith('platform-denied-') ? variables.spec.action == 'DENY' && variables.rules.all(r, r.from.all(f, !f.source.?namespaces.orValue([]).exists(n, n == request.namespace) && !f.source.?principals.orValue([]).exists(p, p.startsWith('\(Istio.trustDomain)/ns/' + request.namespace + '/')))) : variables.spec.action == 'ALLOW' && variables.rules.exists(r, !has(r.to) && r.from.exists(f, f.source == {'namespaces': [request.namespace]})) && (variables.name.startsWith('platform-allowed-pods-') ? !has(variables.spec.targetRefs) && has(variables.spec.selector) && variables.spec.selector.matchLabels.size() > 0 : !has(variables.spec.selector) && has(variables.spec.targetRefs) && variables.spec.targetRefs.size() > 0 && variables.spec.targetRefs.all(t, t.kind == 'Service')))"
						message:    "\(NAME) never denies a project its own calls, and allows a caller at one service alone."
						reason:     "Forbidden"
					}, {
						expression: "variables.deletes || \(GATEWAY) || !\(APPROVED) || variables.spec.action == 'ALLOW' && !has(variables.spec.selector) && has(variables.spec.targetRefs) && variables.spec.targetRefs.size() == 1 && variables.spec.targetRefs.all(t, t.kind == 'Service') && variables.rules.size() == 1 && variables.rules.all(r, r.from.size() == 1 && r.from.all(f, f.source.all(k, k == 'principals') && f.source.principals.size() == 1 && f.source.principals.all(p, p.split('/').size() == 5 && p.split('/')[2] != request.namespace && p.split('/')[4] != 'default' && r.?to.orValue([{}]).size() == 1 && r.?to.orValue([]).all(t, !has(t.operation.ports)) && namespaceObject.metadata.?annotations[?'\(A.approvedAnnotation)'].orValue('').split(',').exists(a, a.split(' ').size() > 2 && a == \(WORD) + ' ' + a.split(' ')[1] + \(WHAT)))))"
						message:    "platform-approved-* lets one app of another project in at one Service, with the methods and the paths that an owner of this project approved in \(A.approvedAnnotation)."
						reason:     "Forbidden"
					}, {
						expression: "variables.deletes || !variables.name.startsWith('\(WAYPOINT)') || variables.spec.action == 'ALLOW' && has(variables.spec.targetRefs) && variables.spec.targetRefs.size() == 1 && variables.spec.targetRefs.all(t, \(CARRIED) ? t.kind == 'Service' && variables.name == '\(WAYPOINT)-callers-' + t.name : t.kind == 'Gateway' && t.name == '\(A.waypoint.name)' && variables.rules.all(r, !has(r.to) && r.from.all(f, \(OWN))))"
						message:    "\(WAYPOINT) lets the project itself in at its waypoint, and \(WAYPOINT)-callers-<service> lets a caller of the platform in at that Service."
						reason:     "Forbidden"
					}]
				}
			}
			ValidatingAdmissionPolicyBinding: (NAME): {
				metadata: annotations: WAVE
				spec: {
					policyName: NAME
					validationActions: ["Deny"]
				}
			}
		}
	}
}
