package projects

// owner-leaves-probe is a short-lived test claim on marina. Its only owner,
// probe-owner, is on no other claim, so removing the claim takes them off the
// cluster too: the proof that keycloak-realm's leftover generated password
// for them no longer holds the root sync, and project-owner-leaves-probe is
// pruned with no hand step. It is removed again once the proof has run.
projects: "owner-leaves-probe": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "probe-owner@example.com": _
}
