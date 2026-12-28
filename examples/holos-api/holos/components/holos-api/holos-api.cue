package holos

import "packages.holos.run/api"

// holos-api is the Holos API, from its package. The platform gives the package what
// it knows of the cluster (Packages.api, components/packages.cue). Add here what only
// you know, such as a copy of the image in a registry of your own:
//
//	_api: config: image: repository: "registry.example.com/holos-api"
//
// Each package is vetted for clusters that do not take the component too.
if HolosAPI.enabled {
	_api: api.#Component & {config: Packages.api}
	holos: spec: tasks: _api.taskSet.spec.tasks
}
