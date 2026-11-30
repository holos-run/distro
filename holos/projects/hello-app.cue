package projects

// hello-app is the Machines API's sample app on marina: the claim opts in, so
// a stock fly CLI deploys holos-run/machines-api's examples/hello-app to it,
// for the Machines_Service_On_Marina milestones. It has a person in each
// role, so the role check on the app's name can be tried by hand. The app is
// the claim, by its name. Its image is pushed once by a platform owner to the
// claim's public Quay repository, quay.marina.bank.internal/hello-app/hello-app.
projects: "hello-app": {
	clusterSelector: matchLabels: "holos.run/cluster-name": "marina"
	owners: "jeff@bank.internal":        _
	editors: "ri.pienaar@bank.internal": _
	viewers: "sam.okafor@bank.internal": _
	machinesAPI: true
}
