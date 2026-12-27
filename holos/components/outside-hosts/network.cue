package holos

import "list"

// OutsideHosts.network.policies are the policy of Cilium that closes the way out of
// the cluster (OutsideHosts.network, components/outside-hosts-network.cue). It is
// here, and not there, since every component evaluates what is there.
OutsideHosts: network: {
	name:        _
	label:       _
	enabled:     _
	ownPolicies: _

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
		let Ordinary = [for L in ownPolicies {{key: L, operator: "DoesNotExist"}}]
		policies: CiliumClusterwideNetworkPolicy: "\(name)-hold": specs: [
			{
				description: "Closes the way out of the cluster for the pods of the projects"
				endpointSelector: matchExpressions: list.Concat([[Project], Ordinary])
				egress: [
					{
						toEndpoints: [{matchLabels: {(NAMESPACE): "kube-system", "k8s-app": "kube-dns"}}]
						toPorts: [{
							ports: [{port: "53", protocol: "ANY"}]
							rules: dns: [for P in Inside {matchPattern: P}]
						}]
					},
					{toEntities: ["cluster"]},
				]
			},
			// An empty rule opens nothing, and turns on the default of refusing.
			for L in ownPolicies {
				description: "Leaves the pods with the label \(L) to the NetworkPolicies of their namespace"
				endpointSelector: matchExpressions: [Project, {key: L, operator: "Exists"}]
				egress: [{}]
			},
		]
	}
}
