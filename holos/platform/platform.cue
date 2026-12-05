package holos

// The platform renders the components each cluster in clusters (clusters.cue)
// takes, its list in clusterRegistry (registry.cue), into
// deploy/clusters/<cluster>/components/<name>, from its directory under
// components/ with its parameters and the cluster's name as CUE tags.
// Inspect the result with `holos show platform`.
//
// See https://github.com/holos-run/holos/blob/v0.107.0/doc/hugo/v1beta1/api/author.md#Platform
platform: name: "distro"

for CLUSTER in clusters for C in clusterRegistry[CLUSTER.name] {
	platform: components: "\(CLUSTER.name):\(C.name)": {
		name: C.name
		path: "components/\(C.component)"
		parameters: C.parameters & {clusterName: CLUSTER.name}
		labels: {
			cluster:   CLUSTER.name
			component: C.name
		}
		annotations: "app.holos.run/description": "\(C.name) for cluster \(CLUSTER.name)"
	}
}
