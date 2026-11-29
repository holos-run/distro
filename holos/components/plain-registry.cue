package holos

import "strings"

// PlainRegistry is the cluster's registry where it is plain
// (#Cluster.registry, clusters.cue): a registry the platform does not run,
// with no authentication and no TLS, such as the registry:2 container that
// providers/plainregistry runs beside tidepool. It is to a plain cluster what
// Quay is to a quay one, and less: no organization, no robot and no
// credential. A claim's images are named <host>/<claim>/<image>, which its
// ConfigMap project says (components/project), and pulled by digest, since
// anything that reaches the registry can overwrite a tag.
//
// A registry on localhost is reached from the cluster at its address. atelet
// rewrites a localhost reference to localhostReplacement and pulls it over
// plain HTTP (components/substrate). containerd on a node reaches it through
// the Talos registry mirror, which the platform's CUE does not render: it is
// the cluster's own machine config patch (providers/talos/clusters/<cluster>,
// README.md, "The plain registry").
PlainRegistry: {
	// enabled is whether the cluster's registry is plain.
	enabled: Cluster.variant.registry == "plain"

	if enabled {
		// host is the registry's name with its port, as an image names it.
		host: Cluster.registry.plain.host
		let Parts = strings.Split(host, ":")
		if Parts[0] == "localhost" && len(Parts) == 2 && Cluster.registry.plain.address != _|_ {
			// localhostReplacement is where the cluster reaches a registry
			// on localhost: its address, at the port host names.
			localhostReplacement: "\(Cluster.registry.plain.address):\(Parts[1])"
		}
	}
}
