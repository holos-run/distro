package holos

import "strings"

// The platform renders the components each cluster in clusters (clusters.cue)
// takes, its list in clusterRegistry (registry.cue), into
// deploy/clusters/<cluster>/components/<name>, from its directory under
// components/ with its parameters and the cluster's name as CUE tags, but a
// site's own component that no site directory adds (Rendered, registry.cue).
// Inspect the result with `holos show platform`.
//
// See https://github.com/holos-run/holos/blob/v0.108.1/doc/hugo/v1beta1/api/author.md#Platform
platform: name: "distro"

for CLUSTER in clusters for C in clusterRegistry[CLUSTER.name] if Rendered[C.name] {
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

// Each cluster renders Substrate from the vendored tree of its own pin,
// vendor/substrate/<commit>, which go generate ./... writes for every commit
// the pins name (cmd/vendor-substrate). A pin moved without it would render
// with no tree, and a component that reads the tree would fail far from the
// cause. The platform checks first that every cluster's pin has a tree whose
// record names the pin, so a missing tree fails the render before any
// component compiles, and the field that fails says what to run. CUE has no
// error builtin, so the message is the field's name.
_substrateVendored: {
	for CLUSTER in clusters if CLUSTER.pins.substrate.commit != _|_ {
		let Pin = CLUSTER.pins.substrate.commit
		let Tree = "vendor/substrate/\(Pin)"
		let Record = *_substrateVendors["\(Tree)/VENDOR.json"] | {commit: "none"}
		"\(CLUSTER.name) pins Substrate \(Pin), but \(Tree) is not its tree: run go generate ./... (go run ./cmd/vendor-substrate) from the repository's root": (Record.commit == Pin) & true
	}
}

// The name reads every check, so the platform fails on the first one false.
platform: name: "distro" + strings.Join([for _, OK in _substrateVendored if OK {""}], "")
