package projects

// tides is the claim of estuary, the example cluster (clusters.cue), so that the
// tests of the foundation have a claim with a person in each role, a route behind
// sign-in and manifests of its own (projects/tides/). The names are invented.
projects: "tides": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "estuary"
	owners: "lena@example.internal":  _
	editors: "omar@example.internal": _
	viewers: "ines@example.internal": _
	route: {
		host:    "web"
		service: "web"
		port:    80
	}
}
