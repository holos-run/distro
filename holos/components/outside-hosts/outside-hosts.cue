package holos

// outside-hosts is the admission policies that hold the hosts outside the
// cluster which an object of a project may name to the lists in Git, and that
// refuse a NetworkPolicy which opens a way round them (OutsideHosts,
// components/outside-hosts.cue). With them is the policy of Cilium that holds
// the pods themselves, on a cluster that says so
// (OutsideHosts.network, network.cue).
holos: spec: tasks: (#ResourcesTasks & {
	resources: {
		OutsideHosts.policies
		OutsideHosts.network.policies
	}
}).tasks
