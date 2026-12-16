package people

// carol owns payments, on treasury. Her name is the one set by hand when the
// claim first made her user.
people: "carol@bank.internal": {
	// On shipyard too, for the Secrets Manager Kubernetes RBAC milestone.
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	firstName: "Carol"
	lastName:  "Demo"
}
