package people

// Evan owns ateone, on ate1, where he works with Substrate. The realm requires
// a last name, and this repository is public, so his is a stand-in and never
// his own.
people: "evan@bank.internal": {
	// On shipyard too, for the Secrets Manager Kubernetes RBAC milestone.
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	firstName: "Evan"
	lastName:  "Ateone"
}
