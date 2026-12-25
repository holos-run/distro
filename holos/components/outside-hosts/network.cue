package holos

import "list"

// OutsideHosts.network.policies are the policies of Cilium that close the way out
// of the cluster, and the admission rule for the program that opens hosts again
// (OutsideHosts.network and Capabilities.hosts, components/outside-hosts-network.cue).
// They are here, and not there, since every component evaluates what is there.
OutsideHosts: network: {
	name:        _
	label:       _
	enabled:     _
	watched:     _
	ownPolicies: _
	gateway:     _
	relay:       _

	// inside are the names that the cluster's own DNS answers with its own
	// addresses, as patterns of Cilium: the Services, and what the ingress Gateway
	// serves.
	let Inside = list.Concat([
		["**.\(Cluster.network.dnsDomain)", "**.\(Cluster.ingressDomain)"],
		[if PublicNames.enabled for _, H in PublicNames.hosts {H}],
	])

	policies: {}
	if enabled {
		let NAMESPACE = "k8s:io.kubernetes.pod.namespace"
		let Project = {key: "k8s:io.cilium.k8s.namespace.labels.\(label)", operator: "Exists"}
		let Held = [Project, if len(watched) > 0 {{key: NAMESPACE, operator: "NotIn", values: watched}}]
		let Ordinary = [for L in ownPolicies {{key: L, operator: "DoesNotExist"}}]
		let Lookups = {
			patterns: [...string]
			out: {
				toEndpoints: [{matchLabels: {(NAMESPACE): "kube-system", "k8s-app": "kube-dns"}}]
				toPorts: [{
					ports: [{port: "53", protocol: "ANY"}]
					rules: dns: [for P in patterns {matchPattern: P}]
				}]
			}
		}
		let Closed = [(Lookups & {patterns: Inside}).out, {toEntities: ["cluster"]}]
		let Watched = {
			enableDefaultDeny: {egress: false, ingress: false}
			egress: [(Lookups & {patterns: ["*"]}).out]
		}
		policies: CiliumClusterwideNetworkPolicy: {
			"\(name)-hold": specs: [
				{
					description: "Closes the way out of the cluster for the pods of the projects"
					endpointSelector: matchExpressions: list.Concat([Held, Ordinary])
					egress: Closed
				},
				// An empty rule opens nothing, and turns on the default of refusing.
				for L in ownPolicies {
					description: "Leaves the pods with the label \(L) to the NetworkPolicies of their namespace"
					endpointSelector: matchExpressions: list.Concat([Held, [{key: L, operator: "Exists"}]])
					egress: [{}]
				},
			]
			if len(watched) > 0 {
				"\(name)-watch": spec: {
					description: "Shows the names that the pods of the watched projects look up, and closes nothing"
					endpointSelector: matchExpressions: list.Concat([[Project, {key: NAMESPACE, operator: "In", values: watched}], Ordinary])
					Watched
				}
			}
			if gateway.enabled {
				"\(name)-gateway": spec: {
					endpointSelector: matchLabels: {(NAMESPACE): gateway.namespace, gateway.labels}
					if gateway.watched {
						description: "Shows the names that the egress gateway of Substrate looks up, and closes nothing"
						Watched
					}
					if !gateway.watched {
						description: "Closes the way out of the cluster for the egress gateway of Substrate"
						egress:      Closed
					}
				}
			}
		}
		// The nodes, whose probes come first, are always let in.
		policies: CiliumNetworkPolicy: "\(relay.name)": {
			metadata: namespace: relay.namespace
			spec: {
				description: "Lets \(Capabilities.hosts.name) alone read the flow log of the cluster"
				endpointSelector: matchLabels: "k8s-app": relay.name
				ingress: [{
					fromEndpoints: [{matchLabels: {(NAMESPACE): Capabilities.hosts.namespace, Capabilities.hosts.labels}}]
					toPorts: [{ports: [{port: "\(relay.port)", protocol: "TCP"}]}]
				}]
			}
		}

		// The program writes in projects and beside the egress gateway alone, and its
		// policies only open. RBAC cannot say that.
		let NAME = Capabilities.hosts.name
		let USER = Capabilities.hosts.user
		let OBJECT = name
		let WAVE = {"argocd.argoproj.io/sync-wave": "-1"}
		policies: ValidatingAdmissionPolicy: (NAME): {
			metadata: annotations: WAVE
			spec: {
				failurePolicy: "Fail"
				matchConstraints: resourceRules: [{
					apiGroups: ["cilium.io"]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					"resources": ["ciliumnetworkpolicies"]
				}, {
					apiGroups: [""]
					apiVersions: ["*"]
					operations: ["CREATE", "UPDATE", "DELETE"]
					"resources": ["configmaps"]
				}]
				matchConditions: [{
					"name":     "by-\(NAME)"
					expression: "request.userInfo.username == '\(USER)'"
				}]
				let Places = [
					"has(namespaceObject.metadata.labels) && '\(label)' in namespaceObject.metadata.labels",
					if gateway.enabled {"request.namespace == '\(gateway.namespace)'"},
				]
				validations: [{
					expression: "(request.operation == 'DELETE' ? oldObject : object).metadata.name == '\(OBJECT)' && (\([if len(Places) == 2 {"\(Places[0]) || \(Places[1])"}, Places[0]][0]))"
					message:    "\(NAME) writes the objects named \(OBJECT) alone, in the namespaces of the projects and of the egress gateway."
					reason:     "Forbidden"
				}, {
					// A rule that denies, or a policy that turns on the default
					// of refusing, could cut a project off.
					expression: "request.operation == 'DELETE' || request.resource.resource != 'ciliumnetworkpolicies' || !has(dyn(object).spec) && dyn(object).specs.all(s, s.?enableDefaultDeny.?egress.orValue(true) == false && s.?enableDefaultDeny.?ingress.orValue(true) == false && !has(s.ingress) && !has(s.ingressDeny) && !has(s.egressDeny))"
					message:    "\(NAME) opens ways out alone. It writes no policy that closes one, and none that lets a caller in."
					reason:     "Forbidden"
				}]
			}
		}
		policies: ValidatingAdmissionPolicyBinding: (NAME): {
			metadata: annotations: WAVE
			spec: {
				policyName: NAME
				validationActions: ["Deny"]
			}
		}
	}
}
