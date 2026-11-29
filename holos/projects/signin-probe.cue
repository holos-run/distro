package projects

// signin-probe is a short-lived test claim on marina for the milestone's step
// 4: a person from people/ added as an owner signs in with the password
// keycloak-realm generates. It is removed again once the step has run.
projects: "signin-probe": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "alice@bank.internal": _
}
