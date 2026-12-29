package holos

import "strings"

// holos-broker is the platform broker, from the call of the metapackage in
// components/artifacts.cue. The distro reads from the cluster's pin, pins.holosBroker, what
// this broker can do, so the render stops when the pin differs from what the package
// installs. Raise both together.
if Takes["holos-broker"] {
	let Broker = _Artifacts.components.broker.platform
	let Installs = "\(Broker.version) @\(strings.SplitN(Broker.image, "@", 2)[1])"
	let Pinned = "v\(Cluster.pins.holosBroker.version) @\(Cluster.pins.holosBroker.digest)"
	holos: spec: tasks: {
		_Artifacts.taskSets.broker.spec.tasks
		if Installs != Pinned {
			pin: "pins.holosBroker is what the package installs" & "\(Cluster.name) pins \(Pinned), and the package installs \(Installs)"
		}
	}
}
