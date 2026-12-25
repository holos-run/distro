package projects

// tax-assistant is the product of the AI-native lifecycle demo
// (AI_Native_Lifecycle_With_Coder on the planning board), played by Onyx:
// each pull request on the Onyx fork gets a preview here (clusters.cue,
// capabilities.previews), and its product owner reviews it behind the platform's
// sign-in. dana.whitfield, the product owner, is the owner, so the gate admits her.
// priya.raman, the developer who works in a Coder workspace, and lee.chen,
// the engineer who approves the pull request, are editors. owen.brandt, the
// owner of the second product, holds no role here, so the gate turns him
// away (practice-manager.cue). The names are invented.
projects: "tax-assistant": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	displayName: "Tax assistant"
	description: "Answers questions about taxes. Each pull request gets a preview for its product owner to review."
	owners: "dana.whitfield@bank.internal": _
	editors: {
		"priya.raman@bank.internal": _
		"lee.chen@bank.internal":    _
	}
	// priya.raman's Coder workspace runs here (components/coder.cue): its
	// pod requests about 2.35 CPUs and 13.25 GiB and limits about 18.5 GiB,
	// so one workspace fits beside the claim's other pods, under the cap
	// marina raises for it (clusters.cue).
	// Claude agents, objects of its own (docs/item-agent.md), work its
	// developers' items: kagent
	// watches the namespace and admits its owners and editors to them. Their
	// actors run on the microVM class, as choria's do: marina's gVisor
	// workers take more than half a node, so a claim's copy of that pool
	// would not fit (Kagent.pools, components/kagent.cue). Nothing else of the
	// claim reads the class: its workloads run on the pool that holos-api's actors
	// run on.
	kagent: true
	runtime: {name: "substrate", sandboxClass: "microvm"}
	quota: {
		"requests.cpu":    "4"
		"requests.memory": "16Gi"
		"limits.memory":   "24Gi"
		// The workspace has a volume of 50 GiB, and each of up to three sets of
		// the previews' data a database of 10 GiB and a cache.
		"requests.storage":                  "100Gi"
		"count/clusters.postgresql.cnpg.io": 5
	}
}
