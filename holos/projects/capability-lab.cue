package projects

// capability-lab is where the capabilities that a project uses with an object of
// its own are tried on marina (Capabilities_And_Controls,
// docs/project-capabilities.md). Each capability is limited to it until its
// milestone is accepted. It is a claim of its own, so nothing tried here meets
// the previews of tax-assistant. Its workloads run on Agent Substrate, in its
// atespace, which holosAPI opts in to.
projects: "capability-lab": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal": _
	holosAPI: true
}
