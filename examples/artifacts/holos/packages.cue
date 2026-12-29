package holos

import "packages.holos.run/artifacts"

// The components that this copy of the distro has beside the distro's own. The first two
// have a place in the distro's registry (registry.cue). Keep each list on one line.
site: components: ["holos-api", "holos-broker"]
site: registry: actors:         {priority: "optional", after: "holos-api"}
site: registry: "static-sites": {priority: "optional", after: "actors"}

// The cluster that takes the packages. For another cluster, write its name here and in
// clusterID, and its own ingress domain in hostnames.
clusters: "tidepool-large": providers: holosAPI: {
	siteServer: artifacts.#MetaPackage.components.actors.platform.siteServer
	capabilities: "static-sites": (artifacts.#MetaPackage & {
		config: {
			clusterID: "tidepool-large"
			packages: actors: config: routes: uploads: hostnames: ["upload.tidepool-large.localhost"]
		}
	}).components."static-sites".platform.capabilities["static-sites"] & {
		// Whom a person asks when they cannot use static sites.
		contact: "the platform team"
	}
}
