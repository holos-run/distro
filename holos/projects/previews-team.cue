package projects

// previews-team is the project of the people who make Onyx previews on
// marina and treasury (Preview_Environments, the-previews-worker-creator; the
// demo's second cluster from 2026-12-12): its owners and
// editors join a persistence layer that the creator client previews-worker
// made, and every role on it sees the layer's members, its apps and the
// previews, read-only (MachinesAPI.creatorClient.project). machines-api reads
// these roles from the groups of each cluster's realm, which this claim makes; the
// workflows' own claim, previews, is on shipyard, which runs Temporal, and
// has no groups in marina's realm. It runs nothing itself: view is all its
// people need in its namespace. Add a product engineer as an editor to let
// them join a layer. sam.okafor is an editor, the second developer of the
// milestone. ri.pienaar is a viewer, who sees a layer's previews and none of
// their secrets or logs, as the set proof shows. Every role must be a
// member of each cluster's organization (clusters.cue) to sign in to
// machines-api.
projects: "previews-team": {
	clusterSelector: matchExpressions: [{
		key:      "holos.run/cluster-name"
		operator: "In"
		values: ["marina", "treasury"]
	}]
	owners: "jeff@bank.internal":        _
	editors: "sam.okafor@bank.internal": _
	viewers: "ri.pienaar@bank.internal": _
	ownerAccess: "view"
}
