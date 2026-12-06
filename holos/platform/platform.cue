package holos

import "strings"

// The platform renders the components each cluster in clusters (clusters.cue)
// takes, its list in clusterRegistry (registry.cue), into
// deploy/clusters/<cluster>/components/<name>, from its directory under
// components/ with its parameters and the cluster's name as CUE tags.
// Inspect the result with `holos show platform`.
//
// See https://github.com/holos-run/holos/blob/v0.108.0/doc/hugo/v1beta1/api/author.md#Platform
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

// A bare `holos render platform` in a clone missing a Substrate submodule
// failed in whichever component the graph compiled first, such as
// product-planboard, with `undefined field: name`, far from the cause. The
// platform checks first that each submodule a cluster's pin names is checked
// out, so a missing one fails the render before any component compiles, and
// the field that fails says what to run.
_substrateSubmodules: {
	for CLUSTER in clusters if CLUSTER.pins.substrate.commit != _|_ {
		let Tree = "vendor/substrate-\(CLUSTER.pins.substrate.commit)"
		"\(Tree) is not checked out: run holos/tools.sh, or git submodule update --init": (_ateclientRouters["\(Tree)/internal/ateclient/router.go"] != _|_) & true
	}
}

// The name reads every check, so the platform fails on the first one false.
platform: name: "distro" + strings.Join([for _, OK in _substrateSubmodules if OK {""}], "")
