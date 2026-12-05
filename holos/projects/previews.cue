package projects

// previews is the static claim of the layer workflows on shipyard, which
// runs Temporal (Preview_Environments, the-previews-worker-creator and
// workflows-build-and-retire-a-persistence-layer): it opts in to Temporal,
// so it gets a Temporal namespace of its own name and a worker identity, and
// it holds the Keycloak client previews-worker, the creator client
// machines-api on marina takes for the persistence-layer and layer-app kinds
// (MachinesAPI.creatorClient). holos-controller delivers the client's secret
// to previews-worker-oidc in this namespace, so this claim's workers alone
// mint its token. ownerAccess is view, which the render requires: no person
// reads that Secret or runs a command in a worker. Its people on marina are
// previews-team's.
projects: previews: {
	clusterSelector: matchLabels: "holos.run/cluster-name": "shipyard"
	owners: "jeff@bank.internal": _
	ownerAccess: "view"
	temporal:    true
}
