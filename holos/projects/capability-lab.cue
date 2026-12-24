package projects

// capability-lab is where the capabilities that a project uses with an object of
// its own are tried on marina (Capabilities_And_Controls,
// docs/project-capabilities.md). Each capability is limited to it until its
// milestone is accepted. It is a claim of its own, so nothing tried here meets
// the previews of tax-assistant. Its workloads run on Agent Substrate, in its
// atespace, which holosAPI opts in to.
projects: "capability-lab": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	displayName: "Capability lab"
	description: "Where the platform team tries a capability before every project can use it."
	owners: {
		"jeff@bank.internal": _
		// A test account of the staging console, so that a project claimed in
		// git has an owner who can sign in there.
		"joe-member@aavis.dev": _
	}
	holosAPI: true
	// Its previews (clusters.cue, capabilities.previews): five of up to three
	// workloads each, and three sets of shared data, with room for a second
	// repository.
	quota: {
		"requests.storage":                       "100Gi"
		"count/clusters.postgresql.cnpg.io":      6
		"count/workloads.capabilities.holos.run": 30
	}
}
