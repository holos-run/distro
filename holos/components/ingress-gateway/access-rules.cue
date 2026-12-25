package holos

import (
	"encoding/json"
	"list"
	"strings"
)

// _OwnerRules are what an owner of a project may write in Istio's
// AuthorizationPolicy, the kind of the capability access-rules
// (components/access-rules.cue), and what keeps the platform's own policies in a
// project out of their hands. They are beside what holds capabilities-access
// (project-access.cue), which makes the waypoint that holds an owner's policy, since
// every component evaluates what is in components/*.cue. The instructions of the
// capability, holos/access-rules/SKILL.md, name the same fields: change them together.
//
//   - An owner's policy is at the waypoint, by targetRefs. At the pods, which selector
//     names, ztunnel reads no path, and an ALLOW there would open them around the
//     waypoint and around the sign-in proxy.
//   - An ALLOW opens the project, so it names each caller in full: the project and the
//     ServiceAccount. Pods that name no ServiceAccount share default, so that name
//     says nothing. A DENY closes, and may name whom it likes.
//   - The ingress Gateway carries everybody, so an ALLOW names it together with the
//     blocks of addresses that it is for. Any other caller can write the header that
//     remoteIpBlocks reads, so the blocks go with the Gateway alone.
//   - Everything else in a rule makes it narrower: the lists that say not, namespaces
//     beside principals, to and when.
//
// An app that an owner lets in is out of the platform's sight: the owner could run a
// pod that passes the calls on. So what is refused of a service behind sign-in is a
// guard against a mistake.
_OwnerRules: {
	let R = AccessRules
	let A = Capabilities.access
	let U = KRO.admission.users
	let GATEWAY = "gateway.networking.k8s.io"
	let Offer = Cluster.providers.holosAPI.capabilities[R.capability]
	let MANAGED = "app.kubernetes.io/managed-by"

	// Makers are the programs that write the platform's own policies in a project:
	// KRO, capabilities-access, and capabilities-projects for the tool servers
	// (components/toolhive.cue).
	let Makers = [KRO.username, A.user, if ToolHive.projects.enabled {Capabilities.projects.user}]

	// Own is the CEL of whether the platform writes one of its own: Argo CD for the
	// platform's Application of the claim, whose name it puts in the object itself, or a
	// holder of the cluster's break-glass credential. KRO and the program are makers.
	let Track = "metadata.?annotations[?'argocd.argoproj.io/tracking-id'].orValue('')"
	let Own = {
		in:  string
		out: "(request.userInfo.username == '\(U.argoCD)' && \(in).\(Track).startsWith('project-' + request.namespace + ':')) || 'system:masters' in request.userInfo.?groups.orValue([])"
	}

	// signIn are the Services of each claim with a route that only the sign-in proxy
	// and the ingress Gateway lead to, by claim.
	let SignIn = json.Marshal({
		for NAME, P in clusterProjects[Cluster.name] if P.route != _|_ {
			(NAME): [ClaimRoute.proxy.name, P.route.service]
		}
	})

	// Widest is the CEL of the least length of a prefix in the project.
	let Lists = Cluster.projectAccess
	let Widest = {
		of: "ipv4" | "ipv6"
		let Own = {for N, L in Lists.projects if L.widest[of] != _|_ {(N): L.widest[of]}}
		out: [if len(Own) == 0 {"\(Lists.widest[of])"}, "\(json.Marshal(Own))[?request.namespace].orValue(\(Lists.widest[of]))"][0]
	}

	let SPEC = "dyn(object).?spec"
	let RULES = "\(SPEC).?rules.orValue([])"
	let DENIES = "\(SPEC).?action.orValue('ALLOW') == 'DENY'"
	// Sources asks each source of each rule of an ALLOW, as s.
	let Sources = {
		is:  string
		out: "\(DENIES) || \(RULES).all(r, r.?from.orValue([]).all(f, \(is)))"
	}
	let PRINCIPALS = "f.?source.?principals.orValue([])"
	let BLOCKS = "f.?source.?remoteIpBlocks.orValue([])"
	let INGRESS = IngressGateway.principal
	let TRUST = Istio.trustDomain
	let Reserved = json.Marshal(list.SortStrings([for K, _ in Projects.reserved {K}]))

	rules: #KindRules & {
		version: "v1"
		required: ["spec.targetRefs[].kind", "spec.targetRefs[].name"]
		allowed: [
			"spec.targetRefs[].group",
			for F in ["principals", "notPrincipals", "namespaces", "notNamespaces", "remoteIpBlocks", "notRemoteIpBlocks"] {"spec.rules[].from[].source.\(F)"},
			for F in ["hosts", "notHosts", "ports", "notPorts", "methods", "notMethods", "paths", "notPaths"] {"spec.rules[].to[].operation.\(F)"},
			for F in ["key", "values", "notValues"] {"spec.rules[].when[].\(F)"},
		]
		values: "spec.action": ["ALLOW", "DENY"]
		// One of them has the policy log and hold nothing, and another gives it to a
		// control plane that is not there.
		annotations: "istio.io": []
		labels: "istio.io": []
		checks: [
			{
				expression: "\(SPEC).?targetRefs.orValue([]).size() > 0"
				message:    "spec.targetRefs is required, and spec.selector is not for a project: name a Service of the project, or its waypoint"
			},
			{
				expression: "\(SPEC).?targetRefs.orValue([]).all(t, t.?kind.orValue('') == 'Service' ? t.?group.orValue('') in ['', 'core'] : t.?kind.orValue('') == 'Gateway' && t.?group.orValue('') == '\(GATEWAY)' && t.?name.orValue('') == '\(A.waypoint.name)')"
				message:    "spec.targetRefs[] may only be {kind: Service, group: \"\", name: <a Service of the project>}, or {kind: Gateway, group: \(GATEWAY), name: \(A.waypoint.name)} for each Service that speaks HTTP"
			},
			{
				expression: "\(DENIES) || (\(RULES).size() > 0 && \(RULES).all(r, r.?from.orValue([]).size() > 0 && r.from.all(f, \(PRINCIPALS).size() > 0)))"
				message:    "an ALLOW names its callers: each entry of spec.rules has a from, and each source in it has principals"
			},
			{
				expression: (Sources & {is: "\(PRINCIPALS).all(p, p == '\(INGRESS)' || (p.matches('^\(strings.Replace(TRUST, ".", "[.]", -1))/ns/[a-z0-9]([-a-z0-9]*[a-z0-9])?/sa/[a-z0-9]([-.a-z0-9]*[a-z0-9])?$') && p.split('/')[4] != 'default'))"}).out
				message:    "a principal of an ALLOW is \(TRUST)/ns/<project>/sa/<ServiceAccount>, in full and with no *. The ServiceAccount is the app's own, and not default, which every pod without one shares"
			},
			{
				expression: (Sources & {is: "\(PRINCIPALS).all(p, p == '\(INGRESS)' || p.split('/').size() != 5 || !(p.split('/')[2] in \(Reserved) || p.split('/')[2].matches('^(kube|project|\(Brand.slug))-')))"}).out
				message:    "a principal of an ALLOW is an app of a project, and not of the platform, whose services carry the calls of everybody. The platform lets its own services in"
			},
			{
				expression: (Sources & {is: "('\(INGRESS)' in \(PRINCIPALS)) ? \(PRINCIPALS).size() == 1 && \(BLOCKS).size() > 0 : \(BLOCKS).size() == 0"}).out
				message:    "an ALLOW by address has a source with the one principal \(INGRESS) and with remoteIpBlocks. The address of any other caller is not proven, so another source has no remoteIpBlocks"
			},
			{
				let V4 = (Widest & {of: "ipv4"}).out
				let V6 = (Widest & {of: "ipv6"}).out
				expression: (Sources & {is: "\(BLOCKS).all(b, isIP(b) || (isCIDR(b) && cidr(b) == cidr(b).masked() && cidr(b).prefixLength() >= (cidr(b).ip().family() == 4 ? \(V4) : \(V6))))"}).out
				let Except = [for N, L in Lists.projects if L.widest != _|_ {N}]
				message: "a block in remoteIpBlocks of an ALLOW is an address, or the start of a block of /\(Lists.widest.ipv4) or smaller for IPv4 and /\(Lists.widest.ipv6) or smaller for IPv6" + [if len(Except) > 0 {", with other limits for \(strings.Join(Except, ", "))"}, ""][0]
			},
			if SignIn != "{}" {
				let Behind = "\(SignIn)[?request.namespace].orValue([])"
				expression: "\(DENIES) || \(Behind).size() == 0 || !\(SPEC).?targetRefs.orValue([]).exists(t, t.?kind.orValue('') == 'Gateway' || t.?name.orValue('') in \(Behind)) || \(RULES).all(r, r.?from.orValue([]).all(f, \(PRINCIPALS).all(p, p == '\(INGRESS)' || p.startsWith('\(TRUST)/ns/' + request.namespace + '/'))))"
				message:    "an ALLOW opens no service behind the platform's sign-in to another project. Give the other project a Service of its own for the calls of apps, and name that one in spec.targetRefs"
			},
			{
				expression: "\(RULES).all(r, r.?when.orValue([]).all(w, w.?key.orValue('').matches('^request[.]headers[[][-A-Za-z0-9_]+[]]$')))"
				message:    "spec.rules[].when[].key may only be request.headers[<name>]: write a caller in from, and a path, a method or a port in to"
			},
		]
		exempt: Makers
		own: (Own & {in: "object"}).out
	}

	resources: {...}
	if R.enabled && !A.enabled {
		resources: "the capability \(R.capability) of the cluster \(Cluster.name) (clusters.cue) needs capabilities-access, which makes the waypoint that holds the rules of an owner: pin the image capabilities.access"
	}
	if R.enabled {
		resources: (#CapabilityAdmission & {
			capability: R.capability
			contact:    Offer.contact
			resources: [{group: R.group, resource: R.resource}]
			"rules": "\(R.resource).\(R.group)": rules
			editors: false
			makers: Makers
			own: (Own & {in: "object"}).out
		}).out

		// The guard. The platform's own policies close the project and stand before the
		// sign-in, and an owner has the right to write the kind. So nobody but who writes
		// them may make, change or delete one, or give another policy the marks of
		// one.
		let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
		let Whole = json.Marshal([for N in R.names if !strings.HasSuffix(N, "*") {N}])
		let Starts = json.Marshal([for N in R.names if strings.HasSuffix(N, "*") {strings.TrimSuffix(N, "*")}])
		let Marked = {
			in: string
			out: "(" + strings.Join([
				"\(in).metadata.?labels[?'\(MANAGED)'].orValue('') in \(json.Marshal([A.name, A.waypoint.managedBy, "kro"]))",
				"\(in).metadata.?labels[?'\(KRO.ownedLabel)'].hasValue()",
				"\(in).\(Track).startsWith('project-' + request.namespace + ':')",
			], " || ") + ")"
		}
		resources: {
			ValidatingAdmissionPolicy: (R.guard): {
				metadata: annotations: WAVE
				spec: {
					failurePolicy: "Fail"
					matchConstraints: {
						resourceRules: [{
							apiGroups: [R.group]
							apiVersions: ["*"]
							operations: ["CREATE", "UPDATE", "DELETE"]
							"resources": [R.resource]
						}]
						namespaceSelector: matchExpressions: [{key: ProjectRoot.projectLabel, operator: "Exists"}]
					}
					matchConditions: [{
						// A request to delete a collection asks once with no object, and then for
						// each object.
						name:       "an-object"
						expression: "object != null || oldObject != null"
					}, {
						name:       "not-the-platforms-own"
						expression: "!(request.userInfo.username in \(json.Marshal(Makers))) && !(object == null ? (\((Own & {in: "oldObject"}).out)) : (\((Own & {in: "object"}).out)))"
					}, {
						name:       "not-the-platform-team"
						expression: "!request.userInfo.?groups.orValue([]).exists(g, g in \(json.Marshal(DelegatedWrites.deleters)))"
					}, {
						name:       "not-the-cleanup"
						expression: "request.operation != 'DELETE' || !(request.userInfo.username in \(json.Marshal([U.garbageCollector, U.namespaceController])))"
					}]
					variables: [
						{name: "name", expression: "(object == null ? oldObject : object).metadata.?name.orValue('')"},
						{name: "named", expression: "variables.name in \(Whole) || \(Starts).exists(s, variables.name.startsWith(s))"},
						{name: "was", expression: "oldObject != null && \((Marked & {in: "oldObject"}).out)"},
						{name: "becomes", expression: "object != null && \((Marked & {in: "object"}).out)"},
					]
					validations: [{
						expression:        "!variables.named && !variables.was"
						message:           "The AuthorizationPolicy is the platform's."
						messageExpression: "'AuthorizationPolicy ' + variables.name + ' in project ' + request.namespace + ' is the platform\\'s, or has a name that the platform keeps, so ' + request.userInfo.username + ' may not ' + request.operation.lowerAscii() + ' it. Write a policy of your own, under a name that does not begin with platform-.'"
						reason:            "Forbidden"
					}, {
						expression:        "variables.was || !variables.becomes"
						message:           "The AuthorizationPolicy has a mark of the platform's."
						messageExpression: "'AuthorizationPolicy ' + variables.name + ' in project ' + request.namespace + ' may not have the label \(KRO.ownedLabel), the label \(MANAGED) with the name of a program of the platform, or the tracking ID of the platform\\'s Application: they mark the platform\\'s own. Take them out.'"
						reason:            "Forbidden"
					}]
				}
			}
			ValidatingAdmissionPolicyBinding: (R.guard): {
				metadata: annotations: WAVE
				spec: {
					policyName: R.guard
					validationActions: ["Deny"]
				}
			}
		}
	}
}
