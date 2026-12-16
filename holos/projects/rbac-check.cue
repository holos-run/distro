package projects

// rbac-check is the test claim of the Secrets Manager Kubernetes RBAC
// milestone on shipyard. Its only purpose is to give alice, its owner, a group
// the kubectl Backend admits, so she can use kubectl there as the milestone
// checks. Remove it once the milestone is done.
projects: "rbac-check": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "alice@bank.internal": _
}
