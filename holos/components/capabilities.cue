package holos

// Capabilities are what a project asks the cluster for with an object of its
// own: a workload, a database, a cache, a bucket, a search index, the use of a
// model, or a preview of a pull request (the Capabilities_And_Controls planning
// project, docs/project-capabilities.md). The kinds are of the group
// capabilities.holos.run, from the private holos-run/capabilities.
//
// This file is the shape. The component, components/capabilities/, with the
// config/ of holos-run/capabilities that it vendors, is the garage site's own
// and private (docs/sites.md, A site's own component): its directory is the
// site directory's cue/components/capabilities/. What a cluster offers, to
// whom, and its limits are here in public, in clusters.cue
// (#ProjectCapabilities).
Capabilities: {
	// enabled is whether the cluster's pin turns the component on. The cluster
	// then names capabilities, and has an offer and limits (clusters.cue).
	enabled: [if Cluster.pins.capabilities != _|_ {Cluster.pins.capabilities.enabled}, false][0]

	// group is the API group of the kinds.
	group: "capabilities.holos.run"

	if enabled {
		// config is the commit of holos-run/capabilities whose config/ the
		// component vendors.
		config: Cluster.pins.capabilities.config

		// offered are the parts of each Capability's spec that are the cluster's.
		// The component adds the parts that are the same on every cluster, from
		// the capability's definition.
		offered: {
			for ID, O in Cluster.capabilities.offered {
				(ID): {
					for K, V in O if K != "provider" {(K): V}
				}
			}
		}
		limits: Cluster.capabilities.limits
	}
}
