package holos

// CallerLookup says which app or agent is behind the token of an actor, on a cluster
// that names caller-lookup (find-the-agent-behind-a-token, Model_Use_Within_Bounds).
//
// Substrate's token has the project and the actor. kagent runs each session of an
// agent as an actor of its own, so the token says nothing of the agent, and the
// actor's name of a Workload with a long name is cut. The program, of
// holos-run/capabilities, asks kagent with the token itself, or the API server for
// the names of the project's Workloads, and remembers the answer while the token
// is valid.
//
// The model gateway asks it, over Envoy's external authorization in gRPC (AgentGateway,
// components/agentgateway.cue). The answer is data for a log, a metric or a
// limit, and no permission: it refuses no call, and while it is down every call
// goes on without a name. Another shared service may ask it too: add its identity
// to callers, or take the program's Go package, caller.
CallerLookup: {
	enabled: Takes["caller-lookup"]

	name:      "caller-lookup"
	namespace: name
	labels: "app.kubernetes.io/name": name

	// host is what a shared service asks, on ports.grpc.
	host: "\(name).\(namespace).svc.\(Cluster.network.dnsDomain)"
	ports: {grpc: 8080, health: 8081, metrics: 9090}

	// callers are the ServiceAccounts, in the mesh, that may ask it. A token that is
	// sent here is a secret for as long as it is valid.
	callers: [string]: {namespace: string, serviceAccount: string}
	if AgentGateway.enabled {
		callers: "agentgateway": {namespace: AgentGateway.namespace, serviceAccount: AgentGateway.name}
	}

	// headers are those that can have the token. The first that a request has is
	// read, as the model gateway does.
	headers: [AgentGateway.tokenHeader, for H in AgentGateway.agentHeaders {H}]

	// wait is how long the first call of an actor waits for its name, in
	// milliseconds, and the model gateway gives up a little later. kagent answers
	// in 25 to 160 ms, and rarely in some seconds, which the next call then finds.
	wait:       1500
	gatewayOut: wait + 500

	// image is from the capabilities' private repository of the cluster's Quay
	// (Capabilities.registry), and pullSecret what reads it.
	pullSecret: Capabilities.registry.pullSecret
	if Cluster.pins.callerLookup != _|_ {
		let P = Cluster.pins.callerLookup
		image: "\(Quay.host)/\(Capabilities.registry.org)/\(Capabilities.registry.repositories.callers):\(P.version)@\(P.digest)"
	}
}
