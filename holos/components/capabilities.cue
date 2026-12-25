package holos

import (
	"list"
	"strings"
)

// Capabilities are what a project asks the cluster for with an object of its
// own: a workload, a database, a cache, a bucket, a search index, the use of a
// model, a Temporal namespace, or a preview of a pull request (the Capabilities_And_Controls planning
// project, docs/project-capabilities.md). The kinds are of the group
// capabilities.holos.run, from the private holos-run/capabilities.
//
// This file is the shape. The component, components/capabilities/, with the
// config/ of holos-run/capabilities that it vendors, is the garage site's own
// and private (docs/sites.md, A site's own component): its directory is the
// site directory's cue/components/capabilities/. What a cluster offers, to
// whom, and its limits are here in public, in clusters.cue
// (#ProjectCapabilities).
Capabilities: {
	// enabled is whether the cluster's pin turns the component on. The cluster
	// then names capabilities, and has an offer and limits (clusters.cue).
	enabled: [if Cluster.pins.capabilities != _|_ {Cluster.pins.capabilities.enabled}, false][0]

	// group is the API group of the kinds.
	group: "capabilities.holos.run"

	// registry is the private Quay organization of the images of
	// holos-run/capabilities (Quay.organizations, components/quay.cue), as
	// holos-api's is (HolosAPI.registry). push writes, and its credential goes
	// to the management project, for whoever pushes. pull reads, and is the
	// imagePullSecret pullSecret in each namespace that runs an image (pulls):
	// the worker's, which the temporal-worker-controller component renders on
	// the system instance, the controller's, that of the program that connects
	// repositories, the telemetry reader's (TelemetryReader), that of the
	// program that sets up a project (capability-kits.cue), that of the
	// program that names an actor's app or agent (CallerLookup), that of
	// the program that makes Temporal namespaces (capabilities-temporal.cue),
	// that of the program that runs the projects' workers (the same file),
	// that of the one that opens the hosts outside the cluster
	// (outside-hosts-network.cue), that of the one that holds the callers
	// of projects (project-access.cue), that of the one that signs the images
	// of production (image-signer.cue), that of the one that says why a budget
	// refuses (ModelBudgets), and that of the one that backs up the PostgreSQL
	// servers of production projects (project-backups.cue).
	let Connect = repositories
	let Kits = Capabilities.projects
	let Namespaces = Capabilities.temporal
	let Hosts = Capabilities.hosts
	let Access = Capabilities.access
	let Signer = Capabilities.signer
	let Saved = Capabilities.backups
	registry: {
		rendered: enabled && Quay.enabled
		org:      "capabilities"
		repositories: {
			worker:       "capabilities-worker"
			controller:   "capabilities-controller"
			repositories: "capabilities-repositories"
			reader:       "telemetry-reader"
			// The program that puts in place what a capability needs in each
			// project that uses it (capability-kits.cue).
			projects: "capabilities-projects"
			// The program that says which app or agent is behind an actor's token.
			callers: "caller-lookup"
			// The program that makes the Temporal namespace of a project
			// (capabilities-temporal.cue).
			temporal: "capabilities-temporal"
			// The program that runs the Temporal workers of the projects.
			temporalWorkers: "capabilities-temporal-workers"
			// The program that opens the hosts that a project may use for its pods
			// (outside-hosts-network.cue).
			hosts: "capabilities-hosts"
			// The program that writes the platform team's rules on who may call a project.
			// Nothing runs it yet.
			access: "capabilities-access"
			// The program that stands before the count of the projects' daily budgets for
			// models, and gives the words of a refusal.
			budgets: "model-budgets"
			// The program that holds who may call a project, and from where
			// (project-access.cue).
			access: "capabilities-access"
			// The program that checks the images of production and signs them
			// (image-signer.cue).
			signer: "capabilities-signer"
			// The program that backs up the servers of production projects
			// (project-backups.cue).
			backups: "capabilities-backups"
		}
		pushSecret: "\(org)-push"
		pullSecret: "\(org)-pull"
		pulls: {
			if rendered && Temporal.system && Takes["temporal-worker-controller"] {
				worker: Temporal.previews.name
			}
			if rendered && controller.enabled {
				"controller": controller.namespace
			}
			if rendered && Connect.enabled {
				"repositories": Connect.namespace
			}
			if rendered && TelemetryReader.enabled {
				reader: TelemetryReader.namespace
			}
			if rendered && Kits.enabled {
				"projects": Kits.namespace
			}
			if rendered && CallerLookup.enabled {
				callers: CallerLookup.namespace
			}
			if rendered && ModelBudgets.enabled {
				budgets: ModelBudgets.namespace
			}
			if rendered && Namespaces.enabled {
				temporal:        Namespaces.namespace
				temporalWorkers: Namespaces.workers.namespace
			}
			if rendered && Access.enabled {
				"access": Access.namespace
			}
			if rendered && Saved.enabled {
				backups: Saved.namespace
			}
			if rendered && Hosts.enabled {
				"hosts": Hosts.namespace
			}
			if rendered && Signer.enabled {
				"signer": Signer.namespace
			}
		}
	}

	// worker is the Temporal worker, capabilities-worker, whose WorkerDeployment
	// the component renders in its namespace once the pin names its image. It
	// needs the system instance (clusters.cue).
	if enabled {
		if Cluster.pins.capabilities.worker != _|_ {
			let W = Cluster.pins.capabilities.worker
			worker: {
				name:     "capabilities-worker"
				temporal: Temporal.previews
				image:    "\(Quay.host)/\(registry.org)/\(registry.repositories.worker):\(W.version)@\(W.digest)"
			}
		}
	}

	// controller is capabilities-controller, which makes a Workload real as one
	// Agent Substrate actor, where the pin names its image
	// (run-a-workload-on-agent-substrate). It has an identity of its own in
	// Kubernetes and at Substrate, apart from holos-api's, since holos-api's
	// layers and stacks, which it takes the place of, are removed later.
	//
	//   - namespace: its own, the component's name, which no project may take.
	//     The Services by which a project's workloads name one another are there
	//     too.
	//   - principal and spiffeID: how Substrate's API and its router know it.
	//     Each claim in atespaces names principal as an editor of its atespace
	//     (components/project), and the router's allowed list has spiffeID
	//     (components/substrate).
	//   - It reads how a workload connects to the kinds of others, such as
	//     CloudNativePG's Cluster, from the entries of the platform's map that say
	//     it (Provides, components/provides.cue), as a file that the component
	//     makes, with the right to get those kinds.
	//   - logs: the workloads' logs, an API of the cluster that the API server
	//     passes on (an APIService), so a member reads them with their own
	//     rights in the project, and the certificate it serves
	//     (PrivateCA.requesters).
	let Enabled = enabled
	let Registry = registry
	controller: {
		enabled: [if Enabled {Cluster.pins.capabilities.controller != _|_}, false][0]

		name:      "capabilities-controller"
		namespace: "capabilities"
		principal: "user:system:serviceaccount:\(namespace):\(name)"
		spiffeID:  "spiffe://\(Substrate.trustDomain)/ns/\(namespace)/sa/\(name)"

		// projectRole is the ClusterRole of holos-run/capabilities that reads
		// and writes the Secrets a workload uses, bound to the controller in the
		// namespace of each claim in atespaces and nowhere else.
		projectRole: "\(name)-project"

		logs: {
			group:       "logs.\(Capabilities.group)"
			version:     "v1alpha1"
			service:     "\(name)-logs"
			certificate: service
			dnsNames: [
				"\(service).\(namespace).svc",
				"\(service).\(namespace).svc.\(Cluster.network.dnsDomain)",
			]
		}

		if enabled {
			let C = Cluster.pins.capabilities.controller
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.controller):\(C.version)@\(C.digest)"
		}
	}

	// previews make a running copy of an app for each pull request of a
	// repository (the-preview-workflow-for-a-small-app): the worker, on the
	// system instance of Temporal, runs a workflow for each Preview, which makes
	// Workloads and nothing else. It is on where the cluster names temporal as the
	// provider of pull-request-previews.
	//
	//   - The cluster takes no request from GitHub. The worker asks GitHub for the
	//     pull requests each minute.
	//   - serviceAccount: the worker's identity in Kubernetes, in its own
	//     namespace. role lets it find the sources, on the whole cluster, and
	//     projectRole lets it make previews and workloads, in the namespace of
	//     each project in projects and nowhere else (components/project). It holds
	//     no right to a Secret of a project.
	//   - token: a token of the App's installation, for the repositories of the
	//     sources alone. It is minted in the platform's management namespace from
	//     appSecret, which the platform's owner makes by hand with the keys appId,
	//     installationId and privateKey, every refresh. A scoped store copies it
	//     into the worker's namespace every copyRefresh. It lives an hour, so the
	//     copy is always good. The key never leaves the management namespace.
	//   - sources: the PreviewSource objects, by project and name. A name is there once
	//     on a cluster.
	previews: {
		enabled: [if Enabled for ID, O in Cluster.capabilities.offered if ID == "pull-request-previews" {O.provider == "temporal"}, false][0]

		serviceAccount: "capabilities-worker"
		role:           "capabilities-worker"
		projectRole:    "\(role)-project"

		projects: [string]: true
		if enabled {
			// A cluster without the pin of the worker or without the provider of the
			// workloads has nothing that could run a preview.
			namespace:  Temporal.previews.name
			_workloads: Cluster.capabilities.offered.workloads.provider & "agent-substrate"

			sources: Cluster.capabilities.previews.projects
			// No two projects have a source of one name, since the rendered file of
			// an object has its name and not its namespace.
			_projectOf: {for P, S in sources for N, _ in S {(N): P}}
			for P, _ in sources {
				projects: (P): true
			}

			app: Cluster.capabilities.previews.app
			bot: "\(app)[bot]"
			token: {
				appSecret:   "\(app)-github-app"
				minted:      "\(app)-github-token"
				secret:      "\(app)-github"
				store:       secret
				key:         "token"
				dir:         "/var/run/capabilities/github"
				refresh:     "30m"
				copyRefresh: "5m"
				permissions: {
					contents:      "read"
					metadata:      "read"
					pull_requests: "write"
				}
				// An installation is of one owner, so every source has it.
				let Repos = [for _, S in sources for _, V in S {strings.Split(strings.TrimPrefix(V.repository, "https://github.com/"), "/")}]
				for R in Repos {
					owner: R[0]
				}
				repositories: list.SortStrings([for N, _ in {for R in Repos {(R[1]): true}} {N}])
			}
		}
	}

	// repositories is capabilities-repositories, by which an owner of a project
	// connects a repository with a PreviewRepository, and no change in Git
	// (connect-a-repository-from-the-console), where the pin names its image.
	//
	//   - It makes the PreviewSource, once the owner has shown at GitHub that they
	//     administer the repository. No role of a project can write a source, or the
	//     status that says who signed in.
	//   - host is its page. The person signs in there twice: to the platform, with
	//     client, a confidential Keycloak client, and to GitHub, with the App's.
	//   - app holds the App's private key, in PEM, and clientSecret the App's client
	//     secret. Both are copies of Secrets in the platform's management namespace,
	//     which its owner makes by hand: the App's own (previews.token.appSecret) and
	//     one with the key client-secret.
	//   - namespace is its own, so that no other program of the platform can read
	//     the key there. The project names are apart from it (Projects.reserved).
	//   - tokens is a Secret in the worker's namespace, with a token for each
	//     connected repository, which can reach that one alone. The program may read and
	//     write that Secret and no other there. Git makes it empty, and Argo CD leaves
	//     its data alone (registry.cue).
	//   - The worker's role in the project comes with the source. The program may
	//     bind that one role and no other.
	//   - settings are the limits, from clusters.cue (previews: connect). projects are
	//     those that have the URLs a preview needs: they may use previews and
	//     workloads, and are claims (atespaces).
	//   - sync gives Argo CD the repositories that a project connected
	//     (ProjectRoot.git), on a cluster with console projects. The program writes
	//     their exact addresses into the project's AppProject, and for each a Secret
	//     with a token that reads that repository alone and lives for an hour, which
	//     Argo CD uses for that AppProject alone. A cluster that names no project
	//     repository still has it, with an empty list, so that what was there goes
	//     away. claims are the projects whose AppProject the program makes itself.
	//     sync.guard is the policy that holds it to those objects: it may write
	//     Secrets in Argo CD's namespace, and read none.
	repositories: {
		enabled: [if Enabled if previews.enabled {Cluster.pins.capabilities.repositories != _|_}, false][0]

		name:      "capabilities-repositories"
		namespace: name
		host:      "repositories.\(IngressGateway.domain)"
		url:       "https://\(host)"
		client: {
			id:       name
			callback: "\(url)/oauth2/callback"
			lifespan: "5m"
			secret:   "\(name)-client"
			key:      "client-secret"
			dir:      "/var/run/capabilities/client"
		}
		sessionKeys: {
			name: "\(repositories.name)-session-keys"
			keys: ["current", "previous"]
			dir: "/var/run/capabilities/session-keys"
		}
		sync: {
			enabled:      repositories.enabled && ProjectRoot.enabled
			namespace:    ArgoCD.namespace
			guard:        "\(name)-sync"
			role:         "\(name)-sync"
			secretPrefix: "project-repository-"
			claims: list.SortStrings([for NAME, _ in clusterProjects[Cluster.name] {NAME}])
		}
		tokens: {
			name:      "capabilities-repository-tokens"
			namespace: Temporal.previews.name
			// dir is where the worker reads them.
			dir: "/var/run/capabilities/github-tokens"
		}

		if enabled {
			let R = Cluster.pins.capabilities.repositories
			image: "\(Quay.host)/\(Registry.org)/\(Registry.repositories.repositories):\(R.version)@\(R.digest)"

			app: {
				slug:         previews.app
				clientID:     Cluster.capabilities.previews.connect.clientID
				store:        "github-app"
				appSecret:    previews.token.appSecret
				keyName:      "privateKey"
				oauthSecret:  "\(slug)-github-oauth"
				oauthKeyName: "client-secret"
				dir:          "/var/run/capabilities/github-app"
			}

			settings: {
				for K, V in Cluster.capabilities.previews.connect if K != "clientID" {(K): V}
				"projects": [for NAME, _ in atespaces if _mayPreview[NAME] != _|_ {NAME}]
				if sync.enabled {
					"sync": {
						"repositories": ProjectRoot.git.repositories
						claims:         repositories.sync.claims
						kinds:          ProjectRoot.git.whitelist
					}
				}
			}
			_mayPreview: {
				let O = Cluster.capabilities.offered["pull-request-previews"]
				for NAME, _ in clusterProjects[Cluster.name]
				if O.access != "Limited" || list.Contains([if O.access == "Limited" for P in O.projects {P}], NAME) {
					(NAME): true
				}
			}
		}
	}

	// data are the servers of the databases and the caches, where the cluster names
	// in-cluster as the provider of the capability (database-and-cache). Each
	// Database and each Cache has one of its own, an ordinary pod in the project's
	// namespace that does not sleep, with no backup.
	//
	//   - The controller writes an object of kind beside each, in a group apart from
	//     the contract's, and copies its state and its connections back. A KRO
	//     definition of the component expands it: a CloudNativePG Cluster or a
	//     Valkey StatefulSet, with a certificate authority, the logins and a volume.
	//     KRO makes the CRD of each kind that a definition names, so the contract's
	//     own kind cannot be one: its checks would go.
	//   - An object's name, and so the name of all that its definition makes, is
	//     prefix and 16 digits of a hash of the project and the name (hashPattern),
	//     so none is on the cluster twice. The certificate rules hold a request to
	//     that shape.
	//   - egressPrincipal is Substrate's egress gateway in the mesh. A server takes
	//     connections from it and from its own namespace. It carries the actors of
	//     every project, so it is not what keeps one project's out of another's: the
	//     controller opens a way to a server for a workload of the same project
	//     alone, and the server asks for a login over TLS.
	//   - projects are the claims whose namespaces may have one.
	//   - guard and kindsGuard are the policies that hold what KRO writes for them
	//     (KRO.guard).
	data: {
		let Provided = {
			for ID in ["databases", "caches"] {
				(ID): [if Enabled if Cluster.capabilities.offered[ID] != _|_ {Cluster.capabilities.offered[ID].provider == "in-cluster"}, false][0]
			}
		}
		enabled:     Provided.databases || Provided.caches
		group:       "data.\(Capabilities.group)"
		version:     "v1alpha1"
		hashPattern: "[0-9a-f]{16}"
		guard:       "\(KRO.release)-capabilities-guard"
		kindsGuard:  "\(KRO.release)-capabilities-kinds-guard"

		egressPrincipal: ProjectCallers.egress.principal

		postgres: {
			enabled:    Provided.databases
			kind:       "PostgresDatabase"
			plural:     "postgresdatabases"
			definition: "capabilities-postgres-database"
			prefix:     "db-"
			port:       5432
			database:   "app"
			// admin owns the database and writer reads and writes its data. Neither
			// is the server's superuser.
			logins: ["admin", "writer"]
			if enabled {
				image:        "ghcr.io/cloudnative-pg/postgresql:\(Cluster.pins.capabilities.postgresql)"
				majorVersion: strings.Split(Cluster.pins.capabilities.postgresql, ".")[0]
			}
		}
		valkey: {
			enabled:    Provided.caches
			kind:       "ValkeyCache"
			plural:     "valkeycaches"
			definition: "capabilities-valkey-cache"
			prefix:     "kv-"
			port:       6379
			logins: ["default"]
			// The valkey user of the alpine image.
			uid: 999
			if enabled {
				image: "docker.io/valkey/valkey:\(Cluster.pins.capabilities.valkey.version)@\(Cluster.pins.capabilities.valkey.digest)"
			}
		}

		kinds: [for X in [postgres, valkey] if X.enabled {X.kind}]
		crds: [for X in [postgres, valkey] if X.enabled {"\(X.plural).\(group)"}]

		projects: {
			for ID, On in Provided if On {
				let O = Cluster.capabilities.offered[ID]
				for NAME, _ in clusterProjects[Cluster.name]
				if O.access != "Limited" || list.Contains([if O.access == "Limited" for P in O.projects {P}], NAME) {
					(NAME): true
				}
			}
		}
	}

	// buckets is the store of each project's buckets, where the cluster names
	// in-cluster as the provider of the capability (bucket): one RustFS, which the
	// controller runs as the actor capability-buckets in the project's atespace,
	// with a user for each Bucket.
	//
	//   - size is the room of all the buckets of a project, which the store holds
	//     in memory.
	//   - The root key of each store is a Secret in the controller's own namespace.
	buckets: {
		enabled: [if Enabled if Cluster.capabilities.offered.buckets != _|_ {Cluster.capabilities.offered.buckets.provider == "in-cluster"}, false][0]
		if enabled {
			let P = Cluster.pins.capabilities.rustfs
			image: "docker.io/rustfs/rustfs:\(P.version)@\(P.digest)"
			size:  Cluster.capabilities.limits.bucketStore.size
		}
	}

	// search are the search indexes, where the cluster names in-cluster as the
	// provider of the capability (searchindex): each is an OpenSearch of its own,
	// which the controller runs as the actor capability-search-<name> in the
	// project's atespace.
	//
	//   - It takes 4Gi of memory beside its size, and must run on gVisor.
	//   - The logins of each are a Secret in the controller's own namespace.
	search: {
		enabled: [if Enabled if Cluster.capabilities.offered["search-indexes"] != _|_ {Cluster.capabilities.offered["search-indexes"].provider == "in-cluster"}, false][0]
		if enabled {
			let P = Cluster.pins.capabilities.opensearch
			image: "docker.io/opensearchproject/opensearch:\(P.version)@\(P.digest)"
		}
	}

	// modelAccess is the use of the model providers, where the cluster names
	// agentgateway as the provider of the capability (modelaccess-with-agentgateway).
	// The gateway holds the keys (AgentGateway, components/agentgateway.cue). access
	// is what the controller reads: the gateway's host, and the models of each project
	// by provider. The gateway holds the same list, and refuses a project that is
	// not on it whatever the controller says.
	modelAccess: {
		enabled: [if Enabled if Cluster.capabilities.offered["model-access"] != _|_ {Cluster.capabilities.offered["model-access"].provider == "agentgateway"}, false][0]
		if enabled {
			access: {
				host: AgentGateway.host
				providers: {
					for P in Cluster.capabilities.limits.modelAccess.modelProviders {
						(P): projects: Cluster.capabilities.models.providers[P].projects
					}
				}
			}
		}
	}

	// atespaces are the claims in which the controller makes actors, by name:
	// those that the cluster offers workloads to, or buckets or search indexes where
	// it makes them. Take a project off the list after what it has of these is
	// deleted, since the controller can no longer reach their actors then. Where one
	// of them is open or withdrawn it is every claim, since a withdrawn capability
	// keeps what runs.
	atespaces: {
		if controller.enabled {
			for O in [Cluster.capabilities.offered.workloads, if buckets.enabled {Cluster.capabilities.offered.buckets}, if search.enabled {Cluster.capabilities.offered["search-indexes"]}]
			for NAME, _ in clusterProjects[Cluster.name]
			if O.access != "Limited" || list.Contains([if O.access == "Limited" for P in O.projects {P}], NAME) {
				(NAME): true
			}
		}
	}

	// urls are the URLs of the workloads, https://<workload>.<project>.<zone>,
	// which only a member of the project can open, after they sign in
	// (a-url-behind-sign-in-for-a-workload). The controller's gate answers every
	// host of the zone. It is a copy of holos-api's, which is for the static
	// sites (HolosAPI.gate), and shares nothing with it, so a sign-in at one is no
	// sign-in at the other:
	//
	//   - zone: a zone of its own, whose label is reserved on every cluster
	//     (Projects.reserved).
	//   - signin: the zone's sign-in host, with a listener and a certificate of
	//     its own on the ingress Gateway (components/ingress-gateway). Its
	//     callback is the client's one redirect URI, since Keycloak takes no
	//     wildcard in a redirect URI's host.
	//   - client: a confidential Keycloak client, whose access token holds the
	//     person's groups and lives lifespan. The gate then asks Keycloak again,
	//     so lifespan is the longest that a role which was taken away still opens
	//     a URL.
	//   - secret: the client's, which holos-controller writes. sessionKeys: a
	//     Secret that the platform generates once, whose key current seals and
	//     opens the sessions, and previous only opens them.
	//   - #Project: a project's part of the zone, on each claim in atespaces.
	//
	// Only one gate may wake and suspend an actor, or one would suspend what the
	// other's person uses. So the zones and the actors of the two are disjoint:
	// this gate reaches the actors in shim.hosts alone, and holos-api's those in
	// HolosAPI.shim.hosts.
	urls: {
		enabled: controller.enabled

		service: "capabilities-gate"
		zone: {
			label:  "workloads"
			domain: "\(label).\(IngressGateway.domain)"
		}
		signin: {
			label:       "signin"
			host:        "\(label).\(zone.domain)"
			callback:    "https://\(host)/oauth2/callback"
			listener:    IngressGateway.listeners.workloads
			certificate: "\(listener)-signin"
		}
		client:   "capabilities-gate"
		lifespan: "5m"
		secret: {
			name: "capabilities-gate-client"
			key:  "client-secret"
			dir:  "/var/run/capabilities/gate-client"
		}
		sessionKeys: {
			name: "capabilities-gate-session-keys"
			keys: ["current", "previous"]
			dir: "/var/run/capabilities/gate-session-keys"
		}

		let Domain = zone.domain
		let Service = service
		#Project: IngressGateway.#ProjectZone & {
			listener: "name": IngressGateway.listeners.workloads
			domain:    Domain
			namespace: controller.namespace
			service:   Service
		}
		allowedRoutes: (IngressGateway.#RoutesOf & {namespace: controller.namespace}).out
	}

	// shim is what keeps Substrate's shim off the controller's actors, as
	// HolosAPI.shim does for holos-api's: a workload trusts the identity
	// headers that its sign-in sets, and the shim would carry any that a caller
	// wrote. Every actor that the controller makes has one of the prefixes: a
	// workload's own, or that of a store of the platform's (buckets, search).
	// policy is a DENY on the shim's Gateway of every host with them, in any
	// atespace, and the rule of each claim in atespaces names them as notHosts.
	shim: {
		hosts: ["workload-*", "capability-*"]
		policy: "capabilities-actors-deny"
	}

	if enabled {
		// config is the commit of holos-run/capabilities whose config/ the
		// component vendors.
		config: Cluster.pins.capabilities.config

		// offered are the parts of each Capability's spec that are the cluster's.
		// The component adds the parts that are the same on every cluster, from
		// the capability's definition.
		offered: {
			for ID, O in Cluster.capabilities.offered {
				(ID): {
					for K, V in (#CapabilitySpecOf & {in: O}).out if K != "provider" {(K): V}
				}
			}
		}
		limits:         Cluster.capabilities.limits
		models:         Cluster.capabilities.models

		// programPaths is what the gate and the platform broker read of the paths that
		// programs call (#ProgramPaths): the broker what no owner can approve, and the
		// gate all of it. The two read the same text.
		programPaths: {
			let P = Cluster.capabilities.programPaths
			kinds: ["Workload"]
			issuers: [for URL in P.issuers {url: URL}]
			allow:     P.allow
			deny:      P.deny
			addresses: P.addresses
		}
	}

	// forms are the plural names of the kinds that a person can make or change
	// with a form of the console, by the ID of a capability that the cluster
	// offers. The forms themselves are in the private definitions, and the
	// component refuses a list here that is not theirs. The authenticator gives
	// the console's forms the kinds that are here
	// (PlatformAuthenticator.formChanges.kinds). A workload has no form, since a
	// form cannot fill in its containers. A preview has none, since each pull
	// request gets one by itself: the form of pull-request-previews connects a
	// repository, where the cluster runs the program for it (repositories).
	forms: {
		if enabled {
			let Kinds = {
				databases:        "databases"
				caches:           "caches"
				buckets:          "buckets"
				"search-indexes": "searchindexes"
				"model-access":   "modelaccesses"
				temporal:         "temporalnamespaces"
			}
			for ID, K in Kinds if Cluster.capabilities.offered[ID] != _|_ {(ID): K}
			if repositories.enabled {"pull-request-previews": "previewrepositories"}
		}
	}

	// deletes are the kinds whose objects a person can delete in the console, by
	// the ID of a capability that the cluster offers: every kind that its list
	// shows there. The lists themselves are in the private definitions, and the
	// component refuses kinds here that are not theirs. The authenticator gives
	// the console's deletes these kinds
	// (PlatformAuthenticator.formChanges.deletes). ownerOnly is a kind that an
	// editor has no right to write.
	deletes: {
		if enabled {
			let Kinds = {
				workloads: workloads:            false
				databases: databases:            false
				caches: caches:                  false
				buckets: buckets:                false
				"search-indexes": searchindexes: false
				"model-access": modelaccesses:   false
				temporal: temporalnamespaces:    true
				"pull-request-previews": {previews: false, previewrepositories: true}
			}
			for ID, KS in Kinds if Cluster.capabilities.offered[ID] != _|_ {
				(ID): list.Concat([
					[for R, O in KS {"group": group, resource: R, ownerOnly: O}],
					[if Capabilities.handover[ID] != _|_ for H in Capabilities.handover[ID] {group: H.group, resource: H.resource, ownerOnly: false}],
				])
			}
		}
	}
}

// The entry of the databases and the caches in KRO's guard (Capabilities.data):
// the capabilities component renders the guard of their children, which are in the
// namespace of a project, so KRO's child guard leaves them to it. It is no
// deployment provider's, so KRO.guarded names it.
if Capabilities.data.enabled {
	KRO: guard: capabilities: {
		component:   "capabilities"
		policy:      Capabilities.data.guard
		kindsPolicy: Capabilities.data.kindsGuard
		group:       Capabilities.data.group
		kinds:       Capabilities.data.kinds
		platformResources: []
		crds: Capabilities.data.crds
		// What the definitions write of the kinds that belong to others
		// (KRO.ownedChildren).
		holds: {
			"": ["serviceaccounts", if Capabilities.data.valkey.enabled {"persistentvolumeclaims"}]
			if Capabilities.data.valkey.enabled {apps: ["statefulsets"]}
			if ProjectRoot.sites.enabled {"cert-manager.io": ["certificates"]}
			if ProjectRoot.enabled {"security.istio.io": ["authorizationpolicies"]}
		}
	}
}
