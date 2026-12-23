package projects

// hello-two is marina's claim with a route, https://web.hello-two.marina.bank.internal,
// behind sign-in, to a workload of its own, Traefik's whoami in
// projects/hello-two/, from the claim's Quay repository, which answers with
// the request it received and so shows the identity the sign-in proxy passed
// on. Its one member is its owner, so any other person of the realm is
// outside it, which is what a check of the route needs (README.md, A claim's
// route).
//
// It opts in to the Holos API too (Holos_API, buckets-on-a-rustfs-actor-per-
// project), so marina has a project whose atespace holos-api edits and whose
// namespace holds its buckets' connection Secrets, for the live checks of the
// buckets.
projects: "hello-two": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal": _
	holosAPI: true
	route: {
		host:    "web"
		service: "web"
		port:    80
	}
}
