package holos

import (
	"list"
	"strings"
)

// Kagent's names that need the ingress Gateway and Keycloak, which only
// component instances load: its public URL and its Keycloak client, and the
// claims it runs agents for on this cluster. The names Substrate reads are in
// kagent.cue at the platform root.
//
// Also the release this cluster runs, from its pins (pins/<cluster>.cue), the
// holos-run fork (docs/forks.md): the fork's commit, the charts and images
// ghcr.io/holos-run published from it, by digest, and the agents' harness and
// sandbox guest images, which the fork does not build.
//
// To bump a cluster, set its pins.kagent: commit and version to the new publish
// run's, every digest from its references, and upstream to the upstream release
// nearest the new fork's base. Copy the fork's setup.sql to
// components/kagent/vendor/<version>/ and re-read the chart's values.yaml against
// the kagent component's. Moving upstream.harnesses.claude moves the agent
// sandbox image too. A bump that
// changes kagent's initial migration in place needs the kagent schema dropped and
// re-created on the cluster (README.md, Substrate, Bumping the pin).
Kagent: {
	let Pins = Cluster.pins.kagent

	// commit is the fork's: an upstream release with the fork's changes on
	// top, among them the build against the holos-run Substrate fork at
	// e54c359a, which Substrate.commit is past, where upstream builds against
	// kagent-dev/substrate, and from holos-2026-12-16 the authorizer
	// (authorization, below; docs/forks.md).
	commit: Pins.commit
	// version is the tag publish-images.yaml published the images and the
	// charts under. It is also the controller's version.Version, which the
	// controller compares with harnessImages.release.
	version: Pins.version

	// charts are the fork's two OCI charts. The digests are for the reader:
	// holos pulls by version and caches the chart in the component's
	// vendor/, which is committed.
	charts: {
		crds: {
			name:   "oci://\(Kagent.registry)/helm/kagent-crds"
			digest: Pins.charts.crds
		}
		kagent: {
			name:   "oci://\(Kagent.registry)/helm/kagent"
			digest: Pins.charts.kagent
		}
	}

	// digests are the index digests of the fork's two images, public and
	// pulled anonymously, by the image's name under registry.
	digests: Pins.digests

	// upstream is the kagent-dev release the fork is cut from. The fork
	// builds only the controller and the UI, so the agents' images come from
	// this release, by the index digests its chart's
	// files/builtin-harness-images.json lists, which the fork's chart does
	// not carry. They have to be this release's: since v1.0.0-rc3 a harness
	// fetches its configuration from the controller's bootstrap RPC, with no
	// fallback to the environment, so an older harness cannot start under
	// this controller.
	upstream: {
		release:  Pins.upstream.release
		registry: "ghcr.io/kagent-dev/kagent"
	}
	// harnessImages are config.harnessImages, the built-in Harness images by
	// harness. The controller refuses an image not pinned by digest. The
	// fourth key, release, stays unset: the controller refuses to start when
	// it is set and differs from its own version, which is the fork's tag.
	harnessImages: {
		kagent: "\(upstream.registry)/golang-adk:\(upstream.release)@\(Pins.upstream.harnesses.kagent)"
		claude: "\(upstream.registry)/claude-harness:\(upstream.release)@\(Pins.upstream.harnesses.claude)"
		codex:  "\(upstream.registry)/codex-harness:\(upstream.release)@\(Pins.upstream.harnesses.codex)"
	}
	// guestImage is config.sandboxes.guestImage, the guest a SandboxTemplate's
	// standalone sandbox runs in place of its image's entrypoint, from the
	// same release, by the index digest of its tag. Agents do not use it;
	// without it every SandboxTemplate is refused as unpinned.
	guestImage: "\(upstream.registry)/sandbox-guest:\(upstream.release)@\(Pins.upstream.guest)"

	// toolsTag is the tool server's image tag, with its digest, which the
	// subchart puts after the colon as it is.
	toolsTag: "\(Pins.tools.version)@\(Pins.tools.digest)"

	// host and url are the UI's one public name, behind oauth2-proxy, under
	// the ingress Gateway's wildcard certificate, so no Certificate of its
	// own.
	host: IngressGateway.hosts.kagent
	url:  "https://\(host)"

	// clientId is the confidential client oauth2-proxy logs in through,
	// which a holos-controller Client in kagent's namespace creates in the
	// realm. It is also the aud of the ID tokens oauth2-proxy accepts.
	// oidcSecret is the Secret there the controller delivers its secret
	// to.
	clientId: "kagent"
	oidcSecret: {
		name: "kagent-oidc-client"
		key:  "client-secret"
	}
	// callback is oauth2-proxy's redirect URL, the client's one redirect
	// URI.
	callback: "\(url)/oauth2/callback"

	// proxy is oauth2-proxy, the chart's subchart, which the ingress Gateway
	// routes every request for host to: its Service and port.
	proxy: {
		service: "\(Kagent.release)-oauth2-proxy"
		port:    4180
	}
	// ui is the UI's Service, nginx, which oauth2-proxy forwards to and
	// which proxies the API to the controller.
	ui: {
		service: "\(Kagent.release)-ui"
		port:    8080
	}

	// claims are the claims kagent runs agents for on this cluster, by name,
	// sorted: each claim here that opts in with kagent: true
	// (#Project.kagent, projects/projects.cue), which claimKagent holds to a
	// cluster whose kagent carries the authorizer. The kagent component
	// widens the controller's RBAC and watch, and its login and
	// authorization policy, to them, and renders their worker pools
	// (pools, below); the substrate component lets the credential provider
	// resolve each one's references in its own namespace. The agents
	// themselves are the claim's own objects (docs/item-agent.md). On a cluster with no such
	// claim it is empty, and kagent serves the platform's owners alone.
	claims: list.SortStrings([for NAME, P in clusterProjects[Cluster.name] if P.kagent {NAME}])

	// pools are the worker pools each claim's agents run on, by claim. kagent
	// selects workers by two labels, kagent.dev/worker-pool-name, the name a
	// Harness's workerPoolRef gives, and kagent.dev/worker-pool-namespace,
	// the Harness's namespace, and Substrate matches them across every
	// worker in the cluster (kagent's actor_template.go,
	// workerSelectorForPool). The platform pool's carry kagent's own
	// namespace, and a label has one value, so each claim gets a pool of its
	// own: worker, the spec of its runtime's class's pool (source, the
	// platform's gVisor pool or the microVM class's test pool, substrate.cue)
	// with one replica, beside it in ate-workers, named <class>-<claim> and labelled for the
	// claim. A microvm copy selects the class's admin label, as the test
	// pool does, but carries none of that pool's labels, so a template that
	// selects the test pool by holos.run/worker-pool does not land on the
	// claim's workers. It keeps the claim's agents off another claim's
	// workers too; an actor whose template has no worker selector can still
	// land on any pool's.
	//
	// The Harness's workerPoolRef is a local reference: the controller reads
	// the pool's sandbox class from the WorkerPool of that name in the
	// Harness's namespace, reporting WorkerPoolNotFound without one, as for
	// kagent's own (components/kagent). placeholder is that pool, named
	// placeholderName in every claim, so a Harness the Claude kinds' graph
	// makes names it without knowing the claim's class: no workers, the
	// class of the claim's runtime, and no kagent.dev labels.
	placeholderName: "agents"
	pools: {
		for C in claims {
			let Class = clusterProjects[Cluster.name][C].runtime.sandboxClass
			(C): {
				class: Class
				source: {
					gvisor:  Substrate.workerPool
					microvm: Substrate.microvm.workerPool
				}[Class]
				worker: {
					namespace: source.namespace
					name:      "\(Class)-\(C)"
					labels: {
						"kagent.dev/worker-pool-name":      placeholderName
						"kagent.dev/worker-pool-namespace": C
					}
				}
			}
		}
	}

	// harnesses are the kagent Harness objects of each of claims, by claim and
	// then entry: one for each entry of the platform's list the claim may use
	// (Harnesses, harnesses.cue).
	harnesses: {
		for C in claims {
			(C): {
				for N, E in (Harnesses.#For & {project: C}).out {
					(N): (#HarnessObject & {entry: E, project: C}).out
				}
			}
		}
	}

	// #HarnessObject is the Harness of an entry in a project's namespace. It
	// runs on the project's own workers, through the placeholder pool
	// (placeholderName), and its snapshots go under a directory of the
	// namespace's own in Substrate's bucket, which ate-api-server's
	// PerTemplateSnapshotLocation gate admits (components/substrate). Its
	// annotations say what the harness can do: kagent reads approval and
	// tool-list, and people, the console and the instructions read them all. Its environment
	// sends the metrics and the traces of its agents to the platform (telemetry).
	#HarnessObject: {
		entry:   #Harness
		project: string
		let Image = [if entry.image != _|_ {entry.image}, harnessImages[entry.type]][0]
		out: {
			metadata: {
				name:      entry.name
				namespace: project
				labels: "holos.run/project": project
				annotations: {
					"\(Harnesses.domain)/model-formats": strings.Join(entry.modelFormats, ",")
					"\(Harnesses.domain)/approval":      "\(entry.approval)"
					"\(Harnesses.domain)/tool-list":     "\(entry.toolList)"
					"\(Harnesses.domain)/memory":        "\(entry.memory)"
					"\(Harnesses.domain)/default":       "\(entry.default)"
				}
			}
			spec: {
				(entry.type): {}
				workload: {
					image: Image
					if entry.command != _|_ {
						command: entry.command
					}
				}
				substrate: {
					workerPoolRef: name:      placeholderName
					snapshotPolicy: location: "\(Substrate.snapshots.location)\(project)/"
				}
				let Env = {
					if telemetry.enabled {telemetry.env}
					if entry.env != _|_ {entry.env}
				}
				if len(Env) > 0 {
					env: [for N, V in Env {name: N, value: V}]
				}
			}
		}
	}

	// telemetry is how an agent sends its metrics and its traces to
	// opentelemetry-gateway (Monitoring.gateway), which writes from a signed token
	// whose they are. It has two halves:
	//
	//   - env is the environment of each Harness of the list. The program in the
	//     sandbox has no token: it sends a placeholder.
	//   - #Policy is the EgressPolicy that puts the token of the running agent in
	//     its place, on the way out of the sandbox. Each project with agents has
	//     one, and an Agent names it in spec.egressPolicyRefs. A Harness cannot
	//     name one for its agents. The records of an agent that does not name it
	//     are refused, and the agent works as before.
	//
	// The claude harness refuses the variables that pick an exporter, such as
	// OTEL_LOGS_EXPORTER, and turns each signal on that has an endpoint of its own.
	// So each signal is named by its endpoint, and no endpoint is given for logs,
	// which the platform collects without it.
	telemetry: {
		let G = Monitoring.gateway
		let Origin = "http://\(G.host):\(G.ports.http)"
		enabled: G.enabled
		policy:  "telemetry"
		env: {
			OTEL_EXPORTER_OTLP_TRACES_ENDPOINT:  "\(Origin)/v1/traces"
			OTEL_EXPORTER_OTLP_METRICS_ENDPOINT: "\(Origin)/v1/metrics"
			OTEL_EXPORTER_OTLP_PROTOCOL:         "http/protobuf"
			OTEL_EXPORTER_OTLP_HEADERS:          "Authorization=Bearer%20kagent-credential-injected"
		}
		#Policy: {
			project: string
			out: {
				metadata: {
					name:      policy
					namespace: project
					labels: "holos.run/project": project
				}
				spec: destinations: [{
					origin: Origin
					authentication: {
						header: "Authorization"
						prefix: "Bearer "
						actorJwt: audiences: [G.host]
					}
				}]
			}
		}
	}

	// harnessGuard is the admission policy that keeps the platform's
	// harnesses the platform's (components/kagent/harness_guard.cue).
	harnessGuard: "\(Kagent.release)-harness-guard"

	// allowedGroups are the groups whose members may log in to kagent, as
	// full paths, the form the ID token's groups claim carries
	// (#ProjectRoleGroupPath): the platform's owners, and the owner and
	// editor groups of each of claims, who drive their claim's agent. Where
	// viewers talk to agents (viewerRoles) the viewer groups are in it too, and
	// elsewhere a viewer of a claim is refused at the login. A user of the
	// realm in no group is refused always. Only claims with an agent here: an owner of any other claim
	// would reach kagent's API and no agent of theirs. Without the
	// authorizer (authorization, below) kagent has none of its own, so
	// whoever is admitted may use every agent in every watched namespace
	// (README.md, kagent).
	allowedGroups: list.SortStrings([
		Keycloak.groups.owners.path,
		for C in claims for ROLE in list.Concat([claimRoles, viewerRoles]) {
			(#ProjectRoleGroupPath & {project: C, role: ROLE}).claim
		},
	])
	// claimRoles are the roles of a claim whose groups change its agents, and
	// use them.
	claimRoles: ["owner", "editor"]
	// viewerRoles are the roles whose groups use a claim's agents and change
	// nothing: they read the agents and have their own conversations. It is
	// empty where the pin's kagent does not know the difference
	// (pins.kagent.viewers), and without the authorizer, since kagent then
	// lets everyone it admits change every agent.
	viewerRoles: [if authorization.enabled if Pins.viewers != _|_ if Pins.viewers {"viewer"}]

	// stops is whether the controller obeys the stops of agents (Stops,
	// components/stops.cue), from the pin (pins.kagent.stops). It holds for every
	// harness. It reads the list with a right that the broker's package gives it, and
	// takes no work for any agent until it has read it once. So a cluster that keeps
	// no list (Stops.kept) has none to obey, and Git can stop nothing there.
	stops: enabled: Takes.kagent && Stops.kept && len([if Pins.stops != _|_ if Pins.stops {true}]) > 0

	// #Grants is what the policy, and the list of projects
	// (components/kagent-projects.cue), say of one namespace: the groups that may
	// change what is in it, or, where viewers talk to agents, both lists. A kagent
	// from before the two lists refuses a file that has them.
	#Grants: {
		P=project: string
		_change: [for ROLE in claimRoles {(#ProjectRoleGroupPath & {project: P, role: ROLE}).claim}]
		out: [...string] | {change: [...string], use: [...string]}
		if len(viewerRoles) == 0 {
			out: _change
		}
		if len(viewerRoles) > 0 {
			out: {
				change: _change
				use: [for ROLE in viewerRoles {(#ProjectRoleGroupPath & {project: P, role: ROLE}).claim}]
			}
		}
	}

	// authorization is the controller's group-to-namespace authorizer, from
	// the fork's b5cc6d46, on a cluster whose pin says its commit carries it
	// (pins.kagent.authorizer, pins/pins.cue). The controller reads the
	// policy from ConfigMap configMap in its namespace, key file, and allows
	// a caller in an admin group everything, and a caller in a claim's
	// owner or editor group everything in that claim's namespace and
	// nothing in another's. A caller in its viewer group reads the agents
	// there and has their own conversations, and changes nothing
	// (viewerRoles). kagent's own namespace is in no entry, so it is
	// the platform's owners' alone. With the policy the controller also
	// verifies the ID token oauth2-proxy forwards: signed by issuer, the
	// realm's, as tokens carry it in iss, for one of audiences: oauth2-proxy's
	// client, the only audience oauth2-proxy admits (skip-jwt-bearer-tokens,
	// components/kagent/kagent.cue). So a pod that reaches the controller
	// directly cannot claim a group. Where the pin is not set nothing
	// changes.
	authorization: {
		enabled: bool | *false
		if Pins.authorizer != _|_ {
			enabled: Pins.authorizer
		}
		configMap: "kagent-authorization"
		file:      "authorization.yaml"
		issuer:    Keycloak.issuer
		audiences: [clientId]
		// policy is the file, as the fork's
		// docs/architecture/group-namespace-authorization.md has it. The
		// groups are full paths, as the realm writes them into the groups
		// claim.
		policy: {
			groupsClaim: Keycloak.groupsClaim
			adminGroups: [Keycloak.groups.owners.path]
			namespaces: {
				for C in claims {
					(C): (#Grants & {project: C}).out
				}
			}
		}
	}

	// A second claim with an agent on a cluster makes kagent cross-tenant
	// without the authorizer: whoever one claim admits may read and send the
	// other claim's Secrets through kagent's API (README.md, kagent). So the render fails on such a cluster unless its pin
	// carries the authorizer.
	_secondClaim: "one claim, or the authorizer"
	if len(claims) > 1 && !authorization.enabled {
		_secondClaim: "cluster \(Cluster.name) runs kagent agents for \(len(claims)) claims (\(strings.Join(claims, ", "))), which needs kagent's authorizer: set pins.kagent.authorizer on a fork commit that carries it (pins/pins.cue, docs/forks.md)"
	}
}

// kagent obeys the stops of the kind Agent, and of everything in a project.
// The conditions are inside the fields, since a cluster that keeps no list decides
// Kagent.stops with the rest of Stops.
Stops: {
	kinds: {
		if Kagent.stops.enabled {Agent: true}
	}
	readers: {
		if Kagent.stops.enabled {
			(Kagent.release): {
				namespace:      Kagent.namespace
				serviceAccount: Kagent.controller.serviceAccount
			}
		}
	}
}
