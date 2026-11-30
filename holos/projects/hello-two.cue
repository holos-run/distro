package projects

// hello-two is a second sample app on marina for the Machines API. It opts in
// like hello-app, so the Machines_Service_On_Marina milestones can check that
// one app's fly logs, token and name never reach the other's. Its image is
// pushed once by a platform owner to the claim's public Quay repository,
// quay.marina.bank.internal/hello-two/hello-two.
projects: "hello-two": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal": _
	machinesAPI: true
}
