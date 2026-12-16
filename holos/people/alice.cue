package people

// alice owns checkout, on treasury. Her name is the one set by hand when the
// claim first made her user.
people: "alice@bank.internal": {
	// On shipyard too, for the Secrets Manager Kubernetes RBAC milestone.
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	firstName: "Alice"
	lastName:  "Demo"
}
