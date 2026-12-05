package capabilities

import (
	"list"

	root "go.holos.run/distro/holos"
)

// lab is the set of clusters a capability's status is worked out on: every
// cluster of the garage, the lab site the distro runs in (docs/glossary.md,
// garage), which AGENTS.md, Words, calls the maintainer's lab clusters. They
// are Talos on virtual machines on three Proxmox hosts, and none is a
// production deployment of a customer. tidepool, a newcomer's laptop cluster on
// site laptop, is not in the lab, whatever it renders: a cluster joins the lab
// by its site, never by its name.
lab: {
	site: "garage"
	// page is where the site defines "the lab".
	page: "/lab/"
	clusters: list.SortStrings([
		for NAME, C in root.clusters if C.site.name == site {NAME},
	])
	// The lab is never empty, and never holds tidepool.
	clusters: [_, ...]
	_noTidepool: list.Contains(clusters, "tidepool") & false
}

// rendersOn is, for each component the registry knows, the lab clusters it
// renders on: those whose clusterRegistry (registry.cue) has an entry built
// from its directory.
rendersOn: {
	for C in root.registry {
		(C.component): list.SortStrings([
			for NAME in lab.clusters
			if len([for E in root.clusterRegistry[NAME] if E.component == C.component {E}]) > 0 {NAME},
		])
	}
}

// capability is each capability as written in capabilities.cue, by slug.
capability: [SLUG=string]: #Capability & {slug: SLUG}

// capabilities are the capabilities with their status worked out:
//
//   - "in-the-lab" when the capability is not planned and every component
//     renders on at least one lab cluster. clusters are then the lab clusters
//     that render every component, or, when no one cluster renders them all,
//     every lab cluster that renders any (whole says which).
//   - "planned" otherwise.
//
// Rendering is not running, so "running" is no status; a smoke test is to
// add it (Holos_Run_Website, a-smoke-tested-running-status).
capabilities: {
	for SLUG, CAP in capability {
		(SLUG): {
			for K, V in CAP {(K): V}
			let Each = [for N in CAP.components {rendersOn[N]}]
			let Served = len([for L in Each if len(L) == 0 {L}]) == 0 && len(Each) > 0
			let All = [for N in lab.clusters if len([for L in Each if !list.Contains(L, N) {L}]) == 0 {N}]
			let Any = [for N in lab.clusters if len([for L in Each if list.Contains(L, N) {L}]) > 0 {N}]

			status: *"planned" | "in-the-lab"
			if !CAP.planned && Served {
				status: "in-the-lab"
				whole:  len(All) > 0
				if len(All) > 0 {clusters: All}
				if len(All) == 0 {clusters: Any}
			}
			if CAP.planned || !Served {
				status: "planned"
				whole:  false
				clusters: []
			}
			componentClusters: [for N in CAP.components {name: N, clusters: rendersOn[N]}]
		}
	}
}

// site is what hack/site.sh exports as site/data/capabilities.json: the lab,
// the groups in order, each with its capabilities in the order
// capabilities.cue writes them, and every capability by slug.
let Lab = lab
let Groups = groups
let Capabilities = capabilities
site: {
	lab: Lab
	groups: [for G in Groups {
		G & {capabilities: [for S in order if Capabilities[S].group == G.slug {S}]}
	}]
	capabilities: Capabilities
}

// order is the order capabilities.cue lists the capabilities in, which a
// struct does not keep through an export as the site reads it.
order: [...string]
order: list.UniqueItems()
_orderCovers: {for S, _ in capability {(S): list.Contains(order, S) & true}}
_orderKnown: {for S in order {(S): list.Contains([for K, _ in capability {K}], S) & true}}
