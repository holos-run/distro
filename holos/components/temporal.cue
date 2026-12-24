package holos

import (
	"list"
	"strings"
)

// Temporals are the Temporal servers a cluster can run (the Temporal and
// Temporal_And_Events planning projects), by instance, and Temporal the one of
// the cluster's temporal component (#Cluster.temporal). Each is temporalio's
// temporal chart and its own CloudNativePG cluster in its own namespace, with
// Keycloak as the issuer of the tokens it accepts, but on the two instances for
// projects (below). The temporal component renders it, with its web UI,
// its two Keycloak clients and its two routes, and the Temporal namespace of
// each claim that opts in (claims); the project component renders the rest of
// a claim's opt-in from #Claim, and the later worker controller reads its
// names here.
//
// Temporal's default Authorizer and ClaimMapper check a token's signature
// against the realm's JWKS and its aud against authorization.audience, and
// read the permissions claim, a list of <namespace>:<role> entries. The
// realm puts each user's groups' temporal-permissions attribute in that claim
// (each Client's userAttributeClaims); a GroupAttribute adds one value to
// a group's attribute, as the component does for the platform's owners and
// the project component does for a claim's role groups and its workers.
// Both clients put the attribute in that claim, and temporal in aud, of the
// access token alone: an ID token, such as kubectl's, names its own client in
// aud and is refused.
//
// The temporal component's instance is one of two (#Cluster.temporal,
// clusters.cue). shared, the default, serves the claims that opt in and the
// platform's workers. system is the platform's own: it has no claim, and nobody but the platform's owners and its workers holds a permission
// on it, so its frontend refuses every call of a claim's people, and the web UI
// shows them nothing.
//
// Two more stand beside it on a cluster that names their components,
// temporal-test and temporal-production: one for the projects that are not
// marked as production, and one for those that are. They are servers of their
// own, so an upgrade or an overload of the one does not reach the other, and
// each has a pin of its own. They accept tokens of more issuers than Keycloak
// (authorization.issuers), and their databases are backed up (database.backup).
// No project has a namespace on them yet.
//
// An instance's name, id, is in its namespace, its hosts, its clients, the
// audience its tokens carry and the attribute its permissions are read from, so
// a token for one is refused by the others.
//
// To bump one, set its pin, pins.temporal (pins.temporalTest and
// pins.temporalProduction for the two), to the chart's version, its
// appVersion, the UI's release that the chart's web.image.tag names, the
// three images' index digests at their tags and the database's tag, re-read the chart's values.yaml and templates against the component's
// values and patches, and re-render: holos pulls the chart by version into
// the component's vendor/ cache, which is committed. The schema Job's name
// follows the chart's version and the schema settings, so it runs again.
//
// The server's image is the distro's build of upstream's,
// ghcr.io/holos-run/temporal-server (docs/forks.md, Images): upstream's
// server with a member authorizer that lets a claim's members open the web
// UI. images.server names it and tags it with the pin's server field,
// <version>-holos.<n>, and its digest; the admin tools and the UI stay
// upstream's, tagged with version and ui.
Temporal: Temporals[Cluster.temporal.instance]

Temporals: {
	(Cluster.temporal.instance): _
	test:                        _
	production:                  _
}

Temporals: [INSTANCE=string]: {
	instance: "shared" | "system" | "test" | "production"
	instance: INSTANCE

	// system is whether this is the system instance, projects whether it is
	// one of the two beside it, and id the instance's name, which the rest is
	// named after. The system instance's is also what
	// Temporal calls the namespace of its own workflows (systemNamespace),
	// which no claim may be named, so its Kubernetes namespace is no claim's.
	system:   instance == "system"
	projects: instance == "test" || instance == "production"
	id: [if instance == "shared" {"temporal"}, "temporal-\(instance)"][0]

	// component is the registry entry that renders the instance, and taken
	// whether this cluster names it.
	component: [if projects {id}, "temporal"][0]
	taken: Takes[component]

	// version is the server's release, the chart's appVersion, which is the
	// admin tools' tag too.
	version?: string

	let Release = release
	chart: {
		name:     "temporal"
		version?: string
		release:  Release
		repository: {
			name: "temporal"
			url:  "https://go.temporal.io/helm-charts"
		}
	}

	// images are the server, the distro's build, and the upstream admin
	// tools and web UI, by index digest. Only the server is rebuilt, for its
	// authorizer; what Temporal needs of the platform, the private root, each
	// pod mounts. The web UI's version is the pin's own, not the chart's
	// web.image.tag.
	images: {
		server: {
			repository: "ghcr.io/holos-run/temporal-server"
			tag?:       string
		}
		adminTools: {
			repository: "docker.io/temporalio/admin-tools"
			tag?:       string
		}
		ui: {
			repository: "docker.io/temporalio/ui"
			tag?:       string
		}
	}

	// namespace holds the server, its database and its admin tools, in the
	// mesh. release is the Helm release, which the chart names everything
	// after: temporal-<service>.
	namespace: id
	release:   id

	// services are the server's services, each a Deployment of its own. The
	// internal frontend serves the server's own worker service and the
	// platform's admin calls, with no Authorizer (internalFrontend).
	services: ["frontend", "internal-frontend", "history", "matching", "worker"]

	// serviceAccounts are the ServiceAccounts of the server's services, of
	// the web UI, of the admin tools, of the schema Job and of the namespace
	// Job, each the mesh identity its pods carry. The
	// internal frontend's policy admits them by it.
	serviceAccounts: {
		for S in services {(S): "\(release)-\(S)"}
		web:        "\(release)-web"
		admintools: "\(release)-admintools"
		schema:     "\(release)-schema"
		namespaces: "\(release)-namespaces"
	}

	// frontend is the public frontend's Service, its gRPC port and its HTTP
	// API port, on both of which every call's token is checked, and host its
	// public name, <id>-grpc.<ingressDomain>, where a GRPCRoute on the
	// ingress gateway's HTTPS listener sends gRPC to port: the address the
	// temporal CLI and a worker outside the cluster dial on 443, with TLS
	// and a token.
	frontend: {
		service:  "\(release)-frontend"
		port:     7233
		httpPort: 7243
		address:  "\(service).\(namespace).svc:\(port)"
		if taken {
			host: IngressGateway.hosts["\(id)-grpc"]
		}
	}

	// web is the web UI, temporalio/ui's server, at <id>.<ingressDomain>
	// behind the gateway, on its plain HTTP port. It signs a person in
	// through the confidential client clients.web, does the code exchange
	// itself, and sends the person's access token to the frontend with every
	// call. callback is the path its OIDC callback serves (ui-server's
	// server/route/auth.go), and secret the Secret in this namespace the
	// platform controller delivers the client's secret to.
	web: {
		service: "\(release)-web"
		port:    8080
		if taken {
			host:     IngressGateway.hosts[id]
			url:      "https://\(host)"
			callback: "\(url)/auth/sso/callback"
		}
		secret: {
			name: "\(clients.web)-oidc"
			key:  "client-secret"
		}
	}

	// clients are the realm's two clients for Temporal, platform controller
	// Clients in this namespace: cli, the temporal CLI's, public, from which
	// a person gets an access token with kubectl oidc-login, and web, the
	// UI's, confidential. Each puts authorization.audience in the access
	// token's aud, and the group attribute in its permissions claim.
	clients: {
		cli: id
		web: "\(id)-ui"
	}

	// internalFrontend is the internal frontend's Service and gRPC port. It
	// gives admin to every call, with no Authorizer, so the mesh admits to
	// it only the server's own services, the namespace Job and the admin
	// tools (components/temporal).
	internalFrontend: {
		service: "\(release)-internal-frontend"
		port:    7236
		address: "\(service).\(namespace).svc:\(port)"
	}

	// database is the CloudNativePG cluster, its read-write Service, and the
	// two databases Temporal keeps: the default store, which initdb creates,
	// and the advanced visibility store, a Database beside it. owner is the
	// user Temporal connects as, whose password is the Secret named for the
	// cluster.
	//
	// The database of an instance for projects has a number, its generation
	// (#Cluster.temporal.databases), which a restore raises: the next one is a
	// new cluster with a name of its own, and both databases in it, made from the
	// backup of an older one. The password's Secret stays the same. backup is
	// that backup, on a cluster that takes barman-cloud.
	database: {
		let D = [if projects {Cluster.temporal.databases[instance]}, {volumeSize: "10Gi", generation: 1, retentionDays: 1}][0]
		let NAMED = {
			generation: int
			let Base = "\(release)-db"
			out: [if generation > 1 {"\(Base)-\(generation)"}, Base][0]
		}
		cluster:    (NAMED & {generation: D.generation}).out
		secret:     "\(release)-db"
		generation: D.generation
		volumeSize: D.volumeSize
		backup: {
			enabled:       projects && Backups.enabled
			bucket:        "\(id)-backups"
			store:         "\(release)-db"
			retentionDays: D.retentionDays
			restore: *null | {cluster: string, moment?: string}
			if D.restore != _|_ {
				restore: {
					cluster: (NAMED & {generation: D.restore.generation}).out
					if D.restore.moment != _|_ {moment: D.restore.moment}
				}
			}
		}
		host:        "\(cluster)-rw"
		port:        5432
		owner:       "temporal"
		default:     "temporal"
		visibility:  "temporal_visibility"
		postgresql?: string
	}

	// authorization is what the server checks a token against: the realm's
	// signing keys, at the issuer's public URL, which pods and the laptop
	// resolve alike to the ingress gateway (Keycloak.url), the audience a
	// token must carry, and the claim Temporal reads its permissions from.
	// attribute is the group attribute the realm maps into that claim, and
	// systemNamespace the name Temporal gives its system role's entries.
	authorization: {
		jwks:             "\(Keycloak.issuer)/protocol/openid-connect/certs"
		audience:         id
		permissionsClaim: "permissions"
		attribute:        "\(id)-permissions"
		systemNamespace:  "temporal-system"

		// issuers are the issuers whose tokens the frontend accepts, on an
		// instance for projects, each with where its keys are, which the
		// distro's server checks a token against by its iss
		// (images/temporal-server/issuers.go). Elsewhere there are none, and
		// the server takes every key at jwks for the realm's.
		//
		//   - permissions: Keycloak, for people, whose roles are in the
		//     permissions claim, as on every instance.
		//   - kubernetes: the API server, for workers: the ServiceAccount
		//     temporal-worker of a namespace holds the worker and write roles
		//     on the Temporal namespace of that name, and no other account
		//     holds one. The API server gives its keys only to a caller that
		//     is signed in, so the frontend's pod shows its own token.
		//   - actor: Agent Substrate, for apps: an actor holds the write role
		//     on the Temporal namespace named for its atespace. To the server,
		//     write includes all that worker allows, so an app could also poll
		//     its project's task queues.
		//
		// keysDir is where the component mounts that token and the roots. The
		// realm names none: its certificate is a public one on some clusters
		// and the private root's on others, and the server trusts both
		// (SSL_CERT_DIR, components/temporal).
		keysDir: "/var/run/holos/token-issuers"
		issuers: [...{
			issuer:     string
			kind:       "permissions" | "kubernetes" | "actor"
			"jwks":     string
			tokenFile?: string
			caFile?:    string
		}]
		issuers: [
			if projects {
				issuer: Keycloak.issuer
				kind:   "permissions"
				"jwks": jwks
			},
			if projects {
				issuer:    Cluster.serviceAccountIssuer
				kind:      "kubernetes"
				"jwks":    "https://kubernetes.default.svc/openid/v1/jwks"
				tokenFile: "\(keysDir)/kubernetes/token"
				caFile:    "\(keysDir)/kubernetes/ca.crt"
			},
			if projects if Takes.substrate {
				issuer: Substrate.issuer
				kind:   "actor"
				"jwks": "\(Substrate.issuer)/openid/v1/jwks"
				caFile: "\(keysDir)/substrate/ca.pem"
			},
		]
	}

	// owners is the permission the platform's owners hold, Temporal's system
	// read role, on Keycloak.groups.owners.
	owners: permission: "\(authorization.systemNamespace):read"

	// claims are the claims on this cluster that opt in to Temporal
	// (#Project.temporal), sorted, each a Temporal namespace of its own name,
	// which the namespace Job makes (components/temporal). claimTemporal
	// (collections.cue) refuses a claim that opts in on a cluster without
	// temporal, or with the system instance, so on such a cluster this list is
	// read by nothing that renders, or empty. An instance for projects has
	// none: a claim's opt-in is for the shared one.
	claims: list.SortStrings([if !projects for NAME, C in clusterProjects[Cluster.name] if C.temporal {NAME}])

	// platform are the Temporal namespaces of the platform's own workers,
	// beside the claims': the render worker's (Promotion.worker), on a
	// cluster that takes it. Each is named for the worker's Kubernetes
	// namespace, under the <slug>- prefix no claim can take
	// (Projects.reserved), so a platform namespace and a claim's never
	// meet. Its identity is #WorkerIdentity's, as a claim's workers'.
	platform: [
		if !projects if Takes["render-worker"] {Promotion.worker.namespace},
		if system {previews.name},
	]

	// previews is the Temporal identity and namespace, a claim's in shape, of
	// the workflows that make a preview of a pull request, on the system
	// instance: the worker of holos-run/capabilities (Capabilities.worker). The
	// temporal-worker-controller component renders the Kubernetes namespace of
	// the same name, the identity and the Connection.
	previews: #Claim & {
		name: "\(Brand.slug)-previews"
		worker: group: path: "platform/previews/temporal/workers"
	}

	// namespaces are every Temporal namespace the namespace Job makes, sorted: the
	// claims' and the platform's.
	namespaces: list.SortStrings(list.Concat([claims, platform]))

	// retention is how long a namespace keeps a closed workflow's
	// history: Temporal's own default, and the chart's for its example
	// namespace. The namespace Job sets it only when it creates the
	// namespace, so a change here reaches only namespaces made after it.
	retention: "3d"

	// claim is what a claim that opts in renders (components/project), by
	// the claim's name:
	//
	//   - roles: the temporal-permissions value each role group gets, on the
	//     claim's namespace: admin for the owners, write for the editors, read
	//     for the viewers.
	//   - worker: the claim's machine identity, a confidential Client whose
	//     service account is in the group workers, which holds worker and
	//     write. Its client ID is temporal-worker-<claim>: the realm's client
	//     IDs are one namespace, and the claims' other clients are
	//     project-<claim>, which cannot
	//     begin temporal-worker-, nor can the platform's,
	//     temporal and temporal-ui. 16 characters and a name of at most 46
	//     (claimTemporal) keep it, and the Client's name, within a DNS
	//     label. secret is where the controller delivers its secret, and
	//     webhookSecret the labelled copy the token's generator reads
	//     (External Secrets' Webhook generator reads only a Secret labelled
	//     external-secrets.io/type: webhook, which the controller's is not).
	//   - token: the Secret, and its key, where an access token of the worker
	//     client is kept, fetched every refresh, and lifespan how long Keycloak
	//     lets each live. caKey is the key of the same Secret that holds the
	//     private root, copied from trust-manager's ConfigMap every refresh,
	//     where a temporal-worker-controller Connection, which takes a CA
	//     from a Secret alone, finds it.
	//   - configMap: the discovery ConfigMap in the claim's namespace, and
	//     connection the name of the temporal-worker-controller Connection
	//     there, on a cluster that takes the controller.
	#Claim: {
		name: string
		roles: {
			owner:  "\(name):admin"
			editor: "\(name):write"
			viewer: "\(name):read"
		}
		// A claim's workers take the defaults below. A platform client that
		// is not a worker, such as the render hook's (RenderWorker.hook),
		// sets its own client, group, permissions, store and token Secret,
		// so it is a second identity on the same Temporal namespace.
		worker: {
			client: string | *"temporal-worker-\(name)"
			group: {
				// path is under the claim's own groups; a platform worker
				// names its own, under /platform.
				path:     string | *"projects/\(name)/temporal/workers"
				resource: string | *"\(name)-temporal-workers"
			}
			permissions: [...string] | *["\(name):worker", "\(name):write"]
			secret: {
				name: "\(client)-oidc"
				key:  "client-secret"
			}
			webhookSecret: "\(client)-webhook"
			store:         string | *"temporal-worker"
		}
		token: {
			secret:          string | *"\(name)-temporal-token"
			key:             "token"
			refreshInterval: "5m"
			lifespan:        "15m"
			caKey:           "ca.crt" & PrivateCA.bundleKey
		}
		configMap:  "temporal"
		connection: "temporal"
		namespace:  name
		// token's aud, and the attribute its permissions come from: the
		// instance's, whose Claim this is.
		audience:         authorization.audience
		attribute:        authorization.attribute
		permissionsClaim: authorization.permissionsClaim
		if taken {
			address: "\(frontend.host):443"
			ui:      "\(web.url)/namespaces/\(name)/workflows"
		}
	}

	// requests are what the server's pods, by service, and the database
	// reserve. An instance for projects starts with what a test on marina
	// needed (Temporal_And_Events/try-on-marina-what-nobody-has-run): reserved
	// CPU, and not used CPU, is what runs out there. The limits are the same.
	requests: {
		server: [string]: {cpu: string, memory: string}
		database: {cpu: string, memory: string}
	}
	requests: [
		if projects {
			server: {
				for S in services {
					(S): {cpu: "20m", memory: [if S == "history" {"192Mi"}, "64Mi"][0]}
				}
			}
			database: {cpu: "50m", memory: "256Mi"}
		},
		{
			server: {
				for S in services {
					(S): {
						cpu: "100m"
						memory: [if S == "history" {"512Mi"}, if S == "matching" {"256Mi"}, "128Mi"][0]
					}
				}
			}
			database: {cpu: "100m", memory: "512Mi"}
		},
	][0]

	// metrics is where each service serves its metrics, which the platform's
	// Prometheus reads from an instance for projects.
	metrics: {
		enabled: projects && Monitoring.enabled
		port:    9090
	}

	// The versions, from the instance's pin, which only a cluster that names
	// its component sets (clusters.cue): elsewhere they are left open, and the
	// component renders nothing.
	let P = [
		if instance == "test" {Cluster.pins.temporalTest},
		if instance == "production" {Cluster.pins.temporalProduction},
		Cluster.pins.temporal,
	][0]
	pinned: P != _|_
	if P != _|_ {
		version: P.version
		chart: version: P.chart
		images: {
			server: tag:     "\(P.server)@\(P.digests.server)"
			adminTools: tag: "\(version)@\(P.digests.adminTools)"
			ui: tag:         "\(P.ui)@\(P.digests.ui)"
		}
		database: postgresql: "ghcr.io/cloudnative-pg/postgresql:\(P.postgresql)"
	}
}

// #WorkerIdentity is a Temporal worker's machine identity and its token, in
// the Kubernetes namespace its workers run in: a claim's, which opts in
// (components/project), or a platform worker's (Temporal.platform). claim
// is its instance's #Claim, whose name is the Temporal namespace; resources are
// the Client, its group with the worker and write roles, the membership,
// and what refreshes the token into claim.token.secret, which a worker reads.
#WorkerIdentity: {
	claim:     _
	namespace: string
	labels: {[string]: string}
	description: string

	let TC = claim
	let W = TC.worker
	let Namespace = namespace
	let Labels = labels
	let Description = description

	resources: #Resources & {
		// The machine identity: one confidential client a claim, with a
		// service account, which gets an access token for itself with
		// the client credentials grant. Full scope off and the audience
		// temporal, so the token's aud is temporal alone, and the
		// permissions claim from its service account user's groups, as
		// the temporal clients write it. Its token lives 15 minutes.
		// No redirect and no standard flow: it signs nobody in. The
		// controller generates the secret once and delivers it to
		// W.secret here, owned by the Client.
		Client: (W.client): {
			metadata: {
				namespace: Namespace
				labels:    Labels
			}
			spec: {
				clientId:            W.client
				type:                "confidential"
				description:         Description
				instanceRef:         PlatformController.instance
				standardFlow:        false
				serviceAccounts:     true
				secretRef:           W.secret
				fullScopeAllowed:    false
				accessTokenLifespan: TC.token.lifespan
				audiences: [TC.audience]
				userAttributeClaims: [{
					attribute:   TC.attribute
					claim:       TC.permissionsClaim
					aggregate:   true
					multivalued: true
				}]
			}
		}

		// The workers' group, beside the role groups under
		// /projects/<claim>, with the worker and write roles on the
		// claim's namespace, and the client's service account user in
		// it, alone.
		Group: (W.group.resource): {
			metadata: {
				namespace: Namespace
				labels:    Labels
			}
			spec: {
				path:        W.group.path
				instanceRef: PlatformController.instance
			}
		}
		for V in W.permissions {
			let ROLE = strings.SplitN(V, ":", 2)[1]
			GroupAttribute: "\(W.group.resource)-\(ROLE)": {
				metadata: {
					namespace: Namespace
					labels:    Labels
				}
				spec: {
					groupRef: name: W.group.resource
					instanceRef: PlatformController.instance
					key:         TC.attribute
					value:       V
				}
			}
		}
		GroupMembership: (W.group.resource): {
			metadata: {
				namespace: Namespace
				labels:    Labels
			}
			spec: {
				instanceRef: PlatformController.instance
				groupRef: name: W.group.resource
				serviceAccountMembers: [{clientRef: name: W.client}]
			}
		}

		// The token. External Secrets' Webhook generator reads only a
		// Secret labelled external-secrets.io/type: webhook, and the
		// controller delivers the client's secret unlabelled, so a
		// scoped store (#ScopedSecretStore) copies it, in this
		// namespace, into W.webhookSecret with the label; the store's
		// Role may get the delivered Secret and nothing else.
		(#ScopedSecretStore & {
			name:      W.store
			namespace: Namespace
			source:    Namespace
			secrets: [W.secret.name]
		}).resources
		ExternalSecret: (W.webhookSecret): {
			metadata: {
				namespace: Namespace
				labels:    Labels
			}
			spec: {
				refreshInterval: "1h"
				secretStoreRef: {kind: "SecretStore", name: W.store}
				target: {
					name:           W.webhookSecret
					creationPolicy: "Owner"
					template: {
						engineVersion: "v2"
						mergePolicy:   "Merge"
						metadata: labels: "external-secrets.io/type": "webhook"
					}
				}
				dataFrom: [{extract: key: W.secret.name}]
			}
		}

		// The generator POSTs the client credentials grant to the
		// realm's token endpoint through the ingress gateway, which it
		// trusts by the private root in trust-manager's ConfigMap here,
		// and keeps Keycloak's whole JSON answer, every key of which
		// becomes a key of the generated data.
		Webhook: (TC.token.secret): {
			metadata: {
				namespace: Namespace
				labels:    Labels
			}
			spec: {
				url:     "\(Keycloak.issuer)/protocol/openid-connect/token"
				method:  "POST"
				timeout: "10s"
				headers: "Content-Type": "application/x-www-form-urlencoded"
				body: "grant_type=client_credentials&client_id=\(W.client)&client_secret={{ index .client \"\(W.secret.key)\" | urlquery }}"
				caProvider: {
					type: "ConfigMap"
					name: PrivateCA.bundle
					key:  PrivateCA.bundleKey
				}
				secrets: [{
					name: "client"
					secretRef: {name: W.webhookSecret, key: W.secret.key}
				}]
				result: {}
			}
		}

		// Every refresh, a new token from the generator, of which the
		// Secret keeps access_token alone, under TC.token.key. Refreshed
		// every 5 minutes, a third of its life, so a worker that reads
		// the Secret again holds one with at least 10 minutes left.
		// Beside it, under TC.token.caKey, the private root, which the
		// template copies from trust-manager's ConfigMap here with every
		// refresh: the worker controller's Connection takes its CA from
		// a Secret's ca.crt alone (tls.caCertSecretRef), and mounts that
		// Secret into every worker pod it makes. So every refresh now
		// needs that ConfigMap: without it, or without its key, the
		// template fails, the ExternalSecret reports the error, and the
		// Secret keeps its last token until the token expires. The
		// Secret's type stays Opaque, which the controller's API-key
		// mode requires of it.
		ExternalSecret: (TC.token.secret): {
			metadata: {
				namespace: Namespace
				labels:    Labels
			}
			spec: {
				refreshInterval: TC.token.refreshInterval
				target: {
					name:           TC.token.secret
					creationPolicy: "Owner"
					template: {
						engineVersion: "v2"
						mergePolicy:   "Replace"
						type:          "Opaque"
						data: (TC.token.key): "{{ .access_token }}"
						templateFrom: [{configMap: {
							name: PrivateCA.bundle
							items: [{key: TC.token.caKey, templateAs: "Values"}]
						}}]
					}
				}
				dataFrom: [{sourceRef: generatorRef: {
					apiVersion: "generators.external-secrets.io/v1alpha1"
					kind:       "Webhook"
					name:       TC.token.secret
				}}]
			}
		}
	}
}
