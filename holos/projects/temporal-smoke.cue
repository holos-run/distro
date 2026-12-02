package projects

// temporal-smoke is the test claim of the Temporal planning project's
// milestones on shipyard: it opts in to Temporal, so it gets a Temporal
// namespace of its own name, its roles' permissions and a worker identity
// whose token refreshes itself (README.md, A claim opts in to Temporal). A
// plain Deployment of a hello-world worker, applied by hand from the claim's
// Quay repository, polls its task queue hello. Jeff owns it and starts the
// workflows; bob, a person invented for treasury's ledger claim, is its
// editor, who deploys the workers through temporal-worker-controller as the
// tenant guide says (docs/temporal.md); sam.okafor, a person invented for
// marina's choria claim, is its viewer, so a check can show that a viewer
// reads a run and cannot change it.
projects: "temporal-smoke": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "jeff@bank.internal":        _
	editors: "bob@bank.internal":        _
	viewers: "sam.okafor@bank.internal": _
	temporal: true
}
