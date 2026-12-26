package holos

// Perses is the web page of the telemetry on a cluster that names perses and
// perses-operator (the See_What_Runs planning project, dashboards-in-perses): the
// dashboards of each project, and Explore, where a person asks a question of
// their own. Perses keeps no data and decides nothing:
//
//   - A person signs in at host through Keycloak. oauth2-proxy, in front of Perses,
//     sends their ID token with each request, and Perses asks TelemetryReader who it
//     is and what they may see (its door review). The answer is Kubernetes': a
//     project's page opens to whom the role of the project gives get on its
//     persesdashboards (TelemetryReader.roles).
//   - Each project is a Perses project, by its name. Its data sources point at the
//     reader's door query, with the project in the path, and Perses sends the
//     person's token on to it. So a person reads there what they read with kubectl.
//   - The data sources and two dashboards come from the kit of the capability
//     telemetry (Capabilities.projects), in every project that has it. A project
//     writes its own dashboards as PersesDashboard objects, and no data source: no
//     role of a project has that right, and the rules refuse one inside a dashboard
//     (components/prometheus-projects), as Perses does too.
//   - A person changes nothing on the page. A dashboard is an object in Kubernetes,
//     so its rules, its limits and its history are those of every other.
//   - The platform's owners have a dashboard of the cluster in the project platform,
//     which is no claimed project but the namespace of the platform's own Prometheus.
//
// Perses may connect to the reader and to nothing else. Its operator writes the
// objects into it, over the mesh, with a token of its own that the reader knows.
Perses: {
	enabled: Takes.perses

	name:      "perses"
	namespace: "perses"
	labels: "app.kubernetes.io/name": name

	// host is its hostname on the ingress Gateway, and url its one public URL. The
	// Gateway has the name only where the cluster names perses.
	if enabled {
		host:     IngressGateway.hosts[name]
		url:      "https://\(host)"
		callback: "\(url)/oauth2/callback"
	}

	// clientId is the public client that oauth2-proxy signs people in with. It is the
	// audience of the ID token, which the reader checks.
	clientId: "perses"

	port: 8080

	proxy: {
		name:   "perses-sign-in"
		cookie: "\(name)-cookie"
		port:   4180
		labels: "app.kubernetes.io/name": name
	}

	operator: {
		name: "perses-operator"
		labels: "app.kubernetes.io/name": name
		ports: {health: 8081, metrics: 8082}

		// audience is that of the token which the operator shows to Perses.
		audience: "perses"
		user:     "system:serviceaccount:\(Perses.namespace):\(name)"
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
	group:   "perses.dev"
	version: "v1alpha2"
	kinds: {
		PersesDashboard:  "persesdashboards"
		PersesDatasource: "persesdatasources"
	}

	// platform is the Perses project of the platform's own dashboard.
	platform: Monitoring.namespace

	// #Objects are the data sources and the dashboards of one Perses project, in the
	// order they are made in.
	#Objects: {
		project: string
		signals: [...string]
		dashboards: [string]: _

		let Kinds = {metrics: "PrometheusDatasource", logs: "VictoriaLogsDatasource"}
		let PROJECT = project
		out: [
			for S in signals if Kinds[S] != _|_ {
				resource: Perses.kinds.PersesDatasource
				object: {
					apiVersion: "\(Perses.group)/\(Perses.version)"
					kind:       "PersesDatasource"
					metadata: {name: S, namespace: PROJECT}
					spec: config: {
						default: true
						plugin: {
							kind: Kinds[S]
							spec: proxy: {
								kind: "HTTPProxy"
								spec: url: "\(TelemetryReader.doors.query)/projects/\(PROJECT)/\(S)"
							}
						}
					}
				}
			},
			for N, D in dashboards {
				resource: Perses.kinds.PersesDashboard
				object: {
					apiVersion: "\(Perses.group)/\(Perses.version)"
					kind:       "PersesDashboard"
					metadata: {name: N, namespace: PROJECT}
					spec: config: D
				}
			},
		]
	}
}

// What each project that has the capability gets, whether it is claimed in Git or in
// the console.
if Perses.enabled {
	Capabilities: projects: kits: (TelemetryReader.capability): {
		objects: (Perses.#Objects & {
			project: "$(project)"
			signals: [for S, _ in TelemetryReader.stores {S}]
			dashboards: {
				app:       Dashboards.app
				"project": Dashboards.project
			}
		}).out
	}

	// A project may keep its dashboards in Git, from a repository of its own too. It
	// is no contract kind (Contracts): an editor writes one as an owner does.
	GitKinds: "\(Perses.group)/\(Perses.kinds.PersesDashboard)": {
		group:    Perses.group
		resource: Perses.kinds.PersesDashboard
		kind:     "PersesDashboard"
	}
}
