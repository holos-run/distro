package holos

// OutsideHosts.network holds the pods of the projects inside the cluster, where the
// cluster says so (outsideHosts.holdPods, clusters.cue; docs/outside-hosts.md, The
// pods themselves). Its policy is in components/outside-hosts/network.cue.
//
//   - Closed is a way out of the cluster, to an address or a name. Everything in the
//     cluster stays open here: its DNS, the model gateway, Temporal, the stores and
//     the collector. The mesh holds one project's pods from another's
//     (ProjectCallers).
//   - The policy comes from Git, so a new project is closed from its first moment.
//     Nothing opens a host for a pod. An actor calls the hosts that its Workload
//     names, through Substrate's egress gateway, which holds each actor to its own.
//   - ownPolicies are labels of pods for which only the NetworkPolicies of their
//     namespace open a way, in the cluster too: Substrate's workers, the workspaces
//     of Coder, and a project's own pods that ask for it. What one policy opens, no
//     other can close, so opening the cluster to those pods would undo what their
//     NetworkPolicy says. A pod that wears a label without such a policy reaches
//     nothing, so the label is no way round the hold.
OutsideHosts: network: {
	enabled: Cluster.outsideHosts.holdPods
	name:    OutsideHosts.name
	label:   "holos.run/project"

	ownPolicies: [
		"ate.dev/worker-pool",
		"holos.run/network-policies-only",
		"workspaces.holos.run/workspace",
	]
}
