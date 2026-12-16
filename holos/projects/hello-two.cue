package projects

// hello-two is a second sample app on marina for the Machines API. It opts in
// like hello-app, so the Machines_Service_On_Marina milestones can check that
// one app's fly logs, token and name never reach the other's. Its image is
// pushed once by a platform owner to the claim's public Quay repository,
// quay.marina.bank.internal/hello-two/hello-two.
//
// It is also marina's claim with a route, https://web.hello-two.marina.bank.internal,
// behind sign-in, to a workload of its own beside the app, Traefik's whoami
// in projects/hello-two/, from the claim's Quay repository, which answers
// with the request it received and so shows the identity the sign-in proxy
// passed on. Its one member is its
// owner, so any other person of the realm is outside it, which is what a
// check of the route needs (README.md, A claim's route).
//
// It opts in to the Holos API too (Holos_API, buckets-on-a-rustfs-actor-per-
// project), apart from the Machines API, so marina has a project whose
// atespace holos-api edits and whose namespace holds its buckets'
// connection Secrets, for the live checks of the buckets.
projects: "hello-two": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal": _
	machinesAPI: true
	holosAPI:    true
	route: {
		host:    "web"
		service: "web"
		port:    80
	}
}
