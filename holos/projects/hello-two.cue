package projects

// hello-two is marina's claim with a route, https://web.hello-two.marina.bank.internal,
// behind sign-in, to a workload of its own, Traefik's whoami in
// projects/hello-two/, from the claim's Quay repository, which answers with
// the request it received and so shows the identity the sign-in proxy passed
// on. Its one member is its owner, so any other person of the realm is
// outside it, which is what a check of the route needs (README.md, A claim's
// route).
projects: "hello-two": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal": _
	// For the check of a production project (docs/production.md), and gone after it.
	owners: "joe-member@aavis.dev": _
	production: {
		repository: "https://github.com/holos-run/git-sync-test"
		branch:     "production-check"
		path:       "production-check"
	}
	route: {
		host:    "web"
		service: "web"
		port:    80
	}
}
