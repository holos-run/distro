package holos

// Perses are the names of perses-operator (components/perses-operator), the
// operator of Perses, a server of dashboards, on a cluster that names it. The
// operator runs a server in its own namespace alone, by the name and the labels
// here, and the NetworkPolicy lets it reach that server and no other.
Perses: {
	name:      "perses"
	namespace: "perses"
	labels: "app.kubernetes.io/name": name

	port: 8080

	operator: {
		name: "perses-operator"
		labels: "app.kubernetes.io/name": name
		ports: {health: 8081, metrics: 8082}

		// audience is that of the token which the operator shows to Perses.
		audience: "perses"
	}

	if Cluster.pins.perses != _|_ {
		let P = Cluster.pins.perses
		image: "docker.io/persesdev/perses:v\(P.version)@\(P.digest)"
		operator: {
			version: P.operator.version
			image:   "docker.io/persesdev/perses-operator:v\(version)@\(P.operator.digest)"
		}
	}

	// group and kinds are the operator's.
	group: "perses.dev"
	kinds: {
		PersesDashboard:  "persesdashboards"
		PersesDatasource: "persesdatasources"
	}
}
