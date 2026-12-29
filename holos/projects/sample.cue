package projects

// sample is a newcomer's template on a laptop cluster, tidepool or tidepool-large
// (clusters.cue): a claim with its own manifests, a Deployment and a Service in
// projects/sample/, which the claim's Application syncs into its namespace
// (README.md, A claim's own manifests).
// For a workload of your own, copy the file and the directory under your
// claim's name, and change two things in deployment.yaml: the image, which you
// push to the plain registry beside tidepool as localhost:5001/<claim>/<image>,
// by digest, and the port it listens on. Its owner is the laptop site's sample
// admin, admin@example.com, whose password keycloak-realm generates; a
// newcomer names themselves, as a person in people/ (README.md, Adding a
// person).
//
// Its route is https://web.sample.<cluster>.localhost, behind sign-in: the
// Service sample on port 80, which the claim's owner, editors and viewers
// reach once they sign in, and nobody else (README.md, A claim's route).
// whoami answers with the request it received, so the page shows the
// identity headers the sign-in proxy passed on.
projects: "sample": {
	clusterSelector: matchLabels: "holos.run/tier": "laptop"
	owners: "admin@example.com": _
	route: {
		host:    "web"
		service: "sample"
		port:    80
	}
}
